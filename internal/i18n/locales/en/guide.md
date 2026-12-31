# The Soyyo language

`.soyyo` files describe integration tests. Three rules cover almost everything:

1. `let name = value` names a value.
2. `field: value` describes anything: a request, a body or an assertion.
3. `action "description" { fields }` is a step. The description is optional.

Comments start with `#` or `//`. Fields are separated by a comma or a line break; the items of a list, always by a comma. One after the last item is accepted, and `soyyo fmt` decides where they stay.

```soyyo
suite "Orders" { tags: ["api"] }

var base = env("BASE_URL", "http://localhost:8080")

scenario "creates an order" {
  let order = http "create" {
    post: "${base}/orders"
    body: { item: "book", quantity: 2 }
    expect {
      status: 201
      time: <500ms
      body: { id: int & >0, status: "new" | "paid" }
    }
  }
  check order.body.total == order.body.quantity * 10, "wrong total"
}
```

## Structure of a file

| Declaration | What it is for |
|---|---|
| `suite "name" { ... }` | name and options: `tags`, `serial`, `timeout`, `lock` |
| `use "lib/x.soyyo" as x` | imports components, `var` and `let` from another file |
| `var name = default` | a value that `--var name=...` can change |
| `let name = value` | a fixed value or a reusable shape |
| `plugin name = "./program"` | creates an action from an external program |
| `component name(a, b = 1) { ... }` | reusable steps |
| `before { }` / `after { }` | once per suite; every scenario can use the `let` of before |
| `before each { }` / `after each { }` | around each scenario |
| `scenario "name" { ... }` | a test |

A file without `scenario` is a library: it can be imported, but does not run by itself.

## Steps

Inside a block:

| Statement | Effect |
|---|---|
| `action "description" { ... }` | runs |
| `let r = action { ... }` | runs and keeps the result |
| `let x = value` | keeps a value |
| `check condition, "message"` | compares values with each other |
| `parallel { ... }` | runs the statements at the same time |
| `after { ... }` | schedules cleanup for the end of the scenario |
| `log "text"` | appears in the output |

Fields that every step accepts, including calls to components:

- `expect`: the expected shape of the result
- `eventually: 5s`: tries again until it passes or the time is over; `every: 100ms` changes the interval (default 250ms)
- `while: { status: 503 }`: with `eventually`, tries again only while the result has this shape
- `timeout: 2s`: limit for each attempt (default 30s)
- `when: condition`: skips the step if it is false

By default `eventually` tries again after any failure. With `while`, a result that will not change fails at once, instead of using up the time:

```soyyo
scenario "waits for the payment" {
  http {
    get: "http://localhost:8080/orders/1"
    eventually: 30s
    while: { body.status: "pending" | "processing" }
    expect { body.status: "paid" }
  }
}
```

After each attempt: if `expect` passes, the step ends; if not, and the result matches `while`, it tries again; otherwise it fails. When there is no result, as in a refused connection, it keeps trying. Be careful with `eventually` in requests that create something: if the answer is lost after the service has done the work, the next attempt does it again.

To repeat a step: `http "deletes ${id}" for id in [1, 2] { ... }`. The result is a list.

The first step that fails ends the scenario. An `expect` shows every difference at once.

**Defaults that avoid tests passing by mistake:** without `expect.status`, `http` requires status < 400; without `expect.code`, `exec` requires code 0.

## HTTPS and certificates

With a public certificate there is nothing to do. For an internal service, tell which authority issued its certificate; if it asks who is calling (mTLS), add yours:

```soyyo
scenario "calls an internal service" {
  http {
    get: "https://orders.internal/health"
    tls: {
      ca: file("certs/ca.pem")
      cert: file("certs/client.pem")
      key: secret(file("certs/client.key"))
    }
  }
}
```

| Field | What it is |
|---|---|
| `ca` | an authority to trust, besides the ones of the system |
| `cert` | the certificate that identifies the client |
| `key` | its key, without a passphrase; may be left out if it is in the same text as `cert` |

All of them are PEM text, not paths: read a file with `file(...)`, or a variable of the CI with `env(...)`. The key never shows up in messages and reports.

To use the same certificates in many steps, keep them in a `let`: `let internal = { ca: file("certs/ca.pem") }`, and then `tls: internal`.

`insecure: true` turns the check of the server off. Prefer `ca`: with it, the test also notices an expired certificate or one with the wrong name.

## Databases

`sql` works with PostgreSQL, MySQL and SQLite. The start of `url` picks the database:

| url | Database | Args |
|---|---|---|
| `postgres://user:password@host:5432/db` | PostgreSQL | `$1`, `$2` |
| `mysql://user:password@host:3306/db` | MySQL and MariaDB | `?` |
| `sqlite:app.db`, `sqlite:///folder/app.db` | SQLite; a relative path starts at the folder of the `.soyyo` file | `?` |
| `sqlite::memory:` | SQLite in memory; each scenario has its own, which starts empty | `?` |

What comes after `?` goes to the driver, as in `?sslmode=disable` or `?_pragma=foreign_keys(1)`.

```soyyo
scenario "keeps the order" {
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

Rows have the same types in every database: numbers, texts, `null`, JSON columns as objects, and dates as text that matches `datetime`, in UTC. Three differences remain: MySQL returns 0 and 1 for booleans, binary columns come as `\x00ff`, and PostgreSQL arrays come as text, such as `{a,b}`. `query` runs one command; `script` runs several and does not take `args`. A transaction or `set` in a step ends with it.

## gRPC

```soyyo
scenario "creates an order" {
  grpc "create" {
    url: "grpc://localhost:9090"
    call: "shop.v1.Orders/Create"
    headers: { authorization: "Bearer ${secret(env("TOKEN", "tok"))}" }
    body: { item: "book", quantity: 2 }
    expect { body: { id: >0, status: "NEW", created_at: datetime } }
  }
  grpc "unknown order" {
    url: "grpc://localhost:9090"
    call: "shop.v1.Orders/Get"
    body: { id: 999 }
    expect { status: "NOT_FOUND" }
  }
}
```

There is no code to generate. The messages come from the server, if it has **reflection** on, or from the `.proto` files:

| Field | What it is |
|---|---|
| `url` | `grpc://` without encryption, `grpcs://` with TLS; certificates go in `tls`, as in `http` |
| `call` | package, service and method: `"shop.v1.Orders/Create"` |
| `proto` | `"api/orders.proto"`, for a server without reflection. In a list, a folder is one more place to look for imports: `["api/orders.proto", "third_party"]` |
| `count` | in a stream, how many messages to wait for; without it, waits for the server to end |

- **Status:** the name of the code, such as `"NOT_FOUND"`. Without `expect.status`, the step requires `"OK"`. The text of the error is in `message`.
- **Streams from the server:** the answers are in `messages`, not in `body`. A stream that never ends needs `count`.
- **Values:** the names are the ones in the `.proto`. Enums are texts, `bytes` are base64, `Timestamp` matches `datetime`, and `Duration` compares with `5s`. A field that did not come and has presence (`optional`, messages, `oneof`) is `absent`; the others come with zero or empty.

Methods that receive a stream are not supported yet.

## MongoDB

```soyyo
scenario "saves the order" {
  let db = "mongodb://localhost:27017/shop"

  let r = mongo { url: db, insert: "orders", docs: [{ number: 7, status: "new", at: { "$date": now() } }] }
  after { mongo { url: db, delete: "orders", filter: { number: 7 } } }
  mongo { url: db, update: "orders", filter: { _id: { "$oid": r.ids[0] } }, set: { status: "paid" } }
  mongo "finds it" {
    url: db
    find: "orders"
    filter: { number: 7 }
    expect { docs: [{ status: "paid", at: datetime }] }
  }
}
```

| Field | What it does | Result |
|---|---|---|
| `find` | searches with `filter`, `sort`, `limit` and `fields` | `docs`, `count` |
| `insert` | writes `docs` | `ids`, `affected` |
| `update` | changes every document that matches `filter`, with `set` or, for operators, `change: { "$inc": { total: 1 } }` | `affected` |
| `delete` | deletes every document that matches `filter` | `affected` |
| `aggregate` | runs a `pipeline` | `docs`, `count` |
| `command` | any other command, as in `{ dropDatabase: 1 }` | `result` |

- The database is part of `url`, and is required.
- In results, ids and dates become text. In what you send, say the type: `{ "$oid": id }`, `{ "$date": now() }`, `{ "$numberDecimal": "12.50" }`. A text never matches an id or a date.
- For a field inside an object, use quotes: `filter: { "address.city": "Recife" }`. Without them, MongoDB compares the whole object.
- `update` and `delete` require `filter`; `filter: {}` means the whole collection.

## Messages in Kafka

`kafka` publishes with `produce`, or waits for messages with `consume`:

```soyyo
scenario "announces the paid order" {
  let broker = "kafka://localhost:9092"
  let id = uuid()

  http { post: "http://localhost:8080/orders", body: { id: id } }

  kafka "the event arrived" {
    url: broker
    consume: "orders"
    where: { key: id }
    timeout: 10s
    expect { messages: [{ value: { status: "paid" } }] }
  }
  kafka "publishes" { url: broker, produce: "payments", key: id, value: { id: id, ok: true } }
}
```

- `consume` sees what was published since the scenario began, even before the step. `from: "start"` reads the whole topic.
- `where` is a shape: only the messages that match count. Use an id of the test, so scenarios in parallel do not mix.
- It waits for `count` messages (default 1) until `timeout`. `count: 0` requires that none arrives, and always waits the whole `timeout`: use a short one.
- It reads without a consumer group: it does not take messages from the application.
- `url` is `host:9092,other:9092`, a list, or `kafka://user:password@host:9092?tls=true&sasl=scram-sha-256`. `sasl` is `plain` (default), `scram-sha-256` or `scram-sha-512`; `tls` is `true` or `skip-verify`.
- `value` is parsed JSON, or text. Avro and Protobuf messages come as `\x00ff`.

## Messages in RabbitMQ

A message published before a queue exists is lost, so the test has to listen before it causes the message:

```soyyo
scenario "announces the paid order" {
  let url = "amqp://guest:guest@localhost:5672"
  let id = uuid()

  let events = rabbitmq "listens" { url: url, listen: "orders", key: "order.*" }
  http { post: "http://localhost:8080/orders", body: { id: id } }

  rabbitmq "the event arrived" {
    url: url
    consume: events.queue
    where: { value.id: id }
    timeout: 10s
    expect { messages: [{ key: "order.paid", value: { status: "paid" } }] }
  }
  rabbitmq "publishes" { url: url, publish: "orders", key: "order.shipped", value: { id: id } }
  rabbitmq "asks for a job" { url: url, send: "jobs", value: { id: id } }
}
```

- `listen` creates a temporary queue bound to the exchange, only for this scenario, and gives its name in `queue`. `key` accepts one or a list, with `*` and `#` in topic exchanges; the default is `#`. In `before`, the queue serves the whole suite.
- `consume` waits for `count` messages (default 1) that match `where`, until `timeout`. `count: 0` requires that none arrives, and waits the whole `timeout`.
- In a queue of the application, `consume` **takes** the messages that match; the others go back to it. To only observe, use `listen`.
- `publish` sends to an exchange, and `send` straight to a queue. If no queue receives the message, the step fails: RabbitMQ would throw it away without a word.
- Except for the queue of `listen`, nothing is created: an exchange or queue that does not exist is an error.
- `properties` has `content_type`, `correlation_id`, `reply_to`, `message_id`, `type`, `app_id`, `expiration` and `priority`.
- `url` is `amqp://user:password@host:5672/vhost`, or `amqps://` for TLS.

## Assertions

Write the shape of the result. An exact value is just the strictest shape.

| Shape | Accepts |
|---|---|
| `201`, `"book"`, `true`, `null` | exactly that |
| `>0`, `<=500ms`, `!=""` | comparison |
| `=~'^ORD-\d+$'`, `!~'error'` | regex, matches or does not match |
| `int`, `string`, `uuid`, `datetime`... | type or format |
| `int & >0 & <100` | every condition |
| `"new" \| "paid"` | any of them |
| `!"canceled"` | anything but that |
| `{ a: int }` | object with these fields; extra fields are accepted |
| `{ a?: int }` | optional field |
| `{ a: absent }` | the field must not exist |
| `exact({ a: int })` | refuses extra fields, in this level of the object |
| `[1, 2]` | exactly these items |
| `[...int]` | list of any size, all int |
| `[1, ...]` | starts with 1 |
| `contains({ id: 3 })` | some item matches; in a text, contains the piece |
| `len(>2)` | size |
| `one_of(list)` | any item of a list, from a file or an answer |
| `format("###-##", string)` | a text with this punctuation |
| `secret(string)` | the same as the shape inside, and hides the value |

Paths with dots avoid nesting: `body.items.0.id: 7`. Names with a hyphen need quotes: `"content-type": =~"json"`.

Two dates with time are compared by the moment, not as text, so different time zones work: `expires_at: >now()`.

Shapes are values: name them with `let`, join them with `+`, use `is` inside a `check`.

```soyyo
let Order = { id: int & >0, total: >=0 }

scenario "shapes" {
  let r = { id: 1, total: 10, item: "book" }
  check r is Order
  check r is Order + { item: string }
}
```

A shape can mention itself, for data that repeats inside itself at any depth. It can also mention another one that mentions it back, in any order:

```soyyo
let Category = { name: string, children: [...Category] }
let Comment = { text: string, reply: Comment | null }

scenario "categories inside categories" {
  let books = { name: "Books", children: [{ name: "Fiction", children: [{ name: "Horror", children: [] }] }] }
  check books is Category
  check fake(Comment) is Comment
}
```

It needs somewhere to stop: a list that can be empty, `| null` or an optional field. `fake` creates a few levels and stops.

## Fake data

`fake(shape)` is the opposite of `is`: it creates a value that the shape accepts. The same shape creates the request and checks the answer.

```soyyo
let Address = { city: string, zip: =~'^\d{5}-\d{3}$' }
let Customer = { name: string & len(>2 & <40), email: email, age: int & >=18 & <=90, address: Address }

scenario "refuses a customer with no ${c.name}" for c in [
  { name: "email", without: { email: absent } },
  { name: "zip code", without: { address: { zip: absent } } },
] {
  http {
    post: "http://localhost:8080/customers"
    body: fake(Customer, c.without)
    expect { status: 422 }
  }
}
```

The second argument sets fields, at any level. What you write there is not checked against the shape, so it can be invalid on purpose:

| In the second argument | Result |
|---|---|
| a field that is not mentioned | is generated |
| a value, `null` included | is used as it is |
| a shape, as in `int & >100` | generates from it |
| `{ ... }` | joins with the generated object |
| `exact({ ... })` | replaces the whole object |
| `absent` | the field is not there |

If the value matters to the test, say so in the shape or in the second argument. Without a limit, `string` has 8 letters, `int` and `number` go from 1 to 1000, dates are in the last year and `[...T]` has 1 to 3 items. An `int` repeats soon: for a unique id use `uuid` or a wide range.

Dates almost always need a limit: with none, a birthday would be of a baby, and an expiry date would have passed. `now(offset)` gives a moment relative to the run, so the test doesn't expire:

```soyyo
let Payment = {
  payer: { birthday: date & >="1950-01-01" & <="2007-12-31" }
  expires_at: datetime & >now() & <now(60 * 24h)  # in the next 60 days
}

scenario "dates that make sense" {
  let payment = fake(Payment)

  check payment is Payment
  check payment.expires_at > now(-1h)
}
```

- `one_of(list)` accepts any item of a list, as in `one_of(json(file("cities.json")))`.
- `format("###-##", x)` puts punctuation in a text. With a shape, it checks and generates.
- `check_digits(shape, { mod: 11, digits: 2, weights: [...] })` is a text followed by its check digits. The weights go from right to left and repeat; `sum: "digits"` is the Luhn algorithm. The examples have ready shapes for Brazilian documents, EAN, ISBN and IMEI.

Every run creates new data. When a scenario that uses random data fails, the failure shows the command that repeats it, as in `soyyo run orders.soyyo:12 --seed k3f9x2m7qa@2026-12-29`. The seed also repeats `uuid()`, `random_int` and `random_string`, but not `now()`. Data that the first run left in a database may collide with the repeated one. If you used `--var`, repeat it too.

A `fake` in a `let` outside the scenarios runs once, and every scenario sees the same value.

## JSON Schema and OpenAPI

If your team already has a JSON Schema, bring it with `use`. It becomes a shape like any other: the name of the module is the whole schema, and after the dot comes a definition from `$defs` or `definitions`.

```soyyo
use "schemas/order.json" as order

scenario "creates an order" {
  let sent = fake(order.New, { quantity: 2 })

  http {
    post: "http://localhost:8080/orders"
    body: sent
    expect { status: 201, body: order & { quantity: 2 } }
  }
}
```

A failure shows the line of the schema and, when the rule depends on another field, why it applies:

```
body.installments  schemas/order.json:14
  expected  the field, with any value
  got       (no such field; there is: id, quantity, payment)
  hint      this rule applies because `payment` is "card"
```

- Versions 4 to 2020-12 work, in `.json`, `.yaml` or `.yml` files. A `$ref` can point to the same file or to another one on the disk, but nothing is downloaded from the internet.
- Add what matters to the test with `&`, as in `order & { status: "paid" }`.
- A field that the schema does not mention is accepted, unless it has `"additionalProperties": false`. One that is not in `required` may be missing.
- `format` is checked for `uuid`, `email`, `date`, `date-time` and `uri`.
- `soyyo check` warns about what will not be checked, such as `unevaluatedProperties` and regexes with `(?!...)`, about rules with a wrong name, such as `requried`, and about broken definitions that no test uses.
- In YAML, a value such as `1.10`, `null` or `true` is only a text in quotes. `soyyo check` warns when it does not fit the type.
- A schema generated from the code of the API changes together with it, mistakes included. It checks the format; what the API should do still goes in `expect` and `check`.

An OpenAPI contract works the same way, and each schema in it is a shape:

```soyyo
use "api/openapi.yaml" as api

scenario "pays an order" {
  http {
    post: "http://localhost:8080/payments"
    body: fake(api.Payment, { type: "card" })
    expect { status: 201, body: api.Order & { status: "paid" } }
  }
}
```

- OpenAPI 3.0, 3.1 and 3.2 and Swagger 2.0 work, in YAML or JSON. The parameters and answers of a Swagger 2.0 contract need to be in the contract itself; `soyyo check` warns when they are in another file.
- The contract is not a shape: always say which schema, as in `api.Order`. A name with a hyphen goes in quotes: `api."order-item"`.
- `nullable` accepts `null`, `format: int32` checks the range, and with a `discriminator` the failure talks only about the alternative that the field chooses.
- A field with `format: password` is a `secret`: its value is hidden in the output and in the reports.
- `readOnly` and `writeOnly` change nothing in `api.Order`: the shape has every field.

You can also call each operation by its `operationId`. The method and the path come from the contract, and the answer is always checked against it:

```soyyo
use "api/openapi.yaml" as api

let base = "http://localhost:8080"

scenario "creates and reads an order" {
  let created = api.createOrder {
    url: base
    body: fake(api.NewOrder, { quantity: 2 })
    expect { status: 201, body.status: "new" }
  }

  api.getOrder {
    url: base
    path: { id: created.body.id }
    query: { details: true }
  }
}
```

- `soyyo list api/openapi.yaml` shows every operation as a step ready to copy. `--match orders` chooses by the name, the path or the summary.
- Without an `operationId`, or if you prefer, use the method and the path, exactly as they are in the contract: `api."GET /orders/{id}" { url: base, path: { id: 7 } }`. An `operationId` that is not a simple name also goes in quotes, as in `api."orders/get"`.
- `url` is the address of the API, without the path. If the contract has a prefix in `servers`, such as `/v1`, include it: `url: "${base}/v1"`.
- `path` has the values that go between braces in the path, and `query` accepts only what the contract declares. `soyyo check` finds a wrong name, or a missing value in `path`, without calling the API.
- A list or an object in `query` goes the way the contract says, with its `style` and `explode`. In `http`, an object there is an error: write each part, as in `query: { "filter[status]": "new" }`.
- The other fields are the ones of `http`: `body`, `headers`, `auth`, `expect`, `eventually` and so on. The result is the same too: `created.body.id`, `created.status`.
- A status that the contract does not have, another `content-type` or a body that does not fit is a failure, even with no `expect`. A `writeOnly` field in the answer is one too.
- A status of 400 or more still has to be expected, as in `http`: `expect { status: 404 }`. The body is then checked against what the contract says about 404.
- Fields that the contract does not mention are accepted. To refuse them, use `exact`: `expect { body: exact(api.Order) }`. It looks only at the first level; in a list, it goes in each item: `[...exact(api.Order)]`. To refuse them in every step, put `additionalProperties: false` in the contract.
- The request is not checked, so you can send a wrong body on purpose. To call something that the contract does not have, use `http`.
- If the API refuses a request that the test expected to work, the hint says what the contract knows: a required field that was not sent, a wrong type, authentication that is missing in a 401, the prefix of `servers` that `url` does not have in a 404, or a redirect that the step followed by mistake.

Each body of an operation is a shape too, even when the contract gives it no name:

```soyyo
use "api/openapi.yaml" as api

scenario "the bodies of an operation" {
  let sent = fake(api.createOrder.request, { quantity: 2 })
  check sent is api.createOrder.request

  check { status: "new" } is api.createOrder.response.201
}
```

- `request` is the body that goes, without the `readOnly` fields, such as an `id` that the server creates. `response.201` is the body that comes with that status, and refuses the `writeOnly` ones, such as a password.
- Use the status as it is in the contract: `response.201`, `response.default`, `response."4XX"`. By the path, it is `api."POST /orders".request`.
- They are ordinary shapes: they work in `let`, `expect`, `fake`, `exact`, `&`, and in the message of a queue. In a step such as `api.createOrder { }`, you don't need them to check the answer.

## Reuse

```soyyo
let base = "http://localhost:8080"

component temporary_order(token, item = "book") {
  doc: "Creates an order and deletes it when the scenario ends"
  let r = http "create" {
    post: "${base}/orders"
    auth: { bearer: token }
    body: { item: item }
    expect { status: 201 }
  }
  after { http "delete" { delete: "${base}/orders/${r.body.id}", auth: { bearer: token } } }
  return r.body
}

scenario "uses the component" {
  let order = temporary_order { token: "abc" }
  check order.id > 0
}
```

The `after` of a component runs when the scenario that called it ends, even if it fails. Cleanup runs from last to first. Put `after` right after the step that creates the resource: it only counts from the point where it appears.

From another file, call it with the module name:

```soyyo
use "lib/shop.soyyo" as shop

scenario "uses the module" {
  let session = shop.login { user: "ana" }
  shop.temporary_order { token: session.token, quantity: 3 }
}
```

## One scenario, many inputs

```soyyo
scenario "refuses ${c.name}" for c in [
  { name: "zero", quantity: 0 },
  { name: "negative", quantity: -1 },
] {
  http { post: "http://localhost:8080/orders", body: { quantity: c.quantity }, expect { status: 422 } }
}
```

The list can come from a file: `for c in json(file("cases.json"))`.

## Parallelism

Scenarios from every file run in parallel, up to `--parallel N` at a time. That is why each scenario should create its own data.

- `suite "x" { serial: true }`: the scenarios of this file run in order, one at a time
- `lock: "stock"`: scenarios with the same lock never run together, even in different files
- `parallel { ... }`: simultaneous steps inside a scenario

```soyyo
scenario "asks two services at once" {
  parallel {
    let stock = http { get: "http://localhost:8080/stock" }
    let price = http { get: "http://localhost:8080/price" }
  }
  check stock.body.units * price.body.value > 0  # what was named inside can be used after
}

scenario "changes the stock" {
  lock: "stock"
  http { put: "http://localhost:8080/stock", body: { units: 3 } }
}
```

## Performance

```soyyo
scenario "fast query" {
  repeat: 100
  perf: { p95: <300ms, error_rate: <1% }
  http { get: "http://localhost:8080/orders" }
}
```

`perf` looks at the duration of the scenario over all the repetitions. Fields: `p50`, `p90`, `p95`, `p99`, `min`, `max`, `mean`, `error_rate`. Any repetition that fails still fails the run.

## Options of a scenario

They go at the beginning of the scenario, before the steps:

| Option | What it does |
|---|---|
| `tags: ["smoke"]` | groups, to choose with `--tag` |
| `when: condition` | skips the scenario if it is false; it is reported as skipped |
| `timeout: 1m` | limit for the whole scenario |
| `lock: "stock"` | never at the same time as others with this lock |
| `repeat: 100` | runs it many times |
| `perf: { p95: <300ms }` | limits for the duration, over the repetitions |
| `doc: "..."` | explanation for whoever reads |

```soyyo
scenario "pays for real" {
  doc: "Charges a test card, so it only runs in staging"
  tags: ["slow"]
  when: env("STAGING", "") != ""
  timeout: 2m
  http { post: "http://localhost:8080/payments", body: { amount: 10 }, expect { status: 201 } }
}
```

## Values

- Text: `"with ${interpolation}"`, `'literal, good for regex'`, `"""several lines"""`. For a literal `${` write `\${`.
- Numbers `10`, `1.5`; durations `500ms`, `2s`, `1m30s`, `30 * 24h`; percentage `1%`; size `10kb`.
- Access: `r.body.items.0.id`, `r.body.items[-1]`, `r.headers."content-type"`.
- `value ?? default` covers null and a missing field.
- `secret(value)` hides the value in every output, report and telemetry. With a shape, as in `secret(string)`, it checks a value that arrives and hides it.
- `now()` is the current moment; `now(24h)` is one day ahead, and `now(-1h)`, one hour ago.
- `+` adds numbers, joins lists and joins objects (the one on the right wins).

```soyyo
scenario "values" {
  let order = { items: [{ name: "book", price: 10 }, { name: "pen", price: 2.5 }], note: null }

  check order.items[-1].name == "pen"
  check sum(pluck(order.items, "price")) == 12.5
  check (order.note ?? "no note") == "no note"
  check order + { note: "gift" } is { note: "gift", items: len(2) }
  check "${len(order.items)} items" == "2 items"
}
```

There is no `if` and no function definition. Use `when`, `for` and components; for real logic, an `exec` or a plugin.

Put `secret` in the `expect` of the step that receives the value, so it is hidden even when that step fails:

```soyyo
let Session = { token: secret(string & len(>10)), refresh?: secret(string) }

scenario "logs in" {
  http {
    post: "http://localhost:8080/login"
    body: { user: "ana", password: secret(env("PASSWORD", "secret123")) }
    expect { status: 200, body: Session }
  }
}
```

- The value is hidden everywhere it appears, not only in that field, and also when it does not match the shape. The failure says only its type and size.
- If a required secret is not where the shape expects it, the step shows the names and types of the fields that came, without the values. An HTTP or gRPC error answer is still shown, because it explains the failure.
- `secret` hides one text or number. For an object or a list, mark each secret on its own, as in `[...secret(string)]`.
- A value with less than 3 characters is not hidden, and Soyyo warns you.

## Plugins

A plugin is any program. It receives `{"fields": {...}, "dir": "...", "traceparent": "..."}` on standard input and writes a JSON object to standard output. Exiting with a code other than zero is an error, and stderr becomes the message.

For safety, a plugin does not receive your environment variables, only basic ones such as `PATH`, `HOME` and `LANG`. Pass what it needs in fields, as in `token: secret(env("TOKEN"))`. A plugin is still a program running as you: use only those you trust.

```soyyo
plugin mqtt = ["python3", "./plugins/mqtt.py"]

scenario "publishes an event" {
  mqtt "reads the topic" { topic: "orders", eventually: 10s, expect { messages: contains({ id: 1 }) } }
}
```

## Running

`soyyo run` runs the scenarios of the current folder. Choose less with a path or an option:

```
soyyo run tests                     # a folder
soyyo run tests/orders.soyyo        # a file
soyyo run tests/orders.soyyo:12     # only the scenario at line 12
soyyo run tests --tag smoke         # only this tag; '!slow' excludes
soyyo run tests --match payment     # by name
```

In a folder, `soyyo` reads the subfolders too, except `node_modules`, `vendor` and those whose name starts with `.` or `_`. `soyyo list tests` shows the scenarios and their tags, without running anything.

| To... | Use |
|---|---|
| see every step, not only the ones that failed | `-v` |
| see only the failures | `-q` |
| start nothing new after the first failure | `--fail-fast` |
| change a `var` | `--var base=http://other`, or `--vars staging.json` for several |
| repeat the random data of a run that failed | `--seed`, with the command that the failure shows |
| find a test that fails now and then | `--repeat 50` |
| run fewer scenarios at the same time | `--parallel 2`; the default is twice the number of cores |
| give more time to every step | `--timeout 1m`; the default is `30s` |

`soyyo help` shows every option. The exit code tells the CI what happened:

| Code | Meaning |
|---|---|
| 0 | everything passed |
| 1 | a test failed, or a time went over `--max-regression` |
| 2 | there is a mistake in the files or in the options, no scenario ran, or a report could not be written |

## Reports and telemetry

The terminal shows what failed. To keep the result or take it somewhere else, ask for a report. You can ask for several at once:

```
soyyo run tests \
  --report html=report.html \
  --report junit=report.xml \
  --report json=run.json
```

| Report | What it is for |
|---|---|
| `html` | for people: a single file, which opens with no internet, with the timeline, the requests, the answers and the slowest steps |
| `junit` | for the CI: most of them show each scenario as a test |
| `json` | for programs, and to compare with later runs |

The JSON has everything, so the others can be created from it later: `soyyo report run.json --html report.html`.

### Compare with a previous run

Keep the JSON of a good run, and compare the next ones with it:

```
soyyo run tests --report json=before.json
soyyo run tests --baseline before.json --max-regression 20%
```

It shows the steps that got faster or slower. With `--max-regression`, the run fails if one gets slower than that. It compares the median of each step or, from 20 runs of the step on, the p95. It ignores changes below 5 ms or 10%, which are usually noise: with `--repeat 20`, the comparison is more reliable. To compare two files with no new run, use `soyyo compare before.json after.json`.

For a fixed limit, such as "95% in less than 300 ms", use `perf` in the scenario.

### Send to OpenTelemetry

Soyyo sends traces and metrics to any tool that receives OTLP over HTTP, such as Jaeger, Grafana or a collector:

```
soyyo run tests --otel http://localhost:4318
```

- **Traces:** each scenario is a trace, and each step is a bar in it, with the time and what was called: the address and the status, or the command of an `exec`. A failure goes with the line, what was expected and what came.
- **Metrics:** `soyyo.scenarios`, `soyyo.scenario.duration`, `soyyo.step.duration`, `soyyo.step.retries` and `soyyo.checks`.
- **Your application, too:** `http` and the steps of a contract send the `traceparent` header. If the application sends its traces to the same place, they appear inside the step that called it. `exec` and plugins receive the same in the variable `TRACEPARENT`.
- The bodies of the requests and of the answers do not go, and what is `secret` goes as `***`. If a comparison fails, the two values go, so mark as `secret` what can't leave.
- If the address does not answer, there is a warning and the result of the tests stays the same.

In the CI, the standard variables work in place of the option:

- `OTEL_EXPORTER_OTLP_ENDPOINT`: the address, as in `--otel`
- `OTEL_EXPORTER_OTLP_HEADERS`: headers, such as the key of the service: `api-key=abc`
- `OTEL_EXPORTER_OTLP_TRACES_ENDPOINT`: the whole address for the traces; alone, the metrics are not sent
- `OTEL_EXPORTER_OTLP_METRICS_ENDPOINT`: the whole address for the metrics, if they go to another place
- `OTEL_SERVICE_NAME`: the name that appears in the tool; the default is `soyyo`
- `OTEL_RESOURCE_ATTRIBUTES`: more information, such as `deployment.environment.name=staging`
- `TRACEPARENT`: links each scenario to the trace of the pipeline

## Messages

Every error has a code that never changes with the language, says what is wrong and gives a hint. `soyyo check` reports every problem of a file at once, without running anything:

```
orders.soyyo:4:3: error: there is no action `htpp`  [action.unknown]
     4 |   htpp { get: "${base}/orders" }
       |   ^^^^
  hint: did you mean `http`?
```

`--output json` in `check` and `run` gives the same as data: `code`, `message`, `hint` and position. Messages are in English by default; use `--lang pt-BR` or `SOYYO_LANG=pt-BR` for Brazilian Portuguese.

## Good practices

- One behavior per scenario, with a name that describes it.
- `eventually` instead of `sleep`.
- `fake` instead of fixed test data: tests that run together don't use the same record, and a new field changes in one place.
- `secret(string)` in the `expect` of every step that receives a token or a password.
- Check only what matters to the scenario: shapes accept extra fields on purpose.
- Run `soyyo check` after editing: it finds wrong names, fields and parameters without running anything.
