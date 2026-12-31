# Mudanças

## 0.8.0 (2026-12-31)

**Pode pedir uma mudança nos seus arquivos:**

- `http`: um objeto em `query` agora é erro, com a dica de como escrever. Antes ia como um texto que nenhuma API entende, como `{ a: 1 }`
- Uma semente guardada da 0.7.0, em `--seed`, pode criar outros dados em formas com muitas alternativas que se contradizem, como uma condição para cada valor de `type`

**Novidades:**

- `use "schemas/pedido.json" as pedido` traz um JSON Schema como forma: `pedido` é o esquema inteiro, e `pedido.Item`, uma definição. Vale em `expect`, `is`, `&` e `fake`, com `$ref` para o mesmo arquivo e para outros. A falha e os erros apontam a linha do esquema, inclusive nas regras com condição (`if`, `dependentRequired`), em `oneOf`, `uniqueItems`, `multipleOf` e nos objetos de nomes livres. `soyyo check` avisa o que não será conferido, como `unevaluatedProperties` e regex com `(?!…)`, e as definições com erro que nenhum teste usa. Versões 4 a 2020-12
- `use "openapi.yaml" as api` traz os esquemas de um contrato OpenAPI (3.0 a 3.2) ou Swagger 2.0 como formas: `api.Order`. Entende `nullable`, `discriminator` e `format: int32`, e esconde como `secret` os campos com `format: password`
- As operações de um contrato OpenAPI 3 ou Swagger 2.0 viram passos, pelo `operationId`: `api.getOrder { url: base, path: { id: 7 } }`. O método e o caminho vêm do contrato, e a resposta é sempre conferida com ele: um status que ele não prevê, outro `content-type` ou um corpo que não se encaixa é uma falha, mesmo sem `expect`. `soyyo check` aponta nomes errados e valores que faltam em `path` e `query` sem chamar a API. Exemplo `21-openapi-operations`
- Uma operação também pode ser chamada pelo método e pelo caminho, como estão no contrato: `api."GET /orders/{id}" { url: base, path: { id: 7 } }`. Serve para contratos sem `operationId` ou com nomes que têm outros caracteres, que também valem entre aspas: `api."repos/get"`. Se o caminho não existir, o erro sugere o mais próximo, mesmo com outro nome entre chaves, com o valor já no lugar ou com o prefixo de `servers`
- Os corpos de uma operação também são formas: `api.createOrder.request` e `api.createOrder.response.201`, mesmo que o contrato não dê um nome a eles. O pedido não exige nem cria os campos `readOnly`, e a resposta recusa os `writeOnly`
- `soyyo list openapi.yaml` mostra cada operação de um contrato como um passo pronto para copiar, com o que ela precisa: `path`, corpo, autenticação e parâmetros obrigatórios. `--match` escolhe pelo nome, pelo caminho ou pelo resumo, e vale também para cenários. No MCP, `soyyo_list` faz o mesmo
- Em um passo de um contrato, uma lista ou um objeto em `query` vai do jeito que o contrato diz (`style` e `explode`)
- Quando a API recusa um passo de um contrato que devia dar certo, a dica diz o que o contrato sabe: o campo obrigatório que não foi enviado, o nome ou o tipo errado, a autenticação que falta em um 401, o prefixo de `servers` que o `url` não tem em um 404 ou um redirecionamento seguido sem querer. O pedido continua sem ser conferido
- `exact` aceita uma soma de formas, como em `exact(api.Order & { status: "paid" })`, e um esquema com `allOf`, `oneOf` ou condições: recusa só os campos de que nenhuma parte fala
- Esquemas e contratos também podem ser em YAML, com os erros na linha do arquivo original
- Editores: sugestões, ajuda e "ir até a definição" para o que vem de um JSON Schema ou de um contrato. Renomear um nome dele é recusado, com o motivo, e mover o arquivo corrige os `use`
- Editores: depois de `api.`, as operações do contrato, com o passo pronto; em `path` e `query`, os nomes que ele declara; e em `r.body.`, os campos da resposta que ele promete, sem precisar de `expect`
- Editores: dentro de `fake(Pedido, { })`, aparecem os campos que a forma tem
- Editores: depois de `pedido.`, aparecem os campos do valor, em qualquer nível, com a ajuda e a definição de cada um. Vale para o que vem de `fake`, para os dados de um `for`, para um item de lista, como `itens[0].`, e para `r.body.`, quando o `expect` do passo descreve o `body`
- Editores: em `r is { }`, `pedido & { }` e `pedido + { }`, aparecem os campos do valor ou da forma ao lado; em `auth`, `tls`, `properties` e nas opções de `check_digits`, os nomes que valem ali; e, depois de um valor, `is`, `in` ou `for`
- VS Code: `soyyo.path` aceita também um comando inteiro, em uma lista, como `["mise", "exec", "--", "soyyo"]`. Vale para o servidor de linguagem e para o botão de rodar
- Uma forma pode citar a si mesma, como em `let Categoria = { nome: string, filhas: [...Categoria] }`, para categorias, comentários, menus e pastas. Duas formas também podem citar uma à outra, em qualquer ordem. A falha mostra o caminho inteiro, `fake` para depois de poucos níveis, e `soyyo check` acusa uma forma que nunca terminaria
- Um nome usado antes da sua definição diz em que linha ela está, em vez de "não foi definido"
- Em `Endereco | null`, a falha mostra o campo errado dentro do endereço, e não a forma e o valor inteiros

**Correções:**

- A lista dos passos mais lentos mostra o nome real do caso mais lento de um `for`, com o que varia em destaque, e não `${campo}`. Na comparação com `--baseline` e nas tabelas do HTML, que somam os casos, aparece `<campo>`. O nome guardado no JSON não muda
- Os erros sublinham o texto entre aspas inteiro, e não só a primeira aspa
- Cores do terminal mais legíveis em fundo claro e escuro: a resposta de um passo que falhou, as dicas e o comando para repetir usam a cor normal do texto, e o nome da suite fica mais discreto
- Editores: em um arquivo com componentes, a ajuda nas opções de `suite` dava erro
- Editores: depois de `...`, como em `[...Pedido]`, voltam as sugestões, a ajuda e o "ir até a definição"
- `fake` podia travar em uma forma com muitas alternativas que se contradizem, como uma condição para cada valor de `type`. Agora descarta cedo as combinações que não servem e, se não achar um valor, dá erro

## 0.7.0 (2026-12-29)

**Pode pedir uma mudança nos seus arquivos:**

- `secret(login.body)`, com um objeto ou uma lista inteira, agora é erro: escondia só o texto do conjunto, e cada campo continuava aparecendo. Marque cada segredo, como em `expect { body.token: secret(string) }`
- Bancos mais antigos que PostgreSQL 15, MySQL 8.0 e MariaDB 10.11 deixam de ter suporte: podem continuar funcionando, mas as bibliotecas de conexão não são mais testadas com eles
- PostgreSQL com `sslmode=verify-ca` e sem certificado raiz agora também confere o nome do servidor. Se a conexão passar a falhar, indique o certificado com `sslrootcert`

**Novidades:**

- `secret` aceita uma forma, como em `expect { body.token: secret(string) }`: confere o valor que chega e o esconde, mesmo se o passo falhar. Se o campo não vier onde a forma espera, a falha mostra só os nomes e os tipos dos campos
- `fake(forma)` cria dados de teste a partir das mesmas formas que conferem os resultados: tipos, faixas, tamanhos, regex, listas e objetos. O segundo argumento fixa campos em qualquer nível, `absent` retira um e `exact` substitui um objeto. `soyyo check` aponta campos que a forma não tem
- `one_of(lista)`: qualquer item de uma lista, que pode vir de um arquivo ou de uma resposta
- `format("###.###.###-##", x)`: põe pontuação em um texto; com uma forma, confere e gera
- `check_digits(forma, { mod, digits, weights })`: textos com dígito verificador, como CPF, CNPJ, EAN e IMEI
- `--seed` repete os dados sorteados de outra execução, inclusive os de `uuid`, `random_int` e `random_string`. A falha mostra o comando pronto, e os relatórios trazem a semente. No MCP, `soyyo_run` aceita `seed`
- `now(24h)` e `now(-1h)`: data e hora relativas ao momento da execução, como em `datetime & >now() & <now(60 * 24h)`
- Editores: renomear variáveis, componentes, parâmetros, módulos e campos em todos os arquivos. Um campo segue os dados, como de `let Pedido = { id: int }` até `r.body.id`. Se o nome novo mudar o sentido de algo, nada é trocado e o editor diz onde
- Editores: renomear ou mover um arquivo ou uma pasta corrige os caminhos de `use`, `file(...)`, `proto` e `multipart`
- Exemplo `18-fake-data`, com `lib/br.soyyo` (CPF, CNPJ, PIS, Renavam, CEP, placa, celular) e `lib/codes.soyyo` (EAN, ISBN, IMEI) prontos para copiar

**Correções:**

- Editores: erros já corrigidos continuavam na lista de problemas, principalmente com um agente de IA mudando os arquivos. Vinham das cópias antigas abertas para comparar versões, de arquivos apagados com a aba aberta e de módulos fechados sem salvar
- Editores: o servidor pede para ser avisado quando um `.soyyo` muda no disco. Antes, só o VS Code avisava
- `rabbitmq` e `grpc` em uma porta de outro serviço às vezes mostravam só o erro da rede, como `broken pipe`, sem dizer para conferir a porta
- Conexões com PostgreSQL, MySQL e SQLite atualizadas, com correções de segurança: pgx 5.14.1, go-sql-driver/mysql 1.11.0 e modernc.org/sqlite 1.64.0
- `60 * 24h` funciona como `24h * 60`
- Comparar duas datas com hora usa o instante, e não o texto: `"2026-12-29T10:00:00-03:00" > "2026-12-29T12:00:00Z"` agora é verdadeiro
- `secret(string)` escondia a palavra "string" em vez do valor, e `secret(null)`, a palavra "null"
- Registrar muitos segredos diferentes ficou rápido: 3.000 levavam 2,7 s e agora levam 17 ms. Pesava em testes de carga com um login por repetição
- `soyyo check` e `soyyo run` avisam quando um segredo tem menos de 3 caracteres e por isso não é escondido
- **Segurança:** um segredo escrito direto em `cmd`, `query` ou na descrição de um passo aparecia em "Passos mais lentos", no JSON e na telemetria. Só nesses passos, a primeira comparação com `--baseline` não reconhece a execução anterior
- **Segurança:** um segredo no ponto em que um texto longo é cortado aparecia pela metade no terminal, nos relatórios e na telemetria; agora o pedaço também vira `***`, mesmo se `secret(...)` só vier depois

## 0.6.0 (2026-12-28)

**Pode pedir uma mudança nos seus arquivos:**

- `soyyo fmt` arruma as vírgulas: nenhuma onde a quebra de linha já separa os campos, nem depois do último item em uma linha; em listas de várias linhas, uma em cada item. `fmt --check` pode reprovar arquivos que antes passavam: rode `soyyo fmt` uma vez
- Duas vírgulas seguidas em um objeto ou bloco agora são erro, como já eram em listas; o editor retira com um clique

**Novidades:**

- Ação `grpc`: chama métodos sem gerar código, pela reflexão do servidor ou por arquivos `.proto`. Aceita fluxos do servidor, `grpcs://` e certificados. O binário cresce cerca de 3,5 MB
- `http` aceita `tls: { ca, cert, key }`: autoridade própria e certificado de cliente (mTLS), em texto PEM. A chave nunca aparece em mensagens e relatórios
- Cada falha de certificado tem a dica do que fazer: autoridade desconhecida, nome errado, certificado expirado, servidor que pede certificado de cliente ou que não fala TLS
- O editor sugere caminhos em `file`, em `proto` e depois de `@` em `multipart`
- `use` sem a extensão ou que aponta para uma pasta sugere o arquivo certo
- Exemplo `16-fixtures`: carrega tabelas e dados de arquivos `.sql` com `script` e `file`, com um banco só para cada cenário
- Site em inglês e português, com sete lições, receitas, o guia, a referência e um comparativo com outras ferramentas: https://soyyo-lang.github.io/soyyo/

**Correções:**

- Um `]` ou `)` sobrando travava o Soyyo e o editor; agora é um erro como os outros
- `--otel` funciona com destinos que só recebem traces, como o Jaeger, sem aviso de erro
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
