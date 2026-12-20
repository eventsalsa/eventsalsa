export interface TourStepMeta {
	id: string;
	num: number;
	label: string;
	shortLabel: string;
	icon: string;
	title: string;
	subtitle: string;
}

export const TOUR_STEPS: TourStepMeta[] = [
	{
		id: 'init',
		num: 1,
		label: 'Init',
		shortLabel: 'Init',
		icon: 'terminal',
		title: 'Bootstrap the AI software factory',
		subtitle:
			'Install AGENTS.md rules, 10 baseline DDD/CQRS skills, and only the stack add-ons your repo needs.',
	},
	{
		id: 'prompt',
		num: 2,
		label: 'Prompt',
		shortLabel: 'Prompt',
		icon: 'chat',
		title: 'Tell the agent what to build—in plain domain language',
		subtitle:
			'Describe business outcomes and invariants; your agent activates the right eventsalsa skills automatically.',
	},
	{
		id: 'spec',
		num: 3,
		label: 'Spec',
		shortLabel: 'Spec',
		icon: 'dashboard_customize',
		title: 'Compose and lock the living spec together',
		subtitle:
			'Turn Event Storming stickies into linted .choreo contracts, numbered domain.md rules, and optional infra.md overrides.',
	},
	{
		id: 'workflow',
		num: 4,
		label: 'Workflow',
		shortLabel: 'Workflow',
		icon: 'account_tree',
		title: 'Launch the gated 3-stage spec workflow',
		subtitle:
			'Separate Spec Architect, Builder, and Clean-Room Oracle roles so ambiguity never leaks into production code.',
	},
	{
		id: 'loop',
		num: 5,
		label: 'Dual Loop',
		shortLabel: 'Loop',
		icon: 'sync',
		title: 'One spec drives both development and verification',
		subtitle:
			'Trace real integration tests with choreo/trace and verify live output directly back against the locked .choreo spec.',
	},
	{
		id: 'pr-diff',
		num: 6,
		label: 'PR Diff',
		shortLabel: 'PR Diff',
		icon: 'difference',
		title: 'Review pull requests by behavior, not just line diffs',
		subtitle:
			'Use the pr-workflows add-on to attach visual choreography diffs, Markdown summaries, and contract checks to every PR.',
	},
];

export const BASELINE_SKILLS = [
	{ name: 'eventsalsa-boundaries', role: '.go-arch-lint.yml boundaries & file cohesion' },
	{ name: 'eventsalsa-choreo', role: '.choreo grammar, specs/ layout & lint/verify CLI' },
	{ name: 'eventsalsa-choreo-trace', role: 'Test-only choreo/trace & CHOREO_TRACE_OUT wiring' },
	{ name: 'eventsalsa-cqrs', role: 'Write/read bus split, middleware & ACL contracts' },
	{ name: 'eventsalsa-encryption', role: 'Crypto-shredding, envelope encryption & blind indexes' },
	{ name: 'eventsalsa-event-sourcing', role: 'store, eventmap-gen, snapshot, consumer & tests' },
	{ name: 'eventsalsa-oracle', role: 'Clean-room verification & traceability audits' },
	{ name: 'eventsalsa-spec-workflow', role: 'Architect -> Builder -> Oracle gated pipeline' },
	{ name: 'eventsalsa-state-based', role: 'State-Based PostgreSQL CQRS with OCC' },
	{ name: 'eventsalsa-tactical', role: 'Decider[S, E], sentinels & spectest rules' },
] as const;

export interface InitAddonOption {
	id: string;
	label: string;
	skill: string;
	inRecommended?: boolean;
	summary: string;
}

export const INIT_ADDONS: InitAddonOption[] = [
	{
		id: 'storming',
		label: 'storming',
		skill: 'eventsalsa-storming',
		summary: 'Guided Event Storming workshop into .choreo & domain.md',
	},
	{
		id: 'pr-workflows',
		label: 'pr-workflows',
		skill: 'eventsalsa-pr-workflows',
		summary: 'Choreography diffs & graph screenshots in PRs',
	},
	{
		id: 'github-ci',
		label: 'github-ci',
		skill: 'eventsalsa-github-ci',
		inRecommended: true,
		summary: 'GitHub Actions lint, race tests & event gates',
	},
	{
		id: 'proto-buf',
		label: 'proto-buf',
		skill: 'eventsalsa-proto-buf',
		inRecommended: true,
		summary: 'Protobuf public contracts & HTTP/protojson',
	},
	{
		id: 'watermill',
		label: 'watermill',
		skill: 'eventsalsa-watermill',
		inRecommended: true,
		summary: 'Cross-context contracts, relays & SQL outboxes',
	},
	{
		id: 'openapi-ogen',
		label: 'openapi-ogen',
		skill: 'eventsalsa-openapi-ogen',
		summary: 'Contract-first REST handlers via ogen',
	},
	{
		id: 'fx',
		label: 'fx',
		skill: 'eventsalsa-fx',
		summary: 'Uber fx composition root modules',
	},
	{
		id: 'monorepo',
		label: 'monorepo',
		skill: 'eventsalsa-monorepo',
		summary: 'Monolith-first monorepo layout & releases',
	},
];

export interface PromptScenario {
	id: 'storming' | 'feature' | 'change';
	tabLabel: string;
	icon: string;
	badge: string;
	userPrompt: string;
	agentSkills: string[];
	agentSteps: Array<{
		phase: string;
		detail: string;
		artifact?: string;
	}>;
	note: string;
	stickies: Array<'actor' | 'command' | 'event' | 'policy' | 'projection' | 'contract'>;
}

export const PROMPT_SCENARIOS: PromptScenario[] = [
	{
		id: 'storming',
		tabLabel: 'Event Storming',
		icon: 'sticky_note_2',
		badge: 'storming add-on',
		userPrompt:
			'Run an Event Storming session in tutor mode for order placement and payment collection. Keep it narrow-scope: customers create an order, add items, and place it; payments capture or decline; confirmed orders request fulfillment.',
		agentSkills: ['eventsalsa-storming', 'eventsalsa-choreo'],
		agentSteps: [
			{
				phase: 'Discover domain facts',
				detail: 'Asks short jargon-free questions about events, actors, commands, and refusals—never pasting .choreo DSL into chat.',
			},
			{
				phase: 'Enforce choreography laws',
				detail: 'Keeps one command per aggregate and routes payment callbacks through policies and ACL contracts.',
			},
			{
				phase: 'Write session artifacts',
				detail: 'Saves drafts inside event_storming/2026-12-20-order-placement/ and offers a visual map render.',
				artifact: 'event_storming/2026-12-20-order-placement/',
			},
		],
		note: 'No DSL needed in your prompt: talk in business events, actors, and rules. The agent writes valid .choreo strictly into files and offers rendered sticky-note maps for review.',
		stickies: ['actor', 'command', 'event', 'policy', 'projection', 'contract'],
	},
	{
		id: 'feature',
		tabLabel: 'Spec-first feature',
		icon: 'rocket_launch',
		badge: 'Baseline skill',
		userPrompt:
			'Use eventsalsa-spec-workflow to build ordering and payments from specs/. Lock Gate 1 (.choreo, domain.md, and zero Open Decisions) and show me the choreography map before writing any Go code.',
		agentSkills: ['eventsalsa-spec-workflow', 'eventsalsa-tactical', 'eventsalsa-oracle'],
		agentSteps: [
			{
				phase: 'Gate 1 — Lock spec first',
				detail: 'Formats and strictly lints .choreo specs, writes present-tense numbered rules in domain.md, and runs eventsalsa check-specs.',
				artifact: 'specs/ordering/domain.md',
			},
			{
				phase: 'Pause for architect approval',
				detail: 'Presents the behavioral model and any non-default infra.md choices before touching go.mod, SQL, or handlers.',
			},
			{
				phase: 'Hand off to Builder & Oracle',
				detail: 'Builds pure Decider[S, E] + spectest, wires infra and integration traces, then verifies in a clean-room Oracle pass.',
				artifact: 'choreo verify + Oracle PASS',
			},
		],
		note: 'Explicitly naming Gate 1 ensures the agent separates specification from implementation instead of jumping straight into single-pass code generation.',
		stickies: ['actor', 'command', 'event', 'policy', 'projection', 'contract'],
	},
	{
		id: 'change',
		tabLabel: 'Change existing flow',
		icon: 'edit_note',
		badge: 'Evolution',
		userPrompt:
			'Update the ordering flow so SupportAgent can also place orders on behalf of customers, and request fulfillment after OrderConfirmed. Follow eventsalsa-spec-workflow and include a choreography PR diff via pr-workflows.',
		agentSkills: ['eventsalsa-spec-workflow', 'eventsalsa-choreo', 'eventsalsa-pr-workflows'],
		agentSteps: [
			{
				phase: 'Inspect spec-level delta',
				detail: 'Updates actors.choreo, ordering.choreo, and scenarios/fulfillment.choreo first; runs choreo diff against main specs.',
				artifact: 'choreo diff -base main -head HEAD',
			},
			{
				phase: 'Propagate safely',
				detail: 'Updates pure domain rules, spectest assertions, auth edge handling, and integration tests without mutating frozen v1 events.',
				artifact: 'eventsalsa check-events -against main',
			},
			{
				phase: 'Attach PR visual diff',
				detail: 'Exports CHOREO_TRACE_OUT across base and head, generates choreography-diff.md & .html, and embeds the Touched Only preview.',
				artifact: '### Choreography Diff',
			},
		],
		note: 'Treating every feature request as a spec transition makes blast radius visible before editing Go packages—and keeps PR review focused on touched flows.',
		stickies: ['actor', 'command', 'event', 'policy', 'projection', 'contract'],
	},
];

export interface SpecFileTab {
	id: 'actors' | 'ordering' | 'payments' | 'scenario' | 'domain' | 'infra';
	filename: string;
	shortLabel: string;
	role: string;
	code: string;
	note: string;
}

export const SPEC_FILE_TABS: SpecFileTab[] = [
	{
		id: 'actors',
		filename: 'specs/actors.choreo',
		shortLabel: 'actors.choreo',
		role: 'Shared roles',
		code: `// External Event Storming actors initiating public commands.
actor Customer
actor SupportAgent`,
		note: 'Strict check-specs (SPEC005) keeps top-level actor and external declarations in specs/actors.choreo so bounded contexts share one vocabulary.',
	},
	{
		id: 'ordering',
		filename: 'specs/ordering/ordering.choreo',
		shortLabel: 'ordering.choreo',
		role: 'Bounded context',
		code: `context ordering {
  aggregate Order {
    snapshot every 3
  }

  projection order_summaries {
    on OrderCreated, OrderItemAdded, OrderPlaced,
       OrderConfirmed, OrderCanceled, FulfillmentRequested
  }

  contract ordering.integration.order_placed.v1
  contract ordering.integration.fulfillment_requested.v1

  event OrderPlaced v1 frozen { aggregate Order }
  event OrderConfirmed v1 frozen { aggregate Order }
  event FulfillmentRequested v1 frozen { aggregate Order }

  command PlaceOrder public by Customer, SupportAgent {
    aggregate Order
    rejects "empty order", "already placed"
    emits OrderPlaced
  }

  command RequestFulfillment {
    aggregate Order
    rejects "not confirmed", "already fulfillment requested"
    emits FulfillmentRequested
  }

  on OrderPlaced {
    publishes ordering.integration.order_placed.v1
      via "OrderPlaced Outbound ACL"
  }

  on FulfillmentRequested {
    publishes ordering.integration.fulfillment_requested.v1
      via "FulfillmentRequested Outbound ACL"
  }

  policy PaymentPolicy {
    on contract payments.integration.payment_captured.v1
      via "PaymentCaptured Inbound ACL" {
      dispatches ConfirmOrder
    }
  }

  policy FulfillmentPolicy {
    on OrderConfirmed {
      dispatches RequestFulfillment
    }
  }
}`,
		note: 'Notice what is intentionally omitted: no runtime boolean guards, no nested struct graphs, and no HTTP routes or SQL DDL. Go, Protobuf, and SQL own concrete implementation.',
	},
	{
		id: 'payments',
		filename: 'specs/payments/payments.choreo',
		shortLabel: 'payments.choreo',
		role: 'Collaborating BC',
		code: `context payments {
  aggregate Payment

  contract payments.integration.payment_captured.v1
  contract payments.integration.payment_declined.v1

  event PaymentCaptured v1 frozen { aggregate Payment }
  event PaymentDeclined v1 frozen { aggregate Payment }

  command CollectPayment {
    aggregate Payment
    rejects "already processed", "empty customer id", "invalid amount"
    emits PaymentCaptured, PaymentDeclined
  }

  on PaymentCaptured {
    publishes payments.integration.payment_captured.v1
      via "PaymentCaptured Outbound ACL"
  }

  policy CollectionPolicy {
    on contract ordering.integration.order_placed.v1
      via "OrderPlaced Inbound ACL" {
      dispatches CollectPayment
    }
  }
}`,
		note: 'Cross-context choreography never imports another context directly: ordering and payments communicate strictly through versioned integration contracts and ACL boundaries.',
	},
	{
		id: 'scenario',
		filename: 'specs/ordering/scenarios/fulfillment.choreo',
		shortLabel: 'fulfillment.choreo',
		role: 'Scenario contract',
		code: `scenario "happy-order" {
  flow ordering.CreateOrder by Customer -> succeeded {
    reaches ordering.OrderCreated
  }
  flow ordering.AddOrderItem by Customer -> succeeded {
    reaches ordering.OrderItemAdded
  }
  flow ordering.PlaceOrder by Customer -> succeeded {
    reaches ordering.OrderPlaced,
            payments.PaymentCaptured,
            ordering.OrderConfirmed,
            ordering.FulfillmentRequested
    publishes ordering.integration.fulfillment_requested.v1
  }
}

scenario "agent-assisted-order" {
  // ... CreateOrder & AddOrderItem by Customer ...
  flow ordering.PlaceOrder by SupportAgent -> succeeded {
    reaches ordering.OrderPlaced,
            payments.PaymentCaptured,
            ordering.OrderConfirmed,
            ordering.FulfillmentRequested
    publishes ordering.integration.fulfillment_requested.v1
  }
}`,
		note: 'Every declared scenario slug maps 1:1 to choreo.WithFlowKey(ctx, "<slug>") inside integration tests so choreo verify proves live conformance.',
	},
	{
		id: 'domain',
		filename: 'specs/ordering/domain.md',
		shortLabel: 'domain.md',
		role: 'Business rules',
		code: `# Ordering Domain

## Ubiquitous Language
- **Order:** Customer purchase lifecycle from draft to fulfillment request.
- **Placed Order:** Immutable line-item total submitted for payment capture.

## Business Rules
1. PlaceOrder rejects when status is not Draft (ErrNotCreated / ErrAlreadyPlaced / ErrAlreadyConfirmed / ErrAlreadyCanceled).
2. PlaceOrder rejects when item count <= 0 or total cents <= 0 (ErrEmptyOrder).
3. Only Customer or SupportAgent roles may invoke PlaceOrder.
4. RequestFulfillment runs only after OrderConfirmed is emitted.

## Read Consumers & SLAs
- **order_summaries:** Inline same-transaction projection reflecting every Order event immediately on commit.`,
		note: 'Plain Markdown numbered rules map 1:1 to pure Go spectest unit assertions. check-specs (SPEC002) blocks any unresolved "Open Decisions" heading before Gate 1 locks.',
	},
	{
		id: 'infra',
		filename: 'specs/infra.md',
		shortLabel: 'infra.md (optional)',
		role: 'Runtime overrides',
		code: `# Runtime Infrastructure Overrides (optional)

Only add this file when overriding stack defaults.

- **ordering:** Event-Sourced (eventsalsa.dev/store, snapshot every 3 events).
- **payments:** Event-Sourced (eventsalsa.dev/store).
- **Cross-context bus:** Watermill router propagating TraceState in test runs.
- **Connection budget:** PgBouncer transaction mode uses LeaderStrategyLease + DispatcherStrategyPoll.`,
		note: 'Strictly optional: keep business rules out of infra.md and keep SQL/pool/broker overrides out of domain.md and .choreo.',
	},
];

export interface WorkflowLifecycle {
	id: 'greenfield' | 'change' | 'elimination';
	label: string;
	tagline: string;
	stage1Focus: string;
	stage2Focus: string;
	stage3Focus: string;
	gate1Cmd: string;
	gate2Cmd: string;
	gate3Cmd: string;
}

export const WORKFLOW_LIFECYCLES: WorkflowLifecycle[] = [
	{
		id: 'greenfield',
		label: 'Greenfield',
		tagline: 'Model bounded contexts, actors, and core scenarios before initializing code or schemas.',
		stage1Focus: 'Create actors.choreo, <ctx>/<ctx>.choreo, scenarios/*.choreo, and numbered domain.md rules.',
		stage2Focus: 'Build pure Decider[S, E] + spectest, public contracts, infra adapters, //go:generate codecs, and integration tests.',
		stage3Focus: 'Run blind acceptance probes from public entrypoints plus 1:1 domain.md -> spectest traceability.',
		gate1Cmd: 'choreo fmt -w ./specs && choreo lint -strict ./specs && eventsalsa check-specs -dir .',
		gate2Cmd: 'go-arch-lint check && eventsalsa check-events -dir . && go test -race -count=1 ./...',
		gate3Cmd: 'choreo verify -spec ./specs -trace ./artifacts/choreography-trace.json',
	},
	{
		id: 'change',
		label: 'Change / Evolution',
		tagline: 'Treat the prompt as a spec delta first, inspect blast radius, and keep committed v1 events immutable.',
		stage1Focus: 'Update specs first and run choreo diff against main specs to see touched contexts and version bumps (v1 -> v2).',
		stage2Focus: 'Propagate locked changes into Decider, v(N+1) events + upcasters, adapters, and tagged integration tests.',
		stage3Focus: 'Verify conformance, semantic fidelity, and PR choreography diff against the baseline trace.',
		gate1Cmd: 'choreo lint -strict -base main-specs ./specs && choreo diff -base main-specs -head ./specs',
		gate2Cmd: 'eventsalsa check-events -dir . -against main && go-arch-lint check && go test -race -count=1 ./...',
		gate3Cmd: 'choreo verify -spec ./specs -trace ./head.json && choreo check -diff ./diff.json',
	},
	{
		id: 'elimination',
		label: 'Elimination',
		tagline: 'Retire commands, policies, or contracts deliberately while respecting immutable event history.',
		stage1Focus: 'Remove retired flows in .choreo, prune stale rules from domain.md, and review removed contracts in choreo diff.',
		stage2Focus: 'Delete dead handlers, routes, and adapters while preserving historical event structs for replay.',
		stage3Focus: 'Confirm zero stale domain.md rules and approve intentional removals against choreo check policy.',
		gate1Cmd: 'choreo diff -base main-specs -head ./specs',
		gate2Cmd: 'eventsalsa check-events -dir . -against main && go test -race -count=1 ./...',
		gate3Cmd: 'choreo verify -spec ./specs -trace ./head.json && choreo check -diff ./diff.json',
	},
];

export interface DualLoopNodeInfo {
	id: string;
	title: string;
	badge: string;
	track: 'Anchor' | 'Development' | 'Integration Tests' | 'Verification';
	summary: string;
	command?: string;
}

export const DUAL_LOOP_NODES: Record<string, DualLoopNodeInfo> = {
	spec: {
		id: 'spec',
		title: 'Locked specs/ Bundle',
		badge: 'Source of truth',
		track: 'Anchor',
		summary:
			'Validated .choreo specs, living domain.md numbered rules, and optional infra.md overrides frozen at Gate 1. Never generates Go code—it anchors both design and verification.',
		command: 'choreo lint -strict ./specs && eventsalsa check-specs -dir .',
	},
	domain: {
		id: 'domain',
		title: 'Pure Domain & Contracts',
		badge: 'Builder output',
		track: 'Development',
		summary:
			'Pure Go stdlib Decider[S, E], exported sentinel errors, versioned events/vN structs, and immutable */public contracts isolated from SQL and brokers.',
		command: 'go test -race -count=1 ./internal/ordering/domain/...',
	},
	spectest: {
		id: 'spectest',
		title: 'spectest (1:1 Rules)',
		badge: 'Unit proofs',
		track: 'Development',
		summary:
			'Zero-dependency Given / When / Then harness testing every numbered rule in domain.md in microseconds without databases.',
	},
	gates: {
		id: 'gates',
		title: 'Static Architecture & Event Gates',
		badge: 'Gate 2',
		track: 'Development',
		summary:
			'go-arch-lint enforces bounded-context isolation while eventsalsa check-events (EVENT001-EVENT006) checks wire immutability, .choreo parity, and @encrypt codecs.',
		command: 'go-arch-lint check && eventsalsa check-events -dir . -against main',
	},
	tests: {
		id: 'tests',
		title: 'Integration Suite + choreo/trace',
		badge: 'Test-only wiring',
		track: 'Integration Tests',
		summary:
			'Real PostgreSQL (testcontainers-go), HTTP, and Watermill runs tagged with choreo.WithFlowKey(ctx, "happy-order"). Tracing wrappers stay strictly inside *_test.go.',
		command: 'CHOREO_TRACE_OUT="$PWD/artifacts/choreography-trace.json" go test -p 1 -race -tags=integration ./integration_test',
	},
	trace: {
		id: 'trace',
		title: 'choreography-trace.json',
		badge: 'Live test output',
		track: 'Integration Tests',
		summary:
			'choreo.Canonicalize strips ephemeral UUIDs and timestamps into a deterministic graph snapshot of every command, event, policy, ACL, contract, and projection actually executed.',
	},
	verify: {
		id: 'verify',
		title: 'choreo verify (spec.Verify)',
		badge: 'Conformance oracle',
		track: 'Verification',
		summary:
			'Compares expected .choreo flows against the actual integration test trace node by node. Also embedded in fast unit tests via spec_conformance_test.go.',
		command: 'choreo verify -spec ./specs -trace ./artifacts/choreography-trace.json',
	},
};

export const PR_DIFF_MARKDOWN = `## Choreography Diff Summary

**Comparison:** \`main\` -> \`feat/fulfillment\`

- **Nodes:** +6 added / -0 removed / ~1 changed / 23 unchanged
- **Edges:** +6 added / -0 removed
- **Contracts:** 2 changed (0 removed)
- **Touched flows:** 1 of 3

### Contract & Node Changes

- **Changed** \`ordering\` command \`PlaceOrder\`: \`actors\`: \`Customer\` -> \`Customer, SupportAgent\`
- **Added** \`ordering\` policy \`FulfillmentPolicy\`
- **Added** \`ordering\` command \`RequestFulfillment\`
- **Added** \`ordering\` event \`FulfillmentRequested\`
- **Added** \`ordering\` boundary \`FulfillmentRequested Outbound ACL\` (\`ordering.integration.fulfillment_requested.v1\`)
- **Added** \`ordering\` boundary \`FulfillmentRequested v1\` (\`ordering.integration.fulfillment_requested.v1\`)`;

export const PR_SPEC_DIFF_LINES: Array<{ kind: 'ctx' | 'add' | 'del' | 'meta'; text: string }> = [
	{ kind: 'meta', text: 'diff --git a/specs/actors.choreo b/specs/actors.choreo' },
	{ kind: 'ctx', text: ' actor Customer' },
	{ kind: 'add', text: '+actor SupportAgent' },
	{ kind: 'meta', text: 'diff --git a/specs/ordering/ordering.choreo b/specs/ordering/ordering.choreo' },
	{ kind: 'ctx', text: '   contract ordering.integration.order_canceled.v1' },
	{ kind: 'add', text: '+  contract ordering.integration.fulfillment_requested.v1' },
	{ kind: 'ctx', text: '   event OrderConfirmed v1 frozen { aggregate Order }' },
	{ kind: 'add', text: '+  event FulfillmentRequested v1 frozen { aggregate Order }' },
	{ kind: 'del', text: '-  command PlaceOrder public by Customer {' },
	{ kind: 'add', text: '+  command PlaceOrder public by Customer, SupportAgent {' },
	{ kind: 'ctx', text: '     aggregate Order' },
	{ kind: 'ctx', text: '     emits OrderPlaced' },
	{ kind: 'ctx', text: '   }' },
	{ kind: 'add', text: '+  command RequestFulfillment {' },
	{ kind: 'add', text: '+    aggregate Order' },
	{ kind: 'add', text: '+    rejects "not confirmed", "already fulfillment requested"' },
	{ kind: 'add', text: '+    emits FulfillmentRequested' },
	{ kind: 'add', text: '+  }' },
	{ kind: 'add', text: '+  on FulfillmentRequested {' },
	{ kind: 'add', text: '+    publishes ordering.integration.fulfillment_requested.v1' },
	{ kind: 'add', text: '+      via "FulfillmentRequested Outbound ACL"' },
	{ kind: 'add', text: '+  }' },
	{ kind: 'add', text: '+  policy FulfillmentPolicy {' },
	{ kind: 'add', text: '+    on OrderConfirmed { dispatches RequestFulfillment }' },
	{ kind: 'add', text: '+  }' },
];
