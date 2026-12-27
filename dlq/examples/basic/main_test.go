package main

import (
	"context"
	"os/exec"
	"strings"
	"testing"
	"time"
)

// EXM-01
func TestExamples_BuildOnly(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()

	cmd := exec.CommandContext(ctx, "go", "build", "-o", "/dev/null", "./...")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("go build ./... failed: %v\n%s", err, out)
	}

	depsCmd := exec.CommandContext(ctx, "go", "list", "-f", `{{join .Imports "\n"}}`, "./...")
	out, err := depsCmd.CombinedOutput()
	if err != nil {
		t.Fatalf("go list -deps ./... failed: %v\n%s", err, out)
	}
	for _, line := range strings.Split(strings.TrimSpace(string(out)), "\n") {
		pkg := strings.TrimSpace(line)
		if strings.Contains(pkg, "eventsalsa.dev/dlq/internal") {
			t.Errorf("examples unexpectedly imports internal package %q", pkg)
		}
	}
}
