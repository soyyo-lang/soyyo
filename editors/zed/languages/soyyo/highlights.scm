; O último padrão que casa vence.
(identifier) @variable

[
  "suite" "use" "as" "var" "let" "plugin" "component" "before" "after" "each" "scenario"
  "for" "in" "check" "parallel" "return" "log" "is"
] @keyword

(comment) @comment
[(string) (raw_string)] @string
(escape) @string.escape
(interpolation ["${" "}"] @punctuation.special)
(number) @number
(boolean) @boolean
(null) @constant

[
  "==" "!=" "<=" ">=" "<" ">" "=~" "!~" "&&" "||" "??" "&" "|" "!" "+" "-" "*" "/" "=" "..." "?"
] @operator
["{" "}" "[" "]" "(" ")"] @punctuation.bracket
["," "." ":"] @punctuation.delimiter

((identifier) @type
  (#any-of? @type "any" "absent" "string" "int" "number" "bool" "list" "object" "uuid" "email" "url" "datetime" "date"))

(field_path (identifier) @property)
(field_path (string) @property)
(member name: (identifier) @property)
((field_path . (identifier) @keyword) (#any-of? @keyword "expect" "perf"))

(action (identifier) @function)
(action (string) @function)
((action . (identifier) @keyword .) (#eq? @keyword "perf"))
(call function: (identifier) @function)
(component name: (identifier) @function)
(parameter name: (identifier) @variable.parameter)
