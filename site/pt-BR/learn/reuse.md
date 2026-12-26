# 5. Pare de se repetir

Até aqui, todo teste faz o login de novo e deixa pedidos para trás. Vamos resolver os dois.

## Um componente

Um **componente** é um grupo de passos com nome. Coloque estes dois em um arquivo só deles:

```soyyo [loja.soyyo]
var base = env("BASE_URL", "http://127.0.0.1:8099")

component login(user, password = "secret123") {
  doc: "Faz o login e devolve { token }"

  let r = http "entra" {
    post: "${base}/login"
    body: { user: user, password: secret(password) }
    expect { body.token: string }
  }
  return { token: secret(r.body.token) }
}

component pedido_temporario(token, item = "book", quantidade = 1) {
  doc: "Cria um pedido e apaga quando o cenário termina"

  let r = http "cria o pedido" {
    post: "${base}/orders"
    auth: { bearer: token }
    body: { item: item, quantity: quantidade }
    expect { status: 201 }
  }
  after {
    http "apaga o pedido" { delete: "${base}/orders/${r.body.id}", auth: { bearer: token } }
  }
  return r.body
}
```

- Parâmetros com um valor, como `item = "book"`, são opcionais.
- `return` entrega um resultado a quem chamou.
- `after` agenda a limpeza. Ela roda quando o cenário termina, **mesmo que o teste falhe**.

Um arquivo sem cenário é uma biblioteca: só roda quando outro arquivo o usa.

## Use

```soyyo [pedidos.soyyo]
suite "Pedidos" { tags: ["pedidos"] }

use "loja.soyyo" as loja

before {
  let sessao = loja.login { user: "ana" }
}

scenario "três canetas custam 30" {
  let pedido = loja.pedido_temporario { token: sessao.token, item: "pen", quantidade: 3 }
  check pedido.total == 30
}

scenario "um pedido novo ainda não foi pago" {
  loja.pedido_temporario { token: sessao.token, expect: { status: "new" } }
}
```

O `before` roda uma vez, e todos os cenários podem usar o que ele criou: um login para o arquivo inteiro. Um componente é chamado como uma ação, e também aceita `expect` e `eventually`.

```
soyyo run pedidos.soyyo -v
```

## Eles rodam ao mesmo tempo

Os cenários rodam **em paralelo**, neste arquivo e entre arquivos. Por isso cada um cria o próprio pedido: eles nunca dependem um do outro, nem da ordem em que rodam.

## Experimente

Escreva um componente `pedido_pago` que cria um pedido temporário, espera o pagamento e devolve o pedido pago.

::: details Resposta
```soyyo [pago.soyyo]
use "loja.soyyo" as loja

component pedido_pago(token) {
  let pedido = loja.pedido_temporario { token: token }
  let r = http "espera o pagamento" {
    get: "${loja.base}/orders/${pedido.id}"
    auth: { bearer: token }
    eventually: 5s
    expect { body.status: "paid" }
  }
  return r.body
}

scenario "é pago" {
  let sessao = loja.login { user: "ana" }
  pedido_pago { token: sessao.token, expect: { status: "paid", total: 10 } }
}
```
Componentes podem chamar outros, e a limpeza do `pedido_temporario` continua valendo para o fim do cenário.
:::

A seguir: [muitos casos, um cenário](/pt-BR/learn/cases).
