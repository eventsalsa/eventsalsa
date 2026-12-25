//go:build integration

package integration_test

import (
	"context"
	"flag"
	"fmt"
	"log"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	tcpostgres "github.com/testcontainers/testcontainers-go/modules/postgres"

	"eventsalsa.dev/choreo"
	"eventsalsa.dev/choreo/lint"
	"eventsalsa.dev/choreo/spec"
)

const envTraceOut = "CHOREO_TRACE_OUT"

var suiteApp *testApp

func TestMain(m *testing.M) {
	if !flag.Parsed() {
		flag.Parse()
	}
	code, err := runMain(m)
	if err != nil {
		log.Fatal(err)
	}
	os.Exit(code)
}

func isUnfilteredSuiteRun() bool {
	if f := flag.Lookup("test.run"); f != nil && strings.TrimSpace(f.Value.String()) != "" {
		return false
	}
	if f := flag.Lookup("test.skip"); f != nil && strings.TrimSpace(f.Value.String()) != "" {
		return false
	}
	return true
}

func runMain(m *testing.M) (int, error) {
	bootCtx, bootCancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer bootCancel()

	pgContainer, err := tcpostgres.Run(bootCtx,
		"postgres:17-alpine",
		tcpostgres.WithDatabase("choreo_example_test"),
		tcpostgres.WithUsername("postgres"),
		tcpostgres.WithPassword("postgres"),
		tcpostgres.BasicWaitStrategies(),
	)
	if err != nil {
		return 1, fmt.Errorf("start postgres container: %w", err)
	}
	defer func() {
		termCtx, termCancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer termCancel()
		if termErr := pgContainer.Terminate(termCtx); termErr != nil {
			log.Printf("terminate postgres container: %v", termErr)
		}
	}()

	dsn, err := pgContainer.ConnectionString(bootCtx, "sslmode=disable")
	if err != nil {
		return 1, fmt.Errorf("connection string: %w", err)
	}

	fullSuite := isUnfilteredSuiteRun()
	traceOut := strings.TrimSpace(os.Getenv(envTraceOut))
	rawDir := strings.TrimSpace(os.Getenv(choreo.EnvRawDir))
	var rec *choreo.Recorder
	if fullSuite || traceOut != "" || rawDir != "" {
		rec, err = choreo.NewRecorder()
		if err != nil {
			return 1, fmt.Errorf("new recorder: %w", err)
		}
	}

	suiteCtx, suiteCancel := context.WithCancel(context.Background())
	defer suiteCancel()

	suiteApp, err = startApp(suiteCtx, dsn, rec)
	if err != nil {
		return 1, err
	}

	code := m.Run()

	closeCtx, closeCancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer closeCancel()
	if closeErr := suiteApp.close(closeCtx, rec != nil); closeErr != nil {
		return 1, closeErr
	}

	if code == 0 && rec != nil {
		if rawDir != "" {
			if flushErr := rec.FlushRaw(rawDir); flushErr != nil {
				return 1, fmt.Errorf("flush raw traces: %w", flushErr)
			}
		}
		if traceOut != "" {
			if writeErr := rec.WriteSnapshot(traceOut); writeErr != nil {
				return 1, fmt.Errorf("write choreography trace: %w", writeErr)
			}
		}
		if fullSuite {
			if verifyErr := verifyLiveSuiteConformance(rec); verifyErr != nil {
				return 1, fmt.Errorf("live choreography spec conformance failed: %w", verifyErr)
			}
		}
	}

	return code, nil
}

func verifyLiveSuiteConformance(rec *choreo.Recorder) error {
	ws, parseDiags, err := spec.LoadPath("../specs")
	if err != nil {
		return fmt.Errorf("LoadPath(../specs): %w", err)
	}
	for i := range parseDiags {
		if parseDiags[i].Severity == spec.SeverityError {
			return fmt.Errorf("spec parse error: %s", parseDiags[i].String())
		}
	}
	lintDiags, err := lint.Analyze(ws, lint.Config{})
	if err != nil {
		return fmt.Errorf("lint.Analyze: %w", err)
	}
	for _, d := range lintDiags {
		if d.Severity == spec.SeverityError {
			return fmt.Errorf("spec lint error: %s", d.String())
		}
	}

	liveSnap, err := rec.Compile()
	if err != nil {
		return fmt.Errorf("rec.Compile: %w", err)
	}
	for _, n := range liveSnap.Nodes {
		if string(n.Kind) == "reactor" {
			return fmt.Errorf("unexpected legacy reactor node in live trace: %+v", n)
		}
	}

	rep, err := spec.Verify(ws, liveSnap, spec.VerifyConfig{})
	if err != nil {
		return fmt.Errorf("spec.Verify(compiled): %w", err)
	}
	if !rep.OK {
		return fmt.Errorf("spec.Verify(compiled) found %d mismatch(es): %+v", len(rep.Mismatches), rep.Mismatches)
	}

	tmpRaw, err := os.MkdirTemp("", "choreo-live-raw-*")
	if err != nil {
		return fmt.Errorf("MkdirTemp: %w", err)
	}
	defer func() { _ = os.RemoveAll(tmpRaw) }()

	if err := rec.FlushRaw(tmpRaw); err != nil {
		return fmt.Errorf("rec.FlushRaw: %w", err)
	}
	rawNodes, err := choreo.ReadRawDir(tmpRaw)
	if err != nil {
		return fmt.Errorf("choreo.ReadRawDir: %w", err)
	}
	rawSnap, err := choreo.Canonicalize(rawNodes)
	if err != nil {
		return fmt.Errorf("choreo.Canonicalize: %w", err)
	}
	rawRep, err := spec.Verify(ws, rawSnap, spec.VerifyConfig{})
	if err != nil {
		return fmt.Errorf("spec.Verify(raw): %w", err)
	}
	if !rawRep.OK {
		return fmt.Errorf("spec.Verify(raw) found %d mismatch(es): %+v", len(rawRep.Mismatches), rawRep.Mismatches)
	}

	return verifyLiveNegativeDrift(ws, liveSnap)
}

func verifyLiveNegativeDrift(ws *spec.Workspace, base *choreo.Snapshot) error {
	clone := func() *choreo.Snapshot {
		cp := *base
		cp.Nodes = slices.Clone(base.Nodes)
		cp.Edges = slices.Clone(base.Edges)
		cp.Flows = slices.Clone(base.Flows)
		return &cp
	}

	// 1. Removing initiating actor from root PlaceOrder must trigger actor-mismatch.
	missingActor := clone()
	for i := range missingActor.Nodes {
		if missingActor.Nodes[i].Kind == choreo.KindCommand && missingActor.Nodes[i].Name == "PlaceOrder" && missingActor.Nodes[i].ParentID == "" {
			missingActor.Nodes[i].Actor = ""
			missingActor.Nodes[i].Actors = nil
			break
		}
	}
	if rep, err := spec.Verify(ws, missingActor, spec.VerifyConfig{}); err != nil || rep.OK {
		return fmt.Errorf("expected spec.Verify to fail when root PlaceOrder actor is missing (err=%v, ok=%v)", err, rep != nil && rep.OK)
	}

	// 2. Injecting an undeclared policy node must trigger undeclared-node.
	undeclaredPol := clone()
	undeclaredPol.Nodes = append(undeclaredPol.Nodes, choreo.Node{
		ID:      "rogue-policy-1",
		TraceID: undeclaredPol.Nodes[0].TraceID,
		FlowKey: undeclaredPol.Nodes[0].FlowKey,
		BC:      "ordering",
		Kind:    choreo.KindPolicy,
		Name:    "RoguePolicy",
	})
	if rep, err := spec.Verify(ws, undeclaredPol, spec.VerifyConfig{}); err != nil || rep.OK {
		return fmt.Errorf("expected spec.Verify to fail on undeclared policy node (err=%v, ok=%v)", err, rep != nil && rep.OK)
	}

	// 3. Drifting inline projection delivery to async must trigger delivery-mismatch.
	projDrift := clone()
	for i := range projDrift.Nodes {
		if projDrift.Nodes[i].Kind == choreo.KindProjection && projDrift.Nodes[i].Delivery == choreo.DeliveryInline {
			projDrift.Nodes[i].Delivery = choreo.DeliveryAsync
			break
		}
	}
	if rep, err := spec.Verify(ws, projDrift, spec.VerifyConfig{}); err != nil || rep.OK {
		return fmt.Errorf("expected spec.Verify to fail on projection delivery drift (err=%v, ok=%v)", err, rep != nil && rep.OK)
	}

	return nil
}
