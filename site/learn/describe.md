# 2. Describe the result

Real answers change: ids, dates and totals are different every time. So, instead of comparing with an exact value, you describe the **shape** of what you expect.

## A shape

```soyyo [stock.soyyo]
scenario "the stock makes sense" {
  http {
    get: "http://127.0.0.1:8099/stock"
    expect {
      status: 200
      time: <1s
      headers: { "content-type": =~"json" }
      body: { units: int & >=0 }
    }
  }
}
```

Each field uses a different kind of shape:

| You write | It accepts |
|---|---|
| `200` | exactly that |
| `<1s` | anything below |
| `=~"json"` | a text that matches the regex |
| `int & >=0` | an integer **and** not negative |

An exact value is just the strictest shape, so you can mix them freely.

## Give the shape a name

When a shape describes something from your business, name it. You can also test shapes with no server at all, using `check`:

```soyyo [shapes.soyyo]
let Order = {
  id: int & >0
  item: string & !=""
  status: "new" | "paid" | "shipped"  # one of these
  coupon?: string  # may be missing
  tags: [...string]  # a list of any size
}

scenario "an order has the right shape" {
  let order = { id: 7, item: "book", status: "paid", tags: ["gift", "fragile"], total: 20 }

  check order is Order
  check order.tags is contains("gift") & len(2)
}
```

`total` is not in the shape, and the test passes anyway. **Extra fields are accepted**, so a new field in the API doesn't break your tests. When they matter, use `exact({ ... })`.

## Every difference at once

<!-- fails: "new" | "paid" | "shipped" -->
```soyyo [differences.soyyo]
let Order = { id: int & >0, status: "new" | "paid" | "shipped", tags: [...string] }

scenario "shows every difference at once" {
  let order = { id: 0, status: "lost", tags: ["gift", 3] }
  check order is Order
}
```

```
    check order is Order  differences.soyyo:5
      order.id  line 1
        expected  >0
        got       0
      order.status  line 1
        expected  "new" | "paid" | "shipped"
        got       "lost"
      order.tags[1]  line 1
        expected  string
        got       3
```

You fix the three together, instead of running three times.

## Try it

Write the shape of a customer: an email, an age of at least 18, and a phone that may be missing.

::: details Answer
```soyyo [customer.soyyo]
let Customer = { email: email, age: int & >=18, phone?: string }

scenario "a customer" {
  check { email: "ana@example.com", age: 30 } is Customer
}
```
`email` is a ready-made type, like `uuid`, `date` and `datetime`. The [list of types](/reference/functions#types) has all of them.
:::

Next: [use one result in the next step](/learn/connect). Every shape is in [Assertions](/guide/assertions).
