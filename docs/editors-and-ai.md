# Editors and AI assistants

**English** · [Português](pt-BR/editores-e-ia.md)

The same binary has a language server (`soyyo lsp`) and an MCP server (`soyyo mcp`). Both talk over standard input and output; the editor or the assistant starts them.

## VS Code

```
code --install-extension soyyo.vsix
```

If `soyyo` is not in the PATH, change `soyyo.path` in your user settings. It takes a path or, if you installed Soyyo with a tool such as mise, the whole command as a list:

```json
{ "soyyo.path": ["mise", "exec", "--", "soyyo"] }
```

The language server and the run button use it. To build the extension: `cd editors/vscode && npm install && npm run package`.

## Zed

You need [rustup](https://rustup.rs), because Zed compiles the extension on your machine, and `soyyo` in the PATH.

1. `mise run ext:zed`, at the root of the project. The grammar has to be in a commit, which can be local.
2. In Zed, open the command palette, run `zed: install dev extension` and choose the folder `editors/zed`.
3. If something fails, `zed: open log` shows why.

It brings colors, errors, completion, formatting, the outline and a run button next to each `scenario` and `suite`. Repeat steps 1 and 2 when the grammar changes.

To use a binary outside the PATH, in `settings.json`:

```json
{ "lsp": { "soyyo": { "binary": { "path": "/path/to/soyyo" } } } }
```

The run button always uses the `soyyo` in the PATH. For the Zed assistant to use the MCP server, in the same file:

```json
{ "context_servers": { "soyyo": { "command": "soyyo", "args": ["mcp"] } } }
```

## Neovim 0.11 or newer

```lua
vim.filetype.add({ extension = { soyyo = "soyyo" } })
vim.lsp.config("soyyo", { cmd = { "soyyo", "lsp" }, filetypes = { "soyyo" }, root_markers = { ".git" } })
vim.lsp.enable("soyyo")
```

## Helix

In `~/.config/helix/languages.toml`:

```toml
[language-server.soyyo]
command = "soyyo"
args = ["lsp"]

[[language]]
name = "soyyo"
scope = "source.soyyo"
file-types = ["soyyo"]
comment-token = "#"
indent = { tab-width = 2, unit = "  " }
language-servers = ["soyyo"]
auto-format = true
```

## Language of the messages

The LSP follows the language of the editor (`locale`). To choose one, set `SOYYO_LANG` or start it with `soyyo lsp --lang pt-BR`. The MCP server is in English unless it gets `--lang pt-BR` or `SOYYO_LANG`.

## What the LSP does

- errors and warnings while you type, including those from imported modules that are not saved yet
- completion by context: actions, components, fields, results of steps, variables, types, functions and paths in `use`; it works while the file is incomplete
- in `fake(Order, { })`, `Order & { }` and `order is { }`, the fields that can go there; after `order.`, the fields that the value has, also in `r.body.` when the `expect` of the step describes the `body`
- from a JSON Schema or an OpenAPI contract: names of definitions, fields, descriptions and the line where each one is; the errors in the test change as soon as the file of the schema changes
- from the operations of an OpenAPI contract: after `api.`, each operation as a step ready to fill in, and after `api."`, the methods and paths; after `api.createOrder.`, the shapes of its bodies; in `path` and `query`, the names that it declares; in `r.body.`, the fields of the answer
- help on hover and go to definition, also across files
- rename: variables, components, parameters, modules and fields, in every file of the open folder
- quick fix for "did you mean", formatting and the list of symbols
- run buttons for clients that send `initializationOptions: { "codeLens": true }` and implement the command `soyyo.run(file, regex?)`

Several syntax errors show up together. Wrong names and fields show up once the syntax is right. Find references does not exist yet.

### Rename

Put the cursor on a name and use the rename command of the editor (F2 in VS Code).

- A field changes wherever the same data goes: `id` in `let Order = { id: int }` also changes in `fake(Order).id`, in `{ id: 1 }` given to `fake`, and in `r.body.id` when the `expect` of the step has `body: Order`. A field with the same name in another object stays as it is.
- A field sent to an API, or received from it, is part of its contract: after the rename, the test only passes if the API uses the new name too.
- A field that only the API knows can't be renamed: describe it in the `expect` first. The names of Soyyo, such as `status`, can't be renamed either.
- A name that comes from a JSON Schema or a contract can't be renamed either: change it in the schema and in the tests that use it.
- If the new name would change the meaning of a test or cause an error, nothing changes and the editor says where the problem is.
- When you rename or move a `.soyyo` file, a schema (`.json`, `.yaml`) or a folder in the file list of the editor, the paths in `use`, `file(...)`, `proto` and `multipart` are updated. This depends on the editor: VS Code does it. A `mv` in the terminal does not update anything.
- Renaming a `var` does not change the `--var name=...` in your scripts and in the CI.

## MCP

Claude Code:

```
claude mcp add soyyo -- soyyo mcp
```

Other clients use this format:

```json
{ "mcpServers": { "soyyo": { "command": "soyyo", "args": ["mcp", "--root", "/path/to/project"] } } }
```

| Tool | What it does |
|---|---|
| `soyyo_docs` | language guide, or the reference of one action |
| `soyyo_check` | checks files, or a text that is not saved yet |
| `soyyo_list` | lists scenarios and tags; with an OpenAPI contract, its operations as steps ready to copy |
| `soyyo_format` | returns the formatted code |
| `soyyo_run` | runs and returns totals and failures; can be canceled, reports progress, and `seed` repeats the random data of a run that failed |

The guide is also available as the resource `soyyo://docs/language`. The server supports version 2026-07-28 of the protocol and the earlier ones, from 2024-11-05 to 2025-11-25.

### Security

- `soyyo_run` runs whatever is in the `.soyyo` files, including system commands. Keep the confirmation of your assistant on for this tool, or use `soyyo mcp --read-only`, which does not offer it.
- The paths given to the tools have to be inside `--root` (default: the current folder). That does not isolate what a test does when it runs.
- Values marked with `secret()` are masked here too.
