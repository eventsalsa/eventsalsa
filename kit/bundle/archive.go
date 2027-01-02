package bundle

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

type archiveEntry struct {
	posixPath string
	absPath   string
}

// PackDir writes a deterministic tar.gz containing strictly bundle.json, rules/** (if present),
// skills/**, and workflow/** (if present) from dir to outTarGzPath. It returns the lowercase hex SHA-256 and byte size.
func PackDir(dir, outTarGzPath string) (sha256Hex string, sizeBytes int64, err error) {
	absDir, err := filepath.Abs(dir)
	if err != nil {
		return "", 0, fmt.Errorf("resolve bundle dir %q: %w", dir, err)
	}
	entries, err := collectPackEntries(absDir)
	if err != nil {
		return "", 0, err
	}

	srcRoot, err := os.OpenRoot(absDir)
	if err != nil {
		return "", 0, fmt.Errorf("open bundle root %q: %w", absDir, err)
	}
	defer func() { _ = srcRoot.Close() }()

	var buf bytes.Buffer
	gzw := gzip.NewWriter(&buf)
	gzw.ModTime = time.Time{}
	gzw.OS = 255
	tw := tar.NewWriter(gzw)

	for _, e := range entries {
		if wErr := writeTarFile(srcRoot, tw, e); wErr != nil {
			_ = tw.Close()
			_ = gzw.Close()
			return "", 0, wErr
		}
	}
	if err := tw.Close(); err != nil {
		_ = gzw.Close()
		return "", 0, fmt.Errorf("close tar writer: %w", err)
	}
	if err := gzw.Close(); err != nil {
		return "", 0, fmt.Errorf("close gzip writer: %w", err)
	}

	archiveBytes := buf.Bytes()
	sum := sha256.Sum256(archiveBytes)
	sha256Hex = hex.EncodeToString(sum[:])
	sizeBytes = int64(len(archiveBytes))

	if err := os.MkdirAll(filepath.Dir(outTarGzPath), 0o750); err != nil {
		return "", 0, fmt.Errorf("create output directory: %w", err)
	}
	if err := os.WriteFile(outTarGzPath, archiveBytes, 0o600); err != nil {
		return "", 0, fmt.Errorf("write archive %q: %w", outTarGzPath, err)
	}
	return sha256Hex, sizeBytes, nil
}

func collectPackEntries(absDir string) ([]archiveEntry, error) {
	cfgPath := filepath.Join(absDir, BundleConfigFile)
	cfgInfo, err := os.Lstat(cfgPath)
	if err != nil {
		return nil, fmt.Errorf("stat %s: %w", BundleConfigFile, err)
	}
	if cfgInfo.Mode()&os.ModeSymlink != 0 || !cfgInfo.Mode().IsRegular() {
		return nil, fmt.Errorf("%s must be a regular file", BundleConfigFile)
	}

	entries := []archiveEntry{{posixPath: BundleConfigFile, absPath: cfgPath}}
	for _, top := range []string{"rules", "skills", WorkflowDir} {
		topPath := filepath.Join(absDir, top)
		info, sErr := os.Lstat(topPath)
		if sErr != nil {
			if os.IsNotExist(sErr) {
				continue
			}
			return nil, fmt.Errorf("stat %s: %w", top, sErr)
		}
		if info.Mode()&os.ModeSymlink != 0 {
			return nil, fmt.Errorf("symlink rejected inside bundle: %s", top)
		}
		if !info.IsDir() {
			return nil, fmt.Errorf("%s must be a directory", top)
		}
		sub, cErr := walkPackSubtree(absDir, top, topPath)
		if cErr != nil {
			return nil, cErr
		}
		entries = append(entries, sub...)
	}

	sort.Slice(entries, func(i, j int) bool {
		return entries[i].posixPath < entries[j].posixPath
	})
	return entries, nil
}

func walkPackSubtree(absDir, top, topPath string) ([]archiveEntry, error) {
	var out []archiveEntry
	err := filepath.WalkDir(topPath, func(p string, d fs.DirEntry, wErr error) error {
		if wErr != nil {
			return wErr
		}
		if d.Type()&os.ModeSymlink != 0 {
			rel, rErr := filepath.Rel(absDir, p)
			if rErr != nil {
				rel = p
			}
			return fmt.Errorf("symlink rejected inside bundle: %s", filepath.ToSlash(rel))
		}
		if d.IsDir() {
			if top == WorkflowDir && p != topPath {
				rel, rErr := filepath.Rel(absDir, p)
				if rErr != nil {
					rel = p
				}
				return fmt.Errorf("nested directory %s is not allowed in %s/", filepath.ToSlash(rel), WorkflowDir)
			}
			return nil
		}
		if !d.Type().IsRegular() {
			return fmt.Errorf("non-regular file rejected inside bundle: %s", p)
		}
		rel, rErr := filepath.Rel(absDir, p)
		if rErr != nil {
			return rErr
		}
		posixRel := filepath.ToSlash(rel)
		if top == WorkflowDir && !IsAllowedWorkflowPath(posixRel) {
			return fmt.Errorf("disallowed workflow file %s", posixRel)
		}
		out = append(out, archiveEntry{
			posixPath: posixRel,
			absPath:   p,
		})
		return nil
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

func writeTarFile(srcRoot *os.Root, tw *tar.Writer, e archiveEntry) error {
	data, err := srcRoot.ReadFile(filepath.FromSlash(e.posixPath))
	if err != nil {
		return fmt.Errorf("read %s: %w", e.posixPath, err)
	}
	hdr := &tar.Header{
		Name:     e.posixPath,
		Mode:     0o644,
		Size:     int64(len(data)),
		Typeflag: tar.TypeReg,
		ModTime:  time.Time{},
		Uid:      0,
		Gid:      0,
		Uname:    "",
		Gname:    "",
	}
	if err := tw.WriteHeader(hdr); err != nil {
		return fmt.Errorf("write tar header %s: %w", e.posixPath, err)
	}
	if _, err := tw.Write(data); err != nil {
		return fmt.Errorf("write tar entry %s: %w", e.posixPath, err)
	}
	return nil
}

// ExtractVerified verifies the SHA-256 digest of tarGzBytes BEFORE decompressing,
// then extracts entries strictly inside destDir with bounded size and file count.
func ExtractVerified(tarGzBytes []byte, wantSHA256, destDir string) error {
	wantLower := strings.TrimSpace(wantSHA256)
	if !isLowerHex64(wantLower) {
		return fmt.Errorf("invalid expected sha256 %q", wantSHA256)
	}
	sum := sha256.Sum256(tarGzBytes)
	gotHex := hex.EncodeToString(sum[:])
	if subtle.ConstantTimeCompare([]byte(gotHex), []byte(wantLower)) != 1 {
		return fmt.Errorf("archive sha256 mismatch: got %s, want %s", gotHex, wantLower)
	}

	absDest, err := filepath.Abs(destDir)
	if err != nil {
		return fmt.Errorf("resolve destination dir %q: %w", destDir, err)
	}
	if mkErr := os.MkdirAll(absDest, 0o750); mkErr != nil {
		return fmt.Errorf("create destination dir %q: %w", absDest, mkErr)
	}
	destRoot, err := os.OpenRoot(absDest)
	if err != nil {
		return fmt.Errorf("open destination root %q: %w", absDest, err)
	}
	defer func() { _ = destRoot.Close() }()

	gzr, err := gzip.NewReader(bytes.NewReader(tarGzBytes))
	if err != nil {
		return fmt.Errorf("open gzip reader: %w", err)
	}
	defer func() { _ = gzr.Close() }()

	// Limit total decompressed stream to MaxArchiveBytes+1 so decompression bombs fail cleanly.
	limited := io.LimitReader(gzr, MaxArchiveBytes+1)
	tr := tar.NewReader(limited)

	var totalBytes int64
	var fileCount int
	for {
		hdr, nextErr := tr.Next()
		if errors.Is(nextErr, io.EOF) {
			break
		}
		if nextErr != nil {
			return fmt.Errorf("read tar entry: %w", nextErr)
		}
		fileCount++
		if fileCount > MaxArchiveFiles {
			return fmt.Errorf("archive exceeds max entry count (%d)", MaxArchiveFiles)
		}
		relPath, pErr := safeExtractRelPath(hdr.Name)
		if pErr != nil {
			return pErr
		}
		written, eErr := extractTarEntry(destRoot, tr, hdr, relPath, MaxArchiveBytes-totalBytes)
		if eErr != nil {
			return eErr
		}
		totalBytes += written
		if totalBytes > MaxArchiveBytes {
			return fmt.Errorf("archive exceeds max decompressed size (%d bytes)", MaxArchiveBytes)
		}
	}
	return nil
}

func safeExtractRelPath(rawName string) (string, error) {
	if rawName == "" || strings.ContainsRune(rawName, 0) {
		return "", fmt.Errorf("invalid archive entry name %q", rawName)
	}
	if strings.ContainsRune(rawName, '\\') {
		return "", fmt.Errorf("archive entry contains backslash: %q", rawName)
	}
	if strings.HasPrefix(rawName, "/") {
		return "", fmt.Errorf("archive entry must not be absolute: %q", rawName)
	}
	for _, seg := range strings.Split(rawName, "/") {
		if seg == ".." {
			return "", fmt.Errorf("archive entry contains path traversal: %q", rawName)
		}
	}
	cleaned := path.Clean(rawName)
	if cleaned == "." || cleaned == ".." || strings.HasPrefix(cleaned, "../") || strings.HasPrefix(cleaned, "/") {
		return "", fmt.Errorf("archive entry escapes destination: %q", rawName)
	}
	localRel := filepath.FromSlash(cleaned)
	if !filepath.IsLocal(localRel) || strings.Contains(localRel, "..") {
		return "", fmt.Errorf("archive entry escapes destination root: %q", rawName)
	}
	return localRel, nil
}

func extractTarEntry(destRoot *os.Root, tr *tar.Reader, hdr *tar.Header, relPath string, remaining int64) (int64, error) {
	switch hdr.Typeflag {
	case tar.TypeDir:
		if err := destRoot.MkdirAll(relPath, 0o750); err != nil {
			return 0, fmt.Errorf("create dir %q: %w", hdr.Name, err)
		}
		return 0, nil
	case tar.TypeReg:
		if hdr.Size < 0 || hdr.Size > remaining {
			return 0, fmt.Errorf("archive entry %q exceeds max decompressed size (%d bytes)", hdr.Name, MaxArchiveBytes)
		}
		parent := filepath.Dir(relPath)
		if parent != "." {
			if err := destRoot.MkdirAll(parent, 0o750); err != nil {
				return 0, fmt.Errorf("create parent dir for %q: %w", hdr.Name, err)
			}
		}
		data, err := io.ReadAll(io.LimitReader(tr, remaining+1))
		if err != nil {
			return 0, fmt.Errorf("read entry %q: %w", hdr.Name, err)
		}
		if int64(len(data)) > remaining {
			return 0, fmt.Errorf("archive entry %q exceeds max decompressed size (%d bytes)", hdr.Name, MaxArchiveBytes)
		}
		if err := destRoot.WriteFile(relPath, data, 0o600); err != nil {
			return 0, fmt.Errorf("write entry %q: %w", hdr.Name, err)
		}
		return int64(len(data)), nil
	default:
		return 0, fmt.Errorf("unsupported tar entry type %q for %q", hdr.Typeflag, hdr.Name)
	}
}

func isLowerHex64(s string) bool {
	if len(s) != 64 {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		isDigit := c >= '0' && c <= '9'
		isHexLower := c >= 'a' && c <= 'f'
		if !isDigit && !isHexLower {
			return false
		}
	}
	return true
}
