# 4. Espere sem sleep

Na loja, o pagamento é confirmado um instante **depois** de o pedido ser criado. E-mails, filas e tarefas em segundo plano funcionam do mesmo jeito.

## O problema

Este teste parece certo, e falha:

<!-- fails: esperado  "paid" -->
```soyyo [cedo-demais.soyyo]
let base = "http://127.0.0.1:8099"

scenario "o pedido é pago" {
  let login = http { post: "${base}/login", body: { user: "ana", password: "secret123" } }
  let auth = { bearer: login.body.token }
  let pedido = http { post: "${base}/orders", auth: auth, body: { item: "book", quantity: 1 } }

  http "vê o pagamento" {
    get: "${base}/orders/${pedido.body.id}"
    auth: auth
    expect { body.status: "paid" }
  }
}
```

```
      body.status  linha 11
        esperado  "paid"
        obtido    "new"
```

Uma pausa fixa seria um mau conserto. Curta demais, o teste falha em um dia lento; longa demais, toda execução paga por ela.

## A solução: `eventually`

```soyyo [pagamento.soyyo]
let base = "http://127.0.0.1:8099"

scenario "o pedido é pago" {
  let login = http { post: "${base}/login", body: { user: "ana", password: "secret123" } }
  let auth = { bearer: login.body.token }
  let pedido = http { post: "${base}/orders", auth: auth, body: { item: "book", quantity: 1 } }

  http "vê o pagamento" {
    get: "${base}/orders/${pedido.body.id}"
    auth: auth
    eventually: 5s
    every: 100ms
    expect { body.status: "paid" }
  }
}
```

Ele tenta de novo até o `expect` passar, por no máximo 5 segundos. O pagamento leva meio segundo, então é isso que o passo demora.

O `eventually` funciona em toda ação: uma linha que aparece no banco, uma porta que abre, um comando que começa a responder.

## Desista cedo com `while`

Se o pagamento for **recusado**, não adianta tentar por 5 segundos. Diga em que estado vale a pena esperar:

```soyyo [paciente.soyyo]
let base = "http://127.0.0.1:8099"

scenario "espera só enquanto vale a pena" {
  let login = http { post: "${base}/login", body: { user: "ana", password: "secret123" } }
  let auth = { bearer: login.body.token }
  let pedido = http { post: "${base}/orders", auth: auth, body: { item: "book", quantity: 1 } }

  http "vê o pagamento" {
    get: "${base}/orders/${pedido.body.id}"
    auth: auth
    eventually: 5s
    while: { body.status: "new" }
    expect { body.status: "paid" }
  }
}
```

Qualquer outro status é final: o passo passa ou falha na hora.

::: warning Cuidado quando o passo cria algo
O `eventually` repete o pedido. Em um `post` que cria um pedido, isso pode criar dois. Crie uma vez, e espere no passo que lê.
:::

## Experimente

`/unstable/qualquer-coisa` responde 503 duas vezes e depois 200. Escreva um teste que passe.

::: details Resposta
```soyyo [instavel.soyyo]
scenario "o serviço se recupera" {
  http {
    get: "http://127.0.0.1:8099/unstable/${uuid()}"
    eventually: 5s
    while: { status: 503 }
    expect { status: 200 }
  }
}
```
`uuid()` dá um endereço próprio a cada execução, para que uma não afete a outra.
:::

A seguir: [pare de se repetir](/pt-BR/learn/reuse).
