# Mudanças

## Não lançado

- `soyyo fmt` arruma as vírgulas: nenhuma onde a quebra de linha já separa os campos, nem depois do último item em uma linha; em listas de várias linhas, uma em cada item. **`fmt --check` pode pedir para formatar arquivos que antes passavam**
- Duas vírgulas seguidas em um objeto ou bloco agora são erro, como já eram em listas; o editor retira com um clique
- Um `]` ou `)` sobrando travava o Soyyo e o editor; agora é um erro como os outros
- `use` sem a extensão ou que aponta para uma pasta sugere o arquivo certo
- O editor sugere caminhos em `file`, em `proto` e depois de `@` em `multipart`
- Ação `grpc`: chama métodos sem gerar código, pela reflexão do servidor ou por arquivos `.proto`. Aceita fluxos do servidor, `grpcs://` e certificados. O binário cresce cerca de 3,5 MB
- Quando falta `expect.status`, a dica mostra o que o servidor respondeu no `grpc`
- `http` aceita `tls: { ca, cert, key }`: autoridade própria e certificado de cliente (mTLS), em texto PEM. A chave nunca aparece em mensagens e relatórios
- Cada falha de certificado tem a dica do que fazer: autoridade desconhecida, nome errado, certificado expirado, servidor que pede certificado de cliente ou que não fala TLS
- Exemplo `16-fixtures`: carrega tabelas e dados de arquivos `.sql` com `script` e `file`, com um banco só para cada cenário
- `--otel` funciona com o Jaeger sem aviso de erro: um destino que não recebe métricas fica só com os traces
- `mise run examples:infra` sobe o OpenObserve e envia para ele os traces e as métricas; `mise run openobserve:up` sobe só ele
- Site em inglês e português, com sete lições, receitas, o guia, a referência e um comparativo com outras ferramentas: https://soyyo-lang.github.io/soyyo/
- O guia tem mais exemplos: opções de um cenário, paralelismo, valores e linha de comando
- O exemplo em português do `soyyo init` dizia o nome errado do arquivo

## 0.5.0 (2026-12-26)

Primeira versão pública.

- Ao ler uma pasta, o `soyyo` ignora subpastas que começam com `_`
- `soyyo list` mostra os cenários mesmo que outro arquivo tenha erro; os erros vêm depois
- Licença Apache 2.0; cada versão publicada leva também as licenças das bibliotecas
- Logo do projeto no README, nas extensões, na tela de ajuda e no ícone da aba do relatório HTML
- O módulo Go agora é `github.com/soyyo-lang/soyyo`: dá para instalar com `go install`
- Ação `mongo`: `find`, `insert`, `update`, `delete`, `aggregate` e `command`
- O `soyyo check` confere a quantidade e o tipo dos argumentos de uma função quando estão escritos ali mesmo
- Toda ação que se conecta a um serviço usa `url`: em `sql`, era `dsn`; em `kafka`, era `brokers`. `soyyo check` aponta cada troca
- **Segurança:** plugins não recebem mais as variáveis de ambiente, só as básicas, como `PATH` e `HOME`. Passe o resto em campos: `token: secret(env("TOKEN"))`
- Ação `rabbitmq`: escuta uma exchange com `listen`, espera mensagens com `consume`, publica com `publish` e `send`
- `while` em qualquer passo com `eventually`: só tenta de novo enquanto o resultado tiver a forma dada; outro resultado falha na hora
- `redis` usa o go-redis: reaproveita conexões, aceita `unix://` e, com `?protocol=3`, devolve objetos em `HGETALL` e semelhantes
- Ação `kafka`: publica com `produce` e espera mensagens com `consume`, filtradas por `where`
- `sql` funciona com PostgreSQL, MySQL e SQLite; o começo de `url` escolhe o banco (`postgres://`, `mysql://`, `sqlite:`)
- Os bancos usam `database/sql` com drivers em Go puro. No PostgreSQL mudam: `timestamptz` vem em UTC, e `affected` de `script` é o do último comando
- Saíram os códigos `pg.auth_unsupported`, `pg.protocol` e `pg.server_proof`; entraram `mysql.error`, `sqlite.error` e novos `sql.*`
- Mensagens em inglês por padrão e em português do Brasil com `--lang pt-BR` ou `SOYYO_LANG`; editores seguem o próprio idioma
- Todo erro tem código estável (`code`) e dica (`hint`), também em `--output json`, nos relatórios e no MCP
- `check` mostra todos os erros de sintaxe de uma vez, reconhece palavras de outras ferramentas e aponta onde falta um `}`
- Erros de rede, de programas e do Postgres explicam a causa provável
- 12 exemplos novos, um por assunto
- O recurso MCP do guia mudou para `soyyo://docs/language`
- **O projeto se chama Soyyo** (antes, Prova): comando `soyyo`, arquivos `.soyyo`, ferramentas MCP `soyyo_*` e métricas `soyyo.*`
- `soyyo lsp`: servidor de linguagem, com extensão para VS Code
- Extensão para Zed e gramática tree-sitter
- `soyyo run arquivo.soyyo:12` roda só o cenário daquela linha
- `soyyo mcp`: servidor MCP para assistentes de IA
- Linguagem Soyyo: cenários, componentes, formas, plugins e as ações `http`, `exec`, `sql`, `redis`, `tcp` e `sleep`
- Execução paralela, `repeat`, `perf` e comparação com execuções anteriores
- Relatórios HTML, JUnit e JSON, e exportação OpenTelemetry
