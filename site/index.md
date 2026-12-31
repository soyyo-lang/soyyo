---
layout: home
hero:
  name: Soyyo
  text: Integration tests you can read
  tagline: A small language and a single binary, for macOS, Linux and Windows. Tests run in parallel, and when one fails you see exactly what went wrong.
  image: { src: /mark.svg, alt: A golden soybean pod with three green beans, each with a check mark }
  actions:
    - { theme: brand, text: Get started, link: /start }
    - { theme: alt, text: I have an OpenAPI contract, link: /openapi }
    - { theme: alt, text: See the recipes, link: /recipes }
features:
  - title: Your OpenAPI contract is already a test
    details: Call each operation by its name. The method and the path come from the contract, and every answer is checked against it.
    link: /openapi
    linkText: Test from the contract
  - title: Real services
    details: HTTP, gRPC, PostgreSQL, MySQL, SQLite, MongoDB, Redis, Kafka, RabbitMQ, TCP and any command.
    link: /reference/actions
    linkText: All the actions
  - title: Test data from the same shape
    details: You describe a customer once. The shape creates the data that you send and checks the answer that comes back.
    link: /guide/fake-data
    linkText: Fake data
  - title: Mistakes found while you write
    details: The editor, soyyo check and your AI assistant point out the same wrong names and fields, with a hint for each. It is all in the same binary.
    link: /editors
    linkText: Editors and AI assistants
  - title: Fast, without sleep
    details: Scenarios run in parallel, and eventually waits only until the result has the shape you expect.
    link: /learn/wait
    linkText: Wait without sleep
  - title: Results for people and machines
    details: HTML, JUnit and JSON reports, time limits, comparison with the previous run, and OpenTelemetry.
    link: /recipes#set-a-time-limit
    linkText: Time limits and comparison
---

## Say what you expect

```soyyo
let base = "http://localhost:8080"

scenario "creates an order" {
  http "create" {
    post: "${base}/orders"
    headers: { authorization: "Bearer ${env("TOKEN")}" }
    body: { item: "book", quantity: 2 }
    expect {
      status: 201
      body: { id: int & >0, status: "paid", total: 20 }
    }
  }
}
```

## Start from the contract you already have

If the API has an OpenAPI contract, or a Swagger 2.0 one, you don't have to describe the answer. Bring the file and call the operations:

```soyyo
use "openapi.yaml" as shop

let base = "http://localhost:8080"

scenario "creates and reads an order" {
  let created = shop.createOrder { url: base, body: fake(shop.NewOrder), expect { status: 201 } }
  shop.getOrder { url: base, path: { id: created.body.id } }
}
```

If the API answers something that the contract does not promise, the test fails and shows the line of the contract, with no `expect` to write:

```
✗ orders › creates and reads an order 7.2ms
    shop.getOrder GET /orders/1  orders.soyyo:7
      body.total  openapi.yaml:88
        expected  number
        got       "20"
```

You don't have to write the steps from scratch either: `soyyo list openapi.yaml` shows each operation as a step ready to copy. See how in [Test from your OpenAPI contract](/openapi).

## Describe once, use twice

The shape that checks the answer also creates the test data. Say only what matters to each test; the rest is generated.

```soyyo
let base = "http://localhost:8080"
let Customer = { name: string & len(>2 & <40), email: email, age: int & >=18 & <=90 }

scenario "creates a customer" {
  let customer = fake(Customer)
  http { post: "${base}/customers", body: customer, expect { status: 201, body: customer } }
}

scenario "refuses a minor" {
  http { post: "${base}/customers", body: fake(Customer, { age: 17 }), expect { status: 422 } }
}

scenario "lists the customers" {
  http { get: "${base}/customers", expect { body: [...Customer] } }
}
```

Every run uses new data, so tests don't collide. If one fails, the output has the command that repeats it with the same data: `soyyo run customers.soyyo:4 --seed k3f9x2m7qa@2026-12-29`. More in [Fake data](/guide/fake-data).

Does your team already have a **JSON Schema**? Bring the file, and it becomes a shape like the others:

```soyyo
use "schemas/customer.json" as Customer

scenario "lists the customers" {
  http { get: "http://localhost:8080/customers", expect { body: [...Customer] } }
}
```

It works for the messages of a queue and the documents of a database too, and `fake(Customer)` creates the data. More in [JSON Schema and OpenAPI](/guide/schemas).

## Know what went wrong

```
✗ orders › creates an order 8.4ms
    http create  orders.soyyo:4
      body.status  line 10
        expected  "paid"
        got       "new"
      → POST http://localhost:8080/orders
        authorization: ***
        content-type: application/json

        {"item":"book","quantity":2}
      ← 201 Created
        content-type: application/json

        {"id":1,"item":"book","quantity":2,"total":20,"status":"new"}
```

The request, the answer and the line are right there, and the token is not.
