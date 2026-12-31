/// <reference types="tree-sitter-cli/dsl" />
// Gramática para editores: aceita um pouco mais do que `soyyo check`, que é quem aponta os erros.
// Quebras de linha são espaço comum; nenhuma instrução depende delas para ser reconhecida.

const LETTER = /[\p{L}_]/;
const PREC = { coalesce: 1, or: 2, and: 3, is: 4, either: 5, both: 6, compare: 7, add: 8, mul: 9, unary: 10, member: 11 };
const COMPARE = ['==', '!=', '<=', '>=', '<', '>', '=~', '!~'];

const bracedList = (rule) => seq('{', repeat(choice(rule, ',')), '}');
const commaSep = (rule) => optional(seq(rule, repeat(seq(',', rule)), optional(',')));

module.exports = grammar({
  name: 'soyyo',
  word: ($) => $.identifier,
  extras: ($) => [/\s/, $.comment],
  conflicts: ($) => [[$._expression, $.action], [$._key, $.action]],

  rules: {
    source_file: ($) => repeat($._declaration),

    _declaration: ($) => choice($.suite, $.use, $.variable, $.component, $.hook, $.scenario),

    suite: ($) => seq('suite', field('name', $.string), optional(field('options', $.object))),
    use: ($) => prec.right(seq('use', field('path', $.string), optional(seq('as', field('alias', $.identifier))))),
    variable: ($) => seq(field('kind', choice('var', 'let', 'plugin')), field('name', $.identifier), '=', field('value', $._expression)),
    component: ($) => seq('component', field('name', $.identifier), field('parameters', $.parameters), field('body', $.block)),
    parameters: ($) => seq('(', commaSep($.parameter), ')'),
    parameter: ($) => seq(field('name', $.identifier), optional(seq('=', field('default', $._expression)))),
    hook: ($) => seq(field('kind', choice('before', 'after')), optional('each'), field('body', $.block)),
    scenario: ($) => seq('scenario', field('name', $.string), optional($.for_clause), field('body', $.block)),
    for_clause: ($) => seq('for', field('variable', $.identifier), 'in', field('list', $._expression)),

    block: ($) => bracedList(choice($._statement, alias($._option, $.field))),
    // Em um bloco, `nome {` é um passo; por isso o campo aqui sempre tem `:`.
    _option: ($) => seq(field('key', $.field_path), choice(':', '='), field('value', $._expression)),
    _statement: ($) => choice($.let, $.step, $.check, $.parallel, $.cleanup, $.return, $.log),
    let: ($) => seq('let', field('name', $.identifier), '=', field('value', choice($.step, $._expression))),
    check: ($) => prec.right(seq('check', field('condition', $._expression), optional(seq(',', field('message', $._expression))))),
    parallel: ($) => seq('parallel', $.block),
    cleanup: ($) => seq('after', $.block),
    return: ($) => seq('return', $._expression),
    log: ($) => seq('log', $._expression),
    step: ($) =>
      prec.right(
        seq(
          field('action', $.action),
          choice(
            seq(field('description', $.string), optional($.for_clause), optional(field('fields', $.object))),
            seq($.for_clause, optional(field('fields', $.object))),
            field('fields', $.object),
          ),
        ),
      ),
    // O nome entre aspas é o de uma operação: api."GET /orders/{id}".
    action: ($) => seq($.identifier, repeat(seq('.', $.identifier)), optional(seq('.', $.string))),

    object: ($) => bracedList($.field),
    field: ($) =>
      seq(field('key', $.field_path), optional('?'), choice(seq(choice(':', '='), field('value', $._expression)), field('value', $.object))),
    field_path: ($) => seq($._key, repeat(seq('.', $._key))),
    _key: ($) => choice($.identifier, $.string, $.number),

    _expression: ($) =>
      choice($.identifier, $.string, $.number, $.boolean, $.null, $.object, $.list, $.call, $.member, $.index, $.parenthesized, $.unary, $.binary),
    parenthesized: ($) => seq('(', $._expression, ')'),
    list: ($) => seq('[', commaSep(choice($._expression, $.rest)), ']'),
    rest: ($) => prec.right(seq('...', optional($._expression))),
    call: ($) => seq(field('function', $.identifier), field('arguments', $.arguments)),
    arguments: ($) => seq('(', commaSep($._expression), ')'),
    member: ($) => prec(PREC.member, seq(field('object', $._expression), '.', field('name', $._member_name))),
    _member_name: ($) => choice($.identifier, $.number, $.string),
    index: ($) => prec(PREC.member, seq(field('object', $._expression), '[', field('index', $._expression), ']')),
    unary: ($) =>
      choice(
        prec(PREC.unary, seq(field('operator', choice('-', '!')), $._expression)),
        prec.left(PREC.compare, seq(field('operator', choice(...COMPARE)), $._expression)), // >0  =~'re'
      ),
    binary: ($) =>
      choice(
        ...[
          ['??', PREC.coalesce], ['||', PREC.or], ['&&', PREC.and], ['is', PREC.is], ['|', PREC.either], ['&', PREC.both],
          [choice(...COMPARE, 'in'), PREC.compare], [choice('+', '-'), PREC.add], [choice('*', '/'), PREC.mul],
        ].map(([op, p]) => prec.left(p, seq(field('left', $._expression), field('operator', op), field('right', $._expression)))),
      ),

    string: ($) =>
      choice(
        seq('"', repeat(choice(alias(token.immediate(prec(1, /[^"\\$\n]+/)), $.string_content), alias(token.immediate('$'), $.string_content), $.escape, $.interpolation)), token.immediate('"')),
        seq('"""', repeat(choice(alias(token.immediate(prec(1, /[^"\\$]+/)), $.string_content), alias(token.immediate(/["$]|""/), $.string_content), $.escape, $.interpolation)), token.immediate('"""')),
        alias(token(seq("'", /[^'\n]*/, "'")), $.raw_string),
        alias(token(prec(1, seq("'''", repeat(choice(/[^']/, /'[^']/, /''[^']/)), "'''"))), $.raw_string),
      ),
    escape: () => token.immediate(choice(/\\u[0-9a-fA-F]{4}/, /\\[^u\n]/)),
    interpolation: ($) => seq(token.immediate(prec(2, '${')), $._expression, '}'),

    number: () => /\d[\d_]*(\.\d+)?(%|[a-zA-Z]+)?(\d+[a-z]+)*/,
    boolean: () => choice('true', 'false'),
    null: () => 'null',
    identifier: () => token(seq(LETTER, repeat(/[\p{L}\p{N}_]/))),
    comment: () => token(choice(seq('#', /[^\n]*/), seq('//', /[^\n]*/))),
  },
});
