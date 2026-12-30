package registry

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"eventsalsa.dev/kit/bundle"
)

// Source identifies whether a bundle selector targets the remote registry or a local directory.
type Source string

const (
	// SourceRegistry fetches and verifies signed bundles from the official Eventsalsa registry.
	SourceRegistry Source = "registry"
	// SourceLocal loads an unsigned local bundle directory directly from disk.
	SourceLocal Source = "local"
)

// PinKind specifies how a registry selector resolves a bundle version.
type PinKind int

const (
	// PinLatest selects the highest released semver version.
	PinLatest PinKind = iota
	// PinMajor selects the highest released semver version matching Major.
	PinMajor
	// PinExact fetches an exact semver version directly from GitHub Releases, skipping the catalog.
	PinExact
)

// Selector represents a parsed style or add-on specifier from the CLI.
type Selector struct {
	Raw     string
	Source  Source
	Path    string // expanded absolute path when Source == SourceLocal
	Name    string // kebab-case name when Source == SourceRegistry
	Version string // bare X.Y.Z when Pin == PinExact
	Pin     PinKind
	Major   int
}

var (
	kebabNamePattern = regexp.MustCompile(`^[a-z][a-z0-9]*(?:-[a-z0-9]+)*$`)
	majorPattern     = regexp.MustCompile(`^(0|[1-9]\d*)$`)
)

// ParseSelector parses a style or add-on specifier.
//
// Supported formats:
//   - Local path: ./path, ../path, /abs/path, ~/path (also "." and "..")
//   - Bare registry name: name
//   - Major pin: name@0, name@1
//   - Exact semver pin: name@0.0.1, name@v0.0.1
//
// Arbitrary URLs (http://, https://, or any scheme://) are rejected.
func ParseSelector(raw string) (Selector, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return Selector{}, fmt.Errorf("registry: empty bundle selector")
	}
	if strings.Contains(trimmed, "://") {
		return Selector{}, fmt.Errorf("registry: URL selectors are not allowed: %q (use a bundle name or local path)", trimmed)
	}
	if isLocalPathSelector(trimmed) {
		return parseLocalSelector(trimmed)
	}
	return parseRegistrySelector(trimmed)
}

func isLocalPathSelector(s string) bool {
	return s == "." ||
		s == ".." ||
		strings.HasPrefix(s, "./") ||
		strings.HasPrefix(s, "../") ||
		strings.HasPrefix(s, "/") ||
		strings.HasPrefix(s, "~/")
}

func parseLocalSelector(trimmed string) (Selector, error) {
	expanded := trimmed
	if strings.HasPrefix(trimmed, "~/") {
		home, err := os.UserHomeDir()
		if err != nil {
			return Selector{}, fmt.Errorf("registry: expand home directory for %q: %w", trimmed, err)
		}
		expanded = filepath.Join(home, trimmed[2:])
	}
	abs, err := filepath.Abs(expanded)
	if err != nil {
		return Selector{}, fmt.Errorf("registry: resolve local path %q: %w", trimmed, err)
	}
	return Selector{
		Raw:    trimmed,
		Source: SourceLocal,
		Path:   abs,
	}, nil
}

func parseRegistrySelector(trimmed string) (Selector, error) {
	if strings.ContainsAny(trimmed, `/\`) {
		return Selector{}, fmt.Errorf("registry: invalid bundle name %q (prefix local paths with ./, ../, /, or ~/)", trimmed)
	}
	name, verSpec, hasAt := strings.Cut(trimmed, "@")
	if !kebabNamePattern.MatchString(name) {
		return Selector{}, fmt.Errorf("registry: invalid bundle name %q (expected lowercase kebab-case)", name)
	}
	if !hasAt {
		return Selector{
			Raw:    trimmed,
			Source: SourceRegistry,
			Name:   name,
			Pin:    PinLatest,
		}, nil
	}
	if verSpec == "" || strings.Contains(verSpec, "@") {
		return Selector{}, fmt.Errorf("registry: invalid version selector %q (expected name, name@major, or name@X.Y.Z)", trimmed)
	}
	if majorPattern.MatchString(verSpec) {
		major, err := parseNonNegIntNoLeadingZero(verSpec)
		if err != nil {
			return Selector{}, fmt.Errorf("registry: invalid major version in %q: %w", trimmed, err)
		}
		return Selector{
			Raw:    trimmed,
			Source: SourceRegistry,
			Name:   name,
			Pin:    PinMajor,
			Major:  major,
		}, nil
	}
	bare := strings.TrimPrefix(verSpec, "v")
	if err := bundle.ValidateSemver(bare); err != nil {
		return Selector{}, fmt.Errorf("registry: invalid version in %q: %w", trimmed, err)
	}
	return Selector{
		Raw:     trimmed,
		Source:  SourceRegistry,
		Name:    name,
		Pin:     PinExact,
		Version: bare,
	}, nil
}
