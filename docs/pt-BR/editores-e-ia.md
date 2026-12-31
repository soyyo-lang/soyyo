# Editores e assistentes de IA

[English](../editors-and-ai.md) · **Português**

O mesmo binário traz um servidor de linguagem (`soyyo lsp`) e um servidor MCP (`soyyo mcp`). Os dois conversam pela entrada e saída padrão; quem os inicia é o editor ou o assistente.

## VS Code

```
code --install-extension soyyo.vsix
```

Se o `soyyo` não estiver no PATH, ajuste `soyyo.path` nas suas configurações de usuário. Ele aceita um caminho ou, se você instalou o Soyyo com uma ferramenta como o mise, o comando inteiro em uma lista:

```json
{ "soyyo.path": ["mise", "exec", "--", "soyyo"] }
```

Vale para o servidor de linguagem e para o botão de rodar. Para gerar a extensão: `cd editors/vscode && npm install && npm run package`.

## Zed

Precisa do [rustup](https://rustup.rs), porque o Zed compila a extensão na sua máquina, e do `soyyo` no PATH.

1. `mise run ext:zed`, na raiz do projeto. A gramática precisa estar em um commit, que pode ser só local.
2. No Zed, abra a paleta de comandos, rode `zed: install dev extension` e escolha a pasta `editors/zed`.
3. Se algo falhar, veja o motivo com `zed: open log`.

O que vem junto: cores, erros, completar, formatação, lista de símbolos e o botão de rodar ao lado de cada `scenario` e de `suite`. Repita os passos 1 e 2 quando a gramática mudar.

Para usar um executável fora do PATH, em `settings.json`:

```json
{ "lsp": { "soyyo": { "binary": { "path": "/caminho/do/soyyo" } } } }
```

O botão de rodar sempre usa o `soyyo` do PATH. Para o assistente do Zed usar o servidor MCP, no mesmo arquivo:

```json
{ "context_servers": { "soyyo": { "command": "soyyo", "args": ["mcp"] } } }
```

## Neovim 0.11 ou mais novo

```lua
vim.filetype.add({ extension = { soyyo = "soyyo" } })
vim.lsp.config("soyyo", { cmd = { "soyyo", "lsp" }, filetypes = { "soyyo" }, root_markers = { ".git" } })
vim.lsp.enable("soyyo")
```

## Helix

Em `~/.config/helix/languages.toml`:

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

## Idioma

O LSP segue o idioma do editor (`locale`). Para fixar um, defina `SOYYO_LANG` ou inicie com `soyyo lsp --lang pt-BR`. O MCP é em inglês, a menos que receba `--lang pt-BR` ou `SOYYO_LANG`.

## O que o LSP faz

- erros e avisos enquanto você digita, também de módulos importados que ainda não foram salvos
- completar por contexto: ações, componentes, campos, resultados de passos, variáveis, tipos, funções e caminhos em `use`; funciona com o arquivo incompleto
- em `fake(Pedido, { })`, `Pedido & { }` e `pedido is { }`, os campos que podem ir ali; depois de `pedido.`, os campos que o valor tem, também em `r.body.` quando o `expect` do passo descreve o `body`
- de um JSON Schema ou de um contrato OpenAPI: nomes das definições, campos, descrições e a linha em que cada um está; os erros do teste mudam assim que o arquivo do esquema muda
- das operações de um contrato OpenAPI: depois de `api.`, cada operação como um passo pronto para preencher e, depois de `api."`, os métodos e caminhos; depois de `api.createOrder.`, as formas dos corpos dela; em `path` e `query`, os nomes que ela declara; em `r.body.`, os campos da resposta
- ajuda ao passar o mouse e ir para definição, inclusive entre arquivos
- renomear variáveis, componentes, parâmetros, módulos e campos, em todos os arquivos da pasta aberta
- correção rápida para "você quis dizer", formatação e lista de símbolos
- botões "rodar" para clientes que enviam `initializationOptions: { "codeLens": true }` e implementam o comando `soyyo.run(arquivo, regex?)`

Vários erros de sintaxe aparecem juntos. Erros de nomes e campos aparecem depois que a sintaxe está certa. Buscar referências ainda não existe.

### Renomear

Ponha o cursor em um nome e use o comando de renomear do editor (F2 no VS Code).

- Um campo muda em todo lugar aonde o mesmo dado chega: `id` em `let Pedido = { id: int }` muda também em `fake(Pedido).id`, no `{ id: 1 }` passado a `fake`, e em `r.body.id` quando o `expect` do passo tem `body: Pedido`. Um campo de mesmo nome em outro objeto fica como está.
- Um campo enviado a uma API, ou recebido dela, faz parte do contrato: depois da troca, o teste só passa se a API também usar o nome novo.
- Um campo que só a API conhece não pode ser renomeado: descreva-o antes no `expect`. Os nomes do Soyyo, como `status`, também não.
- Um nome que vem de um JSON Schema ou de um contrato também não: troque no esquema e nos testes que o usam.
- Se o nome novo mudar o sentido de um teste ou causar um erro, nada muda e o editor diz onde está o problema.
- Ao renomear ou mover um arquivo `.soyyo`, um esquema (`.json`, `.yaml`) ou uma pasta na lista de arquivos do editor, os caminhos em `use`, `file(...)`, `proto` e `multipart` são atualizados. Isso depende do editor: o VS Code faz. Um `mv` no terminal não atualiza nada.
- Renomear uma `var` não muda o `--var nome=...` dos seus scripts e do CI.

## MCP

Claude Code:

```
claude mcp add soyyo -- soyyo mcp
```

Outros clientes usam este formato:

```json
{ "mcpServers": { "soyyo": { "command": "soyyo", "args": ["mcp", "--root", "/caminho/do/projeto"] } } }
```

| Ferramenta | O que faz |
|---|---|
| `soyyo_docs` | guia da linguagem, ou a referência de uma ação |
| `soyyo_check` | confere arquivos ou um texto ainda não salvo |
| `soyyo_list` | lista cenários e tags; com um contrato OpenAPI, as operações dele como passos prontos para copiar |
| `soyyo_format` | devolve o código formatado |
| `soyyo_run` | executa e devolve totais e falhas; aceita cancelamento, envia progresso, e `seed` repete os dados sorteados de uma execução que falhou |

O guia também está disponível como o recurso `soyyo://docs/language`. O servidor atende à versão 2026-07-28 do protocolo e às anteriores, de 2024-11-05 a 2025-11-25.

### Segurança

- `soyyo_run` executa o que estiver nos arquivos `.soyyo`, inclusive comandos do sistema. Mantenha a confirmação do seu assistente ligada para essa ferramenta, ou use `soyyo mcp --read-only`, que não a oferece.
- Os caminhos passados às ferramentas precisam ficar dentro de `--root` (padrão: a pasta atual). Isso não isola o que um teste faz ao ser executado.
- Valores marcados com `secret()` saem mascarados também aqui.
