# Prova

DSL e executor de testes de integração, em Go. Um binário único: CLI, servidor LSP e servidor MCP.

## Comandos

- `mise run check`: lint e testes, igual ao CI. Rode antes de dar uma tarefa por concluída.
- Um teste só: `go test -run TestEventually .`
- `mise run examples`: ponta a ponta. Banco e cache só rodam com `DATABASE_URL` e `REDIS_URL` (`.env.example`, `mise run infra:up`).
- `mise run fuzz`: depois de mexer no lexer, parser, formatador ou contexto do LSP.

## Decisões

- **Só biblioteca padrão do Go.** Os clientes de Postgres, Redis e OTLP são próprios para manter o binário pequeno e sem dependências. Não acrescente um módulo sem perguntar.
- **A linguagem fica pequena.** Sem `if`, sem funções do usuário; lógica de verdade vai em `exec` ou plugin. Sintaxe nova precisa ser combinada antes.
- Palavras-chave da linguagem em inglês; mensagens, documentação e comentários em português.
- Toda mensagem de erro diz onde e, quando dá, como corrigir (`Hint`).
- Mudar o formato do JSON de `--report json` quebra `--baseline` e `prova compare` de quem guardou execuções antigas.

## Armadilhas

- `internal/engine/actions.go` é a fonte única das ações: verificador, LSP, MCP e `prova docs` leem dali. Não repita listas de campos em outro lugar.
- Os blocos ```prova de `docs/linguagem.md` são verificados por teste. O guia vai embutido no binário e é o que as IAs leem por `prova docs`.
- Sintaxe nova mexe em três lugares: `internal/lang`, `editors/tree-sitter-prova/grammar.js` (depois `mise run grammar`) e o TextMate em `editors/vscode/syntaxes`. O `src/` da gramática é gerado e vai no commit.
- Segredos são mascarados no fim de cada cenário (`cleanSteps`). Um campo novo com texto em `Step` ou `Failure` precisa passar por lá.
- O detector de corrida precisa de cgo, por isso só a tarefa `test` liga `CGO_ENABLED`.
- A versão vem da tag do git. Não há número de versão para editar no código Go.
