package spec

import (
	"bytes"
	"os"
	"strings"
	"testing"

	"eventsalsa.dev/choreo"
)

func TestParseFile_RequiresExplicitViaACL(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name    string
		src     string
		wantSub string
	}{
		{
			name: "external dispatches missing via",
			src: `context payments {
  command HandleWebhook
  external Stripe {
    dispatches HandleWebhook
  }
}
`,
			wantSub: `external dispatches "HandleWebhook" requires 'via "<ACL Name>"'`,
		},
		{
			name: "external dispatches empty via",
			src: `context payments {
  command HandleWebhook
  external Stripe {
    dispatches HandleWebhook via ""
  }
}
`,
			wantSub: "inbound ACL name must not be empty",
		},
		{
			name: "external dispatches whitespace via",
			src: `context payments {
  command HandleWebhook
  external Stripe {
    dispatches HandleWebhook via "   	"
  }
}
`,
			wantSub: "inbound ACL name must not be empty",
		},
		{
			name: "external dispatches comma list missing via on trailing item",
			src: `context payments {
  command HandleA
  command HandleB
  external Stripe {
    dispatches HandleA via "Stripe A ACL", HandleB
  }
}
`,
			wantSub: `external dispatches "HandleB" requires 'via "<ACL Name>"'`,
		},
		{
			name: "external dispatches comma list both missing via",
			src: `context payments {
  command HandleA
  command HandleB
  external Stripe {
    dispatches HandleA, HandleB
  }
}
`,
			wantSub: `external dispatches "HandleA" requires 'via "<ACL Name>"'`,
		},
		{
			name: "external dispatches comma list whitespace shared via",
			src: `context payments {
  command HandleA
  command HandleB
  external Stripe {
    dispatches HandleA, HandleB via "  "
  }
}
`,
			wantSub: "inbound ACL name must not be empty",
		},
		{
			name: "external dispatches missing string after via",
			src: `context payments {
  command HandleWebhook
  external Stripe {
    dispatches HandleWebhook via
  }
}
`,
			wantSub: "expected string inbound ACL name",
		},
		{
			name: "policy direct calls missing via",
			src: `context payments {
  external BankGateway
  policy PayoutPolicy {
    calls BankGateway
  }
}
`,
			wantSub: `calls "BankGateway" requires 'via "<ACL Name>"'`,
		},
		{
			name: "policy calls missing string after via",
			src: `context payments {
  external Stripe
  policy ChargePolicy {
    calls Stripe via
  }
}
`,
			wantSub: "expected string outbound ACL name",
		},
		{
			name: "policy event rule calls empty via",
			src: `context payments {
  event ChargeRequested v1
  external Stripe
  policy ChargePolicy {
    on ChargeRequested {
      calls Stripe via ""
    }
  }
}
`,
			wantSub: "outbound ACL name must not be empty",
		},
		{
			name: "policy event rule calls whitespace via",
			src: `context payments {
  event ChargeRequested v1
  external Stripe
  policy ChargePolicy {
    on ChargeRequested {
      calls Stripe via "   "
    }
  }
}
`,
			wantSub: "outbound ACL name must not be empty",
		},
		{
			name: "policy contract rule calls missing via",
			src: `context payments {
  contract ordering.integration.order_placed.v1
  external Stripe
  policy ChargePolicy {
    on contract ordering.integration.order_placed.v1 via "OrderPlaced Inbound ACL" {
      calls Stripe
    }
  }
}
`,
			wantSub: `calls "Stripe" requires 'via "<ACL Name>"'`,
		},
		{
			name: "reaction publishes missing via",
			src: `context ordering {
  event OrderPlaced v1
  contract ordering.integration.order_placed.v1
  on OrderPlaced {
    publishes ordering.integration.order_placed.v1
  }
}
`,
			wantSub: `publishes "ordering.integration.order_placed.v1" requires 'via "<ACL Name>"'`,
		},
		{
			name: "reaction publishes missing string after via",
			src: `context ordering {
  event OrderPlaced v1
  contract ordering.integration.order_placed.v1
  on OrderPlaced {
    publishes ordering.integration.order_placed.v1 via
  }
}
`,
			wantSub: "expected string outbound ACL name",
		},
		{
			name: "reaction publishes empty via",
			src: `context ordering {
  event OrderPlaced v1
  contract ordering.integration.order_placed.v1
  on OrderPlaced {
    publishes ordering.integration.order_placed.v1 via ""
  }
}
`,
			wantSub: "outbound ACL name must not be empty",
		},
		{
			name: "reaction publishes whitespace via",
			src: `context ordering {
  event OrderPlaced v1
  contract ordering.integration.order_placed.v1
  on OrderPlaced {
    publishes ordering.integration.order_placed.v1 via " \t "
  }
}
`,
			wantSub: "outbound ACL name must not be empty",
		},
		{
			name: "policy on contract missing via",
			src: `context payments {
  command CollectPayment
  policy CollectionPolicy {
    on contract ordering.integration.order_placed.v1 {
      dispatches CollectPayment
    }
  }
}
`,
			wantSub: `on contract "ordering.integration.order_placed.v1" requires 'via "<ACL Name>"'`,
		},
		{
			name: "policy on contract missing via before when",
			src: `context payments {
  command CollectPayment
  policy CollectionPolicy {
    on contract ordering.integration.order_placed.v1 when "amount > 0" {
      dispatches CollectPayment
    }
  }
}
`,
			wantSub: `on contract "ordering.integration.order_placed.v1" requires 'via "<ACL Name>"'`,
		},
		{
			name: "policy on contract whitespace via",
			src: `context payments {
  command CollectPayment
  policy CollectionPolicy {
    on contract ordering.integration.order_placed.v1 via "   " {
      dispatches CollectPayment
    }
  }
}
`,
			wantSub: "inbound ACL name must not be empty",
		},
		{
			name: "policy on contract missing string after via",
			src: `context payments {
  command CollectPayment
  policy CollectionPolicy {
    on contract ordering.integration.order_placed.v1 via {
      dispatches CollectPayment
    }
  }
}
`,
			wantSub: "expected string inbound ACL name",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			_, diags := ParseFile("test.choreo", []byte(tc.src))
			if len(diags) == 0 {
				t.Fatalf("expected CHOREO001 diagnostic containing %q, got none", tc.wantSub)
			}
			var found bool
			for _, d := range diags {
				if d.Code == "CHOREO001" && d.Severity == SeverityError && strings.Contains(d.Message, tc.wantSub) {
					found = true
					break
				}
			}
			if !found {
				t.Fatalf("expected CHOREO001 containing %q, got %+v", tc.wantSub, diags)
			}
		})
	}
}

func TestParseFile_ExternalDispatchesCommaListSharedVia(t *testing.T) {
	t.Parallel()

	src := `context payments {
  event Disputed v1
  event Refunded v1
  command HandleDispute { emits Disputed }
  command HandleRefund { emits Refunded }
  external Adyen {
    dispatches HandleDispute, HandleRefund via "Adyen Webhook ACL"
  }
}
scenario "adyen" {
  flow payments.HandleDispute from Adyen -> succeeded {
    reaches payments.Disputed
  }
  flow payments.HandleRefund from Adyen -> succeeded {
    reaches payments.Refunded
  }
}
`
	f, diags := ParseFile("adyen.choreo", []byte(src))
	if len(diags) > 0 {
		t.Fatalf("unexpected parse diagnostics: %+v", diags)
	}
	ext := f.Contexts[0].Externals[0]
	if len(ext.Dispatches) != 2 {
		t.Fatalf("expected 2 dispatches, got %d", len(ext.Dispatches))
	}
	for _, d := range ext.Dispatches {
		if d.ViaACL != "Adyen Webhook ACL" {
			t.Fatalf("dispatch %s ViaACL = %q, want %q", d.Command.Name, d.ViaACL, "Adyen Webhook ACL")
		}
	}

	ws := MergeFiles("", f)
	snap, err := CompileSnapshot(ws)
	if err != nil {
		t.Fatalf("CompileSnapshot: %v", err)
	}
	var aclCount int
	for _, n := range snap.Nodes {
		if n.Kind == choreo.KindBoundary && n.BoundaryRole == choreo.BoundaryInboundACL && n.Name == "Adyen Webhook ACL" {
			aclCount++
		}
	}
	if aclCount != 2 {
		t.Fatalf("expected 2 inbound ACL nodes named %q, got %d", "Adyen Webhook ACL", aclCount)
	}
	report, err := Verify(ws, snap, VerifyConfig{})
	if err != nil {
		t.Fatalf("Verify: %v", err)
	}
	if !report.OK {
		t.Fatalf("expected Verify OK, got mismatches: %+v", report.Mismatches)
	}
}

func TestParseFile_ExternalDispatchesMixedCommaList(t *testing.T) {
	t.Parallel()

	t.Run("missing via on middle item", func(t *testing.T) {
		t.Parallel()
		src := `context payments {
  command HandleA
  command HandleB
  command HandleC
  external Stripe {
    dispatches HandleA via "ACL1", HandleB, HandleC via "ACL2"
  }
}
`
		f, diags := ParseFile("middle_missing.choreo", []byte(src))
		if len(diags) != 1 {
			t.Fatalf("expected exactly 1 CHOREO001 diagnostic, got %d: %+v", len(diags), diags)
		}
		if diags[0].Code != "CHOREO001" || diags[0].Severity != SeverityError ||
			!strings.Contains(diags[0].Message, `external dispatches "HandleB" requires 'via "<ACL Name>"'`) {
			t.Fatalf("unexpected diagnostic: %+v", diags[0])
		}
		dispatches := f.Contexts[0].Externals[0].Dispatches
		if len(dispatches) != 3 {
			t.Fatalf("expected 3 dispatches, got %d", len(dispatches))
		}
		if dispatches[0].ViaACL != "ACL1" || dispatches[1].ViaACL != "" || dispatches[2].ViaACL != "ACL2" {
			t.Fatalf("unexpected ViaACL values: [%q, %q, %q]", dispatches[0].ViaACL, dispatches[1].ViaACL, dispatches[2].ViaACL)
		}
	})

	t.Run("shared missing string literal emits single error", func(t *testing.T) {
		t.Parallel()
		src := `context payments {
  command HandleA
  command HandleB
  external Stripe {
    dispatches HandleA, HandleB via
  }
}
`
		_, diags := ParseFile("shared_missing_string.choreo", []byte(src))
		if len(diags) != 1 {
			t.Fatalf("expected exactly 1 CHOREO001 diagnostic, got %d: %+v", len(diags), diags)
		}
		if diags[0].Code != "CHOREO001" || diags[0].Severity != SeverityError ||
			!strings.Contains(diags[0].Message, "expected string inbound ACL name") {
			t.Fatalf("unexpected diagnostic: %+v", diags[0])
		}
	})

	t.Run("blank first item reports error while valid second item parses", func(t *testing.T) {
		t.Parallel()
		src := `context payments {
  command HandleA
  command HandleB
  external Stripe {
    dispatches HandleA via "  ", HandleB via "Valid ACL"
  }
}
`
		f, diags := ParseFile("first_blank.choreo", []byte(src))
		if len(diags) != 1 {
			t.Fatalf("expected exactly 1 CHOREO001 diagnostic, got %d: %+v", len(diags), diags)
		}
		if diags[0].Code != "CHOREO001" || diags[0].Severity != SeverityError ||
			!strings.Contains(diags[0].Message, "inbound ACL name must not be empty") {
			t.Fatalf("unexpected diagnostic: %+v", diags[0])
		}
		dispatches := f.Contexts[0].Externals[0].Dispatches
		if len(dispatches) != 2 {
			t.Fatalf("expected 2 dispatches, got %d", len(dispatches))
		}
		if dispatches[0].ViaACL != "" {
			t.Fatalf("expected blank first item ViaACL to be empty, got %q", dispatches[0].ViaACL)
		}
		if dispatches[1].ViaACL != "Valid ACL" {
			t.Fatalf("second item ViaACL = %q, want %q", dispatches[1].ViaACL, "Valid ACL")
		}
	})
}

func TestFormatSource_ViaACL(t *testing.T) {
	t.Parallel()

	invalidCases := []struct {
		name    string
		src     string
		wantSub string
	}{
		{
			name: "external dispatches missing via",
			src: `context payments {
  command HandleNotification
  external Stripe {
    dispatches HandleNotification
  }
}
`,
			wantSub: `external dispatches "HandleNotification" requires 'via "<ACL Name>"'`,
		},
		{
			name: "policy calls missing via",
			src: `context payments {
  external BankGateway
  policy PayoutPolicy {
    calls BankGateway
  }
}
`,
			wantSub: `calls "BankGateway" requires 'via "<ACL Name>"'`,
		},
		{
			name: "reaction publishes missing via",
			src: `context ordering {
  event OrderPlaced v1
  contract ordering.integration.order_placed.v1
  on OrderPlaced {
    publishes ordering.integration.order_placed.v1
  }
}
`,
			wantSub: `publishes "ordering.integration.order_placed.v1" requires 'via "<ACL Name>"'`,
		},
		{
			name: "policy on contract missing via",
			src: `context payments {
  command CollectPayment
  policy CollectionPolicy {
    on contract ordering.integration.order_placed.v1 {
      dispatches CollectPayment
    }
  }
}
`,
			wantSub: `on contract "ordering.integration.order_placed.v1" requires 'via "<ACL Name>"'`,
		},
	}

	for _, tc := range invalidCases {
		t.Run("rejects "+tc.name, func(t *testing.T) {
			t.Parallel()
			_, err := FormatSource("invalid.choreo", []byte(tc.src))
			if err == nil || !strings.Contains(err.Error(), "CHOREO001") || !strings.Contains(err.Error(), tc.wantSub) {
				t.Fatalf("FormatSource err = %v, want CHOREO001 containing %q", err, tc.wantSub)
			}
		})
	}

	t.Run("valid all four boundaries round-trip idempotently", func(t *testing.T) {
		t.Parallel()
		src := `context payments {
  contract ordering.integration.order_placed.v1
  contract payments.integration.settled.v1
  event PaymentRecorded v1
  command HandleNotification { emits PaymentRecorded }
  command HandleRefund { emits PaymentRecorded }
  command HandleDispute { emits PaymentRecorded }
  command CollectPayment { emits PaymentRecorded }
  external Stripe {
    dispatches HandleNotification via "Stripe Inbound ACL"
    dispatches HandleRefund, HandleDispute via "Stripe Shared ACL"
  }
  external BankGateway
  on PaymentRecorded {
    publishes payments.integration.settled.v1 via "Settled Outbound ACL"
  }
  policy CollectionPolicy {
    calls BankGateway via "Bank Direct ACL"
    on PaymentRecorded {
      calls BankGateway via "Bank Event ACL"
    }
    on contract ordering.integration.order_placed.v1 via "OrderPlaced Inbound ACL" {
      calls BankGateway via "Bank Contract ACL"
      dispatches CollectPayment
    }
  }
}
`
		once, err := FormatSource("valid.choreo", []byte(src))
		if err != nil {
			t.Fatalf("first FormatSource: %v", err)
		}
		twice, err := FormatSource("valid.choreo", once)
		if err != nil {
			t.Fatalf("second FormatSource: %v", err)
		}
		if !bytes.Equal(once, twice) {
			t.Fatalf("FormatSource is not idempotent:\nfirst:\n%s\nsecond:\n%s", once, twice)
		}
		formatted := string(once)
		for _, want := range []string{
			`dispatches HandleNotification via "Stripe Inbound ACL"`,
			`dispatches HandleRefund via "Stripe Shared ACL"`,
			`dispatches HandleDispute via "Stripe Shared ACL"`,
			`publishes payments.integration.settled.v1 via "Settled Outbound ACL"`,
			`calls BankGateway via "Bank Direct ACL"`,
			`calls BankGateway via "Bank Event ACL"`,
			`on contract ordering.integration.order_placed.v1 via "OrderPlaced Inbound ACL"`,
			`calls BankGateway via "Bank Contract ACL"`,
		} {
			if !strings.Contains(formatted, want) {
				t.Fatalf("formatted output missing %q:\n%s", want, formatted)
			}
		}
	})
}

func TestParseFile_ComprehensiveSampleHasNoParseDiagnostics(t *testing.T) {
	t.Parallel()

	const samplePath = "../editors/tree-sitter-choreo/testdata/comprehensive.choreo"
	src, err := os.ReadFile(samplePath)
	if err != nil {
		t.Fatalf("ReadFile(%s): %v", samplePath, err)
	}
	_, diags := ParseFile(samplePath, src)
	if len(diags) != 0 {
		t.Fatalf("expected zero parse diagnostics for %s, got %+v", samplePath, diags)
	}
}

func TestParseFile_ExternalDispatchesCommaListWhitespaceSharedViaSingleError(t *testing.T) {
	t.Parallel()

	src := `context payments {
  command HandleA
  command HandleB
  external Stripe {
    dispatches HandleA, HandleB via "  "
  }
}
`
	_, diags := ParseFile("shared_blank.choreo", []byte(src))
	if len(diags) != 1 {
		t.Fatalf("expected exactly 1 CHOREO001 diagnostic for shared blank via, got %d: %+v", len(diags), diags)
	}
	if diags[0].Code != "CHOREO001" || !strings.Contains(diags[0].Message, "inbound ACL name must not be empty") {
		t.Fatalf("unexpected diagnostic: %+v", diags[0])
	}
}

func TestCompileSnapshot_RejectsEmptyViaACLWithoutFallback(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name    string
		ws      *Workspace
		wantErr string
	}{
		{
			name: "external dispatch blank via",
			ws: MergeFiles("", &File{
				Contexts: []*ContextDecl{{
					Name:     "payments",
					Events:   []*EventDecl{{Context: "payments", Name: "Recorded", Version: 1}},
					Commands: []*CommandDecl{{Context: "payments", Name: "Handle", Emits: []IdentRef{{Name: "Recorded"}}}},
					Externals: []*ExternalDecl{{
						Context:    "payments",
						Name:       "Stripe",
						Dispatches: []ExternalDispatchRule{{Command: IdentRef{Name: "Handle"}, ViaACL: "   "}},
					}},
				}},
				Scenarios: []*ScenarioDecl{{
					FlowKey: "ext",
					Flows: []*ScenarioFlow{{
						Context:  "payments",
						Command:  QualifiedRef{Context: "payments", Name: "Handle"},
						External: IdentRef{Name: "Stripe"},
						Outcome:  choreo.OutcomeSucceeded,
						Reaches:  []QualifiedRef{{Context: "payments", Name: "Recorded"}},
					}},
				}},
			}),
			wantErr: `external "Stripe" dispatching payments.Handle requires explicit via ACL name`,
		},
		{
			name: "policy call empty via",
			ws: MergeFiles("", &File{
				Contexts: []*ContextDecl{{
					Name:      "payments",
					Events:    []*EventDecl{{Context: "payments", Name: "Requested", Version: 1}},
					Commands:  []*CommandDecl{{Context: "payments", Name: "Start", Emits: []IdentRef{{Name: "Requested"}}}},
					Actors:    []*ActorDecl{{Context: "payments", Name: "User", Dispatches: []IdentRef{{Name: "Start"}}}},
					Externals: []*ExternalDecl{{Context: "payments", Name: "Bank"}},
					Policies: []*PolicyDecl{{
						Context: "payments",
						Name:    "PayPolicy",
						EventRules: []PolicyEventRule{{
							Event: IdentRef{Name: "Requested"},
							Calls: []CallRule{{External: IdentRef{Name: "Bank"}, ViaACL: ""}},
						}},
					}},
				}},
				Scenarios: []*ScenarioDecl{{
					FlowKey: "call",
					Flows: []*ScenarioFlow{{
						Context: "payments",
						Command: QualifiedRef{Context: "payments", Name: "Start"},
						Actor:   IdentRef{Name: "User"},
						Outcome: choreo.OutcomeSucceeded,
						Calls:   []IdentRef{{Name: "Bank"}},
					}},
				}},
			}),
			wantErr: `call to external "Bank" from policy payments.PayPolicy requires explicit via ACL name`,
		},
		{
			name: "reaction publish empty via",
			ws: MergeFiles("", &File{
				Contexts: []*ContextDecl{{
					Name:      "ordering",
					Contracts: []*ContractDecl{{Context: "ordering", ID: "ordering.integration.placed.v1"}},
					Events:    []*EventDecl{{Context: "ordering", Name: "Placed", Version: 1}},
					Commands:  []*CommandDecl{{Context: "ordering", Name: "Place", Emits: []IdentRef{{Name: "Placed"}}}},
					Actors:    []*ActorDecl{{Context: "ordering", Name: "User", Dispatches: []IdentRef{{Name: "Place"}}}},
					Reactions: []*ReactionDecl{{
						Context:   "ordering",
						Event:     IdentRef{Name: "Placed"},
						Publishes: []PublishRule{{Contract: ContractRef{ID: "ordering.integration.placed.v1"}, ViaACL: " "}},
					}},
				}},
				Scenarios: []*ScenarioDecl{{
					FlowKey: "pub",
					Flows: []*ScenarioFlow{{
						Context:   "ordering",
						Command:   QualifiedRef{Context: "ordering", Name: "Place"},
						Actor:     IdentRef{Name: "User"},
						Outcome:   choreo.OutcomeSucceeded,
						Publishes: []ContractRef{{ID: "ordering.integration.placed.v1"}},
					}},
				}},
			}),
			wantErr: `publish of contract "ordering.integration.placed.v1" from event ordering.Placed requires explicit via ACL name`,
		},
		{
			name: "policy contract subscription empty via",
			ws: MergeFiles("", &File{
				Contexts: []*ContextDecl{{
					Name:      "ordering",
					Contracts: []*ContractDecl{{Context: "ordering", ID: "ordering.integration.placed.v1"}},
					Events:    []*EventDecl{{Context: "ordering", Name: "Placed", Version: 1}, {Context: "ordering", Name: "Done", Version: 1}},
					Commands: []*CommandDecl{
						{Context: "ordering", Name: "Place", Emits: []IdentRef{{Name: "Placed"}}},
						{Context: "ordering", Name: "Finish", Emits: []IdentRef{{Name: "Done"}}},
					},
					Actors: []*ActorDecl{{Context: "ordering", Name: "User", Dispatches: []IdentRef{{Name: "Place"}}}},
					Reactions: []*ReactionDecl{{
						Context:   "ordering",
						Event:     IdentRef{Name: "Placed"},
						Publishes: []PublishRule{{Contract: ContractRef{ID: "ordering.integration.placed.v1"}, ViaACL: "Placed Outbound ACL"}},
					}},
					Policies: []*PolicyDecl{{
						Context: "ordering",
						Name:    "FollowUp",
						ContractRules: []PolicyContractRule{{
							Contract:   ContractRef{ID: "ordering.integration.placed.v1"},
							ViaACL:     "\t",
							Dispatches: []IdentRef{{Name: "Finish"}},
						}},
					}},
				}},
				Scenarios: []*ScenarioDecl{{
					FlowKey: "sub",
					Flows: []*ScenarioFlow{{
						Context: "ordering",
						Command: QualifiedRef{Context: "ordering", Name: "Place"},
						Actor:   IdentRef{Name: "User"},
						Outcome: choreo.OutcomeSucceeded,
						Reaches: []QualifiedRef{{Context: "ordering", Name: "Done"}},
					}},
				}},
			}),
			wantErr: `subscription to contract "ordering.integration.placed.v1" in policy ordering.FollowUp requires explicit via ACL name`,
		},
		{
			name: "policy direct call via triggers empty via",
			ws: MergeFiles("", &File{
				Contexts: []*ContextDecl{{
					Name:      "payments",
					Events:    []*EventDecl{{Context: "payments", Name: "Requested", Version: 1}},
					Commands:  []*CommandDecl{{Context: "payments", Name: "Start", Emits: []IdentRef{{Name: "Requested"}}}},
					Actors:    []*ActorDecl{{Context: "payments", Name: "User", Dispatches: []IdentRef{{Name: "Start"}}}},
					Externals: []*ExternalDecl{{Context: "payments", Name: "Bank"}},
					Reactions: []*ReactionDecl{{
						Context:  "payments",
						Event:    IdentRef{Name: "Requested"},
						Triggers: []IdentRef{{Name: "PayPolicy"}},
					}},
					Policies: []*PolicyDecl{{
						Context: "payments",
						Name:    "PayPolicy",
						Calls:   []CallRule{{External: IdentRef{Name: "Bank"}, ViaACL: ""}},
					}},
				}},
				Scenarios: []*ScenarioDecl{{
					FlowKey: "triggered-call",
					Flows: []*ScenarioFlow{{
						Context: "payments",
						Command: QualifiedRef{Context: "payments", Name: "Start"},
						Actor:   IdentRef{Name: "User"},
						Outcome: choreo.OutcomeSucceeded,
						Calls:   []IdentRef{{Name: "Bank"}},
					}},
				}},
			}),
			wantErr: `call to external "Bank" from policy payments.PayPolicy requires explicit via ACL name`,
		},
		{
			name: "policy contract rule call empty via",
			ws: MergeFiles("", &File{
				Contexts: []*ContextDecl{{
					Name:      "ordering",
					Contracts: []*ContractDecl{{Context: "ordering", ID: "ordering.integration.placed.v1"}},
					Events:    []*EventDecl{{Context: "ordering", Name: "Placed", Version: 1}},
					Commands:  []*CommandDecl{{Context: "ordering", Name: "Place", Emits: []IdentRef{{Name: "Placed"}}}},
					Actors:    []*ActorDecl{{Context: "ordering", Name: "User", Dispatches: []IdentRef{{Name: "Place"}}}},
					Externals: []*ExternalDecl{{Context: "ordering", Name: "Bank"}},
					Reactions: []*ReactionDecl{{
						Context:   "ordering",
						Event:     IdentRef{Name: "Placed"},
						Publishes: []PublishRule{{Contract: ContractRef{ID: "ordering.integration.placed.v1"}, ViaACL: "Placed Outbound ACL"}},
					}},
					Policies: []*PolicyDecl{{
						Context: "ordering",
						Name:    "ContractCaller",
						ContractRules: []PolicyContractRule{{
							Contract: ContractRef{ID: "ordering.integration.placed.v1"},
							ViaACL:   "Placed Inbound ACL",
							Calls:    []CallRule{{External: IdentRef{Name: "Bank"}, ViaACL: "  "}},
						}},
					}},
				}},
				Scenarios: []*ScenarioDecl{{
					FlowKey: "contract-call",
					Flows: []*ScenarioFlow{{
						Context: "ordering",
						Command: QualifiedRef{Context: "ordering", Name: "Place"},
						Actor:   IdentRef{Name: "User"},
						Outcome: choreo.OutcomeSucceeded,
						Calls:   []IdentRef{{Name: "Bank"}},
					}},
				}},
			}),
			wantErr: `call to external "Bank" from policy ordering.ContractCaller requires explicit via ACL name`,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			_, err := CompileSnapshot(tc.ws)
			if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
				t.Fatalf("CompileSnapshot err = %v, want substring %q", err, tc.wantErr)
			}
		})
	}
}

func TestCompilePreviewSnapshot_RejectsEmptyViaACLUncoveredExternal(t *testing.T) {
	t.Parallel()

	ws := MergeFiles("", &File{
		Contexts: []*ContextDecl{{
			Name:     "payments",
			Events:   []*EventDecl{{Context: "payments", Name: "Recorded", Version: 1}},
			Commands: []*CommandDecl{{Context: "payments", Name: "Handle", Emits: []IdentRef{{Name: "Recorded"}}}},
			Externals: []*ExternalDecl{{
				Context:    "payments",
				Name:       "Stripe",
				Dispatches: []ExternalDispatchRule{{Command: IdentRef{Name: "Handle"}, ViaACL: "  "}},
			}},
		}},
	})

	_, err := CompilePreviewSnapshot(ws)
	wantErr := `external "Stripe" dispatching payments.Handle requires explicit via ACL name`
	if err == nil || !strings.Contains(err.Error(), wantErr) {
		t.Fatalf("CompilePreviewSnapshot err = %v, want substring %q", err, wantErr)
	}
}
