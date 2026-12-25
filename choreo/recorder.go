package choreo

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"
	"uuid"
)

// EnvRawDir configures multi-process raw JSONL emission when passed to WriteSnapshotOrRaw.
const EnvRawDir = "CHOREO_RAW_DIR"

type traceStateContextKey struct{}

// TraceState carries active distributed trace and causal step context across execution hops.
type TraceState struct {
	TraceID       string
	CurrentStepID string
	FlowKey       string
}

// WithTraceState returns a child context carrying state.
func WithTraceState(ctx context.Context, state TraceState) context.Context {
	if ctx == nil {
		ctx = context.Background()
	}
	return context.WithValue(ctx, traceStateContextKey{}, state)
}

// TraceStateFromContext retrieves active TraceState from ctx when present.
func TraceStateFromContext(ctx context.Context) (TraceState, bool) {
	if ctx == nil {
		return TraceState{}, false
	}
	state, ok := ctx.Value(traceStateContextKey{}).(TraceState)
	return state, ok
}

// WithFlowKey returns a child context with FlowKey set while preserving TraceID and CurrentStepID.
func WithFlowKey(ctx context.Context, flowKey string) context.Context {
	state, _ := TraceStateFromContext(ctx)
	state.FlowKey = flowKey
	return WithTraceState(ctx, state)
}

// FlowKeyFromContext returns the active FlowKey from ctx, or empty string when unset.
func FlowKeyFromContext(ctx context.Context) string {
	state, ok := TraceStateFromContext(ctx)
	if !ok {
		return ""
	}
	return state.FlowKey
}

type recorderConfig struct {
	clock  func() time.Time
	rawDir string
}

// RecorderOption configures a Recorder instance.
type RecorderOption func(*recorderConfig) error

// WithRecorderClock overrides the wall-clock source used when stamping raw spans.
func WithRecorderClock(clock func() time.Time) RecorderOption {
	return func(cfg *recorderConfig) error {
		if clock == nil {
			return errors.New("choreo: recorder clock cannot be nil")
		}
		cfg.clock = clock
		return nil
	}
}

// WithRawDir sets a default directory used by FlushRaw when writing per-process JSONL files.
func WithRawDir(dir string) RecorderOption {
	return func(cfg *recorderConfig) error {
		trimmed := strings.TrimSpace(dir)
		if trimmed == "" {
			return errors.New("choreo: raw directory cannot be empty")
		}
		cfg.rawDir = trimmed
		return nil
	}
}

// Recorder collects thread-safe raw execution spans and cross-layer causal correlations
// inside unit or integration tests.
type Recorder struct {
	clock        func() time.Time
	correlations map[string]string
	traceStates  map[string]TraceState
	rawDir       string
	nodes        []RawNode
	recordErrs   []error
	mu           sync.Mutex
}

// NewRecorder constructs a Recorder configured with opts.
func NewRecorder(opts ...RecorderOption) (*Recorder, error) {
	cfg := recorderConfig{
		clock: func() time.Time { return time.Now().UTC() },
	}
	for i, opt := range opts {
		if opt == nil {
			return nil, fmt.Errorf("choreo: recorder option at index %d cannot be nil", i)
		}
		if err := opt(&cfg); err != nil {
			return nil, err
		}
	}
	return &Recorder{
		clock:        cfg.clock,
		correlations: make(map[string]string),
		traceStates:  make(map[string]TraceState),
		rawDir:       cfg.rawDir,
	}, nil
}

// BoundedContext returns a handle bound to bounded context name bc.
func (r *Recorder) BoundedContext(bc string) *BoundedContext {
	return &BoundedContext{
		recorder: r,
		bc:       strings.TrimSpace(bc),
	}
}

// BindCorrelation stores an opaque causal lookup key mapping to stepID (for example a command ID
// or persisted event ID) without mutating domain metadata. Re-binding an existing key to the same
// stepID is idempotent; binding it to a different stepID preserves the first binding and records an
// error surfaced by Compile.
func (r *Recorder) BindCorrelation(key, stepID string) {
	if r == nil {
		return
	}
	key = strings.TrimSpace(key)
	stepID = strings.TrimSpace(stepID)
	r.mu.Lock()
	defer r.mu.Unlock()
	if key == "" || stepID == "" {
		r.recordErrs = append(r.recordErrs, fmt.Errorf(
			"choreo: BindCorrelation requires non-empty key and stepID (got key=%q, stepID=%q)",
			key, stepID,
		))
		return
	}
	if existing, ok := r.correlations[key]; ok {
		if existing != stepID {
			r.recordErrs = append(r.recordErrs, fmt.Errorf(
				"choreo: conflicting correlation binding for key %q: existing %q != new %q",
				key, existing, stepID,
			))
		}
		return
	}
	r.correlations[key] = stepID
}

// LookupCorrelation retrieves the stepID bound to key, if any.
func (r *Recorder) LookupCorrelation(key string) (string, bool) {
	key = strings.TrimSpace(key)
	if r == nil || key == "" {
		return "", false
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	id, ok := r.correlations[key]
	return id, ok
}

// BindTraceState associates a lookup key (such as an event ID or command ID) with its TraceState
// so background workers re-entering asynchronously preserve flowKey and parent step identity.
// Re-binding an existing key to the same TraceState is idempotent; binding it to a different
// TraceState preserves the first binding and records an error surfaced by Compile.
func (r *Recorder) BindTraceState(key string, state TraceState) {
	if r == nil {
		return
	}
	key = strings.TrimSpace(key)
	r.mu.Lock()
	defer r.mu.Unlock()
	if key == "" {
		r.recordErrs = append(r.recordErrs, errors.New("choreo: BindTraceState requires non-empty key"))
		return
	}
	if existing, ok := r.traceStates[key]; ok {
		if existing != state {
			r.recordErrs = append(r.recordErrs, fmt.Errorf(
				"choreo: conflicting trace state binding for key %q: existing %+v != new %+v",
				key, existing, state,
			))
		}
		return
	}
	r.traceStates[key] = state
}

// LookupTraceState retrieves a previously stored TraceState for key.
func (r *Recorder) LookupTraceState(key string) (TraceState, bool) {
	key = strings.TrimSpace(key)
	if r == nil || key == "" {
		return TraceState{}, false
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	st, ok := r.traceStates[key]
	return st, ok
}

func (r *Recorder) AppendRaw(nodes ...RawNode) {
	if r == nil || len(nodes) == 0 {
		return
	}
	r.mu.Lock()
	for i := range nodes {
		r.nodes = append(r.nodes, cloneRawNode(&nodes[i]))
	}
	r.mu.Unlock()
}

// RawNodes returns a deep copy of all raw nodes recorded so far.
func (r *Recorder) RawNodes() []RawNode {
	if r == nil {
		return nil
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	out := make([]RawNode, len(r.nodes))
	for i := range r.nodes {
		out[i] = cloneRawNode(&r.nodes[i])
	}
	return out
}

// Compile canonicalizes the recorded raw spans into a deterministic Snapshot.
func (r *Recorder) Compile(opts ...CompileOption) (*Snapshot, error) {
	if r == nil {
		return nil, errors.New("choreo: recorder cannot be nil")
	}
	r.mu.Lock()
	errs := slices.Clone(r.recordErrs)
	r.mu.Unlock()
	if len(errs) > 0 {
		return nil, errors.Join(errs...)
	}
	return Canonicalize(r.RawNodes(), opts...)
}

// WriteSnapshot compiles recorded spans and writes the canonical JSON snapshot to path.
func (r *Recorder) WriteSnapshot(path string, opts ...CompileOption) error {
	snap, err := r.Compile(opts...)
	if err != nil {
		return err
	}
	return WriteSnapshotFile(path, snap)
}

// FlushRaw writes raw spans as newline-delimited JSONL inside dir (or CHOREO_RAW_DIR).
func (r *Recorder) FlushRaw(dir string) error {
	if r == nil {
		return errors.New("choreo: recorder cannot be nil")
	}
	target := strings.TrimSpace(dir)
	if target == "" {
		target = r.rawDir
	}
	if target == "" {
		target = strings.TrimSpace(os.Getenv(EnvRawDir))
	}
	if target == "" {
		return errors.New("choreo: raw directory cannot be empty")
	}
	fileName := fmt.Sprintf("choreo-%d-%s.jsonl", os.Getpid(), uuid.New().String()[:8])
	return r.WriteRawFile(filepath.Join(target, fileName))
}

// WriteSnapshotOrRaw writes raw JSONL to CHOREO_RAW_DIR when set, or compiles and writes
// snapshotPath directly otherwise.
func (r *Recorder) WriteSnapshotOrRaw(snapshotPath string, opts ...CompileOption) error {
	if rawDir := strings.TrimSpace(os.Getenv(EnvRawDir)); rawDir != "" {
		return r.FlushRaw(rawDir)
	}
	return r.WriteSnapshot(snapshotPath, opts...)
}

// WriteRawFile serializes r.RawNodes() to path as JSON Lines.
func (r *Recorder) WriteRawFile(path string) error {
	if r == nil {
		return errors.New("choreo: recorder cannot be nil")
	}
	if strings.TrimSpace(path) == "" {
		return errors.New("choreo: raw output path cannot be empty")
	}

	nodes := r.RawNodes()
	var buf strings.Builder
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	for i := range nodes {
		if err := enc.Encode(&nodes[i]); err != nil {
			return fmt.Errorf("encode raw node %s: %w", nodes[i].ID, err)
		}
	}

	return writeSecureFile(path, []byte(buf.String()))
}

func writeSecureFile(path string, data []byte) error {
	clean := filepath.Clean(path)
	// #nosec G703 -- caller-supplied test artifact output path
	//nolint:gosec // G703: caller-supplied test artifact output path
	if mkErr := os.MkdirAll(filepath.Dir(clean), 0o750); mkErr != nil {
		return fmt.Errorf("create output dir: %w", mkErr)
	}
	// #nosec G304,G703 -- caller-supplied test artifact output path
	//nolint:gosec // G304,G703: caller-supplied test artifact output path
	return os.WriteFile(clean, data, 0o600)
}

// RecordError records a tracing invariant violation to be returned by Compile.
// Calling RecordError on a nil Recorder or with a nil error is a no-op.
func (r *Recorder) RecordError(err error) {
	r.recordError(err)
}

func (r *Recorder) recordError(err error) {
	if r == nil || err == nil {
		return
	}
	r.mu.Lock()
	r.recordErrs = append(r.recordErrs, err)
	r.mu.Unlock()
}

func (r *Recorder) appendRawNode(node *RawNode) int {
	r.mu.Lock()
	defer r.mu.Unlock()
	idx := len(r.nodes)
	r.nodes = append(r.nodes, cloneRawNode(node))
	return idx
}

func (r *Recorder) updateRawNodeAt(idx int, node *RawNode) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if idx >= 0 && idx < len(r.nodes) {
		r.nodes[idx] = cloneRawNode(node)
	}
}

// BoundedContext scopes step recording to one domain module / bounded context.
type BoundedContext struct {
	recorder *Recorder
	bc       string
}

// RunInStep executes fn inside a traced causal span anchored on the active TraceState in ctx.
// When b or its Recorder is nil, fn executes with ctx unchanged.
func (b *BoundedContext) RunInStep(
	ctx context.Context,
	step *Step,
	fn func(context.Context) error,
) error {
	if ctx == nil {
		ctx = context.Background()
	}
	if fn == nil {
		return errors.New("choreo: RunInStep callback cannot be nil")
	}
	if b == nil || b.recorder == nil {
		return fn(ctx)
	}
	if step == nil {
		return errors.New("choreo: RunInStep step cannot be nil")
	}

	parent, hasParent := TraceStateFromContext(ctx)
	raw, nextState := b.buildStepRawNode(parent, hasParent, step)
	childCtx := WithTraceState(ctx, nextState)

	// Record initial node before invoking fn so ordering stays clear even before completion,
	// then update this exact slot on normal return, panic, or runtime.Goexit.
	idx := b.recorder.appendRawNode(&raw)

	completed := false
	defer func() {
		if completed {
			return
		}
		r := recover()
		raw.Outcome = OutcomeRejected
		if raw.Error == "" {
			if r == nil {
				raw.Error = "runtime.Goexit"
			} else {
				raw.Error = fmt.Sprint(r)
			}
		}
		b.recorder.updateRawNodeAt(idx, &raw)
		if r != nil {
			panic(r)
		}
	}()

	err := fn(childCtx)
	completed = true
	if err != nil {
		raw.Outcome = OutcomeRejected
		if raw.Error == "" {
			raw.Error = err.Error()
		}
	} else if raw.Outcome == "" {
		raw.Outcome = OutcomeSucceeded
	}
	b.recorder.updateRawNodeAt(idx, &raw)
	return err
}

// RecordStepCtx records a leaf span without wrapping a nested closure and returns both the child
// context carrying the new TraceState and the resolved step ID.
func (b *BoundedContext) RecordStepCtx(ctx context.Context, step *Step) (childCtx context.Context, stepID string) {
	if ctx == nil {
		ctx = context.Background()
	}
	if b == nil || b.recorder == nil {
		return ctx, ""
	}
	if step == nil {
		b.recorder.recordError(errors.New("choreo: RecordStep step cannot be nil"))
		return ctx, ""
	}
	parent, hasParent := TraceStateFromContext(ctx)
	raw, nextState := b.buildStepRawNode(parent, hasParent, step)
	if raw.Outcome == "" {
		raw.Outcome = OutcomeSucceeded
	}
	if step.Outcome == OutcomeSucceeded && strings.TrimSpace(step.Error) != "" {
		b.recorder.recordError(fmt.Errorf(
			"choreo: step %q (%s/%s) cannot have OutcomeSucceeded with non-empty error %q",
			raw.ID, b.bc, raw.Name, raw.Error,
		))
	}
	b.recorder.appendRawNode(&raw)
	return WithTraceState(ctx, nextState), raw.ID
}

// RecordStep records a leaf span and returns its minted or preserved step ID.
func (b *BoundedContext) RecordStep(ctx context.Context, step *Step) string {
	_, id := b.RecordStepCtx(ctx, step)
	return id
}

func (b *BoundedContext) buildStepRawNode(parent TraceState, hasParent bool, step *Step) (RawNode, TraceState) {
	stepID := resolveStepID(step.StepID)
	traceID := resolveTraceID(parent, hasParent)
	parentID := resolveStepParentID(parent, hasParent, step.ParentID)
	flowKey := resolveStepFlowKey(parent, hasParent, step.FlowKey)

	ts := strings.TrimSpace(step.Timestamp)
	if ts == "" {
		ts = b.recorder.clock().UTC().Format(time.RFC3339Nano)
	}

	outcome := step.Outcome
	if outcome == "" && strings.TrimSpace(step.Error) != "" {
		outcome = OutcomeRejected
	}

	var meta map[string]any
	if len(step.Metadata) > 0 {
		meta = maps.Clone(step.Metadata)
	}

	raw := RawNode{
		Metadata:     meta,
		ID:           stepID,
		ParentID:     parentID,
		TraceID:      traceID,
		FlowKey:      flowKey,
		Actor:        strings.TrimSpace(step.Actor),
		External:     strings.TrimSpace(step.External),
		BC:           b.bc,
		Kind:         step.Kind,
		Name:         step.Name,
		Timestamp:    ts,
		Contract:     step.Contract,
		Mapping:      step.Mapping,
		BoundaryRole: step.BoundaryRole,
		ReadModel:    step.ReadModel,
		Operation:    step.Operation,
		Delivery:     step.Delivery,
		Outcome:      outcome,
		Error:        step.Error,
	}

	nextState := TraceState{
		TraceID:       traceID,
		CurrentStepID: stepID,
		FlowKey:       flowKey,
	}
	return raw, nextState
}

func resolveStepID(rawID string) string {
	if id := strings.TrimSpace(rawID); id != "" {
		return id
	}
	return uuid.New().String()
}

func resolveTraceID(parent TraceState, hasParent bool) string {
	if hasParent && parent.TraceID != "" {
		return parent.TraceID
	}
	return uuid.New().String()
}

func resolveStepParentID(parent TraceState, hasParent bool, rawParent string) string {
	if p := strings.TrimSpace(rawParent); p != "" {
		return p
	}
	if hasParent {
		return parent.CurrentStepID
	}
	return ""
}

func resolveStepFlowKey(parent TraceState, hasParent bool, rawFlow string) string {
	if f := strings.TrimSpace(rawFlow); f != "" {
		return f
	}
	if hasParent {
		return parent.FlowKey
	}
	return ""
}

func cloneRawNode(n *RawNode) RawNode {
	if n == nil {
		return RawNode{}
	}
	cp := *n
	if n.Metadata != nil {
		cp.Metadata = maps.Clone(n.Metadata)
	}
	if n.Actors != nil {
		cp.Actors = slices.Clone(n.Actors)
	}
	if n.Externals != nil {
		cp.Externals = slices.Clone(n.Externals)
	}
	return cp
}

// ReadRawDir loads and merges all *.jsonl files from dir in sorted filename order.
func ReadRawDir(dir string) ([]RawNode, error) {
	if strings.TrimSpace(dir) == "" {
		return nil, errors.New("choreo: raw directory path cannot be empty")
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, fmt.Errorf("read raw dir %s: %w", dir, err)
	}
	var files []string
	for _, entry := range entries {
		if !entry.IsDir() && strings.HasSuffix(entry.Name(), ".jsonl") {
			files = append(files, entry.Name())
		}
	}
	sort.Strings(files)

	var out []RawNode
	for _, name := range files {
		fileNodes, readErr := ReadRawFile(filepath.Join(dir, name))
		if readErr != nil {
			return nil, readErr
		}
		out = append(out, fileNodes...)
	}
	return out, nil
}

// ReadRawFile parses a newline-delimited JSONL file into RawNode slices.
func ReadRawFile(path string) ([]RawNode, error) {
	// #nosec G304 -- caller-supplied test raw trace file path
	//nolint:gosec // G304: caller-supplied test raw trace file path
	f, err := os.Open(path)
	if err != nil {
		return nil, fmt.Errorf("open raw file %s: %w", path, err)
	}
	defer func() { _ = f.Close() }()

	var out []RawNode
	scanner := bufio.NewScanner(f)
	scanner.Buffer(make([]byte, 0, 64*1024), 4*1024*1024)
	for lineNo := 1; scanner.Scan(); lineNo++ {
		line := strings.TrimSpace(scanner.Text())
		if line == "" {
			continue
		}
		var n RawNode
		if unmErr := json.Unmarshal([]byte(line), &n); unmErr != nil {
			return nil, fmt.Errorf("decode %s line %d: %w", path, lineNo, unmErr)
		}
		out = append(out, n)
	}
	if scanErr := scanner.Err(); scanErr != nil {
		return nil, fmt.Errorf("scan %s: %w", path, scanErr)
	}
	return out, nil
}

// WriteSnapshotFile writes snap cleanly to path as indented deterministic JSON.
func WriteSnapshotFile(path string, snap *Snapshot) error {
	if snap == nil {
		return errors.New("choreo: snapshot cannot be nil")
	}
	if strings.TrimSpace(path) == "" {
		return errors.New("choreo: snapshot output path cannot be empty")
	}

	raw, err := json.MarshalIndent(snap, "", "  ")
	if err != nil {
		return fmt.Errorf("marshal snapshot: %w", err)
	}
	raw = append(raw, '\n')
	return writeSecureFile(path, raw)
}

// ReadSnapshotFile decodes and validates a serialized choreography-trace.json snapshot from path.
func ReadSnapshotFile(path string) (*Snapshot, error) {
	// #nosec G304 -- caller-supplied snapshot file path
	//nolint:gosec // G304: caller-supplied snapshot file path
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("read snapshot %s: %w", path, err)
	}
	var snap Snapshot
	if unmErr := json.Unmarshal(data, &snap); unmErr != nil {
		return nil, fmt.Errorf("decode snapshot %s: %w", path, unmErr)
	}
	if valErr := validateSnapshot(&snap); valErr != nil {
		return nil, fmt.Errorf("invalid snapshot %s: %w", path, valErr)
	}
	return &snap, nil
}

func validateSnapshot(snap *Snapshot) error {
	if snap == nil {
		return errors.New("snapshot cannot be nil")
	}
	if strings.TrimSpace(snap.Version) != SnapshotVersion {
		return fmt.Errorf("unsupported version %q (want %q)", snap.Version, SnapshotVersion)
	}
	if err := validateSnapshotNodes(snap.Nodes); err != nil {
		return err
	}
	if err := validateSnapshotEdges(snap.Edges); err != nil {
		return err
	}
	return validateSnapshotFlows(snap.Flows)
}

func validateSnapshotNodes(nodes []Node) error {
	seenIDs := make(map[string]struct{}, len(nodes))
	for i := range nodes {
		n := &nodes[i]
		id := strings.TrimSpace(n.ID)
		if id == "" {
			return fmt.Errorf("nodes[%d]: id cannot be empty", i)
		}
		if _, dup := seenIDs[id]; dup {
			return fmt.Errorf("nodes[%d]: duplicate id %q", i, id)
		}
		seenIDs[id] = struct{}{}
		if strings.TrimSpace(n.TraceID) == "" {
			return fmt.Errorf("nodes[%d] (%q): traceId cannot be empty", i, id)
		}
		if !validNodeKind(n.Kind) {
			return fmt.Errorf("nodes[%d] (%q): invalid kind %q", i, id, n.Kind)
		}
	}
	return nil
}

func validateSnapshotEdges(edges []Edge) error {
	for i := range edges {
		e := &edges[i]
		if strings.TrimSpace(e.From) == "" {
			return fmt.Errorf("edges[%d]: from cannot be empty", i)
		}
		if strings.TrimSpace(e.To) == "" {
			return fmt.Errorf("edges[%d]: to cannot be empty", i)
		}
		if strings.TrimSpace(e.TraceID) == "" {
			return fmt.Errorf("edges[%d]: traceId cannot be empty", i)
		}
	}
	return nil
}

func validateSnapshotFlows(flows []Flow) error {
	for i := range flows {
		f := &flows[i]
		if strings.TrimSpace(f.TraceID) == "" {
			return fmt.Errorf("flows[%d]: traceId cannot be empty", i)
		}
		if strings.TrimSpace(f.AnchorNodeID) == "" {
			return fmt.Errorf("flows[%d]: anchorNodeId cannot be empty", i)
		}
		if !validNodeKind(f.Kind) {
			return fmt.Errorf("flows[%d]: invalid kind %q", i, f.Kind)
		}
		if strings.TrimSpace(f.Name) == "" {
			return fmt.Errorf("flows[%d]: name cannot be empty", i)
		}
		if !validOutcome(f.Outcome) {
			return fmt.Errorf("flows[%d]: invalid outcome %q", i, f.Outcome)
		}
	}
	return nil
}

func validNodeKind(kind NodeKind) bool {
	switch kind {
	case KindCommand, KindEvent, KindPolicy, KindProjection, KindExternal, KindBoundary:
		return true
	default:
		return false
	}
}

func validOutcome(outcome Outcome) bool {
	return outcome == OutcomeSucceeded || outcome == OutcomeRejected
}
