<h1 align="center"><picture>
  <source media="(prefers-color-scheme: dark)" srcset="docs/logo/soyyo-dark.svg">
  <img src="docs/logo/soyyo.svg" alt="Soyyo" width="420">
</picture></h1>

> La garantía soy yo.

**English** · [Português](README.pt-BR.md)

Readable integration tests, in a single binary, with no dependencies.

```soyyo
scenario "creates an order" {
  let order = http "create" {
    post: "${base}/orders"
    body: { item: "book", quantity: 2 }
    expect { status: 201, time: <500ms, body: { id: int & >0, status: "new" | "paid" } }
  }
  check order.body.total == order.body.quantity * 10
}
```

The same shape creates the test data and checks the answer:

```soyyo
let Customer = { name: string & len(>2 & <40), email: email, age: int & >=18 & <=90 }

scenario "refuses a minor" {
  http { post: "${base}/customers", body: fake(Customer, { age: 17 }), expect { status: 422 } }
}
```

If your API has an OpenAPI contract, or a Swagger 2.0 one, call each operation by its name. The method and the path come from the contract, and every answer is checked against it:

```soyyo
use "openapi.yaml" as shop

scenario "creates and reads an order" {
  let created = shop.createOrder { url: base, body: fake(shop.NewOrder), expect { status: 201 } }
  shop.getOrder { url: base, path: { id: created.body.id } }
}
```

See how in [Test from your OpenAPI contract](https://soyyo.dev/openapi). A JSON Schema also becomes a shape, with `use "order.json" as Order`, and works for messages and documents too.

## Install

```
go install github.com/soyyo-lang/soyyo@latest
```

Without Go, download the binary for macOS, Linux or Windows from [Releases](https://github.com/soyyo-lang/soyyo/releases). Then:

```
soyyo init            # creates example.soyyo
soyyo run             # runs everything from the current folder
soyyo check           # checks without running
soyyo docs            # the whole language, good to read or to hand to an AI
```

`sql` works with PostgreSQL, MySQL and SQLite: the start of `url` picks the database, as in `postgres://...`, `mysql://...` or `sqlite:app.db`. `mongo` reads and writes documents. `kafka` and `rabbitmq` publish and wait for messages. `grpc` calls a method with no code to generate.

The language is in the [guide](internal/i18n/locales/en/guide.md). [examples/](examples) has 21 files, one per subject; `soyyo run examples` starts the demo API by itself (you need Go).

## Messages that help

Every error has a stable code, says what is wrong and what to do. `soyyo check` shows all of them at once, without running anything:

```
orders.soyyo:4:3: error: there is no action `htpp`  [action.unknown]
     4 |   htpp { get: "${base}/orders" }
       |   ^^^^
  hint: did you mean `http`?
```

[testdata/_messages](testdata/_messages) has the real messages, in both languages; the tests check every one of them.

## Language of the messages

English by default. For Brazilian Portuguese, use `--lang pt-BR` in any command or set `SOYYO_LANG=pt-BR`. The language of the system is ignored on purpose, so the output is the same on your machine and in the pipeline. Editors follow their own language when `SOYYO_LANG` is not set.

## Editors and AI

`soyyo lsp` and `soyyo mcp`. Setup in [docs/editors-and-ai.md](docs/editors-and-ai.md).

## In the pipeline

```
soyyo run tests --report junit=out/junit.xml --report html=out/index.html --report json=out/run.json
soyyo run tests --baseline main.json --max-regression 30%
```

Exit code: 0 passed, 1 a test failed, 2 usage or syntax error.

The comparison uses p95 when both sides have 20 samples or more, and the median otherwise. It ignores differences smaller than 5 ms or 10%. With a single sample the result varies a lot: use `repeat` in the scenarios whose time matters before turning on `--max-regression`.

## OpenTelemetry

`--otel http://localhost:4318`, or the standard variables: `OTEL_EXPORTER_OTLP_ENDPOINT`, `OTEL_EXPORTER_OTLP_HEADERS`, `OTEL_SERVICE_NAME`, `OTEL_RESOURCE_ATTRIBUTES`. Data is sent as OTLP/HTTP in protobuf when the run ends.

- One trace per scenario, one span per step. `http` sends `traceparent`; `exec` and plugins receive `TRACEPARENT`. This way the trace of the test includes the spans of your application.
- Metrics: `soyyo.scenario.duration`, `soyyo.step.duration`, `soyyo.scenarios`, `soyyo.checks`, `soyyo.step.retries`.
- A destination that only takes traces, such as Jaeger, works too: the metrics are left out. In this repository, `mise run openobserve:up` starts OpenObserve, which takes both; the variables are in `.env.example`.
- If the pipeline sets `TRACEPARENT`, each scenario gets a link to it.

## Developing

Tool versions and tasks are in [`mise.toml`](mise.toml). With [mise](https://mise.jdx.dev) installed:

```
mise trust && mise install
mise run check        # lint and tests, same as CI
mise run build        # creates ./soyyo
mise run install      # updates the soyyo in your PATH, the one editors use
mise tasks            # every task
```

Without mise, Go 1.27 or newer is enough: `go build -o soyyo .` and `go test ./...`. The only dependencies are the clients for databases (MongoDB included), Redis, Kafka and RabbitMQ, and the protobuf libraries for gRPC, all in pure Go, so the binary needs nothing installed.

To publish a version, push a tag such as `v0.7.0`: GitHub Actions builds for every platform and creates the release.

| Folder | Content |
|---|---|
| `internal/lang` | lexer, parser, checker, formatter |
| `internal/engine` | evaluation, shapes, actions, parallel execution |
| `internal/report` | console, HTML, JUnit, JSON, OTLP |
| `internal/i18n` | texts in each language: errors, labels, guide; all embedded in the binary |
| `site` | the website; the guide and the examples are generated from the files above (`mise run site:dev`) |
| `internal/lsp`, `mcp.go` | language server and MCP server |
| `editors/vscode`, `editors/zed` | editor extensions |
| `editors/tree-sitter-soyyo` | grammar used by Zed; also works for Neovim and Helix |
| `CLAUDE.md`, `.claude`, `.mcp.json` | setup for Claude Code |

To add a language, copy `internal/i18n/locales/en` to a folder with its code and translate the files. The tests point out whatever is missing.

## License

[Apache 2.0](LICENSE). It covers the code; the Soyyo name and logo are not included.
