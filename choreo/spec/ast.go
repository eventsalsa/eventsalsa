// Package spec parses, formats, compiles, and verifies .choreo Event Storming specifications.
package spec

import (
	"fmt"

	"eventsalsa.dev/choreo"
)

// Severity identifies the diagnostic level for parser and lint findings.
type Severity string

const (
	// SeverityError marks a structural or semantic failure that blocks compilation or verification.
	SeverityError Severity = "error"
	// SeverityWarning marks a domain hygiene or versioning concern.
	SeverityWarning Severity = "warning"
)

// Position locates a byte offset inside a source file using 1-based line and column indices.
type Position struct {
	Offset int `json:"offset"`
	Line   int `json:"line"`
	Column int `json:"column"`
}

// Span covers a half-open source range [Start, End) inside a single file.
type Span struct {
	File  string   `json:"file,omitempty"`
	Start Position `json:"start"`
	End   Position `json:"end"`
}

// Contains reports whether line and column (1-based) fall within s.
func (s Span) Contains(line, col int) bool {
	if line < s.Start.Line || line > s.End.Line {
		return false
	}
	if line == s.Start.Line && col < s.Start.Column {
		return false
	}
	if line == s.End.Line && col > s.End.Column {
		return false
	}
	return true
}

// String formats s as file:line:col when positioned.
func (s Span) String() string {
	if s.File == "" {
		return fmt.Sprintf("%d:%d", s.Start.Line, s.Start.Column)
	}
	return fmt.Sprintf("%s:%d:%d", s.File, s.Start.Line, s.Start.Column)
}

// Diagnostic reports a parser or lint finding with source location.
type Diagnostic struct {
	Code     string   `json:"code"`
	Severity Severity `json:"severity"`
	Message  string   `json:"message"`
	Span     Span     `json:"span"`
}

// String formats d in standard compiler style (file:line:col: severity [CODE] message).
func (d Diagnostic) String() string {
	return fmt.Sprintf("%s: %s [%s] %s", d.Span.String(), d.Severity, d.Code, d.Message)
}

// Comment holds a preserved single-line or block comment.
type Comment struct {
	Text  string
	Span  Span
	Block bool
}

// IdentRef references an unqualified symbol identifier inside a bounded context.
type IdentRef struct {
	Name string
	Span Span
}

// QualifiedRef references a symbol qualified by bounded context (<context>.<name>).
type QualifiedRef struct {
	Context string
	Name    string
	Span    Span
}

// ContractRef references a published integration contract identifier.
type ContractRef struct {
	ID   string
	Span Span
}

// File holds the parsed AST of one .choreo source file.
type File struct {
	Path      string
	Contexts  []*ContextDecl
	Scenarios []*ScenarioDecl
	Comments  []Comment
}

// ActorDecl models an external human or partner role dispatching entry commands within a context.
type ActorDecl struct {
	Dispatches     []IdentRef
	Context        string
	Name           string
	NameSpan       Span
	DispatchesSpan Span
	Span           Span
}

// ExternalDispatchRule binds an external system to an inbound command and optional inbound ACL label.
type ExternalDispatchRule struct {
	Command IdentRef
	ViaACL  string
	Span    Span
}

// ExternalDecl declares a context-scoped external system (Event Storming pink sticky) called via async
// outbound adapters or pushing inbound webhooks via optional ACL boundaries.
type ExternalDecl struct {
	Dispatches     []ExternalDispatchRule
	Context        string
	Name           string
	NameSpan       Span
	DispatchesSpan Span
	Span           Span
}

// ContextDecl declares or extends one bounded context.
type ContextDecl struct {
	Actors      []*ActorDecl
	Externals   []*ExternalDecl
	Aggregates  []*AggregateDecl
	Projections []*ProjectionDecl
	Contracts   []*ContractDecl
	Events      []*EventDecl
	Commands    []*CommandDecl
	Reactions   []*ReactionDecl
	Policies    []*PolicyDecl
	Name        string
	NameSpan    Span
	Span        Span
}

// AggregateDecl models an event-sourced aggregate stream and storage traits.
type AggregateDecl struct {
	Context       string
	Name          string
	Partition     string
	NameSpan      Span
	Span          Span
	SnapshotSpan  Span
	PartitionSpan Span
	SnapshotEvery int
}

// ProjectionSideEffect captures forbidden side-effect or cross-context
// statements parsed inside a projection block so lint can report CHOREO004
// and the formatter can preserve them without dropping code.
type ProjectionSideEffect struct {
	Targets   []IdentRef
	Statement string
	CrossBC   string
	Event     string
	Publish   PublishRule
	Span      Span
	InOnBlock bool
}

// ProjectionDecl declares an inline or asynchronous read-model projection.
type ProjectionDecl struct {
	On                []IdentRef
	SideEffects       []ProjectionSideEffect
	Context           string
	Name              string
	Table             string
	Delivery          string
	Operation         string
	NameSpan          Span
	Span              Span
	TableSpan         Span
	DeliverySpan      Span
	OperationSpan     Span
	OnSpan            Span
	OnBlockSpan       Span
	ExplicitTable     bool
	ExplicitDelivery  bool
	ExplicitOperation bool
}

// EncryptLifecycle classifies how an @encrypt field's Data Encryption Key (DEK) is managed.
type EncryptLifecycle string

const (
	// EncryptErasable marks personal data protected with a non-rotatable subject-scoped DEK erased via DestroyKeys.
	EncryptErasable EncryptLifecycle = "erasable"
	// EncryptRotatable marks operational secrets or credentials protected with a rotatable DEK via RotateKey/RewrapKeys.
	EncryptRotatable EncryptLifecycle = "rotatable"
)

// EncryptSpec captures an @encrypt(erasable|rotatable [, by: <field>]) field attribute.
type EncryptSpec struct {
	Lifecycle     EncryptLifecycle
	ByField       string
	Span          Span
	LifecycleSpan Span
	ByFieldSpan   Span
}

// FieldDecl declares a typed schema field with optional encryption and nullability traits.
type FieldDecl struct {
	Encrypt  *EncryptSpec
	Name     string
	Type     string
	NameSpan Span
	Span     Span
	Optional bool
	Nullable bool
}

// ContractDecl declares an outbound integration event contract owned by a context.
type ContractDecl struct {
	Fields          []FieldDecl
	Context         string
	ID              string
	DisplayName     string
	NameSpan        Span
	DisplayNameSpan Span
	FieldsSpan      Span
	Span            Span
	Deprecated      bool
}

// EventDecl declares a versioned domain event emitted by an aggregate command.
type EventDecl struct {
	Fields         []FieldDecl
	Context        string
	Name           string
	NameSpan       Span
	Aggregate      IdentRef
	AggregateSpan  Span
	FieldsSpan     Span
	Span           Span
	Version        int
	UpcastsVersion int
	Frozen         bool
}

// CallRule binds an automated policy rule to an outbound external system call via an optional ACL.
type CallRule struct {
	External IdentRef
	ViaACL   string
	Span     Span
}

// CommandDecl declares a command intention, its aggregate, rejections, and emitted events.
type CommandDecl struct {
	SideEffects   []CallRule
	Rejects       []string
	Emits         []IdentRef
	Context       string
	Name          string
	NameSpan      Span
	Aggregate     IdentRef
	AggregateSpan Span
	RejectsSpan   Span
	EmitsSpan     Span
	Span          Span
}

// PublishRule links a domain reaction to an integration contract via an outbound ACL name
// and an optional declarative guard condition.
type PublishRule struct {
	ViaACL   string
	When     string
	Contract ContractRef
	WhenSpan Span
	Span     Span
}

// ReactionDecl binds projections, outbound contract publications, and internal policies to a domain event.
type ReactionDecl struct {
	Projects     []IdentRef
	Publishes    []PublishRule
	Triggers     []IdentRef
	Context      string
	Event        IdentRef
	ProjectsSpan Span
	TriggersSpan Span
	Span         Span
}

// PolicyEventRule subscribes a policy directly to a local domain event in the same bounded context.
type PolicyEventRule struct {
	Dispatches     []IdentRef
	Calls          []CallRule
	Event          IdentRef
	When           string
	WhenSpan       Span
	DispatchesSpan Span
	CallsSpan      Span
	Span           Span
}

// PolicyContractRule subscribes a policy to an external integration contract via an inbound ACL.
type PolicyContractRule struct {
	Dispatches     []IdentRef
	Calls          []CallRule
	ViaACL         string
	When           string
	Contract       ContractRef
	WhenSpan       Span
	DispatchesSpan Span
	CallsSpan      Span
	Span           Span
}

// PolicyDecl declares an automated domain reaction policy dispatching follow-up commands
// or calling external systems asynchronously.
type PolicyDecl struct {
	Dispatches     []IdentRef
	Calls          []CallRule
	EventRules     []PolicyEventRule
	ContractRules  []PolicyContractRule
	Context        string
	Name           string
	NameSpan       Span
	DispatchesSpan Span
	CallsSpan      Span
	Span           Span
}

// StepRuleKind classifies a downstream rule inside a scenario step block.
type StepRuleKind uint8

const (
	// StepRuleEmits selects emitted domain event(s) for a downstream command.
	StepRuleEmits StepRuleKind = iota
	// StepRuleRejected marks a downstream command, policy, or external call as rejected.
	StepRuleRejected
	// StepRuleNoop marks a downstream command as succeeding with zero emitted events.
	StepRuleNoop
	// StepRuleWhen activates a guarded policy or event publish rule by its guard label.
	StepRuleWhen
)

// StepRule configures a downstream command, policy, or external system inside a scenario step.
type StepRule struct {
	Emits      []IdentRef
	When       string
	Target     QualifiedRef
	WhenSpan   Span
	TargetSpan Span
	Span       Span
	Kind       StepRuleKind
}

// ScenarioStep declares one command-rooted trace expectation inside a scenario.
type ScenarioStep struct {
	Context       string
	Rules         []StepRule
	Emits         []IdentRef
	Outcome       choreo.Outcome
	Actor         IdentRef
	External      IdentRef
	Command       QualifiedRef
	InitiatorSpan Span
	EmitsSpan     Span
	Span          Span
	Noop          bool
	ExplicitEmits bool
	HasBody       bool
}

// ScenarioDecl groups named choreography steps for visualization and conformance verification.
type ScenarioDecl struct {
	Steps    []*ScenarioStep
	FlowKey  string
	NameSpan Span
	Span     Span
}

// MergedContext holds all merged declarations for one bounded context across workspace files.
type MergedContext struct {
	Name        string
	Actors      []*ActorDecl
	Externals   []*ExternalDecl
	Aggregates  []*AggregateDecl
	Projections []*ProjectionDecl
	Contracts   []*ContractDecl
	Events      []*EventDecl
	Commands    []*CommandDecl
	Reactions   []*ReactionDecl
	Policies    []*PolicyDecl
	Spans       []Span
	NameSpans   []Span
}

// Workspace represents a parsed multi-file or single-file .choreo choreography specification.
type Workspace struct {
	Contexts  map[string]*MergedContext
	RootDir   string
	Files     []*File
	Scenarios []*ScenarioDecl
}
