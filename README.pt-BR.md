<h1 align="center"><picture>
  <source media="(prefers-color-scheme: dark)" srcset="docs/logo/soyyo-dark.svg">
  <img src="docs/logo/soyyo.svg" alt="Soyyo" width="420">
</picture></h1>

> La garantía soy yo.

[English](README.md) · **Português**

Testes de integração legíveis, em um binário só, sem dependências.

A mesma forma cria os dados de teste e confere a resposta:

```soyyo
let Cliente = { nome: string & len(>2 & <40), email: email, idade: int & >=18 & <=90 }

scenario "recusa um menor de idade" {
  http { post: "${base}/customers", body: fake(Cliente, { idade: 17 }), expect { status: 422 } }
}
```

Se a sua API tem um contrato OpenAPI ou Swagger 2.0, chame cada operação pelo nome. O método e o caminho vêm do contrato, e toda resposta é conferida com ele:

```soyyo
use "openapi.yaml" as loja

scenario "cria e lê um pedido" {
  let criado = loja.createOrder { url: base, body: fake(loja.NewOrder), expect { status: 201 } }
  loja.getOrder { url: base, path: { id: criado.body.id } }
}
```

Veja como em [Teste a partir do seu contrato OpenAPI](https://soyyo.dev/pt-BR/openapi). Um JSON Schema também vira uma forma, com `use "pedido.json" as Pedido`, e vale para mensagens e documentos.

## Instalar

```
go install github.com/soyyo-lang/soyyo@latest
```

Sem Go, baixe o binário para macOS, Linux ou Windows em [Releases](https://github.com/soyyo-lang/soyyo/releases). Depois:

```
soyyo init            # cria example.soyyo
soyyo run             # executa tudo a partir da pasta atual
soyyo check           # confere sem executar
soyyo docs            # a linguagem inteira, boa para ler ou dar a uma IA
```

`sql` funciona com PostgreSQL, MySQL e SQLite: o começo de `url` escolhe o banco, como em `postgres://...`, `mysql://...` ou `sqlite:app.db`. `mongo` lê e grava documentos. `kafka` e `rabbitmq` publicam e esperam mensagens. `grpc` chama um método sem gerar código.

A linguagem está no [guia](internal/i18n/locales/pt-BR/guide.md). Em [examples/](examples) há 21 arquivos, um por assunto; `soyyo run examples` sobe a API de demonstração sozinho (precisa de Go instalado).

## Mensagens que ajudam

Todo erro tem um código estável, diz o que está errado e o que fazer. `soyyo check` mostra todos de uma vez, sem executar nada:

```
pedidos.soyyo:4:3: erro: não existe a ação `htpp`  [action.unknown]
     4 |   htpp { get: "${base}/pedidos" }
       |   ^^^^
  dica: você quis dizer `http`?
```

Em [testdata/_messages](testdata/_messages) estão as mensagens reais, nos dois idiomas; os testes conferem cada uma.

## Idioma

As mensagens são em inglês por padrão. Para português do Brasil, use `--lang pt-BR` em qualquer comando ou defina `SOYYO_LANG=pt-BR`. O idioma do sistema não conta, para a saída ser igual na sua máquina e no pipeline. Os editores seguem o próprio idioma, se `SOYYO_LANG` não estiver definida.

## Editores e IA

`soyyo lsp` e `soyyo mcp`. Configuração em [docs/pt-BR/editores-e-ia.md](docs/pt-BR/editores-e-ia.md).

## Desenvolver

As versões das ferramentas e as tarefas ficam no [`mise.toml`](mise.toml). Com o [mise](https://mise.jdx.dev) instalado:

```
mise trust && mise install
mise run check        # lint e testes, igual ao CI
mise run build        # gera ./soyyo
mise run install      # atualiza o soyyo do PATH, o que os editores usam
mise tasks            # todas as tarefas
```

Sem o mise, basta Go 1.27 ou mais novo: `go build -o soyyo .` e `go test ./...`. As únicas dependências são os clientes de bancos (inclusive MongoDB), Redis, Kafka e RabbitMQ, e as bibliotecas de protobuf para o gRPC, todos em Go puro; o binário não precisa de nada instalado.

Para publicar uma versão, envie uma tag `v0.7.0`: o GitHub Actions compila para todas as plataformas e cria a release.

## No pipeline

```
soyyo run testes --report junit=out/junit.xml --report html=out/index.html --report json=out/run.json
soyyo run testes --baseline main.json --max-regression 30%
```

Código de saída: 0 passou, 1 algum teste falhou, 2 erro de uso ou de sintaxe.

A comparação usa o p95 quando há 20 ou mais amostras dos dois lados, senão a mediana, e ignora diferenças menores que 5 ms ou 10%. Com uma amostra só o resultado oscila bastante: use `repeat` nos cenários em que o tempo importa antes de ligar `--max-regression`.

## OpenTelemetry

`--otel http://localhost:4318` ou as variáveis padrão: `OTEL_EXPORTER_OTLP_ENDPOINT`, `OTEL_EXPORTER_OTLP_HEADERS`, `OTEL_SERVICE_NAME`, `OTEL_RESOURCE_ATTRIBUTES`. O envio é OTLP/HTTP em protobuf, no fim da execução.

- Um trace por cenário, um span por passo. `http` envia `traceparent`; `exec` e plugins recebem `TRACEPARENT`. Assim o trace do teste inclui os spans da sua aplicação.
- Métricas: `soyyo.scenario.duration`, `soyyo.step.duration`, `soyyo.scenarios`, `soyyo.checks`, `soyyo.step.retries`.
- Um destino que só recebe traces, como o Jaeger, também serve: as métricas ficam de fora. Neste repositório, `mise run openobserve:up` sobe o OpenObserve, que recebe os dois; as variáveis estão em `.env.example`.
- Se o pipeline define `TRACEPARENT`, cada cenário ganha um link para ele.

## Código

| Pasta | Conteúdo |
|---|---|
| `internal/lang` | lexer, parser, verificador, formatador |
| `internal/engine` | avaliação, formas, ações, execução paralela |
| `internal/report` | console, HTML, JUnit, JSON, OTLP |
| `internal/i18n` | textos em cada idioma: erros, rótulos, guia; tudo embutido no binário |
| `internal/lsp`, `mcp.go` | servidor de linguagem e servidor MCP |
| `editors/vscode`, `editors/zed` | extensões de editor |
| `editors/tree-sitter-soyyo` | gramática usada pelo Zed; serve também a Neovim e Helix |
| `CLAUDE.md`, `.claude`, `.mcp.json` | configuração para o Claude Code |

Para criar uma ação nativa, acrescente uma entrada no mapa de `internal/engine/actions.go`: verificador e `soyyo docs` passam a conhecê-la.

Para acrescentar um idioma, copie `internal/i18n/locales/en` para uma pasta com o código dele e traduza os arquivos. Os testes apontam o que faltar.

## Licença

[Apache 2.0](LICENSE). Ela cobre o código; o nome e o logo do Soyyo não estão incluídos.
