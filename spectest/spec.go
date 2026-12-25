// Package spectest provides a zero-database, sub-millisecond BDD Given/When/Then
// specification harness for testing pure Go decision and state-evolution functions.
package spectest

import (
	"errors"
	"path/filepath"
	"reflect"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
)

// Spec defines the initial state factory and evolution function for a stream specification.
type Spec[S any, E any] struct {
	t       testing.TB
	initial func(streamID string) S
	evolve  func(state S, event E) S
}

// GivenSpec holds historical events folded prior to executing a command under test.
type GivenSpec[S any, E any] struct {
	spec   *Spec[S, E]
	events []E
}

// Outcome captures the emitted events, folded post-command state, or returned error
// from executing When, exposing fluent assertions.
// Every Outcome must have at least one Then* assertion called on it before test cleanup;
// otherwise the test fails during Cleanup unless it has already failed or been skipped.
type Outcome[S any, E any] struct {
	t        testing.TB
	err      error
	state    S
	events   []E
	asserted atomic.Bool
}

// For creates a new specification harness for state type S and event type E.
func For[S any, E any](
	t testing.TB,
	initial func(streamID string) S,
	evolve func(state S, event E) S,
) *Spec[S, E] {
	if t == nil {
		panic("spectest: testing.TB cannot be nil")
	}
	t.Helper()
	if initial == nil {
		t.Fatal("spectest: initial func cannot be nil")
	}
	if evolve == nil {
		t.Fatal("spectest: evolve func cannot be nil")
	}

	return &Spec[S, E]{
		t:       t,
		initial: initial,
		evolve:  evolve,
	}
}

// Given prepares historical events that are folded before running When.
// The input slice is cloned so later mutations by the caller do not affect subsequent When calls.
func (s *Spec[S, E]) Given(events ...E) *GivenSpec[S, E] {
	return &GivenSpec[S, E]{
		spec:   s,
		events: slices.Clone(events),
	}
}

// When runs a typed command function against an empty stream (no Given history) using
// Go 1.27 generic methods, returning an Outcome for assertion.
// It fails immediately via t.Fatal if streamID is blank or decide is nil.
// The returned Outcome registers a t.Cleanup check that fails the test if no Then* assertion runs.
func (s *Spec[S, E]) When[C any](
	streamID string,
	cmd C,
	decide func(state S, cmd C) ([]E, error),
) *Outcome[S, E] {
	s.t.Helper()
	return executeWhen(s, nil, streamID, cmd, decide)
}

// When folds Given events from initial(streamID), executes decide(state, cmd), and
// folds any newly emitted events into the resulting state using Go 1.27 generic methods.
// It fails immediately via t.Fatal if streamID is blank or decide is nil.
// The returned Outcome registers a t.Cleanup check that fails the test if no Then* assertion runs.
func (g *GivenSpec[S, E]) When[C any](
	streamID string,
	cmd C,
	decide func(state S, cmd C) ([]E, error),
) *Outcome[S, E] {
	g.spec.t.Helper()
	return executeWhen(g.spec, g.events, streamID, cmd, decide)
}

// executeWhen is called directly by Spec.When and GivenSpec.When so runtime.Caller(2)
// consistently identifies the caller site of When.
func executeWhen[S any, E any, C any](
	spec *Spec[S, E],
	history []E,
	streamID string,
	cmd C,
	decide func(state S, cmd C) ([]E, error),
) *Outcome[S, E] {
	spec.t.Helper()
	if strings.TrimSpace(streamID) == "" {
		spec.t.Fatal("spectest: streamID cannot be empty")
	}
	if decide == nil {
		spec.t.Fatal("spectest: decide func cannot be nil")
	}

	_, file, line, hasCaller := runtime.Caller(2)
	caller := "unknown caller"
	if hasCaller {
		caller = filepath.Base(file) + ":" + strconv.Itoa(line)
	}

	state := spec.initial(streamID)
	for i := range history {
		state = spec.evolve(state, history[i])
	}

	emitted, err := decide(state, cmd)
	if err == nil {
		for i := range emitted {
			state = spec.evolve(state, emitted[i])
		}
	}

	o := &Outcome[S, E]{
		t:      spec.t,
		events: emitted,
		state:  state,
		err:    err,
	}
	o.t.Cleanup(func() {
		if o.asserted.Load() || o.t.Failed() || o.t.Skipped() {
			return
		}
		o.t.Errorf("spectest: unasserted Outcome from When at %s; call a Then* assertion method", caller)
	})
	return o
}

// Then asserts that When succeeded and emitted the exact events in want (or zero events when want is empty).
func (o *Outcome[S, E]) Then(want ...E) *Outcome[S, E] {
	o.asserted.Store(true)
	o.t.Helper()
	if o.err != nil {
		o.t.Fatalf("spectest: unexpected error: %v", o.err)
	}
	if len(want) == 0 {
		if len(o.events) != 0 {
			o.t.Fatalf("spectest: expected no events, got %#v", o.events)
		}
		return o
	}
	if !reflect.DeepEqual(o.events, want) {
		o.t.Fatalf("spectest: events mismatch\n got: %#v\nwant: %#v", o.events, want)
	}
	return o
}

// ThenNoEvents asserts that When succeeded without emitting any events.
func (o *Outcome[S, E]) ThenNoEvents() *Outcome[S, E] {
	o.asserted.Store(true)
	o.t.Helper()
	if o.err != nil {
		o.t.Fatalf("spectest: unexpected error: %v", o.err)
	}
	if len(o.events) != 0 {
		o.t.Fatalf("spectest: expected no events, got %#v", o.events)
	}
	return o
}

// ThenState asserts that When succeeded and runs check against the post-command state.
func (o *Outcome[S, E]) ThenState(check func(state S)) *Outcome[S, E] {
	o.asserted.Store(true)
	o.t.Helper()
	if o.err != nil {
		o.t.Fatalf("spectest: unexpected error: %v", o.err)
	}
	if check == nil {
		o.t.Fatal("spectest: ThenState check func cannot be nil")
	}
	check(o.state)
	return o
}

// ThenError asserts that When returned a non-nil error and emitted no events.
func (o *Outcome[S, E]) ThenError() *Outcome[S, E] {
	o.asserted.Store(true)
	o.t.Helper()
	if o.err == nil {
		o.t.Fatalf("spectest: expected an error, got nil (events: %#v)", o.events)
	}
	if len(o.events) != 0 {
		o.t.Fatalf("spectest: expected no events alongside error %v, got %#v", o.err, o.events)
	}
	return o
}

// ThenErrorIs asserts that When returned an error matching target via errors.Is and emitted no events.
func (o *Outcome[S, E]) ThenErrorIs(target error) *Outcome[S, E] {
	o.asserted.Store(true)
	o.t.Helper()
	if o.err == nil {
		o.t.Fatalf("spectest: expected error matching %v, got nil (events: %#v)", target, o.events)
	}
	if len(o.events) != 0 {
		o.t.Fatalf("spectest: expected no events alongside error %v, got %#v", o.err, o.events)
	}
	if !errors.Is(o.err, target) {
		o.t.Fatalf("spectest: error %v does not match %v", o.err, target)
	}
	return o
}

// ThenErrorCheck asserts that When returned a non-nil error, emitted no events, and passes the error to check.
func (o *Outcome[S, E]) ThenErrorCheck(check func(err error)) *Outcome[S, E] {
	o.asserted.Store(true)
	o.t.Helper()
	if o.err == nil {
		o.t.Fatalf("spectest: expected an error, got nil (events: %#v)", o.events)
	}
	if len(o.events) != 0 {
		o.t.Fatalf("spectest: expected no events alongside error %v, got %#v", o.err, o.events)
	}
	if check == nil {
		o.t.Fatal("spectest: ThenErrorCheck func cannot be nil")
	}
	check(o.err)
	return o
}
