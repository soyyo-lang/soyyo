# Plano: JSON Schema e OpenAPI

Situação: etapas 0 a 3 prontas, menos as operações do Swagger 2.0. Escrito em 30/12/2026, sobre a versão 0.7.0.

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

- Sem sintaxe nova. Antes era erro: o nome ainda não existia quando o valor era calculado.
- Só para formas. `let x = x + 1` continua sendo erro.
- Duas formas podem citar uma à outra.
- A falha mostra o caminho inteiro: `filhas[0].filhas[2].nome`.
- `fake` limita a profundidade e termina com listas vazias, campos opcionais ausentes ou `null`.
- Recursão sem saída, como `let No = { proximo: No }`, é erro no `check`, com a dica de usar `proximo?: No` ou `No | null`.
- Mensagens e `log` mostram o nome da forma, e não o conteúdo, para não repetir sem fim.
- Vale também para um `let` dentro de um cenário, que só pode citar a si mesmo.
- Quem percorre uma forma não entra em `refC` sem um valor que acompanhe a descida, ou não termina. A etapa 1 usa a mesma peça para `$ref`.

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

### Entregas

1. **O básico (pronta):** leitor, `use`, tipos, campos, listas, `allOf`, `anyOf`, `not`, `$ref` e recursão, com os erros na linha do esquema. O que ainda não vira forma gera aviso.
2. **As formas internas (pronta):** `if`, `oneOf` exato, mapas, `uniqueItems`, `multipleOf`, `contains` com limites e `dependentRequired`. Também o aviso, no `soyyo check`, de definições quebradas que ninguém usa.
3. **Editor, guia, exemplo e site (pronta):** nomes, campos, descrições e definição, recusa de renomear, e os erros mudam quando o arquivo do esquema muda.

Diferenças em relação ao planejado:

- `format: uri` aceita também `mailto:`, `tel:` e `urn:`, que são endereços válidos.
- Os formatos seguem os tipos do Soyyo. Um e-mail com aspas ou um segundo bissexto, raros, são recusados.
- A cada uso, o arquivo é lido e comparado com o que está na memória, em vez de conferir data e tamanho: o editor pode ter uma versão ainda não salva. Com 10 MB, leva 5 ms.
- Uma regra que nega ou escolhe (`not`, `if`, `oneOf`) deixa de valer, com aviso, quando algo dentro dela não é conferido: pela metade, recusaria valores certos.
- Continuam só com aviso: `unevaluated*`, `$dynamicRef`, regex com `(?!…)` e o que só existe na versão 3.
- A suíte oficial fica em `internal/engine/testdata/jsonschema`, com a licença dela.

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

## Etapas 2 e 3: OpenAPI

Estão em [openapi.md](openapi.md), com as decisões tomadas: os esquemas do contrato e o YAML na etapa 2, as operações como passos na etapa 3.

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
