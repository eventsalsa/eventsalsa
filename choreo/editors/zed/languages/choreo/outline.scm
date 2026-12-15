(actor_declaration
  "actor" @context
  name: (identifier) @name) @item

(context_declaration
  "context" @context
  name: (identifier) @name) @item

(aggregate_declaration
  "aggregate" @context
  name: (identifier) @name) @item

(projection_declaration
  "projection" @context
  name: (identifier) @name) @item

(contract_declaration
  "contract" @context
  id: (contract_ref) @name) @item

(event_declaration
  "event" @context
  name: (identifier) @name) @item

(command_declaration
  "command" @context
  name: (identifier) @name) @item

(reaction_declaration
  "on" @context
  event: (identifier) @name) @item

(reactor_declaration
  "reactor" @context
  name: (identifier) @name) @item

(reactor_rule
  "on" @context
  event: (identifier) @name) @item

(policy_declaration
  "policy" @context
  name: (identifier) @name) @item

(policy_contract_rule
  "on" @context
  "contract" @context.extra
  (contract_ref) @name) @item

(scenario_declaration
  "scenario" @context
  name: (string) @name) @item

(flow_declaration
  "flow" @context
  command: (qualified_identifier) @name) @item
