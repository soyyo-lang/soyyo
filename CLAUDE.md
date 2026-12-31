# Soyyo

DSL e executor de testes de integração, em Go. Um binário único: CLI, servidor LSP e servidor MCP.

## Comandos

- `mise run check`: lint e testes, igual ao CI. Rode antes de dar uma tarefa por concluída.
- Um teste só: `go test -run TestEventually .`
- `mise run examples`: ponta a ponta. Banco e cache só rodam com `DATABASE_URL` e `REDIS_URL` (`.env.example`, `mise run infra:up`).
- `mise run fuzz`: depois de mexer no lexer, parser, formatador ou contexto do LSP.

## Decisões

- **Dependências só para bancos, Redis, Kafka, RabbitMQ, protobuf e YAML, e só em Go puro** (pgx/v5/stdlib, go-sql-driver/mysql, modernc.org/sqlite, go-redis, mongo-driver/v2, franz-go, amqp091-go, google.golang.org/protobuf, protocompile, go.yaml.in/yaml/v4): o binário tem de compilar com `CGO_ENABLED=0` para todas as plataformas. O envio de OTLP é próprio, e o gRPC vai pelo HTTP/2 do `net/http`, sem grpc-go. Não acrescente um módulo sem perguntar.
- Plugins recebem só as variáveis de `pluginEnvNames`. Não acrescente à lista nada que possa guardar segredo.
- Toda ação que se conecta a um serviço recebe o endereço em `url`.
- Os bancos passam por `database/sql` em `internal/engine/sql.go`. O começo da `url` escolhe o driver (`schemes`), `target` traduz a URL e `sqlValue` iguala os tipos.
- **A linguagem fica pequena.** Sem `if`, sem funções do usuário; lógica de verdade vai em `exec` ou plugin. Sintaxe nova precisa ser combinada antes.
- **Mensagens úteis são requisito, não acabamento.** Todo erro tem código estável, diz o que está errado nos termos do arquivo da pessoa e o que fazer a respeito, de preferência com o trecho pronto para copiar. Sem jargão de compilador. Um erro do sistema passa por `explain` antes de chegar à tela.
- Nenhum texto para o usuário fica no código Go: vai em `internal/i18n/locales`, em inglês (padrão) e pt-BR. Comentários do código em português; exemplos em inglês.
- Mudar o formato do JSON de `--report json` quebra `--baseline` e `soyyo compare` de quem guardou execuções antigas.

## Armadilhas

- `internal/engine/actions.go` é a fonte única das ações: verificador, LSP, MCP e `soyyo docs` leem dali. Não repita listas de campos em outro lugar.
- Os blocos ```soyyo de `internal/i18n/locales/*/guide.md` são verificados por teste, e os dois idiomas precisam ter os mesmos. O guia vai embutido no binário e é o que as IAs leem por `soyyo docs`.
- `site/` é o site (VitePress). O guia, os editores e os exemplos dele saem de `site/pages.mjs`: edite a origem, não as páginas geradas. Seção nova no guia pede um endereço em `slugs` e um lugar no menu de `site/.vitepress/config.mts`. As lições (`site/learn`) e as receitas são escritas à mão nos dois idiomas, e `TestSite` executa o código delas contra `examples/api`.
- Mudou uma mensagem? `UPDATE=1 go test -run TestMessages .` regrava `testdata/_messages`; leia a diferença como quem acabou de errar. Os arquivos de lá têm erros de propósito: não os corrija.
- Sintaxe nova mexe em três lugares: `internal/lang`, `editors/tree-sitter-soyyo/grammar.js` (depois `mise run grammar`) e o TextMate em `editors/vscode/syntaxes`. O `src/` da gramática é gerado e vai no commit.
- Todo sorteio da linguagem sai de `Env.dice`, para `--seed` repetir a execução. Nomes internos usam `randomString` e `hexID`, que nunca seguem a semente. Um `Env` novo precisa de `dice`; o que roda em paralelo ou tenta de novo ganha o seu com `fork`.
- Onde o resultado de um `Match` puder ser visto, chame `reveal` (ou `matchHidden`) antes: é ele que registra os valores sob `secret(forma)`, e a comparação para cedo demais para isso.
- O rename (`internal/lsp/index.go`) liga campos seguindo os dados. Função ou operador novo que devolve parte de um argumento, como `pluck`, precisa entrar em `index.eval`, ou o rename esquece usos em silêncio.
- Segredos são mascarados no fim de cada cenário (`cleanSteps`). Um campo novo com texto em `Step` ou `Failure` precisa passar por lá.
- O detector de corrida precisa de cgo, por isso só a tarefa `test` liga `CGO_ENABLED`.
- A versão vem da tag do git. Não há número de versão para editar no código Go.
