# 2. Descreva o resultado

Respostas de verdade mudam: ids, datas e totais são diferentes a cada vez. Por isso, em vez de comparar com um valor exato, você descreve a **forma** do que espera.

## Uma forma

```soyyo [estoque.soyyo]
scenario "o estoque faz sentido" {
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

Cada campo usa um tipo de forma:

| Você escreve | Ela aceita |
|---|---|
| `200` | exatamente isso |
| `<1s` | qualquer valor abaixo |
| `=~"json"` | um texto que casa com a regex |
| `int & >=0` | um inteiro **e** não negativo |

Um valor exato é só a forma mais rígida, então dá para misturar à vontade.

## Dê um nome à forma

Quando uma forma descreve algo do seu negócio, dê um nome a ela. Também dá para testar formas sem servidor nenhum, com `check`:

```soyyo [formas.soyyo]
let Pedido = {
  id: int & >0
  item: string & !=""
  status: "new" | "paid" | "shipped"  # um destes
  coupon?: string  # pode faltar
  tags: [...string]  # uma lista de qualquer tamanho
}

scenario "um pedido tem a forma certa" {
  let pedido = { id: 7, item: "book", status: "paid", tags: ["presente", "frágil"], total: 20 }

  check pedido is Pedido
  check pedido.tags is contains("presente") & len(2)
}
```

O `total` não está na forma, e o teste passa mesmo assim. **Campos extras são aceitos**, para que um campo novo na API não quebre seus testes. Quando isso importar, use `exact({ ... })`.

## Todas as diferenças de uma vez

<!-- fails: "new" | "paid" | "shipped" -->
```soyyo [diferencas.soyyo]
let Pedido = { id: int & >0, status: "new" | "paid" | "shipped", tags: [...string] }

scenario "mostra todas as diferenças de uma vez" {
  let pedido = { id: 0, status: "lost", tags: ["presente", 3] }
  check pedido is Pedido
}
```

```
    check pedido is Pedido  diferencas.soyyo:5
      pedido.id  linha 1
        esperado  >0
        obtido    0
      pedido.status  linha 1
        esperado  "new" | "paid" | "shipped"
        obtido    "lost"
      pedido.tags[1]  linha 1
        esperado  string
        obtido    3
```

Você corrige as três juntas, em vez de rodar três vezes.

## Experimente

Escreva a forma de um cliente: um e-mail, uma idade de pelo menos 18 e um telefone que pode faltar.

::: details Resposta
```soyyo [cliente.soyyo]
let Cliente = { email: email, idade: int & >=18, telefone?: string }

scenario "um cliente" {
  check { email: "ana@example.com", idade: 30 } is Cliente
}
```
`email` é um tipo pronto, como `uuid`, `date` e `datetime`. Todos estão na [lista de tipos](/pt-BR/reference/functions#tipos).
:::

A seguir: [use um resultado no próximo passo](/pt-BR/learn/connect). Todas as formas estão em [Assertions](/pt-BR/guide/assertions).
