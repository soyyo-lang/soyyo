# 4. Wait without sleep

In the shop, the payment is confirmed a moment **after** the order is created. Emails, queues and background jobs work the same way.

## The problem

This test looks right, and fails:

<!-- fails: expected  "paid" -->
```soyyo [too-soon.soyyo]
let base = "http://127.0.0.1:8099"

scenario "the order is paid" {
  let login = http { post: "${base}/login", body: { user: "ana", password: "secret123" } }
  let auth = { bearer: login.body.token }
  let order = http { post: "${base}/orders", auth: auth, body: { item: "book", quantity: 1 } }

  http "sees the payment" {
    get: "${base}/orders/${order.body.id}"
    auth: auth
    expect { body.status: "paid" }
  }
}
```

```
      body.status  line 11
        expected  "paid"
        got       "new"
```

A fixed pause would be a bad fix. Too short, the test fails on a slow day; too long, every run pays for it.

## The solution: `eventually`

```soyyo [payment.soyyo]
let base = "http://127.0.0.1:8099"

scenario "the order is paid" {
  let login = http { post: "${base}/login", body: { user: "ana", password: "secret123" } }
  let auth = { bearer: login.body.token }
  let order = http { post: "${base}/orders", auth: auth, body: { item: "book", quantity: 1 } }

  http "sees the payment" {
    get: "${base}/orders/${order.body.id}"
    auth: auth
    eventually: 5s
    every: 100ms
    expect { body.status: "paid" }
  }
}
```

It tries again until `expect` passes, for at most 5 seconds. The payment takes half a second, so that is how long the step takes.

`eventually` works in every action: a row that appears in the database, a port that opens, a command that starts to answer.

## Give up early with `while`

If the payment is **refused**, there is no point in trying for 5 seconds. Say in which state it is worth waiting:

```soyyo [patient.soyyo]
let base = "http://127.0.0.1:8099"

scenario "waits only while it is worth it" {
  let login = http { post: "${base}/login", body: { user: "ana", password: "secret123" } }
  let auth = { bearer: login.body.token }
  let order = http { post: "${base}/orders", auth: auth, body: { item: "book", quantity: 1 } }

  http "sees the payment" {
    get: "${base}/orders/${order.body.id}"
    auth: auth
    eventually: 5s
    while: { body.status: "new" }
    expect { body.status: "paid" }
  }
}
```

Any other status is final: the step passes or fails at once.

::: warning Be careful when the step creates something
`eventually` repeats the request. In a `post` that creates an order, that may create two. Create once, and wait in the step that reads.
:::

## Try it

`/unstable/anything` answers 503 twice, and then 200. Write a test that passes.

::: details Answer
```soyyo [unstable.soyyo]
scenario "the service recovers" {
  http {
    get: "http://127.0.0.1:8099/unstable/${uuid()}"
    eventually: 5s
    while: { status: 503 }
    expect { status: 200 }
  }
}
```
`uuid()` gives each run its own address, so one run doesn't affect the next.
:::

Next: [stop repeating yourself](/learn/reuse).
