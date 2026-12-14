(comment) @comment
(string) @string
(integer) @number
(version) @number
(outcome) @constant.builtin
(attribute "@" @punctuation.special ["pii" "blind_index" "optional" "nullable"] @attribute)

[
  "actor"
  "context"
  "aggregate"
  "projection"
  "reactor"
  "contract"
  "event"
  "command"
  "on"
  "policy"
  "scenario"
  "flow"
  "fields"
  "public"
  "by"
  "frozen"
  "deprecated"
  "upcasts"
  "snapshot"
  "every"
  "partition"
  "crypto_shred"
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
  "triggers"
  "dispatches"
  "via"
  "reaches"
] @keyword

[
  "->"
  ":"
  "?"
] @operator

[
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
(context_declaration name: (identifier) @namespace)
(aggregate_declaration name: (identifier) @type)
(projection_declaration name: (identifier) @type)
(contract_declaration id: (contract_ref) @type)
(event_declaration name: (identifier) @type)
(command_declaration name: (identifier) @function)
(policy_declaration name: (identifier) @type)
(reactor_declaration name: (identifier) @type)
(reactor_rule event: (identifier) @type)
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
