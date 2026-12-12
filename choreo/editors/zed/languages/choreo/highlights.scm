(comment) @comment
(string) @string
(integer) @number
(version) @number
(outcome) @constant.builtin
(attribute "@" @punctuation.special (identifier) @attribute)

[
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
  "public"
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
] @operator

[
  "{"
  "}"
] @punctuation.bracket

[
  ","
  "."
] @punctuation.delimiter

(context_declaration name: (identifier) @namespace)
(aggregate_declaration name: (identifier) @type)
(projection_declaration name: (identifier) @type)
(contract_declaration id: (contract_ref) @type)
(event_declaration name: (identifier) @type)
(command_declaration name: (identifier) @function)
(policy_declaration name: (identifier) @type)
(reaction_declaration event: (identifier) @type)
(field_declaration name: (identifier) @property type: (identifier) @type.builtin)
(scenario_declaration name: (string) @title)
(flow_declaration command: (qualified_identifier) @function)
