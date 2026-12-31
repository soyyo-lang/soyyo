# A linguagem Soyyo

Arquivos `.soyyo` descrevem testes de integração. Três regras cobrem quase tudo:

1. `let nome = valor` dá nome a um valor.
2. `campo: valor` descreve qualquer coisa: requisição, corpo ou assertion.
3. `acao "descrição" { campos }` é um passo. A descrição é opcional.

Comentários começam com `#` ou `//`. Campos são separados por vírgula ou quebra de linha; os itens de uma lista, sempre por vírgula. Uma depois do último é aceita, e o `soyyo fmt` decide onde elas ficam.

```soyyo
suite "Pedidos" { tags: ["api"] }

var base = env("BASE_URL", "http://localhost:8080")

scenario "cria um pedido" {
  let pedido = http "cria" {
    post: "${base}/pedidos"
    body: { item: "livro", qtd: 2 }
    expect {
      status: 201
      time: <500ms
      body: { id: int & >0, situacao: "novo" | "pago" }
    }
  }
  check pedido.body.total == pedido.body.qtd * 10, "total errado"
}
```

## Estrutura de um arquivo

| Declaração | Para que serve |
|---|---|
| `suite "nome" { ... }` | nome e opções: `tags`, `serial`, `timeout`, `lock` |
| `use "lib/x.soyyo" as x` | importa componentes, `var` e `let` de outro arquivo |
| `var nome = padrão` | valor que `--var nome=...` pode trocar |
| `let nome = valor` | valor fixo ou forma reutilizável |
| `plugin nome = "./programa"` | cria uma ação a partir de um programa externo |
| `component nome(a, b = 1) { ... }` | passos reutilizáveis |
| `before { }` / `after { }` | uma vez por suite; os `let` do before valem em todos os cenários |
| `before each { }` / `after each { }` | em volta de cada cenário |
| `scenario "nome" { ... }` | um teste |

Um arquivo sem `scenario` é uma biblioteca: pode ser importado, mas não roda sozinho.

## Passos

Dentro de um bloco:

| Instrução | Efeito |
|---|---|
| `acao "descrição" { ... }` | executa |
| `let r = acao { ... }` | executa e guarda o resultado |
| `let x = valor` | guarda um valor |
| `check condição, "mensagem"` | compara valores entre si |
| `parallel { ... }` | roda as instruções ao mesmo tempo |
| `after { ... }` | agenda limpeza para o fim do cenário |
| `log "texto"` | aparece na saída |

Campos que todo passo aceita, inclusive chamadas a componentes:

- `expect`: a forma esperada do resultado
- `eventually: 5s`: tenta de novo até passar ou acabar o prazo; `every: 100ms` muda o intervalo (padrão 250ms)
- `while: { status: 503 }`: com `eventually`, só tenta de novo enquanto o resultado tiver esta forma
- `timeout: 2s`: limite de cada tentativa (padrão 30s)
- `when: condição`: pula o passo se for falsa

Por padrão, `eventually` tenta de novo depois de qualquer falha. Com `while`, um resultado que não vai mudar falha na hora, em vez de gastar o prazo:

```soyyo
scenario "espera o pagamento" {
  http {
    get: "http://localhost:8080/orders/1"
    eventually: 30s
    while: { body.status: "pending" | "processing" }
    expect { body.status: "paid" }
  }
}
```

Depois de cada tentativa: se `expect` passa, o passo termina; se não passa e o resultado casa com `while`, tenta de novo; senão, falha. Quando não há resultado, como em uma conexão recusada, continua tentando. Cuidado com `eventually` em pedidos que criam algo: se a resposta se perde depois de o serviço fazer o trabalho, a próxima tentativa faz de novo.

Repetição de um passo: `http "apaga ${id}" for id in [1, 2] { ... }`. O resultado é uma lista.

O primeiro passo que falha encerra o cenário. Um `expect` mostra todas as diferenças de uma vez.

**Padrões que evitam testes que passam por engano:** sem `expect.status`, `http` exige status < 400; sem `expect.code`, `exec` exige código 0.

## HTTPS e certificados

Com um certificado público não é preciso fazer nada. Para um serviço interno, diga qual autoridade emitiu o certificado dele; se ele pergunta quem está chamando (mTLS), acrescente o seu:

```soyyo
scenario "chama um serviço interno" {
  http {
    get: "https://pedidos.interno/health"
    tls: {
      ca: file("certs/ca.pem")
      cert: file("certs/cliente.pem")
      key: secret(file("certs/cliente.key"))
    }
  }
}
```

| Campo | O que é |
|---|---|
| `ca` | uma autoridade em que confiar, além das do sistema |
| `cert` | o certificado que identifica o cliente |
| `key` | a chave dele, sem senha; pode faltar se estiver no mesmo texto de `cert` |

Todos são texto PEM, não caminhos: leia um arquivo com `file(...)`, ou uma variável do CI com `env(...)`. A chave nunca aparece em mensagens e relatórios.

Para usar os mesmos certificados em vários passos, guarde em um `let`: `let interno = { ca: file("certs/ca.pem") }`, e depois `tls: interno`.

`insecure: true` desliga a verificação do servidor. Prefira `ca`: com ele, o teste também percebe um certificado expirado ou com o nome errado.

## Bancos de dados

`sql` funciona com PostgreSQL, MySQL e SQLite. O começo de `url` escolhe o banco:

| url | Banco | Args |
|---|---|---|
| `postgres://usuario:senha@host:5432/banco` | PostgreSQL | `$1`, `$2` |
| `mysql://usuario:senha@host:3306/banco` | MySQL e MariaDB | `?` |
| `sqlite:app.db`, `sqlite:///pasta/app.db` | SQLite; caminho relativo parte da pasta do arquivo `.soyyo` | `?` |
| `sqlite::memory:` | SQLite em memória; cada cenário tem o seu, que começa vazio | `?` |

O que vem depois de `?` vai para o driver, como em `?sslmode=disable` ou `?_pragma=foreign_keys(1)`.

```soyyo
scenario "guarda o pedido" {
  let db = "sqlite::memory:"
  sql { url: db, script: "create table orders (id integer primary key, data json); create table log (at datetime)" }
  sql {
    url: db
    query: "insert into orders (data) values (?) returning id"
    args: [{ item: "book" }]
    expect { affected: 1, rows: [{ id: 1 }] }
  }
  sql { url: db, query: "select * from orders", expect { rows: [{ data.item: "book" }] } }
}
```

As linhas têm os mesmos tipos em todos os bancos: números, textos, `null`, colunas JSON como objetos e datas como texto que casa com `datetime`, em UTC. Restam três diferenças: o MySQL devolve 0 e 1 para booleanos, colunas binárias vêm como `\x00ff`, e arrays do PostgreSQL vêm como texto, como `{a,b}`. `query` roda um comando; `script` roda vários e não recebe `args`. Uma transação ou um `set` em um passo termina com ele.

## gRPC

```soyyo
scenario "cria um pedido" {
  grpc "cria" {
    url: "grpc://localhost:9090"
    call: "shop.v1.Orders/Create"
    headers: { authorization: "Bearer ${secret(env("TOKEN", "tok"))}" }
    body: { item: "book", quantity: 2 }
    expect { body: { id: >0, status: "NEW", created_at: datetime } }
  }
  grpc "pedido desconhecido" {
    url: "grpc://localhost:9090"
    call: "shop.v1.Orders/Get"
    body: { id: 999 }
    expect { status: "NOT_FOUND" }
  }
}
```

Não há código para gerar. As mensagens vêm do servidor, se a **reflexão** estiver ligada, ou dos arquivos `.proto`:

| Campo | O que é |
|---|---|
| `url` | `grpc://` sem criptografia, `grpcs://` com TLS; os certificados vão em `tls`, como no `http` |
| `call` | pacote, serviço e método: `"shop.v1.Orders/Create"` |
| `proto` | `"api/orders.proto"`, para um servidor sem reflexão. Em uma lista, uma pasta é mais um lugar para procurar imports: `["api/orders.proto", "third_party"]` |
| `count` | em um fluxo, quantas mensagens esperar; sem ele, espera o servidor encerrar |

- **Status:** o nome do código, como `"NOT_FOUND"`. Sem `expect.status`, o passo exige `"OK"`. O texto do erro fica em `message`.
- **Fluxos do servidor:** as respostas ficam em `messages`, não em `body`. Um fluxo que nunca acaba precisa de `count`.
- **Valores:** os nomes são os do `.proto`. Enums são textos, `bytes` vem em base64, `Timestamp` casa com `datetime`, e `Duration` se compara com `5s`. Um campo que não veio e tem presença (`optional`, mensagens, `oneof`) é `absent`; os outros vêm com zero ou vazios.

Métodos que recebem um fluxo ainda não são aceitos.

## MongoDB

```soyyo
scenario "salva o pedido" {
  let db = "mongodb://localhost:27017/shop"

  let r = mongo { url: db, insert: "orders", docs: [{ number: 7, status: "new", at: { "$date": now() } }] }
  after { mongo { url: db, delete: "orders", filter: { number: 7 } } }
  mongo { url: db, update: "orders", filter: { _id: { "$oid": r.ids[0] } }, set: { status: "paid" } }
  mongo "encontra" {
    url: db
    find: "orders"
    filter: { number: 7 }
    expect { docs: [{ status: "paid", at: datetime }] }
  }
}
```

| Campo | O que faz | Resultado |
|---|---|---|
| `find` | busca com `filter`, `sort`, `limit` e `fields` | `docs`, `count` |
| `insert` | grava `docs` | `ids`, `affected` |
| `update` | altera todos os documentos que casam com `filter`, com `set` ou, para operadores, `change: { "$inc": { total: 1 } }` | `affected` |
| `delete` | apaga todos os documentos que casam com `filter` | `affected` |
| `aggregate` | roda um `pipeline` | `docs`, `count` |
| `command` | qualquer outro comando, como `{ dropDatabase: 1 }` | `result` |

- O banco faz parte de `url`, e é obrigatório.
- Nos resultados, ids e datas viram texto. No que você envia, diga o tipo: `{ "$oid": id }`, `{ "$date": now() }`, `{ "$numberDecimal": "12.50" }`. Um texto nunca casa com um id ou uma data.
- Para um campo dentro de um objeto, use aspas: `filter: { "address.city": "Recife" }`. Sem elas, o MongoDB compara o objeto inteiro.
- `update` e `delete` exigem `filter`; `filter: {}` quer dizer a coleção inteira.

## Mensagens no Kafka

`kafka` publica com `produce`, ou espera mensagens com `consume`:

```soyyo
scenario "avisa que o pedido foi pago" {
  let broker = "kafka://localhost:9092"
  let id = uuid()

  http { post: "http://localhost:8080/orders", body: { id: id } }

  kafka "o evento chegou" {
    url: broker
    consume: "orders"
    where: { key: id }
    timeout: 10s
    expect { messages: [{ value: { status: "paid" } }] }
  }
  kafka "publica" { url: broker, produce: "payments", key: id, value: { id: id, ok: true } }
}
```

- `consume` vê o que foi publicado desde o começo do cenário, mesmo antes do passo. `from: "start"` lê o tópico inteiro.
- `where` é uma forma: só contam as mensagens que casam. Use um id do teste, para cenários em paralelo não se misturarem.
- Ele espera `count` mensagens (padrão 1) até `timeout`. `count: 0` exige que nenhuma chegue, e sempre espera o `timeout` inteiro: use um curto.
- A leitura não usa grupo de consumo: não tira mensagens da aplicação.
- `url` é `host:9092,outro:9092`, uma lista, ou `kafka://usuario:senha@host:9092?tls=true&sasl=scram-sha-256`. `sasl` é `plain` (padrão), `scram-sha-256` ou `scram-sha-512`; `tls` é `true` ou `skip-verify`.
- `value` é o JSON interpretado, ou texto. Mensagens Avro e Protobuf vêm como `\x00ff`.

## Mensagens no RabbitMQ

Uma mensagem publicada antes de existir uma fila se perde, então o teste precisa escutar antes de provocar a mensagem:

```soyyo
scenario "avisa que o pedido foi pago" {
  let url = "amqp://guest:guest@localhost:5672"
  let id = uuid()

  let events = rabbitmq "escuta" { url: url, listen: "orders", key: "order.*" }
  http { post: "http://localhost:8080/orders", body: { id: id } }

  rabbitmq "o evento chegou" {
    url: url
    consume: events.queue
    where: { value.id: id }
    timeout: 10s
    expect { messages: [{ key: "order.paid", value: { status: "paid" } }] }
  }
  rabbitmq "publica" { url: url, publish: "orders", key: "order.shipped", value: { id: id } }
  rabbitmq "pede um trabalho" { url: url, send: "jobs", value: { id: id } }
}
```

- `listen` cria uma fila temporária ligada à exchange, só para este cenário, e dá o nome dela em `queue`. `key` aceita uma chave ou uma lista, com `*` e `#` em exchanges topic; o padrão é `#`. No `before`, a fila serve à suite inteira.
- `consume` espera `count` mensagens (padrão 1) que casem com `where`, até `timeout`. `count: 0` exige que nenhuma chegue, e espera o `timeout` inteiro.
- Em uma fila da aplicação, `consume` **tira** as mensagens que casam; as outras voltam para ela. Para só observar, use `listen`.
- `publish` envia a uma exchange, e `send` direto a uma fila. Se nenhuma fila recebe a mensagem, o passo falha: o RabbitMQ a descartaria em silêncio.
- Fora a fila de `listen`, nada é criado: exchange ou fila que não existe é erro.
- `properties` tem `content_type`, `correlation_id`, `reply_to`, `message_id`, `type`, `app_id`, `expiration` e `priority`.
- `url` é `amqp://usuario:senha@host:5672/vhost`, ou `amqps://` para TLS.

## Assertions

Escreva a forma do resultado. Um valor exato é só a forma mais restrita.

| Forma | Aceita |
|---|---|
| `201`, `"livro"`, `true`, `null` | exatamente isso |
| `>0`, `<=500ms`, `!=""` | comparação |
| `=~'^PED-\d+$'`, `!~'erro'` | regex, casa ou não casa |
| `int`, `string`, `uuid`, `datetime`... | tipo ou formato |
| `int & >0 & <100` | todas as condições |
| `"novo" \| "pago"` | qualquer uma |
| `!"cancelado"` | tudo menos isso |
| `{ a: int }` | objeto com esses campos; campos extras são aceitos |
| `{ a?: int }` | campo opcional |
| `{ a: absent }` | o campo não pode existir |
| `exact({ a: int })` | recusa campos extras, neste nível do objeto |
| `[1, 2]` | exatamente esses itens |
| `[...int]` | lista de qualquer tamanho, todos int |
| `[1, ...]` | começa com 1 |
| `contains({ id: 3 })` | algum item casa; em texto, contém o trecho |
| `len(>2)` | tamanho |
| `one_of(lista)` | qualquer item de uma lista, de um arquivo ou de uma resposta |
| `format("###-##", string)` | um texto com esta pontuação |
| `secret(string)` | o mesmo que a forma de dentro, e esconde o valor |

Caminhos com ponto evitam aninhar: `body.itens.0.id: 7`. Chaves com hífen precisam de aspas: `"content-type": =~"json"`.

Duas datas com hora são comparadas pelo momento, e não como texto, então fusos diferentes funcionam: `vence_em: >now()`.

Formas são valores: dê nome com `let`, junte com `+`, use `is` dentro de um `check`.

```soyyo
let Pedido = { id: int & >0, total: >=0 }

scenario "formas" {
  let r = { id: 1, total: 10, item: "livro" }
  check r is Pedido
  check r is Pedido + { item: string }
}
```

Uma forma pode citar a si mesma, para dados que se repetem dentro deles mesmos, em qualquer profundidade. Também pode citar outra que a cite de volta, em qualquer ordem:

```soyyo
let Categoria = { nome: string, filhas: [...Categoria] }
let Comentario = { texto: string, resposta: Comentario | null }

scenario "categorias dentro de categorias" {
  let livros = { nome: "Livros", filhas: [{ nome: "Ficção", filhas: [{ nome: "Terror", filhas: [] }] }] }
  check livros is Categoria
  check fake(Comentario) is Comentario
}
```

É preciso haver onde parar: uma lista que pode ser vazia, `| null` ou um campo opcional. `fake` cria poucos níveis e para.

## Dados falsos

`fake(forma)` é o contrário de `is`: cria um valor que a forma aceita. A mesma forma cria o pedido e confere a resposta.

```soyyo
let Endereco = { cidade: string, cep: =~'^\d{5}-\d{3}$' }
let Cliente = { nome: string & len(>2 & <40), email: email, idade: int & >=18 & <=90, endereco: Endereco }

scenario "recusa um cliente sem ${c.nome}" for c in [
  { nome: "e-mail", sem: { email: absent } },
  { nome: "CEP", sem: { endereco: { cep: absent } } },
] {
  http {
    post: "http://localhost:8080/customers"
    body: fake(Cliente, c.sem)
    expect { status: 422 }
  }
}
```

O segundo argumento fixa campos, em qualquer nível. O que você escreve ali não é conferido contra a forma, então pode ser inválido de propósito:

| No segundo argumento | Resultado |
|---|---|
| um campo não citado | é gerado |
| um valor, inclusive `null` | é usado como está |
| uma forma, como `int & >100` | gera por ela |
| `{ ... }` | junta com o objeto gerado |
| `exact({ ... })` | substitui o objeto inteiro |
| `absent` | o campo não existe |

Se o valor importa para o teste, diga na forma ou no segundo argumento. Sem um limite, `string` tem 8 letras, `int` e `number` vão de 1 a 1000, as datas são do último ano e `[...T]` tem de 1 a 3 itens. Um `int` se repete cedo: para um id único, use `uuid` ou uma faixa larga.

Datas quase sempre precisam de um limite: sem ele, um nascimento seria de um bebê, e um vencimento já teria passado. `now(deslocamento)` dá um momento relativo à execução, então o teste não vence:

```soyyo
let Pagamento = {
  pagador: { nascimento: date & >="1950-01-01" & <="2007-12-31" }
  vence_em: datetime & >now() & <now(60 * 24h)  # nos próximos 60 dias
}

scenario "datas que fazem sentido" {
  let pagamento = fake(Pagamento)

  check pagamento is Pagamento
  check pagamento.vence_em > now(-1h)
}
```

- `one_of(lista)` aceita qualquer item de uma lista, como em `one_of(json(file("cidades.json")))`.
- `format("###-##", x)` põe pontuação em um texto. Com uma forma, confere e gera.
- `check_digits(forma, { mod: 11, digits: 2, weights: [...] })` é um texto seguido dos dígitos verificadores. Os pesos vão da direita para a esquerda e se repetem; `sum: "digits"` é o algoritmo de Luhn. Os exemplos têm formas prontas para documentos brasileiros, EAN, ISBN e IMEI.

Cada execução cria dados novos. Quando um cenário que usa dados sorteados falha, a falha mostra o comando que o repete, como `soyyo run pedidos.soyyo:12 --seed k3f9x2m7qa@2026-12-29`. A semente também repete `uuid()`, `random_int` e `random_string`, mas não `now()`. O que a primeira execução deixou em um banco pode colidir com os dados repetidos. Se você usou `--var`, repita também.

Um `fake` em um `let` fora dos cenários roda uma vez, e todos os cenários veem o mesmo valor.

## JSON Schema e OpenAPI

Se a equipe já tem um JSON Schema, traga-o com `use`. Ele vira uma forma como as outras: o nome do módulo é o esquema inteiro, e depois do ponto vem uma definição de `$defs` ou `definitions`.

```soyyo
use "schemas/pedido.json" as pedido

scenario "cria um pedido" {
  let novo = fake(pedido.Novo, { quantidade: 2 })

  http {
    post: "http://localhost:8080/pedidos"
    body: novo
    expect { status: 201, body: pedido & { quantidade: 2 } }
  }
}
```

A falha mostra a linha do esquema e, quando a regra depende de outro campo, por que ela vale:

```
body.parcelas  schemas/pedido.json:14
  esperado  o campo, com qualquer valor
  obtido    (campo ausente; existem: id, quantidade, pagamento)
  dica      esta regra vale porque `pagamento` é "cartao"
```

- Valem as versões 4 a 2020-12, em arquivos `.json`, `.yaml` ou `.yml`. Um `$ref` pode apontar para o mesmo arquivo ou para outro no disco, mas nada é baixado da internet.
- Junte o que importa para o teste com `&`, como em `pedido & { status: "pago" }`.
- Um campo que o esquema não cita é aceito, a não ser com `"additionalProperties": false`. Um que não está em `required` pode faltar.
- O `format` é conferido em `uuid`, `email`, `date`, `date-time` e `uri`.
- `soyyo check` avisa do que não será conferido, como `unevaluatedProperties` e regex com `(?!...)`, de regras com o nome errado, como `requried`, e de definições com erro que nenhum teste usa.
- Em YAML, um valor como `1.10`, `null` ou `true` só é texto entre aspas. O `soyyo check` avisa quando ele não combina com o tipo.
- Um esquema gerado a partir do código da API muda junto com ela, inclusive com os erros. Ele confere o formato; o que a API devia fazer continua no `expect` e no `check`.

Um contrato OpenAPI funciona do mesmo jeito, e cada esquema dele é uma forma:

```soyyo
use "api/openapi.yaml" as api

scenario "paga um pedido" {
  http {
    post: "http://localhost:8080/pagamentos"
    body: fake(api.Payment, { type: "card" })
    expect { status: 201, body: api.Order & { status: "paid" } }
  }
}
```

- Valem o OpenAPI 3.0, 3.1 e 3.2 e o Swagger 2.0, em YAML ou JSON. Os parâmetros e as respostas de um contrato Swagger 2.0 precisam estar no próprio contrato; o `soyyo check` avisa quando estão em outro arquivo.
- O contrato não é uma forma: diga sempre qual esquema, como em `api.Order`. Um nome com hífen vai entre aspas: `api."order-item"`.
- `nullable` aceita `null`, `format: int32` confere a faixa e, com um `discriminator`, a falha fala só da alternativa que o campo escolhe.
- Um campo com `format: password` é um `secret`: o valor não aparece na saída nem nos relatórios.
- `readOnly` e `writeOnly` não mudam nada em `api.Order`: a forma tem todos os campos.

Também dá para chamar cada operação pelo `operationId`. O método e o caminho vêm do contrato, e a resposta é sempre conferida com ele:

```soyyo
use "api/openapi.yaml" as api

let base = "http://localhost:8080"

scenario "cria e lê um pedido" {
  let criado = api.createOrder {
    url: base
    body: fake(api.NewOrder, { quantity: 2 })
    expect { status: 201, body.status: "new" }
  }

  api.getOrder {
    url: base
    path: { id: criado.body.id }
    query: { details: true }
  }
}
```

- `soyyo list api/openapi.yaml` mostra cada operação como um passo pronto para copiar. `--match orders` escolhe pelo nome, pelo caminho ou pelo resumo.
- Sem um `operationId`, ou se preferir, use o método e o caminho, exatamente como estão no contrato: `api."GET /orders/{id}" { url: base, path: { id: 7 } }`. Um `operationId` que não é um nome simples também vai entre aspas, como em `api."orders/get"`.
- `url` é o endereço da API, sem o caminho. Se o contrato tem um prefixo em `servers`, como `/v1`, inclua: `url: "${base}/v1"`.
- `path` tem os valores que ficam entre chaves no caminho, e `query` só aceita o que o contrato declara. `soyyo check` aponta um nome errado, ou um valor que falta em `path`, sem chamar a API.
- Uma lista ou um objeto em `query` vai do jeito que o contrato diz, com `style` e `explode`. No `http`, um objeto ali é erro: escreva cada parte, como em `query: { "filter[status]": "new" }`.
- Os outros campos são os de `http`: `body`, `headers`, `auth`, `expect`, `eventually` e assim por diante. O resultado também é igual: `criado.body.id`, `criado.status`.
- Um status que o contrato não prevê, outro `content-type` ou um corpo que não se encaixa é uma falha, mesmo sem `expect`. Um campo `writeOnly` na resposta também.
- Um status de 400 para cima ainda precisa ser esperado, como em `http`: `expect { status: 404 }`. O corpo é então conferido com o que o contrato diz sobre o 404.
- Campos que o contrato não cita são aceitos. Para recusá-los, use `exact`: `expect { body: exact(api.Order) }`. Ele só olha o primeiro nível; em uma lista, vai em cada item: `[...exact(api.Order)]`. Para recusá-los em todos os passos, ponha `additionalProperties: false` no contrato.
- O pedido não é conferido, para você poder mandar um corpo errado de propósito. Para chamar algo que o contrato não tem, use `http`.
- Se a API recusar um pedido que o teste esperava dar certo, a dica diz o que o contrato sabe: um campo obrigatório que não foi enviado, um tipo errado, a autenticação que falta em um 401, o prefixo de `servers` que o `url` não tem em um 404 ou um redirecionamento que o passo seguiu sem querer.

Cada corpo de uma operação também é uma forma, mesmo que o contrato não dê um nome a ele:

```soyyo
use "api/openapi.yaml" as api

scenario "os corpos de uma operação" {
  let enviado = fake(api.createOrder.request, { quantity: 2 })
  check enviado is api.createOrder.request

  check { status: "new" } is api.createOrder.response.201
}
```

- `request` é o corpo que vai, sem os campos `readOnly`, como um `id` que o servidor cria. `response.201` é o corpo que vem com esse status, e recusa os `writeOnly`, como uma senha.
- Use o status como está no contrato: `response.201`, `response.default`, `response."4XX"`. Pelo caminho, fica `api."POST /orders".request`.
- São formas comuns: valem em `let`, `expect`, `fake`, `exact`, `&` e na mensagem de uma fila. Em um passo como `api.createOrder { }`, você não precisa delas para conferir a resposta.

## Reuso

```soyyo
let base = "http://localhost:8080"

component pedido_temporario(token, item = "livro") {
  doc: "Cria um pedido e o apaga no fim do cenário"
  let r = http "cria" {
    post: "${base}/pedidos"
    auth: { bearer: token }
    body: { item: item }
    expect { status: 201 }
  }
  after { http "apaga" { delete: "${base}/pedidos/${r.body.id}", auth: { bearer: token } } }
  return r.body
}

scenario "usa o componente" {
  let pedido = pedido_temporario { token: "abc" }
  check pedido.id > 0
}
```

O `after` de um componente roda no fim do cenário que o chamou, mesmo se ele falhar. As limpezas rodam da última para a primeira. Registre o `after` logo depois do passo que cria o recurso: ele só vale a partir do ponto em que aparece.

De outro arquivo, chame com o nome do módulo:

```soyyo
use "lib/pedidos.soyyo" as pedidos

scenario "usa o módulo" {
  let sessao = pedidos.login { user: "ana" }
  pedidos.pedido_temporario { token: sessao.token, qtd: 3 }
}
```

## Um cenário para vários dados

```soyyo
scenario "recusa ${c.nome}" for c in [
  { nome: "zero", qtd: 0 },
  { nome: "negativo", qtd: -1 },
] {
  http { post: "http://localhost:8080/pedidos", body: { qtd: c.qtd }, expect { status: 422 } }
}
```

A lista pode vir de um arquivo: `for c in json(file("casos.json"))`.

## Paralelismo

Cenários de todos os arquivos rodam em paralelo, até `--parallel N` de cada vez. Por isso cada cenário deve criar os próprios dados.

- `suite "x" { serial: true }`: os cenários desse arquivo rodam em ordem, um por vez
- `lock: "estoque"`: cenários com o mesmo lock nunca rodam juntos, mesmo em arquivos diferentes
- `parallel { ... }`: passos simultâneos dentro de um cenário

```soyyo
scenario "consulta dois serviços de uma vez" {
  parallel {
    let estoque = http { get: "http://localhost:8080/stock" }
    let preco = http { get: "http://localhost:8080/price" }
  }
  check estoque.body.units * preco.body.value > 0  # o que ganhou nome lá dentro vale depois
}

scenario "muda o estoque" {
  lock: "estoque"
  http { put: "http://localhost:8080/stock", body: { units: 3 } }
}
```

## Desempenho

```soyyo
scenario "consulta rápida" {
  repeat: 100
  perf: { p95: <300ms, error_rate: <1% }
  http { get: "http://localhost:8080/pedidos" }
}
```

`perf` avalia a duração do cenário somando todas as repetições. Campos: `p50`, `p90`, `p95`, `p99`, `min`, `max`, `mean`, `error_rate`. Qualquer repetição que falhe ainda reprova a execução.

## Opções de um cenário

Ficam no começo do cenário, antes dos passos:

| Opção | O que faz |
|---|---|
| `tags: ["smoke"]` | agrupa, para escolher com `--tag` |
| `when: condição` | pula o cenário se for falsa; ele aparece como pulado |
| `timeout: 1m` | limite para o cenário inteiro |
| `lock: "estoque"` | nunca ao mesmo tempo que outros com este lock |
| `repeat: 100` | roda muitas vezes |
| `perf: { p95: <300ms }` | limites para a duração, somando as repetições |
| `doc: "..."` | explicação para quem lê |

```soyyo
scenario "paga de verdade" {
  doc: "Cobra um cartão de teste, por isso só roda em homologação"
  tags: ["lento"]
  when: env("STAGING", "") != ""
  timeout: 2m
  http { post: "http://localhost:8080/payments", body: { amount: 10 }, expect { status: 201 } }
}
```

## Valores

- Texto: `"com ${interpolação}"`, `'literal, bom para regex'`, `"""várias linhas"""`. Para escrever `${` literal use `\${`.
- Números `10`, `1.5`; durações `500ms`, `2s`, `1m30s`, `30 * 24h`; porcentagem `1%`; tamanho `10kb`.
- Acesso: `r.body.itens.0.id`, `r.body.itens[-1]`, `r.headers."content-type"`.
- `valor ?? padrão` cobre null e campo inexistente.
- `secret(valor)` esconde o valor em toda saída, relatório e telemetria. Com uma forma, como `secret(string)`, confere um valor que chega e o esconde.
- `now()` é o momento atual; `now(24h)` é daqui a um dia, e `now(-1h)`, uma hora atrás.
- `+` soma números, junta listas e junta objetos (o da direita vence).

```soyyo
scenario "valores" {
  let pedido = { itens: [{ nome: "livro", preco: 10 }, { nome: "caneta", preco: 2.5 }], nota: null }

  check pedido.itens[-1].nome == "caneta"
  check sum(pluck(pedido.itens, "preco")) == 12.5
  check (pedido.nota ?? "sem nota") == "sem nota"
  check pedido + { nota: "presente" } is { nota: "presente", itens: len(2) }
  check "${len(pedido.itens)} itens" == "2 itens"
}
```

Não existe `if` nem definição de funções. Use `when`, `for` e componentes; para lógica de verdade, um `exec` ou um plugin.

Ponha `secret` no `expect` do passo que recebe o valor. Assim, ele fica escondido mesmo quando esse passo falha:

```soyyo
let Sessao = { token: secret(string & len(>10)), refresh?: secret(string) }

scenario "entra no sistema" {
  http {
    post: "http://localhost:8080/login"
    body: { usuario: "ana", senha: secret(env("SENHA", "secret123")) }
    expect { status: 200, body: Sessao }
  }
}
```

- O valor some de todos os lugares em que aparece, não só desse campo, e também quando não passa na forma. A falha diz só o tipo e o tamanho.
- Se um segredo obrigatório não estiver onde a forma espera, o passo mostra os nomes e os tipos dos campos que vieram, sem os valores. Uma resposta de erro HTTP ou gRPC continua aparecendo, porque explica a falha.
- `secret` esconde um texto ou número. Para um objeto ou uma lista, marque cada segredo, como em `[...secret(string)]`.
- Um valor com menos de 3 caracteres não é escondido, e o Soyyo avisa.

## Plugins

Um plugin é qualquer programa. Ele recebe na entrada padrão `{"fields": {...}, "dir": "...", "traceparent": "..."}` e escreve um objeto JSON na saída padrão. Sair com código diferente de zero é erro, e o stderr vira a mensagem.

Por segurança, um plugin não recebe as suas variáveis de ambiente, só as básicas, como `PATH`, `HOME` e `LANG`. Passe em campos o que ele precisar, como `token: secret(env("TOKEN"))`. Um plugin ainda é um programa rodando com as suas permissões: use só os de confiança.

```soyyo
plugin mqtt = ["python3", "./plugins/mqtt.py"]

scenario "publica evento" {
  mqtt "lê o tópico" { topico: "pedidos", eventually: 10s, expect { mensagens: contains({ id: 1 }) } }
}
```

## Rodar

`soyyo run` roda os cenários da pasta atual. Escolha menos com um caminho ou uma opção:

```
soyyo run testes                     # uma pasta
soyyo run testes/pedidos.soyyo       # um arquivo
soyyo run testes/pedidos.soyyo:12    # só o cenário da linha 12
soyyo run testes --tag smoke         # só esta tag; '!lento' exclui
soyyo run testes --match pagamento   # pelo nome
```

Em uma pasta, o `soyyo` lê também as subpastas, menos `node_modules`, `vendor` e as que começam com `.` ou `_`. `soyyo list testes` mostra os cenários e as tags, sem rodar nada.

| Para... | Use |
|---|---|
| ver todos os passos, e não só os que falharam | `-v` |
| ver só as falhas | `-q` |
| não começar mais nada depois da primeira falha | `--fail-fast` |
| mudar uma `var` | `--var base=http://outro`, ou `--vars homologacao.json` para várias |
| repetir os dados sorteados de uma execução que falhou | `--seed`, com o comando que a falha mostra |
| achar um teste que falha de vez em quando | `--repeat 50` |
| rodar menos cenários ao mesmo tempo | `--parallel 2`; o padrão é o dobro dos núcleos |
| dar mais tempo a todos os passos | `--timeout 1m`; o padrão é `30s` |

`soyyo help` mostra todas as opções. O código de saída diz ao CI o que aconteceu:

| Código | Significado |
|---|---|
| 0 | tudo passou |
| 1 | um teste falhou, ou um tempo passou de `--max-regression` |
| 2 | há um erro nos arquivos ou nas opções, nenhum cenário rodou ou um relatório não pôde ser gravado |

## Relatórios e telemetria

O terminal mostra o que falhou. Para guardar o resultado ou levar para outro lugar, peça um relatório. Dá para pedir vários de uma vez:

```
soyyo run testes \
  --report html=relatorio.html \
  --report junit=relatorio.xml \
  --report json=execucao.json
```

| Relatório | Para que serve |
|---|---|
| `html` | para pessoas: um arquivo só, que abre sem internet, com a linha do tempo, os pedidos, as respostas e os passos mais lentos |
| `junit` | para o CI: a maioria mostra cada cenário como um teste |
| `json` | para programas, e para comparar com execuções futuras |

O JSON tem tudo, então os outros podem ser criados dele depois: `soyyo report execucao.json --html relatorio.html`.

### Comparar com uma execução anterior

Guarde o JSON de uma execução boa e compare as próximas com ele:

```
soyyo run testes --report json=antes.json
soyyo run testes --baseline antes.json --max-regression 20%
```

Aparecem os passos que ficaram mais rápidos ou mais lentos. Com `--max-regression`, a execução falha se algum piorar mais que isso. A comparação usa a mediana de cada passo ou, a partir de 20 execuções dele, o p95. Mudanças abaixo de 5 ms ou de 10% são ignoradas, porque costumam ser ruído: com `--repeat 20`, a comparação é mais confiável. Para comparar dois arquivos sem rodar de novo, use `soyyo compare antes.json depois.json`.

Para um limite fixo, como "95% em menos de 300 ms", use `perf` no cenário.

### Enviar para o OpenTelemetry

O Soyyo envia traces e métricas para qualquer ferramenta que receba OTLP por HTTP, como o Jaeger, o Grafana ou um collector:

```
soyyo run testes --otel http://localhost:4318
```

- **Traces:** cada cenário é um trace, e cada passo é uma barra nele, com o tempo e o que foi chamado: o endereço e o status, ou o comando de um `exec`. Uma falha vai com a linha, o que era esperado e o que veio.
- **Métricas:** `soyyo.scenarios`, `soyyo.scenario.duration`, `soyyo.step.duration`, `soyyo.step.retries` e `soyyo.checks`.
- **A sua aplicação também:** o `http` e os passos de um contrato enviam o cabeçalho `traceparent`. Se a aplicação manda os traces dela para o mesmo lugar, eles aparecem dentro do passo que a chamou. O `exec` e os plugins recebem o mesmo na variável `TRACEPARENT`.
- Os corpos dos pedidos e das respostas não vão, e o que é `secret` vai como `***`. Se uma comparação falha, os dois valores vão, então marque com `secret` o que não pode sair.
- Se o endereço não responder, aparece um aviso, e o resultado dos testes não muda.

No CI, as variáveis padrão valem no lugar da opção:

- `OTEL_EXPORTER_OTLP_ENDPOINT`: o endereço, como em `--otel`
- `OTEL_EXPORTER_OTLP_HEADERS`: cabeçalhos, como a chave do serviço: `api-key=abc`
- `OTEL_EXPORTER_OTLP_TRACES_ENDPOINT`: o endereço inteiro para os traces; sozinho, as métricas não vão
- `OTEL_EXPORTER_OTLP_METRICS_ENDPOINT`: o endereço inteiro para as métricas, se elas vão para outro lugar
- `OTEL_SERVICE_NAME`: o nome que aparece na ferramenta; o padrão é `soyyo`
- `OTEL_RESOURCE_ATTRIBUTES`: mais informações, como `deployment.environment.name=homologacao`
- `TRACEPARENT`: liga cada cenário ao trace do pipeline

## Mensagens

Todo erro tem um código que não muda com o idioma, diz o que está errado e dá uma dica. `soyyo check` mostra todos os problemas de um arquivo de uma vez, sem executar nada:

```
pedidos.soyyo:4:3: erro: não existe a ação `htpp`  [action.unknown]
     4 |   htpp { get: "${base}/pedidos" }
       |   ^^^^
  dica: você quis dizer `http`?
```

`--output json` em `check` e `run` dá o mesmo como dados: `code`, `message`, `hint` e posição. As mensagens são em inglês por padrão; use `--lang pt-BR` ou `SOYYO_LANG=pt-BR` para português do Brasil.

## Boas práticas

- Um comportamento por cenário, com nome que descreve o comportamento.
- `eventually` no lugar de `sleep`.
- `fake` no lugar de dados fixos: testes que rodam juntos não usam o mesmo registro, e um campo novo muda em um lugar só.
- `secret(string)` no `expect` de todo passo que recebe um token ou uma senha.
- Verifique só o que importa para o cenário: formas aceitam campos extras de propósito.
- Rode `soyyo check` depois de editar: ele acha nomes, campos e parâmetros errados sem executar nada.
