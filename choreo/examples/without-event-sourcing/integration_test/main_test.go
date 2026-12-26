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
		tcpostgres.WithDatabase("choreo_state_example_test"),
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
	suiteApp.close()

	if code == 0 && rec != nil {
		if traceOut != "" || rawDir != "" {
			if writeErr := rec.WriteSnapshotOrRaw(traceOut); writeErr != nil {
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
	if len(parseDiags) > 0 {
		return fmt.Errorf("spec parse diagnostic(s): %+v", parseDiags)
	}
	lintDiags, err := lint.Analyze(ws, lint.Config{})
	if err != nil {
		return fmt.Errorf("lint.Analyze: %w", err)
	}
	if len(lintDiags) > 0 {
		return fmt.Errorf("spec lint diagnostic(s) (strict): %+v", lintDiags)
	}

	liveSnap, err := rec.Compile()
	if err != nil {
		return fmt.Errorf("rec.Compile: %w", err)
	}

	rep, err := spec.Verify(ws, liveSnap, spec.VerifyConfig{})
	if err != nil {
		return fmt.Errorf("spec.Verify(compiled): %w", err)
	}
	if !rep.OK {
		return fmt.Errorf("spec.Verify(compiled) found %d mismatch(es): %+v", len(rep.Mismatches), rep.Mismatches)
	}

	// Negative drift check: removing external attribution on inbound command must fail verification.
	drifted := *liveSnap
	drifted.Nodes = slices.Clone(liveSnap.Nodes)
	for i := range drifted.Nodes {
		if drifted.Nodes[i].Kind == choreo.KindCommand && drifted.Nodes[i].Name == "RecordSettlement" {
			drifted.Nodes[i].External = ""
			break
		}
	}
	driftRep, err := spec.Verify(ws, &drifted, spec.VerifyConfig{})
	if err != nil || driftRep.OK {
		return fmt.Errorf("expected spec.Verify to fail when RecordSettlement omits External (err=%v, ok=%v)", err, driftRep != nil && driftRep.OK)
	}

	return nil
}
