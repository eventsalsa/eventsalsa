package spec_test

import (
	"bytes"
	"strings"
	"testing"

	"eventsalsa.dev/choreo/spec"
)

func assertFormatIdempotent(t *testing.T, name, src string) string {
	t.Helper()
	first, err := spec.FormatSource(name, []byte(src))
	if err != nil {
		t.Fatalf("FormatSource first pass failed: %v\nsource:\n%s", err, src)
	}
	second, err := spec.FormatSource(name, first)
	if err != nil {
		t.Fatalf("FormatSource second pass failed: %v\nfirst:\n%s", err, first)
	}
	if !bytes.Equal(first, second) {
		t.Fatalf("FormatSource not idempotent:\n--- first ---\n%s\n--- second ---\n%s", first, second)
	}
	_, diags := spec.ParseFile(name, first)
	for i := range diags {
		if diags[i].Severity == spec.SeverityError {
			t.Fatalf("formatted output has parse error %+v:\n%s", diags[i], first)
		}
	}
	return string(first)
}

func TestFormatSource_PreservesProjectionExplicitPropertiesAndSideEffects(t *testing.T) {
	t.Parallel()

	t.Run("explicit_default_properties_preserved", func(t *testing.T) {
		t.Parallel()
		src := `context ordering {
  event OrderPlaced v1

  projection order_summaries {
    table "ordering.order_summaries"
    delivery inline
    operation "upsert"
    on OrderPlaced
  }
}
`
		got := assertFormatIdempotent(t, "explicit.choreo", src)
		if got != src {
			t.Fatalf("explicit defaults were stripped or altered:\ngot:\n%s\nwant:\n%s", got, src)
		}
	})

	t.Run("implicit_properties_remain_omitted", func(t *testing.T) {
		t.Parallel()
		src := `context ordering {
  event OrderPlaced v1

  projection order_summaries {
    on OrderPlaced
  }
}
`
		got := assertFormatIdempotent(t, "implicit.choreo", src)
		if got != src {
			t.Fatalf("implicit projection altered:\ngot:\n%s\nwant:\n%s", got, src)
		}
	})

	t.Run("programmatic_ast_without_explicit_flags_unchanged", func(t *testing.T) {
		t.Parallel()
		f := &spec.File{
			Contexts: []*spec.ContextDecl{
				{
					Name: "ordering",
					Projections: []*spec.ProjectionDecl{
						{
							Context:   "ordering",
							Name:      "order_summaries",
							Table:     "ordering.order_summaries",
							Delivery:  "inline",
							Operation: "upsert",
						},
					},
				},
			},
		}
		got := string(spec.FormatFile(f))
		want := "context ordering {\n  projection order_summaries\n}\n"
		if got != want {
			t.Fatalf("FormatFile programmatic AST:\ngot:\n%s\nwant:\n%s", got, want)
		}
	})

	t.Run("projection_side_effects_and_comments_preserved", func(t *testing.T) {
		t.Parallel()
		src := `context ordering {
  projection LeakyProj {
    // inner table comment
    table "ordering.LeakyProj"
    // on comment
    on OrderPlaced {
      // forbidden publish inside projection
      publishes payments.integration.paid.v1 via "Bad ACL"
    }
    // forbidden trigger
    triggers UnknownPol
  }

  projection CrossBCProj {
    on payments.PaymentCaptured
  }

  projection CommentOnly {
    // planned projection
  }
}
`
		got := assertFormatIdempotent(t, "side_effects.choreo", src)
		if got != src {
			t.Fatalf("projection side-effects/comments altered:\ngot:\n%s\nwant:\n%s", got, src)
		}
	})
}

func TestFormatSource_NestedCommentsAndStrictIdempotency(t *testing.T) {
	t.Parallel()

	t.Run("reaction_and_policy_comments_do_not_leak_onto_siblings", func(t *testing.T) {
		t.Parallel()
		src := `context ordering {
  event OrderPlaced v1

  command CancelOrder

  on OrderPlaced {
    /* reaction block comment */
    publishes ordering.integration.order_placed.v1 via "OrderPlaced Outbound ACL"
    // trailing comment inside on rule
  }

  policy EscalatePolicy {
    // inside policy before event rule
    on OrderPlaced {
      // inside event rule
      dispatches CancelOrder
      // trailing inside event rule
    }
    // inside policy before contract rule
    on contract ordering.integration.order_placed.v1 {
      // inside contract rule
      dispatches CancelOrder
      // trailing inside contract rule
    }
    // before direct dispatches
    dispatches CancelOrder
    // trailing inside policy
  }
  // trailing inside context
}
// trailing after context
`
		got := assertFormatIdempotent(t, "reaction_policy.choreo", src)
		if got != src {
			t.Fatalf("nested reaction/policy comments moved or lost:\ngot:\n%s\nwant:\n%s", got, src)
		}
	})

	t.Run("inline_trailing_comments_stay_scoped_inside_blocks", func(t *testing.T) {
		t.Parallel()
		src := `context ordering {
  on Ev { // rule header comment
    publishes ordering.v1 // publish trailing comment
  } // after rule
  policy P { // policy header comment
    on Ev { // policy event rule comment
      dispatches CmdA // event dispatch trailing comment
    } // after event rule
    dispatches CmdA // dispatch trailing comment
  }
} // after context
`
		want := `context ordering {
  on Ev {
    // rule header comment
    publishes ordering.v1
    // publish trailing comment
  }

  // after rule
  policy P {
    // policy header comment
    on Ev {
      // policy event rule comment
      dispatches CmdA
      // event dispatch trailing comment
    }
    // after event rule
    dispatches CmdA
    // dispatch trailing comment
  }
}
// after context
`
		got := assertFormatIdempotent(t, "inline_trailing.choreo", src)
		if got != want {
			t.Fatalf("inline trailing comments misscoped:\ngot:\n%s\nwant:\n%s", got, want)
		}
	})

	t.Run("all_nested_blocks_with_reordered_statements_and_comments", func(t *testing.T) {
		t.Parallel()
		src := `context ordering {
  actor Customer {
    // dispatches comment
    dispatches PlaceOrder
  }

  external Stripe {
    // inbound acl comment
    dispatches HandleWebhook via "Stripe Webhook ACL"
  }

  external BankGateway

  aggregate Order {
    // partition second
    partition monthly
    // snapshot third
    snapshot every 5
    // trailing aggregate comment
  }

  projection summary {
    // on first
    on OrderPlaced
    // delivery second
    delivery inline
    // table third
    table "ordering.summary"
    // trailing projection comment
  }

  contract ordering.integration.order_placed.v1 {
    // fields first
    fields {
      // order id field
      order_id: uuid
      /* multi-line
         block comment */
      customer_id: string
      // trailing inside fields
    }
    // name second
    name "Custom OrderPlaced"
    // trailing inside contract
  }

  event OrderPlaced v1 frozen {
    // event fields
    fields {
      // field comment
      order_id: uuid
    }
    // event aggregate
    aggregate Order
    // trailing inside event
  }

  command PlaceOrder {
    // emits comment
    emits OrderPlaced
    // rejects comment
    rejects "empty"
    // aggregate comment
    aggregate Order
    // trailing inside command
  }

  on OrderPlaced {
    // trigger first
    triggers EscalatePolicy
    // publish second
    publishes ordering.integration.order_placed.v1
    // projects third
    projects summary
    // trailing inside reaction
  }

  policy AsyncPolicy {
    on OrderPlaced {
      // dispatch inside policy event rule
      dispatches CancelOrder
      // trailing inside policy event rule
    }
  }
}

scenario "happy-order" {
  // before first flow
  flow ordering.PlaceOrder by Customer -> succeeded {
    // publishes first
    publishes ordering.integration.order_placed.v1
    // reaches second
    reaches ordering.OrderPlaced
    // trailing inside flow
  }
  // before single-line flow
  flow ordering.PlaceOrder by Customer -> rejected // single-line trailing
  // trailing inside scenario
}
`
		got := assertFormatIdempotent(t, "all_blocks.choreo", src)

		// Verify key comments stayed inside their exact owning blocks and indentation levels.
		for _, wantLine := range []string{
			"    // partition second\n    partition monthly",
			"    // on first\n    on OrderPlaced",
			"    // delivery second\n    delivery inline",
			"    // table third\n    table \"ordering.summary\"",
			"      // order id field\n      order_id: uuid",
			"      /* multi-line\n         block comment */\n      customer_id: string",
			"      // trailing inside fields\n    }",
			"    // name second\n    name \"Custom OrderPlaced\"",
			"    // event aggregate\n    aggregate Order",
			"    // emits comment\n    emits OrderPlaced",
			"    // rejects comment\n    rejects \"empty\"",
			"    // trigger first\n    triggers EscalatePolicy",
			"      // dispatch inside policy event rule\n      dispatches CancelOrder",
			"      // trailing inside policy event rule\n    }",
			"  // before first flow\n  flow ordering.PlaceOrder by Customer -> succeeded {",
			"    // publishes first\n    publishes ordering.integration.order_placed.v1",
			"    // reaches second\n    reaches ordering.OrderPlaced",
			"  // single-line trailing\n  // trailing inside scenario\n}",
		} {
			if !strings.Contains(got, wantLine) {
				t.Fatalf("missing expected comment placement %q in:\n%s", wantLine, got)
			}
		}
	})

	t.Run("empty_braced_blocks_with_comments_and_single_line_braces", func(t *testing.T) {
		t.Parallel()
		src := `context empty_ctx {
  // comment in otherwise empty context
}

context compact { /* c1 */ aggregate Order /* c2 */ }

context blocks_with_comments {
  aggregate A {
    // comment in aggregate
  }
  contract compact.v1 {
    fields {
      // todo fields
    }
  }
  event Ev v1 {
    // comment before hoisted modifier
    frozen
  }
  command Cmd {
    // comment inside command
  }
}
`
		got := assertFormatIdempotent(t, "empty_and_compact.choreo", src)
		for _, wantSub := range []string{
			"context empty_ctx {\n  // comment in otherwise empty context\n}",
			"context compact {\n  /* c1 */\n  aggregate Order\n  /* c2 */\n}",
			"  aggregate A {\n    // comment in aggregate\n  }",
			"  contract compact.v1 {\n    fields {\n      // todo fields\n    }\n  }",
			"  event Ev v1 frozen {\n    // comment before hoisted modifier\n  }",
			"  command Cmd {\n    // comment inside command\n  }",
		} {
			if !strings.Contains(got, wantSub) {
				t.Fatalf("missing expected block %q in:\n%s", wantSub, got)
			}
		}
	})

	t.Run("policy_multiple_dispatches_across_contract_rule", func(t *testing.T) {
		t.Parallel()
		src := `context ordering {
  command CmdA
  command CmdB
  command CmdC

  policy P {
    // first dispatch comment
    dispatches CmdA
    on contract ordering.v1 {
      // inside contract rule
      dispatches CmdB
    }
    // trailing dispatch comment
    dispatches CmdC
  }
}
`
		got := assertFormatIdempotent(t, "multi_disp.choreo", src)
		want := `context ordering {
  command CmdA

  command CmdB

  command CmdC

  policy P {
    // first dispatch comment
    dispatches CmdA, CmdC
    on contract ordering.v1 {
      // inside contract rule
      dispatches CmdB
    }
    // trailing dispatch comment
  }
}
`
		if got != want {
			t.Fatalf("multi-dispatch policy mismatch:\ngot:\n%s\nwant:\n%s", got, want)
		}
	})

	t.Run("encrypt_attributes_formatted_canonically_with_comments", func(t *testing.T) {
		t.Parallel()
		src := `context accounts {
  event AccountCreated v1 frozen {
    fields {
      // unencrypted key
      account_id: uuid
      /* erasable email */
      email: string @optional @encrypt( erasable , by : account_id ) @nullable
      secret: string @nullable @encrypt(rotatable)
    }
  }
}
`
		got := assertFormatIdempotent(t, "encrypt_comments.choreo", src)
		want := `context accounts {
  event AccountCreated v1 frozen {
    fields {
      // unencrypted key
      account_id: uuid
      /* erasable email */
      email: string @encrypt(erasable, by: account_id) @optional @nullable
      secret: string @encrypt(rotatable) @nullable
    }
  }
}
`
		if got != want {
			t.Fatalf("formatted encrypt fields mismatch:\ngot:\n%s\nwant:\n%s", got, want)
		}
	})

	t.Run("actor_external_and_dual_commands_round_trip", func(t *testing.T) {
		t.Parallel()
		src := `context ordering {
  command PlaceOrder {
    aggregate Order
    emits OrderPlaced
  }

  command CancelOrder {
    aggregate Order
    rejects "already shipped"
    emits OrderCanceled
  }

  command HandleStripeWebhook {
    emits OrderPlaced
  }

  command HandleAltWebhook {
    emits OrderPlaced
  }

  actor Customer {
    dispatches PlaceOrder, CancelOrder
  }

  actor SupportAgent {
    dispatches CancelOrder
  }

  external Stripe {
    dispatches HandleStripeWebhook via "Stripe Webhook ACL"
    dispatches HandleAltWebhook
  }

  external BatchWebhook {
    dispatches HandleStripeWebhook, HandleAltWebhook via "Shared ACL"
  }

  external BankGateway

  policy TimeoutPolicy {
    on OrderTimedOut {
      dispatches CancelOrder
    }
  }
}
`
		got := assertFormatIdempotent(t, "triggers.choreo", src)
		for _, wantSub := range []string{
			"  actor Customer {\n    dispatches PlaceOrder, CancelOrder\n  }",
			"  external Stripe {\n    dispatches HandleStripeWebhook via \"Stripe Webhook ACL\"\n    dispatches HandleAltWebhook\n  }",
			"  external BatchWebhook {\n    dispatches HandleStripeWebhook via \"Shared ACL\"\n    dispatches HandleAltWebhook via \"Shared ACL\"\n  }",
			"\n  external BankGateway\n",
		} {
			if !strings.Contains(got, wantSub) {
				t.Fatalf("missing expected formatted block %q in:\n%s", wantSub, got)
			}
		}
	})
}
