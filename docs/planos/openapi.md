# Plano: OpenAPI

Situação: as etapas 2 e 3 estão prontas. Escrito em 30/12/2026, sobre a versão 0.7.0.

Continua o plano de [JSON Schema](esquemas.md), que traz os princípios, a tradução para formas, a leitura e o tratamento de arquivos errados. Aqui ficam as etapas 2 e 3.

## O que muda para quem testa

Hoje, o teste repete o que o contrato já diz:

```soyyo
http {
  post: "${base}/orders"
  body: { item: "book", quantity: 2 }
  expect { status: 201, body: { id: int, item: string, quantity: int, total: number, status: "NEW" } }
}
```

Com o contrato, sobra o que importa no cenário:

```soyyo
use "api/openapi.yaml" as api

scenario "cria e busca um pedido" {
  let r = api.createOrder {
    url: base
    body: fake(api.createOrder.request, { quantity: 2 })
    expect { status: 201, body.status: "NEW" }
  }
  api.getOrder { url: base, path: { id: r.body.id } }
}
```

## Fora do escopo

- Validar o contrato inteiro: há ferramentas próprias para isso.
- Criar testes ou requisições sozinho a partir do contrato, como o Schemathesis.
- `callbacks`, `webhooks` e `links`.
- Escolher o endereço por `servers` ou a autenticação por `security`.

## Versões

| Versão | Suporte |
|---|---|
| 3.1 | completo; os esquemas são JSON Schema 2020-12 |
| 3.0 | com adaptação dos esquemas |
| 2.0 (Swagger) | com adaptação dos esquemas e das operações |
| 3.2 | lida como 3.1, mais o método `QUERY` |

---

# Etapa 2: esquemas e YAML

## Nomes

- `api.Order` vem de `components/schemas`, ou de `definitions` no 2.0.
- Um nome com hífen ou ponto vai entre aspas: `api."Order-Item"`.
- `api` sozinho não é uma forma: um contrato não tem raiz. O erro sugere os nomes.

## Diferenças entre versões

| Contrato | Tradução |
|---|---|
| 3.0: `nullable: true` | `T \| null` |
| 3.0 e 2.0: `exclusiveMinimum: true` | `>` no lugar de `>=` |
| 3.0 e 2.0: chaves ao lado de `$ref` | ignoradas, como manda a versão, com aviso se conferirem algo |
| 2.0: `x-nullable` | como `nullable` |
| `discriminator` | escolhe a alternativa e melhora a mensagem de `oneOf` e `anyOf` |
| `format: int32`, `int64`, `float`, `double` | `int` ou `number`, com a faixa nos inteiros |
| `format: byte`, `binary` | `string` |
| `format: password` | `secret(string)` |
| `readOnly`, `writeOnly` | sem efeito em `api.Order`, que é a forma completa |

Com `discriminator`, a falha fala só da alternativa certa: "`type` é `"card"`, então vale `CardPayment`: falta `number`".

## YAML

`go.yaml.in/yaml/v4`, só para `.yaml` e `.yml`. JSON continua no `jsontext`.

O YAML vira JSON na entrada, e o tradutor não sabe a diferença. A árvore é descartada, porque ocupa umas 11 vezes o arquivo. Para mostrar um erro, o texto original é lido de novo, e a linha fica guardada (cerca de 50 ms em 1,4 MB).

Cuidados na conversão:

- **Âncoras:** a leitura da árvore aceita um arquivo pequeno que se expande para gigabytes. O limite é nosso.
- **Campo repetido:** a árvore não acusa. Conferir e mostrar as duas linhas.
- **Status sem aspas:** `200:` é lido como número e precisa virar `"200"`.
- **Datas e versões:** `2020-01-01` continua texto. `1.10` em um `enum` de textos merece aviso, porque vira `1.1`.
- **Mensagens:** os erros da biblioteca têm jargão e só a linha. Passam por `explain`, com o trecho e a dica.

## `$ref`

- No mesmo arquivo e em outros arquivos locais, entre JSON e YAML.
- Também em `parameters`, `responses`, `requestBodies` e `pathItems`, que a etapa 3 usa.
- Para a internet: erro, com a dica de baixar o arquivo.

## Ordem do trabalho

1. Reconhecer o contrato e a versão, e listar os esquemas (JSON).
2. Diferenças do 3.0 e do 2.0.
3. `discriminator`.
4. YAML.
5. `$ref` entre arquivos.
6. Editor, mensagens, guia e exemplo.

---

## Como ficou

- **`discriminator`:** vale o que estiver em `mapping`; sem ele, o `enum` ou o `const` do campo no próprio esquema; sem os dois, o nome do esquema. Muitos contratos esquecem o `mapping`.
- **Avisos:** um contrato vago teria centenas. As definições sem nenhum campo obrigatório viram um aviso só, com a contagem.
- **YAML:** o que o arquivo mistura com `<<` e âncoras é expandido na leitura, até 4 vezes o tamanho dele mais 8 MB. O limite do arquivo é 16 MB. `010` é dez, como no YAML 1.2.
- **`enum` com um valor que não combina com o `type`:** avisa, também em JSON.
- **Contratos reais:** GitHub, Stripe, Kubernetes, Discord, OpenAI, Twilio, Docker e Petstore abrem sem erro. O maior, de 11 MB, abre em meio segundo, e cada tecla custa alguns milissegundos. Dos exemplos do GitHub, 108 passam e 11 falham; os que olhei contradizem o próprio contrato.

# Etapa 3: operações

**Primeira entrega:** passo pelo `operationId`, com `url`, `path` e `query`; conferência da resposta; editor; `http.route` e agrupamento pela rota do contrato; guia, receita e exemplo. São os itens 1, 2, 3 e 9 da ordem do trabalho, e parte do 8 e do 10.

**Segunda entrega:** nome entre aspas, `api."GET /orders/{id}"` e `api."repos/get"`: parser, tree-sitter, editor, guia e exemplo. O TextMate e o formatador já aceitavam. É o item 5.

**Terceira entrega:** dicas sobre o pedido, o `servers` e a autenticação, em `internal/lang/request.go`. É o item 6. `oneOf` e `anyOf` ficam de fora: qual alternativa a pessoa queria seria um palpite. Um 404 igual ao que o contrato descreve não ganha a dica do prefixo, porque veio da própria API.

**Quarta entrega:** `.request` e `.response`, em `internal/lang/forms.go`. É o item 4. O `.request` não exige nem cria os campos `readOnly`, mas aceita: quem devolve o que leu manda o `id` de volta. O status é o que está escrito no contrato: `response.404` não vale por `"4XX"` nem por `default`.

**Quinta entrega:** `soyyo list` com contratos, em `internal/lang/list.go`, também no MCP; listas e objetos em `query` conforme `style` e `explode`; a dica de `follow: false`. São o resto dos itens 6 e 8.

O Swagger 2.0, o item 7, é convertido para 3.0 ao abrir (`internal/lang/swagger.go`), e cada pedaço guarda de onde veio, para os erros apontarem o arquivo original. Parâmetros e respostas em outro arquivo não são convertidos, e o `soyyo check` avisa. No lugar de uma lição, o site ganhou uma página própria, "Teste a partir do seu contrato OpenAPI".

## O que é um passo de operação

Um `http` com método e caminho já preenchidos. Aceita os campos do `http`, menos o do método, e mais dois:

| Campo | O que é |
|---|---|
| `url` | o endereço da API, sem o caminho. Obrigatório |
| `path` | os valores entre chaves no caminho |

`query`, `headers`, `body`, `form`, `multipart`, `auth`, `follow`, `tls`, `expect`, `eventually`, `while`, `timeout` e `when` continuam iguais. O resultado também: `status`, `headers`, `body`, `text`, `time`, `size`.

Por dentro, monta os campos e chama `doHTTP`. O executor já faz algo assim com plugins, que viram uma ação na hora de rodar.

## Como chamar

```soyyo
api.getOrder { url: base, path: { id: 7 } }              # com operationId
api."GET /orders/{id}" { url: base, path: { id: 7 } }    # sempre funciona
```

- O segundo jeito é sintaxe nova: um texto depois do ponto no nome de um passo. Mexe no parser, no tree-sitter e no TextMate. Em valores, já existe: `r.headers."content-type"`.
- Serve também para um `operationId` que não é nome no Soyyo: `api."orders.create"`.
- Um nome nunca é inventado. O editor sugere o curto, se houver.
- `operationId` repetido é erro para quem o usa. O caminho continua valendo.
- Método em maiúsculas, caminho igual ao do contrato. Se errar: "você quis dizer `GET /orders/{orderId}`?".

## Endereço

- `servers` nunca é usado para chamar: pode ser produção.
- Os caminhos do contrato são relativos ao `servers`. Se ele termina em `/v1`, o `url` do teste também precisa do `/v1`. Quando a API responde 404 e o prefixo falta, a dica diz isso. Vale também para o `basePath` do 2.0.
- Uma barra no fim de `url` não duplica.

## Parâmetros

```soyyo
api.getAccountOrder {
  url: base
  path: { "account-id": 42, id: 7 }
  query: { fields: ["id", "total"] }
}
```

| Situação | Resultado |
|---|---|
| falta um nome em `path` | erro no `check` |
| nome desconhecido em `path` ou `query` | erro no `check`, com sugestão |
| valor vazio ou `null` em `path` | erro ao rodar: seria outra rota |
| valor com `/` ou espaço em `path` | codificado |
| cabeçalho que não está no contrato | aceito: pode ser de um proxy ou de rastreamento |
| `:id` no contrato | aviso: não é parâmetro no OpenAPI, use `{id}` |
| `{id}` sem declaração em `parameters` | funciona, com aviso |

- Parâmetros do caminho e da operação se somam; o da operação vence.
- Listas em `query` se repetem (`a=1&a=2`), que é o padrão do OpenAPI e do `http`. Com `explode: false`, vão separadas por vírgula. Outros estilos com listas ou objetos dão erro com a dica de montar o texto.
- Para mandar de propósito um parâmetro que não existe, use o `http`.

## O pedido não é conferido, mas é explicado

Conferir o corpo impediria testar um pedido inválido. Mas esquecer um campo é um engano comum. Então, se a API responder com um 4xx que o teste **não** esperava, a dica compara o que foi enviado com o contrato:

```
status: esperado 201, veio 422
  dica: o contrato pede `quantity` no corpo, e ele não foi enviado (openapi.yaml:31)
```

Vale para corpo, `query` e cabeçalhos obrigatórios. Em um 401, se a operação declara `security` e o passo não tem `auth`, a dica diz isso.

O `Content-Type` do pedido segue o contrato quando ele só aceita um tipo JSON, como `application/vnd.loja+json`. Um `headers` escrito no passo vence.

## A resposta é conferida

Nesta ordem:

1. **Segredos do `expect`** são registrados, como hoje. Nada do contrato aparece antes disso.
2. **Status do `expect`**, ou menor que 400 se ele não falar em status.
3. **Status no contrato:** o exato, depois a faixa (`2XX`), depois `default`. Sem nenhum, falha: "o contrato não prevê o status 418; prevê 201 e 422".
4. **Tipo do conteúdo:** se o contrato promete JSON e veio HTML, a falha diz isso, em vez de mostrar dezenas de campos ausentes.
5. **Corpo**, com o esquema daquele status e tipo.
6. **O resto do `expect`.**

Se o status falha, o corpo não é conferido: a primeira causa basta. Se contrato e `expect` discordam do mesmo campo, aparecem os dois, cada um com a origem:

```
body.total: esperado number, veio "10"     (contrato: openapi.yaml:52)
body.status: esperado "NEW", veio "PAID"   (pedidos.soyyo:7)
```

- Só corpos JSON são conferidos. Para os outros, valem o status e o tipo.
- Uma resposta sem `content` no contrato confere só o status, com aviso no `check`. Em 204, 304 e `HEAD`, sem aviso.
- Cabeçalhos da resposta não são conferidos nesta etapa. O guia diz isso.
- Campos que o contrato não tem são aceitos, a não ser com `additionalProperties: false`.
- Um campo `writeOnly` na resposta é falha: costuma ser uma senha vazando. O valor aparece como `***`.
- `eventually` e `while` não mudam: uma falha de contrato é uma falha como outra.
- Com `follow`, quem responde é o destino. Se o contrato prevê o 3xx, a dica sugere `follow: false`.

## Formas da operação

| Escrita | Forma |
|---|---|
| `api.createOrder.request` | corpo do pedido, sem os campos `readOnly` |
| `api.createOrder.response.201` | corpo daquele status, sem os `writeOnly` |
| `api.createOrder.response.default` | o `default` do contrato |
| `api."GET /orders/{id}".response.200` | o mesmo, sem `operationId` |

- São formas comuns: aceitam `&`, `+`, `is` e `fake`, em `let` e em outros arquivos.
- `api.Order` continua sendo a forma completa.
- Um `readOnly` em `required` deixa de ser exigido no `.request`, como o OpenAPI manda.
- Com mais de um tipo de conteúdo, vale o JSON. Sem JSON, `form` ou `multipart` viram um objeto; os demais dão erro.
- Se um esquema e uma operação têm o mesmo nome, em um valor vence o esquema. A operação continua acessível pelo caminho.

## Relatórios e telemetria

- O nome do passo, sem descrição, é `api.createOrder`, com método e caminho no detalhe.
- "Passos mais lentos" e `--baseline` agrupam pela operação do contrato, `GET /orders/{id}`. No `http`, o agrupamento vem de como o endereço foi escrito no teste, então dois jeitos de escrever viram dois passos.
- O OpenTelemetry recebe a rota em `http.route`.
- O formato de `--report json` não muda.

## Editor, MCP e linha de comando

- Depois de `api.`, as operações e os esquemas, com o resumo do contrato.
- Dentro do passo: os nomes de `path` e `query`, com tipo e se é obrigatório.
- Ir até a definição abre o contrato na linha certa.
- `soyyo list api/openapi.yaml` mostra as operações com um passo pronto para copiar. Serve a pessoas e a assistentes de IA, que assim não precisam ler o contrato inteiro.

## Ordem do trabalho

1. Listar operações, parâmetros e respostas, com `$ref`.
2. Passo por `operationId`: `url`, `path`, `query` e a chamada.
3. Conferência da resposta e as duas origens na mensagem.
4. `.request` e `.response`.
5. Nome entre aspas: parser, tree-sitter, TextMate e formatador.
6. Dicas sobre o pedido, o `servers` e a autenticação.
7. Swagger 2.0: `in: body`, `in: formData`, `consumes` e `produces`.
8. Editor, `soyyo list` e MCP.
9. Relatórios e telemetria.
10. Guia, lição, receita e exemplo contra `examples/api`, nos dois idiomas.

## Testes

- Um servidor de teste que viola o contrato de propósito: status não previsto, tipo errado, HTML no lugar de JSON, campo `writeOnly`.
- O mesmo contrato escrito em 2.0, 3.0 e 3.1, em JSON e em YAML, com os mesmos resultados.
- Nenhum segredo do `expect` aparece em uma falha de contrato.
- `check` acha nomes errados em `path`, `query` e operações sem chamar a API.
- `--seed` repete o corpo gerado.
- Mensagens novas em `testdata/_messages`.

Pronto quando `mise run check`, `mise run fuzz` e `mise run examples` passarem e dois ou três contratos reais funcionarem, pelo menos um deles sem `operationId`.

---

# Decisões tomadas

Em 30/12/2026.

| Decisão | Por quê |
|---|---|
| A resposta é sempre conferida | é o motivo de usar a operação; quem não quer usa `http` |
| Status não documentado é falha | ou o contrato ou a API está errado |
| Nome entre aspas, `api."GET /orders/{id}"` (sintaxe nova) | muitos contratos não têm `operationId` |
| Campo `path` separado | um parâmetro pode se chamar `url`, `body` ou `timeout` |
| `.request` e `.response.201` são formas | resolve `readOnly` sem regra escondida no `fake` |
| `format: password` vira `secret(string)` | a senha gerada ou recebida já nasce escondida; o risco é esconder um texto comum, como `admin`, no resto da saída |
| `soyyo list` aceita contratos | reaproveita um comando que existe |

# Depois, se fizer falta

- **Cobertura do contrato:** quais operações e status os testes exercitam. Os dados já estarão no relatório.
- Conferir os cabeçalhos da resposta.
- Mocks criados a partir das mesmas formas.

# Riscos

- **Contrato desatualizado:** os testes falham até alguém corrigi-lo. É o esperado, mas pode atrapalhar quem está começando. O guia deve sugerir adotar uma operação por vez.
- **Contrato gerado do código da API:** muda junto com o bug. Não substitui o `expect`.
- **Contratos vagos**, sem `required` nem corpo nas respostas: conferem pouco. Os avisos mostram onde.
- **Tamanho da etapa 3:** é a maior. Os itens 1 a 4 já formam uma versão útil.
