// Package speccheck validates the structure and Markdown hygiene of specs/ bundles.
package speccheck

import "fmt"

// Level controls how strictly Check validates a specs/ directory.
type Level string

const (
	// LevelStrict enforces the complete specs/ bundle layout, context parity, and anti-orphan links.
	LevelStrict Level = "strict"
	// LevelLoose relaxes .choreo layout, per-context domain.md, Open Decisions, and non-living-section heading checks while enforcing Markdown allowlist and link hygiene.
	LevelLoose Level = "loose"
)

// ParseLevel normalizes a CLI strictness level string (empty defaults to LevelStrict).
func ParseLevel(raw string) (Level, error) {
	switch Level(raw) {
	case "", LevelStrict:
		return LevelStrict, nil
	case LevelLoose:
		return LevelLoose, nil
	default:
		return "", fmt.Errorf("kit/speccheck: unsupported -level %q (want strict or loose)", raw)
	}
}

// Diagnostic rule codes emitted by speccheck.
const (
	CodeDisallowedPath   = "SPEC001"
	CodeOpenDecisions    = "SPEC002"
	CodeBrokenOrOrphan   = "SPEC003"
	CodeContextMismatch  = "SPEC004"
	CodeNonLivingHeading = "SPEC006"
)

// Options configures specs/ structural and Markdown hygiene checks.
type Options struct {
	Dir   string
	Specs string
	Level Level
}

// Violation describes one structural or Markdown hygiene issue in specs/.
type Violation struct {
	Code    string `json:"code"`
	Rule    string `json:"rule"`
	File    string `json:"file"`
	Context string `json:"context,omitempty"`
	Message string `json:"message"`
	Line    int    `json:"line,omitempty"`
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
