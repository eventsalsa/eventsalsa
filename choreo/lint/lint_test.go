package lint_test

import (
	"strings"
	"testing"

	"eventsalsa.dev/choreo/lint"
	"eventsalsa.dev/choreo/spec"
)

func parseWorkspace(t *testing.T, files map[string]string) *spec.Workspace {
	t.Helper()
	parsed := make([]*spec.File, 0, len(files))
	for name, src := range files {
		f, diags := spec.ParseFile(name, []byte(src))
		if len(diags) > 0 {
			t.Fatalf("unexpected parse diagnostics in %s: %+v", name, diags)
		}
		parsed = append(parsed, f)
	}
	return spec.MergeFiles("", parsed...)
}

func mustAnalyze(t *testing.T, ws *spec.Workspace, cfg lint.Config) []spec.Diagnostic {
	t.Helper()
	diags, err := lint.Analyze(ws, cfg)
	if err != nil {
		t.Fatalf("lint.Analyze: %v", err)
	}
	return diags
}

func hasCode(diags []spec.Diagnostic, code string) bool {
	for i := range diags {
		if diags[i].Code == code {
			return true
		}
	}
	return false
}

func TestAnalyze_CleanWorkspaceAndRules(t *testing.T) {
	t.Parallel()

	ws := parseWorkspace(t, map[string]string{
		"ordering.choreo": `
context ordering {
  aggregate Order {
    snapshot every 3
    partition monthly
  }
  projection order_summaries {
    on OrderPlaced
  }
  contract ordering.integration.order_placed.v1
  event OrderPlaced v1 frozen {
    aggregate Order
    fields {
      customer_id: string
    }
  }
  event OrderPlaced v2 upcasts v1 {
    aggregate Order
  }
  command PlaceOrder {
    aggregate Order
    rejects "empty order"
    emits OrderPlaced
  }
  actor Customer {
    dispatches PlaceOrder
  }
  on OrderPlaced {
    publishes ordering.integration.order_placed.v1 via "OrderPlaced Outbound ACL"
  }
}
`,
		"payments.choreo": `
context payments {
  command CollectPayment {
    emits PaymentCaptured
  }
  event PaymentCaptured v1
  policy CollectionPolicy {
    on contract ordering.integration.order_placed.v1 via "OrderPlaced Inbound ACL" {
      dispatches CollectPayment
    }
  }
}
`,
	})
	diags := mustAnalyze(t, ws, lint.Config{})
	if len(diags) != 0 {
		t.Fatalf("expected clean lint, got %+v", diags)
	}
}

func TestAnalyze_DetectsAllDiagnosticCodes(t *testing.T) {
	t.Parallel()

	t.Run("duplicates_missing_refs_cross_bc_cycles_warnings", func(t *testing.T) {
		t.Parallel()
		ws := parseWorkspace(t, map[string]string{
			"bad.choreo": `
context ordering {
  aggregate Order
  aggregate Order
  contract ordering.unused.v1
  contract ordering.old.v1 deprecated
  event SecretCaptured v1 {
    aggregate Order
    fields {
      email: string
    }
  }
  event BadVer v2 upcasts v1
  event ChainEv v1
  event ChainEv v2
  event CycleEv v1
  command NoOp
  command LoopCmd {
    emits CycleEv, OtherEv
  }
  on CycleEv {
    triggers LoopPolicy
    publishes ordering.old.v1 via "Old Outbound ACL"
  }
  policy LoopPolicy {
    dispatches LoopCmd
  }
}
context payments {
  event OtherEv v1
  policy P {
    on contract ordering.old.v1 via "Old Inbound ACL" {
      dispatches CollectPayment
    }
  }
  command CollectPayment {
    emits OtherEv
  }
}
`,
		})
		diags := mustAnalyze(t, ws, lint.Config{})
		for _, want := range []string{
			"CHOREO002",
			"CHOREO004",
			"CHOREO005",
			"CHOREO007",
			"CHOREO102",
			"CHOREO103",
		} {
			if !hasCode(diags, want) {
				t.Fatalf("expected diagnostic code %s, got %+v", want, diags)
			}
		}
	})

	t.Run("unresolved_reference", func(t *testing.T) {
		t.Parallel()
		ws := parseWorkspace(t, map[string]string{
			"missing.choreo": `
context a {
  command Do {
    aggregate MissingAgg
    emits MissingEv
  }
}
`,
		})
		diags := mustAnalyze(t, ws, lint.Config{})
		if !hasCode(diags, "CHOREO003") {
			t.Fatalf("expected CHOREO003, got %+v", diags)
		}
	})

	t.Run("frozen_event_and_contract_removal_against_base", func(t *testing.T) {
		t.Parallel()
		base := parseWorkspace(t, map[string]string{
			"base.choreo": `
context ordering {
  contract ordering.order_placed.v1
  event OrderPlaced v1 frozen {
    fields {
      order_id: string
      total: int64
    }
  }
}
`,
		})
		head := parseWorkspace(t, map[string]string{
			"head.choreo": `
context ordering {
  event OrderPlaced v1 frozen {
    fields {
      order_id: string
    }
  }
}
`,
		})
		diags := mustAnalyze(t, head, lint.Config{BaseWorkspace: base})
		if !hasCode(diags, "CHOREO006") {
			t.Fatalf("expected CHOREO006 on frozen field/contract mutation, got %+v", diags)
		}
	})

	t.Run("actor_declarations_merging_scoping_and_hygiene", func(t *testing.T) {
		t.Parallel()
		// Clean multi-file workspace: repeated actor Customer merged across 2 files in ordering,
		// plus same actor Customer declared independently in payments with zero collision.
		clean := parseWorkspace(t, map[string]string{
			"ordering_place.choreo": `
context ordering {
  event OrderPlaced v1
  command PlaceOrder {
    emits OrderPlaced
  }
  actor Customer {
    dispatches PlaceOrder
  }
}
`,
			"ordering_cancel.choreo": `
context ordering {
  event OrderCanceled v1
  command CancelOrder {
    emits OrderCanceled
  }
  actor Customer {
    dispatches CancelOrder
  }
  actor SupportAgent {
    dispatches CancelOrder
  }
}
scenario "s1" {
  step ordering.PlaceOrder by Customer
  step ordering.CancelOrder by Customer
  step ordering.CancelOrder by SupportAgent
  step payments.AuthorizePayment by Customer
}
`,
			"payments.choreo": `
context payments {
  event PaymentAuthorized v1
  command AuthorizePayment {
    emits PaymentAuthorized
  }
  actor Customer {
    dispatches AuthorizePayment
  }
}
`,
		})
		if diags := mustAnalyze(t, clean, lint.Config{}); len(diags) != 0 {
			t.Fatalf("expected clean merged/scoped actor workspace, got %+v", diags)
		}

		// Hygiene: unreachable command, empty actor, unused external -> CHOREO102.
		hygiene := parseWorkspace(t, map[string]string{
			"hygiene.choreo": `
context ordering {
  event OrderPlaced v1
  command OrphanCmd {
    emits OrderPlaced
  }
  actor EmptyActor
  external UnusedExt
}
`,
		})
		hDiags := mustAnalyze(t, hygiene, lint.Config{})
		for _, want := range []string{"unreachable", "dispatches no commands", "never used"} {
			var found bool
			for _, d := range hDiags {
				if d.Code == "CHOREO102" && strings.Contains(d.Message, want) {
					found = true
				}
			}
			if !found {
				t.Fatalf("expected CHOREO102 containing %q, got %+v", want, hDiags)
			}
		}

		// Duplicate dispatch under same (bc, actor) across files -> CHOREO002,
		// duplicate dispatch under same (bc, external) -> CHOREO002,
		// missing dispatched command -> CHOREO003,
		// scenario unknown actor -> CHOREO003,
		// scenario wrong actor -> CHOREO004.
		bad := parseWorkspace(t, map[string]string{
			"a.choreo": `
context ordering {
  event E v1
  command Pub {
    emits E
  }
  command Other {
    emits E
  }
  actor Customer {
    dispatches Pub, MissingCmd
  }
  actor OtherActor {
    dispatches Other
  }
  external Hook {
    dispatches Pub, Pub via "Hook Inbound ACL"
  }
}
`,
			"b.choreo": `
context ordering {
  actor Customer {
    dispatches Pub
  }
}
scenario "unknown-actor" {
  step ordering.Pub by Ghost
}
scenario "wrong-actor" {
  step ordering.Pub by OtherActor
}
`,
		})
		diags := mustAnalyze(t, bad, lint.Config{})
		var dupActor, dupExt, missingCmd, unknownActor, wrongActor bool
		for _, d := range diags {
			switch {
			case d.Code == "CHOREO002" && strings.Contains(d.Message, "for actor \"Customer\""):
				dupActor = true
			case d.Code == "CHOREO002" && strings.Contains(d.Message, "for external system \"Hook\""):
				dupExt = true
			case d.Code == "CHOREO003" && strings.Contains(d.Message, "MissingCmd"):
				missingCmd = true
			case d.Code == "CHOREO003" && strings.Contains(d.Message, "unknown actor \"Ghost\""):
				unknownActor = true
			case d.Code == "CHOREO004" && strings.Contains(d.Message, "does not dispatch \"Pub\""):
				wrongActor = true
			}
		}
		if !dupActor || !dupExt || !missingCmd || !unknownActor || !wrongActor {
			t.Fatalf("missing expected diags (dupActor=%t dupExt=%t missingCmd=%t unknownActor=%t wrongActor=%t): %+v",
				dupActor, dupExt, missingCmd, unknownActor, wrongActor, diags)
		}
	})

	t.Run("projection_policy_boundaries_and_CHOREO104", func(t *testing.T) {
		mixed := parseWorkspace(t, map[string]string{
			"mixed.choreo": `
context ordering {
  projection order_summaries
  contract ordering.integration.order_placed.v1
  event OrderPlaced v1
  command PlaceOrder {
    emits OrderPlaced
  }
  actor Customer {
    dispatches PlaceOrder
  }
  on OrderPlaced {
    projects order_summaries
    publishes ordering.integration.order_placed.v1 via "OrderPlaced Outbound ACL"
  }
}
`,
		})
		mixedDiags := mustAnalyze(t, mixed, lint.Config{})
		if !hasCode(mixedDiags, "CHOREO104") {
			t.Fatalf("expected CHOREO104 warning on mixed on block, got %+v", mixedDiags)
		}

		badSeparation := parseWorkspace(t, map[string]string{
			"payments.choreo": `
context payments {
  event PaymentCaptured v1
  contract payments.integration.paid.v1
}
`,
			"ordering.choreo": `
context ordering {
  event OrderPlaced v1
  command PlaceOrder {
    emits OrderPlaced
  }
  actor Customer {
    dispatches PlaceOrder
  }
  projection LeakyProj {
    on OrderPlaced {
      publishes payments.integration.paid.v1 via "Bad ACL"
    }
    triggers UnknownPol
  }
  projection CrossBCProj {
    on payments.PaymentCaptured
  }
  policy DuplicatePolicy {
    on OrderPlaced {
      dispatches MissingCmd
    }
  }
  policy DuplicatePolicy {
    on MissingEvent {
      dispatches MissingCmd
    }
  }
}
`,
		})
		badDiags := mustAnalyze(t, badSeparation, lint.Config{})
		for _, code := range []string{"CHOREO002", "CHOREO003", "CHOREO004"} {
			if !hasCode(badDiags, code) {
				t.Fatalf("expected %s in projection/policy lint diagnostics, got %+v", code, badDiags)
			}
		}

		cyclic := parseWorkspace(t, map[string]string{
			"cycle.choreo": `
context ordering {
  event E1 v1
  command C1 {
    emits E1
  }
  actor Customer {
    dispatches C1
  }
  policy LoopPolicy {
    on E1 {
      dispatches C1
    }
  }
}
`,
		})
		cycleDiags := mustAnalyze(t, cyclic, lint.Config{})
		if !hasCode(cycleDiags, "CHOREO007") {
			t.Fatalf("expected CHOREO007 cycle through policy, got %+v", cycleDiags)
		}

		// Two independent rules on the same policy must NOT trigger a false CHOREO007 cycle.
		nonCyclicMultiRule := parseWorkspace(t, map[string]string{
			"multi.choreo": `
context ordering {
  event E1 v1
  event E2 v1
  event E3 v1
  command StartCmd {
    emits E1
  }
  actor Customer {
    dispatches StartCmd
  }
  command MidCmd {
    emits E2
  }
  command EndCmd {
    emits E3
  }
  policy WorkflowPolicy {
    on E1 {
      dispatches MidCmd
    }
    on E2 {
      dispatches EndCmd
    }
  }
}
`,
		})
		if multiDiags := mustAnalyze(t, nonCyclicMultiRule, lint.Config{}); len(multiDiags) > 0 {
			t.Fatalf("multi-rule acyclic policy must not warn or cycle, got %+v", multiDiags)
		}
	})

	t.Run("frozen_event_optional_nullable_and_collection_drift", func(t *testing.T) {
		t.Parallel()

		clean := parseWorkspace(t, map[string]string{
			"clean.choreo": `/* clean spec */
context ordering {
  aggregate Order
  event OrderPlaced v1 frozen {
    aggregate Order
    fields {
      order_id: uuid
      tags: []string
      codes: list<int64>
      items: array<string>
      note: string?
      promo: optional<string>
      nick: string @optional
      deleted_at: timestamp @nullable
    }
  }
  command PlaceOrder {
    aggregate Order
    emits OrderPlaced
  }
  actor Customer {
    dispatches PlaceOrder
  }
}
`,
		})
		if diags := mustAnalyze(t, clean, lint.Config{BaseWorkspace: clean}); len(diags) != 0 {
			t.Fatalf("expected 0 diagnostics for identical collection/optional frozen spec, got %+v", diags)
		}

		assertFrozenDrift := func(name, baseFields, headFields string) {
			t.Helper()
			base := parseWorkspace(t, map[string]string{
				"base.choreo": "context ordering {\n  event OrderPlaced v1 frozen {\n    fields {\n" + baseFields + "\n    }\n  }\n}\n",
			})
			head := parseWorkspace(t, map[string]string{
				"head.choreo": "context ordering {\n  event OrderPlaced v1 frozen {\n    fields {\n" + headFields + "\n    }\n  }\n}\n",
			})
			diags := mustAnalyze(t, head, lint.Config{BaseWorkspace: base})
			if !hasCode(diags, "CHOREO006") {
				t.Fatalf("%s: expected CHOREO006, got %+v", name, diags)
			}
		}

		assertFrozenDrift("optional_attr_added", "      note: string", "      note: string @optional")
		assertFrozenDrift("nullable_attr_added", "      note: string", "      note: string @nullable")
		assertFrozenDrift("optional_attr_removed", "      note: string @optional", "      note: string")
		assertFrozenDrift("nullable_attr_removed", "      note: string @nullable", "      note: string")
		assertFrozenDrift("optional_suffix_changed", "      note: string", "      note: string?")
		assertFrozenDrift("collection_wrapper_changed", "      tags: []string", "      tags: list<string>")
	})

	t.Run("deprecated_contract_tombstone_supports_single_wave_cutover_and_subsequent_removal", func(t *testing.T) {
		t.Parallel()

		baseLive := parseWorkspace(t, map[string]string{
			"specs.choreo": `
context expenses {
  contract expenses.integration.expense_approved.v1
  event ExpenseApproved v1 frozen
  command ApproveExpense {
    emits ExpenseApproved
  }
  actor Employee {
    dispatches ApproveExpense
  }
  on ExpenseApproved {
    publishes expenses.integration.expense_approved.v1 via "ExpenseApproved Outbound ACL"
  }
}
context reimbursement {
  event PayoutScheduled v1
  command SchedulePayout {
    emits PayoutScheduled
  }
  policy SchedulePayoutPolicy {
    on contract expenses.integration.expense_approved.v1 via "ExpenseApproved Inbound ACL" {
      dispatches SchedulePayout
    }
  }
}
`,
		})

		headCutover := parseWorkspace(t, map[string]string{
			"specs.choreo": `
context expenses {
  contract expenses.integration.expense_approved.v1 deprecated
  contract expenses.integration.expense_approved.v2
  event ExpenseApproved v1 frozen
  command ApproveExpense {
    emits ExpenseApproved
  }
  actor Employee {
    dispatches ApproveExpense
  }
  on ExpenseApproved {
    publishes expenses.integration.expense_approved.v2 via "ExpenseApproved Outbound ACL"
  }
}
context reimbursement {
  event PayoutScheduled v1
  command SchedulePayout {
    emits PayoutScheduled
  }
  policy SchedulePayoutPolicy {
    on contract expenses.integration.expense_approved.v2 via "ExpenseApproved Inbound ACL" {
      dispatches SchedulePayout
    }
  }
}
`,
		})
		if diags := mustAnalyze(t, headCutover, lint.Config{BaseWorkspace: baseLive}); len(diags) != 0 {
			t.Fatalf("expected 0 diagnostics when cutting over to v2 with deprecated v1 tombstone, got %+v", diags)
		}

		headRemovedAfterDeprecation := parseWorkspace(t, map[string]string{
			"specs.choreo": `
context expenses {
  contract expenses.integration.expense_approved.v2
  event ExpenseApproved v1 frozen
  command ApproveExpense {
    emits ExpenseApproved
  }
  actor Employee {
    dispatches ApproveExpense
  }
  on ExpenseApproved {
    publishes expenses.integration.expense_approved.v2 via "ExpenseApproved Outbound ACL"
  }
}
context reimbursement {
  event PayoutScheduled v1
  command SchedulePayout {
    emits PayoutScheduled
  }
  policy SchedulePayoutPolicy {
    on contract expenses.integration.expense_approved.v2 via "ExpenseApproved Inbound ACL" {
      dispatches SchedulePayout
    }
  }
}
`,
		})
		if diags := mustAnalyze(t, headRemovedAfterDeprecation, lint.Config{BaseWorkspace: headCutover}); len(diags) != 0 {
			t.Fatalf("expected 0 diagnostics when removing previously deprecated contract, got %+v", diags)
		}
		if diags := mustAnalyze(t, headRemovedAfterDeprecation, lint.Config{BaseWorkspace: baseLive}); !hasCode(diags, "CHOREO006") {
			t.Fatalf("expected CHOREO006 when removing non-deprecated baseline contract, got %+v", diags)
		}
	})

	t.Run("external_systems_rules_hygiene_and_shared_cycle_safety", func(t *testing.T) {
		t.Parallel()

		// Clean external system usage across outbound call + inbound webhook + outbound-only bare external.
		clean := parseWorkspace(t, map[string]string{
			"specs.choreo": `
context payments {
  aggregate Payment
  event ChargeRequested v1
  event PaymentCaptured v1
  command RequestCharge {
    aggregate Payment
    emits ChargeRequested
  }
  command HandleStripeWebhook {
    aggregate Payment
    emits PaymentCaptured
  }
  actor Customer {
    dispatches RequestCharge
  }
  external Stripe {
    dispatches HandleStripeWebhook via "Stripe Webhook ACL"
  }
  external BankGateway
  policy ChargePolicy {
    on ChargeRequested {
      calls Stripe via "Stripe Charge ACL"
      calls BankGateway via "BankGateway Outbound ACL"
    }
  }
}

scenario "card-flow" {
  step payments.RequestCharge by Customer
  step payments.HandleStripeWebhook from Stripe
}
`,
		})
		if diags := mustAnalyze(t, clean, lint.Config{}); len(diags) != 0 {
			t.Fatalf("expected 0 diagnostics for clean external system flows, got %+v", diags)
		}

		// Violations: duplicate dispatch, unknown external in policy calls & scenario from, direct command -> external, unused external.
		bad := parseWorkspace(t, map[string]string{
			"bad.choreo": `
context payments {
  aggregate Payment
  event ChargeRequested v1
  command RequestCharge {
    aggregate Payment
    calls Stripe via "Stripe Charge ACL"
    emits ChargeRequested
  }
  command Hook {
    aggregate Payment
    emits ChargeRequested
  }
  external Stripe {
    dispatches Hook, Hook via "Stripe Hook ACL"
  }
  external UnusedGateway
  policy ChargePolicy {
    on ChargeRequested {
      calls MissingExt via "MissingExt Outbound ACL"
    }
  }
}

scenario "bad-sc" {
  step payments.RequestCharge from MissingExt
}
`,
		})
		diags := mustAnalyze(t, bad, lint.Config{})
		for _, want := range []string{"CHOREO002", "CHOREO003", "CHOREO004", "CHOREO102"} {
			if !hasCode(diags, want) {
				t.Fatalf("expected diagnostic code %s for invalid external usages, got %+v", want, diags)
			}
		}
		var sawDirectCmdCall, sawWrongPolicyExt bool
		for i := range diags {
			if diags[i].Code == "CHOREO004" && strings.Contains(diags[i].Message, "cannot call external system") {
				sawDirectCmdCall = true
			}
			if diags[i].Code == "CHOREO003" && strings.Contains(diags[i].Message, "MissingExt") {
				sawWrongPolicyExt = true
			}
		}
		if !sawDirectCmdCall || !sawWrongPolicyExt {
			t.Fatalf("expected CHOREO004 direct call (%t) and CHOREO003 policy external (%t), got %+v",
				sawDirectCmdCall, sawWrongPolicyExt, diags)
		}
	})

	t.Run("encrypt_by_field_CHOREO003_frozen_CHOREO006_and_contract_erasable_CHOREO105", func(t *testing.T) {
		t.Parallel()

		// Valid @encrypt usages: event erasable (with/without by:) + rotatable, and contract rotatable.
		clean := parseWorkspace(t, map[string]string{
			"clean.choreo": `
context accounts {
  contract accounts.integration.secret_rotated.v1 {
    fields {
      account_id: uuid
      api_token: string @encrypt(rotatable, by: account_id)
    }
  }
  event AccountCreated v1 frozen {
    fields {
      email: string @encrypt(erasable, by: customer_id)
      customer_id: string
      api_token: string @encrypt(rotatable)
    }
  }
  command CreateAccount {
    emits AccountCreated
  }
  actor Admin {
    dispatches CreateAccount
  }
  on AccountCreated {
    publishes accounts.integration.secret_rotated.v1 via "SecretRotated Outbound ACL"
  }
}
`,
		})
		if diags := mustAnalyze(t, clean, lint.Config{BaseWorkspace: clean}); len(diags) != 0 {
			t.Fatalf("expected 0 diagnostics for valid @encrypt workspace, got %+v", diags)
		}

		// Invalid by: references on event and contract fields -> CHOREO003.
		badBy := parseWorkspace(t, map[string]string{
			"bad_by.choreo": `
context accounts {
  contract accounts.integration.v1 {
    fields {
      missing_ref: string @encrypt(rotatable, by: nonexistent_id)
      other_secret: string @encrypt(rotatable)
      chained_ref: string @encrypt(rotatable, by: other_secret)
    }
  }
  event OtherEv v1 {
    fields {
      external_id: string
    }
  }
  event AccountCreated v1 {
    fields {
      cross_ev_ref: string @encrypt(erasable, by: external_id)
      self_ref: string @encrypt(erasable, by: self_ref)
      enc_key: string @encrypt(erasable)
      enc_target: string @encrypt(erasable, by: enc_key)
    }
  }
  command CreateAccount {
    emits AccountCreated, OtherEv
  }
  on AccountCreated {
    publishes accounts.integration.v1 via "Accounts Outbound ACL"
  }
}
`,
		})
		badDiags := mustAnalyze(t, badBy, lint.Config{})
		choreo003Count := 0
		for i := range badDiags {
			if badDiags[i].Code == "CHOREO003" {
				choreo003Count++
				if badDiags[i].Severity != spec.SeverityError {
					t.Fatalf("expected CHOREO003 SeverityError, got %+v", badDiags[i])
				}
			}
		}
		if choreo003Count != 5 {
			t.Fatalf("expected 5 CHOREO003 diagnostics for invalid by: targets (contract missing, contract encrypted, event cross-event, event self, event encrypted), got %d: %+v",
				choreo003Count, badDiags)
		}

		// Contract with @encrypt(erasable) -> CHOREO105 SeverityWarning (rotatable must NOT trigger CHOREO105).
		contractErasable := parseWorkspace(t, map[string]string{
			"contract_erasable.choreo": `
context accounts {
  contract accounts.integration.account_created.v1 {
    fields {
      customer_id: string
      email: string @encrypt(erasable, by: customer_id)
      token: string @encrypt(rotatable, by: customer_id)
    }
  }
  event AccountCreated v1 {
    fields {
      email: string @encrypt(erasable)
    }
  }
  command CreateAccount {
    emits AccountCreated
  }
  on AccountCreated {
    publishes accounts.integration.account_created.v1 via "AccountCreated Outbound ACL"
  }
}
`,
		})
		ceDiags := mustAnalyze(t, contractErasable, lint.Config{})
		var choreo105Count int
		for i := range ceDiags {
			if ceDiags[i].Code == "CHOREO105" {
				choreo105Count++
				if ceDiags[i].Severity != spec.SeverityWarning || !strings.Contains(ceDiags[i].Message, "email") {
					t.Fatalf("unexpected CHOREO105 diagnostic: %+v", ceDiags[i])
				}
			}
		}
		if choreo105Count != 1 {
			t.Fatalf("expected exactly 1 CHOREO105 warning on contract @encrypt(erasable) field, got %d: %+v", choreo105Count, ceDiags)
		}

		// Frozen event mutation of @encrypt Lifecycle or ByField -> CHOREO006.
		assertFrozenEncryptDrift := func(name, baseFields, headFields string) {
			t.Helper()
			base := parseWorkspace(t, map[string]string{
				"base.choreo": "context accounts {\n  event AccountCreated v1 frozen {\n    fields {\n" + baseFields + "\n    }\n  }\n}\n",
			})
			head := parseWorkspace(t, map[string]string{
				"head.choreo": "context accounts {\n  event AccountCreated v1 frozen {\n    fields {\n" + headFields + "\n    }\n  }\n}\n",
			})
			diags := mustAnalyze(t, head, lint.Config{BaseWorkspace: base})
			if !hasCode(diags, "CHOREO006") {
				t.Fatalf("%s: expected CHOREO006, got %+v", name, diags)
			}
		}

		assertFrozenEncryptDrift("encrypt_added", "      email: string", "      email: string @encrypt(erasable)")
		assertFrozenEncryptDrift("encrypt_removed", "      email: string @encrypt(erasable)", "      email: string")
		assertFrozenEncryptDrift("lifecycle_changed", "      secret: string @encrypt(erasable)", "      secret: string @encrypt(rotatable)")
		assertFrozenEncryptDrift("by_field_added",
			"      customer_id: string\n      email: string @encrypt(erasable)",
			"      customer_id: string\n      email: string @encrypt(erasable, by: customer_id)")
		assertFrozenEncryptDrift("by_field_changed",
			"      customer_id: string\n      tenant_id: string\n      email: string @encrypt(erasable, by: customer_id)",
			"      customer_id: string\n      tenant_id: string\n      email: string @encrypt(erasable, by: tenant_id)")
	})
}

func TestAnalyze_InternalCommandScenarioFlowErrors(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name     string
		flowLine string
		wantCode string
		wantSub  string
		forbid   string
	}{
		{
			name:     "public actor command allowed",
			flowLine: `step loans.OpenLoan by Clerk`,
			forbid:   "CHOREO004",
		},
		{
			name:     "public external command allowed",
			flowLine: `step loans.HandleWebhook from Webhook`,
			forbid:   "CHOREO004",
		},
		{
			name:     "noop step without body allowed",
			flowLine: `step loans.OpenLoan by Clerk -> noop`,
			forbid:   "CHOREO004",
		},
		{
			name:     "rejected step without body allowed",
			flowLine: `step loans.OpenLoan by Clerk -> rejected`,
			forbid:   "CHOREO004",
		},
		{
			name:     "empty step body errors",
			flowLine: `step loans.OpenLoan by Clerk {}`,
			wantCode: "CHOREO004",
			wantSub:  "empty body block",
		},
		{
			name:     "noop step with empty braces errors",
			flowLine: `step loans.OpenLoan by Clerk -> noop {}`,
			wantCode: "CHOREO004",
			wantSub:  "must not have a body block",
		},
		{
			name:     "rejected step with empty braces errors",
			flowLine: `step loans.OpenLoan by Clerk -> rejected {}`,
			wantCode: "CHOREO004",
			wantSub:  "must not have a body block",
		},
		{
			name:     "noop step with rule errors",
			flowLine: `step loans.OpenLoan by Clerk -> noop { loans.CloseLoan -> noop }`,
			wantCode: "CHOREO004",
			wantSub:  "must not declare emitted events or downstream rules",
		},
		{
			name:     "rejected step with rule errors",
			flowLine: `step loans.OpenLoan by Clerk -> rejected { loans.CloseLoan -> rejected }`,
			wantCode: "CHOREO004",
			wantSub:  "must not declare emitted events or downstream rules",
		},
		{
			name:     "repeating entry command in rule block errors",
			flowLine: `step loans.OpenLoan by Clerk { loans.OpenLoan -> LoanCreated }`,
			wantCode: "CHOREO004",
			wantSub:  "cannot repeat entry command",
		},
		{
			name:     "internal command with actor errors",
			flowLine: `step loans.CloseLoan by Clerk`,
			wantCode: "CHOREO004",
			wantSub:  "does not dispatch",
		},
		{
			name:     "unknown command in valid context reports CHOREO003",
			flowLine: `step loans.MissingCmd by Clerk`,
			wantCode: "CHOREO003",
			wantSub:  "unknown command",
			forbid:   "CHOREO004",
		},
		{
			name:     "unknown context reports CHOREO003",
			flowLine: `step missing.OpenLoan by Clerk`,
			wantCode: "CHOREO003",
			wantSub:  "unknown context",
			forbid:   "CHOREO004",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			ws := parseWorkspace(t, map[string]string{
				"internal_flow.choreo": `
context loans {
  contract loans.integration.opened.v1
  event LoanCreated v1
  event LoanClosed v1
  command OpenLoan {
    emits LoanCreated
  }
  command HandleWebhook {
    emits LoanCreated
  }
  command CloseLoan {
    emits LoanClosed
  }
  actor Clerk {
    dispatches OpenLoan
  }
  external Webhook {
    dispatches HandleWebhook via "Webhook Inbound ACL"
  }
  policy ClosePolicy {
    on LoanCreated {
      dispatches CloseLoan
    }
  }
}
scenario "root-check" {
  ` + tc.flowLine + `
}
`,
			})
			diags := mustAnalyze(t, ws, lint.Config{})
			var foundWant bool
			for _, d := range diags {
				if tc.forbid != "" && d.Code == tc.forbid {
					t.Fatalf("unexpected diagnostic %s: %+v", tc.forbid, d)
				}
				if tc.wantCode != "" && d.Code == tc.wantCode && d.Severity == spec.SeverityError && strings.Contains(d.Message, tc.wantSub) {
					foundWant = true
				}
			}
			if tc.wantCode != "" && !foundWant {
				t.Fatalf("expected %s error containing %q, got %+v", tc.wantCode, tc.wantSub, diags)
			}
		})
	}
}

func TestAnalyze_RedundantReactionProjectionCHOREO104(t *testing.T) {
	t.Parallel()

	t.Run("redundant_projects_only", func(t *testing.T) {
		t.Parallel()
		ws := parseWorkspace(t, map[string]string{
			"redundant.choreo": `
context treasury {
  projection ExpenseBoard {
    on ExpenseSubmitted
  }
  event ExpenseSubmitted v1
  command SubmitExpense {
    emits ExpenseSubmitted
  }
  on ExpenseSubmitted {
    projects ExpenseBoard
  }
}
`,
		})
		diags := mustAnalyze(t, ws, lint.Config{})
		var count int
		for _, d := range diags {
			if d.Code == "CHOREO104" {
				count++
				if d.Severity != spec.SeverityWarning || !strings.Contains(d.Message, "redundantly projects") {
					t.Fatalf("unexpected CHOREO104 diagnostic: %+v", d)
				}
			}
		}
		if count != 1 {
			t.Fatalf("expected 1 CHOREO104 warning, got %d: %+v", count, diags)
		}
	})

	t.Run("redundant_projects_with_publishes_reports_both", func(t *testing.T) {
		t.Parallel()
		ws := parseWorkspace(t, map[string]string{
			"both.choreo": `
context treasury {
  contract treasury.integration.expense_submitted.v1
  projection ExpenseBoard {
    on ExpenseSubmitted
  }
  event ExpenseSubmitted v1
  command SubmitExpense {
    emits ExpenseSubmitted
  }
  on ExpenseSubmitted {
    projects ExpenseBoard
    publishes treasury.integration.expense_submitted.v1 via "ExpenseSubmitted Outbound ACL"
  }
}
`,
		})
		diags := mustAnalyze(t, ws, lint.Config{})
		var sawMixed, sawRedundant bool
		for _, d := range diags {
			if d.Code == "CHOREO104" && d.Severity == spec.SeverityWarning {
				if strings.Contains(d.Message, "mixes read-model projections") {
					sawMixed = true
				}
				if strings.Contains(d.Message, "redundantly projects") {
					sawRedundant = true
				}
			}
		}
		if !sawMixed || !sawRedundant {
			t.Fatalf("expected both mixed and redundant CHOREO104 warnings, got %+v", diags)
		}
	})

	t.Run("distinct_event_subscription_is_clean", func(t *testing.T) {
		t.Parallel()
		ws := parseWorkspace(t, map[string]string{
			"clean.choreo": `
context treasury {
  projection ExpenseBoard {
    on ExpenseApproved
  }
  event ExpenseSubmitted v1
  event ExpenseApproved v1
  command SubmitExpense {
    emits ExpenseSubmitted, ExpenseApproved
  }
  actor Employee {
    dispatches SubmitExpense
  }
  on ExpenseSubmitted {
    projects ExpenseBoard
  }
}
`,
		})
		if diags := mustAnalyze(t, ws, lint.Config{}); len(diags) != 0 {
			t.Fatalf("expected clean lint when events differ, got %+v", diags)
		}
	})

	t.Run("cross_file_merged_context_reports_CHOREO104", func(t *testing.T) {
		t.Parallel()
		ws := parseWorkspace(t, map[string]string{
			"proj.choreo": `
context treasury {
  projection ExpenseBoard {
    on ExpenseSubmitted
  }
  event ExpenseSubmitted v1
}
`,
			"rx.choreo": `
context treasury {
  command SubmitExpense {
    emits ExpenseSubmitted
  }
  on ExpenseSubmitted {
    projects ExpenseBoard
  }
}
`,
		})
		diags := mustAnalyze(t, ws, lint.Config{})
		var found bool
		for _, d := range diags {
			if d.Code == "CHOREO104" && d.Severity == spec.SeverityWarning && strings.Contains(d.Message, "redundantly projects") {
				found = true
			}
		}
		if !found {
			t.Fatalf("expected cross-file redundant CHOREO104 warning, got %+v", diags)
		}
	})
}

func TestAnalyze_PolicyWhenGuards(t *testing.T) {
	t.Parallel()

	t.Run("distinct_when_guards_allowed_and_no_false_cycle", func(t *testing.T) {
		t.Parallel()
		ws := parseWorkspace(t, map[string]string{
			"loans.choreo": `
context loans {
  actor Clerk
  event LoanReturned v1
  event CopyRestocked v1
  event CopyQuarantined v1
  contract loans.integration.loan_returned.v1

  command ReturnLoan { emits LoanReturned }
  actor Clerk { dispatches ReturnLoan }
  command RestockCopy { emits CopyRestocked }
  command QuarantineCopy { emits CopyQuarantined }

  on LoanReturned {
    publishes loans.integration.loan_returned.v1 via "LoanReturned Outbound ACL"
  }

  policy ReturnPolicy {
    on LoanReturned when "intact" {
      dispatches RestockCopy
    }
    on LoanReturned when "damaged" {
      dispatches QuarantineCopy
    }
    on contract loans.integration.loan_returned.v1 via "LoanReturned Inbound ACL" when "intact" {
      dispatches RestockCopy
    }
    on contract loans.integration.loan_returned.v1 via "LoanReturned Inbound ACL" when "damaged" {
      dispatches QuarantineCopy
    }
  }
}
`,
		})
		if diags := mustAnalyze(t, ws, lint.Config{}); len(diags) != 0 {
			t.Fatalf("expected clean lint for distinct when guards, got %+v", diags)
		}
	})

	t.Run("duplicate_event_when_reports_CHOREO002", func(t *testing.T) {
		t.Parallel()
		ws := parseWorkspace(t, map[string]string{
			"dup.choreo": `
context loans {
  actor Clerk
  event LoanReturned v1
  event CopyRestocked v1
  command ReturnLoan { emits LoanReturned }
  actor Clerk { dispatches ReturnLoan }
  command RestockCopy { emits CopyRestocked }

  policy ReturnPolicy {
    on LoanReturned when "damaged" {
      dispatches RestockCopy
    }
    on LoanReturned when "damaged" {
      dispatches RestockCopy
    }
  }
}
`,
		})
		diags := mustAnalyze(t, ws, lint.Config{})
		if !hasCode(diags, "CHOREO002") {
			t.Fatalf("expected CHOREO002 for duplicate (event, when), got %+v", diags)
		}
	})

	t.Run("duplicate_unguarded_event_and_contract_rules_report_CHOREO002", func(t *testing.T) {
		t.Parallel()
		ws := parseWorkspace(t, map[string]string{
			"dup.choreo": `
context loans {
  actor Clerk
  event LoanReturned v1
  event CopyRestocked v1
  contract loans.integration.loan_returned.v1
  command ReturnLoan { emits LoanReturned }
  actor Clerk { dispatches ReturnLoan }
  command RestockCopy { emits CopyRestocked }

  on LoanReturned {
    publishes loans.integration.loan_returned.v1 via "LoanReturned Outbound ACL"
  }

  policy ReturnPolicy {
    on LoanReturned { dispatches RestockCopy }
    on LoanReturned { dispatches RestockCopy }
    on contract loans.integration.loan_returned.v1 via "LoanReturned Inbound ACL" { dispatches RestockCopy }
    on contract loans.integration.loan_returned.v1 via "LoanReturned Inbound ACL" { dispatches RestockCopy }
  }
}
`,
		})
		diags := mustAnalyze(t, ws, lint.Config{})
		count := 0
		for _, d := range diags {
			if d.Code == "CHOREO002" {
				count++
			}
		}
		if count != 2 {
			t.Fatalf("expected 2 CHOREO002 diagnostics (event + contract), got %d: %+v", count, diags)
		}
	})

	t.Run("duplicate_contract_when_reports_CHOREO002", func(t *testing.T) {
		t.Parallel()
		ws := parseWorkspace(t, map[string]string{
			"dup.choreo": `
context loans {
  actor Clerk
  event LoanReturned v1
  event CopyRestocked v1
  contract loans.integration.loan_returned.v1
  command ReturnLoan { emits LoanReturned }
  actor Clerk { dispatches ReturnLoan }
  command RestockCopy { emits CopyRestocked }

  on LoanReturned {
    publishes loans.integration.loan_returned.v1 via "LoanReturned Outbound ACL"
  }

  policy ReturnPolicy {
    on contract loans.integration.loan_returned.v1 via "LoanReturned Inbound ACL" when "overdue" { dispatches RestockCopy }
    on contract loans.integration.loan_returned.v1 via "LoanReturned Inbound ACL" when "overdue" { dispatches RestockCopy }
  }
}
`,
		})
		diags := mustAnalyze(t, ws, lint.Config{})
		if !hasCode(diags, "CHOREO002") {
			t.Fatalf("expected CHOREO002 for duplicate (contract, when), got %+v", diags)
		}
	})
}

func TestAnalyze_RemovedBaselineSpansCHOREO006(t *testing.T) {
	t.Parallel()

	base := parseWorkspace(t, map[string]string{
		"specs/ordering_events.choreo": `context ordering {
  contract ordering.integration.order_placed.v1
  event OrderPlaced v1 frozen {
    fields {
      order_id: string
    }
  }
}
`,
	})
	head := parseWorkspace(t, map[string]string{
		"specs/ordering_events.choreo": `context ordering {
  command PlaceOrder
}
`,
	})

	diags := mustAnalyze(t, head, lint.Config{BaseWorkspace: base})
	var sawEvent, sawContract bool
	for _, d := range diags {
		if d.Code != "CHOREO006" {
			continue
		}
		if d.Span.File != "specs/ordering_events.choreo" || d.Span.Start.Line == 0 || d.Span.Start.Column == 0 {
			t.Fatalf("expected CHOREO006 span with baseline file and position, got %+v", d)
		}
		if strings.Contains(d.Message, "frozen event OrderPlaced v1") {
			sawEvent = true
			if d.Span.Start.Line != 3 {
				t.Fatalf("expected removed frozen event span on line 3, got %+v", d.Span)
			}
		}
		if strings.Contains(d.Message, `published contract "ordering.integration.order_placed.v1"`) {
			sawContract = true
			if d.Span.Start.Line != 2 {
				t.Fatalf("expected removed contract span on line 2, got %+v", d.Span)
			}
		}
	}
	if !sawEvent || !sawContract {
		t.Fatalf("expected both removed frozen event (%t) and contract (%t) CHOREO006 diagnostics, got %+v",
			sawEvent, sawContract, diags)
	}
}

func TestAnalyze_ContractCycleSpanAndDeterminismCHOREO007(t *testing.T) {
	t.Parallel()

	t.Run("contract_back_edge_has_declaration_span", func(t *testing.T) {
		t.Parallel()
		ws := parseWorkspace(t, map[string]string{
			"specs/orders.choreo": `context orders {
  contract orders.integration.loop.v1
  event Started v1
  event Repeated v1
  command AStart {
    emits Started
  }
  command ZLoop {
    emits Repeated
  }
  actor User {
    dispatches AStart
  }
  on Started {
    publishes orders.integration.loop.v1 via "Loop Outbound ACL"
  }
  on Repeated {
    publishes orders.integration.loop.v1 via "Loop Outbound ACL"
  }
  policy LoopPolicy {
    on contract orders.integration.loop.v1 via "Loop Inbound ACL" {
      dispatches ZLoop
    }
  }
}
`,
		})

		diags := mustAnalyze(t, ws, lint.Config{})
		var found bool
		for _, d := range diags {
			if d.Code == "CHOREO007" && strings.Contains(d.Message, "ct:orders.integration.loop.v1") {
				found = true
				if d.Span.File != "specs/orders.choreo" || d.Span.Start.Line != 2 || d.Span.Start.Column == 0 {
					t.Fatalf("expected CHOREO007 span at contract declaration specs/orders.choreo:2, got %+v", d)
				}
			}
		}
		if !found {
			t.Fatalf("expected CHOREO007 involving ct:orders.integration.loop.v1, got %+v", diags)
		}
	})

	t.Run("multi_context_cycle_order_is_deterministic", func(t *testing.T) {
		t.Parallel()
		files := map[string]string{
			"specs/alpha.choreo": `context alpha {
  contract alpha.integration.ping.v1
  event Pinged v1
  command EmitPing {
    emits Pinged
  }
  on Pinged {
    publishes alpha.integration.ping.v1 via "Ping Outbound ACL"
  }
  policy OnPong {
    on contract beta.integration.pong.v1 via "Pong Inbound ACL" {
      dispatches EmitPing
    }
  }
}
`,
			"specs/beta.choreo": `context beta {
  contract beta.integration.pong.v1
  event Ponged v1
  command EmitPong {
    emits Ponged
  }
  on Ponged {
    publishes beta.integration.pong.v1 via "Pong Outbound ACL"
  }
  policy OnPing {
    on contract alpha.integration.ping.v1 via "Ping Inbound ACL" {
      dispatches EmitPong
    }
  }
}
`,
			"specs/gamma.choreo": `context gamma {
  event Replied v1
  command Reply {
    emits Replied
  }
  on Replied {
    triggers GammaLoop
  }
  policy GammaLoop {
    on contract alpha.integration.ping.v1 via "Ping Inbound ACL" {
      dispatches Reply
    }
  }
}
`,
		}

		ws := parseWorkspace(t, files)
		var baseline []string
		for i := range 25 {
			diags := mustAnalyze(t, ws, lint.Config{})
			var cycleLines []string
			for _, d := range diags {
				if d.Code == "CHOREO007" {
					if d.Span.File == "" || d.Span.Start.Line == 0 || d.Span.Start.Column == 0 {
						t.Fatalf("iteration %d: CHOREO007 missing span: %+v", i, d)
					}
					cycleLines = append(cycleLines, d.String())
				}
			}
			if len(cycleLines) == 0 {
				t.Fatalf("iteration %d: expected CHOREO007 diagnostics, got %+v", i, diags)
			}
			if i == 0 {
				baseline = cycleLines
				continue
			}
			if strings.Join(cycleLines, "\n") != strings.Join(baseline, "\n") {
				t.Fatalf("iteration %d: non-deterministic CHOREO007 diagnostics:\ngot:  %v\nwant: %v", i, cycleLines, baseline)
			}
		}
	})
}

func TestAnalyze_CHOREO106_ScenarioCoverage(t *testing.T) {
	t.Parallel()

	t.Run("silent_when_no_scenarios", func(t *testing.T) {
		t.Parallel()
		ws := parseWorkspace(t, map[string]string{
			"ctx.choreo": `
context orders {
  event OrderCanceled v1
  command CancelOrder { emits OrderCanceled }
  actor Customer { dispatches CancelOrder }
  external Stripe { dispatches CancelOrder via "Stripe Cancel ACL" }
}
`,
		})
		diags := mustAnalyze(t, ws, lint.Config{})
		if hasCode(diags, "CHOREO106") {
			t.Fatalf("expected no CHOREO106 when no scenarios exist, got %+v", diags)
		}
	})

	t.Run("warns_on_uncovered_actor_and_external_triggers", func(t *testing.T) {
		t.Parallel()
		ws := parseWorkspace(t, map[string]string{
			"ctx.choreo": `
context orders {
  event OrderCanceled v1
  command CancelOrder { emits OrderCanceled }
  actor Customer { dispatches CancelOrder }
  actor SupportAgent { dispatches CancelOrder }
  external Stripe { dispatches CancelOrder via "Stripe Cancel ACL" }
}
scenario "partial" {
  step orders.CancelOrder by Customer
}
`,
		})
		diags := mustAnalyze(t, ws, lint.Config{})
		var msgs []string
		for i := range diags {
			if diags[i].Code == "CHOREO106" {
				if diags[i].Severity != spec.SeverityWarning {
					t.Fatalf("expected CHOREO106 severity warning, got %s", diags[i].Severity)
				}
				msgs = append(msgs, diags[i].Message)
			}
		}
		if len(msgs) != 2 {
			t.Fatalf("expected 2 CHOREO106 warnings, got %d: %+v", len(msgs), diags)
		}
		joined := strings.Join(msgs, "\n")
		if !strings.Contains(joined, `actor "SupportAgent"`) || !strings.Contains(joined, `external "Stripe"`) {
			t.Fatalf("expected warnings for SupportAgent and Stripe, got:\n%s", joined)
		}
	})

	t.Run("same_name_actor_and_external_remain_distinct", func(t *testing.T) {
		t.Parallel()
		ws := parseWorkspace(t, map[string]string{
			"ctx.choreo": `
context orders {
  event OrderCanceled v1
  command CancelOrder { emits OrderCanceled }
  actor Stripe { dispatches CancelOrder }
  external Stripe { dispatches CancelOrder via "Stripe Cancel ACL" }
}
scenario "actor-only" {
  step orders.CancelOrder by Stripe
}
`,
		})
		diags := mustAnalyze(t, ws, lint.Config{})
		var warnings []spec.Diagnostic
		for i := range diags {
			if diags[i].Code == "CHOREO106" {
				warnings = append(warnings, diags[i])
			}
		}
		if len(warnings) != 1 || !strings.Contains(warnings[0].Message, `external "Stripe"`) {
			t.Fatalf("expected single CHOREO106 warning for external Stripe, got %+v", warnings)
		}
	})

	t.Run("explicit_coverage_silences_warning", func(t *testing.T) {
		t.Parallel()
		ws := parseWorkspace(t, map[string]string{
			"ctx.choreo": `
context orders {
  event OrderPlaced v1
  event OrderCanceled v1
  command PlaceOrder { emits OrderPlaced }
  command CancelOrder { emits OrderCanceled }
  actor Customer { dispatches PlaceOrder, CancelOrder }
  external Stripe { dispatches CancelOrder via "Stripe Cancel ACL" }
}
scenario "covered" {
  step orders.PlaceOrder by Customer
  step orders.CancelOrder by Customer
  step orders.CancelOrder from Stripe
}
`,
		})
		diags := mustAnalyze(t, ws, lint.Config{})
		if len(diags) != 0 {
			t.Fatalf("expected zero diagnostics when all triggers are covered, got %+v", diags)
		}
	})

	t.Run("deduplicates_repeated_actor_declarations", func(t *testing.T) {
		t.Parallel()
		ws := parseWorkspace(t, map[string]string{
			"a.choreo": `
context orders {
  event OrderPlaced v1
  event OrderCanceled v1
  command PlaceOrder { emits OrderPlaced }
  command CancelOrder { emits OrderCanceled }
  actor Customer { dispatches PlaceOrder }
  actor SupportAgent { dispatches CancelOrder }
}
scenario "s1" {
  step orders.CancelOrder by SupportAgent
}
`,
			"b.choreo": `
context orders {
  actor Customer { dispatches PlaceOrder }
}
`,
		})
		diags := mustAnalyze(t, ws, lint.Config{})
		var count int
		for i := range diags {
			if diags[i].Code == "CHOREO106" {
				count++
			}
		}
		if count != 1 {
			t.Fatalf("expected exactly 1 deduplicated CHOREO106 warning, got %d: %+v", count, diags)
		}
	})
}

func TestAnalyze_NilWorkspaceAndDeterministicMessageSort(t *testing.T) {
	t.Parallel()

	t.Run("rejects nil workspace", func(t *testing.T) {
		t.Parallel()
		if diags, err := lint.Analyze(nil, lint.Config{}); err == nil || diags != nil {
			t.Fatalf("Analyze(nil) = (%v, %v), want (nil, error)", diags, err)
		}
	})

	t.Run("sorts diagnostics with identical location and code by message", func(t *testing.T) {
		t.Parallel()
		ws := parseWorkspace(t, map[string]string{
			"same.choreo": `context orders { command PlaceOrder { } }`,
		})
		diags := mustAnalyze(t, ws, lint.Config{})
		var sameLoc []spec.Diagnostic
		for _, d := range diags {
			if d.Code == "CHOREO102" && d.Span.File == "same.choreo" && d.Span.Start.Line == 1 {
				sameLoc = append(sameLoc, d)
			}
		}
		if len(sameLoc) < 2 {
			t.Fatalf("expected at least 2 CHOREO102 diagnostics on line 1, got %+v", diags)
		}
		for i := 1; i < len(sameLoc); i++ {
			if sameLoc[i-1].Message > sameLoc[i].Message {
				t.Fatalf("diagnostics not sorted by message: %q > %q", sameLoc[i-1].Message, sameLoc[i].Message)
			}
		}
	})
}

func TestAnalyze_PublishWhenGuards(t *testing.T) {
	t.Parallel()

	t.Run("distinct_when_guards_allowed_and_contract_marked_published", func(t *testing.T) {
		t.Parallel()
		ws := parseWorkspace(t, map[string]string{
			"ledger.choreo": `
context ledger {
  actor Accountant
  contract ledger.integration.journal_entry_posted.v1
  contract ledger.integration.journal_entry_posted.v2
  event JournalEntryPosted v1
  command PostJournalEntry { emits JournalEntryPosted }
  actor Accountant { dispatches PostJournalEntry }
  on JournalEntryPosted {
    publishes ledger.integration.journal_entry_posted.v1 via "JournalEntryPosted Outbound ACL" when "manual"
    publishes ledger.integration.journal_entry_posted.v1 via "JournalEntryPosted Outbound ACL" when "settlement"
    publishes ledger.integration.journal_entry_posted.v2 via "JournalEntryPosted v2 Outbound ACL"
  }
}
scenario "manual" {
  step ledger.PostJournalEntry by Accountant {
    ledger.JournalEntryPosted when "manual"
  }
}
`,
		})
		if diags := mustAnalyze(t, ws, lint.Config{}); len(diags) != 0 {
			t.Fatalf("expected clean lint for distinct publish when guards, got %+v", diags)
		}
	})

	t.Run("duplicate_contract_when_and_unguarded_report_CHOREO002", func(t *testing.T) {
		t.Parallel()
		ws := parseWorkspace(t, map[string]string{
			"dup.choreo": `
context ledger {
  actor Accountant
  contract ledger.integration.a.v1
  contract ledger.integration.b.v1
  event JournalEntryPosted v1
  command PostJournalEntry { emits JournalEntryPosted }
  actor Accountant { dispatches PostJournalEntry }
  on JournalEntryPosted {
    publishes ledger.integration.a.v1 via "A ACL" when "manual"
    publishes ledger.integration.a.v1 via "A ACL" when "manual"
    publishes ledger.integration.b.v1 via "B ACL"
    publishes ledger.integration.b.v1 via "B ACL"
  }
}
`,
		})
		diags := mustAnalyze(t, ws, lint.Config{})
		count := 0
		for _, d := range diags {
			if d.Code == "CHOREO002" {
				count++
			}
		}
		if count != 2 {
			t.Fatalf("expected 2 CHOREO002 diagnostics (guarded + unguarded), got %d: %+v", count, diags)
		}
	})

	t.Run("duplicate_across_split_on_blocks_reports_CHOREO002", func(t *testing.T) {
		t.Parallel()
		ws := parseWorkspace(t, map[string]string{
			"a.choreo": `
context ledger {
  actor Accountant
  contract ledger.integration.a.v1
  event JournalEntryPosted v1
  command PostJournalEntry { emits JournalEntryPosted }
  actor Accountant { dispatches PostJournalEntry }
  on JournalEntryPosted {
    publishes ledger.integration.a.v1 via "A ACL" when "manual"
  }
}
`,
			"b.choreo": `
context ledger {
  on JournalEntryPosted {
    publishes ledger.integration.a.v1 via "A ACL" when "manual"
  }
}
`,
		})
		diags := mustAnalyze(t, ws, lint.Config{})
		if !hasCode(diags, "CHOREO002") {
			t.Fatalf("expected CHOREO002 for duplicate publish across split on blocks, got %+v", diags)
		}
	})

	t.Run("scenario_step_rule_event_when_diagnostics", func(t *testing.T) {
		t.Parallel()
		ws := parseWorkspace(t, map[string]string{
			"sc.choreo": `
context ledger {
  actor Accountant
  contract ledger.integration.a.v1
  event JournalEntryPosted v1
  command PostJournalEntry { emits JournalEntryPosted }
  actor Accountant { dispatches PostJournalEntry }
  on JournalEntryPosted {
    publishes ledger.integration.a.v1 via "A ACL" when "manual"
  }
}
scenario "dup-guard" {
  step ledger.PostJournalEntry by Accountant {
    ledger.JournalEntryPosted when "manual"
    ledger.JournalEntryPosted when "manual"
  }
}
scenario "unknown-guard" {
  step ledger.PostJournalEntry by Accountant {
    ledger.JournalEntryPosted when "missing"
  }
}
scenario "bad-outcome" {
  step ledger.PostJournalEntry by Accountant {
    ledger.JournalEntryPosted -> rejected
  }
}
`,
		})
		diags := mustAnalyze(t, ws, lint.Config{})
		if !hasCode(diags, "CHOREO002") || !hasCode(diags, "CHOREO003") || !hasCode(diags, "CHOREO004") {
			t.Fatalf("expected CHOREO002, CHOREO003, and CHOREO004 diagnostics, got %+v", diags)
		}
	})
}
