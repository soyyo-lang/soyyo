# 6. Muitos casos, um cenário

O que acontece com quantidade zero? Negativa? Sem um item? Os passos são os mesmos; só os dados mudam.

## Uma lista de casos

```soyyo [pedidos-invalidos.soyyo]
use "loja.soyyo" as loja

before {
  let sessao = loja.login { user: "ana" }
}

scenario "recusa um pedido com ${c.nome}" for c in [
  { nome: "item ausente", body: { quantity: 1 } },
  { nome: "quantidade zero", body: { item: "book", quantity: 0 } },
  { nome: "quantidade negativa", body: { item: "book", quantity: -1 } },
] {
  http {
    post: "${loja.base}/orders"
    auth: { bearer: sessao.token }
    body: c.body
    expect { status: 422, body.error: contains("required") }
  }
}
```

```
✓ pedidos-invalidos › recusa um pedido com item ausente 5.1ms
✓ pedidos-invalidos › recusa um pedido com quantidade zero 7.3ms
✓ pedidos-invalidos › recusa um pedido com quantidade negativa 9.8ms
```

Cada caso é um teste próprio: tem nome próprio, roda em paralelo, e a falha de um não para os outros. Use a variável no nome, para saber qual é qual.

## Casos de um arquivo

Para listas longas, ou que outra pessoa escreve, use um arquivo JSON:

```
scenario "recusa um pedido com ${c.nome}" for c in json(file("casos.json")) {
```

## Casos a partir de uma forma

Na lista do começo, cada caso repete o resto do pedido. Com o [`fake`](/pt-BR/learn/describe#crie-dados-a-partir-da-forma), um caso traz só o que o torna diferente:

```soyyo [campos-obrigatorios.soyyo]
use "loja.soyyo" as loja

let Pedido = { item: string & len(>2 & <20), quantity: int & >0 & <=10 }

before {
  let sessao = loja.login { user: "ana" }
}

scenario "recusa um pedido com ${c.nome}" for c in [
  { nome: "item ausente", muda: { item: absent } },
  { nome: "quantidade ausente", muda: { quantity: absent } },
  { nome: "quantidade negativa", muda: { quantity: -1 } },
] {
  http {
    post: "${loja.base}/orders"
    auth: { bearer: sessao.token }
    body: fake(Pedido, c.muda)
    expect { status: 422, body.error: contains("required") }
  }
}
```

Se o pedido ganhar um campo novo, você muda a forma, e todos os casos acompanham.

## Repita um passo

O `for` também funciona em um passo. O resultado é uma lista, na mesma ordem:

```soyyo [varios-pedidos.soyyo]
use "loja.soyyo" as loja

scenario "compra vários itens" {
  let sessao = loja.login { user: "ana" }
  let pedidos = loja.pedido_temporario for item in ["book", "pen", "bag"] { token: sessao.token, item: item }

  check pluck(pedidos, "item") == ["book", "pen", "bag"]
  check sum(pluck(pedidos, "total")) == 30
}
```

`pluck` pega um campo de cada item. As outras funções estão na [referência](/pt-BR/reference/functions).

## Experimente

Cada unidade custa 10. Teste o total para 1, 3 e 10 unidades.

::: details Resposta
```soyyo [totais.soyyo]
use "loja.soyyo" as loja

scenario "${n} unidades custam ${n * 10}" for n in [1, 3, 10] {
  let sessao = loja.login { user: "ana" }
  let pedido = loja.pedido_temporario { token: sessao.token, quantidade: n }
  check pedido.total == n * 10
}
```
:::

A seguir: [leve para o seu projeto](/pt-BR/learn/project).
