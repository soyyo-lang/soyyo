---
layout: home
hero:
  name: Soyyo
  text: Integration tests you can read
  tagline: A small language and a single binary. Tests run in parallel, and when one fails you see exactly what went wrong.
  image: { src: /mark.svg, alt: A golden soybean pod with three green beans, each with a check mark }
  actions:
    - { theme: brand, text: Get started, link: /start }
    - { theme: alt, text: See the recipes, link: /recipes }
features:
  - title: Real services
    details: HTTP, gRPC, PostgreSQL, MySQL, SQLite, MongoDB, Redis, Kafka, RabbitMQ, TCP and any command.
  - title: Mistakes found before running
    details: soyyo check reports every wrong name, field and argument at once, with a hint for each.
  - title: Fast, without sleep
    details: Scenarios run in parallel, and eventually waits only until the result has the shape you expect.
  - title: Results for people and machines
    details: HTML, JUnit and JSON reports, time limits, comparison with the previous run, and OpenTelemetry.
  - title: Help while you write
    details: Language server and MCP server inside the same binary. The editor, the CI and your AI assistant give the same answer.
  - title: Simple to adopt
    details: One file to download, for macOS, Linux and Windows. Messages in English and Portuguese.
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
