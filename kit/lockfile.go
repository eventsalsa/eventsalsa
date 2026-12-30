package kit

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"

	"eventsalsa.dev/kit/bundle"
)

const (
	// LockfileName is the project lockfile committed at the root of initialized repos.
	LockfileName = ".eventsalsa"

	// LockfileSchemaVersion is the only supported .eventsalsa schema version.
	LockfileSchemaVersion = 1

	// SourceRegistry indicates a cryptographically verified registry bundle.
	SourceRegistry = "registry"
	// SourceLocal indicates an unsigned local development bundle loaded from disk.
	SourceLocal = "local"
)

var lockKebabNamePattern = regexp.MustCompile(`^[a-z][a-z0-9]*(?:-[a-z0-9]+)*$`)

// Lockfile records the installed style, add-ons, and compatibility targets in .eventsalsa.
type Lockfile struct {
	Style         LockedEntry   `json:"style"`
	Addons        []LockedEntry `json:"addons,omitempty"`
	Targets       []Target      `json:"targets,omitempty"`
	SchemaVersion int           `json:"schema_version"`
}

// LockedEntry pins a single style or add-on bundle in .eventsalsa.
type LockedEntry struct {
	Name    string `json:"name"`
	Version string `json:"version"`
	Source  string `json:"source,omitempty"`
	Path    string `json:"path,omitempty"`
	SHA256  string `json:"sha256,omitempty"`
}

// EffectiveSource returns "local" or "registry" for a LockedEntry.
func (e *LockedEntry) EffectiveSource() string {
	if e.Source == SourceLocal {
		return SourceLocal
	}
	return SourceRegistry
}

// ParseLockfile strictly decodes and validates a .eventsalsa JSON document.
func ParseLockfile(data []byte) (*Lockfile, error) {
	var lf Lockfile
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&lf); err != nil {
		return nil, fmt.Errorf("kit: parse %s: %w", LockfileName, err)
	}
	var trailing any
	if err := dec.Decode(&trailing); !errors.Is(err, io.EOF) {
		return nil, fmt.Errorf("kit: unexpected trailing JSON in %s", LockfileName)
	}
	if err := ValidateLockfile(&lf); err != nil {
		return nil, err
	}
	return &lf, nil
}

// ValidateLockfile verifies schema version, bundle names, source invariants,
// SHA-256 format, duplicate add-ons, and target names.
func ValidateLockfile(lf *Lockfile) error {
	if lf == nil {
		return fmt.Errorf("kit: nil lockfile")
	}
	if lf.SchemaVersion != LockfileSchemaVersion {
		return fmt.Errorf("kit: %s schema_version = %d, want %d", LockfileName, lf.SchemaVersion, LockfileSchemaVersion)
	}
	if err := validateLockedEntry("style", &lf.Style); err != nil {
		return err
	}
	seenAddons := make(map[string]bool, len(lf.Addons))
	for i := range lf.Addons {
		if err := validateLockedEntry(fmt.Sprintf("addons[%d]", i), &lf.Addons[i]); err != nil {
			return err
		}
		if seenAddons[lf.Addons[i].Name] {
			return fmt.Errorf("kit: %s contains duplicate add-on %q", LockfileName, lf.Addons[i].Name)
		}
		seenAddons[lf.Addons[i].Name] = true
	}
	seenTargets := make(map[Target]bool, len(lf.Targets))
	for _, t := range lf.Targets {
		if !isValidTarget(t) {
			return fmt.Errorf("kit: %s contains unsupported target %q", LockfileName, t)
		}
		if seenTargets[t] {
			return fmt.Errorf("kit: %s contains duplicate target %q", LockfileName, t)
		}
		seenTargets[t] = true
	}
	return nil
}

func validateLockedEntry(label string, e *LockedEntry) error {
	if !lockKebabNamePattern.MatchString(e.Name) {
		return fmt.Errorf("kit: %s %s name %q must be lowercase kebab-case", LockfileName, label, e.Name)
	}
	if strings.TrimSpace(e.Version) == "" {
		return fmt.Errorf("kit: %s %s (%s) version must not be empty", LockfileName, label, e.Name)
	}
	switch e.Source {
	case "", SourceRegistry:
		if err := bundle.ValidateSemver(e.Version); err != nil {
			return fmt.Errorf("kit: %s %s (%s) version: %w", LockfileName, label, e.Name, err)
		}
		if !isLowerHex64(e.SHA256) {
			return fmt.Errorf("kit: %s %s (%s) sha256 %q must be 64 lowercase hex characters", LockfileName, label, e.Name, e.SHA256)
		}
		if e.Path != "" {
			return fmt.Errorf("kit: %s %s (%s) registry entry must not set path", LockfileName, label, e.Name)
		}
	case SourceLocal:
		if strings.TrimSpace(e.Path) == "" {
			return fmt.Errorf("kit: %s %s (%s) local entry requires path", LockfileName, label, e.Name)
		}
		if e.SHA256 != "" {
			return fmt.Errorf("kit: %s %s (%s) local entry must omit sha256", LockfileName, label, e.Name)
		}
	default:
		return fmt.Errorf("kit: %s %s (%s) has invalid source %q (want %q or %q)", LockfileName, label, e.Name, e.Source, SourceRegistry, SourceLocal)
	}
	return nil
}

// MarshalLockfile normalizes (sorts add-ons and targets), validates, and encodes lf as indented JSON.
func MarshalLockfile(lf *Lockfile) ([]byte, error) {
	if lf == nil {
		return nil, fmt.Errorf("kit: nil lockfile")
	}
	normalized := Lockfile{
		SchemaVersion: LockfileSchemaVersion,
		Style:         normalizeLockedEntry(&lf.Style),
	}
	if len(lf.Addons) > 0 {
		normalized.Addons = make([]LockedEntry, len(lf.Addons))
		for i := range lf.Addons {
			normalized.Addons[i] = normalizeLockedEntry(&lf.Addons[i])
		}
		sort.Slice(normalized.Addons, func(i, j int) bool {
			return normalized.Addons[i].Name < normalized.Addons[j].Name
		})
	}
	if len(lf.Targets) > 0 {
		normalized.Targets = append([]Target(nil), lf.Targets...)
		sort.Slice(normalized.Targets, func(i, j int) bool {
			return normalized.Targets[i] < normalized.Targets[j]
		})
	}
	if err := ValidateLockfile(&normalized); err != nil {
		return nil, err
	}
	data, err := json.MarshalIndent(&normalized, "", "  ")
	if err != nil {
		return nil, fmt.Errorf("kit: marshal %s: %w", LockfileName, err)
	}
	return append(data, '\n'), nil
}

func normalizeLockedEntry(e *LockedEntry) LockedEntry {
	if e.EffectiveSource() == SourceLocal {
		return LockedEntry{
			Name:    e.Name,
			Version: e.Version,
			Source:  SourceLocal,
			Path:    e.Path,
		}
	}
	return LockedEntry{
		Name:    e.Name,
		Version: e.Version,
		SHA256:  e.SHA256,
	}
}

// ReadLockfile reads and strictly validates projectDir/.eventsalsa using os.OpenRoot.
func ReadLockfile(projectDir string) (*Lockfile, error) {
	root := cleanProjectDir(projectDir)
	projRoot, err := os.OpenRoot(root)
	if err != nil {
		return nil, fmt.Errorf("kit: open project root %s: %w", root, err)
	}
	defer func() { _ = projRoot.Close() }()

	info, err := projRoot.Lstat(LockfileName)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, fmt.Errorf("kit: %s not found in %s (run 'eventsalsa init -style <name>' first)", LockfileName, root)
		}
		return nil, fmt.Errorf("kit: stat %s: %w", filepath.Join(root, LockfileName), err)
	}
	if info.Mode()&os.ModeSymlink != 0 {
		return nil, fmt.Errorf("kit: refusing to follow symlink %s", filepath.Join(root, LockfileName))
	}
	data, err := projRoot.ReadFile(LockfileName)
	if err != nil {
		return nil, fmt.Errorf("kit: read %s: %w", filepath.Join(root, LockfileName), err)
	}
	return ParseLockfile(data)
}

func lockEntryFromBundle(b *Bundle) LockedEntry {
	if b.Source == SourceLocal {
		return LockedEntry{
			Name:    b.Name,
			Version: b.Version,
			Source:  SourceLocal,
			Path:    b.Path,
		}
	}
	return LockedEntry{
		Name:    b.Name,
		Version: b.Version,
		SHA256:  b.SHA256,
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
