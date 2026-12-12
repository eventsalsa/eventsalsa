//go:build integration

package integration_test

import (
	"context"
	"fmt"
	"log"
	"os"
	"strings"
	"testing"
	"time"

	tcpostgres "github.com/testcontainers/testcontainers-go/modules/postgres"

	"eventsalsa.dev/choreo"
)

const envTraceOut = "CHOREO_TRACE_OUT"

var suiteApp *testApp

func TestMain(m *testing.M) {
	code, err := runMain(m)
	if err != nil {
		log.Fatal(err)
	}
	os.Exit(code)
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

	traceOut := strings.TrimSpace(os.Getenv(envTraceOut))
	rawDir := strings.TrimSpace(os.Getenv(choreo.EnvRawDir))
	var rec *choreo.Recorder
	if traceOut != "" || rawDir != "" {
		rec = choreo.NewRecorder()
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
	}

	return code, nil
}
