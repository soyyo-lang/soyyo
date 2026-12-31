# Teste a partir do seu contrato OpenAPI

Se a sua API tem um contrato OpenAPI ou Swagger 2.0, metade do teste já está escrita: o método, o caminho, os campos e os códigos de status estão todos lá. Traga o arquivo em uma linha e chame cada operação pelo nome. **Toda resposta é conferida com o contrato, mesmo que você não escreva nenhum `expect`.**

<!-- check -->
```soyyo
use "openapi.yaml" as loja

scenario "o pedido existe" {
  loja.getOrder { url: "http://localhost:8080", path: { id: 7 } }
}
```

Não há código para gerar nem nada para importar de novo: o arquivo é lido a cada execução. Quando o contrato muda, os testes acompanham.

## Experimente com a loja

Abra a [loja de demonstração](/pt-BR/learn/first-test#abra-a-loja) em um terminal. Em outro, baixe o contrato dela:

```
curl -fsSLO https://raw.githubusercontent.com/soyyo-lang/soyyo/main/examples/api/openapi.yaml
```

Depois, crie `pedidos-loja.soyyo` na mesma pasta:

```soyyo [pedidos-loja.soyyo]
use "openapi.yaml" as loja

let base = "http://127.0.0.1:8099"

before {
  let sessao = loja.login {
    url: base
    body: { user: "ana", password: secret("secret123") }
  }
  let auth = { bearer: sessao.body.token }
}

scenario "cria e lê um pedido" {
  let criado = loja.createOrder {
    url: base
    auth: auth
    body: fake(loja.NewOrder)
    expect { status: 201 }
  }
  loja.getOrder { url: base, auth: auth, path: { id: criado.body.id } }
}

scenario "um pedido que não existe" {
  loja.getOrder {
    url: base
    auth: auth
    path: { id: 999999 }
    expect { status: 404 }
  }
}
```

```
✓ pedidos-loja › cria e lê um pedido 7.2ms
✓ pedidos-loja › um pedido que não existe 7.5ms

PASSOU  2 passaram  4 passos, 36 verificações em 11.6ms
```

Você não escreveu nenhuma forma, e houve 36 verificações. Quase todas vieram do contrato:

| No contrato | No teste |
|---|---|
| `operationId`, método e caminho | o passo: `loja.getOrder`, ou `loja."GET /orders/{id}"` se não houver `operationId` |
| `parameters` | os nomes que `path` e `query` aceitam |
| esquemas | formas: `fake(loja.NewOrder)` cria um corpo válido, e `expect { body: loja.Order }` vale em qualquer passo |
| o corpo de uma operação | também uma forma, mesmo sem nome: `loja.createOrder.request`, `loja.createOrder.response.201` |
| `responses` | o status, o `content-type` e o corpo, conferidos em toda resposta |
| `format: password` | um `secret`: o valor nunca aparece na saída |

## Receba os passos prontos

Você não precisa escrever cada passo a partir do contrato. O `soyyo list` faz isso, com o que cada operação precisa:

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

Copie para um cenário os que quiser. Em um contrato grande, `--match` escolhe pelo nome, pelo caminho ou pelo resumo: `soyyo list openapi.yaml --match orders`. Com o [servidor MCP](/pt-BR/editors), seu assistente de IA recebe a mesma lista, sem precisar ler o contrato inteiro.

## Veja quando a API e o contrato discordam

Este contrato promete que `units` é um texto e que existe um `warehouse`. A loja faz outra coisa:

```json [divergencia.json]
{
  "openapi": "3.0.3",
  "paths": {
    "/stock": {
      "get": {
        "operationId": "getStock",
        "responses": {
          "200": {
            "description": "O estoque",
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
```soyyo [divergencia.soyyo]
use "divergencia.json" as loja

scenario "o estoque segue o contrato" {
  loja.getStock { url: "http://127.0.0.1:8099" }
}
```

```
✗ divergencia › o estoque segue o contrato 0.57ms
    loja.getStock GET /stock  divergencia.soyyo:4
      body.units  divergencia.json:14
        esperado  string
        obtido    100
      body.warehouse  divergencia.json:15
        esperado  string
        obtido    (campo ausente; existem: units)
```

Cada diferença mostra a linha do contrato em que está a promessa. O mesmo vale para um status que o contrato não prevê, ou para uma página HTML no lugar do JSON.

## Ache erros antes de chamar a API

O `soyyo check` compara o teste com o contrato, sem usar a rede. No [VS Code e no Zed](/pt-BR/editors), os mesmos erros aparecem enquanto você digita e, depois de `loja.`, o editor sugere as operações.

```
errado.soyyo:4:8: erro: `openapi.yaml` não tem a operação `getOrdr`  [contract.no_operation]
     4 |   loja.getOrdr { url: "http://127.0.0.1:8099", path: { id: 7 } }
       |        ^^^^^^^
  dica: você quis dizer `loja.getOrder`?

errado.soyyo:5:3: erro: `loja.getOrder` precisa de `id`, que faz parte de /orders/{id}  [contract.no_path]
     5 |   loja.getOrder { url: "http://127.0.0.1:8099" }
       |   ^^^^
  dica: escreva: path: { id: 7 }
```

## Saiba por que um pedido foi recusado

Um 422 costuma dizer pouco. Se o teste esperava outra coisa, o Soyyo procura o motivo no contrato:

<!-- fails: o pedido foi sem -->
```soyyo [engano.soyyo]
use "openapi.yaml" as loja

let base = "http://127.0.0.1:8099"

scenario "cria um pedido" {
  let sessao = loja.login {
    url: base
    body: { user: "ana", password: secret("secret123") }
  }
  loja.createOrder {
    url: base
    auth: { bearer: sessao.body.token }
    body: { item: "book", quantiy: 2 }
    expect { status: 201 }
  }
}
```

```
      status  linha 14
        esperado  201
        obtido    422
        dica      o pedido foi sem `body.quantity`, que o contrato exige (openapi.yaml:76)
                  o contrato não tem `body.quantiy`; você quis dizer `quantity`?
```

Ele também percebe a autenticação que falta em um 401, o prefixo, como `/v1`, que falta em um 404 e um redirecionamento que o contrato descreve, mas que o passo seguiu.

O pedido em si nunca é barrado, então dá para mandar um corpo errado de propósito: `body: fake(loja.NewOrder, { quantity: absent })`, com `expect { status: 422 }`.

## Vá além do contrato

O contrato conhece o formato de uma resposta, e não se ela está certa. Diga o resto no teste, como em qualquer outro passo:

```soyyo [alem.soyyo]
use "openapi.yaml" as loja

let base = "http://127.0.0.1:8099"

scenario "o total está certo" {
  let sessao = loja.login {
    url: base
    body: { user: "ana", password: secret("secret123") }
  }
  let pedido = loja.createOrder {
    url: base
    auth: { bearer: sessao.body.token }
    body: fake(loja.NewOrder, { quantity: 3 })
    expect { status: 201, body: exact(loja.Order) & { quantity: 3, status: "new" } }
  }
  check pedido.body.total == 30
}
```

O `exact` recusa campos que o contrato não cita. Sem ele, são aceitos, como diz o próprio OpenAPI.

## O que saber antes de começar

- **Um contrato vago confere pouco.** Um campo que não está em `required` pode faltar, e o `soyyo check` avisa quando um contrato quase não exige nada.
- **Um contrato gerado do código da API** muda junto com os erros dela. Mantenha no `expect` os valores que importam.
- **Dos cabeçalhos da resposta,** só o `content-type` é conferido.
- **OpenAPI 3.0, 3.1 e 3.2** funcionam com tudo desta página, em YAML ou JSON. O **Swagger 2.0** também, desde que o contrato esteja em um arquivo só; apenas os esquemas podem ficar em outros.
- **Não é preciso mudar tudo.** O `http` e as operações funcionam lado a lado: comece por uma operação.
- **Só tem um JSON Schema?** Ele vale como forma em qualquer passo: veja [Conferir com um JSON Schema](/pt-BR/recipes#conferir-com-um-json-schema).

Todos os detalhes estão em [JSON Schema e OpenAPI](/pt-BR/guide/schemas). É novo no Soyyo? Siga para [seu primeiro teste](/pt-BR/learn/first-test).
