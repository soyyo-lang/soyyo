# 6. Many cases, one scenario

What happens with quantity zero? Negative? Without an item? The steps are the same; only the data changes.

## A list of cases

```soyyo [invalid-orders.soyyo]
use "shop.soyyo" as shop

before {
  let session = shop.login { user: "ana" }
}

scenario "refuses an order with ${c.name}" for c in [
  { name: "no item", body: { quantity: 1 } },
  { name: "quantity zero", body: { item: "book", quantity: 0 } },
  { name: "negative quantity", body: { item: "book", quantity: -1 } },
] {
  http {
    post: "${shop.base}/orders"
    auth: { bearer: session.token }
    body: c.body
    expect { status: 422, body.error: contains("required") }
  }
}
```

```
✓ invalid-orders › refuses an order with no item 5.1ms
✓ invalid-orders › refuses an order with quantity zero 7.3ms
✓ invalid-orders › refuses an order with negative quantity 9.8ms
```

Each case is a test of its own: it has its own name, runs in parallel, and one failing doesn't stop the others. Use the variable in the name, so you can tell them apart.

## Cases from a file

For long lists, or lists that someone else writes, use a JSON file:

```
scenario "refuses an order with ${c.name}" for c in json(file("cases.json")) {
```

## Cases from a shape

In the list above, each case repeats the rest of the order. With [`fake`](/learn/describe#create-data-from-the-shape), a case has only what makes it different:

```soyyo [required-fields.soyyo]
use "shop.soyyo" as shop

let Order = { item: string & len(>2 & <20), quantity: int & >0 & <=10 }

before {
  let session = shop.login { user: "ana" }
}

scenario "refuses an order with ${c.name}" for c in [
  { name: "no item", change: { item: absent } },
  { name: "no quantity", change: { quantity: absent } },
  { name: "negative quantity", change: { quantity: -1 } },
] {
  http {
    post: "${shop.base}/orders"
    auth: { bearer: session.token }
    body: fake(Order, c.change)
    expect { status: 422, body.error: contains("required") }
  }
}
```

If the order gets a new field, you change the shape, and every case follows.

## Repeat a step

`for` also works in a step. The result is a list, in the same order:

```soyyo [many-orders.soyyo]
use "shop.soyyo" as shop

scenario "buys several items" {
  let session = shop.login { user: "ana" }
  let orders = shop.temporary_order for item in ["book", "pen", "bag"] { token: session.token, item: item }

  check pluck(orders, "item") == ["book", "pen", "bag"]
  check sum(pluck(orders, "total")) == 30
}
```

`pluck` takes one field of every item. The other functions are in the [reference](/reference/functions).

## Try it

Each unit costs 10. Test the total for 1, 3 and 10 units.

::: details Answer
```soyyo [totals.soyyo]
use "shop.soyyo" as shop

scenario "${n} units cost ${n * 10}" for n in [1, 3, 10] {
  let session = shop.login { user: "ana" }
  let order = shop.temporary_order { token: session.token, quantity: n }
  check order.total == n * 10
}
```
:::

Next: [take it to your project](/learn/project).
