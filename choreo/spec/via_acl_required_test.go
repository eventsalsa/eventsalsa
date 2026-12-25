package spec

import (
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

	snap, err := CompileSnapshot(MergeFiles("", f))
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
