# Comparativo com outras ferramentas

Todas as ferramentas daqui são boas em alguma coisa, e para alguns projetos uma delas é melhor que o Soyyo. Esta página quer ajudar você a escolher, não ganhar a disputa.

::: info Como esta página foi feita
Ela foi escrita pelo projeto Soyyo, em dezembro de 2026, a partir da documentação oficial de cada ferramenta, com os links abaixo. O código do exemplo lado a lado foi executado nas três. Ferramentas mudam: se algo aqui estiver errado ou velho, use o link no fim da página para corrigir.
:::

## Resposta rápida

| Se você... | Veja |
|---|---|
| só testa HTTP e quer o arquivo mais simples possível | **Hurl** |
| quer explorar uma API clicando, e compartilhar com o time | **Postman** ou **Bruno** |
| precisa saber quantos usuários o sistema aguenta | **k6** |
| já vive em Java, ou também precisa de mocks | **Karate** |
| precisa de SMTP, IMAP, SSH ou MQTT hoje, em YAML | **Venom** |
| tem um contrato OpenAPI, e quer que todo teste o siga | **Soyyo** |
| escreve testes com um assistente de IA, e quer que ele confira o próprio trabalho | **Soyyo**, **k6** ou **Bruno** |
| testa um serviço **e** o que ele faz com bancos e filas, em um arquivo fácil de ler | **Soyyo** |

## Visão geral

| Ferramenta | Você escreve | Você instala | Fala com, sem extras | Em paralelo |
|---|---|---|---|---|
| **Soyyo** | uma linguagem própria | um binário | HTTP, gRPC, SQL, MongoDB, Redis, Kafka, RabbitMQ, TCP, comandos | os cenários, por padrão |
| [Venom](https://github.com/ovh/venom) | YAML | um binário | HTTP, gRPC, SQL, Redis, Kafka, RabbitMQ, AMQP, MQTT, SMTP, IMAP, SSH, web, comandos | os casos de uma suite rodam [em sequência](https://github.com/ovh/venom) |
| [Hurl](https://hurl.dev) | um formato de texto próprio | um binário | HTTP, inclusive GraphQL e SOAP | os arquivos, [com `--test`](https://hurl.dev/docs/manual.html) |
| [Karate](https://docs.karatelabs.io) | Gherkin | [Java 21](https://docs.karatelabs.io/getting-started/install-dependencies/) | HTTP, GraphQL; bancos [por meio de Java](https://github.com/karatelabs/karate-examples); Kafka [com uma licença](https://github.com/karatelabs/karate-addons/blob/main/karate-kafka/README.md) | sim, [por threads](https://docs.karatelabs.io/getting-started/standalone-execution/) |
| [Postman](https://learning.postman.com/docs/postman-cli/postman-cli-run-collection) | coleções e JavaScript | aplicativo, e uma CLI para o CI | HTTP; na CLI, gRPC, GraphQL e Kafka [nos planos pagos](https://learning.postman.com/docs/postman-cli/postman-cli-run-collection) | — |
| [Bruno](https://docs.usebruno.com) | coleções em arquivos de texto, e JavaScript | aplicativo, e uma CLI em [Node.js](https://www.npmjs.com/package/@usebruno/cli) | HTTP, GraphQL, gRPC, WebSocket, SOAP | as requisições, [com `--parallel`](https://docs.usebruno.com/bru-cli/commandOptions) |
| [k6](https://grafana.com/docs/k6/latest/) | JavaScript | um binário | HTTP, WebSocket, gRPC; SQL, Kafka e Redis [com extensões](https://grafana.com/docs/k6/latest/using-k6/protocols/) | usuários virtuais: é para isso que ele existe |

Um traço quer dizer que não encontramos isso na documentação.

## O mesmo teste em três ferramentas

Criar um pedido; esperar status 201, uma resposta em menos de meio segundo, um id e o status `new`.

**Soyyo**

```soyyo
scenario "cria um pedido" {
  http {
    post: "http://127.0.0.1:8099/orders"
    auth: { bearer: "tok-ana" }
    body: { item: "book", quantity: 2 }
    expect { status: 201, time: <500ms, body: { id: >0, status: "new" } }
  }
}
```

**Hurl**

```
POST http://127.0.0.1:8099/orders
Authorization: Bearer tok-ana
{ "item": "book", "quantity": 2 }

HTTP 201
[Asserts]
duration < 500
jsonpath "$.id" > 0
jsonpath "$.status" == "new"
```

**Venom**

```yaml
name: Pedidos
testcases:
- name: cria um pedido
  steps:
  - type: http
    method: POST
    url: http://127.0.0.1:8099/orders
    headers:
      Authorization: Bearer tok-ana
      Content-Type: application/json
    body: '{"item": "book", "quantity": 2}'
    assertions:
    - result.statuscode ShouldEqual 201
    - result.timeseconds ShouldBeLessThan 0.5
    - result.bodyjson.id ShouldBeGreaterThan 0
    - result.bodyjson.status ShouldEqual new
```

Para um único pedido HTTP, o Hurl é o mais curto que dá para ser. A diferença aparece quando o teste precisa entrar uma vez, esperar um pagamento, olhar no banco e limpar: no Soyyo, isso são os [componentes](/pt-BR/learn/reuse), o [`eventually`](/pt-BR/learn/wait) e o [`after`](/pt-BR/learn/reuse).

## Com um contrato OpenAPI

Várias ferramentas sabem começar por um contrato. O que muda é o que acontece depois: se o teste continua seguindo o contrato.

| Ferramenta | O que faz com o contrato | Confere as respostas com ele |
|---|---|---|
| **Soyyo** | lê o arquivo a cada execução; cada operação é um passo | sempre: status, `content-type` e corpo |
| Venom | — | — |
| Hurl | uma ferramenta da comunidade [cria os arquivos](https://lib.rs/crates/openapi-to-hurl) | nos arquivos que ela cria |
| Karate | — | — |
| Postman | [cria uma coleção](https://learning.postman.com/docs/design-apis/specifications/generate-collections), com uma requisição para cada operação | com o [Portman](https://classic.yarnpkg.com/en/package/@apideck/portman), outro projeto |
| Bruno | [cria uma coleção](https://docs.usebruno.com/open-api/importOAS) e a [atualiza](https://docs.usebruno.com/open-api/openapi-sync) quando o contrato muda | — |
| k6 | uma ferramenta oficial [cria um cliente em TypeScript](https://grafana.com/docs/k6/latest/using-k6/test-authoring/create-test-script-using-openapi/) | — |

- **Melhor nas outras:** o Postman e o Bruno transformam o contrato em uma coleção, para clicar e explorar. No Soyyo, o `soyyo list` mostra um passo pronto para cada operação, mas é texto: você copia os que quer testar.
- **Melhor no Soyyo:** nada é gerado, então nada fica velho. Se a API responder algo que o contrato não promete, o teste falha e mostra a linha do contrato. Veja [Teste a partir do seu contrato OpenAPI](/pt-BR/openapi).
- **Vale usar junto:** o [Schemathesis](https://schemathesis.readthedocs.io/en/stable/explanations/data-generation/) faz outro trabalho. Ele cria centenas de requisições a partir de um esquema OpenAPI ou GraphQL, atrás de falhas em que ninguém pensou. Funciona bem ao lado de testes escritos à mão.

## Dados de teste

Quase todas estas ferramentas sabem inventar um valor. O que muda é de onde ele vem, e o que acontece quando um teste falha por causa dele.

| Ferramenta | Cria | Repete os mesmos dados |
|---|---|---|
| **Soyyo** | objetos inteiros, a partir da forma que confere a resposta | `--seed`; a falha mostra o comando |
| Venom | [letras e dígitos aleatórios](https://github.com/ovh/venom) | — |
| Hurl | [um UUID e a data atual](https://hurl.dev/docs/templates.html) | — |
| Karate | [nomes, e-mails e números](https://github.com/karatelabs/karate-v2/blob/main/docs/MIGRATION_GUIDE.md), com `karate.faker` | — |
| Postman | [valores realistas de muitos tipos](https://learning.postman.com/docs/tests-and-scripts/write-scripts/variables-list/), da biblioteca Faker | — |
| Bruno | [valores realistas de muitos tipos](https://docs.usebruno.com/testing/script/dynamic-variables), da biblioteca Faker | — |
| k6 | [valores realistas de muitos tipos](https://faker.x.k6.io/classes/Faker.html), com uma extensão | uma semente, dada no script |

Nas outras, você escolhe um gerador para cada campo e descreve os mesmos campos de novo para conferir a resposta. No Soyyo, a regra é escrita uma vez:

```soyyo
let Cliente = { nome: string & len(>2 & <40), email: email, idade: int & >=18 & <=90 }

scenario "a mesma regra, nos dois sentidos" {
  let cliente = fake(Cliente)  # cria
  check cliente is Cliente  # confere
  check fake(Cliente, { idade: 17 }).idade == 17  # errado de propósito, só onde você diz
}
```

- **Melhor nas outras:** dados com cara de verdade. Postman, Bruno e k6 têm nomes, endereços e muito mais, e o Karate tem nomes e e-mails; no Soyyo, uma `string` é só uma sequência de letras, a não ser que você dê uma lista com [`one_of`](/pt-BR/guide/fake-data).

## No editor e com IA

| Ferramenta | Ajuda no editor | Servidor MCP, para assistentes de IA |
|---|---|---|
| **Soyyo** | servidor de linguagem dentro do binário, para qualquer editor com LSP; extensões para VS Code e Zed | dentro do binário: `soyyo mcp` |
| Venom | [extensão da comunidade](https://github.com/Thiht/vscode-venom) para VS Code, com um esquema que completa e valida o YAML | — |
| Hurl | [servidor de linguagem da comunidade](https://docs.rs/hurl-lsp) | [da comunidade](https://glama.ai/mcp/servers/@Oungseik/openapi-hurl-mcp) |
| Karate | plugins oficiais para [VS Code](https://github.com/karatelabs/karate-vscode-extension) e [IntelliJ](https://github.com/karatelabs/intellij-plugin), com recursos pagos | [da comunidade](https://github.com/vspaswin/karate-mcp-server) |
| Postman | aplicativo próprio, e uma extensão para VS Code | [oficial](https://learning.postman.com/docs/developer/postman-mcp-server/), para gerenciar o que está na sua conta do Postman |
| Bruno | aplicativo próprio, e uma extensão para VS Code | [oficial](https://github.com/usebruno/bruno-mcp), instalado com npm |
| k6 | [tipos](https://grafana.com/docs/k6/latest/set-up/configure-your-code-editor/) que completam o código, e extensões para VS Code e IntelliJ | [oficial](https://grafana.com/docs/k6/latest/set-up/configure-ai-assistant): `k6 x mcp` |

Ou seja, o Soyyo não é o único com esses recursos. O que muda é como eles se encaixam: **o editor, o CI e o assistente usam o mesmo programa**.

- **Eles nunca discordam.** O erro sublinhado enquanto você digita é o mesmo que o `soyyo check` dá no CI, com o mesmo código e a mesma dica.
- **Nada a mais para instalar ou atualizar.** O servidor de linguagem e o servidor MCP têm a versão do seu `soyyo`, porque são o seu `soyyo`.
- **O editor conhece o seu teste, não só a sintaxe.** Ele completa os campos de cada ação, o resultado de um passo anterior e os componentes de outro arquivo, e leva até onde foram definidos.
- **O assistente pode conferir antes de responder.** Ele lê o guia, escreve um teste, valida sem rodar, corrige pelas dicas e só então executa. Com `--read-only`, ele nunca executa nada.

O que ainda falta: as extensões não estão nas lojas. Por enquanto, a do VS Code é um arquivo na [release](https://github.com/soyyo-lang/soyyo/releases), e a do Zed é instalada a partir do código. Veja [Editores e assistentes de IA](/pt-BR/editors).

## Uma por uma

### Venom

É a mais próxima do Soyyo no propósito, e a inspiração dele: suites com passos de vários tipos, em um binário.

- **Melhor no Venom:** mais tipos de passo, como MQTT, SMTP, IMAP, SSH e web; YAML puro, que todo editor conhece; anos de uso.
- **Melhor no Soyyo:** os erros aparecem [antes de rodar](/pt-BR/guide/messages), os cenários rodam em paralelo por padrão, uma forma descreve a resposta inteira em vez de uma asserção por linha, e também [cria os dados](#dados-de-teste), e a ajuda no editor e para assistentes de IA [vem no binário](#no-editor-e-com-ia).

### Hurl

- **Melhor no Hurl:** formato bem pequeno, próximo do próprio HTTP; HTTP/3; XPath para HTML e XML; verificação do certificado TLS; feito sobre a libcurl.
- **Melhor no Soyyo:** bancos, filas e comandos no mesmo teste; componentes, para não repetir passos; valores com nome e contas entre eles.

### Karate

- **Melhor no Karate:** projeto grande e maduro; mocks embutidos; os mesmos testes viram testes de carga com o Gatling; tudo o que Java faz está a uma chamada de distância.
- **Melhor no Soyyo:** nada para instalar além do binário, e bancos, Kafka e RabbitMQ sem escrever Java e sem licença.

### Postman e Bruno

São, antes de tudo, lugares para **explorar** uma API: você clica, olha a resposta e guarda a requisição. Os testes vêm depois, em JavaScript.

- **Melhor neles:** a interface gráfica, os dados de teste realistas, a documentação e o trabalho com quem não escreve código. O Bruno guarda tudo como arquivos de texto no seu repositório.
- **Melhor no Soyyo:** o arquivo é feito para ser lido e revisado como um teste, cobre o que está por trás da API, e [uma só forma](#dados-de-teste) cria os dados e confere a resposta.

Se você usa o **Newman**, saiba que [ele não recebe mais atualizações](https://learning.postman.com/docs/collections/using-newman-cli/command-line-integration-with-newman/): a Postman recomenda a CLI dela.

### k6

- **Melhor no k6:** carga. Rampas, milhares de usuários virtuais, execução distribuída e painéis.
- **Melhor no Soyyo:** conferir se as coisas estão **certas**. O Soyyo tem o [`perf`](/pt-BR/guide/performance) para notar que uma operação ficou mais lenta, mas não é um gerador de carga.

Os dois funcionam bem juntos: o Soyyo a cada push, o k6 antes de um grande lançamento.

## Quando não escolher o Soyyo

- **Você precisa de WebSocket, de um navegador ou de métodos gRPC que recebem um fluxo.** Ainda não há ação para eles. Um [plugin](/pt-BR/guide/plugins) ou o [`exec`](/pt-BR/reference/actions#exec) podem resolver, mas outra ferramenta será mais fácil.
- **Você quer uma interface gráfica.** Não há: o Soyyo vive no editor e no terminal.
- **Você precisa de algo com anos de estrada.** O Soyyo é novo, na versão 0.x: a linguagem ainda pode mudar, e a comunidade está começando.
- **O time não quer aprender uma linguagem.** Ela é pequena, mas é mais uma. YAML e JavaScript já são conhecidos.

## Vindo do Venom

| Venom | Soyyo |
|---|---|
| `testcases`, `steps` | [`scenario`](/pt-BR/guide/structure) e os passos dele |
| `vars`, `--var` | `var`, `--var` |
| `result.bodyjson.id ShouldEqual 1` | `expect { body.id: 1 }` |
| `ShouldBeGreaterThan 0`, `ShouldMatchRegex` | `>0`, `=~'regex'` |
| `ShouldNotExist` | `absent` |
| `vars` de um passo, com `from` | `let r = http { ... }`, e depois `r.body.id` |
| `retry` e `delay` | [`eventually` e `every`](/pt-BR/learn/wait) |
| `retry_if` | `while` |
| `range` | [`for`](/pt-BR/learn/cases) |
| `skip` | `when` |
| executores próprios, em `lib/` | [`component`](/pt-BR/learn/reuse) e `use` |
| `randAlpha`, `randNumeric` | [`fake`](/pt-BR/guide/fake-data), `random_string` |
| `secrets` | `secret(...)` |
| `tls_root_ca`, `tls_client_cert`, `tls_client_key` | [`tls: { ca, cert, key }`](/pt-BR/guide/https) |
| `dbfixtures` | [`sql` com `script` e `file`](/pt-BR/recipes#carregar-tabelas-e-dados-de-arquivos) |

No Venom, os casos de teste rodam em ordem, e um pode usar o que o anterior deixou. No Soyyo, eles rodam ao mesmo tempo. Na mudança, coloque os passos que dependem uns dos outros **no mesmo cenário**, ou use `serial: true` na suite enquanto adapta.

## Vindo do Hurl

| Hurl | Soyyo |
|---|---|
| cada requisição do arquivo | um passo, `http { ... }` |
| `HTTP 201` | `expect { status: 201 }` |
| `[Asserts]` com `jsonpath` | `expect { body: { ... } }` |
| `[Captures]` | `let r = http { ... }`, e depois `r.body.id` |
| <code v-pre>{{name}}</code>, `--variable` | `${name}`, `--var` |
| <code v-pre>{{newUuid}}</code>, <code v-pre>{{newDate}}</code> | `uuid()`, `now()`; para um corpo inteiro, [`fake`](/pt-BR/guide/fake-data) |
| `--secret` | `secret(env("NAME"))` |
| `--cacert`, `--cert`, `--key` | [`tls: { ca, cert, key }`](/pt-BR/guide/https) |
| `--retry` | [`eventually`](/pt-BR/learn/wait), só no passo que precisa |
| `[Multipart]` | `multipart: { file: "@dados.csv" }` |

Quer experimentar? Comece pelo [seu primeiro teste](/pt-BR/learn/first-test).
