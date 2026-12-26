package eventcheck_test

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"eventsalsa.dev/kit/eventcheck"
)

func TestCheckDir_WithEventSourcingExamplePasses(t *testing.T) {
	t.Parallel()

	exampleDir := filepath.Join("..", "..", "choreo", "examples", "with-event-sourcing")
	violations, err := eventcheck.CheckDir(exampleDir)
	if err != nil {
		t.Fatalf("CheckDir(with-event-sourcing): %v", err)
	}
	if len(violations) != 0 {
		t.Fatalf("expected 0 violations in with-event-sourcing, got %+v", violations)
	}
}

func TestCheck_SingleEventsDirTestdataPasses(t *testing.T) {
	t.Parallel()

	eventsDir := filepath.Join("..", "..", "store", "eventmap", "testdata", "events")
	violations, err := eventcheck.Check(eventcheck.Options{Dir: eventsDir})
	if err != nil {
		t.Fatalf("Check(testdata/events): %v", err)
	}
	if len(violations) != 0 {
		t.Fatalf("expected 0 violations on testdata/events, got %+v", violations)
	}
}

func TestCheck_DetectsAllBreakingRulesAgainstFilesystem(t *testing.T) {
	t.Parallel()

	base := t.TempDir()
	head := t.TempDir()

	// Baseline events across ordering (v1 + flat default v1) and billing (v1).
	writeTestFile(t, base, "go.mod", "module example.com/app\n\ngo 1.27.4\n")
	writeTestFile(t, base, "internal/ordering/domain/events/v1/order_created.go", `package v1
type OrderCreated struct {
	CustomerID string `+"`json:\"customer_id\"`"+`
}
`)
	// EVENT003: "total_cents" int64 -> string (incompatible), "currency" alias string -> int64 (incompatible),
	//           "scale" int64 -> int32 (narrowing), "price" float64 -> int64 (incompatible),
	//           "nullable" *string -> string (pointer narrowing), "str_num" toggled json:",string".
	// EVENT004: "item_count" int32 -> int64 (compatible mutation on committed v1), "note" omitempty removed,
	//           "legacy_flag" omitzero removed, added "coupon_code" field on committed v1.
	// Note: OccurredAt changing import alias (tm.Time -> time.Time) must NOT trigger a violation.
	writeTestFile(t, base, "internal/ordering/domain/events/v1/order_placed.go", `package v1
import tm "time"
type Currency string
type OrderPlaced struct {
	CustomerID string   `+"`json:\"customer_id\"`"+`
	TotalCents int64    `+"`json:\"total_cents\"`"+`
	ItemCount  int32    `+"`json:\"item_count\"`"+`
	Currency   Currency `+"`json:\"currency\"`"+`
	Scale      int64    `+"`json:\"scale\"`"+`
	Price      float64  `+"`json:\"price\"`"+`
	Nullable   *string  `+"`json:\"nullable\"`"+`
	StrNum     int64    `+"`json:\"str_num\"`"+`
	Note       string   `+"`json:\"note,omitempty\"`"+`
	LegacyFlag bool     `+"`json:\"legacy_flag,omitzero\"`"+`
	OccurredAt tm.Time  `+"`json:\"occurred_at\"`"+`
	DashKey    string   `+"`json:\"-,\"`"+`
	Internal   string   `+"`json:\"-\"`"+`
	Untagged   string
}
`)
	writeTestFile(t, base, "internal/ordering/domain/events/order_legacy.go", `package events
type OrderLegacy struct {
	Reason string `+"`json:\"reason\"`"+`
}
`)

	// Head introduces violations EVENT001-EVENT004 plus clean v2 evolution and new v1 event.
	writeTestFile(t, head, "go.mod", "module example.com/app\n\ngo 1.27.4\n")
	writeTestFile(t, head, "internal/ordering/domain/events/v1/order_placed.go", `package v1
import "time"
type Currency int64
type OrderPlaced struct {
	CustomerID string    `+"`json:\"buyer_id\"`"+`
	TotalCents string    `+"`json:\"total_cents\"`"+`
	ItemCount  int64     `+"`json:\"item_count\"`"+`
	Currency   Currency  `+"`json:\"currency\"`"+`
	Scale      int32     `+"`json:\"scale\"`"+`
	Price      int64     `+"`json:\"price\"`"+`
	Nullable   string    `+"`json:\"nullable\"`"+`
	StrNum     int64     `+"`json:\"str_num,string\"`"+`
	Note       string    `+"`json:\"note\"`"+`
	LegacyFlag bool      `+"`json:\"legacy_flag\"`"+`
	OccurredAt time.Time `+"`json:\"occurred_at\"`"+`
	DashKey    string    `+"`json:\"-,\"`"+`
	CouponCode string    `+"`json:\"coupon_code\"`"+`
	Secret     string    `+"`json:\"-\"`"+`
}
`)
	// Clean v2 addition and brand-new v1 event should produce zero violations.
	writeTestFile(t, head, "internal/ordering/domain/events/v2/order_placed.go", `package v2
type OrderPlaced struct {
	CustomerID string `+"`json:\"customer_id\"`"+`
	TotalCents int64  `+"`json:\"total_cents\"`"+`
	CouponCode string `+"`json:\"coupon_code\"`"+`
}
`)
	writeTestFile(t, head, "internal/ordering/domain/events/v1/order_refunded.go", `package v1
type OrderRefunded struct {
	AmountCents int64 `+"`json:\"amount_cents\"`"+`
}
`)
	writeTestFile(t, head, "internal/ordering/domain/events/v1/order_placed_test.go", `package v1
type HelperTestOnly struct {
	Debug string
}
`)

	violations, err := eventcheck.Check(eventcheck.Options{
		Dir:     head,
		Against: base,
	})
	if err != nil {
		t.Fatalf("Check failed: %v", err)
	}

	counts := make(map[string]int)
	for i := range violations {
		counts[violations[i].Code]++
		if violations[i].Event == "OrderPlaced" && violations[i].Version == 2 {
			t.Errorf("unexpected violation on new v2.OrderPlaced: %+v", violations[i])
		}
		if violations[i].Event == "OrderRefunded" {
			t.Errorf("unexpected violation on brand-new OrderRefunded: %+v", violations[i])
		}
		if violations[i].Field == "occurred_at" {
			t.Errorf("import alias resolution failed for occurred_at: %+v", violations[i])
		}
		if violations[i].Field == "Secret" || violations[i].Field == "Internal" {
			t.Errorf("json:\"-\" field should be ignored: %+v", violations[i])
		}
	}

	for _, wantCode := range []string{
		eventcheck.CodeEventDeleted,
		eventcheck.CodeFieldRemoved,
		eventcheck.CodeTypeChange,
		eventcheck.CodeVersionMutated,
	} {
		if counts[wantCode] == 0 {
			t.Errorf("expected at least one %s violation, got %+v", wantCode, violations)
		}
	}
	if counts[eventcheck.CodeEventDeleted] != 2 {
		t.Errorf("expected 2 EVENT001 violations (OrderCreated + OrderLegacy), got %d (%+v)", counts[eventcheck.CodeEventDeleted], violations)
	}
	if counts[eventcheck.CodeFieldRemoved] != 2 {
		t.Errorf("expected 2 EVENT002 violations (customer_id + Untagged), got %d (%+v)", counts[eventcheck.CodeFieldRemoved], violations)
	}
	if counts[eventcheck.CodeTypeChange] != 6 {
		t.Errorf("expected 6 EVENT003 violations (total_cents, currency, scale, price, nullable, str_num), got %d (%+v)", counts[eventcheck.CodeTypeChange], violations)
	}
}

func TestCheck_CleanEvolutionAndEquivalencesPass(t *testing.T) {
	t.Parallel()

	base := t.TempDir()
	head := t.TempDir()

	writeTestFile(t, base, "go.mod", "module example.com/app\n\ngo 1.27.4\n")
	writeTestFile(t, base, "internal/billing/domain/events/v1/invoice_issued.go", `package v1
type InvoiceIssued struct {
	Raw      []byte      `+"`json:\"raw\"`"+`
	Payload  interface{} `+"`json:\"payload\"`"+`
	Letter   rune        `+"`json:\"letter\"`"+`
}
`)

	writeTestFile(t, head, "go.mod", "module example.com/app\n\ngo 1.27.4\n")
	writeTestFile(t, head, "internal/billing/domain/events/v1/invoice_issued.go", `package v1
type InvoiceIssued struct {
	Raw     []uint8 `+"`json:\"raw\"`"+`
	Payload any     `+"`json:\"payload\"`"+`
	Letter  int32   `+"`json:\"letter\"`"+`
}
`)
	writeTestFile(t, head, "internal/billing/domain/events/v2/invoice_issued.go", `package v2
type InvoiceIssued struct {
	Raw     []byte `+"`json:\"raw\"`"+`
	Payload any    `+"`json:\"payload\"`"+`
	TaxID   string `+"`json:\"tax_id\"`"+`
}
`)

	violations, err := eventcheck.Check(eventcheck.Options{
		Dir:     head,
		Against: base,
	})
	if err != nil {
		t.Fatalf("Check failed: %v", err)
	}
	if len(violations) != 0 {
		t.Fatalf("expected 0 violations for equivalent v1 + new v2, got %+v", violations)
	}
}

func TestCheck_GitBaselines(t *testing.T) {
	t.Parallel()

	repo := t.TempDir()
	initGitRepo(t, repo)

	svcSub := filepath.Join("services", "orders")
	orderPlacedRel := filepath.Join(svcSub, "internal", "ordering", "domain", "events", "v1", "order_placed.go")
	writeTestFile(t, repo, filepath.Join(svcSub, "go.mod"), "module example.com/orders\n\ngo 1.27.4\n")
	writeTestFile(t, repo, orderPlacedRel, `package v1
type OrderPlaced struct {
	OrderID    string `+"`json:\"order_id\"`"+`
	TotalCents int64  `+"`json:\"total_cents\"`"+`
}
`)
	gitCommit(t, repo, "feat: initial v1 order event")
	gitExec(t, repo, "tag", "v1.0.0")

	// Branch off main and introduce a breaking change in v1 plus a clean service addition.
	gitExec(t, repo, "checkout", "-b", "feat/breaking")
	writeTestFile(t, repo, orderPlacedRel, `package v1
type OrderPlaced struct {
	OrderID    string `+"`json:\"order_id\"`"+`
	TotalCents string `+"`json:\"total_cents\"`"+`
	Extra      string `+"`json:\"extra\"`"+`
}
`)
	gitCommit(t, repo, "feat: mutate v1 order placed")

	svcDir := filepath.Join(repo, svcSub)
	statusBefore := string(gitExec(t, repo, "status", "--porcelain"))

	for _, against := range []string{
		"main",
		"HEAD~1",
		filepath.Join(repo, ".git") + "#branch=main",
		filepath.Join(repo, ".git") + "#ref=HEAD~1",
		filepath.Join(repo, ".git") + "#tag=v1.0.0",
		filepath.Join(repo, ".git") + "#branch=main,subdir=services/orders",
	} {
		violations, err := eventcheck.Check(eventcheck.Options{
			Dir:     svcDir,
			Against: against,
		})
		if err != nil {
			t.Fatalf("Check(%q) error: %v", against, err)
		}
		if len(violations) != 2 {
			t.Fatalf("Check(%q) expected 2 violations (EVENT003 + EVENT004), got %+v", against, violations)
		}
	}

	// Single events/ dir pointed directly against main must scope correctly.
	singleEventsDir := filepath.Join(svcDir, "internal", "ordering", "domain", "events")
	singleViolations, err := eventcheck.Check(eventcheck.Options{
		Dir:     singleEventsDir,
		Against: "main",
	})
	if err != nil {
		t.Fatalf("Check(singleEventsDir, main): %v", err)
	}
	if len(singleViolations) != 2 {
		t.Fatalf("expected 2 violations for single events dir against main, got %+v", singleViolations)
	}

	// Ensure git baseline reads never mutated working tree or HEAD.
	statusAfter := string(gitExec(t, repo, "status", "--porcelain"))
	if statusBefore != statusAfter {
		t.Fatalf("git status changed after Check: before=%q after=%q", statusBefore, statusAfter)
	}
	branchAfter := strings.TrimSpace(string(gitExec(t, repo, "rev-parse", "--abbrev-ref", "HEAD")))
	if branchAfter != "feat/breaking" {
		t.Fatalf("HEAD branch changed to %q", branchAfter)
	}

	// Newly added service not present in main passes with 0 violations.
	newSvcDir := filepath.Join(repo, "services", "shipping")
	writeTestFile(t, newSvcDir, "go.mod", "module example.com/shipping\n\ngo 1.27.4\n")
	writeTestFile(t, newSvcDir, "internal/dispatch/domain/events/v1/shipment_created.go", `package v1
type ShipmentCreated struct {
	ShipmentID string `+"`json:\"shipment_id\"`"+`
}
`)
	newSvcViolations, err := eventcheck.Check(eventcheck.Options{
		Dir:     newSvcDir,
		Against: "main",
	})
	if err != nil {
		t.Fatalf("Check(newSvcDir, main): %v", err)
	}
	if len(newSvcViolations) != 0 {
		t.Fatalf("expected 0 violations for brand-new service against main, got %+v", newSvcViolations)
	}
}

func TestCheck_GitBaselineRejectsNonGitDirDespiteCWDRepo(t *testing.T) {
	cwdRepo := t.TempDir()
	initGitRepo(t, cwdRepo)
	writeTestFile(t, cwdRepo, "go.mod", "module example.com/cwd\n\ngo 1.27.4\n")
	gitCommit(t, cwdRepo, "feat: cwd baseline")

	nonGitDir := t.TempDir()
	writeTestFile(t, nonGitDir, "go.mod", "module example.com/nongit\n\ngo 1.27.4\n")

	t.Chdir(cwdRepo)
	_, err := eventcheck.Check(eventcheck.Options{
		Dir:     nonGitDir,
		Against: "main",
	})
	if err == nil {
		t.Fatal("expected error when Dir is not a git repo even though CWD is a git repo")
	}
	if !strings.Contains(err.Error(), nonGitDir) {
		t.Fatalf("expected error to reference %q, got: %v", nonGitDir, err)
	}
}

func TestCheck_RuleEVENT005_SpecParity(t *testing.T) {
	t.Parallel()

	t.Run("valid_full_type_and_trait_parity_colocated_and_specs", func(t *testing.T) {
		t.Parallel()

		dir := t.TempDir()
		writeTestFile(t, dir, "go.mod", "module example.com/shop\n\ngo 1.27.4\n")
		writeTestFile(t, dir, "specs/ordering.choreo", `// Ordering spec
context ordering {
  aggregate Order

  event OrderPlaced v1 frozen {
    aggregate Order
    fields {
      order_id: uuid
      customer_id: string
      email_token: string
      quantity: int
      total_cents: int64
      discount: float64
      confirmed: bool
      occurred_at: timestamp
      tags: []string
      codes: list<int64>
      note: string?
      promo_code: optional<string>
      gift_msg: string @optional
    }
  }
}
`)
		// Colocated .choreo for payments context.
		writeTestFile(t, dir, "internal/payments/payments.choreo", `context payments {
  event PaymentCaptured v1 frozen {
    fields {
      payment_id: uuid
      amount_cents: int64
    }
  }
}
`)
		writeTestFile(t, dir, "internal/ordering/domain/events/v1/order_placed.go", `package v1
import (
	"time"
	"uuid"
)
type OrderPlaced struct {
	OrderID    uuid.UUID `+"`json:\"order_id\"`"+`
	CustomerID string    `+"`json:\"customer_id\"`"+`
	EmailToken string    `+"`json:\"email_token\"`"+`
	Quantity   int       `+"`json:\"quantity\"`"+`
	TotalCents int64     `+"`json:\"total_cents\"`"+`
	Discount   float64   `+"`json:\"discount\"`"+`
	Confirmed  bool      `+"`json:\"confirmed\"`"+`
	OccurredAt time.Time `+"`json:\"occurred_at\"`"+`
	Tags       []string  `+"`json:\"tags\"`"+`
	Codes      []int64   `+"`json:\"codes\"`"+`
	Note       *string   `+"`json:\"note,omitempty\"`"+`
	PromoCode  string    `+"`json:\"promo_code,omitzero\"`"+`
	GiftMsg    string    `+"`json:\"gift_msg,omitempty\"`"+`
}
`)
		writeTestFile(t, dir, "internal/payments/domain/events/v1/payment_captured.go", `package v1
type PaymentCaptured struct {
	PaymentID   string `+"`json:\"payment_id\"`"+`
	AmountCents int64  `+"`json:\"amount_cents\"`"+`
}
`)

		violations, err := eventcheck.CheckDir(dir)
		if err != nil {
			t.Fatalf("CheckDir failed: %v", err)
		}
		if len(violations) != 0 {
			t.Fatalf("expected 0 violations, got %+v", violations)
		}
	})

	t.Run("detects_presence_field_type_and_optionality_drift", func(t *testing.T) {
		t.Parallel()

		dir := t.TempDir()
		writeTestFile(t, dir, "go.mod", "module example.com/shop\n\ngo 1.27.4\n")
		writeTestFile(t, dir, "specs/ordering.choreo", `context ordering {
  event OrderPlaced v1 {
    fields {
      order_id: uuid
      total_cents: int64
      occurred_at: timestamp
      tags: []string
      note: string?
      required_code: string
      missing_in_go: string
    }
  }
  event MissingGoEvent v1
}
`)
		writeTestFile(t, dir, "internal/ordering/domain/events/v1/order_placed.go", `package v1
type OrderPlaced struct {
	OrderID      int64   `+"`json:\"order_id\"`"+`
	TotalCents   int32   `+"`json:\"total_cents\"`"+`
	OccurredAt   string  `+"`json:\"occurred_at\"`"+`
	Tags         string  `+"`json:\"tags\"`"+`
	Note         string  `+"`json:\"note\"`"+`
	RequiredCode *string `+"`json:\"required_code\"`"+`
	ExtraInGo    string  `+"`json:\"extra_in_go\"`"+`
}
`)
		writeTestFile(t, dir, "internal/ordering/domain/events/v1/undeclared_go.go", `package v1
type UndeclaredGo struct {
	ID string `+"`json:\"id\"`"+`
}
`)

		violations, err := eventcheck.Check(eventcheck.Options{Dir: dir})
		if err != nil {
			t.Fatalf("Check failed: %v", err)
		}

		seenFields := make(map[string]bool)
		seenEvents := make(map[string]bool)
		for i := range violations {
			v := &violations[i]
			if v.Code != eventcheck.CodeSpecParityDrift {
				t.Errorf("expected only EVENT005, got %+v", v)
			}
			if v.Field != "" {
				seenFields[v.Field] = true
			} else {
				seenEvents[v.Event] = true
			}
		}

		for _, wantField := range []string{
			"order_id",
			"total_cents",
			"occurred_at",
			"tags",
			"note",
			"required_code",
			"missing_in_go",
			"extra_in_go",
		} {
			if !seenFields[wantField] {
				t.Errorf("expected EVENT005 for field %q, got %+v", wantField, violations)
			}
		}
		for _, wantEv := range []string{"MissingGoEvent", "UndeclaredGo"} {
			if !seenEvents[wantEv] {
				t.Errorf("expected EVENT005 for event %q, got %+v", wantEv, violations)
			}
		}
	})

	t.Run("rejects_removed_pii_and_blind_index_attributes", func(t *testing.T) {
		t.Parallel()

		for _, attr := range []string{"@pii", "@blind_index"} {
			attr := attr
			t.Run(attr, func(t *testing.T) {
				t.Parallel()

				dir := t.TempDir()
				writeTestFile(t, dir, "go.mod", "module example.com/shop\n\ngo 1.27.4\n")
				writeTestFile(t, dir, "specs/ordering.choreo", "context ordering {\n  event OrderPlaced v1 {\n    fields {\n      email: string "+attr+"\n    }\n  }\n}\n")
				writeTestFile(t, dir, "internal/ordering/domain/events/v1/order_placed.go", "package v1\ntype OrderPlaced struct {\n\tEmail string `json:\"email\"`\n}\n")

				_, err := eventcheck.CheckDir(dir)
				if err == nil || !strings.Contains(err.Error(), attr) || !strings.Contains(err.Error(), "@encrypt") || strings.Contains(err.Error(), "#149") {
					t.Fatalf("expected removed %s error referencing @encrypt without #149, got %v", attr, err)
				}
			})
		}
	})
}

func TestCheck_ErrorAndEdgeInputs(t *testing.T) {
	t.Parallel()

	tmp := t.TempDir()
	filePath := filepath.Join(tmp, "not_a_dir.txt")
	if err := os.WriteFile(filePath, []byte("hi"), 0o600); err != nil {
		t.Fatalf("write file: %v", err)
	}

	if _, err := eventcheck.CheckDir(filepath.Join(tmp, "missing")); err == nil {
		t.Fatal("expected error for missing directory")
	}
	if _, err := eventcheck.CheckDir(filePath); err == nil {
		t.Fatal("expected error when -dir points to a file")
	}
	if _, err := eventcheck.Check(eventcheck.Options{Dir: tmp, Against: "-upload-pack=evil"}); err == nil {
		t.Fatal("expected error for git ref starting with '-'")
	}
	if _, err := eventcheck.Check(eventcheck.Options{Dir: tmp, Specs: filepath.Join(tmp, "nope.choreo")}); err == nil {
		t.Fatal("expected error for missing explicit -specs")
	}

	v := eventcheck.Violation{
		Code:    eventcheck.CodeEventDeleted,
		File:    "internal/ordering/domain/events/v1/order_placed.go",
		Line:    12,
		Message: "event deleted",
	}
	if got := v.String(); got != "internal/ordering/domain/events/v1/order_placed.go:12: [EVENT001] event deleted" {
		t.Fatalf("unexpected Violation.String(): %q", got)
	}
}

func TestCheck_RelativeGitFragmentAndMergedSpecs(t *testing.T) {
	repo := t.TempDir()
	initGitRepo(t, repo)

	writeTestFile(t, repo, "go.mod", "module example.com/app\n\ngo 1.27.4\n")
	writeTestFile(t, repo, "specs/part1.choreo", `context ordering {
  event OrderCreated v1 {
    fields {
      order_id: uuid
    }
  }
}
`)
	writeTestFile(t, repo, "specs/part2.choreo", `context ordering {
  event OrderPlaced v1 {
    fields {
      total_cents: int64
    }
  }
}
`)
	writeTestFile(t, repo, "internal/ordering/domain/events/v1/order_created.go", `package v1
type OrderCreated struct {
	OrderID string `+"`json:\"order_id\"`"+`
}
`)
	writeTestFile(t, repo, "internal/ordering/domain/events/v1/order_placed.go", `package v1
type OrderPlaced struct {
	TotalCents int64 `+"`json:\"total_cents\"`"+`
}
`)
	gitCommit(t, repo, "feat: baseline")

	t.Chdir(repo)
	violations, err := eventcheck.Check(eventcheck.Options{
		Dir:     ".",
		Against: ".git#branch=main",
	})
	if err != nil {
		t.Fatalf("Check with .git#branch=main failed: %v", err)
	}
	if len(violations) != 0 {
		t.Fatalf("expected 0 violations, got %+v", violations)
	}

	// Remove internal/ordering/domain/events files to ensure EVENT001 + EVENT005 trigger.
	if rmErr := os.RemoveAll(filepath.Join(repo, "internal", "ordering", "domain", "events")); rmErr != nil {
		t.Fatalf("remove events: %v", rmErr)
	}
	if mkErr := os.MkdirAll(filepath.Join(repo, "internal", "ordering", "domain", "events"), 0o750); mkErr != nil {
		t.Fatalf("mkdir empty events: %v", mkErr)
	}
	drift, err := eventcheck.Check(eventcheck.Options{
		Dir:     ".",
		Against: ".git#branch=main",
	})
	if err != nil {
		t.Fatalf("Check after removing events failed: %v", err)
	}
	var saw001, saw005 bool
	for i := range drift {
		if drift[i].Code == eventcheck.CodeEventDeleted {
			saw001 = true
		}
		if drift[i].Code == eventcheck.CodeSpecParityDrift {
			saw005 = true
		}
	}
	if !saw001 || !saw005 {
		t.Fatalf("expected both EVENT001 and EVENT005 when events dir emptied, got %+v", drift)
	}
}

func TestCheck_ChoreoPolicyProjectorAndExternalForwardCompat(t *testing.T) {
	t.Parallel()

	tmp := t.TempDir()
	writeTestFile(t, tmp, "specs/orders.choreo", `
context ordering {
  actor Customer
  external StripeGateway
  aggregate Order

  projection order_summaries {
    delivery inline
    on OrderCreated
  }

  contract ordering.integration.order_created.v1

  event OrderCreated v1 frozen {
    aggregate Order
    fields {
      order_id: string
    }
  }

  on OrderCreated {
    publishes ordering.integration.order_created.v1 via "OrderCreated Outbound ACL"
  }

  policy OrderNotifyPolicy {
    on OrderCreated {
      dispatches NotifyCustomer
    }
  }
}
`)
	writeTestFile(t, tmp, "internal/ordering/domain/events/v1/order_created.go", `package v1

type OrderCreated struct {
	OrderID string `+"`json:\"order_id\"`"+`
}
`)

	violations, err := eventcheck.Check(eventcheck.Options{Dir: tmp})
	if err != nil {
		t.Fatalf("Check with policy/external .choreo constructs failed: %v", err)
	}
	if len(violations) != 0 {
		t.Fatalf("expected 0 violations, got %+v", violations)
	}
}

func TestCheck_ChoreoContextScopedActorsAndBareExternal(t *testing.T) {
	t.Parallel()

	tmp := t.TempDir()
	writeTestFile(t, tmp, "specs/ordering/ordering.choreo", `
context ordering {
  aggregate Order
  external BankGateway
  actor Customer
  actor SupportAgent {
    dispatches PlaceOrder
  }
  external Stripe {
    dispatches HandleWebhook via "Stripe Webhook ACL"
  }
  event OrderCreated v1 frozen {
    aggregate Order
    fields {
      order_id: string
    }
  }
  command PlaceOrder {
    aggregate Order
    emits OrderCreated
  }
}
`)
	writeTestFile(t, tmp, "internal/ordering/domain/events/v1/order_created.go", `package v1

type OrderCreated struct {
	OrderID string `+"`json:\"order_id\"`"+`
}
`)

	violations, err := eventcheck.Check(eventcheck.Options{Dir: tmp})
	if err != nil {
		t.Fatalf("Check with context-scoped actor/external failed: %v", err)
	}
	if len(violations) != 0 {
		t.Fatalf("expected 0 violations, got %+v", violations)
	}
}

func TestCheck_NestedComponentAndMonorepoLayouts(t *testing.T) {
	t.Parallel()

	repo := t.TempDir()
	initGitRepo(t, repo)

	writeTestFile(t, repo, "go.mod", "module example.com/mono\n\ngo 1.27.4\n")
	writeTestFile(t, repo, "services/sales/internal/component/ordering/ordering.choreo", `context ordering {
  event OrderCreated v1 {
    fields {
      order_id: uuid
    }
  }
}
`)
	writeTestFile(t, repo, "services/sales/internal/component/ordering/domain/events/v1/order_created.go", `package v1
type OrderCreated struct {
	OrderID string `+"`json:\"order_id\"`"+`
}
`)
	writeTestFile(t, repo, "services/billing/internal/invoicing/specs/invoicing.choreo", `context invoicing {
  event InvoiceIssued v1 {
    fields {
      invoice_id: string
    }
  }
}
`)
	writeTestFile(t, repo, "services/billing/internal/invoicing/domain/events/v1/invoice_issued.go", `package v1
type InvoiceIssued struct {
	InvoiceID string `+"`json:\"invoice_id\"`"+`
}
`)
	// Zed dev-extension grammar caches alongside extension.toml and nested .git checkouts must both be ignored.
	writeTestFile(t, repo, "tools/zed/extension.toml", "id = \"test\"\n")
	writeTestFile(t, repo, "tools/zed/grammars/clone/internal/component/ordering/domain/events/v1/order_created.go", `package v1
type OrderCreated struct {
	LegacyField string `+"`json:\"legacy\"`"+`
}
`)

	gitCommit(t, repo, "feat: baseline nested monorepo")

	writeTestFile(t, repo, "scratch/other-repo/.git/HEAD", "ref: refs/heads/main\n")
	writeTestFile(t, repo, "scratch/other-repo/internal/component/ordering/domain/events/v1/order_created.go", `package v1
type OrderCreated struct {
	OtherField string `+"`json:\"other\"`"+`
}
`)

	clean, err := eventcheck.Check(eventcheck.Options{
		Dir:     repo,
		Against: "main",
	})
	if err != nil {
		t.Fatalf("expected clean nested monorepo check, got err=%v", err)
	}
	if len(clean) != 0 {
		t.Fatalf("expected 0 violations on nested monorepo baseline, got %+v", clean)
	}

	// Mutate nested v1 event in working tree -> must detect EVENT004 and EVENT005.
	writeTestFile(t, repo, "services/sales/internal/component/ordering/domain/events/v1/order_created.go", `package v1
type OrderCreated struct {
	OrderID   string `+"`json:\"order_id\"`"+`
	ExtraNote string `+"`json:\"extra_note\"`"+`
}
`)
	drift, err := eventcheck.Check(eventcheck.Options{
		Dir:     repo,
		Against: "main",
	})
	if err != nil {
		t.Fatalf("Check after mutating nested v1 event failed: %v", err)
	}
	var saw004, saw005 bool
	for i := range drift {
		if drift[i].Code == eventcheck.CodeVersionMutated {
			saw004 = true
		}
		if drift[i].Code == eventcheck.CodeSpecParityDrift {
			saw005 = true
		}
	}
	if !saw004 || !saw005 {
		t.Fatalf("expected EVENT004 and EVENT005 on mutated nested v1 event, got %+v", drift)
	}
}

func TestCheck_SniffsEventmapGenLayouts(t *testing.T) {
	t.Parallel()

	repo := t.TempDir()
	initGitRepo(t, repo)

	writeTestFile(t, repo, "go.work", "go 1.27.4\n\nuse (\n\t./services/sales\n\t./services/billing\n)\n")

	// Service 1: discovered solely via //go:generate ... eventmap-gen -input ... (no domain/ or events/ path).
	writeTestFile(t, repo, "services/sales/go.mod", "module example.com/sales\n\ngo 1.27.4\n")
	writeTestFile(t, repo, "services/sales/component/orders/orders.choreo", `context orders {
  event OrderPlaced v1 {
    fields {
      order_id: uuid
    }
  }
}
`)
	writeTestFile(t, repo, "services/sales/component/orders/adapters/pg/generate.go", `package pg

//go:generate go run eventsalsa.dev/store/cmd/eventmap-gen -input ../../model -output . -package pg
`)
	writeTestFile(t, repo, "services/sales/component/orders/model/v1/order_placed.go", `package v1
type OrderPlaced struct {
	OrderID string `+"`json:\"order_id\"`"+`
}
`)
	// Integration contracts in public/events must be ignored when eventmap-gen targets are sniffed.
	writeTestFile(t, repo, "services/sales/component/orders/public/events/v1/order_placed.go", `package v1
type OrderPlaced struct {
	PublicID string `+"`json:\"public_id\"`"+`
}
`)

	// Service 2: discovered solely via generated eventmap-gen banner & go.mod import resolution (multi-version).
	writeTestFile(t, repo, "services/billing/go.mod", "module example.com/billing\n\ngo 1.27.4\n")
	writeTestFile(t, repo, "services/billing/pkg/invoicing/invoicing.choreo", `context invoicing {
  event InvoiceIssued v1 {
    fields {
      invoice_id: string
    }
  }
  event InvoiceIssued v2 {
    fields {
      invoice_id: string
      tax_code: string
    }
  }
}
`)
	writeTestFile(t, repo, "services/billing/adapters/store/event_mapping.gen.go", `// Code generated by eventmap-gen. DO NOT EDIT.

package store

import (
	"eventsalsa.dev/store"

	v1 "example.com/billing/pkg/invoicing/facts/v1"
	v2 "example.com/billing/pkg/invoicing/facts/v2"
)

var (
	_ = v1.InvoiceIssued{}
	_ = v2.InvoiceIssued{}
	_ store.Event
)
`)
	writeTestFile(t, repo, "services/billing/pkg/invoicing/facts/v1/invoice_issued.go", `package v1
type InvoiceIssued struct {
	InvoiceID string `+"`json:\"invoice_id\"`"+`
}
`)
	writeTestFile(t, repo, "services/billing/pkg/invoicing/facts/v2/invoice_issued.go", `package v2
type InvoiceIssued struct {
	InvoiceID string `+"`json:\"invoice_id\"`"+`
	TaxCode   string `+"`json:\"tax_code\"`"+`
}
`)

	gitCommit(t, repo, "feat: baseline custom eventmap-gen layouts")

	// Mutating public/events alone must produce zero domain-event violations.
	writeTestFile(t, repo, "services/sales/component/orders/public/events/v1/order_placed.go", `package v1
type OrderPlaced struct {
	RenamedPublicID string `+"`json:\"renamed_public_id\"`"+`
}
`)
	clean, err := eventcheck.Check(eventcheck.Options{
		Dir:     repo,
		Against: "main",
	})
	if err != nil {
		t.Fatalf("Check with eventmap-gen sniffing failed: %v", err)
	}
	if len(clean) != 0 {
		t.Fatalf("expected 0 violations when only public/events changed, got %+v", clean)
	}

	// Running scoped directly on services/billing also passes cleanly.
	billingClean, err := eventcheck.Check(eventcheck.Options{
		Dir:     filepath.Join(repo, "services", "billing"),
		Against: "main",
	})
	if err != nil {
		t.Fatalf("Check scoped to services/billing failed: %v", err)
	}
	if len(billingClean) != 0 {
		t.Fatalf("expected 0 violations scoped to services/billing, got %+v", billingClean)
	}

	// Mutating both sniffed domain event targets (no domain/ or events/ in path) triggers EVENT004 + EVENT005.
	writeTestFile(t, repo, "services/sales/component/orders/model/v1/order_placed.go", `package v1
type OrderPlaced struct {
	OrderID string `+"`json:\"order_id\"`"+`
	Extra   string `+"`json:\"extra\"`"+`
}
`)
	writeTestFile(t, repo, "services/billing/pkg/invoicing/facts/v1/invoice_issued.go", `package v1
type InvoiceIssued struct {
	InvoiceID string `+"`json:\"invoice_id\"`"+`
	LegacyTag string `+"`json:\"legacy_tag\"`"+`
}
`)
	drift, err := eventcheck.Check(eventcheck.Options{
		Dir:     repo,
		Against: "main",
	})
	if err != nil {
		t.Fatalf("Check on mutated eventmap-gen targets failed: %v", err)
	}

	seenModules := make(map[string]bool)
	var saw004, saw005 bool
	for i := range drift {
		if drift[i].Code == eventcheck.CodeVersionMutated {
			saw004 = true
			seenModules[drift[i].Module] = true
		}
		if drift[i].Code == eventcheck.CodeSpecParityDrift {
			saw005 = true
		}
	}
	if !saw004 || !saw005 {
		t.Fatalf("expected EVENT004 and EVENT005 across sniffed targets, got %+v", drift)
	}
	if len(seenModules) != 2 {
		t.Fatalf("expected violations in 2 distinct modules, got %+v", seenModules)
	}

	// Pointing -dir directly at a custom events leaf dir (model/) against main also works.
	singleDrift, err := eventcheck.Check(eventcheck.Options{
		Dir:     filepath.Join(repo, "services", "sales", "component", "orders", "model"),
		Against: "main",
	})
	if err != nil {
		t.Fatalf("Check scoped directly to custom model/ dir failed: %v", err)
	}
	if len(singleDrift) != 1 || singleDrift[0].Code != eventcheck.CodeVersionMutated {
		t.Fatalf("expected 1 EVENT004 violation on direct model/ check, got %+v", singleDrift)
	}

	// Single-go.mod monorepo checked from a sub-directory via ancestor go.mod + eventmap-gen banner.
	singleModRepo := t.TempDir()
	initGitRepo(t, singleModRepo)
	writeTestFile(t, singleModRepo, "go.mod", "module example.com/mono\n\ngo 1.27.4\n")
	writeTestFile(t, singleModRepo, "services/ledger/adapters/store/event_mapping.gen.go", `// Code generated by eventmap-gen. DO NOT EDIT.
package store
import (
	"eventsalsa.dev/store"
	v1 "example.com/mono/services/ledger/journal/entries/v1"
)
var _ = v1.LedgerPosted{}
var _ store.Event
`)
	writeTestFile(t, singleModRepo, "services/ledger/journal/entries/v1/ledger_posted.go", `package v1
type LedgerPosted struct {
	EntryID string `+"`json:\"entry_id\"`"+`
}
`)
	gitCommit(t, singleModRepo, "feat: baseline single-gomod monorepo")

	writeTestFile(t, singleModRepo, "services/ledger/journal/entries/v1/ledger_posted.go", `package v1
type LedgerPosted struct {
	EntryID string `+"`json:\"entry_id\"`"+`
	Memo    string `+"`json:\"memo\"`"+`
}
`)
	ledgerDrift, err := eventcheck.Check(eventcheck.Options{
		Dir:     filepath.Join(singleModRepo, "services", "ledger"),
		Against: "main",
	})
	if err != nil {
		t.Fatalf("Check on sub-dir with ancestor go.mod failed: %v", err)
	}
	if len(ledgerDrift) != 1 || ledgerDrift[0].Code != eventcheck.CodeVersionMutated {
		t.Fatalf("expected 1 EVENT004 violation with ancestor go.mod resolution, got %+v", ledgerDrift)
	}
}

func TestCheck_EventmapGenDirectiveVariantsAndEdgeFailures(t *testing.T) {
	t.Parallel()

	t.Run("flag_variants_ignored_directives_and_root_dot_input", func(t *testing.T) {
		t.Parallel()

		repo := t.TempDir()
		initGitRepo(t, repo)

		writeTestFile(t, repo, "go.mod", "module example.com/variants\n\ngo 1.27.4\n")
		// Doc comments, $VAR, escaping paths, and flags without -input must be ignored without breaking discovery.
		writeTestFile(t, repo, "tools/gen/generate.go", `package gen

// Usage example (must be ignored):
//	go run eventsalsa.dev/store/cmd/eventmap-gen -input ../../nonexistent
//go:generate go run eventsalsa.dev/store/cmd/eventmap-gen -input $ENV_DIR
//go:generate go run eventsalsa.dev/store/cmd/eventmap-gen -input ../../../../outside
//go:generate go run eventsalsa.dev/store/cmd/eventmap-gen -input=../../ctx1/facts_a -output .
//go:generate go tool eventmap-gen --input ../../ctx2/facts_b -package store
//go:generate go run eventmap-gen --input="../../ctx3/event dir"
//go:generate go -C ../alt run eventsalsa.dev/store/cmd/eventmap-gen -input ../../ctx4/ledger
`)
		writeTestFile(t, repo, "ctx1/facts_a/v1/a.go", `package v1
type AlphaHappened struct {
	ID string `+"`json:\"id\"`"+`
}
`)
		writeTestFile(t, repo, "ctx2/facts_b/v1/b.go", `package v1
type BetaHappened struct {
	ID string `+"`json:\"id\"`"+`
}
`)
		writeTestFile(t, repo, "ctx3/event dir/v1/c.go", `package v1
type GammaHappened struct {
	ID string `+"`json:\"id\"`"+`
}
`)
		writeTestFile(t, repo, "ctx4/ledger/v1/d.go", `package v1
type DeltaHappened struct {
	ID string `+"`json:\"id\"`"+`
}
`)
		gitCommit(t, repo, "feat: flag variants baseline")

		if clean, err := eventcheck.Check(eventcheck.Options{Dir: repo, Against: "main"}); err != nil || len(clean) != 0 {
			t.Fatalf("expected clean baseline across flag variants, got err=%v violations=%+v", err, clean)
		}

		// Delete ctx2 directory while leaving its generate.go -input directive -> must return an explicit stat error.
		if err := os.RemoveAll(filepath.Join(repo, "ctx2")); err != nil {
			t.Fatalf("remove ctx2: %v", err)
		}
		if _, err := eventcheck.Check(eventcheck.Options{Dir: repo, Against: "main"}); err == nil || !strings.Contains(err.Error(), filepath.Join("ctx2", "facts_b")) {
			t.Fatalf("expected stat error for dangling ctx2/facts_b directive, got: %v", err)
		}

		// Removing the ctx2 directive alongside the directory cleanly reports EVENT001 for BetaHappened.
		writeTestFile(t, repo, "tools/gen/generate.go", `package gen

// Usage example (must be ignored):
//	go run eventsalsa.dev/store/cmd/eventmap-gen -input ../../nonexistent
//go:generate go run eventsalsa.dev/store/cmd/eventmap-gen -input $ENV_DIR
//go:generate go run eventsalsa.dev/store/cmd/eventmap-gen -input ../../../../outside
//go:generate go run eventsalsa.dev/store/cmd/eventmap-gen -input=../../ctx1/facts_a -output .
//go:generate go run eventmap-gen --input="../../ctx3/event dir"
//go:generate go -C ../alt run eventsalsa.dev/store/cmd/eventmap-gen -input ../../ctx4/ledger
`)
		deletedViolations, err := eventcheck.Check(eventcheck.Options{Dir: repo, Against: "main"})
		if err != nil {
			t.Fatalf("Check with deleted ctx2 and directive failed: %v", err)
		}
		if len(deletedViolations) != 1 || deletedViolations[0].Code != eventcheck.CodeEventDeleted || deletedViolations[0].Event != "BetaHappened" {
			t.Fatalf("expected single EVENT001 for BetaHappened, got %+v", deletedViolations)
		}
	})

	t.Run("root_dot_input_skips_vendor_grammars_and_git_symlink", func(t *testing.T) {
		t.Parallel()

		repo := t.TempDir()
		initGitRepo(t, repo)

		writeTestFile(t, repo, "go.mod", "module example.com/rootev\n\ngo 1.27.4\n")
		writeTestFile(t, repo, "gen.go", `package rootev
//go:generate eventmap-gen -input .
`)
		writeTestFile(t, repo, "v1/root_ev.go", `package v1
type RootEvent struct {
	ID string `+"`json:\"id\"`"+`
}
`)
		writeTestFile(t, repo, "vendor/dep/fake.go", `package dep
type VendorIgnored struct {
	ID string `+"`json:\"id\"`"+`
}
`)
		writeTestFile(t, repo, "zedext/extension.toml", "id = \"ext\"\n")
		writeTestFile(t, repo, "zedext/grammars/g/v1/root_ev.go", `package v1
type RootEvent struct {
	GrammarField string `+"`json:\"grammar\"`"+`
}
`)
		// A git symlink to non-Go target must be skipped cleanly when loading git baselines.
		if err := os.Symlink("/nonexistent/target", filepath.Join(repo, "v1", "broken_link.go")); err != nil {
			t.Skipf("symlink unsupported: %v", err)
		}
		gitCommit(t, repo, "feat: root input baseline")

		clean, err := eventcheck.Check(eventcheck.Options{Dir: repo, Against: "main"})
		if err != nil || len(clean) != 0 {
			t.Fatalf("expected 0 violations with root '.' input + git symlink, got err=%v violations=%+v", err, clean)
		}
	})

	t.Run("unresolvable_gen_banner_falls_back_consistently_and_bad_go_errors", func(t *testing.T) {
		t.Parallel()

		repo := t.TempDir()
		initGitRepo(t, repo)
		writeTestFile(t, repo, "go.mod", "module example.com/fallback\n\ngo 1.27.4\n")
		writeTestFile(t, repo, "adapters/store/stale.gen.go", `// Code generated by eventmap-gen. DO NOT EDIT.
package store
import (
	"eventsalsa.dev/store"
	ext "other.example.com/external/events/v1"
)
var _ = ext.Something
var _ store.Event
`)
		writeTestFile(t, repo, "internal/ordering/domain/events/v1/order_created.go", `package v1
type OrderCreated struct {
	OrderID string `+"`json:\"order_id\"`"+`
}
`)
		gitCommit(t, repo, "feat: unresolvable banner + fallback")

		// Mutate fallback v1 in HEAD -> disk and git baseline must both resolve fallback and report EVENT004.
		writeTestFile(t, repo, "internal/ordering/domain/events/v1/order_created.go", `package v1
type OrderCreated struct {
	OrderID string `+"`json:\"order_id\"`"+`
	Added   string `+"`json:\"added\"`"+`
}
`)
		drift, err := eventcheck.Check(eventcheck.Options{Dir: repo, Against: "main"})
		if err != nil {
			t.Fatalf("Check with unresolvable banner + fallback failed: %v", err)
		}
		if len(drift) != 1 || drift[0].Code != eventcheck.CodeVersionMutated {
			t.Fatalf("expected 1 EVENT004 via consistent fallback, got %+v", drift)
		}

		// Corrupt Go syntax in event file must fail loudly with parse error.
		writeTestFile(t, repo, "internal/ordering/domain/events/v1/order_created.go", "package v1\ntype Broken struct {\n")
		if _, err := eventcheck.CheckDir(repo); err == nil {
			t.Fatal("expected parse error for malformed Go event file")
		}
	})
}

func TestCheck_FallbackEventsWithoutDomainFolderAndSpecEdgeCases(t *testing.T) {
	t.Parallel()

	t.Run("fallback_non_public_events_and_monorepo_disambiguation", func(t *testing.T) {
		t.Parallel()

		repo := t.TempDir()
		initGitRepo(t, repo)

		writeTestFile(t, repo, "go.mod", "module example.com/multi\n\ngo 1.27.4\n")
		// No eventmap-gen, no domain/ folder: uses .../events/v1 while ignoring public/events/v1.
		writeTestFile(t, repo, "services/sales/internal/ordering/events/v1/order_placed.go", `package v1
type OrderPlaced struct {
	OrderID string `+"`json:\"order_id\"`"+`
}
`)
		writeTestFile(t, repo, "services/legacy/internal/ordering/events/v1/order_placed.go", `package v1
type OrderPlaced struct {
	LegacyID string `+"`json:\"legacy_id\"`"+`
}
`)
		writeTestFile(t, repo, "services/sales/internal/ordering/public/events/v1/order_placed.go", `package v1
type OrderPlaced struct {
	PublicOnly string `+"`json:\"public_only\"`"+`
}
`)
		// Colocated .choreo in services/sales MUST disambiguate to services/sales/internal/ordering (not services/legacy).
		salesSpec := filepath.Join(repo, "services", "sales", "internal", "ordering", "ordering.choreo")
		writeTestFile(t, repo, "services/sales/internal/ordering/ordering.choreo", `/* block comment */
context ordering {
  event OrderPlaced v1 {
    fields {
      order_id: string
    }
  }
  event UnwrittenEvent v1 {
    fields {
      id: uuid
    }
  }
}
`)
		gitCommit(t, repo, "feat: baseline fallback without domain folder")

		// Mutate public/events on HEAD -> ignored.
		writeTestFile(t, repo, "services/sales/internal/ordering/public/events/v1/order_placed.go", `package v1
type OrderPlaced struct {
	Mutated string `+"`json:\"mutated\"`"+`
}
`)
		// Passing explicit single-file -specs verifies disambiguation and real directory message (not /domain/events).
		violations, err := eventcheck.Check(eventcheck.Options{
			Dir:     repo,
			Against: "main",
			Specs:   salesSpec,
		})
		if err != nil {
			t.Fatalf("Check with explicit single spec failed: %v", err)
		}
		if len(violations) != 1 || violations[0].Code != eventcheck.CodeSpecParityDrift {
			t.Fatalf("expected 1 EVENT005 missing event violation, got %+v", violations)
		}
		if !strings.Contains(violations[0].Message, "services/sales/internal/ordering/events") || strings.Contains(violations[0].Message, "domain/events") {
			t.Fatalf("expected real event directory in diagnostic, got %q", violations[0].Message)
		}
	})

	t.Run("single_module_spec_match_malformed_choreo_and_violation_string", func(t *testing.T) {
		t.Parallel()

		dir := t.TempDir()
		writeTestFile(t, dir, "go.mod", "module example.com/single\n\ngo 1.27.4\n")
		writeTestFile(t, dir, "internal/domain/events/v1/item.go", `package v1
type ItemAdded struct {
	ItemIDs []string `+"`json:\"item_ids\"`"+`
	Qty     *int32   `+"`json:\"qty,omitempty\"`"+`
}
`)
		writeTestFile(t, dir, "specs/inventory.choreo", `/* Multi-line
block comment */
context inventory {
  event ItemAdded v1 {
    fields {
      item_ids: []string
      qty: optional<int32>
    }
  }
}
`)
		clean, err := eventcheck.CheckDir(dir)
		if err != nil || len(clean) != 0 {
			t.Fatalf("expected 0 violations on single-module spec match, got err=%v violations=%+v", err, clean)
		}

		// Malformed .choreo syntax and Go-only field types (*string / time.Time) must fail cleanly.
		badSpec := filepath.Join(dir, "specs", "bad.choreo")
		writeTestFile(t, dir, "specs/bad.choreo", "context broken { event Foo \"unterminated }\n")
		if _, err := eventcheck.Check(eventcheck.Options{Dir: dir, Specs: badSpec}); err == nil {
			t.Fatal("expected error parsing malformed .choreo spec")
		}
		goStarSpec := filepath.Join(dir, "specs", "gostar.choreo")
		writeTestFile(t, dir, "specs/gostar.choreo", "context inventory {\n  event ItemAdded v1 {\n    fields {\n      qty: *int32\n    }\n  }\n}\n")
		if _, err := eventcheck.Check(eventcheck.Options{Dir: dir, Specs: goStarSpec}); err == nil {
			t.Fatal("expected error for Go pointer syntax '*int32' in .choreo")
		}
		goDotSpec := filepath.Join(dir, "specs", "godot.choreo")
		writeTestFile(t, dir, "specs/godot.choreo", "context inventory {\n  event ItemAdded v1 {\n    fields {\n      occurred_at: time.Time\n    }\n  }\n}\n")
		if _, err := eventcheck.Check(eventcheck.Options{Dir: dir, Specs: goDotSpec}); err == nil {
			t.Fatal("expected error for Go qualified type 'time.Time' in .choreo")
		}

		noLine := eventcheck.Violation{Code: "EVENT001", File: "a.go", Message: "m"}
		if got := noLine.String(); got != "a.go: [EVENT001] m" {
			t.Fatalf("unexpected String without line: %q", got)
		}
		noFile := eventcheck.Violation{Code: "EVENT005", Message: "n"}
		if got := noFile.String(); got != "[EVENT005] n" {
			t.Fatalf("unexpected String without file: %q", got)
		}
	})
}

func TestCheck_DiscoveryModes(t *testing.T) {
	t.Parallel()

	t.Run("auto_unions_eventmap_gen_and_domain_events_while_eventmap_gen_is_strict", func(t *testing.T) {
		t.Parallel()

		repo := t.TempDir()
		initGitRepo(t, repo)

		writeTestFile(t, repo, "go.mod", "module example.com/mixed\n\ngo 1.27.4\n")
		// Context 1: custom facts/ dir discovered via eventmap-gen.
		writeTestFile(t, repo, "services/payments/adapters/pg/generate.go", `package pg

//go:generate go run eventsalsa.dev/store/cmd/eventmap-gen -input ../../facts -output . -package pg
`)
		writeTestFile(t, repo, "services/payments/facts/v1/payment_captured.go", `package v1
type PaymentCaptured struct {
	PaymentID string `+"`json:\"payment_id\"`"+`
}
`)
		writeTestFile(t, repo, "services/payments/payments.choreo", `context payments {
  event PaymentCaptured v1 {
    fields {
      payment_id: string
    }
  }
}
`)

		// Context 2: un-migrated domain/events dir without eventmap-gen.
		writeTestFile(t, repo, "services/ordering/domain/events/v1/order_placed.go", `package v1
type OrderPlaced struct {
	OrderID string `+"`json:\"order_id\"`"+`
}
`)
		writeTestFile(t, repo, "services/ordering/ordering.choreo", `context ordering {
  event OrderPlaced v1 {
    fields {
      order_id: string
    }
  }
}
`)

		// Ignored when union (eventmap-gen U domain/events) is non-empty: plain events/ and public/events/.
		writeTestFile(t, repo, "services/misc/events/v1/misc_event.go", `package v1
type MiscEvent struct {
	ID string `+"`json:\"id\"`"+`
}
`)
		writeTestFile(t, repo, "services/ordering/public/events/v1/order_placed.go", `package v1
type OrderPlaced struct {
	PublicID string `+"`json:\"public_id\"`"+`
}
`)

		gitCommit(t, repo, "feat: mixed baseline")

		// Snapshot baseline filesystem copy before mutating HEAD.
		fsBase := t.TempDir()
		copyFile := func(rel, content string) {
			writeTestFile(t, fsBase, rel, content)
		}
		copyFile("go.mod", "module example.com/mixed\n\ngo 1.27.4\n")
		copyFile("services/payments/adapters/pg/generate.go", "package pg\n\n//go:generate go run eventsalsa.dev/store/cmd/eventmap-gen -input ../../facts -output . -package pg\n")
		copyFile("services/payments/facts/v1/payment_captured.go", "package v1\ntype PaymentCaptured struct {\n\tPaymentID string `json:\"payment_id\"`\n}\n")
		copyFile("services/ordering/domain/events/v1/order_placed.go", "package v1\ntype OrderPlaced struct {\n\tOrderID string `json:\"order_id\"`\n}\n")
		copyFile("services/misc/events/v1/misc_event.go", "package v1\ntype MiscEvent struct {\n\tID string `json:\"id\"`\n}\n")
		copyFile("services/ordering/public/events/v1/order_placed.go", "package v1\ntype OrderPlaced struct {\n\tPublicID string `json:\"public_id\"`\n}\n")

		// Mutate only plain events/ and public/events/ -> both auto and eventmap-gen report 0 violations.
		writeTestFile(t, repo, "services/misc/events/v1/misc_event.go", `package v1
type MiscEvent struct {
	Changed string `+"`json:\"changed\"`"+`
}
`)
		writeTestFile(t, repo, "services/ordering/public/events/v1/order_placed.go", `package v1
type OrderPlaced struct {
	Changed string `+"`json:\"changed\"`"+`
}
`)
		for _, mode := range []eventcheck.DiscoveryMode{"", eventcheck.DiscoveryAuto, eventcheck.DiscoveryEventmapGen} {
			for _, against := range []string{"main", fsBase} {
				clean, err := eventcheck.Check(eventcheck.Options{
					Dir:       repo,
					Against:   against,
					Discovery: mode,
				})
				if err != nil {
					t.Fatalf("Check(mode=%q, against=%q) failed: %v", mode, against, err)
				}
				if mode == eventcheck.DiscoveryEventmapGen {
					if len(clean) != 1 || clean[0].Code != eventcheck.CodeSpecParityDrift || clean[0].Module != "ordering" || !strings.Contains(clean[0].Message, "no matching Go events module") {
						t.Fatalf("expected single EVENT005 missing-module violation for ordering in eventmap-gen mode (against=%q), got %+v", against, clean)
					}
					continue
				}
				if len(clean) != 0 {
					t.Fatalf("expected 0 violations when only plain/public events changed (mode=%q, against=%q), got %+v", mode, against, clean)
				}
			}
		}

		// Now mutate BOTH payments (eventmap-gen) AND ordering (un-annotated domain/events).
		writeTestFile(t, repo, "services/payments/facts/v1/payment_captured.go", `package v1
type PaymentCaptured struct {
	PaymentID string `+"`json:\"payment_id\"`"+`
	ExtraPay  string `+"`json:\"extra_pay\"`"+`
}
`)
		writeTestFile(t, repo, "services/ordering/domain/events/v1/order_placed.go", `package v1
type OrderPlaced struct {
	OrderID    string `+"`json:\"order_id\"`"+`
	ExtraOrder string `+"`json:\"extra_order\"`"+`
}
`)

		// DiscoveryAuto must catch BOTH payments AND ordering on both Git and FS baselines.
		for _, mode := range []eventcheck.DiscoveryMode{"", eventcheck.DiscoveryAuto} {
			for _, against := range []string{"main", fsBase} {
				violations, err := eventcheck.Check(eventcheck.Options{
					Dir:       repo,
					Against:   against,
					Discovery: mode,
				})
				if err != nil {
					t.Fatalf("Auto Check(mode=%q, against=%q) failed: %v", mode, against, err)
				}
				seenEv := make(map[string]bool)
				for i := range violations {
					seenEv[violations[i].Event] = true
				}
				if !seenEv["PaymentCaptured"] || !seenEv["OrderPlaced"] {
					t.Fatalf("DiscoveryAuto(%q, %q) must union eventmap-gen and domain/events, got %+v", mode, against, violations)
				}
			}
		}

		// DiscoveryEventmapGen must catch ONLY payments and ignore un-annotated domain/events on both Git and FS.
		for _, against := range []string{"main", fsBase} {
			violations, err := eventcheck.Check(eventcheck.Options{
				Dir:       repo,
				Against:   against,
				Discovery: eventcheck.DiscoveryEventmapGen,
			})
			if err != nil {
				t.Fatalf("EventmapGen Check(against=%q) failed: %v", against, err)
			}
			if len(violations) == 0 {
				t.Fatalf("expected PaymentCaptured violations in eventmap-gen mode (against=%q)", against)
			}
			sawPayment := false
			for i := range violations {
				v := violations[i]
				if v.Event == "PaymentCaptured" {
					sawPayment = true
					continue
				}
				if v.Code == eventcheck.CodeSpecParityDrift && v.Module == "ordering" && strings.Contains(v.Message, "no matching Go events module") {
					continue
				}
				t.Fatalf("DiscoveryEventmapGen(against=%q) leaked non-eventmap-gen violation: %+v", against, v)
			}
			if !sawPayment {
				t.Fatalf("expected PaymentCaptured violations in eventmap-gen mode (against=%q), got %+v", against, violations)
			}
		}
	})

	t.Run("eventmap_gen_without_targets_returns_zero_events_and_invalid_mode_errors", func(t *testing.T) {
		t.Parallel()

		repo := t.TempDir()
		initGitRepo(t, repo)

		writeTestFile(t, repo, "go.mod", "module example.com/legacy\n\ngo 1.27.4\n")
		writeTestFile(t, repo, "specs/ordering.choreo", `context ordering {
  event OrderCreated v1 {
    fields {
      order_id: string
    }
  }
}
`)
		writeTestFile(t, repo, "internal/ordering/domain/events/v1/order_created.go", `package v1
type OrderCreated struct {
	OrderID string `+"`json:\"order_id\"`"+`
}
`)
		gitCommit(t, repo, "feat: domain/events without eventmap-gen")

		// Mutate v1 in working tree.
		writeTestFile(t, repo, "internal/ordering/domain/events/v1/order_created.go", `package v1
type OrderCreated struct {
	OrderID int64 `+"`json:\"order_id\"`"+`
}
`)

		// Auto detects the breaking change & spec drift.
		autoDrift, err := eventcheck.Check(eventcheck.Options{
			Dir:       repo,
			Against:   "main",
			Discovery: eventcheck.DiscoveryAuto,
		})
		if err != nil || len(autoDrift) == 0 {
			t.Fatalf("expected auto discovery to detect drift, got err=%v violations=%+v", err, autoDrift)
		}

		// Strictly eventmap-gen finds 0 Go targets: repo still flags the .choreo context with EVENT005,
		// while the leaf domain/events dir (no .choreo files) returns 0 violations cleanly.
		repoStrict, repoStrictErr := eventcheck.Check(eventcheck.Options{
			Dir:       repo,
			Against:   "main",
			Discovery: eventcheck.DiscoveryEventmapGen,
		})
		if repoStrictErr != nil {
			t.Fatalf("Check(dir=%s, eventmap-gen) unexpected error: %v", repo, repoStrictErr)
		}
		if len(repoStrict) != 1 || repoStrict[0].Code != eventcheck.CodeSpecParityDrift || repoStrict[0].Module != "ordering" || !strings.Contains(repoStrict[0].Message, "no matching Go events module") {
			t.Fatalf("expected single EVENT005 missing-module violation for ordering in eventmap-gen mode, got %+v", repoStrict)
		}

		leafDir := filepath.Join(repo, "internal", "ordering", "domain", "events")
		leafViolations, leafErr := eventcheck.Check(eventcheck.Options{
			Dir:       leafDir,
			Against:   "main",
			Discovery: eventcheck.DiscoveryEventmapGen,
		})
		if leafErr != nil {
			t.Fatalf("Check(dir=%s, eventmap-gen) unexpected error: %v", leafDir, leafErr)
		}
		if len(leafViolations) != 0 {
			t.Fatalf("expected 0 violations in eventmap-gen mode with zero targets and no .choreo (dir=%s), got %+v", leafDir, leafViolations)
		}

		// Invalid discovery mode must return a clear error.
		if _, err := eventcheck.Check(eventcheck.Options{
			Dir:       repo,
			Discovery: eventcheck.DiscoveryMode("bogus"),
		}); err == nil {
			t.Fatal("expected error for unsupported DiscoveryMode")
		}
	})
}

func TestCheck_RuleEVENT006_EncryptionParity(t *testing.T) {
	t.Parallel()

	t.Run("valid_erasable_and_rotatable_with_directive_and_custom_codecs", func(t *testing.T) {
		t.Parallel()

		dir := t.TempDir()
		writeTestFile(t, dir, "go.mod", "module example.com/encapp\n\ngo 1.27.4\n")
		writeTestFile(t, dir, "specs/customers.choreo", `context customers {
  event CustomerRegistered v1 {
    fields {
      customer_id: uuid
      email: string @encrypt(erasable)
      backup_phone: string? @encrypt(erasable) @optional
      ssn: string @encrypt(rotatable, by: customer_id)
    }
  }
  event CustomerRegistered v2 {
    fields {
      customer_id: uuid
      email: string @encrypt(erasable)
      ssn: string @encrypt(rotatable, by: customer_id)
    }
  }
}
`)
		writeTestFile(t, dir, "internal/customers/domain/events/v1/customer_registered.go", `package v1
type CustomerRegistered struct {
	CustomerID  string  `+"`json:\"customer_id\"`"+`
	Email       string  `+"`json:\"email\"`"+`
	BackupPhone *string `+"`json:\"backup_phone,omitempty\"`"+`
	SSN         string  `+"`json:\"ssn\"`"+`
}
`)
		writeTestFile(t, dir, "internal/customers/domain/events/v2/customer_registered.go", `package v2
type CustomerRegistered struct {
	CustomerID string `+"`json:\"customer_id\"`"+`
	Email      string `+"`json:\"email\"`"+`
	SSN        string `+"`json:\"ssn\"`"+`
}
`)
		writeTestFile(t, dir, "internal/customers/infra/persistence/generate.go", `package persistence

//go:generate go run eventsalsa.dev/store/cmd/eventmap-gen -input ../../domain/events -output . -package persistence -custom CustomerRegistered.v1.Email,CustomerRegistered.v1.BackupPhone,CustomerRegistered.SSN,CustomerRegistered.v2.Email
`)
		writeTestFile(t, dir, "internal/customers/infra/persistence/event_mapping.gen.go", `// Code generated by eventmap-gen. DO NOT EDIT.

package persistence

import (
	"eventsalsa.dev/store"

	v1 "example.com/encapp/internal/customers/domain/events/v1"
	v2 "example.com/encapp/internal/customers/domain/events/v2"
)

type FieldCodec[D any, E any, V any] struct{}

type CustomCodecs[D any] struct {
	CustomerRegisteredV1Email       FieldCodec[D, v1.CustomerRegistered, string]
	CustomerRegisteredV1BackupPhone FieldCodec[D, v1.CustomerRegistered, *string]
	CustomerRegisteredV1SSN         FieldCodec[D, v1.CustomerRegistered, string]
	CustomerRegisteredV2Email       FieldCodec[D, v2.CustomerRegistered, string]
	CustomerRegisteredV2SSN         FieldCodec[D, v2.CustomerRegistered, string]
}

var (
	_ = v1.CustomerRegistered{}
	_ = v2.CustomerRegistered{}
	_ store.Event
)
`)

		for _, mode := range []eventcheck.DiscoveryMode{eventcheck.DiscoveryAuto, eventcheck.DiscoveryEventmapGen} {
			violations, err := eventcheck.Check(eventcheck.Options{
				Dir:       dir,
				Discovery: mode,
			})
			if err != nil {
				t.Fatalf("Check(mode=%q) failed: %v", mode, err)
			}
			if len(violations) != 0 {
				t.Fatalf("expected 0 violations (mode=%q), got %+v", mode, violations)
			}
		}
	})

	t.Run("state_based_context_without_eventmap_gen_has_zero_false_positives", func(t *testing.T) {
		t.Parallel()

		dir := t.TempDir()
		writeTestFile(t, dir, "go.mod", "module example.com/mixedenc\n\ngo 1.27.4\n")
		// State-based context with @encrypt in .choreo and domain/events/v1 without eventmap-gen.
		writeTestFile(t, dir, "specs/accounts.choreo", `context accounts {
  event AccountOpened v1 {
    fields {
      account_id: uuid
      owner_email: string @encrypt(erasable, by: owner_id)
      owner_id: uuid
    }
  }
}
`)
		writeTestFile(t, dir, "internal/accounts/domain/events/v1/account_opened.go", `package v1
type AccountOpened struct {
	AccountID  string `+"`json:\"account_id\"`"+`
	OwnerEmail string `+"`json:\"owner_email\"`"+`
	OwnerID    string `+"`json:\"owner_id\"`"+`
}
`)
		// Event-sourced sibling context WITH eventmap-gen properly configured.
		writeTestFile(t, dir, "specs/orders.choreo", `context orders {
  event OrderSubmitted v1 {
    fields {
      order_id: uuid
      shipping_address: string @encrypt(erasable, by: customer_id)
      customer_id: uuid
    }
  }
}
`)
		writeTestFile(t, dir, "internal/orders/domain/events/v1/order_submitted.go", `package v1
type OrderSubmitted struct {
	OrderID         string `+"`json:\"order_id\"`"+`
	ShippingAddress string `+"`json:\"shipping_address\"`"+`
	CustomerID      string `+"`json:\"customer_id\"`"+`
}
`)
		writeTestFile(t, dir, "internal/orders/infra/persistence/generate.go", `package persistence

//go:generate go run eventsalsa.dev/store/cmd/eventmap-gen -input ../../domain/events -output . -package persistence -custom OrderSubmitted.v1.ShippingAddress
`)

		violations, err := eventcheck.CheckDir(dir)
		if err != nil {
			t.Fatalf("CheckDir failed: %v", err)
		}
		if len(violations) != 1 ||
			violations[0].Code != eventcheck.CodeEncryptionParity ||
			violations[0].Module != "accounts" ||
			violations[0].Event != "AccountOpened" ||
			violations[0].Field != "owner_email" ||
			violations[0].File != "specs/accounts.choreo" ||
			!strings.Contains(violations[0].Message, "-skip-encryption-parity") {
			t.Fatalf("expected single EVENT006 for accounts.AccountOpened.owner_email referencing -skip-encryption-parity, got %+v", violations)
		}

		skipped, err := eventcheck.Check(eventcheck.Options{
			Dir:                  dir,
			SkipEncryptionParity: true,
		})
		if err != nil {
			t.Fatalf("Check with SkipEncryptionParity failed: %v", err)
		}
		if len(skipped) != 0 {
			t.Fatalf("expected 0 violations with SkipEncryptionParity: true, got %+v", skipped)
		}
	})

	t.Run("detects_missing_custom_directive_and_missing_custom_codecs", func(t *testing.T) {
		t.Parallel()

		// Case 1: eventmap-gen directive omits -custom entirely.
		noCustomDir := t.TempDir()
		writeTestFile(t, noCustomDir, "go.mod", "module example.com/nocustom\n\ngo 1.27.4\n")
		writeTestFile(t, noCustomDir, "specs/orders.choreo", `context orders {
  event OrderSubmitted v1 {
    fields {
      order_id: uuid
      customer_id: uuid
      shipping_address: string @encrypt(erasable, by: customer_id)
    }
  }
}
`)
		writeTestFile(t, noCustomDir, "internal/orders/domain/events/v1/order_submitted.go", `package v1
type OrderSubmitted struct {
	OrderID         string `+"`json:\"order_id\"`"+`
	CustomerID      string `+"`json:\"customer_id\"`"+`
	ShippingAddress string `+"`json:\"shipping_address\"`"+`
}
`)
		writeTestFile(t, noCustomDir, "internal/orders/infra/persistence/generate.go", `package persistence

//go:generate go run eventsalsa.dev/store/cmd/eventmap-gen -input ../../domain/events -output . -package persistence
`)
		v1, err := eventcheck.CheckDir(noCustomDir)
		if err != nil {
			t.Fatalf("CheckDir(noCustomDir) failed: %v", err)
		}
		if len(v1) != 1 || v1[0].Code != eventcheck.CodeEncryptionParity || v1[0].Rule != "encryption-codec-parity" || v1[0].Field != "shipping_address" {
			t.Fatalf("expected single EVENT006 for shipping_address, got %+v", v1)
		}

		// Case 2: directive has -custom, but generated event_mapping.gen.go lacks CustomCodecs field.
		staleGenDir := t.TempDir()
		writeTestFile(t, staleGenDir, "go.mod", "module example.com/stalegen\n\ngo 1.27.4\n")
		writeTestFile(t, staleGenDir, "specs/orders.choreo", `context orders {
  event OrderSubmitted v1 {
    fields {
      order_id: uuid
      shipping_address: string @encrypt(erasable)
      tax_secret: string @encrypt(rotatable)
    }
  }
}
`)
		writeTestFile(t, staleGenDir, "internal/orders/domain/events/v1/order_submitted.go", `package v1
type OrderSubmitted struct {
	OrderID         string `+"`json:\"order_id\"`"+`
	ShippingAddress string `+"`json:\"shipping_address\"`"+`
	TaxSecret       string `+"`json:\"tax_secret\"`"+`
}
`)
		writeTestFile(t, staleGenDir, "internal/orders/infra/persistence/generate.go", `package persistence

//go:generate go run eventsalsa.dev/store/cmd/eventmap-gen -input ../../domain/events -output . -package persistence -custom OrderSubmitted.v1.ShippingAddress,OrderSubmitted.v1.TaxSecret
`)
		writeTestFile(t, staleGenDir, "internal/orders/infra/persistence/event_mapping.gen.go", `// Code generated by eventmap-gen. DO NOT EDIT.

package persistence

import (
	"eventsalsa.dev/store"
	v1 "example.com/stalegen/internal/orders/domain/events/v1"
)

type FieldCodec[D any, E any, V any] struct{}

type CustomCodecs[D any] struct {
	OrderSubmittedV1ShippingAddress FieldCodec[D, v1.OrderSubmitted, string]
}

var _ = v1.OrderSubmitted{}
var _ store.Event
`)
		v2, err := eventcheck.CheckDir(staleGenDir)
		if err != nil {
			t.Fatalf("CheckDir(staleGenDir) failed: %v", err)
		}
		if len(v2) != 1 || v2[0].Code != eventcheck.CodeEncryptionParity || v2[0].Field != "tax_secret" || !strings.Contains(v2[0].Message, "CustomCodecs") {
			t.Fatalf("expected single EVENT006 for missing tax_secret in CustomCodecs, got %+v", v2)
		}

		// Case 3: generated file only (no generate.go) missing CustomCodecs entirely -> EVENT006, then passes when nested CustomCodecs covers it.
		genOnlyDir := t.TempDir()
		writeTestFile(t, genOnlyDir, "go.mod", "module example.com/genonly\n\ngo 1.27.4\n")
		writeTestFile(t, genOnlyDir, "specs/billing.choreo", `context billing {
  event InvoiceCreated v1 {
    fields {
      invoice_id: uuid
      tax_id: string @encrypt(rotatable)
    }
  }
}
`)
		writeTestFile(t, genOnlyDir, "internal/billing/facts/v1/invoice_created.go", `package v1
type InvoiceCreated struct {
	InvoiceID string `+"`json:\"invoice_id\"`"+`
	TaxID     string `+"`json:\"tax_id\"`"+`
}
`)
		writeTestFile(t, genOnlyDir, "internal/billing/pg/event_mapping.gen.go", `// Code generated by eventmap-gen. DO NOT EDIT.
package pg
import (
	"eventsalsa.dev/store"
	v1 "example.com/genonly/internal/billing/facts/v1"
)
var _ = v1.InvoiceCreated{}
var _ store.Event
`)
		v3, err := eventcheck.Check(eventcheck.Options{Dir: genOnlyDir, Discovery: eventcheck.DiscoveryEventmapGen})
		if err != nil {
			t.Fatalf("Check(genOnlyDir missing) failed: %v", err)
		}
		if len(v3) != 1 || v3[0].Code != eventcheck.CodeEncryptionParity || v3[0].Field != "tax_id" {
			t.Fatalf("expected EVENT006 for missing CustomCodecs in generated file, got %+v", v3)
		}

		writeTestFile(t, genOnlyDir, "internal/billing/pg/event_mapping.gen.go", `// Code generated by eventmap-gen. DO NOT EDIT.
package pg
import (
	"eventsalsa.dev/store"
	v1 "example.com/genonly/internal/billing/facts/v1"
)
type FieldCodec[D any, E any, V any] struct{}
type CustomCodecs[D any] struct {
	InvoiceCreatedV1 struct {
		TaxID FieldCodec[D, v1.InvoiceCreated, string]
	}
}
var _ = v1.InvoiceCreated{}
var _ store.Event
`)
		v4, err := eventcheck.Check(eventcheck.Options{Dir: genOnlyDir, Discovery: eventcheck.DiscoveryEventmapGen})
		if err != nil {
			t.Fatalf("Check(genOnlyDir covered) failed: %v", err)
		}
		if len(v4) != 0 {
			t.Fatalf("expected 0 violations once nested CustomCodecs covers field, got %+v", v4)
		}
	})

	t.Run("repeated_custom_flag_uses_last_value_matching_flag_string", func(t *testing.T) {
		t.Parallel()

		dir := t.TempDir()
		writeTestFile(t, dir, "go.mod", "module example.com/repcustom\n\ngo 1.27.4\n")
		writeTestFile(t, dir, "specs/orders.choreo", `context orders {
  event OrderSubmitted v1 {
    fields {
      order_id: uuid
      shipping_address: string @encrypt(erasable)
      tax_secret: string @encrypt(rotatable)
    }
  }
}
`)
		writeTestFile(t, dir, "internal/orders/domain/events/v1/order_submitted.go", `package v1
type OrderSubmitted struct {
	OrderID         string `+"`json:\"order_id\"`"+`
	ShippingAddress string `+"`json:\"shipping_address\"`"+`
	TaxSecret       string `+"`json:\"tax_secret\"`"+`
}
`)
		writeTestFile(t, dir, "internal/orders/infra/persistence/generate.go", `package persistence

//go:generate go run eventsalsa.dev/store/cmd/eventmap-gen -input ../../domain/events -output . -package persistence -custom OrderSubmitted.v1.ShippingAddress -custom OrderSubmitted.v1.TaxSecret
`)

		violations, err := eventcheck.CheckDir(dir)
		if err != nil {
			t.Fatalf("CheckDir failed: %v", err)
		}
		if len(violations) != 1 || violations[0].Code != eventcheck.CodeEncryptionParity || violations[0].Field != "shipping_address" {
			t.Fatalf("expected single EVENT006 for overwritten first -custom flag shipping_address, got %+v", violations)
		}
	})

	t.Run("versioned_input_dir_directive_matches_event_root_and_scopes_versions", func(t *testing.T) {
		t.Parallel()

		// Happy: monorepo layout with go.mod under services/backend and -input ../../domain/events/v1.
		happyDir := t.TempDir()
		writeTestFile(t, happyDir, "services/backend/go.mod", "module example.com/lib/backend\n\ngo 1.27.5\n")
		writeTestFile(t, happyDir, "specs/lending/lending.choreo", `context lending {
  event PatronRegistered v1 {
    fields {
      patron_id: uuid
      email: string @encrypt(erasable)
      phone: string @encrypt(erasable)
    }
  }
}
`)
		writeTestFile(t, happyDir, "services/backend/internal/component/lending/domain/events/v1/patron_registered.go", `package v1
type PatronRegistered struct {
	PatronID string `+"`json:\"patron_id\"`"+`
	Email    string `+"`json:\"email\"`"+`
	Phone    string `+"`json:\"phone\"`"+`
}
`)
		writeTestFile(t, happyDir, "services/backend/internal/component/lending/infra/persistence/generate.go", `package persistence

//go:generate go run eventsalsa.dev/store/cmd/eventmap-gen -input ../../domain/events/v1 -output . -package persistence -custom PatronRegistered.Email,PatronRegistered.Phone
`)
		writeTestFile(t, happyDir, "services/backend/internal/component/lending/infra/persistence/event_mapping.gen.go", `// Code generated by eventmap-gen. DO NOT EDIT.
package persistence

import (
	"eventsalsa.dev/store"
	v1 "example.com/lib/backend/internal/component/lending/domain/events/v1"
)

type FieldCodec[D any, E any, V any] struct{}
type CustomCodecs[D any] struct {
	PatronRegisteredV1Email FieldCodec[D, v1.PatronRegistered, string]
	PatronRegisteredV1Phone FieldCodec[D, v1.PatronRegistered, string]
}

var (
	_ = v1.PatronRegistered{}
	_ store.Event
)
`)
		for _, mode := range []eventcheck.DiscoveryMode{eventcheck.DiscoveryAuto, eventcheck.DiscoveryEventmapGen} {
			violations, err := eventcheck.Check(eventcheck.Options{Dir: happyDir, Discovery: mode})
			if err != nil {
				t.Fatalf("Check(happyDir, mode=%q) failed: %v", mode, err)
			}
			if len(violations) != 0 {
				t.Fatalf("expected 0 violations (mode=%q), got %+v", mode, violations)
			}
		}

		// Fail A: -input ../../domain/events/v1 omits -custom and no event_mapping.gen.go exists yet.
		missingCustomDir := t.TempDir()
		writeTestFile(t, missingCustomDir, "services/backend/go.mod", "module example.com/lib/backend\n\ngo 1.27.5\n")
		writeTestFile(t, missingCustomDir, "specs/lending/lending.choreo", `context lending {
  event PatronRegistered v1 {
    fields {
      patron_id: uuid
      email: string @encrypt(erasable)
      phone: string @encrypt(erasable)
    }
  }
}
`)
		writeTestFile(t, missingCustomDir, "services/backend/internal/component/lending/domain/events/v1/patron_registered.go", `package v1
type PatronRegistered struct {
	PatronID string `+"`json:\"patron_id\"`"+`
	Email    string `+"`json:\"email\"`"+`
	Phone    string `+"`json:\"phone\"`"+`
}
`)
		writeTestFile(t, missingCustomDir, "services/backend/internal/component/lending/infra/persistence/generate.go", `package persistence

//go:generate go run eventsalsa.dev/store/cmd/eventmap-gen -input ../../domain/events/v1 -output . -package persistence
`)
		vA, err := eventcheck.CheckDir(missingCustomDir)
		if err != nil {
			t.Fatalf("CheckDir(missingCustomDir) failed: %v", err)
		}
		if len(vA) != 2 {
			t.Fatalf("expected 2 EVENT006 violations for email & phone, got %+v", vA)
		}
		for _, v := range vA {
			if v.Code != eventcheck.CodeEncryptionParity || v.Rule != "encryption-codec-parity" {
				t.Fatalf("expected EVENT006 violation, got %+v", v)
			}
		}

		// Fail B: event_mapping.gen.go covers both fields, but -input .../v1 directive omits phone.
		writeTestFile(t, missingCustomDir, "services/backend/internal/component/lending/infra/persistence/generate.go", `package persistence

//go:generate go run eventsalsa.dev/store/cmd/eventmap-gen -input ../../domain/events/v1 -output . -package persistence -custom PatronRegistered.Email
`)
		writeTestFile(t, missingCustomDir, "services/backend/internal/component/lending/infra/persistence/event_mapping.gen.go", `// Code generated by eventmap-gen. DO NOT EDIT.
package persistence

import (
	"eventsalsa.dev/store"
	v1 "example.com/lib/backend/internal/component/lending/domain/events/v1"
)

type FieldCodec[D any, E any, V any] struct{}
type CustomCodecs[D any] struct {
	PatronRegisteredV1Email FieldCodec[D, v1.PatronRegistered, string]
	PatronRegisteredV1Phone FieldCodec[D, v1.PatronRegistered, string]
}

var (
	_ = v1.PatronRegistered{}
	_ store.Event
)
`)
		vB, err := eventcheck.CheckDir(missingCustomDir)
		if err != nil {
			t.Fatalf("CheckDir(missingCustomDir with gen) failed: %v", err)
		}
		if len(vB) != 1 || vB[0].Code != eventcheck.CodeEncryptionParity || vB[0].Field != "phone" || !strings.Contains(vB[0].Message, "covered in CustomCodecs") {
			t.Fatalf("expected single EVENT006 for phone covered in CustomCodecs but missing from directive, got %+v", vB)
		}

		// Edge: wrong version qualifier in -input .../v1 directive does not satisfy v1.
		writeTestFile(t, missingCustomDir, "services/backend/internal/component/lending/infra/persistence/generate.go", `package persistence

//go:generate go run eventsalsa.dev/store/cmd/eventmap-gen -input ../../domain/events/v1 -output . -package persistence -custom PatronRegistered.Email,PatronRegistered.v2.Phone
`)
		vWrongVer, err := eventcheck.CheckDir(missingCustomDir)
		if err != nil {
			t.Fatalf("CheckDir(wrong version qualifier) failed: %v", err)
		}
		if len(vWrongVer) != 1 || vWrongVer[0].Code != eventcheck.CodeEncryptionParity || vWrongVer[0].Field != "phone" {
			t.Fatalf("expected single EVENT006 for mismatched version qualifier on phone, got %+v", vWrongVer)
		}

		// Edge: version scoping keeps v1 and v2 directives independent.
		multiVerDir := t.TempDir()
		writeTestFile(t, multiVerDir, "go.mod", "module example.com/multiver\n\ngo 1.27.5\n")
		writeTestFile(t, multiVerDir, "specs/orders.choreo", `context orders {
  event OrderSubmitted v1 {
    fields {
      order_id: uuid
      email: string @encrypt(erasable)
    }
  }
  event OrderSubmitted v2 {
    fields {
      order_id: uuid
      email: string @encrypt(erasable)
    }
  }
}
`)
		writeTestFile(t, multiVerDir, "internal/orders/domain/events/v1/order_submitted.go", `package v1
type OrderSubmitted struct {
	OrderID string `+"`json:\"order_id\"`"+`
	Email   string `+"`json:\"email\"`"+`
}
`)
		writeTestFile(t, multiVerDir, "internal/orders/domain/events/v2/order_submitted.go", `package v2
type OrderSubmitted struct {
	OrderID string `+"`json:\"order_id\"`"+`
	Email   string `+"`json:\"email\"`"+`
}
`)
		writeTestFile(t, multiVerDir, "internal/orders/infra/persistence/generate.go", `package persistence

//go:generate go run eventsalsa.dev/store/cmd/eventmap-gen -input ../../domain/events/v1 -output . -package persistence -custom OrderSubmitted.Email
`)
		// Only v1 directive exists: v1 passes and v1's generate.go is NOT blamed; uncovered v2 emits EVENT006 pointing at specs/orders.choreo.
		vOnlyV1, err := eventcheck.CheckDir(multiVerDir)
		if err != nil {
			t.Fatalf("CheckDir(multiVerDir v1 only) failed: %v", err)
		}
		if len(vOnlyV1) != 1 ||
			vOnlyV1[0].Code != eventcheck.CodeEncryptionParity ||
			vOnlyV1[0].Version != 2 ||
			vOnlyV1[0].File != "specs/orders.choreo" ||
			!strings.Contains(vOnlyV1[0].Message, "-skip-encryption-parity") {
			t.Fatalf("expected single EVENT006 on uncovered v2 (specs/orders.choreo), got %+v", vOnlyV1)
		}

		// Adding a v2 directive without -custom flags v2 specifically at the v2 directive line (line 4).
		writeTestFile(t, multiVerDir, "internal/orders/infra/persistence/generate.go", `package persistence

//go:generate go run eventsalsa.dev/store/cmd/eventmap-gen -input ../../domain/events/v1 -output . -package persistence -custom OrderSubmitted.Email
//go:generate go run eventsalsa.dev/store/cmd/eventmap-gen -input ../../domain/events/v2 -output . -package persistence
`)
		vSplit, err := eventcheck.CheckDir(multiVerDir)
		if err != nil {
			t.Fatalf("CheckDir(multiVerDir split) failed: %v", err)
		}
		if len(vSplit) != 1 || vSplit[0].Code != eventcheck.CodeEncryptionParity || vSplit[0].Version != 2 || vSplit[0].Line != 4 {
			t.Fatalf("expected single EVENT006 for v2 at line 4, got %+v", vSplit)
		}
	})

	t.Run("generated_files_scoped_per_version", func(t *testing.T) {
		t.Parallel()

		const multiVerSpec = `context orders {
  event OrderSubmitted v1 {
    fields {
      order_id: uuid
      email: string @encrypt(erasable)
    }
  }
  event OrderSubmitted v2 {
    fields {
      order_id: uuid
      email: string @encrypt(erasable)
    }
  }
}
`
		const eventV1 = `package v1
type OrderSubmitted struct {
	OrderID string ` + "`json:\"order_id\"`" + `
	Email   string ` + "`json:\"email\"`" + `
}
`
		const eventV2 = `package v2
type OrderSubmitted struct {
	OrderID string ` + "`json:\"order_id\"`" + `
	Email   string ` + "`json:\"email\"`" + `
}
`
		const genV1Covered = `// Code generated by eventmap-gen. DO NOT EDIT.
package v1
import (
	"eventsalsa.dev/store"
	ev1 "example.com/scoped/internal/orders/domain/events/v1"
)
type FieldCodec[D any, E any, V any] struct{}
type CustomCodecs[D any] struct {
	OrderSubmittedV1Email FieldCodec[D, ev1.OrderSubmitted, string]
}
var _ = ev1.OrderSubmitted{}
var _ store.Event
`
		const genV1Missing = `// Code generated by eventmap-gen. DO NOT EDIT.
package v1
import (
	"eventsalsa.dev/store"
	ev1 "example.com/scoped/internal/orders/domain/events/v1"
)
var _ = ev1.OrderSubmitted{}
var _ store.Event
`
		const genV2Missing = `// Code generated by eventmap-gen. DO NOT EDIT.
package v2
import (
	"eventsalsa.dev/store"
	ev2 "example.com/scoped/internal/orders/domain/events/v2"
)
var _ = ev2.OrderSubmitted{}
var _ store.Event
`

		setupOrders := func(t *testing.T) string {
			t.Helper()
			dir := t.TempDir()
			writeTestFile(t, dir, "go.mod", "module example.com/scoped\n\ngo 1.27.5\n")
			writeTestFile(t, dir, "specs/orders.choreo", multiVerSpec)
			writeTestFile(t, dir, "internal/orders/domain/events/v1/order_submitted.go", eventV1)
			writeTestFile(t, dir, "internal/orders/domain/events/v2/order_submitted.go", eventV2)
			return dir
		}

		// Only v1 generated file exists (covering v1): uncovered v2 reports EVENT006.
		onlyV1CoveredDir := setupOrders(t)
		writeTestFile(t, onlyV1CoveredDir, "internal/orders/store/v1/event_mapping.gen.go", genV1Covered)
		gotOnlyV1Covered, err := eventcheck.CheckDir(onlyV1CoveredDir)
		if err != nil {
			t.Fatalf("CheckDir(onlyV1CoveredDir) failed: %v", err)
		}
		if len(gotOnlyV1Covered) != 1 ||
			gotOnlyV1Covered[0].Code != eventcheck.CodeEncryptionParity ||
			gotOnlyV1Covered[0].Version != 2 ||
			gotOnlyV1Covered[0].File != "specs/orders.choreo" ||
			!strings.Contains(gotOnlyV1Covered[0].Message, "-skip-encryption-parity") {
			t.Fatalf("expected single EVENT006 on uncovered v2, got %+v", gotOnlyV1Covered)
		}

		// Only v1 generated file exists (missing CustomCodecs): reports v1 blaming store/v1 and uncovered v2 blaming specs/orders.choreo.
		onlyV1MissingDir := setupOrders(t)
		writeTestFile(t, onlyV1MissingDir, "internal/orders/store/v1/event_mapping.gen.go", genV1Missing)
		gotOnlyV1, err := eventcheck.CheckDir(onlyV1MissingDir)
		if err != nil {
			t.Fatalf("CheckDir(onlyV1MissingDir) failed: %v", err)
		}
		if len(gotOnlyV1) != 2 {
			t.Fatalf("expected 2 EVENT006 violations (v1 and uncovered v2), got %+v", gotOnlyV1)
		}
		var sawV1Missing, sawV2Uncovered bool
		for _, v := range gotOnlyV1 {
			switch v.Version {
			case 1:
				sawV1Missing = v.Code == eventcheck.CodeEncryptionParity && v.File == "internal/orders/store/v1/event_mapping.gen.go"
			case 2:
				sawV2Uncovered = v.Code == eventcheck.CodeEncryptionParity && v.File == "specs/orders.choreo" && strings.Contains(v.Message, "-skip-encryption-parity")
			}
		}
		if !sawV1Missing || !sawV2Uncovered {
			t.Fatalf("expected EVENT006 on v1 (store/v1/event_mapping.gen.go) and uncovered v2 (specs/orders.choreo), got %+v", gotOnlyV1)
		}

		// Separate v1 (covered) and v2 (missing) generated files: reports v2 blaming store/v2/event_mapping.gen.go.
		splitGenDir := setupOrders(t)
		writeTestFile(t, splitGenDir, "internal/orders/store/v1/event_mapping.gen.go", genV1Covered)
		writeTestFile(t, splitGenDir, "internal/orders/store/v2/event_mapping.gen.go", genV2Missing)
		gotSplit, err := eventcheck.CheckDir(splitGenDir)
		if err != nil {
			t.Fatalf("CheckDir(splitGenDir) failed: %v", err)
		}
		if len(gotSplit) != 1 ||
			gotSplit[0].Code != eventcheck.CodeEncryptionParity ||
			gotSplit[0].Version != 2 ||
			gotSplit[0].File != "internal/orders/store/v2/event_mapping.gen.go" ||
			!strings.Contains(gotSplit[0].Message, "internal/orders/store/v2/event_mapping.gen.go") {
			t.Fatalf("expected single EVENT006 on v2 blaming store/v2/event_mapping.gen.go, got %+v", gotSplit)
		}

		// Unversioned directive without -custom + v1-only covered generated file + no v2 generated file.
		directiveNoV2Dir := setupOrders(t)
		writeTestFile(t, directiveNoV2Dir, "internal/orders/store/v1/event_mapping.gen.go", genV1Covered)
		writeTestFile(t, directiveNoV2Dir, "internal/orders/store/generate.go", `package store
//go:generate go run eventsalsa.dev/store/cmd/eventmap-gen -input ../domain/events -output . -package store
`)
		gotDirNoV2, err := eventcheck.CheckDir(directiveNoV2Dir)
		if err != nil {
			t.Fatalf("CheckDir(directiveNoV2Dir) failed: %v", err)
		}
		if len(gotDirNoV2) != 2 {
			t.Fatalf("expected 2 EVENT006 violations (v1 and v2), got %+v", gotDirNoV2)
		}
		for _, v := range gotDirNoV2 {
			switch v.Version {
			case 1:
				if !strings.Contains(v.Message, "covered in CustomCodecs") {
					t.Errorf("expected v1 diagnostic to mention covered CustomCodecs, got %+v", v)
				}
			case 2:
				if strings.Contains(v.Message, "CustomCodecs") || strings.Contains(v.Message, "store/v1") {
					t.Errorf("expected v2 diagnostic to report only missing -custom directive, got %+v", v)
				}
			default:
				t.Errorf("unexpected violation version: %+v", v)
			}
		}

		// Unversioned directive without -custom + v1 covered + v2 missing names store/v2/event_mapping.gen.go.
		directiveBothDir := setupOrders(t)
		writeTestFile(t, directiveBothDir, "internal/orders/store/v1/event_mapping.gen.go", genV1Covered)
		writeTestFile(t, directiveBothDir, "internal/orders/store/v2/event_mapping.gen.go", genV2Missing)
		writeTestFile(t, directiveBothDir, "internal/orders/store/generate.go", `package store
//go:generate go run eventsalsa.dev/store/cmd/eventmap-gen -input ../domain/events -output . -package store
`)
		gotDirBoth, err := eventcheck.CheckDir(directiveBothDir)
		if err != nil {
			t.Fatalf("CheckDir(directiveBothDir) failed: %v", err)
		}
		if len(gotDirBoth) != 2 {
			t.Fatalf("expected 2 EVENT006 violations (v1 and v2), got %+v", gotDirBoth)
		}
		for _, v := range gotDirBoth {
			if v.Version == 2 && !strings.Contains(v.Message, "internal/orders/store/v2/event_mapping.gen.go") {
				t.Errorf("expected v2 diagnostic to reference store/v2/event_mapping.gen.go, got %+v", v)
			}
		}

		// Shared generated file importing both v1 and v2 reports v2 when only v1 has CustomCodecs.
		sharedDir := setupOrders(t)
		writeTestFile(t, sharedDir, "internal/orders/store/event_mapping.gen.go", `// Code generated by eventmap-gen. DO NOT EDIT.
package store
import (
	"eventsalsa.dev/store"
	ev1 "example.com/scoped/internal/orders/domain/events/v1"
	ev2 "example.com/scoped/internal/orders/domain/events/v2"
)
type FieldCodec[D any, E any, V any] struct{}
type CustomCodecs[D any] struct {
	OrderSubmittedV1Email FieldCodec[D, ev1.OrderSubmitted, string]
}
var _ = ev1.OrderSubmitted{}
var _ = ev2.OrderSubmitted{}
var _ store.Event
`)
		gotShared, err := eventcheck.CheckDir(sharedDir)
		if err != nil {
			t.Fatalf("CheckDir(sharedDir) failed: %v", err)
		}
		if len(gotShared) != 1 ||
			gotShared[0].Code != eventcheck.CodeEncryptionParity ||
			gotShared[0].Version != 2 ||
			gotShared[0].File != "internal/orders/store/event_mapping.gen.go" {
			t.Fatalf("expected single EVENT006 on v2 blaming shared event_mapping.gen.go, got %+v", gotShared)
		}

		// Single generated file importing orders/v1 and billing/v2 scopes versions per event root.
		crossDir := setupOrders(t)
		writeTestFile(t, crossDir, "specs/billing.choreo", `context billing {
  event InvoiceIssued v1 {
    fields {
      invoice_id: uuid
      tax_id: string @encrypt(rotatable)
    }
  }
  event InvoiceIssued v2 {
    fields {
      invoice_id: uuid
      tax_id: string @encrypt(rotatable)
    }
  }
}
`)
		writeTestFile(t, crossDir, "internal/billing/domain/events/v1/invoice_issued.go", `package v1
type InvoiceIssued struct {
	InvoiceID string `+"`json:\"invoice_id\"`"+`
	TaxID     string `+"`json:\"tax_id\"`"+`
}
`)
		writeTestFile(t, crossDir, "internal/billing/domain/events/v2/invoice_issued.go", `package v2
type InvoiceIssued struct {
	InvoiceID string `+"`json:\"invoice_id\"`"+`
	TaxID     string `+"`json:\"tax_id\"`"+`
}
`)
		writeTestFile(t, crossDir, "internal/shared/event_mapping.gen.go", `// Code generated by eventmap-gen. DO NOT EDIT.
package shared
import (
	"eventsalsa.dev/store"
	ov1 "example.com/scoped/internal/orders/domain/events/v1"
	bv2 "example.com/scoped/internal/billing/domain/events/v2"
)
type FieldCodec[D any, E any, V any] struct{}
type CustomCodecs[D any] struct {
	OrderSubmittedV1Email FieldCodec[D, ov1.OrderSubmitted, string]
	InvoiceIssuedV2TaxID  FieldCodec[D, bv2.InvoiceIssued, string]
}
var _ = ov1.OrderSubmitted{}
var _ = bv2.InvoiceIssued{}
var _ store.Event
`)
		gotCross, err := eventcheck.CheckDir(crossDir)
		if err != nil {
			t.Fatalf("CheckDir(crossDir) failed: %v", err)
		}
		if len(gotCross) != 2 {
			t.Fatalf("expected 2 EVENT006 violations (orders v2 and billing v1), got %+v", gotCross)
		}
		var sawOrdersV2, sawBillingV1 bool
		for _, v := range gotCross {
			if v.Code != eventcheck.CodeEncryptionParity || !strings.Contains(v.Message, "-skip-encryption-parity") {
				t.Fatalf("unexpected violation in crossDir: %+v", v)
			}
			if v.Module == "orders" && v.Version == 2 && v.File == "specs/orders.choreo" {
				sawOrdersV2 = true
			}
			if v.Module == "billing" && v.Version == 1 && v.File == "specs/billing.choreo" {
				sawBillingV1 = true
			}
		}
		if !sawOrdersV2 || !sawBillingV1 {
			t.Fatalf("expected EVENT006 for orders v2 and billing v1, got %+v", gotCross)
		}

		// Flat unversioned v1 event package alongside v2 subdir scopes flat import to v1 only and flags uncovered v2.
		flatDir := t.TempDir()
		writeTestFile(t, flatDir, "go.mod", "module example.com/scoped\n\ngo 1.27.5\n")
		writeTestFile(t, flatDir, "specs/orders.choreo", multiVerSpec)
		writeTestFile(t, flatDir, "internal/orders/domain/events/order_submitted.go", `package events
type OrderSubmitted struct {
	OrderID string `+"`json:\"order_id\"`"+`
	Email   string `+"`json:\"email\"`"+`
}
`)
		writeTestFile(t, flatDir, "internal/orders/domain/events/v2/order_submitted.go", eventV2)
		writeTestFile(t, flatDir, "internal/orders/store/v1/event_mapping.gen.go", `// Code generated by eventmap-gen. DO NOT EDIT.
package v1
import (
	"eventsalsa.dev/store"
	ev "example.com/scoped/internal/orders/domain/events"
)
type FieldCodec[D any, E any, V any] struct{}
type CustomCodecs[D any] struct {
	OrderSubmittedV1Email FieldCodec[D, ev.OrderSubmitted, string]
}
var _ = ev.OrderSubmitted{}
var _ store.Event
`)
		gotFlat, err := eventcheck.CheckDir(flatDir)
		if err != nil {
			t.Fatalf("CheckDir(flatDir) failed: %v", err)
		}
		if len(gotFlat) != 1 ||
			gotFlat[0].Code != eventcheck.CodeEncryptionParity ||
			gotFlat[0].Version != 2 ||
			gotFlat[0].File != "specs/orders.choreo" ||
			!strings.Contains(gotFlat[0].Message, "-skip-encryption-parity") {
			t.Fatalf("expected single EVENT006 on uncovered v2 in flatDir, got %+v", gotFlat)
		}
	})

	t.Run("rejects_malformed_encrypt_attributes", func(t *testing.T) {
		t.Parallel()

		for _, badAttr := range []string{
			"@encrypt",
			"@encrypt(permanent)",
			"@encrypt(erasable, scope: user)",
			"@encrypt(erasable, by:)",
			"@encrypt(erasable) @encrypt(rotatable)",
		} {
			badAttr := badAttr
			t.Run(badAttr, func(t *testing.T) {
				t.Parallel()

				dir := t.TempDir()
				writeTestFile(t, dir, "go.mod", "module example.com/badenc\n\ngo 1.27.4\n")
				writeTestFile(t, dir, "specs/users.choreo", "context users {\n  event UserRegistered v1 {\n    fields {\n      email: string "+badAttr+"\n    }\n  }\n}\n")
				writeTestFile(t, dir, "internal/users/domain/events/v1/user_registered.go", "package v1\ntype UserRegistered struct {\n\tEmail string `json:\"email\"`\n}\n")

				if _, err := eventcheck.CheckDir(dir); err == nil {
					t.Fatalf("expected parse error for %s", badAttr)
				}
			})
		}
	})
}

func TestCheck_EmbeddedStructsAndPromotionSemantics(t *testing.T) {
	t.Parallel()

	t.Run("removing_or_mutating_embedded_structs_reports_violations", func(t *testing.T) {
		t.Parallel()

		base := t.TempDir()
		head := t.TempDir()

		writeTestFile(t, base, "go.mod", "module example.com/app\n\ngo 1.27.4\n")
		writeTestFile(t, base, "internal/ordering/domain/events/v1/meta.go", `package v1
import tm "time"
type Meta struct {
	EventID    string  `+"`json:\"event_id\"`"+`
	OccurredAt tm.Time `+"`json:\"occurred_at\"`"+`
	internal   string
}
type Audit struct {
	Actor string `+"`json:\"actor\"`"+`
}
type unexpMeta struct {
	TraceID string `+"`json:\"trace_id\"`"+`
}
type taggedMeta struct {
	SpanID string `+"`json:\"span_id\"`"+`
}
type Envelope[T any] struct {
	Payload T `+"`json:\"payload\"`"+`
}
type MetaAlias = Meta
type Tag string
type unexpStr string
`)
		writeTestFile(t, base, "internal/ordering/domain/events/v1/events.go", `package v1
import "example.com/common/v1"
type OrderCreated struct {
	Meta
	*Audit
	unexpMeta
	taggedMeta `+"`json:\"tagged\"`"+`
	common.Header
	Tag
	unexpStr
	Envelope[string]
	OrderID string `+"`json:\"order_id\"`"+`
}
type OrderShadowed struct {
	MetaAlias
	EventID string `+"`json:\"-\"`"+`
	OmitRef int64  `+"`json:\"omit_ref\"`"+`
}
`)

		writeTestFile(t, head, "go.mod", "module example.com/app\n\ngo 1.27.4\n")
		writeTestFile(t, head, "internal/ordering/domain/events/v1/meta.go", `package v1
import "time"
type Meta struct {
	EventID    string    `+"`json:\"event_id\"`"+`
	OccurredAt time.Time `+"`json:\"occurred_at\"`"+`
	internal   string
}
type Audit struct {
	Actor string `+"`json:\"actor\"`"+`
}
type unexpMeta struct {
	TraceID string `+"`json:\"trace_id\"`"+`
}
type taggedMeta struct {
	SpanID string `+"`json:\"span_id\"`"+`
}
type Envelope[T any] struct {
	Payload T `+"`json:\"payload\"`"+`
}
type MetaAlias = Meta
type Tag string
type unexpStr string
`)
		// Drop Meta, *Audit, unexpMeta, taggedMeta, common.Header, Tag, unexpStr; change Envelope[string] -> Envelope[int64].
		// OrderShadowed keeps MetaAlias (with json:",omitempty", which encoding/json ignores for anonymous structs)
		// and EventID json:"-" (which does not shadow MetaAlias.EventID).
		writeTestFile(t, head, "internal/ordering/domain/events/v1/events.go", `package v1
type OrderCreated struct {
	Envelope[int64]
	OrderID string `+"`json:\"order_id\"`"+`
}
type OrderShadowed struct {
	MetaAlias `+"`json:\",omitempty\"`"+`
	EventID   string `+"`json:\"-\"`"+`
	OmitRef   int64  `+"`json:\"omit_ref\"`"+`
}
`)

		violations, err := eventcheck.Check(eventcheck.Options{Dir: head, Against: base})
		if err != nil {
			t.Fatalf("Check failed: %v", err)
		}

		got := make(map[string]string)
		for i := range violations {
			v := violations[i]
			if v.Event == "OrderShadowed" {
				t.Errorf("unexpected violation on OrderShadowed: %+v", v)
			}
			got[v.Event+":"+v.Field] = v.Code
		}
		want := map[string]string{
			"OrderCreated:event_id":    eventcheck.CodeFieldRemoved,
			"OrderCreated:occurred_at": eventcheck.CodeFieldRemoved,
			"OrderCreated:actor":       eventcheck.CodeFieldRemoved,
			"OrderCreated:trace_id":    eventcheck.CodeFieldRemoved,
			"OrderCreated:tagged":      eventcheck.CodeFieldRemoved,
			"OrderCreated:Header":      eventcheck.CodeFieldRemoved,
			"OrderCreated:Tag":         eventcheck.CodeFieldRemoved,
			"OrderCreated:payload":     eventcheck.CodeTypeChange,
		}
		if len(got) != len(want) {
			t.Fatalf("unexpected violation set: got=%v want=%v (all=%+v)", got, want, violations)
		}
		for k, wantCode := range want {
			if got[k] != wantCode {
				t.Errorf("violation %s: got code %q, want %q", k, got[k], wantCode)
			}
		}
	})

	t.Run("shadowing_ambiguity_diamond_and_cycles_match_encoding_json", func(t *testing.T) {
		t.Parallel()

		base := t.TempDir()
		head := t.TempDir()

		writeTestFile(t, base, "go.mod", "module example.com/app\n\ngo 1.27.4\n")
		writeTestFile(t, base, "internal/ordering/domain/events/v1/events.go", `package v1
type Base struct {
	ID string `+"`json:\"id\"`"+`
}
type Left struct {
	Base
}
type Right struct {
	Base
}
type Diamond struct {
	Left
	Right
}
type untaggedX struct {
	X int64
}
type taggedX struct {
	X string `+"`json:\"X\"`"+`
}
type TaggedWins struct {
	untaggedX
	taggedX
}
type DirectWins struct {
	Base
	ID string `+"`json:\"id\"`"+`
}
type SkippedEmbed struct {
	Base `+"`json:\"-\"`"+`
	Keep string `+"`json:\"keep\"`"+`
}
type SelfNode struct {
	*SelfNode
	Value string `+"`json:\"value\"`"+`
}
type CycleA struct {
	*CycleB
	A string `+"`json:\"a\"`"+`
}
type CycleB struct {
	*CycleA
	B string `+"`json:\"b\"`"+`
}
type DeepShadow struct {
	Left
	Base
}
`)

		writeTestFile(t, head, "go.mod", "module example.com/app\n\ngo 1.27.4\n")
		// Diamond has zero serialized fields (Left.Base.ID and Right.Base.ID cancel out),
		// so replacing its body with an empty struct matches on the wire.
		// TaggedWins keeps only taggedX.X (string), so matching X string json:"X" directly produces 0 violations.
		// DirectWins keeps depth-0 ID (matching Base.ID directly gives 0 violations).
		// SkippedEmbed ignores Base (so removing Base yields 0 violations).
		// SelfNode, CycleA, CycleB terminate cleanly; dropping SelfNode.Value triggers EVENT002.
		// DeepShadow promotes Base.ID at depth 1 over Left.Base.ID at depth 2.
		writeTestFile(t, head, "internal/ordering/domain/events/v1/events.go", `package v1
type Base struct {
	ID string `+"`json:\"id\"`"+`
}
type Left struct {
	Base
}
type Right struct {
	Base
}
type Diamond struct{}
type TaggedWins struct {
	X string `+"`json:\"X\"`"+`
}
type DirectWins struct {
	ID string `+"`json:\"id\"`"+`
}
type SkippedEmbed struct {
	Keep string `+"`json:\"keep\"`"+`
}
type SelfNode struct {
	*SelfNode
}
type CycleA struct {
	*CycleB
	A string `+"`json:\"a\"`"+`
}
type CycleB struct {
	*CycleA
	B string `+"`json:\"b\"`"+`
}
type DeepShadow struct {
	ID string `+"`json:\"id\"`"+`
}
`)

		violations, err := eventcheck.Check(eventcheck.Options{Dir: head, Against: base})
		if err != nil {
			t.Fatalf("Check failed: %v", err)
		}
		if len(violations) != 1 ||
			violations[0].Code != eventcheck.CodeFieldRemoved ||
			violations[0].Event != "SelfNode" ||
			violations[0].Field != "value" {
			t.Fatalf("expected only SelfNode.value EVENT002, got %+v", violations)
		}
	})
}

func TestCheck_GenericLocalTypeDefs(t *testing.T) {
	t.Parallel()

	base := t.TempDir()
	head := t.TempDir()

	writeTestFile(t, base, "go.mod", "module example.com/app\n\ngo 1.27.4\n")
	writeTestFile(t, base, "internal/catalog/domain/events/v1/defs.go", `package v1
import (
	tm "time"
	"example.com/types/v1"
)
type T int
type List[T any] []T
type Opt[T any] *T
type Dict[K comparable, V any] map[K]V
type PairMap[K, V any] map[K]V
type Swapped[A, B any] Dict[B, A]
type StrList = List[string]
type Loop[T any] []Loop[T]
type ItemUpdated struct {
	Tags     List[string]          `+"`json:\"tags\"`"+`
	Counts   List[int32]           `+"`json:\"counts\"`"+`
	Labels   List[string]          `+"`json:\"labels\"`"+`
	Scores   Dict[string, int32]   `+"`json:\"scores\"`"+`
	Pairs    PairMap[string, int64]`+"`json:\"pairs\"`"+`
	Flipped  Swapped[int64, string]`+"`json:\"flipped\"`"+`
	Nested   Opt[List[string]]     `+"`json:\"nested\"`"+`
	Alias    StrList               `+"`json:\"alias\"`"+`
	Prices   List[v1.Money]        `+"`json:\"prices\"`"+`
	Updated  Opt[tm.Time]          `+"`json:\"updated\"`"+`
	Recursive Loop[string]         `+"`json:\"recursive\"`"+`
}
`)

	writeTestFile(t, head, "go.mod", "module example.com/app\n\ngo 1.27.4\n")
	writeTestFile(t, head, "internal/catalog/domain/events/v1/defs.go", `package v1
import (
	"time"
	v1 "example.com/types/v1"
)
type T int
type List[T any] []T
type Opt[T any] *T
type Dict[K comparable, V any] map[K]V
type PairMap[K, V any] map[K]V
type Swapped[A, B any] Dict[B, A]
type StrList = List[string]
type Loop[T any] []Loop[T]
type ItemUpdated struct {
	Tags      []string            `+"`json:\"tags\"`"+`
	Counts    List[int64]         `+"`json:\"counts\"`"+`
	Labels    List[int64]         `+"`json:\"labels\"`"+`
	Scores    map[string]int64    `+"`json:\"scores\"`"+`
	Pairs     map[string]int64    `+"`json:\"pairs\"`"+`
	Flipped   map[string]int64    `+"`json:\"flipped\"`"+`
	Nested    *[]string           `+"`json:\"nested\"`"+`
	Alias     []string            `+"`json:\"alias\"`"+`
	Prices    []v1.Money          `+"`json:\"prices\"`"+`
	Updated   *time.Time          `+"`json:\"updated\"`"+`
	Recursive Loop[string]        `+"`json:\"recursive\"`"+`
}
`)

	violations, err := eventcheck.Check(eventcheck.Options{Dir: head, Against: base})
	if err != nil {
		t.Fatalf("Check failed: %v", err)
	}

	got := make(map[string]string, len(violations))
	for i := range violations {
		got[violations[i].Field] = violations[i].Code
	}
	want := map[string]string{
		"counts": eventcheck.CodeVersionMutated,
		"labels": eventcheck.CodeTypeChange,
		"scores": eventcheck.CodeVersionMutated,
	}
	if len(got) != len(want) {
		t.Fatalf("unexpected violations: got=%v want=%v (all=%+v)", got, want, violations)
	}
	for field, wantCode := range want {
		if got[field] != wantCode {
			t.Errorf("field %q: got %q, want %q", field, got[field], wantCode)
		}
	}
}

func TestCheck_WireKeySwapAndAddition(t *testing.T) {
	t.Parallel()

	base := t.TempDir()
	head := t.TempDir()

	writeTestFile(t, base, "go.mod", "module example.com/app\n\ngo 1.27.4\n")
	writeTestFile(t, base, "internal/ordering/domain/events/v1/events.go", `package v1
type SwapAndAdd struct {
	Foo string `+"`json:\"foo\"`"+`
}
type PureSwap struct {
	Foo string `+"`json:\"foo\"`"+`
	Bar string `+"`json:\"bar\"`"+`
}
type SingleRename struct {
	Foo string `+"`json:\"foo\"`"+`
}
type ThreeWayShift struct {
	A string `+"`json:\"a\"`"+`
	B string `+"`json:\"b\"`"+`
}
type EmbA struct {
	ID string `+"`json:\"a_id\"`"+`
}
type EmbB struct {
	ID string `+"`json:\"b_id\"`"+`
}
type AmbiguousGoName struct {
	EmbA
	EmbB
}
`)

	writeTestFile(t, head, "go.mod", "module example.com/app\n\ngo 1.27.4\n")
	writeTestFile(t, head, "internal/ordering/domain/events/v1/events.go", `package v1
type SwapAndAdd struct {
	Foo string `+"`json:\"bar\"`"+`
	Bar string `+"`json:\"foo\"`"+`
}
type PureSwap struct {
	Foo string `+"`json:\"bar\"`"+`
	Bar string `+"`json:\"foo\"`"+`
}
type SingleRename struct {
	Foo string `+"`json:\"bar\"`"+`
}
type ThreeWayShift struct {
	A string `+"`json:\"b\"`"+`
	B string `+"`json:\"c\"`"+`
	C string `+"`json:\"a\"`"+`
}
type EmbA struct {
	ID string `+"`json:\"a_id\"`"+`
}
type EmbB struct {
	ID string `+"`json:\"b_id\"`"+`
}
type AmbiguousGoName struct {
	EmbB
}
`)

	violations, err := eventcheck.Check(eventcheck.Options{Dir: head, Against: base})
	if err != nil {
		t.Fatalf("Check failed: %v", err)
	}

	got := make(map[string]string, len(violations))
	for i := range violations {
		v := violations[i]
		got[v.Event+":"+v.Field] = v.Code
		if v.Event == "AmbiguousGoName" && v.Field == "a_id" && !strings.Contains(v.Message, "was removed from") {
			t.Errorf("expected removal message for ambiguous embedded Go name, got %q", v.Message)
		}
	}
	want := map[string]string{
		"SwapAndAdd:foo":       eventcheck.CodeVersionMutated,
		"SwapAndAdd:bar":       eventcheck.CodeVersionMutated,
		"PureSwap:foo":         eventcheck.CodeVersionMutated,
		"PureSwap:bar":         eventcheck.CodeVersionMutated,
		"SingleRename:foo":     eventcheck.CodeFieldRemoved,
		"ThreeWayShift:a":      eventcheck.CodeVersionMutated,
		"ThreeWayShift:b":      eventcheck.CodeVersionMutated,
		"ThreeWayShift:c":      eventcheck.CodeVersionMutated,
		"AmbiguousGoName:a_id": eventcheck.CodeFieldRemoved,
	}
	if len(got) != len(want) {
		t.Fatalf("unexpected violations: got=%v want=%v (all=%+v)", got, want, violations)
	}
	for k, wantCode := range want {
		if got[k] != wantCode {
			t.Errorf("violation %s: got %q, want %q", k, got[k], wantCode)
		}
	}
}

func TestCheck_UnaliasedVersionedImports(t *testing.T) {
	t.Parallel()

	base := t.TempDir()
	head := t.TempDir()

	writeTestFile(t, base, "go.mod", "module example.com/app\n\ngo 1.27.4\n")
	writeTestFile(t, base, "internal/billing/domain/events/v1/invoice.go", `package v1
import (
	"example.com/types"
	"example.com/types/v1"
	"example.com/money/v2"
	"example.com/a/v3"
	"example.com/b/v3"
)
type InvoiceIssued struct {
	Amount  v1.Money    `+"`json:\"amount\"`"+`
	Changed v1.Money    `+"`json:\"changed\"`"+`
	Price   money.Price `+"`json:\"price\"`"+`
	Code    types.Code  `+"`json:\"code\"`"+`
	Ambig   v3.Val      `+"`json:\"ambig\"`"+`
	RootA   a.Item      `+"`json:\"root_a\"`"+`
	RootB   b.Item      `+"`json:\"root_b\"`"+`
}
`)
	writeTestFile(t, base, "internal/billing/domain/events/v1/direct.go", `package v1
import "example.com/v1"
type DirectToken struct {
	Token v1.Token `+"`json:\"token\"`"+`
}
`)

	writeTestFile(t, head, "go.mod", "module example.com/app\n\ngo 1.27.4\n")
	writeTestFile(t, head, "internal/billing/domain/events/v1/invoice.go", `package v1
import (
	types "example.com/types"
	v1 "example.com/types/v1"
	other "example.com/types/v2"
	money "example.com/money/v2"
	a "example.com/a/v3"
	b "example.com/b/v3"
	v3ambig "example.com/a/v3"
)
type InvoiceIssued struct {
	Amount  v1.Money    `+"`json:\"amount\"`"+`
	Changed other.Money `+"`json:\"changed\"`"+`
	Price   money.Price `+"`json:\"price\"`"+`
	Code    types.Code  `+"`json:\"code\"`"+`
	Ambig   v3ambig.Val `+"`json:\"ambig\"`"+`
	RootA   a.Item      `+"`json:\"root_a\"`"+`
	RootB   b.Item      `+"`json:\"root_b\"`"+`
}
`)
	writeTestFile(t, head, "internal/billing/domain/events/v1/direct.go", `package v1
import v1 "example.com/v1"
type DirectToken struct {
	Token v1.Token `+"`json:\"token\"`"+`
}
`)

	// Also verify explicit alias takes precedence over an unaliased .../vN import in the same file.
	writeTestFile(t, base, "internal/billing/domain/events/v1/precedence.go", `package v1
import (
	"example.com/types/v1"
	v1 "example.com/other/v1"
)
type AliasPrecedence struct {
	Val v1.Item `+"`json:\"val\"`"+`
}
`)
	writeTestFile(t, head, "internal/billing/domain/events/v1/precedence.go", `package v1
import o "example.com/other/v1"
type AliasPrecedence struct {
	Val o.Item `+"`json:\"val\"`"+`
}
`)

	violations, err := eventcheck.Check(eventcheck.Options{Dir: head, Against: base})
	if err != nil {
		t.Fatalf("Check failed: %v", err)
	}

	got := make(map[string]string, len(violations))
	for i := range violations {
		got[violations[i].Event+":"+violations[i].Field] = violations[i].Code
	}
	want := map[string]string{
		"InvoiceIssued:changed": eventcheck.CodeTypeChange,
		"InvoiceIssued:ambig":   eventcheck.CodeTypeChange,
	}
	if len(got) != len(want) {
		t.Fatalf("unexpected violations: got=%v want=%v (all=%+v)", got, want, violations)
	}
	for k, wantCode := range want {
		if got[k] != wantCode {
			t.Errorf("violation %s: got %q, want %q", k, got[k], wantCode)
		}
	}
}

func TestCheck_DiskAndGitDiscoveryParity(t *testing.T) {
	t.Parallel()

	oversizedGo := "package v1\n// " + strings.Repeat("a", 4<<20) + "\n"

	t.Run("standalone_events_dir_skips_ignored_dirs_on_disk_and_git", func(t *testing.T) {
		t.Parallel()

		repo := t.TempDir()
		initGitRepo(t, repo)

		const validEvent = `package v1
type OrderCreated struct {
	OrderID string ` + "`json:\"order_id\"`" + `
}
`
		writeTestFile(t, repo, "v1/order_created.go", validEvent)
		for _, ignoredDir := range []string{"vendor", "node_modules", "dist", "target", "testdata", ".hidden"} {
			writeTestFile(t, repo, ignoredDir+"/x/x.go", `package x
type IgnoredEvent struct {
	ID string `+"`json:\"id\"`"+`
}
`)
		}
		writeTestFile(t, repo, "vendor/huge.go", oversizedGo)
		gitCommit(t, repo, "feat: baseline standalone events with ignored dirs")

		// Head directory omits all ignored directories; Git baseline must ignore them too.
		headDir := t.TempDir()
		writeTestFile(t, headDir, "v1/order_created.go", validEvent)

		violations, err := eventcheck.Check(eventcheck.Options{
			Dir:     headDir,
			Against: filepath.Join(repo, ".git") + "#branch=main,subdir=.",
		})
		if err != nil {
			t.Fatalf("Check standalone dir against git baseline failed: %v", err)
		}
		if len(violations) != 0 {
			t.Fatalf("expected 0 violations with ignored dirs only in git baseline, got %+v", violations)
		}

		// Checking the repo directory directly on disk also ignores all ignored dirs and vendor/huge.go.
		diskViolations, err := eventcheck.Check(eventcheck.Options{
			Dir:     repo,
			Against: headDir,
		})
		if err != nil {
			t.Fatalf("Check standalone dir on disk failed: %v", err)
		}
		if len(diskViolations) != 0 {
			t.Fatalf("expected 0 violations with ignored dirs only on disk, got %+v", diskViolations)
		}
	})

	t.Run("standalone_events_dir_errors_on_oversized_go_file_disk_and_git", func(t *testing.T) {
		t.Parallel()

		repo := t.TempDir()
		initGitRepo(t, repo)

		writeTestFile(t, repo, "v1/order_created.go", `package v1
type OrderCreated struct {
	OrderID string `+"`json:\"order_id\"`"+`
}
`)
		writeTestFile(t, repo, "v1/huge.go", oversizedGo)
		gitCommit(t, repo, "feat: standalone oversized event file")

		cleanHead := t.TempDir()
		writeTestFile(t, cleanHead, "v1/order_created.go", `package v1
type OrderCreated struct {
	OrderID string `+"`json:\"order_id\"`"+`
}
`)

		_, diskErr := eventcheck.CheckDir(repo)
		if diskErr == nil || !strings.Contains(diskErr.Error(), "exceeds maximum file size") {
			t.Fatalf("expected disk oversized file error, got %v", diskErr)
		}

		_, gitErr := eventcheck.Check(eventcheck.Options{
			Dir:     cleanHead,
			Against: filepath.Join(repo, ".git") + "#branch=main,subdir=.",
		})
		if gitErr == nil || !strings.Contains(gitErr.Error(), "exceeds maximum file size") {
			t.Fatalf("expected git oversized file error, got %v", gitErr)
		}
	})

	t.Run("service_root_errors_on_oversized_go_files_during_sniffing", func(t *testing.T) {
		t.Parallel()

		// Oversized Go file outside event directories fails loudly during sniffing on both disk and Git.
		skipRepo := t.TempDir()
		initGitRepo(t, skipRepo)
		writeTestFile(t, skipRepo, "go.mod", "module example.com/svc\n\ngo 1.27.5\n")
		writeTestFile(t, skipRepo, "internal/ordering/domain/events/v1/order_created.go", `package v1
type OrderCreated struct {
	OrderID string `+"`json:\"order_id\"`"+`
}
`)
		writeTestFile(t, skipRepo, "tools/huge_generated.go", oversizedGo)
		gitCommit(t, skipRepo, "feat: oversized non-event file")

		if _, err := eventcheck.CheckDir(skipRepo); err == nil || !strings.Contains(err.Error(), "exceeds maximum file size") {
			t.Fatalf("expected disk oversized sniff error, got %v", err)
		}
		if _, err := eventcheck.Check(eventcheck.Options{Dir: skipRepo, Against: "main"}); err == nil || !strings.Contains(err.Error(), "exceeds maximum file size") {
			t.Fatalf("expected git oversized sniff error, got %v", err)
		}

		// Oversized Go file inside domain/events errors on both disk and Git.
		errRepo := t.TempDir()
		initGitRepo(t, errRepo)
		writeTestFile(t, errRepo, "go.mod", "module example.com/svc\n\ngo 1.27.5\n")
		writeTestFile(t, errRepo, "internal/ordering/domain/events/v1/huge.go", oversizedGo)
		gitCommit(t, errRepo, "feat: oversized event file in service root")

		cleanSvc := t.TempDir()
		writeTestFile(t, cleanSvc, "go.mod", "module example.com/svc\n\ngo 1.27.5\n")
		writeTestFile(t, cleanSvc, "internal/ordering/domain/events/v1/order_created.go", `package v1
type OrderCreated struct {
	OrderID string `+"`json:\"order_id\"`"+`
}
`)

		_, diskErr := eventcheck.CheckDir(errRepo)
		if diskErr == nil || !strings.Contains(diskErr.Error(), "exceeds maximum file size") {
			t.Fatalf("expected service-root disk oversized event error, got %v", diskErr)
		}

		_, gitErr := eventcheck.Check(eventcheck.Options{
			Dir:     cleanSvc,
			Against: filepath.Join(errRepo, ".git") + "#branch=main,subdir=.",
		})
		if gitErr == nil || !strings.Contains(gitErr.Error(), "exceeds maximum file size") {
			t.Fatalf("expected service-root git oversized event error, got %v", gitErr)
		}
	})
}

func TestCheck_RuleEVENT006_ThreeWayPersistenceClassification(t *testing.T) {
	t.Parallel()

	writeEncryptedBC := func(t *testing.T, root, specsRel, bcPrefix, bcName, evName, fieldName string) {
		t.Helper()
		writeTestFile(t, root, specsRel, "context "+bcName+" {\n"+
			"  event "+evName+" v1 {\n"+
			"    fields {\n"+
			"      id: uuid\n"+
			"      "+fieldName+": string @encrypt(erasable)\n"+
			"    }\n"+
			"  }\n"+
			"}\n")
		goField := strings.ToUpper(fieldName[:1]) + fieldName[1:]
		writeTestFile(t, root, bcPrefix+"/domain/events/v1/"+strings.ToLower(evName)+".go",
			"package v1\ntype "+evName+" struct {\n"+
				"\tID string `json:\"id\"`\n"+
				"\t"+goField+" string `json:\""+fieldName+"\"`\n"+
				"}\n")
	}

	t.Run("es_eventmap_gen_missing_custom_fails_event006", func(t *testing.T) {
		t.Parallel()
		dir := t.TempDir()
		writeTestFile(t, dir, "go.mod", "module example.com/es\n\ngo 1.27.4\n")
		writeEncryptedBC(t, dir, "specs/orders.choreo", "internal/orders", "orders", "OrderPlaced", "email")
		writeTestFile(t, dir, "internal/orders/infra/persistence/generate.go", `package persistence

//go:generate go run eventsalsa.dev/store/cmd/eventmap-gen -input ../../domain/events -output . -package persistence
`)
		violations, err := eventcheck.CheckDir(dir)
		if err != nil {
			t.Fatalf("CheckDir failed: %v", err)
		}
		if len(violations) != 1 || violations[0].Code != eventcheck.CodeEncryptionParity || violations[0].Module != "orders" {
			t.Fatalf("expected single EVENT006 for orders, got %+v", violations)
		}
	})

	t.Run("es_import_without_eventmap_gen_fails_event006", func(t *testing.T) {
		t.Parallel()
		cases := []struct {
			name       string
			importPath string
		}{
			{name: "store_root", importPath: "eventsalsa.dev/store"},
			{name: "store_subpackage", importPath: "eventsalsa.dev/store/postgres"},
			{name: "cqrspostgres_root", importPath: "eventsalsa.dev/cqrs/persistence/postgres"},
			{name: "cqrspostgres_subpackage", importPath: "eventsalsa.dev/cqrs/persistence/postgres/pgx"},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				t.Parallel()
				dir := t.TempDir()
				writeTestFile(t, dir, "go.mod", "module example.com/esimport\n\ngo 1.27.4\n")
				writeEncryptedBC(t, dir, "specs/orders.choreo", "internal/orders", "orders", "OrderPlaced", "email")
				writeTestFile(t, dir, "internal/orders/infra/persistence/repo.go",
					"package persistence\n\nimport _ \""+tc.importPath+"\"\n")
				violations, err := eventcheck.CheckDir(dir)
				if err != nil {
					t.Fatalf("CheckDir failed: %v", err)
				}
				if len(violations) != 1 || violations[0].Code != eventcheck.CodeEncryptionParity || violations[0].Module != "orders" {
					t.Fatalf("import %q: expected single EVENT006 for orders, got %+v", tc.importPath, violations)
				}
			})
		}
	})

	t.Run("pure_state_based_skips_event006_automatically", func(t *testing.T) {
		t.Parallel()
		dir := t.TempDir()
		writeTestFile(t, dir, "go.mod", "module example.com/state\n\ngo 1.27.4\n")
		writeEncryptedBC(t, dir, "specs/patrons.choreo", "internal/patrons", "patrons", "PatronRegistered", "email")
		writeTestFile(t, dir, "internal/patrons/infra/persistence/repo.go", `package persistence

import "eventsalsa.dev/cqrs/persistence"

var _ persistence.StateRepository[struct{}, struct{}]
`)
		// _test.go importing store must not reclassify a pure State-Based context as Event-Sourced.
		writeTestFile(t, dir, "internal/patrons/infra/persistence/repo_test.go", `package persistence_test

import _ "eventsalsa.dev/store"
`)
		violations, err := eventcheck.CheckDir(dir)
		if err != nil {
			t.Fatalf("CheckDir failed: %v", err)
		}
		if len(violations) != 0 {
			t.Fatalf("expected 0 violations for pure State-Based context, got %+v", violations)
		}
	})

	t.Run("monorepo_mixed_es_and_state_based_contexts", func(t *testing.T) {
		t.Parallel()
		dir := t.TempDir()
		writeTestFile(t, dir, "go.work", "go 1.27.4\n\nuse ./services/backend\n")
		writeTestFile(t, dir, "services/backend/go.mod", "module example.com/backend\n\ngo 1.27.4\n")
		writeEncryptedBC(t, dir, "services/backend/specs/orders.choreo", "services/backend/internal/component/orders", "orders", "OrderPlaced", "email")
		writeEncryptedBC(t, dir, "services/backend/specs/patrons.choreo", "services/backend/internal/component/patrons", "patrons", "PatronRegistered", "phone")
		writeTestFile(t, dir, "services/backend/internal/component/patrons/infra/persistence/repo.go", `package persistence

import "eventsalsa.dev/cqrs/persistence"

var _ persistence.StateRepository[struct{}, struct{}]
`)
		writeTestFile(t, dir, "services/backend/internal/component/orders/infra/persistence/generate.go", `package persistence

//go:generate go run eventsalsa.dev/store/cmd/eventmap-gen -input ../../domain/events -output . -package persistence
`)
		violations, err := eventcheck.CheckDir(dir)
		if err != nil {
			t.Fatalf("CheckDir failed: %v", err)
		}
		if len(violations) != 1 || violations[0].Code != eventcheck.CodeEncryptionParity || violations[0].Module != "orders" || violations[0].Field != "email" {
			t.Fatalf("expected single EVENT006 for ES orders only (patrons skipped), got %+v", violations)
		}

		// Adding -custom to orders makes the mixed monorepo pass with zero flags.
		writeTestFile(t, dir, "services/backend/internal/component/orders/infra/persistence/generate.go", `package persistence

//go:generate go run eventsalsa.dev/store/cmd/eventmap-gen -input ../../domain/events -output . -package persistence -custom OrderPlaced.v1.Email
`)
		after, err := eventcheck.CheckDir(dir)
		if err != nil {
			t.Fatalf("CheckDir after -custom failed: %v", err)
		}
		if len(after) != 0 {
			t.Fatalf("expected 0 violations after configuring -custom on orders, got %+v", after)
		}
	})

	t.Run("mixed_state_based_plus_es_signals_enforces_event006", func(t *testing.T) {
		t.Parallel()
		cases := []struct {
			name     string
			extraRel string
			extraSrc string
		}{
			{
				name:     "store_import",
				extraRel: "internal/hybrid/infra/persistence/store_repo.go",
				extraSrc: "package persistence\n\nimport _ \"eventsalsa.dev/store\"\n",
			},
			{
				name:     "cqrspostgres_import",
				extraRel: "internal/hybrid/infra/persistence/pg_repo.go",
				extraSrc: "package persistence\n\nimport _ \"eventsalsa.dev/cqrs/persistence/postgres\"\n",
			},
			{
				name:     "env_eventmap_gen_directive",
				extraRel: "internal/hybrid/infra/persistence/generate.go",
				extraSrc: "package persistence\n\n//go:generate go run eventsalsa.dev/store/cmd/eventmap-gen -input $EVENTS_DIR -output .\n",
			},
			{
				name:     "event_mapping_gen_file",
				extraRel: "internal/hybrid/infra/persistence/event_mapping.gen.go",
				extraSrc: "package persistence\n",
			},
			{
				name:     "unparseable_file_referencing_eventsalsa",
				extraRel: "internal/hybrid/infra/persistence/broken.go",
				extraSrc: "package persistence\nimport (\n\t\"eventsalsa.dev/store\"\n",
			},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				t.Parallel()
				dir := t.TempDir()
				writeTestFile(t, dir, "go.mod", "module example.com/hybrid\n\ngo 1.27.4\n")
				writeEncryptedBC(t, dir, "specs/hybrid.choreo", "internal/hybrid", "hybrid", "ItemSaved", "secret")
				writeTestFile(t, dir, "internal/hybrid/infra/persistence/repo.go", `package persistence

import "eventsalsa.dev/cqrs/persistence"

var _ persistence.StateRepository[struct{}, struct{}]
`)
				writeTestFile(t, dir, tc.extraRel, tc.extraSrc)
				violations, err := eventcheck.CheckDir(dir)
				if err != nil {
					t.Fatalf("CheckDir failed: %v", err)
				}
				if len(violations) != 1 || violations[0].Code != eventcheck.CodeEncryptionParity || violations[0].Module != "hybrid" {
					t.Fatalf("expected hybrid context with %s to enforce EVENT006, got %+v", tc.name, violations)
				}
			})
		}
	})

	t.Run("unknown_and_non_qualifying_signals_fail_closed", func(t *testing.T) {
		t.Parallel()
		cases := []struct {
			name     string
			extraRel string
			extraSrc string
		}{
			{
				name: "no_persistence_wiring",
			},
			{
				name:     "test_file_only_import",
				extraRel: "internal/accounts/infra/persistence/repo_test.go",
				extraSrc: "package persistence_test\n\nimport _ \"eventsalsa.dev/cqrs/persistence\"\n",
			},
			{
				name:     "non_postgres_persistence_subpackage",
				extraRel: "internal/accounts/infra/persistence/repo.go",
				extraSrc: "package persistence\n\nimport _ \"eventsalsa.dev/cqrs/persistence/custom\"\n",
			},
			{
				name:     "comment_and_string_literal_only",
				extraRel: "internal/accounts/infra/persistence/repo.go",
				extraSrc: "package persistence\n\n// eventsalsa.dev/cqrs/persistence\nconst ref = \"eventsalsa.dev/cqrs/persistence\"\n",
			},
			{
				name:     "vendor_import_ignored",
				extraRel: "internal/accounts/vendor/dep/repo.go",
				extraSrc: "package dep\n\nimport _ \"eventsalsa.dev/cqrs/persistence\"\n",
			},
			{
				name:     "dot_git_import_ignored",
				extraRel: "internal/accounts/infra/persistence/.git/repo.go",
				extraSrc: "package git\n\nimport _ \"eventsalsa.dev/cqrs/persistence\"\n",
			},
			{
				name:     "sibling_prefix_collision_isolated",
				extraRel: "internal/accounts_v2/infra/persistence/repo.go",
				extraSrc: "package persistence\n\nimport _ \"eventsalsa.dev/cqrs/persistence\"\n",
			},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				t.Parallel()
				dir := t.TempDir()
				writeTestFile(t, dir, "go.mod", "module example.com/unknown\n\ngo 1.27.4\n")
				writeEncryptedBC(t, dir, "specs/accounts.choreo", "internal/accounts", "accounts", "AccountOpened", "email")
				if tc.extraRel != "" {
					writeTestFile(t, dir, tc.extraRel, tc.extraSrc)
				}
				violations, err := eventcheck.CheckDir(dir)
				if err != nil {
					t.Fatalf("CheckDir failed: %v", err)
				}
				if len(violations) != 1 || violations[0].Code != eventcheck.CodeEncryptionParity || violations[0].Module != "accounts" || !strings.Contains(violations[0].Message, "-skip-encryption-parity") {
					t.Fatalf("%s: expected single fail-closed EVENT006 for accounts, got %+v", tc.name, violations)
				}
				skipped, err := eventcheck.Check(eventcheck.Options{Dir: dir, SkipEncryptionParity: true})
				if err != nil {
					t.Fatalf("Check with SkipEncryptionParity failed: %v", err)
				}
				if len(skipped) != 0 {
					t.Fatalf("%s: expected 0 violations with SkipEncryptionParity, got %+v", tc.name, skipped)
				}
			})
		}
	})
}

func writeTestFile(t *testing.T, root, rel, content string) {
	t.Helper()
	full := filepath.Join(root, rel)
	if err := os.MkdirAll(filepath.Dir(full), 0o750); err != nil {
		t.Fatalf("mkdir %s: %v", rel, err)
	}
	if err := os.WriteFile(full, []byte(content), 0o600); err != nil {
		t.Fatalf("write %s: %v", rel, err)
	}
}

func initGitRepo(t *testing.T, dir string) {
	t.Helper()
	gitExec(t, dir, "init", "-b", "main")
	gitExec(t, dir, "config", "user.email", "test@eventsalsa.dev")
	gitExec(t, dir, "config", "user.name", "Test Runner")
	gitExec(t, dir, "config", "commit.gpgsign", "false")
	gitExec(t, dir, "config", "tag.gpgsign", "false")
	gitExec(t, dir, "config", "tag.forceSignAnnotated", "false")
}

func gitCommit(t *testing.T, dir, msg string) {
	t.Helper()
	gitExec(t, dir, "add", ".")
	gitExec(t, dir, "commit", "-m", msg)
}

func gitExec(t *testing.T, dir string, args ...string) []byte {
	t.Helper()
	cmd := exec.CommandContext(context.Background(), "git", append([]string{"-C", dir}, args...)...)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v failed: %v\n%s", args, err, out)
	}
	return out
}
