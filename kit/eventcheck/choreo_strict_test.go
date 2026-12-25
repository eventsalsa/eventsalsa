package eventcheck_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"eventsalsa.dev/kit/eventcheck"
)

func TestCheck_MissingGoModuleForSpecContext(t *testing.T) {
	t.Parallel()

	t.Run("unmatched_context_emits_EVENT005", func(t *testing.T) {
		t.Parallel()

		dir := t.TempDir()
		writeTestFile(t, dir, "go.mod", "module example.com/shop\n\ngo 1.27.4\n")
		writeTestFile(t, dir, "specs/shop.choreo", `context ordering {
  event OrderPlaced v1 {
    fields {
      order_id: string
    }
  }
}

context billing {
  event InvoiceIssued v1
  event InvoicePaid v1
}
`)
		writeTestFile(t, dir, "internal/ordering/domain/events/v1/order_placed.go", `package v1
type OrderPlaced struct {
	OrderID string `+"`json:\"order_id\"`"+`
}
`)

		violations, err := eventcheck.CheckDir(dir)
		if err != nil {
			t.Fatalf("CheckDir failed: %v", err)
		}
		if len(violations) != 1 {
			t.Fatalf("expected 1 EVENT005 violation for missing billing module, got %+v", violations)
		}
		v := violations[0]
		if v.Code != eventcheck.CodeSpecParityDrift {
			t.Errorf("code = %q, want %q", v.Code, eventcheck.CodeSpecParityDrift)
		}
		if v.Module != "billing" {
			t.Errorf("module = %q, want %q", v.Module, "billing")
		}
		if v.File != "specs/shop.choreo" || v.Line != 10 {
			t.Errorf("location = %s:%d, want specs/shop.choreo:10", v.File, v.Line)
		}
		if v.Event != "InvoiceIssued" || v.Version != 1 {
			t.Errorf("event = %s v%d, want InvoiceIssued v1", v.Event, v.Version)
		}
		if !strings.Contains(v.Message, "billing") || !strings.Contains(v.Message, "no matching Go events module") {
			t.Errorf("unexpected message: %q", v.Message)
		}
	})

	t.Run("zero_go_modules_emits_EVENT005", func(t *testing.T) {
		t.Parallel()

		dir := t.TempDir()
		writeTestFile(t, dir, "go.mod", "module example.com/empty\n\ngo 1.27.4\n")
		writeTestFile(t, dir, "specs/orders.choreo", `context orders {
  event OrderCreated v1
}
`)

		violations, err := eventcheck.CheckDir(dir)
		if err != nil {
			t.Fatalf("CheckDir failed: %v", err)
		}
		if len(violations) != 1 {
			t.Fatalf("expected 1 EVENT005 violation when no Go modules exist, got %+v", violations)
		}
		if violations[0].Code != eventcheck.CodeSpecParityDrift || violations[0].Module != "orders" {
			t.Fatalf("unexpected violation: %+v", violations[0])
		}
	})

	t.Run("eventless_context_ignored", func(t *testing.T) {
		t.Parallel()

		dir := t.TempDir()
		writeTestFile(t, dir, "go.mod", "module example.com/empty\n\ngo 1.27.4\n")
		writeTestFile(t, dir, "specs/planning.choreo", `context planning {
  aggregate Roadmap
  command PublishRoadmap {
    aggregate Roadmap
  }
}
`)

		violations, err := eventcheck.CheckDir(dir)
		if err != nil {
			t.Fatalf("CheckDir failed: %v", err)
		}
		if len(violations) != 0 {
			t.Fatalf("expected 0 violations for eventless context, got %+v", violations)
		}
	})
}

func TestCheck_AmbiguousGoModuleMatch(t *testing.T) {
	t.Parallel()

	t.Run("zero_prefix_overlap_errors", func(t *testing.T) {
		t.Parallel()

		dir := t.TempDir()
		writeTestFile(t, dir, "go.mod", "module example.com/mono\n\ngo 1.27.4\n")
		writeTestFile(t, dir, "specs/orders.choreo", `context orders {
  event OrderCreated v1 {
    fields {
      order_id: string
    }
  }
}
`)
		writeTestFile(t, dir, "alpha/orders/domain/events/v1/order_created.go", `package v1
type OrderCreated struct {
	OrderID string `+"`json:\"order_id\"`"+`
}
`)
		writeTestFile(t, dir, "beta/orders/domain/events/v1/order_created.go", `package v1
type OrderCreated struct {
	OrderID string `+"`json:\"order_id\"`"+`
}
`)

		_, err := eventcheck.CheckDir(dir)
		if err == nil {
			t.Fatal("expected ambiguity error for zero shared prefix candidates, got nil")
		}
		for _, want := range []string{"ambiguous", "orders", "alpha/orders", "beta/orders"} {
			if !strings.Contains(err.Error(), want) {
				t.Errorf("error %q missing %q", err.Error(), want)
			}
		}
	})

	t.Run("positive_prefix_tie_errors", func(t *testing.T) {
		t.Parallel()

		dir := t.TempDir()
		writeTestFile(t, dir, "go.mod", "module example.com/mono\n\ngo 1.27.4\n")
		writeTestFile(t, dir, "services/specs/orders.choreo", `context orders {
  event OrderCreated v1 {
    fields {
      order_id: string
    }
  }
}
`)
		writeTestFile(t, dir, "services/alpha/orders/domain/events/v1/order_created.go", `package v1
type OrderCreated struct {
	OrderID string `+"`json:\"order_id\"`"+`
}
`)
		writeTestFile(t, dir, "services/beta/orders/domain/events/v1/order_created.go", `package v1
type OrderCreated struct {
	OrderID string `+"`json:\"order_id\"`"+`
}
`)

		_, err := eventcheck.CheckDir(dir)
		if err == nil {
			t.Fatal("expected ambiguity error for tied positive prefix score, got nil")
		}
		for _, want := range []string{"ambiguous", "orders", "services/alpha/orders", "services/beta/orders", "tie"} {
			if !strings.Contains(err.Error(), want) {
				t.Errorf("error %q missing %q", err.Error(), want)
			}
		}
	})

	t.Run("parent_match_ambiguity_errors", func(t *testing.T) {
		t.Parallel()

		dir := t.TempDir()
		writeTestFile(t, dir, "go.mod", "module example.com/mono\n\ngo 1.27.4\n")
		writeTestFile(t, dir, "specs/orders.choreo", `context orders {
  event OrderCreated v1 {
    fields {
      order_id: string
    }
  }
}
`)
		writeTestFile(t, dir, "alpha/orders/facts/v1/order_created.go", `package v1
type OrderCreated struct {
	OrderID string `+"`json:\"order_id\"`"+`
}
`)
		writeTestFile(t, dir, "alpha/orders/adapters/pg/generate.go", "package pg\n\n//go:generate go run eventsalsa.dev/store/cmd/eventmap-gen -input ../../facts -output . -package pg\n")
		writeTestFile(t, dir, "beta/orders/facts/v1/order_created.go", `package v1
type OrderCreated struct {
	OrderID string `+"`json:\"order_id\"`"+`
}
`)
		writeTestFile(t, dir, "beta/orders/adapters/pg/generate.go", "package pg\n\n//go:generate go run eventsalsa.dev/store/cmd/eventmap-gen -input ../../facts -output . -package pg\n")

		_, err := eventcheck.CheckDir(dir)
		if err == nil {
			t.Fatal("expected ambiguity error for parent-matching candidates, got nil")
		}
		for _, want := range []string{"ambiguous", "orders", "alpha/orders/facts", "beta/orders/facts"} {
			if !strings.Contains(err.Error(), want) {
				t.Errorf("error %q missing %q", err.Error(), want)
			}
		}
	})

	t.Run("multi_file_tie_errors", func(t *testing.T) {
		t.Parallel()

		dir := t.TempDir()
		writeTestFile(t, dir, "go.mod", "module example.com/mono\n\ngo 1.27.4\n")
		writeTestFile(t, dir, "services/alpha/specs/a.choreo", `context orders {
  event AlphaOrderCreated v1 {
    fields {
      order_id: string
    }
  }
}
`)
		writeTestFile(t, dir, "services/beta/specs/b.choreo", `context orders {
  event BetaOrderCreated v1 {
    fields {
      order_id: string
    }
  }
}
`)
		writeTestFile(t, dir, "services/alpha/orders/domain/events/v1/alpha.go", `package v1
type AlphaOrderCreated struct {
	OrderID string `+"`json:\"order_id\"`"+`
}
`)
		writeTestFile(t, dir, "services/beta/orders/domain/events/v1/beta.go", `package v1
type BetaOrderCreated struct {
	OrderID string `+"`json:\"order_id\"`"+`
}
`)

		_, err := eventcheck.CheckDir(dir)
		if err == nil {
			t.Fatal("expected ambiguity error when multi-file spec events tie on prefix score, got nil")
		}
		for _, want := range []string{"ambiguous", "services/alpha/orders", "services/beta/orders"} {
			if !strings.Contains(err.Error(), want) {
				t.Errorf("error %q missing %q", err.Error(), want)
			}
		}
	})

	t.Run("unique_longest_prefix_resolves", func(t *testing.T) {
		t.Parallel()

		dir := t.TempDir()
		writeTestFile(t, dir, "go.mod", "module example.com/mono\n\ngo 1.27.4\n")
		writeTestFile(t, dir, "services/alpha/specs/orders.choreo", `context orders {
  event OrderCreated v1 {
    fields {
      order_id: string
    }
  }
}
`)
		writeTestFile(t, dir, "services/alpha/orders/domain/events/v1/order_created.go", `package v1
type OrderCreated struct {
	OrderID string `+"`json:\"order_id\"`"+`
}
`)
		writeTestFile(t, dir, "services/beta/orders/domain/events/v1/order_created.go", `package v1
type OrderCreated struct {
	OrderID string `+"`json:\"order_id\"`"+`
}
`)

		violations, err := eventcheck.CheckDir(dir)
		if err != nil {
			t.Fatalf("expected unique longest prefix to resolve, got err: %v", err)
		}
		if len(violations) != 0 {
			t.Fatalf("expected 0 violations, got %+v", violations)
		}
	})
}

func TestCheck_UnknownChoreoSyntaxRejected(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name     string
		spec     string
		wantSub  []string
		wantLine string
	}{
		{
			name:     "top_level_typo",
			spec:     "contxt Orders {\n}\n",
			wantSub:  []string{"specs/bad.choreo", "contxt"},
			wantLine: ":1:",
		},
		{
			name:     "top_level_actor",
			spec:     "actor Customer\ncontext orders {}\n",
			wantSub:  []string{"specs/bad.choreo", "top-level", "actor"},
			wantLine: ":1:",
		},
		{
			name:     "top_level_external",
			spec:     "external Stripe\ncontext orders {}\n",
			wantSub:  []string{"specs/bad.choreo", "top-level", "external"},
			wantLine: ":1:",
		},
		{
			name:     "context_member_typo",
			spec:     "context orders {\n  evnt OrderCreated v1\n}\n",
			wantSub:  []string{"specs/bad.choreo", "evnt", "orders"},
			wantLine: ":2:",
		},
		{
			name:     "context_member_projector_removed",
			spec:     "context orders {\n  projector order_summaries {\n    on OrderCreated\n  }\n}\n",
			wantSub:  []string{"specs/bad.choreo", "projector", "orders"},
			wantLine: ":2:",
		},
		{
			name:     "context_member_infra_removed",
			spec:     "context orders {\n  infra {\n    table \"orders\"\n  }\n}\n",
			wantSub:  []string{"specs/bad.choreo", "infra", "orders"},
			wantLine: ":2:",
		},
		{
			name:     "unknown_member_after_bare_external",
			spec:     "context orders {\n  external BankGateway\n  bogus Thing\n}\n",
			wantSub:  []string{"specs/bad.choreo", "bogus", "orders"},
			wantLine: ":3:",
		},
		{
			name:     "event_property_typo",
			spec:     "context orders {\n  event OrderCreated v1 {\n    filds {\n      id: string\n    }\n  }\n}\n",
			wantSub:  []string{"specs/bad.choreo", "filds", "OrderCreated"},
			wantLine: ":3:",
		},
		{
			name:     "event_property_unknown_scalar",
			spec:     "context orders {\n  event OrderCreated v1 {\n    owner Billing\n  }\n}\n",
			wantSub:  []string{"specs/bad.choreo", "owner", "OrderCreated"},
			wantLine: ":3:",
		},
		{
			name:     "field_attr_encryp_typo",
			spec:     "context orders {\n  event OrderCreated v1 {\n    fields {\n      email: string @encryp(erasable)\n    }\n  }\n}\n",
			wantSub:  []string{"specs/bad.choreo", "@encryp", "email"},
			wantLine: ":4:",
		},
		{
			name:     "field_attr_optinal_typo",
			spec:     "context orders {\n  event OrderCreated v1 {\n    fields {\n      note: string @optinal\n    }\n  }\n}\n",
			wantSub:  []string{"specs/bad.choreo", "@optinal", "note"},
			wantLine: ":4:",
		},
		{
			name:     "field_attr_unknown",
			spec:     "context orders {\n  event OrderCreated v1 {\n    fields {\n      id: string @custom\n    }\n  }\n}\n",
			wantSub:  []string{"specs/bad.choreo", "@custom", "id"},
			wantLine: ":4:",
		},
	}

	for _, tc := range cases {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			dir := t.TempDir()
			writeTestFile(t, dir, "go.mod", "module example.com/syntax\n\ngo 1.27.4\n")
			writeTestFile(t, dir, "specs/bad.choreo", tc.spec)

			_, err := eventcheck.CheckDir(dir)
			if err == nil {
				t.Fatalf("expected parse error for %s, got nil", tc.name)
			}
			msg := err.Error()
			if !strings.Contains(msg, tc.wantLine) {
				t.Errorf("error %q missing line marker %q", msg, tc.wantLine)
			}
			for _, sub := range tc.wantSub {
				if !strings.Contains(msg, sub) {
					t.Errorf("error %q missing %q", msg, sub)
				}
			}
		})
	}
}

func TestCheck_ChoreoRealFilesAndValidConstructs(t *testing.T) {
	t.Parallel()

	t.Run("dotted_contract_with_keyword_segment", func(t *testing.T) {
		t.Parallel()

		dir := t.TempDir()
		writeTestFile(t, dir, "go.mod", "module example.com/contracts\n\ngo 1.27.4\n")
		writeTestFile(t, dir, "specs/ordering.choreo", `context ordering {
  contract ordering.event.created.v1
  contract "ordering.policy.legacy.v0" deprecated {
    fields {
      order_id: string
    }
  }
  event OrderCreated v1 {
    fields {
      order_id: string
    }
  }
}
`)
		writeTestFile(t, dir, "internal/ordering/domain/events/v1/order_created.go", `package v1
type OrderCreated struct {
	OrderID string `+"`json:\"order_id\"`"+`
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

	t.Run("all_repo_choreo_files_parse", func(t *testing.T) {
		t.Parallel()

		paths := []string{
			filepath.Join("..", "..", "choreo", "examples", "with-event-sourcing", "specs"),
			filepath.Join("..", "..", "choreo", "editors", "tree-sitter-choreo", "testdata", "comprehensive.choreo"),
		}
		for _, srcPath := range paths {
			if _, err := os.Stat(srcPath); err != nil {
				t.Skipf("repo .choreo fixture %s not present: %v", srcPath, err)
			}
			// We only assert strict parsing succeeds without parse errors (missing Go modules yield EVENT005 violations, not err).
			dir := t.TempDir()
			writeTestFile(t, dir, "go.mod", "module example.com/parseonly\n\ngo 1.27.4\n")
			_, err := eventcheck.Check(eventcheck.Options{Dir: dir, Specs: srcPath})
			if err != nil {
				t.Fatalf("strict parser failed on real .choreo fixture %s: %v", srcPath, err)
			}
		}
	})
}
