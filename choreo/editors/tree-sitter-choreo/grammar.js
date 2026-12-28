/**
 * @file Tree-sitter grammar for Eventsalsa .choreo Event Storming specifications
 * @license Apache-2.0
 */

/// <reference types="tree-sitter-cli/dsl" />

module.exports = grammar({
  name: 'choreo',

  extras: $ => [
    /\s/,
    ';',
    $.comment,
  ],

  word: $ => $.identifier,

  rules: {
    source_file: $ => repeat(choice(
      $.context_declaration,
      $.scenario_declaration,
    )),

    comment: _ => token(choice(
      seq('//', /[^\n]*/),
      seq('/*', /[^*]*\*+([^/*][^*]*\*+)*/, '/'),
    )),

    context_declaration: $ => seq(
      'context',
      field('name', $.identifier),
      '{',
      repeat($._context_member),
      '}',
    ),

    _context_member: $ => choice(
      $.actor_declaration,
      $.external_declaration,
      $.aggregate_declaration,
      $.projection_declaration,
      $.contract_declaration,
      $.event_declaration,
      $.command_declaration,
      $.reaction_declaration,
      $.policy_declaration,
    ),

    actor_declaration: $ => seq(
      'actor',
      field('name', $.identifier),
      optional(seq('{', repeat($.actor_dispatch_rule), '}')),
    ),

    actor_dispatch_rule: $ => seq(
      'dispatches',
      commaSep1($.identifier),
    ),

    external_declaration: $ => seq(
      'external',
      field('name', $.identifier),
      optional(seq('{', repeat($.external_dispatch_rule), '}')),
    ),

    external_dispatch_rule: $ => seq(
      'dispatches',
      commaSep1($.external_dispatch_target),
    ),

    external_dispatch_target: $ => seq(
      field('command', $.identifier),
      optional(seq('via', $.string)),
    ),

    aggregate_declaration: $ => seq(
      'aggregate',
      field('name', $.identifier),
      optional(seq('{', repeat($._aggregate_property), '}')),
    ),

    _aggregate_property: $ => choice(
      $.snapshot_rule,
      $.partition_rule,
    ),

    snapshot_rule: $ => seq('snapshot', optional('every'), $.integer),
    partition_rule: $ => seq('partition', $.identifier),

    projection_declaration: $ => seq(
      'projection',
      field('name', $.identifier),
      optional(seq('{', repeat($._projection_property), '}')),
    ),

    _projection_property: $ => choice(
      $.table_rule,
      $.delivery_rule,
      $.operation_rule,
      $.projection_on_rule,
    ),

    table_rule: $ => seq('table', choice($.string, $.dotted_identifier)),
    delivery_rule: $ => seq('delivery', choice('inline', 'async')),
    operation_rule: $ => seq('operation', $.string),
    projection_on_rule: $ => seq('on', commaSep1(choice($.qualified_identifier, $.identifier))),

    contract_declaration: $ => seq(
      'contract',
      field('id', $.contract_ref),
      optional('deprecated'),
      optional(seq('{', repeat($._contract_property), '}')),
    ),

    _contract_property: $ => choice(
      seq('name', $.string),
      'deprecated',
      $.fields_block,
    ),

    event_declaration: $ => seq(
      'event',
      field('name', $.identifier),
      repeat(choice(
        $.version,
        'frozen',
        seq('upcasts', $.version),
      )),
      optional(seq('{', repeat($._event_property), '}')),
    ),

    _event_property: $ => choice(
      seq('aggregate', $.identifier),
      'frozen',
      seq('upcasts', $.version),
      $.fields_block,
    ),

    command_declaration: $ => seq(
      'command',
      field('name', $.identifier),
      optional(seq('{', repeat($._command_property), '}')),
    ),

    _command_property: $ => choice(
      seq('aggregate', $.identifier),
      seq('rejects', commaSep1($.string)),
      seq('emits', commaSep1($.identifier)),
    ),

    reaction_declaration: $ => seq(
      'on',
      field('event', $.identifier),
      '{',
      repeat($._reaction_property),
      '}',
    ),

    _reaction_property: $ => choice(
      seq('projects', commaSep1($.identifier)),
      seq('publishes', $.contract_ref, optional(seq('via', $.string)), optional(seq('when', field('when', $.string)))),
      seq('triggers', commaSep1($.identifier)),
    ),

    policy_declaration: $ => seq(
      'policy',
      field('name', $.identifier),
      '{',
      repeat($._policy_property),
      '}',
    ),

    _policy_property: $ => choice(
      seq('dispatches', commaSep1($.identifier)),
      $.policy_call_rule,
      $.policy_event_rule,
      $.policy_contract_rule,
    ),

    policy_call_rule: $ => seq(
      'calls',
      field('external', $.identifier),
      optional(seq('via', $.string)),
    ),

    policy_event_rule: $ => seq(
      'on',
      field('event', $.identifier),
      optional(seq('when', field('when', $.string))),
      '{',
      repeat(choice(
        seq('dispatches', commaSep1($.identifier)),
        $.policy_call_rule,
      )),
      '}',
    ),

    policy_contract_rule: $ => seq(
      'on',
      'contract',
      $.contract_ref,
      optional(seq('via', $.string)),
      optional(seq('when', field('when', $.string))),
      '{',
      repeat(choice(
        seq('dispatches', commaSep1($.identifier)),
        $.policy_call_rule,
      )),
      '}',
    ),

    fields_block: $ => seq(
      'fields',
      '{',
      repeat($.field_declaration),
      '}',
    ),

    field_declaration: $ => seq(
      field('name', $.identifier),
      ':',
      field('type', $._field_type),
      repeat($.attribute),
    ),

    _field_type: $ => choice(
      $.optional_type,
      $._primary_field_type,
    ),

    optional_type: $ => seq(
      $._primary_field_type,
      '?',
    ),

    _primary_field_type: $ => choice(
      $.slice_type,
      $.generic_type,
      $.identifier,
    ),

    slice_type: $ => seq(
      '[',
      ']',
      $._primary_field_type,
    ),

    generic_type: $ => seq(
      field('wrapper', choice('list', 'array', 'optional')),
      '<',
      field('element', $._field_type),
      '>',
    ),

    attribute: $ => seq(
      '@',
      choice(
        'optional',
        'nullable',
        seq(
          'encrypt',
          '(',
          field('lifecycle', choice('erasable', 'rotatable')),
          optional(seq(',', 'by', ':', field('by', $.identifier))),
          ')',
        ),
      ),
    ),

    scenario_declaration: $ => seq(
      'scenario',
      field('name', $.string),
      '{',
      repeat($.step_declaration),
      '}',
    ),

    step_declaration: $ => seq(
      'step',
      field('command', $.qualified_identifier),
      field('initiator', $.step_initiator),
      optional(seq('->', field('outcome', $.step_outcome))),
      optional(seq('{', repeat($.step_rule), '}')),
    ),

    step_initiator: $ => choice(
      seq('by', field('actor', $.identifier)),
      seq('from', field('external', $.identifier)),
    ),

    step_outcome: $ => choice(
      'rejected',
      'noop',
      commaSep1($.identifier),
    ),

    step_rule: $ => seq(
      field('target', $.qualified_identifier),
      choice(
        seq('->', field('outcome', $.step_outcome)),
        seq('when', field('when', $.string)),
      ),
    ),

    contract_ref: $ => choice(
      $.string,
      $.dotted_identifier,
    ),

    qualified_identifier: $ => seq(
      $.identifier,
      '.',
      $.identifier,
    ),

    dotted_identifier: $ => seq(
      $.identifier,
      repeat(seq('.', $.identifier)),
    ),

    version: _ => token(prec(2, /v[0-9]+/)),

    integer: _ => /[0-9]+/,

    string: _ => token(seq(
      '"',
      repeat(choice(
        /[^"\\\n]+/,
        seq('\\', /./),
      )),
      '"',
    )),

    identifier: _ => /[A-Za-z_][A-Za-z0-9_-]*/,
  },
});

function commaSep1(rule) {
  return seq(rule, repeat(seq(',', rule)));
}
