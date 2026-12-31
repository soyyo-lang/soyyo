---
outline: [2, 3]
---

# Receitas

Respostas curtas para tarefas comuns. Copie uma, troque o endereço e os nomes, e rode. Se algo no código for novidade, as [lições](/pt-BR/learn/first-test) explicam passo a passo.

Os endereços com a porta 8099 são da [loja de demonstração](/pt-BR/learn/first-test#abra-a-loja), então dá para experimentar como estão.

## HTTP

### Fazer o login uma vez para o arquivo todo

```soyyo
let base = "http://127.0.0.1:8099"

before {
  let login = http { post: "${base}/login", body: { user: "ana", password: secret("secret123") }, expect { body.token: secret(string) } }
  let auth = { bearer: login.body.token }
}

scenario "lista os pedidos" {
  http { get: "${base}/orders", auth: auth, expect { body.orders: [...{ id: int }] } }
}

scenario "cria um pedido" {
  http { post: "${base}/orders", auth: auth, body: { item: "book", quantity: 1 }, expect { status: 201 } }
}
```

Se o login é por cookie, nada disso é preciso: o `http` guarda os cookies durante o cenário.

### Esconder um token que chega

Marque no `expect` do passo que o recebe. Ele vira `***` na saída, nos relatórios e nos traces, mesmo se esse passo falhar.

```soyyo
let Sessao = { token: secret(string & len(>5)) }

scenario "entra no sistema" {
  http {
    post: "http://127.0.0.1:8099/login"
    body: { user: "ana", password: secret("secret123") }
    expect { status: 200, body: Sessao }
  }
}
```

### Esperar um erro

```soyyo
scenario "recusa uma senha errada" {
  http {
    post: "http://127.0.0.1:8099/login"
    body: { user: "ana", password: "errada" }
    expect { status: 401, body.error: string }
  }
}
```

### Enviar um formulário ou um arquivo

O caminho depois do `@` começa na pasta do arquivo `.soyyo`.

<!-- check -->
```soyyo
scenario "importa uma planilha" {
  http {
    post: "http://localhost:8080/import"
    multipart: { note: "primeira carga", sheet: "@dados/pedidos.csv" }
    expect { status: 200, body.rows: >0 }
  }
}
```

Para um formulário simples, use `form: { name: "Ana" }`.

### Chamar uma API GraphQL

GraphQL responde 200 mesmo quando algo dá errado, então exija que `errors` não exista.

<!-- check -->
```soyyo
scenario "encontra o cliente" {
  http {
    post: "http://localhost:8080/graphql"
    body: {
      query: "query ($id: ID!) { customer(id: $id) { name } }"
      variables: { id: 7 }
    }
    expect { body: { errors: absent, data.customer.name: "Ana" } }
  }
}
```

### Comparar com uma resposta guardada

O que está no arquivo tem de casar; campos extras na resposta são aceitos. Use `exact(...)` em volta para recusá-los.

<!-- check -->
```soyyo
scenario "o catálogo não mudou" {
  http { get: "http://localhost:8080/catalog", expect { body: json(file("catalog.json")) } }
}
```

## Dados

### Conferir o que a API gravou no banco

O teste vê os dois lados: o que a API respondeu e o que está na tabela.

<!-- check -->
```soyyo
let db = secret(env("DATABASE_URL", "postgres://app:app@localhost:5432/app"))

scenario "grava o pedido" {
  let pedido = http { post: "http://localhost:8080/orders", body: { item: "book" }, expect { status: 201 } }

  sql "está na tabela" {
    url: db
    query: "select item, status from orders where id = $1"
    args: [pedido.body.id]
    expect { rows: [{ item: "book", status: "new" }] }
  }
}
```

Se a API grava depois, em segundo plano, acrescente `eventually: 5s` ao passo do `sql`.

### Preparar dados e limpar

Escreva o `after` logo depois do passo que cria: dali em diante, a limpeza está garantida.

<!-- check -->
```soyyo
let db = env("DATABASE_URL", "postgres://app:app@localhost:5432/app")

scenario "bloqueia um cliente com dívida" {
  let id = uuid()
  sql "cria" { url: db, query: "insert into customers (id, debt) values ($1, 500)", args: [id] }
  after { sql "apaga" { url: db, query: "delete from customers where id = $1", args: [id] } }

  http { post: "http://localhost:8080/orders", body: { customer: id }, expect { status: 403 } }
}
```

### Testar uma consulta sem servidor

O SQLite em memória nasce vazio em cada cenário.

```soyyo
scenario "soma por cliente" {
  let db = "sqlite::memory:"
  sql { url: db, script: "create table sales (customer text, total int); insert into sales values ('ana', 10), ('ana', 15), ('bia', 7)" }
  sql {
    url: db
    query: "select customer, sum(total) as total from sales group by customer order by customer"
    expect { rows: [{ customer: "ana", total: 25 }, { customer: "bia", total: 7 }] }
  }
}
```

### Carregar tabelas e dados de arquivos

Guarde as tabelas e os dados em arquivos `.sql` e carregue com `script` e `file`. O caminho é relativo ao arquivo de teste. Aqui cada cenário ganha um schema só dele no PostgreSQL, então eles podem rodar ao mesmo tempo.

<!-- check -->
```soyyo
let url = env("DATABASE_URL", "postgres://app:app@localhost:5432/app")

scenario "conta os pedidos" {
  let name = "fx_${lower(random_string(10))}"
  after { sql "apaga o schema" { url: url, script: "drop schema if exists ${name} cascade" } }
  sql "carrega os dados" {
    url: url
    script: """
      create schema ${name};
      set search_path to ${name};
      ${file("fixtures/schema.sql")}
      ${file("fixtures/orders.sql")}
    """
  }

  sql { url: url, query: "select count(*) as total from ${name}.orders", expect { rows: [{ total: 3 }] } }
}
```

O `after` vem antes do passo que cria: se um arquivo falha no meio, o que ele deixou também é apagado.

- **SQLite:** basta `script: file("fixtures/schema.sql")`, porque `sqlite::memory:` nasce vazio em cada cenário.
- **MySQL:** use `create database` e `use` no lugar do schema.

Os três estão prontos no exemplo [Fixtures](/pt-BR/examples#fixtures), com um componente para reaproveitar em vários cenários.

### Conferir com um JSON Schema

Se você já tem o esquema, não precisa escrever a forma de novo.

```json [estoque.json]
{
  "type": "object",
  "required": ["units"],
  "properties": { "units": { "type": "integer", "minimum": 0 } }
}
```

```soyyo
use "estoque.json" as estoque

scenario "o estoque segue o esquema" {
  http {
    get: "http://127.0.0.1:8099/stock"
    expect { status: 200, body: estoque }
  }
}
```

O mesmo esquema cria dados com `fake(estoque)`.

Não é só para HTTP. Uma mensagem, que nenhum contrato OpenAPI descreve, é conferida do mesmo jeito:

```json [evento-pedido.json]
{
  "type": "object",
  "required": ["id", "status"],
  "properties": {
    "id": { "type": "string", "format": "uuid" },
    "status": { "enum": ["new", "paid"] }
  }
}
```

<!-- check -->
```soyyo
use "evento-pedido.json" as EventoPedido

scenario "o evento segue o esquema" {
  let id = uuid()
  http { post: "http://localhost:8080/orders", body: { id: id, item: "book" } }

  kafka {
    url: "localhost:9092"
    consume: "orders"
    where: { value.id: id }
    timeout: 10s
    expect { messages: [{ value: EventoPedido & { status: "new" } }] }
  }
}
```

Vale também em `rabbitmq`, `mongo`, `sql` e `check`. Mais em [JSON Schema e OpenAPI](/pt-BR/guide/schemas).

### Chamar a API pelo contrato OpenAPI

O método e o caminho vêm do contrato, e um status, um `content-type` ou um corpo que não está nele é uma falha.

```json [loja.json]
{
  "openapi": "3.0.3",
  "paths": {
    "/stock": {
      "get": {
        "operationId": "getStock",
        "responses": {
          "200": {
            "description": "O estoque",
            "content": { "application/json": { "schema": {
              "type": "object",
              "required": ["units"],
              "properties": { "units": { "type": "integer", "minimum": 0 } }
            } } }
          }
        }
      }
    }
  }
}
```

```soyyo
use "loja.json" as loja

scenario "o estoque segue o contrato" {
  loja.getStock { url: "http://127.0.0.1:8099" }
}
```

O contrato pode ser o arquivo YAML que a equipe já tem, e `soyyo list openapi.yaml` mostra um passo pronto para cada operação. [Teste a partir do seu contrato OpenAPI](/pt-BR/openapi) vai passo a passo.

### Recusar campos que ninguém descreveu

Campos extras são aceitos, para que um campo novo na API não quebre os testes. Para achar o que a API manda sem dizer, como um id interno, use `exact` em volta da forma:

```soyyo
let Estoque = { units: int & >=0 }

scenario "o estoque não tem mais nada" {
  http { get: "http://127.0.0.1:8099/stock", expect { body: exact(Estoque) } }
}
```

Vale também para uma forma que vem de um contrato: `exact(api.Order)`. Ele só olha o primeiro nível, então um objeto lá dentro precisa do próprio `exact`, e em uma lista ele vai em cada item: `[...exact(api.Order)]`.

### Dados que nunca se misturam

Os cenários rodam em paralelo, então cada um precisa dos próprios dados.

`fake` cria os dados a partir de uma forma. O segundo argumento fixa só o que importa para o teste.

```soyyo
let Cliente = { id: uuid, nome: string, email: email, idade: int & >=18 & <=90 }

scenario "dados aleatórios" {
  let cliente = fake(Cliente, { nome: "Ana" })

  check cliente is Cliente + { nome: "Ana" }
}
```

Se o teste falhar, a saída mostra um `--seed` que repete os mesmos dados. Mais em [Dados falsos](/pt-BR/guide/fake-data).

### Usar datas que não vencem

Uma data fixa funciona hoje e falha no ano que vem. `now(deslocamento)` é relativo ao momento da execução.

```soyyo
let Cupom = {
  codigo: string
  comeca_em: datetime & <=now()
  vence_em: datetime & >now(24h) & <now(60 * 24h)
}

scenario "um cupom que vale hoje" {
  let cupom = fake(Cupom)
  check cupom.comeca_em < now() && cupom.vence_em > now()

  let vencido = fake(Cupom, { vence_em: now(-1h) })
  check vencido.vence_em < now()
}
```

### Gerar um CPF, um CNPJ ou um código de barras

`check_digits` calcula os dígitos do fim, e `format` põe a pontuação. A mesma forma confere os números que chegam.

```soyyo
let CpfDigitos = check_digits(=~'^\d{9}$', {
  mod: 11, digits: 2, weights: [11, 10, 9, 8, 7, 6, 5, 4, 3, 2]
})
let Cpf = format("###.###.###-##", CpfDigitos)

scenario "um CPF válido" {
  log fake(Cpf)
  check "529.982.247-25" is Cpf
  check !("529.982.247-26" is Cpf)
}
```

Prontos para copiar: [documentos brasileiros](https://github.com/soyyo-lang/soyyo/blob/main/examples/lib/br.soyyo) (CPF, CNPJ, PIS, Renavam, CEP, placa, celular) e [códigos](https://github.com/soyyo-lang/soyyo/blob/main/examples/lib/codes.soyyo) (EAN, ISBN, IMEI). Os números são inventados, mas podem ser de alguém: não envie a serviços reais.

### Testar campos obrigatórios

`absent` retira um campo dos dados gerados.

```soyyo
let base = "http://127.0.0.1:8099"
let Pedido = { item: string, quantity: int & >0 & <=10 }

before {
  let login = http { post: "${base}/login", body: { user: "ana", password: secret("secret123") }, expect { body.token: secret(string) } }
  let auth = { bearer: login.body.token }
}

scenario "aceita um pedido completo" {
  http { post: "${base}/orders", auth: auth, body: fake(Pedido), expect { status: 201 } }
}

scenario "exige ${c.campo}" for c in [
  { campo: "item", sem: { item: absent } },
  { campo: "quantity", sem: { quantity: absent } },
] {
  http { post: "${base}/orders", auth: auth, body: fake(Pedido, c.sem), expect { status: 422 } }
}
```

### Testar um slug

Uma forma confere o formato. Para testar a conversão, escreva o resultado esperado: cada API trata acentos, símbolos e títulos repetidos do seu jeito.

<!-- check -->
```soyyo
let Slug = =~'^[a-z0-9]+(-[a-z0-9]+)*$' & len(<=40)

scenario "slug de ${c.titulo}" for c in [
  { titulo: "Caneta Azul", slug: "caneta-azul" },
  { titulo: "Pão & Queijo", slug: "pao-queijo" },
] {
  http {
    post: "http://localhost:8080/products"
    body: { title: c.titulo }
    expect { body.slug: Slug & c.slug }
  }
}
```

## Serviços

### Subir a aplicação e parar no fim

`background` mantém o programa rodando até o arquivo terminar. O passo `http` espera até ele responder.

<!-- check -->
```soyyo
before {
  exec "sobe a aplicação" { cmd: ["./app", "--port", "8080"], env: { MODE: "test" }, background: true }
  http "espera por ela" { get: "http://localhost:8080/health", eventually: 30s }
}

scenario "responde" {
  http { get: "http://localhost:8080/", expect { status: 200 } }
}
```

### Esperar uma porta

```soyyo
scenario "a loja está atendendo" {
  tcp { address: "127.0.0.1:8099", eventually: 30s }
}
```

### Conferir que uma mensagem foi publicada

`where` escolhe a mensagem deste teste, mesmo com outras no mesmo tópico.

<!-- check -->
```soyyo
scenario "anuncia o pedido novo" {
  let pedido = http { post: "http://localhost:8080/orders", body: { item: "book" } }

  kafka {
    url: "localhost:9092"
    consume: "orders"
    where: { value.id: pedido.body.id }
    timeout: 10s
    expect { messages: [{ value.status: "new" }] }
  }
}
```

No RabbitMQ, é preciso escutar antes de causar a mensagem: veja [Mensagens no RabbitMQ](/pt-BR/guide/rabbitmq).

### Conferir que nada aconteceu

`count: 0` espera o `timeout` inteiro e falha se uma mensagem chegar. Use um tempo curto.

<!-- check -->
```soyyo
scenario "um pedido recusado não é anunciado" {
  let id = uuid()
  http { post: "http://localhost:8080/orders", body: { id: id, quantity: 0 }, expect { status: 422 } }
  kafka { url: "localhost:9092", consume: "orders", where: { value.id: id }, count: 0, timeout: 2s }
}
```

### Testar um programa

```soyyo
scenario "o programa escreve JSON" {
  exec {
    cmd: "echo '{\"version\": 3}'"
    expect { code: 0, json.version: >=3 }
  }
}

scenario "o programa recusa uma opção errada" {
  exec { cmd: "echo 'opção desconhecida' >&2; exit 2", expect { code: 2, err: contains("desconhecida") } }
}
```

## Execução

### Pular quando falta algo

O cenário aparece como pulado, não como aprovado.

```soyyo
let db = secret(env("DATABASE_URL", ""))

scenario "usa o banco" {
  when: db != ""
  sql { url: db, query: "select 1 as um", expect { rows: [{ um: 1 }] } }
}
```

### Dois cenários que não podem rodar juntos

`lock` separa os cenários que dividem algo, mesmo em arquivos diferentes. Os outros seguem em paralelo.

```soyyo
let estoque = "http://127.0.0.1:8099/stock"

scenario "esgota" {
  lock: "estoque"
  http { put: estoque, body: { units: 0 } }
  http { get: estoque, expect { body.units: 0 } }
}

scenario "repõe" {
  lock: "estoque"
  http { put: estoque, body: { units: 50 } }
  http { get: estoque, expect { body.units: 50 } }
}
```

### Definir um limite de tempo

Repete 50 vezes e falha se os 5% mais lentos passarem do limite.

```soyyo
scenario "o estoque é rápido" {
  repeat: 50
  perf: { p95: <500ms, error_rate: <1% }
  http { get: "http://127.0.0.1:8099/stock" }
}
```

Para comparar com uma execução anterior, guarde o relatório dela:

```
soyyo run testes --report json=antes.json
soyyo run testes --baseline antes.json --max-regression 20%
```

O que é comparado, e o que conta como ruído, está em [Relatórios e telemetria](/pt-BR/guide/reports#comparar-com-uma-execucao-anterior).

### Achar um teste que falha de vez em quando

```
soyyo run testes/pedidos.soyyo --repeat 50 -q
```

Um teste que só passa às vezes costuma dividir dados com outro, ou precisa de `eventually`.

Se ele usa `fake` ou outro valor sorteado, pode falhar só com alguns deles. A falha mostra o comando que repete os mesmos dados:

```
soyyo run testes/pedidos.soyyo:12 --seed k3f9x2m7qa@2026-12-29
```

### Ver a execução no Jaeger

O Jaeger mostra cada cenário como uma linha do tempo, com uma barra por passo. Suba o Jaeger e envie a execução para ele:

```
docker run --rm -d --name jaeger -p 16686:16686 -p 4318:4318 jaegertracing/jaeger:2.22.0
soyyo run testes --otel http://localhost:4318
```

Abra `http://localhost:16686`, escolha o serviço `soyyo` e clique em *Find Traces*. Para ver só as falhas, escreva `error=true` em *Attributes*. Quando um teste falha, o terminal também mostra o `trace` dele: cole na caixa de busca do topo.

O `http` envia `traceparent` em cada requisição. Se a sua aplicação também manda os traces dela para o mesmo Jaeger, eles aparecem dentro do passo que a chamou. Outras ferramentas e as variáveis para o CI estão em [Relatórios e telemetria](/pt-BR/guide/reports#enviar-para-o-opentelemetry).

### Fazer várias coisas ao mesmo tempo

```soyyo
scenario "dois pedidos de uma vez" {
  parallel {
    let estoque = http { get: "http://127.0.0.1:8099/stock" }
    let saude = http { get: "http://127.0.0.1:8099/health" }
  }
  check estoque.status == saude.status
}
```
