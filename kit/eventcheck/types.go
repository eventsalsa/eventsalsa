// Package eventcheck enforces buf-breaking style compatibility and .choreo parity checks on Go domain events.
package eventcheck

import (
	"fmt"
	"sort"
	"strings"
)

// Diagnostic rule codes emitted by eventcheck.
const (
	CodeEventDeleted     = "EVENT001"
	CodeFieldRemoved     = "EVENT002"
	CodeTypeChange       = "EVENT003"
	CodeVersionMutated   = "EVENT004"
	CodeSpecParityDrift  = "EVENT005"
	CodeEncryptionParity = "EVENT006"
)

// DiscoveryMode controls how eventcheck locates domain event packages on disk and in Git baselines.
type DiscoveryMode string

const (
	// DiscoveryAuto unions sniffed eventmap-gen roots with **/domain/events directories,
	// falling back to non-public **/events directories only when neither exists.
	DiscoveryAuto DiscoveryMode = "auto"
	// DiscoveryEventmapGen restricts discovery strictly to sniffed eventmap-gen directives
	// and generated codec imports without directory-name guessing.
	DiscoveryEventmapGen DiscoveryMode = "eventmap-gen"
)

// Options configures domain event breaking-change and spec-parity verification.
type Options struct {
	Dir                  string
	Against              string
	Specs                string
	Discovery            DiscoveryMode
	SkipEncryptionParity bool
}

// Violation describes one breaking event-schema change or .choreo parity mismatch.
type Violation struct {
	Code    string `json:"code"`
	Rule    string `json:"rule"`
	File    string `json:"file"`
	Module  string `json:"module,omitempty"`
	Event   string `json:"event,omitempty"`
	Field   string `json:"field,omitempty"`
	Message string `json:"message"`
	Line    int    `json:"line"`
	Version int    `json:"version,omitempty"`
}

// String formats v in compiler diagnostic style (file:line: [CODE] message).
func (v Violation) String() string {
	switch {
	case v.File != "" && v.Line > 0:
		return fmt.Sprintf("%s:%d: [%s] %s", v.File, v.Line, v.Code, v.Message)
	case v.File != "":
		return fmt.Sprintf("%s: [%s] %s", v.File, v.Code, v.Message)
	default:
		return fmt.Sprintf("[%s] %s", v.Code, v.Message)
	}
}

// EventInfo represents one discovered Go domain event struct and its persisted JSON wire fields.
type EventInfo struct {
	Module      string
	Name        string
	PackageName string
	File        string
	Fields      []FieldInfo
	Version     int
	Line        int
}

// FieldInfo represents one exported, non-ignored persisted field on a domain event struct.
type FieldInfo struct {
	Name           string
	WireKey        string
	Type           string
	UnderlyingType string
	File           string
	Line           int
	OmitEmpty      bool
	OmitZero       bool
	JSONString     bool
	IsPointer      bool
}

type eventKey struct {
	Module  string
	Name    string
	Version int
}

func (e *EventInfo) key() eventKey {
	return eventKey{
		Module:  e.Module,
		Name:    e.Name,
		Version: e.Version,
	}
}

// CheckDir checks domain events in dir for .choreo spec parity (EVENT005) without a git baseline.
func CheckDir(dir string) ([]Violation, error) {
	return Check(Options{Dir: dir})
}

// Check runs all applicable domain event breaking-change (EVENT001-EVENT004),
// spec-parity (EVENT005), and encryption-codec-parity (EVENT006) checks.
func Check(opts Options) ([]Violation, error) {
	mode, err := normalizeDiscoveryMode(opts.Discovery)
	if err != nil {
		return nil, err
	}

	root := cleanDirPath(opts.Dir)
	headSnap, err := discoverDir(root, mode)
	if err != nil {
		return nil, err
	}

	var violations []Violation

	if strings.TrimSpace(opts.Against) != "" {
		baseSnap, baseErr := loadBaseline(root, opts.Against, headSnap, mode)
		if baseErr != nil {
			return nil, baseErr
		}
		violations = append(violations, compareSnapshots(baseSnap, headSnap)...)
	}

	specViolations, specErr := checkSpecParity(root, opts.Specs, headSnap, opts.SkipEncryptionParity)
	if specErr != nil {
		return nil, specErr
	}
	violations = append(violations, specViolations...)

	sortViolations(violations)
	if violations == nil {
		return []Violation{}, nil
	}
	return violations, nil
}

func normalizeDiscoveryMode(mode DiscoveryMode) (DiscoveryMode, error) {
	switch mode {
	case "", DiscoveryAuto:
		return DiscoveryAuto, nil
	case DiscoveryEventmapGen:
		return DiscoveryEventmapGen, nil
	default:
		return "", fmt.Errorf("kit/eventcheck: unsupported discovery mode %q (want %s or %s)", mode, DiscoveryAuto, DiscoveryEventmapGen)
	}
}

func cleanDirPath(dir string) string {
	trimmed := strings.TrimSpace(dir)
	if trimmed == "" {
		return "."
	}
	return trimmed
}

func sortViolations(items []Violation) {
	sort.Slice(items, func(i, j int) bool {
		if items[i].File != items[j].File {
			return items[i].File < items[j].File
		}
		if items[i].Line != items[j].Line {
			return items[i].Line < items[j].Line
		}
		if items[i].Code != items[j].Code {
			return items[i].Code < items[j].Code
		}
		if items[i].Module != items[j].Module {
			return items[i].Module < items[j].Module
		}
		if items[i].Event != items[j].Event {
			return items[i].Event < items[j].Event
		}
		if items[i].Version != items[j].Version {
			return items[i].Version < items[j].Version
		}
		if items[i].Field != items[j].Field {
			return items[i].Field < items[j].Field
		}
		return items[i].Message < items[j].Message
	})
}
