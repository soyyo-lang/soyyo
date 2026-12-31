---
outline: [2, 3]
---

# Recipes

Short answers for common tasks. Copy one, change the address and the names, and run it. If something in the code is new to you, the [lessons](/learn/first-test) explain it step by step.

The addresses with port 8099 are from the [demo shop](/learn/first-test#open-the-shop), so you can try them as they are.

## HTTP

### Log in once for the whole file

```soyyo
let base = "http://127.0.0.1:8099"

before {
  let login = http { post: "${base}/login", body: { user: "ana", password: secret("secret123") }, expect { body.token: secret(string) } }
  let auth = { bearer: login.body.token }
}

scenario "lists the orders" {
  http { get: "${base}/orders", auth: auth, expect { body.orders: [...{ id: int }] } }
}

scenario "creates an order" {
  http { post: "${base}/orders", auth: auth, body: { item: "book", quantity: 1 }, expect { status: 201 } }
}
```

If the login is by cookie, you don't need any of this: `http` keeps the cookies during the scenario.

### Hide a token that arrives

Mark it in the `expect` of the step that receives it. It becomes `***` in the output, in the reports and in the traces, even if this step fails.

```soyyo
let Session = { token: secret(string & len(>5)) }

scenario "logs in" {
  http {
    post: "http://127.0.0.1:8099/login"
    body: { user: "ana", password: secret("secret123") }
    expect { status: 200, body: Session }
  }
}
```

### Expect an error

```soyyo
scenario "refuses a wrong password" {
  http {
    post: "http://127.0.0.1:8099/login"
    body: { user: "ana", password: "wrong" }
    expect { status: 401, body.error: string }
  }
}
```

### Send a form or a file

The path after `@` starts at the folder of the `.soyyo` file.

<!-- check -->
```soyyo
scenario "imports a spreadsheet" {
  http {
    post: "http://localhost:8080/import"
    multipart: { note: "first import", sheet: "@data/orders.csv" }
    expect { status: 200, body.rows: >0 }
  }
}
```

For a simple web form, use `form: { name: "Ana" }`.

### Call a GraphQL API

GraphQL answers 200 even when something goes wrong, so require that `errors` does not exist.

<!-- check -->
```soyyo
scenario "finds the customer" {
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

### Compare with a saved answer

What is in the file has to match; extra fields in the answer are accepted. Wrap it in `exact(...)` to refuse them.

<!-- check -->
```soyyo
scenario "the catalog did not change" {
  http { get: "http://localhost:8080/catalog", expect { body: json(file("catalog.json")) } }
}
```

## Data

### Check what the API saved in the database

The test sees the two sides: what the API answered and what is in the table.

<!-- check -->
```soyyo
let db = secret(env("DATABASE_URL", "postgres://app:app@localhost:5432/app"))

scenario "saves the order" {
  let order = http { post: "http://localhost:8080/orders", body: { item: "book" }, expect { status: 201 } }

  sql "is in the table" {
    url: db
    query: "select item, status from orders where id = $1"
    args: [order.body.id]
    expect { rows: [{ item: "book", status: "new" }] }
  }
}
```

If the API saves later, in the background, add `eventually: 5s` to the `sql` step.

### Prepare data and clean up

Write the `after` right after the step that creates: from there on, the cleanup is guaranteed.

<!-- check -->
```soyyo
let db = env("DATABASE_URL", "postgres://app:app@localhost:5432/app")

scenario "blocks a customer in debt" {
  let id = uuid()
  sql "creates" { url: db, query: "insert into customers (id, debt) values ($1, 500)", args: [id] }
  after { sql "deletes" { url: db, query: "delete from customers where id = $1", args: [id] } }

  http { post: "http://localhost:8080/orders", body: { customer: id }, expect { status: 403 } }
}
```

### Test a query with no server

SQLite in memory is born empty in each scenario.

```soyyo
scenario "adds up by customer" {
  let db = "sqlite::memory:"
  sql { url: db, script: "create table sales (customer text, total int); insert into sales values ('ana', 10), ('ana', 15), ('bia', 7)" }
  sql {
    url: db
    query: "select customer, sum(total) as total from sales group by customer order by customer"
    expect { rows: [{ customer: "ana", total: 25 }, { customer: "bia", total: 7 }] }
  }
}
```

### Load tables and data from files

Keep the tables and the data in `.sql` files, and load them with `script` and `file`. The path is relative to the test file. Here each scenario gets a PostgreSQL schema of its own, so they can run at the same time.

<!-- check -->
```soyyo
let url = env("DATABASE_URL", "postgres://app:app@localhost:5432/app")

scenario "counts the orders" {
  let name = "fx_${lower(random_string(10))}"
  after { sql "drop the schema" { url: url, script: "drop schema if exists ${name} cascade" } }
  sql "load the fixtures" {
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

The `after` comes before the step that creates: if a file fails halfway, what it left behind is dropped too.

- **SQLite:** `script: file("fixtures/schema.sql")` is enough, because `sqlite::memory:` is born empty in each scenario.
- **MySQL:** use `create database` and `use` in place of the schema.

The three are ready in the example [Fixtures](/examples#fixtures), with a component to reuse in many scenarios.

### Check against a JSON Schema

If you already have the schema, there is no need to write the shape again.

```json [stock.json]
{
  "type": "object",
  "required": ["units"],
  "properties": { "units": { "type": "integer", "minimum": 0 } }
}
```

```soyyo
use "stock.json" as stock

scenario "the stock follows the schema" {
  http {
    get: "http://127.0.0.1:8099/stock"
    expect { status: 200, body: stock }
  }
}
```

The same schema creates data with `fake(stock)`.

It is not only for HTTP. A message, which no OpenAPI contract describes, is checked in the same way:

```json [order-event.json]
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
use "order-event.json" as OrderEvent

scenario "the event follows the schema" {
  let id = uuid()
  http { post: "http://localhost:8080/orders", body: { id: id, item: "book" } }

  kafka {
    url: "localhost:9092"
    consume: "orders"
    where: { value.id: id }
    timeout: 10s
    expect { messages: [{ value: OrderEvent & { status: "new" } }] }
  }
}
```

It also works in `rabbitmq`, `mongo`, `sql` and `check`. More in [JSON Schema and OpenAPI](/guide/schemas).

### Call the API by its OpenAPI contract

The method and the path come from the contract, and a status, a `content-type` or a body that is not in it is a failure.

```json [shop.json]
{
  "openapi": "3.0.3",
  "paths": {
    "/stock": {
      "get": {
        "operationId": "getStock",
        "responses": {
          "200": {
            "description": "The stock",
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
use "shop.json" as shop

scenario "the stock follows the contract" {
  shop.getStock { url: "http://127.0.0.1:8099" }
}
```

The contract can be the YAML file that the team already has, and `soyyo list openapi.yaml` shows a step ready for each operation. [Test from your OpenAPI contract](/openapi) goes step by step.

### Refuse fields that nobody described

Extra fields are accepted, so a new field in the API doesn't break the tests. To find what the API sends without saying, such as an internal id, use `exact` around the shape:

```soyyo
let Stock = { units: int & >=0 }

scenario "the stock has nothing else" {
  http { get: "http://127.0.0.1:8099/stock", expect { body: exact(Stock) } }
}
```

It works with a shape from a contract too: `exact(api.Order)`. It looks only at the first level, so an object inside needs its own `exact`, and in a list it goes in each item: `[...exact(api.Order)]`.

### Data that never collides

Scenarios run in parallel, so each one needs its own data.

`fake` creates it from a shape. The second argument sets only what matters to the test.

```soyyo
let Customer = { id: uuid, name: string, email: email, age: int & >=18 & <=90 }

scenario "random data" {
  let customer = fake(Customer, { name: "Ana" })

  check customer is Customer + { name: "Ana" }
}
```

If the test fails, the output shows a `--seed` that repeats the same data. More in [Fake data](/guide/fake-data).

### Use dates that don't expire

A fixed date works today and fails next year. `now(offset)` is relative to the moment of the run.

```soyyo
let Coupon = {
  code: string
  starts_at: datetime & <=now()
  expires_at: datetime & >now(24h) & <now(60 * 24h)
}

scenario "a coupon that is valid today" {
  let coupon = fake(Coupon)
  check coupon.starts_at < now() && coupon.expires_at > now()

  let expired = fake(Coupon, { expires_at: now(-1h) })
  check expired.expires_at < now()
}
```

### Generate a CPF, a CNPJ or a barcode

`check_digits` calculates the digits at the end, and `format` puts the punctuation. The same shape checks the numbers that arrive.

```soyyo
let CpfDigits = check_digits(=~'^\d{9}$', {
  mod: 11, digits: 2, weights: [11, 10, 9, 8, 7, 6, 5, 4, 3, 2]
})
let Cpf = format("###.###.###-##", CpfDigits)

scenario "a valid CPF" {
  log fake(Cpf)
  check "529.982.247-25" is Cpf
  check !("529.982.247-26" is Cpf)
}
```

Ready to copy: [Brazilian documents](https://github.com/soyyo-lang/soyyo/blob/main/examples/lib/br.soyyo) (CPF, CNPJ, PIS, Renavam, CEP, plate, mobile) and [codes](https://github.com/soyyo-lang/soyyo/blob/main/examples/lib/codes.soyyo) (EAN, ISBN, IMEI). The numbers are made up, but may belong to someone: don't send them to real services.

### Test required fields

`absent` removes a field from the generated data.

```soyyo
let base = "http://127.0.0.1:8099"
let Order = { item: string, quantity: int & >0 & <=10 }

before {
  let login = http { post: "${base}/login", body: { user: "ana", password: secret("secret123") }, expect { body.token: secret(string) } }
  let auth = { bearer: login.body.token }
}

scenario "accepts a complete order" {
  http { post: "${base}/orders", auth: auth, body: fake(Order), expect { status: 201 } }
}

scenario "requires ${c.field}" for c in [
  { field: "item", without: { item: absent } },
  { field: "quantity", without: { quantity: absent } },
] {
  http { post: "${base}/orders", auth: auth, body: fake(Order, c.without), expect { status: 422 } }
}
```

### Test a slug

A shape checks the format. To test the conversion, write the expected result: each API treats accents, symbols and repeated titles in its own way.

<!-- check -->
```soyyo
let Slug = =~'^[a-z0-9]+(-[a-z0-9]+)*$' & len(<=40)

scenario "slug of ${c.title}" for c in [
  { title: "Blue Pen", slug: "blue-pen" },
  { title: "Café & Bar", slug: "cafe-bar" },
] {
  http {
    post: "http://localhost:8080/products"
    body: { title: c.title }
    expect { body.slug: Slug & c.slug }
  }
}
```

## Services

### Start the application and stop it at the end

`background` keeps the program running until the file ends. The `http` step waits until it answers.

<!-- check -->
```soyyo
before {
  exec "starts the app" { cmd: ["./app", "--port", "8080"], env: { MODE: "test" }, background: true }
  http "waits for it" { get: "http://localhost:8080/health", eventually: 30s }
}

scenario "answers" {
  http { get: "http://localhost:8080/", expect { status: 200 } }
}
```

### Wait for a port

```soyyo
scenario "the shop is listening" {
  tcp { address: "127.0.0.1:8099", eventually: 30s }
}
```

### Check that a message was published

`where` picks the message of this test, even with others in the same topic.

<!-- check -->
```soyyo
scenario "announces the new order" {
  let order = http { post: "http://localhost:8080/orders", body: { item: "book" } }

  kafka {
    url: "localhost:9092"
    consume: "orders"
    where: { value.id: order.body.id }
    timeout: 10s
    expect { messages: [{ value.status: "new" }] }
  }
}
```

In RabbitMQ, you have to listen before causing the message: see [Messages in RabbitMQ](/guide/rabbitmq).

### Check that nothing happened

`count: 0` waits the whole `timeout` and fails if a message arrives. Use a short time.

<!-- check -->
```soyyo
scenario "a refused order is not announced" {
  let id = uuid()
  http { post: "http://localhost:8080/orders", body: { id: id, quantity: 0 }, expect { status: 422 } }
  kafka { url: "localhost:9092", consume: "orders", where: { value.id: id }, count: 0, timeout: 2s }
}
```

### Test a program

```soyyo
scenario "the program writes JSON" {
  exec {
    cmd: "echo '{\"version\": 3}'"
    expect { code: 0, json.version: >=3 }
  }
}

scenario "the program refuses a wrong option" {
  exec { cmd: "echo 'unknown option' >&2; exit 2", expect { code: 2, err: contains("unknown") } }
}
```

## Running

### Skip when something is missing

The scenario is reported as skipped, not as passed.

```soyyo
let db = secret(env("DATABASE_URL", ""))

scenario "uses the database" {
  when: db != ""
  sql { url: db, query: "select 1 as one", expect { rows: [{ one: 1 }] } }
}
```

### Two scenarios that can't run together

`lock` keeps apart the scenarios that share something, even in different files. The others go on in parallel.

```soyyo
let stock = "http://127.0.0.1:8099/stock"

scenario "sells out" {
  lock: "stock"
  http { put: stock, body: { units: 0 } }
  http { get: stock, expect { body.units: 0 } }
}

scenario "restocks" {
  lock: "stock"
  http { put: stock, body: { units: 50 } }
  http { get: stock, expect { body.units: 50 } }
}
```

### Set a time limit

Repeats 50 times and fails if the slowest 5% go over the limit.

```soyyo
scenario "the stock is fast" {
  repeat: 50
  perf: { p95: <500ms, error_rate: <1% }
  http { get: "http://127.0.0.1:8099/stock" }
}
```

To compare with a previous run, keep its report:

```
soyyo run tests --report json=before.json
soyyo run tests --baseline before.json --max-regression 20%
```

What is compared, and what counts as noise, is in [Reports and telemetry](/guide/reports#compare-with-a-previous-run).

### Find a test that fails now and then

```
soyyo run tests/orders.soyyo --repeat 50 -q
```

A test that passes sometimes usually shares data with another, or needs `eventually`.

If it uses `fake` or another random value, it may fail only with some of them. The failure shows the command that repeats the same data:

```
soyyo run tests/orders.soyyo:12 --seed k3f9x2m7qa@2026-12-29
```

### See the run in Jaeger

Jaeger shows each scenario as a timeline, with one bar per step. Start it and send the run to it:

```
docker run --rm -d --name jaeger -p 16686:16686 -p 4318:4318 jaegertracing/jaeger:2.22.0
soyyo run tests --otel http://localhost:4318
```

Open `http://localhost:16686`, choose the service `soyyo` and press *Find Traces*. To see only the failures, write `error=true` in *Attributes*. When a test fails, the terminal also prints its `trace`: paste it in the search box at the top.

`http` sends `traceparent` with each request. If your application also sends its traces to the same Jaeger, they show up inside the step that called it. Other tools, and the variables for the CI, are in [Reports and telemetry](/guide/reports#send-to-opentelemetry).

### Do several things at the same time

```soyyo
scenario "two requests at once" {
  parallel {
    let stock = http { get: "http://127.0.0.1:8099/stock" }
    let health = http { get: "http://127.0.0.1:8099/health" }
  }
  check stock.status == health.status
}
```
