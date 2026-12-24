# Editores e assistentes de IA

O mesmo binário traz um servidor de linguagem (`prova lsp`) e um servidor MCP (`prova mcp`). Os dois conversam pela entrada e saída padrão; quem os inicia é o editor ou o assistente.

## VS Code

```
code --install-extension prova.vsix
```

Se o `prova` não estiver no PATH, ajuste `prova.path` nas configurações. Para gerar a extensão: `cd editors/vscode && npm install && npm run package`.

## Neovim 0.11 ou mais novo

```lua
vim.filetype.add({ extension = { prova = "prova" } })
vim.lsp.config("prova", { cmd = { "prova", "lsp" }, filetypes = { "prova" }, root_markers = { ".git" } })
vim.lsp.enable("prova")
```

## Helix

Em `~/.config/helix/languages.toml`:

```toml
[language-server.prova]
command = "prova"
args = ["lsp"]

[[language]]
name = "prova"
scope = "source.prova"
file-types = ["prova"]
comment-token = "#"
indent = { tab-width = 2, unit = "  " }
language-servers = ["prova"]
auto-format = true
```

## O que o LSP faz

- erros e avisos enquanto você digita, também de módulos importados que ainda não foram salvos
- completar por contexto: ações, componentes, campos, resultados de passos, variáveis, tipos, funções e caminhos em `use`; funciona com o arquivo incompleto
- ajuda ao passar o mouse e ir para definição, inclusive entre arquivos
- correção rápida para "você quis dizer", formatação e lista de símbolos
- botões "rodar" para clientes que enviam `initializationOptions: { "codeLens": true }` e implementam o comando `prova.run(arquivo, regex?)`

O parser para no primeiro erro de sintaxe, então um arquivo com vários mostra um por vez. Erros de nomes e campos aparecem todos juntos. Renomear e buscar referências ainda não existem.

## MCP

Claude Code:

```
claude mcp add prova -- prova mcp
```

Outros clientes usam este formato:

```json
{ "mcpServers": { "prova": { "command": "prova", "args": ["mcp", "--root", "/caminho/do/projeto"] } } }
```

| Ferramenta | O que faz |
|---|---|
| `prova_docs` | guia da linguagem, ou a referência de uma ação |
| `prova_check` | confere arquivos ou um texto ainda não salvo |
| `prova_list` | lista cenários e tags |
| `prova_format` | devolve o código formatado |
| `prova_run` | executa e devolve totais e falhas; aceita cancelamento e envia progresso |

O guia também está disponível como o recurso `prova://docs/linguagem`. O servidor atende à versão 2026-07-28 do protocolo e às anteriores, de 2024-11-05 a 2025-11-25.

### Segurança

- `prova_run` executa o que estiver nos arquivos `.prova`, inclusive comandos do sistema. Mantenha a confirmação do seu assistente ligada para essa ferramenta, ou use `prova mcp --read-only`, que não a oferece.
- Os caminhos passados às ferramentas precisam ficar dentro de `--root` (padrão: a pasta atual). Isso não isola o que um teste faz ao ser executado.
- Valores marcados com `secret()` saem mascarados também aqui.
