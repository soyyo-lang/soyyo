# Plano: JSON Schema e OpenAPI

Situação: planejado, nada implementado. Escrito em 30/12/2026, sobre a versão 0.7.0.

## Objetivo

Usar esquemas e contratos que a equipe já tem para conferir resultados, gerar dados com `fake` e chamar operações, sem gerar código. É o que a ação `grpc` já faz com `.proto`.

Fora do escopo: validar o contrato inteiro, criar testes sozinho a partir dele, buscar esquemas na internet e mocks.

## Princípios

1. **Nada fica sem conferir em silêncio.** O que não vira forma gera aviso: um teste verde falso é pior que um erro.
2. **Um erro só bloqueia quem usa a parte errada.** O contrato pode ser de outra equipe.
3. **O erro aponta para os dois lugares:** a linha do esquema e a do teste.
4. **O contrato complementa o `expect`.** Ele diz o formato; o teste diz o que importa no cenário.

## Etapas

| Etapa | Entrega |
|---|---|
| 0 | Recursão em `let` |
| 1 | JSON Schema, em JSON, como formas |
| 2 | Esquemas do OpenAPI e YAML |
| 3 | Operações do OpenAPI como passos |

Cada uma é útil sozinha e pode sair em uma versão própria.

## Decisões tomadas

- `use` traz nomes de outro arquivo: Soyyo, esquema ou contrato.
- Uma forma em `let` pode citar a si mesma.
- `go 1.27` no `go.mod`, para ler esquemas com `encoding/json/jsontext`. Entra na etapa 1.
- YAML com `go.yaml.in/yaml/v4`. Entra na etapa 2.
- Mapa só como forma interna, por enquanto. Se vier para a linguagem, a escrita preferida é `{ [string]: T }`.

---

## Etapa 0: recursão em `let`

```soyyo
let Categoria = { nome: string, filhas: [...Categoria] }
```

- Sem sintaxe nova. Hoje é erro: o nome ainda não existe quando o valor é calculado.
- Só para formas. `let x = x + 1` continua sendo erro.
- Duas formas podem citar uma à outra.
- A falha mostra o caminho inteiro: `filhas[0].filhas[2].nome`.
- `fake` limita a profundidade e termina com listas vazias, campos opcionais ausentes ou `null`.
- Recursão sem saída, como `let No = { proximo: No }`, é erro no `check`, com a dica de usar `proximo?: No` ou `No | null`.
- Mensagens e `log` mostram o nome da forma, e não o conteúdo, para não repetir sem fim.
- Conferir também o verificador (`shapeFields`), o rename (`index.eval`) e `reveal`, que percorrem formas.

## Etapa 1: JSON Schema

### Uso

```soyyo
use "schemas/pedido.json" as pedido

scenario "o esquema confere e gera" {
  let p = fake(pedido, { status: "NEW" })
  check p is pedido
  check p.itens is [...pedido.Item]
}
```

- `pedido` é a raiz; `pedido.Item` vem de `$defs` ou `definitions`.
- Um nome com hífen vai entre aspas: `pedido."item-extra"`.
- Se o nome do arquivo não serve como nome no Soyyo, o `as` é obrigatório.

### Tradução

| JSON Schema | Forma |
|---|---|
| `type`, `enum`, `const` | tipo, `a \| b`, valor |
| campo fora de `required` | `campo?:` |
| `minimum`, `maximum` e os exclusivos | `>=`, `<=`, `>`, `<` |
| `minLength`, `minItems`, `minProperties` e os máximos | `len(...)` |
| `pattern` | `=~` |
| `items`, `prefixItems` | `[...T]`, `[A, B, ...T]` |
| `additionalProperties: false` | `exact(...)` |
| `allOf`, `anyOf`, `not` | `&`, `\|`, `!` |
| `format` conhecido | `uuid`, `email`, `date`, `datetime`, `url` |
| `$ref` recursivo | a recursão da etapa 0 |

No JSON Schema, uma regra só vale para o seu tipo: `minLength` sem `type` aceita números, e `properties` sem `type` aceita um texto. A tradução precisa manter isso.

Só com aviso, sem conferir: regex com lookahead, `unevaluatedProperties`, `$dynamicRef` e formatos desconhecidos.

### Formas internas

Criadas só pelo tradutor, sem sintaxe:

| Forma | Vem de | Por que não usar as que existem |
|---|---|---|
| condicional | `if/then/else` | `!A \| B` confere certo, mas a falha é difícil de entender |
| exatamente uma | `oneOf` | `\|` aceita mais de uma |
| mapa | `additionalProperties` com tipo, `patternProperties`, `propertyNames` | não há equivalente |
| sem repetição | `uniqueItems` | não há equivalente |
| múltiplo | `multipleOf` | não há equivalente |

- Nas mensagens e no `log`, aparecem em palavras e com a linha do esquema, como "itens sem repetição (`pedido.json:14`)". Nunca como um código que a linguagem não aceita.
- A condicional diz o motivo: "`state`: não veio; é obrigatório porque `country` é `"BR"`".
- Precisam funcionar com `&`, `+` e o segundo argumento do `fake`. Se o `+` troca um campo que faz parte de uma condição, a condição continua valendo.
- Em um `if`, um campo ausente conta como verdadeiro: `if: { properties: { country: { const: "BR" } } }` equivale a `{ country?: "BR" }`.

### `fake` de um mapa

| O esquema diz | O `fake` gera |
|---|---|
| só o tipo dos valores | de 1 a 3 campos, com nomes de 8 letras |
| os nomes possíveis, por lista ou padrão | nomes que seguem a regra |
| `minProperties`, `maxProperties` | uma quantidade dentro do limite |
| campos fixos e o resto livre | só os fixos |

- Com nomes no segundo argumento, só entram os citados.
- `{}` só aparece no limite de profundidade. Para testar o vazio: `exact({})`.
- `--seed` repete também os nomes.

### Arquivos errados

| Situação | Resultado |
|---|---|
| não existe ou não é JSON | erro no `use` |
| não é um esquema | erro no `use`, com a dica `json(file(...))` |
| `{}` ou `true` na raiz | erro: aceita qualquer valor |
| OpenAPI (antes da etapa 2) ou Avro | erro que diz o que o arquivo é |
| parte errada e usada, inclusive por `$ref` | erro no `soyyo check` |
| parte errada e não usada | um aviso, com a contagem |
| `$ref` para a internet | erro: baixe o arquivo |
| recursão sem saída | erro |
| campo repetido | erro, com as duas linhas |
| palavra parecida com outra (`requried`) | aviso, "você quis dizer...?"; `x-` não conta |
| `required` com um campo que não está em `properties` | aviso |
| nenhum campo obrigatório | aviso: `{}` passa |

É um esquema se tiver `$schema` ou uma palavra que confere algo, com valor plausível: `type`, `properties`, `enum`, `$ref`, `$defs`... `title` e `description` não contam, porque aparecem em qualquer arquivo. `type` precisa ser um dos sete tipos do padrão: em um `package.json`, `"type": "module"` não faz dele um esquema.

```
api/pedido.json:48:15: erro: não existe a definição `Adress`  [schema.ref_not_found]
    48 |       "$ref": "#/$defs/Adress"
       |               ^^^^^^^^^^^^^^^^
  usado em: pedidos.soyyo:12, por pedido.Cliente
  dica: você quis dizer `Address`?
```

### Leitura e memória

- Ler com `jsontext`, que informa posições e acusa campos repetidos.
- Manter o texto original e, para cada definição, só o começo e o fim. Traduzir quando alguém usar.
- Uma cópia por arquivo, compartilhada por testes, cenários e abas. Reler só se a data ou o tamanho mudarem. Descartar quando ninguém usar. Hoje o editor relê, a cada tecla, os arquivos abertos e tudo o que importam.
- Se a versão nova estiver quebrada, o editor mantém a última válida.
- Cada parte traduzida guarda arquivo e endereço, como `/$defs/Item/properties/total`. A linha só é calculada quando há erro.
- Limites de tamanho e de profundidade, com mensagem clara.
- As respostas da API continuam com o leitor atual. O v2 recusaria campos repetidos que hoje passam.

Medidas com contratos sintéticos, em uma máquina modesta na nuvem:

| | 1,1 MB, 500 operações | 11 MB, 5.000 operações |
|---|---|---|
| montar tudo | 13 ms, 8 MB ocupados | 142 ms, 84 MB ocupados |
| índice com `jsontext` | 1,9 ms | 19 ms |
| guardar em texto e montar 20 esquemas | 1,7 MB ocupados | 15 MB ocupados |

### Editor e MCP

- Autocompletar nomes e campos, mostrar a descrição e ir até a definição.
- Recusar a renomeação de campos que vêm do esquema, dizendo o motivo.
- Observar também os esquemas em uso. Hoje o editor só avisa sobre `**/*.soyyo`.
- Mover um esquema corrige os caminhos de `use`.

### Ordem do trabalho

1. Leitor: índice, posições, cache e detecção do tipo de arquivo.
2. `use` de um arquivo que não é Soyyo, no executor e no verificador.
3. Tradução básica e `$ref` local.
4. Formas internas.
5. Avisos e mensagens, em inglês e pt-BR.
6. Editor e MCP.
7. Guia, exemplo e site, nos dois idiomas.

### Testes

- **Conferência:** a suíte oficial do JSON Schema, com a lista explícita do que não é coberto.
- **`fake`:** todo valor gerado passa na própria forma, em várias sementes.
- **Mensagens:** um caso para cada linha da tabela de arquivos errados, em `testdata/_messages`.
- **Fuzz** do leitor e do tradutor.
- **Desempenho:** com um esquema de 10 MB em uso, digitar em um teste não o relê.

Pronto quando `mise run check` e `mise run fuzz` passarem e dois ou três esquemas reais funcionarem sem aviso inesperado.

## Etapa 2: esquemas do OpenAPI e YAML

- `api.Order` vem de `components/schemas`, ou de `definitions` no Swagger 2.0.
- Adaptar o 3.0: `nullable`, `exclusiveMinimum` booleano e irmãos de `$ref` ignorados.
- Usar o `discriminator` nas mensagens de `oneOf`.
- `$ref` entre arquivos JSON e YAML.

O YAML é convertido em JSON na entrada, e o tradutor não sabe a diferença. A árvore é descartada: ocupa umas 11 vezes o arquivo. Para mostrar um erro, o texto original é lido de novo e a linha fica guardada (cerca de 50 ms em 1,4 MB).

Cuidados na conversão:

- **Âncoras:** a leitura da árvore aceita um arquivo pequeno que se expande para gigabytes. O limite é nosso.
- **Campo repetido:** a árvore não acusa. Conferir e mostrar as duas linhas.
- **Status sem aspas:** `200:` é lido como número e precisa virar `"200"`.
- **Datas e versões:** `2020-01-01` continua texto. `1.10` em um `enum` de textos merece aviso, porque vira `1.1`.

## Etapa 3: operações do OpenAPI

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

- É um passo `http` com método e caminho preenchidos. Devolve a resposta inteira.
- `url` é obrigatória: o `servers` do contrato pode ser produção.
- Sem `expect.status`, um status 400 ou maior falha, como no `http`.
- O pedido não é conferido, para permitir testes com dados inválidos. Nomes errados em `path` e `query` são erro no `check`.
- Em `path`, cada nome é o do contrato: `path: { "account-id": 42, id: 7 }`. O valor é codificado; vazio ou `null` é erro.
- `:id` não é parâmetro no OpenAPI: aviso, com a dica `{id}`.
- `.request` omite os campos `readOnly`; `.response.201` omite os `writeOnly`.
- Um nome nunca é inventado para uma operação sem `operationId`.

## Em aberto

| Decisão | Sugestão | Etapa |
|---|---|---|
| Conferir a resposta sempre, e falhar com status não documentado | sim; quem não quer usa `http` | 3 |
| Chamar por `api."GET /orders/{id}"` quando não há `operationId` (sintaxe nova) | sim | 3 |
| Campo `path` separado, em vez de parâmetros soltos | sim, para não colidir com `url`, `body` e `timeout` | 3 |
| `.request` e `.response.201` como formas | sim | 3 |

## Descartado

| Ideia | Por quê |
|---|---|
| Funções `openapi(...)` e `json_schema(...)` | só trariam formas; `use` traz também operações |
| Um validador JSON Schema pronto | a forma viraria uma caixa-preta, sem `fake`, sem editor e com as mensagens dele |
| `{ ...T }` como mapa | parece cópia de campos, e `{ ...Pedido, nota: string }` passaria sem conferir o pedido |
| `map_of(T)` | não mostra que é um objeto, nem diz os nomes com clareza |
| Condicional na linguagem | seria um `if` |
| Guardar o resultado em disco | economiza pouco e traz problemas de versão e limpeza |

## Riscos

- **Contrato gerado do código da API:** muda junto com o bug. O guia deve dizer que ele não substitui o `expect`.
- **Muitos avisos** em contratos grandes. Por isso, só sobre o que é usado.
- **`fake` com condições muito emaranhadas** pode desistir mesmo havendo um valor. A forma condicional deve reduzir isso.
