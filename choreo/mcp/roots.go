package mcp

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"
)

const (
	maxInlineFiles      = 128
	maxSpecFileBytes    = 4 << 20 // 4 MiB per file (matches choreo/spec)
	maxTotalInlineBytes = 8 << 20 // 8 MiB total across one request
)

type rootEntry struct {
	root *os.Root
	abs  string
}

// RootSet enforces symlink-safe directory confinement across zero or more configured roots.
type RootSet struct {
	entries []rootEntry
}

// OpenRootSet opens each configured directory path using os.Root.
func OpenRootSet(dirs []string) (*RootSet, error) {
	rs := &RootSet{entries: make([]rootEntry, 0, len(dirs))}
	seen := make(map[string]bool, len(dirs))
	for _, raw := range dirs {
		trimmed := strings.TrimSpace(raw)
		if trimmed == "" {
			_ = rs.Close()
			return nil, errors.New("root directory entry cannot be empty")
		}
		abs, err := filepath.Abs(trimmed)
		if err != nil {
			_ = rs.Close()
			return nil, fmt.Errorf("resolve root %q: %w", raw, err)
		}
		if seen[abs] {
			continue
		}
		seen[abs] = true
		r, err := os.OpenRoot(abs)
		if err != nil {
			_ = rs.Close()
			return nil, fmt.Errorf("open root %q: %w", abs, err)
		}
		rs.entries = append(rs.entries, rootEntry{root: r, abs: abs})
	}
	return rs, nil
}

// Close closes every underlying os.Root handle.
func (rs *RootSet) Close() error {
	if rs == nil {
		return nil
	}
	var errs []error
	for _, e := range rs.entries {
		if err := e.root.Close(); err != nil {
			errs = append(errs, err)
		}
	}
	rs.entries = nil
	return errors.Join(errs...)
}

// Empty reports whether no filesystem roots are configured.
func (rs *RootSet) Empty() bool {
	return rs == nil || len(rs.entries) == 0
}

// LoadSpecPath reads a single .choreo file or recursively walks a directory inside configured roots.
func (rs *RootSet) LoadSpecPath(rawPath string) ([]InlineFile, error) {
	if rs.Empty() {
		return nil, errors.New("filesystem path access is disabled (start server with -root <dir> or pass inline files)")
	}
	entry, rel, err := rs.resolveReadTarget(rawPath)
	if err != nil {
		return nil, err
	}
	info, err := entry.root.Stat(rel)
	if err != nil {
		return nil, fmt.Errorf("stat %q: %w", rawPath, err)
	}
	if !info.IsDir() {
		data, rErr := readRootFileBounded(entry.root, rel)
		if rErr != nil {
			return nil, rErr
		}
		return []InlineFile{{Path: displayPath(entry.abs, rel), Content: string(data)}}, nil
	}
	return walkRootSpecFiles(entry, rel)
}

// WriteFile writes data to rawPath strictly inside a configured root, creating parent directories as needed.
func (rs *RootSet) WriteFile(rawPath string, data []byte) (string, error) {
	if rs.Empty() {
		return "", errors.New("output_path requires at least one configured -root directory")
	}
	entry, rel, err := rs.resolveWriteTarget(rawPath)
	if err != nil {
		return "", err
	}
	if rel == "." {
		return "", fmt.Errorf("output_path %q must name a file, not a directory", rawPath)
	}
	parent := path.Dir(rel)
	if parent != "." && parent != "" {
		if mkErr := entry.root.MkdirAll(filepath.FromSlash(parent), 0o750); mkErr != nil {
			return "", fmt.Errorf("create output directory for %q: %w", rawPath, mkErr)
		}
	}
	if wErr := entry.root.WriteFile(filepath.FromSlash(rel), data, 0o600); wErr != nil {
		return "", fmt.Errorf("write output file %q: %w", rawPath, wErr)
	}
	return filepath.Join(entry.abs, filepath.FromSlash(rel)), nil
}

func (rs *RootSet) resolveReadTarget(rawPath string) (rootEntry, string, error) {
	trimmed := strings.TrimSpace(rawPath)
	if trimmed == "" {
		return rootEntry{}, "", errors.New("path cannot be empty")
	}
	if filepath.IsAbs(trimmed) {
		return rs.matchAbsolute(trimmed)
	}
	if rel, ok := cleanRelativeSlash(trimmed); ok {
		osRel := filepath.FromSlash(rel)
		var matches []rootEntry
		for _, e := range rs.entries {
			_, err := e.root.Stat(osRel)
			if err == nil {
				matches = append(matches, e)
				continue
			}
			if !errors.Is(err, fs.ErrNotExist) {
				return rootEntry{}, "", fmt.Errorf("stat %q under root %q: %w", rawPath, e.abs, err)
			}
		}
		switch len(matches) {
		case 0:
			return rootEntry{}, "", fmt.Errorf("path %q not found under configured roots", rawPath)
		case 1:
			return matches[0], rel, nil
		default:
			matchedRoots := make([]string, len(matches))
			for i, m := range matches {
				matchedRoots[i] = m.abs
			}
			return rootEntry{}, "", fmt.Errorf(
				"relative path %q is ambiguous across configured roots: %s; pass an absolute path inside one root",
				rawPath, strings.Join(matchedRoots, ", "),
			)
		}
	}
	return rootEntry{}, "", fmt.Errorf("path %q escapes configured roots", rawPath)
}

func (rs *RootSet) resolveWriteTarget(rawPath string) (rootEntry, string, error) {
	trimmed := strings.TrimSpace(rawPath)
	if trimmed == "" {
		return rootEntry{}, "", errors.New("output_path cannot be empty")
	}
	if filepath.IsAbs(trimmed) {
		return rs.matchAbsolute(trimmed)
	}
	if len(rs.entries) > 1 {
		return rootEntry{}, "", errors.New("relative output_path is ambiguous with multiple -root directories; pass an absolute path inside one root")
	}
	rel, ok := cleanRelativeSlash(trimmed)
	if !ok {
		return rootEntry{}, "", fmt.Errorf("output_path %q escapes configured root", rawPath)
	}
	return rs.entries[0], rel, nil
}

func (rs *RootSet) matchAbsolute(absPath string) (rootEntry, string, error) {
	clean := filepath.Clean(absPath)
	for _, e := range rs.entries {
		rel, err := filepath.Rel(e.abs, clean)
		if err != nil {
			continue
		}
		slash := filepath.ToSlash(rel)
		if slash == "." || (slash != ".." && !strings.HasPrefix(slash, "../")) {
			return e, slash, nil
		}
	}
	return rootEntry{}, "", fmt.Errorf("path %q is outside configured roots", absPath)
}

func cleanRelativeSlash(raw string) (string, bool) {
	cleaned := path.Clean(filepath.ToSlash(raw))
	if cleaned == ".." || strings.HasPrefix(cleaned, "../") || strings.HasPrefix(cleaned, "/") {
		return "", false
	}
	return cleaned, true
}

func readRootFileBounded(r *os.Root, slashPath string) ([]byte, error) {
	osPath := filepath.FromSlash(slashPath)
	info, err := r.Stat(osPath)
	if err != nil {
		return nil, fmt.Errorf("stat %q: %w", slashPath, err)
	}
	if vErr := validateRegularSpecInfo(slashPath, info); vErr != nil {
		return nil, vErr
	}
	f, err := r.OpenFile(osPath, os.O_RDONLY|rootOpenNonBlockFlag, 0)
	if err != nil {
		return nil, fmt.Errorf("open %q: %w", slashPath, err)
	}
	defer func() { _ = f.Close() }()

	fInfo, err := f.Stat()
	if err != nil {
		return nil, fmt.Errorf("stat %q: %w", slashPath, err)
	}
	if vErr := validateRegularSpecInfo(slashPath, fInfo); vErr != nil {
		return nil, vErr
	}
	return readBounded(f, slashPath)
}

func validateRegularSpecInfo(slashPath string, info fs.FileInfo) error {
	if !info.Mode().IsRegular() {
		return fmt.Errorf("file %q is not a regular file", slashPath)
	}
	if info.Size() > maxSpecFileBytes {
		return fmt.Errorf("file %q exceeds maximum allowed size (%d bytes)", slashPath, maxSpecFileBytes)
	}
	return nil
}

func readBounded(r io.Reader, slashPath string) ([]byte, error) {
	data, err := io.ReadAll(io.LimitReader(r, maxSpecFileBytes+1))
	if err != nil {
		return nil, fmt.Errorf("read %q: %w", slashPath, err)
	}
	if len(data) > maxSpecFileBytes {
		return nil, fmt.Errorf("file %q exceeds maximum allowed size (%d bytes)", slashPath, maxSpecFileBytes)
	}
	return data, nil
}

func walkRootSpecFiles(entry rootEntry, startRel string) ([]InlineFile, error) {
	rootFS := entry.root.FS()
	var relPaths []string
	walkErr := fs.WalkDir(rootFS, startRel, func(p string, d fs.DirEntry, wErr error) error {
		if wErr != nil {
			return wErr
		}
		if d.IsDir() {
			if shouldSkipDir(rootFS, p, d.Name(), startRel) {
				return filepath.SkipDir
			}
			return nil
		}
		if strings.EqualFold(path.Ext(d.Name()), ".choreo") {
			if len(relPaths) >= maxInlineFiles {
				return fmt.Errorf("directory exceeds maximum %d .choreo files", maxInlineFiles)
			}
			relPaths = append(relPaths, p)
		}
		return nil
	})
	if walkErr != nil {
		return nil, fmt.Errorf("walk %q: %w", startRel, walkErr)
	}
	sort.Strings(relPaths)
	if len(relPaths) == 0 {
		return nil, fmt.Errorf("no .choreo files found under %q", startRel)
	}

	files := make([]InlineFile, 0, len(relPaths))
	total := 0
	for _, p := range relPaths {
		data, err := readRootFileBounded(entry.root, p)
		if err != nil {
			return nil, err
		}
		total += len(data)
		if total > maxTotalInlineBytes {
			return nil, fmt.Errorf("combined .choreo files exceed maximum %d bytes", maxTotalInlineBytes)
		}
		files = append(files, InlineFile{
			Path:    displayPath(entry.abs, p),
			Content: string(data),
		})
	}
	return files, nil
}

func shouldSkipDir(rootFS fs.FS, relPath, name, walkRoot string) bool {
	if relPath == walkRoot {
		return false
	}
	if strings.HasPrefix(name, ".") {
		return true
	}
	switch name {
	case "node_modules", "vendor", "dist", "target", "testdata":
		return true
	case "grammars":
		parent := path.Dir(relPath)
		marker := "extension.toml"
		if parent != "." {
			marker = path.Join(parent, "extension.toml")
		}
		if _, err := fs.Stat(rootFS, marker); err == nil {
			return true
		}
	default:
	}
	if _, err := fs.Stat(rootFS, path.Join(relPath, ".git")); err == nil {
		return true
	}
	return false
}

func displayPath(rootAbs, slashRel string) string {
	if slashRel == "." {
		return rootAbs
	}
	return filepath.ToSlash(slashRel)
}
