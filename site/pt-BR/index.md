---
layout: home
hero:
  name: Soyyo
  text: Testes de integração fáceis de ler
  tagline: Uma linguagem pequena e um único binário, para macOS, Linux e Windows. Os testes rodam em paralelo e, quando um falha, você vê exatamente o que deu errado.
  image: { src: /mark.svg, alt: "Uma vagem de soja dourada com três grãos verdes, cada um com um visto" }
  actions:
    - { theme: brand, text: Começar, link: /pt-BR/start }
    - { theme: alt, text: Tenho um contrato OpenAPI, link: /pt-BR/openapi }
    - { theme: alt, text: Ver as receitas, link: /pt-BR/recipes }
features:
  - title: Seu contrato OpenAPI já é um teste
    details: Chame cada operação pelo nome. O método e o caminho vêm do contrato, e toda resposta é conferida com ele.
    link: /pt-BR/openapi
    linkText: Testar a partir do contrato
  - title: Serviços de verdade
    details: HTTP, gRPC, PostgreSQL, MySQL, SQLite, MongoDB, Redis, Kafka, RabbitMQ, TCP e qualquer comando.
    link: /pt-BR/reference/actions
    linkText: Todas as ações
  - title: Dados de teste da mesma forma
    details: Você descreve um cliente uma vez. A forma cria os dados que você envia e confere a resposta que volta.
    link: /pt-BR/guide/fake-data
    linkText: Dados falsos
  - title: Erros vistos enquanto você escreve
    details: O editor, o soyyo check e seu assistente de IA apontam os mesmos nomes e campos errados, com uma dica para cada um. Está tudo no mesmo binário.
    link: /pt-BR/editors
    linkText: Editores e assistentes de IA
  - title: Rápido, sem sleep
    details: Os cenários rodam em paralelo, e o eventually espera só até o resultado ter a forma que você quer.
    link: /pt-BR/learn/wait
    linkText: Esperar sem sleep
  - title: Resultados para pessoas e máquinas
    details: Relatórios HTML, JUnit e JSON, limites de tempo, comparação com a execução anterior e OpenTelemetry.
    link: /pt-BR/recipes#definir-um-limite-de-tempo
    linkText: Limites de tempo e comparação
---

## Diga o que você espera

```soyyo
let base = "http://localhost:8080"

scenario "cria um pedido" {
  http "criar" {
    post: "${base}/orders"
    headers: { authorization: "Bearer ${env("TOKEN")}" }
    body: { item: "book", quantity: 2 }
    expect {
      status: 201
      body: { id: int & >0, status: "paid", total: 20 }
    }
  }
}
```

## Comece pelo contrato que você já tem

Se a API tem um contrato OpenAPI ou Swagger 2.0, você não precisa descrever a resposta. Traga o arquivo e chame as operações:

```soyyo
use "openapi.yaml" as loja

let base = "http://localhost:8080"

scenario "cria e lê um pedido" {
  let criado = loja.createOrder { url: base, body: fake(loja.NewOrder), expect { status: 201 } }
  loja.getOrder { url: base, path: { id: criado.body.id } }
}
```

Se a API responder algo que o contrato não promete, o teste falha e mostra a linha do contrato, sem nenhum `expect` para escrever:

```
✗ pedidos › cria e lê um pedido 7.2ms
    loja.getOrder GET /orders/1  pedidos.soyyo:7
      body.total  openapi.yaml:88
        esperado  number
        obtido    "20"
```

Também não precisa escrever os passos do zero: `soyyo list openapi.yaml` mostra cada operação como um passo pronto para copiar. Veja como em [Teste a partir do seu contrato OpenAPI](/pt-BR/openapi).

## Descreva uma vez, use duas

A forma que confere a resposta também cria os dados de teste. Diga só o que importa para cada teste; o resto é gerado.

```soyyo
let base = "http://localhost:8080"
let Cliente = { nome: string & len(>2 & <40), email: email, idade: int & >=18 & <=90 }

scenario "cria um cliente" {
  let cliente = fake(Cliente)
  http { post: "${base}/customers", body: cliente, expect { status: 201, body: cliente } }
}

scenario "recusa um menor de idade" {
  http { post: "${base}/customers", body: fake(Cliente, { idade: 17 }), expect { status: 422 } }
}

scenario "lista os clientes" {
  http { get: "${base}/customers", expect { body: [...Cliente] } }
}
```

Cada execução usa dados novos, então os testes não se misturam. Se um falhar, a saída traz o comando que o repete com os mesmos dados: `soyyo run clientes.soyyo:4 --seed k3f9x2m7qa@2026-12-29`. Mais em [Dados falsos](/pt-BR/guide/fake-data).

Sua equipe já tem um **JSON Schema**? Traga o arquivo, e ele vira uma forma como as outras:

```soyyo
use "schemas/cliente.json" as Cliente

scenario "lista os clientes" {
  http { get: "http://localhost:8080/customers", expect { body: [...Cliente] } }
}
```

Vale também para as mensagens de uma fila e os documentos de um banco, e `fake(Cliente)` cria os dados. Mais em [JSON Schema e OpenAPI](/pt-BR/guide/schemas).

## Saiba o que deu errado

```
✗ pedidos › cria um pedido 9.3ms
    http criar  pedidos.soyyo:4
      body.status  linha 10
        esperado  "paid"
        obtido    "new"
      → POST http://localhost:8080/orders
        authorization: ***
        content-type: application/json

        {"item":"book","quantity":2}
      ← 201 Created
        content-type: application/json

        {"id":2,"item":"book","quantity":2,"total":20,"status":"new"}
```

O pedido, a resposta e a linha estão ali; o token, não.
