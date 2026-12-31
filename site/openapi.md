# Test from your OpenAPI contract

If your API has an OpenAPI contract, or a Swagger 2.0 one, half of the test is already written: the method, the path, the fields and the status codes are all there. Bring the file in one line and call each operation by its name. **Every answer is checked against the contract, even if you don't write any `expect`.**

<!-- check -->
```soyyo
use "openapi.yaml" as shop

scenario "the order exists" {
  shop.getOrder { url: "http://localhost:8080", path: { id: 7 } }
}
```

There is no code to generate and nothing to import again: the file is read in every run. When the contract changes, the tests follow it.

## Try it with the shop

Open the [demo shop](/learn/first-test#open-the-shop) in one terminal. In another, download its contract:

```
curl -fsSLO https://raw.githubusercontent.com/soyyo-lang/soyyo/main/examples/api/openapi.yaml
```

Then create `shop-orders.soyyo` in the same folder:

```soyyo [shop-orders.soyyo]
use "openapi.yaml" as shop

let base = "http://127.0.0.1:8099"

before {
  let session = shop.login {
    url: base
    body: { user: "ana", password: secret("secret123") }
  }
  let auth = { bearer: session.body.token }
}

scenario "creates and reads an order" {
  let created = shop.createOrder {
    url: base
    auth: auth
    body: fake(shop.NewOrder)
    expect { status: 201 }
  }
  shop.getOrder { url: base, auth: auth, path: { id: created.body.id } }
}

scenario "an order that does not exist" {
  shop.getOrder {
    url: base
    auth: auth
    path: { id: 999999 }
    expect { status: 404 }
  }
}
```

```
✓ shop-orders › creates and reads an order 7.2ms
✓ shop-orders › an order that does not exist 7.5ms

PASSED  2 passed  4 steps, 36 checks in 11.6ms
```

You wrote no shape, and there were 36 checks. Almost all of them came from the contract:

| In the contract | In the test |
|---|---|
| `operationId`, method and path | the step: `shop.getOrder`, or `shop."GET /orders/{id}"` if there is no `operationId` |
| `parameters` | the names that `path` and `query` accept |
| schemas | shapes: `fake(shop.NewOrder)` creates a valid body, and `expect { body: shop.Order }` works in any step |
| the body of an operation | a shape too, even with no name: `shop.createOrder.request`, `shop.createOrder.response.201` |
| `responses` | the status, the `content-type` and the body, checked in every answer |
| `format: password` | a `secret`: the value never appears in the output |

## Get the steps ready

You don't have to write each step from the contract. `soyyo list` does it for you, with what each operation needs:

```
soyyo list openapi.yaml
```

```
use "openapi.yaml" as api

let base = "http://localhost:8080"
let token = secret(env("TOKEN"))

# POST /login
api.login { url: base, body: fake(api.Login), expect { status: 200 } }

# POST /orders
api.createOrder { url: base, auth: { bearer: token }, body: fake(api.NewOrder), expect { status: 201 } }

# GET /orders
api.listOrders { url: base, auth: { bearer: token }, expect { status: 200 } }

# GET /orders/{id}
api.getOrder { url: base, path: { id: 1 }, auth: { bearer: token }, expect { status: 200 } }

# DELETE /orders/{id}
api.deleteOrder { url: base, path: { id: 1 }, auth: { bearer: token }, expect { status: 204 } }
```

Copy the ones that you want into a scenario. In a big contract, `--match` chooses by the name, the path or the summary: `soyyo list openapi.yaml --match orders`. With the [MCP server](/editors), your AI assistant gets the same list, without having to read the whole contract.

## See when the API and the contract disagree

This contract promises that `units` is a text and that there is a `warehouse`. The shop does something else:

```json [drift.json]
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
              "required": ["units", "warehouse"],
              "properties": {
                "units": { "type": "string" },
                "warehouse": { "type": "string" }
              }
            } } }
          }
        }
      }
    }
  }
}
```

<!-- fails: body.warehouse -->
```soyyo [drift.soyyo]
use "drift.json" as shop

scenario "the stock follows the contract" {
  shop.getStock { url: "http://127.0.0.1:8099" }
}
```

```
✗ drift › the stock follows the contract 0.57ms
    shop.getStock GET /stock  drift.soyyo:4
      body.units  drift.json:14
        expected  string
        got       100
      body.warehouse  drift.json:15
        expected  string
        got       (no such field; there is: units)
```

Each difference shows the line of the contract that made the promise. The same happens with a status that the contract does not have, or with an HTML page in the place of JSON.

## Find mistakes before calling the API

`soyyo check` compares the test with the contract, without touching the network. In [VS Code and Zed](/editors), the same errors appear while you type, and after `shop.` the editor suggests the operations.

```
wrong.soyyo:4:8: error: `openapi.yaml` has no operation `getOrdr`  [contract.no_operation]
     4 |   shop.getOrdr { url: "http://127.0.0.1:8099", path: { id: 7 } }
       |        ^^^^^^^
  hint: did you mean `shop.getOrder`?

wrong.soyyo:5:3: error: `shop.getOrder` needs `id`, which is part of /orders/{id}  [contract.no_path]
     5 |   shop.getOrder { url: "http://127.0.0.1:8099" }
       |   ^^^^
  hint: write: path: { id: 7 }
```

## Know why a request was refused

A 422 usually says little. If the test expected something else, Soyyo looks in the contract for the reason:

<!-- fails: the request went without -->
```soyyo [typo.soyyo]
use "openapi.yaml" as shop

let base = "http://127.0.0.1:8099"

scenario "creates an order" {
  let session = shop.login {
    url: base
    body: { user: "ana", password: secret("secret123") }
  }
  shop.createOrder {
    url: base
    auth: { bearer: session.body.token }
    body: { item: "book", quantiy: 2 }
    expect { status: 201 }
  }
}
```

```
      status  line 14
        expected  201
        got       422
        hint      the request went without `body.quantity`, which the contract requires (openapi.yaml:76)
                  the contract does not have `body.quantiy`; did you mean `quantity`?
```

It also notices the authentication that is missing in a 401, the prefix, such as `/v1`, that is missing in a 404, and a redirect that the contract describes but the step followed.

The request itself is never blocked, so you can send a wrong body on purpose: `body: fake(shop.NewOrder, { quantity: absent })`, with `expect { status: 422 }`.

## Go beyond the contract

The contract knows the format of an answer, not whether it is right. Say the rest in the test, as in any other step:

```soyyo [beyond.soyyo]
use "openapi.yaml" as shop

let base = "http://127.0.0.1:8099"

scenario "the total is right" {
  let session = shop.login {
    url: base
    body: { user: "ana", password: secret("secret123") }
  }
  let order = shop.createOrder {
    url: base
    auth: { bearer: session.body.token }
    body: fake(shop.NewOrder, { quantity: 3 })
    expect { status: 201, body: exact(shop.Order) & { quantity: 3, status: "new" } }
  }
  check order.body.total == 30
}
```

`exact` refuses fields that the contract does not mention. Without it they are accepted, as OpenAPI itself says.

## What to know before you start

- **A vague contract checks little.** A field that is not in `required` may be missing, and `soyyo check` warns when a contract requires almost nothing.
- **A contract generated from the code of the API** changes together with its mistakes. Keep the values that matter in `expect`.
- **Of the headers of the answer,** only the `content-type` is checked.
- **OpenAPI 3.0, 3.1 and 3.2** work with everything on this page, in YAML or JSON. **Swagger 2.0** too, as long as the contract is in a single file; only the schemas may stay in others.
- **You don't have to change everything.** `http` and the operations work side by side: start with one operation.
- **Only have a JSON Schema?** It works as a shape in any step: see [Check against a JSON Schema](/recipes#check-against-a-json-schema).

All the details are in [JSON Schema and OpenAPI](/guide/schemas). New to Soyyo? Go on to [your first test](/learn/first-test).
