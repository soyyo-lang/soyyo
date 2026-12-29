# 3. Use one result in the next step

A real test tells a story: log in, create something, find it again. Each step needs something from the one before.

## Keep the result with `let`

```soyyo [order.soyyo]
let base = "http://127.0.0.1:8099"

scenario "buys a book" {
  let login = http "logs in" {
    post: "${base}/login"
    body: { user: "ana", password: secret("secret123") }
    expect { body.token: secret(string) }
  }
  let token = login.body.token

  let order = http "creates the order" {
    post: "${base}/orders"
    auth: { bearer: token }
    body: { item: "book", quantity: 2 }
    expect { status: 201, body: { id: int, status: "new" } }
  }

  http "finds it again" {
    get: "${base}/orders/${order.body.id}"
    auth: { bearer: token }
    expect { body: { id: order.body.id, item: "book" } }
  }

  check order.body.total == order.body.quantity * 10, "each book costs 10"
}
```

- `let order = http ...` keeps the whole result: `order.status`, `order.headers`, `order.body`.
- `${...}` puts a value inside a text.
- `body.token: ...` is the short form of `body: { token: ... }`.
- `secret("secret123")` hides a value that you write; `secret(string)` checks a value that arrives and hides it, even if the step fails. In the output and in the reports, both appear as `***`.

## `expect` or `check`?

`expect` looks at **one** result. `check` compares values **with each other**, such as a total with a quantity. The text at the end appears if it fails.

## See every step

```
soyyo run order.soyyo -v
```

```
✓ order › buys a book 13.0ms
    ✓ http logs in 0.62ms
    ✓ http creates the order 4.7ms
    ✓ http finds it again 7.6ms
    ✓ check order.body.total == order.body.quantity * 10
```

The first step that fails ends the scenario: without a token, there is no point in creating the order.

## Try it

Add a scenario that asks for an order without logging in, and expects to be refused.

::: details Answer
```soyyo [refused.soyyo]
scenario "refuses without a token" {
  http {
    get: "http://127.0.0.1:8099/orders/1"
    expect { status: 401, body.error: "not authorized" }
  }
}
```
Without `expect.status`, `http` fails on any status from 400 up. When the error is the goal, say so.
:::

Next: [wait without sleep](/learn/wait).
