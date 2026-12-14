package arch_test

import (
	"os"
	"path/filepath"
	"testing"

	"eventsalsa.dev/forge/arch"
)

func TestCheckDir_WithEventSourcingExamplePasses(t *testing.T) {
	t.Parallel()

	exampleDir := filepath.Join("..", "..", "choreo", "examples", "with-event-sourcing")
	violations, err := arch.CheckDir(exampleDir)
	if err != nil {
		t.Fatalf("CheckDir(with-event-sourcing): %v", err)
	}
	if len(violations) != 0 {
		t.Fatalf("expected 0 violations in with-event-sourcing, got %+v", violations)
	}
}

func TestCheckDir_DetectsAllRuleCodes(t *testing.T) {
	t.Parallel()

	tmp := t.TempDir()
	writeFile := func(rel, content string) {
		t.Helper()
		full := filepath.Join(tmp, rel)
		if err := os.MkdirAll(filepath.Dir(full), 0o750); err != nil {
			t.Fatalf("mkdir %s: %v", rel, err)
		}
		if err := os.WriteFile(full, []byte(content), 0o600); err != nil {
			t.Fatalf("write %s: %v", rel, err)
		}
	}

	writeFile("go.mod", "module example.com/app\n\ngo 1.27.4\n")
	writeFile("internal/orders/domain/order.go", `package domain
import _ "eventsalsa.dev/store"
`)
	writeFile("internal/orders/domain/order_test.go", `package domain_test
import _ "eventsalsa.dev/spectest"
`)
	writeFile("internal/orders/infra/subscribers/sub.go", `package subscribers
import _ "example.com/app/internal/billing/domain"
`)
	writeFile("internal/orders/infra/persistence/repo.go", `package persistence
import _ "example.com/app/internal/orders/infra/projections"
`)
	writeFile("bootstrap/app.go", `package bootstrap
import _ "net/http"
import _ "eventsalsa.dev/choreo"
`)
	writeFile("http/orders.go", `package http
import _ "example.com/app/internal/orders/domain"
`)
	writeFile("internal/orders/infra/subscribers/context_writer.go", `package subscribers
import _ "example.com/app/internal/orders/infra/persistence"
`)
	writeFile("internal/orders/infra/reactors/summary_lookup.go", `package reactors
import _ "github.com/jackc/pgx/v5/pgxpool"
`)

	violations, err := arch.CheckDir(tmp)
	if err != nil {
		t.Fatalf("CheckDir: %v", err)
	}

	got := make(map[string]bool)
	for _, v := range violations {
		got[v.Code] = true
	}
	wantCodes := []string{
		"FORGE001", "FORGE002", "FORGE003", "FORGE004",
		"FORGE005", "FORGE006", "FORGE007", "FORGE008",
	}
	for _, want := range wantCodes {
		if !got[want] {
			t.Errorf("expected violation code %s, got %+v", want, violations)
		}
	}
}

func TestCheckDir_TxBoundariesAllowEventCodecsAndUnitTests(t *testing.T) {
	t.Parallel()

	tmp := t.TempDir()
	writeFile := func(rel, content string) {
		t.Helper()
		full := filepath.Join(tmp, rel)
		if err := os.MkdirAll(filepath.Dir(full), 0o750); err != nil {
			t.Fatalf("mkdir %s: %v", rel, err)
		}
		if err := os.WriteFile(full, []byte(content), 0o600); err != nil {
			t.Fatalf("write %s: %v", rel, err)
		}
	}

	writeFile("go.mod", "module example.com/app\n\ngo 1.27.4\n")
	writeFile("internal/orders/infra/reactors/relay.go", `package reactors
import (
	_ "eventsalsa.dev/store"
	_ "example.com/app/internal/orders/infra/persistence"
)
`)
	writeFile("internal/orders/infra/subscribers/acl.go", `package subscribers
import _ "example.com/app/internal/billing/public/events"
`)
	writeFile("internal/orders/infra/subscribers/acl_test.go", `package subscribers_test
import _ "database/sql"
`)

	violations, err := arch.CheckDir(tmp)
	if err != nil {
		t.Fatalf("CheckDir(clean): %v", err)
	}
	if len(violations) != 0 {
		t.Fatalf("expected 0 violations, got %+v", violations)
	}

	// Production projection lookup from reactor and direct SQL in subscriber must fail.
	writeFile("internal/orders/infra/reactors/bad_projection_read.go", `package reactors
import _ "example.com/app/internal/orders/infra/projections"
`)
	writeFile("internal/orders/infra/subscribers/bad_sql.go", `package subscribers
import _ "github.com/jackc/pgx/v5/pgxpool"
`)

	badViolations, err := arch.CheckDir(tmp)
	if err != nil {
		t.Fatalf("CheckDir(bad): %v", err)
	}
	got := make(map[string]bool)
	for _, v := range badViolations {
		got[v.Code] = true
	}
	if !got["FORGE007"] || !got["FORGE008"] {
		t.Fatalf("expected FORGE007 and FORGE008 violations, got %+v", badViolations)
	}
}
