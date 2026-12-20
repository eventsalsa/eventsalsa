package choreo

import (
	"slices"
	"sort"
	"strings"
)

// SnapshotVersion identifies the canonical choreography snapshot schema version.
const SnapshotVersion = "1"

// DefaultCanonicalTimestamp normalizes runtime timestamps during deterministic compilation.
const DefaultCanonicalTimestamp = "1970-01-01T00:00:00.000Z"

// DefaultMaxCausalDepth guards snapshot compilation against cyclic parent-child chains.
const DefaultMaxCausalDepth = 64

// NodeKind identifies an Event Storming element inside a choreography snapshot.
type NodeKind string

const (
	// KindCommand represents a domain command intention handled by a bounded context.
	KindCommand NodeKind = "command"
	// KindEvent represents an emitted or persisted domain fact.
	KindEvent NodeKind = "event"
	// KindPolicy represents an automated reaction or saga policy subscribing to an event or integration contract.
	KindPolicy NodeKind = "policy"
	// KindProjection represents a read-model update triggered by an event.
	KindProjection NodeKind = "projection"
	// KindExternal represents an external system or third-party gateway outside domain bounded contexts.
	KindExternal NodeKind = "external"
	// KindBoundary represents an integration contract emission, outbound ACL, or inbound ACL.
	KindBoundary NodeKind = "boundary"
)

// BoundaryRole refines KindBoundary nodes into contract publishing vs. ACL translation roles.
type BoundaryRole string

const (
	// BoundaryOutboundACL translates internal domain state/events onto an outbound contract.
	BoundaryOutboundACL BoundaryRole = "outbound-acl"
	// BoundaryInboundACL translates an external message/contract into a module command or policy.
	BoundaryInboundACL BoundaryRole = "inbound-acl"
	// BoundaryIntegrationEvent publishes a versioned domain integration contract outward.
	BoundaryIntegrationEvent BoundaryRole = "integration-event"
)

// Outcome represents the terminal execution result recorded for a step or flow.
type Outcome string

const (
	// OutcomeSucceeded indicates the step or flow completed without error or rejection.
	OutcomeSucceeded Outcome = "succeeded"
	// OutcomeRejected indicates a permanent failure, validation error, or domain rejection.
	OutcomeRejected Outcome = "rejected"
)

const (
	// DeliveryInline marks a projector executing synchronously within the write transaction.
	DeliveryInline = "inline"
	// DeliveryAsync marks a projector executing asynchronously via a consumer daemon.
	DeliveryAsync = "async"
)

// Step describes a single execution span supplied to BoundedContext.RunInStep or RecordStepCtx.
type Step struct {
	Metadata         map[string]any
	Timestamp        string
	StepID           string
	ParentID         string
	FallbackParentID string
	FlowKey          string
	Actor            string
	External         string
	Kind             NodeKind
	Name             string
	Contract         string
	Mapping          string
	BoundaryRole     BoundaryRole
	ReadModel        string
	Operation        string
	Delivery         string
	Outcome          Outcome
	Error            string
	PublicCommand    bool
}

// RawNode stores an uncanonicalized execution span emitted at test runtime or loaded from JSONL.
type RawNode struct {
	Metadata         map[string]any `json:"metadata,omitempty"`
	ID               string         `json:"id"`
	ParentID         string         `json:"parentId,omitempty"`
	FallbackParentID string         `json:"fallbackParentId,omitempty"`
	TraceID          string         `json:"traceId"`
	FlowKey          string         `json:"flowKey,omitempty"`
	Actor            string         `json:"actor,omitempty"`
	External         string         `json:"external,omitempty"`
	BC               string         `json:"bc"`
	Kind             NodeKind       `json:"kind"`
	Name             string         `json:"name"`
	Timestamp        string         `json:"timestamp,omitempty"`
	Contract         string         `json:"contract,omitempty"`
	Mapping          string         `json:"mapping,omitempty"`
	BoundaryRole     BoundaryRole   `json:"boundaryRole,omitempty"`
	ReadModel        string         `json:"readModel,omitempty"`
	Operation        string         `json:"operation,omitempty"`
	Delivery         string         `json:"delivery,omitempty"`
	Outcome          Outcome        `json:"outcome,omitempty"`
	Error            string         `json:"error,omitempty"`
	Actors           []string       `json:"actors,omitempty"`
	Externals        []string       `json:"externals,omitempty"`
	PublicCommand    bool           `json:"publicCommand,omitempty"`
}

// Node represents a canonicalized Event Storming node inside a Snapshot.
type Node struct {
	Metadata      map[string]any `json:"metadata,omitempty"`
	ID            string         `json:"id"`
	ParentID      string         `json:"parentId,omitempty"`
	TraceID       string         `json:"traceId"`
	FlowKey       string         `json:"flowKey,omitempty"`
	Actor         string         `json:"actor,omitempty"`
	External      string         `json:"external,omitempty"`
	BC            string         `json:"bc"`
	Kind          NodeKind       `json:"kind"`
	Name          string         `json:"name"`
	Timestamp     string         `json:"timestamp"`
	Contract      string         `json:"contract,omitempty"`
	Mapping       string         `json:"mapping,omitempty"`
	BoundaryRole  BoundaryRole   `json:"boundaryRole,omitempty"`
	ReadModel     string         `json:"readModel,omitempty"`
	Operation     string         `json:"operation,omitempty"`
	Delivery      string         `json:"delivery,omitempty"`
	Outcome       Outcome        `json:"outcome,omitempty"`
	Error         string         `json:"error,omitempty"`
	Actors        []string       `json:"actors,omitempty"`
	Externals     []string       `json:"externals,omitempty"`
	PublicCommand bool           `json:"publicCommand,omitempty"`
}

// Edge represents a directed causal transition from ParentID (From) to Node.ID (To).
type Edge struct {
	From    string `json:"from"`
	To      string `json:"to"`
	TraceID string `json:"traceId"`
}

// Flow summarizes an end-to-end choreography trace anchored at a public root command.
type Flow struct {
	TraceID      string   `json:"traceId"`
	AnchorNodeID string   `json:"anchorNodeId"`
	FlowKey      string   `json:"flowKey,omitempty"`
	Actor        string   `json:"actor,omitempty"`
	External     string   `json:"external,omitempty"`
	BC           string   `json:"bc"`
	Kind         NodeKind `json:"kind"`
	Name         string   `json:"name"`
	Outcome      Outcome  `json:"outcome"`
	Error        string   `json:"error,omitempty"`
	NodeCount    int      `json:"nodeCount"`
}

// EffectiveActors returns the sorted, deduplicated list of actors attached to n (combining
// single-trace Actor and spec/collapsed Actors).
func (n *Node) EffectiveActors() []string {
	if n == nil {
		return nil
	}
	return collectUniqueNames(n.Actor, n.Actors)
}

// EffectiveExternals returns the sorted, deduplicated list of initiating external systems
// attached to n (combining single-trace External and spec/collapsed Externals).
func (n *Node) EffectiveExternals() []string {
	if n == nil {
		return nil
	}
	return collectUniqueNames(n.External, n.Externals)
}

// NormalizeActors appends trimmed unique actor names onto dst preserving deterministic sort order.
func NormalizeActors(actors ...string) []string {
	return normalizeUniqueNames(actors...)
}

// NormalizeExternals returns trimmed unique external system names in deterministic sort order.
func NormalizeExternals(externals ...string) []string {
	return normalizeUniqueNames(externals...)
}

func collectUniqueNames(primary string, extra []string) []string {
	seen := make(map[string]struct{}, 1+len(extra))
	add := func(raw string) {
		trimmed := strings.TrimSpace(raw)
		if trimmed != "" {
			seen[trimmed] = struct{}{}
		}
	}
	add(primary)
	for _, item := range extra {
		add(item)
	}
	if len(seen) == 0 {
		return nil
	}
	out := make([]string, 0, len(seen))
	for item := range seen {
		out = append(out, item)
	}
	sort.Strings(out)
	return out
}

func normalizeUniqueNames(items ...string) []string {
	var out []string
	for _, raw := range items {
		trimmed := strings.TrimSpace(raw)
		if trimmed != "" && !slices.Contains(out, trimmed) {
			out = append(out, trimmed)
		}
	}
	sort.Strings(out)
	return out
}

// Snapshot is the canonical, deterministic choreography graph serialized to choreography-trace.json.
type Snapshot struct {
	Version     string `json:"version"`
	GeneratedAt string `json:"generatedAt"`
	Nodes       []Node `json:"nodes"`
	Edges       []Edge `json:"edges"`
	Flows       []Flow `json:"flows"`
}

var volatileMetadataKeys = map[string]bool{
	"commandId":      true,
	"command_id":     true,
	"eventId":        true,
	"event_id":       true,
	"streamID":       true,
	"stream_id":      true,
	"messageId":      true,
	"message_id":     true,
	"traceId":        true,
	"trace_id":       true,
	"causationId":    true,
	"causation_id":   true,
	"correlationId":  true,
	"correlation_id": true,
	"_choreo_flow":   true,
}

// IsVolatileMetadataKey reports whether key is a runtime-generated correlation or identifier
// metadata field excluded from canonical sorting signatures and semantic diffs.
func IsVolatileMetadataKey(key string) bool {
	return volatileMetadataKeys[key]
}
