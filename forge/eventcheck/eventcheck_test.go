package eventcheck_test

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"eventsalsa.dev/forge/eventcheck"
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

func TestCheck_RuleEVENT005_SpecParity(t *testing.T) {
	t.Parallel()

	t.Run("valid_full_type_and_trait_parity_colocated_and_specs", func(t *testing.T) {
		t.Parallel()

		dir := t.TempDir()
		writeTestFile(t, dir, "go.mod", "module example.com/shop\n\ngo 1.27.4\n")
		writeTestFile(t, dir, "specs/ordering.choreo", `// Ordering spec
context ordering {
  aggregate Order {
    crypto_shred customer_id
  }

  event OrderPlaced v1 frozen {
    aggregate Order
    fields {
      order_id: uuid
      customer_id: string @pii
      email_token: string @blind_index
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

context unimplemented_bc {
  event PendingThing v1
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

func TestCheck_ChoreoReactorProjectorAndExternalForwardCompat(t *testing.T) {
	t.Parallel()

	tmp := t.TempDir()
	writeTestFile(t, tmp, "specs/orders.choreo", `
actor Customer
external StripeGateway

context ordering {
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

  reactor order_relay {
    on OrderCreated {
      publishes ordering.integration.order_created.v1 via "OrderCreated Outbound ACL"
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
		t.Fatalf("Check with reactor/external .choreo constructs failed: %v", err)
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
