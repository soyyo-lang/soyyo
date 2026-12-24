(suite "suite" @context name: (_) @name) @item
(component "component" @context name: (identifier) @name parameters: (_) @context) @item
(scenario "scenario" @context name: (_) @name) @item
(hook kind: _ @name "each"? @name) @item
(source_file (variable kind: _ @context name: (identifier) @name) @item)
(step action: (action) @context description: (_) @name) @item
