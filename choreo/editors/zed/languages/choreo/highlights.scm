(comment) @comment
(string) @string
(integer) @number
(version) @number
(outcome) @constant.builtin
(attribute "@" @punctuation.special ["optional" "nullable" "encrypt"] @attribute)
(attribute lifecycle: ["erasable" "rotatable"] @constant.builtin)
(attribute by: (identifier) @property)

[
  "actor"
  "external"
  "context"
  "aggregate"
  "projection"
  "contract"
  "event"
  "command"
  "on"
  "policy"
  "scenario"
  "flow"
  "fields"
  "by"
  "from"
  "frozen"
  "deprecated"
  "upcasts"
  "snapshot"
  "every"
  "partition"
  "table"
  "delivery"
  "inline"
  "async"
  "operation"
  "name"
  "rejects"
  "emits"
  "projects"
  "publishes"
  "calls"
  "triggers"
  "dispatches"
  "via"
  "when"
  "reaches"
] @keyword

[
  "->"
  ":"
  "?"
] @operator

[
  "("
  ")"
  "{"
  "}"
  "["
  "]"
  "<"
  ">"
] @punctuation.bracket

[
  ","
  "."
] @punctuation.delimiter

(actor_declaration name: (identifier) @type)
(actor_dispatch_rule (identifier) @function)
(external_declaration name: (identifier) @type)
(external_dispatch_target command: (identifier) @function)
(context_declaration name: (identifier) @namespace)
(aggregate_declaration name: (identifier) @type)
(projection_declaration name: (identifier) @type)
(contract_declaration id: (contract_ref) @type)
(event_declaration name: (identifier) @type)
(command_declaration name: (identifier) @function)
(policy_declaration name: (identifier) @type)
(policy_call_rule external: (identifier) @type)
(reaction_declaration event: (identifier) @type)
(field_declaration name: (identifier) @property)
(field_declaration type: (identifier) @type.builtin)
(slice_type (identifier) @type.builtin)
(generic_type wrapper: ["list" "array" "optional"] @keyword)
(generic_type element: (identifier) @type.builtin)
(optional_type (identifier) @type.builtin)
(scenario_declaration name: (string) @title)
(flow_declaration command: (qualified_identifier) @function)
(flow_declaration actor: (identifier) @type)
(flow_declaration external: (identifier) @type)
