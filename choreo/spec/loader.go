package spec

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// IsSpecPath reports whether target points to a .choreo file or a directory containing at least one .choreo file.
// Missing paths (fs.ErrNotExist) return (false, nil); stat and walk errors are propagated.
func IsSpecPath(target string) (bool, error) {
	trimmed := strings.TrimSpace(target)
	if trimmed == "" {
		return false, nil
	}
	clean := filepath.Clean(trimmed)
	if clean == "." {
		has, err := hasSpecFiles(".")
		if errors.Is(err, fs.ErrNotExist) {
			return false, nil
		}
		return has, err
	}
	info, err := os.Stat(clean)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return false, nil
		}
		return false, fmt.Errorf("choreo spec: stat %s: %w", clean, err)
	}
	if !info.IsDir() {
		return strings.EqualFold(filepath.Ext(clean), ".choreo"), nil
	}
	has, err := hasSpecFiles(clean)
	if errors.Is(err, fs.ErrNotExist) {
		return false, nil
	}
	return has, err
}

func hasSpecFiles(dir string) (bool, error) {
	found := false
	err := filepath.WalkDir(dir, func(path string, d fs.DirEntry, wErr error) error {
		if wErr != nil {
			return wErr
		}
		if d.IsDir() {
			if shouldSkipDir(path, d.Name(), dir) {
				return filepath.SkipDir
			}
			return nil
		}
		if strings.EqualFold(filepath.Ext(d.Name()), ".choreo") {
			found = true
			return filepath.SkipAll
		}
		return nil
	})
	if err != nil {
		return false, fmt.Errorf("choreo spec: walk %s: %w", dir, err)
	}
	return found, nil
}

// DiscoverFiles returns all .choreo file paths under target (single file or recursive directory).
func DiscoverFiles(target string) (paths []string, rootDir string, err error) {
	trimmed := strings.TrimSpace(target)
	if trimmed == "" {
		return nil, "", fmt.Errorf("choreo spec: empty target path")
	}
	clean := filepath.Clean(trimmed)
	info, err := os.Stat(clean)
	if err != nil {
		return nil, "", fmt.Errorf("choreo spec: stat %s: %w", clean, err)
	}
	if !info.IsDir() {
		return []string{clean}, filepath.Dir(clean), nil
	}
	walkErr := filepath.WalkDir(clean, func(path string, d fs.DirEntry, wErr error) error {
		if wErr != nil {
			return wErr
		}
		if d.IsDir() {
			if shouldSkipDir(path, d.Name(), clean) {
				return filepath.SkipDir
			}
			return nil
		}
		if strings.EqualFold(filepath.Ext(d.Name()), ".choreo") {
			paths = append(paths, path)
		}
		return nil
	})
	if walkErr != nil {
		return nil, "", fmt.Errorf("choreo spec: walk %s: %w", clean, walkErr)
	}
	sort.Strings(paths)
	if len(paths) == 0 {
		return nil, "", fmt.Errorf("choreo spec: no .choreo files found under %s", clean)
	}
	return paths, clean, nil
}

func shouldSkipDir(path, name, root string) bool {
	if path == root {
		return false
	}
	if strings.HasPrefix(name, ".") {
		return true
	}
	switch name {
	case "node_modules", "vendor", "dist", "target", "testdata":
		return true
	case "grammars":
		// Skip Zed extension compiled/cloned grammar caches alongside extension.toml.
		if _, err := os.Stat(filepath.Join(filepath.Dir(path), "extension.toml")); err == nil {
			return true
		}
	}
	// Do not descend into nested git repositories (e.g. editor grammar clones or worktrees).
	if _, err := os.Stat(filepath.Join(path, ".git")); err == nil {
		return true
	}
	return false
}

// LoadPath parses a single .choreo file or all .choreo files under a directory and merges them into a Workspace.
func LoadPath(target string) (*Workspace, []Diagnostic, error) {
	paths, rootDir, err := DiscoverFiles(target)
	if err != nil {
		return nil, nil, err
	}
	return LoadOverlay(rootDir, map[string][]byte{}, paths...)
}

// LoadFiles parses an explicit list of .choreo file paths into a merged Workspace.
func LoadFiles(paths ...string) (*Workspace, []Diagnostic, error) {
	if len(paths) == 0 {
		return nil, nil, fmt.Errorf("choreo spec: no input files provided")
	}
	sorted := append([]string(nil), paths...)
	sort.Strings(sorted)
	rootDir := filepath.Dir(sorted[0])
	return LoadOverlay(rootDir, map[string][]byte{}, sorted...)
}

const maxSpecFileBytes = 4 << 20 // 4 MiB

// LoadOverlay loads all .choreo files under rootDir (or explicit files), overriding matching paths with overlays.
func LoadOverlay(rootDir string, overlays map[string][]byte, explicit ...string) (*Workspace, []Diagnostic, error) {
	var paths []string
	seen := make(map[string]bool)

	if len(explicit) > 0 {
		for _, p := range explicit {
			abs := normalizePath(p)
			if !seen[abs] {
				seen[abs] = true
				paths = append(paths, p)
			}
		}
	} else if strings.TrimSpace(rootDir) != "" {
		discovered, err := discoverOverlayPaths(rootDir)
		if err != nil {
			return nil, nil, err
		}
		for _, p := range discovered {
			abs := normalizePath(p)
			if !seen[abs] {
				seen[abs] = true
				paths = append(paths, p)
			}
		}
	}

	overlayByNorm := make(map[string][]byte, len(overlays))
	for p, content := range overlays {
		norm := normalizePath(p)
		overlayByNorm[norm] = content
		if !seen[norm] {
			seen[norm] = true
			paths = append(paths, p)
		}
	}
	sort.Strings(paths)

	files := make([]*File, 0, len(paths))
	var allDiags []Diagnostic
	for _, p := range paths {
		norm := normalizePath(p)
		src, hasOverlay := overlayByNorm[norm]
		if !hasOverlay {
			raw, readErr := readSpecFileBounded(p)
			if readErr != nil {
				return nil, nil, readErr
			}
			src = raw
		}
		f, diags := ParseFile(p, src)
		files = append(files, f)
		allDiags = append(allDiags, diags...)
	}

	ws := MergeFiles(rootDir, files...)
	return ws, allDiags, nil
}

func discoverOverlayPaths(rootDir string) ([]string, error) {
	has, err := hasSpecFiles(rootDir)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return nil, nil
		}
		return nil, err
	}
	if !has {
		return nil, nil
	}
	discovered, _, err := DiscoverFiles(rootDir)
	if err != nil {
		return nil, err
	}
	return discovered, nil
}

func readSpecFileBounded(p string) ([]byte, error) {
	info, err := os.Stat(p)
	if err != nil {
		return nil, fmt.Errorf("choreo spec: stat %s: %w", p, err)
	}
	if info.Size() > maxSpecFileBytes {
		return nil, fmt.Errorf("choreo spec: %s exceeds maximum allowed size (%d bytes)", p, maxSpecFileBytes)
	}
	// #nosec G304 -- user-supplied workspace spec file path
	//nolint:gosec // G304: user-supplied workspace spec file path
	raw, err := os.ReadFile(p)
	if err != nil {
		return nil, fmt.Errorf("choreo spec: read %s: %w", p, err)
	}
	return raw, nil
}

// MergeFiles combines parsed AST files into a single Workspace, merging split declarations by context name.
func MergeFiles(rootDir string, files ...*File) *Workspace {
	ws := &Workspace{
		RootDir:  rootDir,
		Files:    append([]*File(nil), files...),
		Contexts: make(map[string]*MergedContext),
	}
	for _, f := range files {
		if f == nil {
			continue
		}
		for _, ctx := range f.Contexts {
			mc, exists := ws.Contexts[ctx.Name]
			if !exists {
				mc = &MergedContext{Name: ctx.Name}
				ws.Contexts[ctx.Name] = mc
			}
			mc.Spans = append(mc.Spans, ctx.Span)
			mc.NameSpans = append(mc.NameSpans, ctx.NameSpan)
			mc.Actors = append(mc.Actors, ctx.Actors...)
			mc.Externals = append(mc.Externals, ctx.Externals...)
			mc.Aggregates = append(mc.Aggregates, ctx.Aggregates...)
			mc.Projections = append(mc.Projections, ctx.Projections...)
			mc.Contracts = append(mc.Contracts, ctx.Contracts...)
			mc.Events = append(mc.Events, ctx.Events...)
			mc.Commands = append(mc.Commands, ctx.Commands...)
			mc.Reactions = append(mc.Reactions, ctx.Reactions...)
			mc.Policies = append(mc.Policies, ctx.Policies...)
		}
		ws.Scenarios = append(ws.Scenarios, f.Scenarios...)
	}
	return ws
}

func normalizePath(p string) string {
	abs, err := filepath.Abs(p)
	if err != nil {
		return filepath.Clean(p)
	}
	return abs
}
