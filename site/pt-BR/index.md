---
layout: home
hero:
  name: Soyyo
  text: Testes de integração fáceis de ler
  tagline: Uma linguagem pequena e um único binário. Os testes rodam em paralelo e, quando um falha, você vê exatamente o que deu errado.
  image: { src: /mark.svg, alt: "Uma vagem de soja dourada com três grãos verdes, cada um com um visto" }
  actions:
    - { theme: brand, text: Começar, link: /pt-BR/start }
    - { theme: alt, text: Ver as receitas, link: /pt-BR/recipes }
features:
  - title: Serviços de verdade
    details: HTTP, gRPC, PostgreSQL, MySQL, SQLite, MongoDB, Redis, Kafka, RabbitMQ, TCP e qualquer comando.
  - title: Erros vistos antes de rodar
    details: O soyyo check mostra de uma vez cada nome, campo e argumento errado, com uma dica para cada um.
  - title: Rápido, sem sleep
    details: Os cenários rodam em paralelo, e o eventually espera só até o resultado ter a forma que você quer.
  - title: Resultados para pessoas e máquinas
    details: Relatórios HTML, JUnit e JSON, limites de tempo, comparação com a execução anterior e OpenTelemetry.
  - title: Ajuda enquanto você escreve
    details: Servidor de linguagem e servidor MCP no mesmo binário. O editor, o CI e seu assistente de IA dão a mesma resposta.
  - title: Simples de adotar
    details: Um arquivo para baixar, para macOS, Linux e Windows. Mensagens em inglês e em português.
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
