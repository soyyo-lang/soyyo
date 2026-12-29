# 5. Stop repeating yourself

Every test so far logs in again and leaves orders behind. Time to fix both.

## A component

A **component** is a group of steps with a name. Put these two in a file of their own:

```soyyo [shop.soyyo]
var base = env("BASE_URL", "http://127.0.0.1:8099")

component login(user, password = "secret123") {
  doc: "Logs in and returns { token }"

  let r = http "logs in" {
    post: "${base}/login"
    body: { user: user, password: secret(password) }
    expect { body.token: secret(string) }
  }
  return { token: r.body.token }
}

component temporary_order(token, item = "book", quantity = 1) {
  doc: "Creates an order and deletes it when the scenario ends"

  let r = http "creates the order" {
    post: "${base}/orders"
    auth: { bearer: token }
    body: { item: item, quantity: quantity }
    expect { status: 201 }
  }
  after {
    http "deletes the order" { delete: "${base}/orders/${r.body.id}", auth: { bearer: token } }
  }
  return r.body
}
```

- Parameters with a value, such as `item = "book"`, are optional.
- `return` gives a result to whoever called.
- `after` schedules the cleanup. It runs when the scenario ends, **even if the test fails**.

A file with no scenario is a library: it only runs when another file uses it.

## Use it

```soyyo [orders.soyyo]
suite "Orders" { tags: ["orders"] }

use "shop.soyyo" as shop

before {
  let session = shop.login { user: "ana" }
}

scenario "three pens cost 30" {
  let order = shop.temporary_order { token: session.token, item: "pen", quantity: 3 }
  check order.total == 30
}

scenario "a new order is not paid yet" {
  shop.temporary_order { token: session.token, expect: { status: "new" } }
}
```

`before` runs once, and every scenario can use what it created: one login for the whole file. A component is called like an action, and accepts `expect` and `eventually` too.

```
soyyo run orders.soyyo -v
```

## They run at the same time

Scenarios run **in parallel**, in this file and across files. That is why each one creates its own order: they never depend on each other, nor on the order in which they run.

## Try it

Write a component `paid_order` that creates a temporary order, waits for the payment and returns the paid order.

::: details Answer
```soyyo [paid.soyyo]
use "shop.soyyo" as shop

component paid_order(token) {
  let order = shop.temporary_order { token: token }
  let r = http "waits for the payment" {
    get: "${shop.base}/orders/${order.id}"
    auth: { bearer: token }
    eventually: 5s
    expect { body.status: "paid" }
  }
  return r.body
}

scenario "gets paid" {
  let session = shop.login { user: "ana" }
  paid_order { token: session.token, expect: { status: "paid", total: 10 } }
}
```
Components can call others, and the cleanup of `temporary_order` still runs when the scenario ends.
:::

Next: [many cases, one scenario](/learn/cases).
