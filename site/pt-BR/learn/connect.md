# 3. Use um resultado no próximo passo

Um teste de verdade conta uma história: entrar, criar algo, encontrar de novo. Cada passo precisa de algo do anterior.

## Guarde o resultado com `let`

```soyyo [pedido.soyyo]
let base = "http://127.0.0.1:8099"

scenario "compra um livro" {
  let login = http "entra" {
    post: "${base}/login"
    body: { user: "ana", password: secret("secret123") }
    expect { body.token: secret(string) }
  }
  let token = login.body.token

  let pedido = http "cria o pedido" {
    post: "${base}/orders"
    auth: { bearer: token }
    body: { item: "book", quantity: 2 }
    expect { status: 201, body: { id: int, status: "new" } }
  }

  http "encontra de novo" {
    get: "${base}/orders/${pedido.body.id}"
    auth: { bearer: token }
    expect { body: { id: pedido.body.id, item: "book" } }
  }

  check pedido.body.total == pedido.body.quantity * 10, "cada livro custa 10"
}
```

- `let pedido = http ...` guarda o resultado inteiro: `pedido.status`, `pedido.headers`, `pedido.body`.
- `${...}` coloca um valor dentro de um texto.
- `body.token: ...` é a forma curta de `body: { token: ... }`.
- `secret("secret123")` esconde um valor que você escreve; `secret(string)` confere um valor que chega e o esconde, mesmo se o passo falhar. Na saída e nos relatórios, os dois aparecem como `***`.

## `expect` ou `check`?

O `expect` olha para **um** resultado. O `check` compara valores **entre si**, como um total com uma quantidade. O texto no fim aparece se ele falhar.

## Veja cada passo

```
soyyo run pedido.soyyo -v
```

```
✓ pedido › compra um livro 13.0ms
    ✓ http entra 0.62ms
    ✓ http cria o pedido 4.7ms
    ✓ http encontra de novo 7.6ms
    ✓ check pedido.body.total == pedido.body.quantity * 10
```

O primeiro passo que falha encerra o cenário: sem um token, não adianta criar o pedido.

## Experimente

Acrescente um cenário que consulta um pedido sem entrar, e espera ser recusado.

::: details Resposta
```soyyo [recusado.soyyo]
scenario "recusa sem um token" {
  http {
    get: "http://127.0.0.1:8099/orders/1"
    expect { status: 401, body.error: "not authorized" }
  }
}
```
Sem `expect.status`, o `http` falha com qualquer status a partir de 400. Quando o erro é o objetivo, diga isso.
:::

A seguir: [espere sem sleep](/pt-BR/learn/wait).
