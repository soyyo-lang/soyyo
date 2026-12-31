# Compared with other tools

Every tool here is good at something, and for some projects one of them is a better choice than Soyyo. This page tries to help you choose, not to win.

::: info How this page was made
It was written by the Soyyo project, in December 2026, from the official documentation of each tool, linked below. The code of the side-by-side example was run in all three. Tools change: if something here is wrong or old, use the link at the end of the page to fix it.
:::

## Quick answer

| If you... | Look at |
|---|---|
| test only HTTP and want the simplest file possible | **Hurl** |
| want to explore an API by clicking, and share it with the team | **Postman** or **Bruno** |
| need to know how many users the system can take | **k6** |
| already live in Java, or also need mocks | **Karate** |
| need SMTP, IMAP, SSH or MQTT today, in YAML | **Venom** |
| have an OpenAPI contract, and want every test to follow it | **Soyyo** |
| write tests with an AI assistant, and want it to check its own work | **Soyyo**, **k6** or **Bruno** |
| test a service **and** what it does to databases and queues, in one readable file | **Soyyo** |

## At a glance

| Tool | You write | You install | Talks to, out of the box | In parallel |
|---|---|---|---|---|
| **Soyyo** | its own language | one binary | HTTP, gRPC, SQL, MongoDB, Redis, Kafka, RabbitMQ, TCP, commands | scenarios, by default |
| [Venom](https://github.com/ovh/venom) | YAML | one binary | HTTP, gRPC, SQL, Redis, Kafka, RabbitMQ, AMQP, MQTT, SMTP, IMAP, SSH, web, commands | test cases of a suite run [in sequence](https://github.com/ovh/venom) |
| [Hurl](https://hurl.dev) | its own text format | one binary | HTTP, including GraphQL and SOAP | files, [with `--test`](https://hurl.dev/docs/manual.html) |
| [Karate](https://docs.karatelabs.io) | Gherkin | [Java 21](https://docs.karatelabs.io/getting-started/install-dependencies/) | HTTP, GraphQL; databases [through Java](https://github.com/karatelabs/karate-examples); Kafka [with a license](https://github.com/karatelabs/karate-addons/blob/main/karate-kafka/README.md) | yes, [by threads](https://docs.karatelabs.io/getting-started/standalone-execution/) |
| [Postman](https://learning.postman.com/docs/postman-cli/postman-cli-run-collection) | collections and JavaScript | app, and a CLI for the CI | HTTP; in the CLI, gRPC, GraphQL and Kafka [on paid plans](https://learning.postman.com/docs/postman-cli/postman-cli-run-collection) | — |
| [Bruno](https://docs.usebruno.com) | collections in text files, and JavaScript | app, and a [Node.js](https://www.npmjs.com/package/@usebruno/cli) CLI | HTTP, GraphQL, gRPC, WebSocket, SOAP | requests, [with `--parallel`](https://docs.usebruno.com/bru-cli/commandOptions) |
| [k6](https://grafana.com/docs/k6/latest/) | JavaScript | one binary | HTTP, WebSocket, gRPC; SQL, Kafka and Redis [with extensions](https://grafana.com/docs/k6/latest/using-k6/protocols/) | virtual users: it is what it is for |

A dash means that we did not find it in the documentation.

## The same test in three tools

Create an order; expect status 201, an answer in less than half a second, an id and the status `new`.

**Soyyo**

```soyyo
scenario "creates an order" {
  http {
    post: "http://127.0.0.1:8099/orders"
    auth: { bearer: "tok-ana" }
    body: { item: "book", quantity: 2 }
    expect { status: 201, time: <500ms, body: { id: >0, status: "new" } }
  }
}
```

**Hurl**

```
POST http://127.0.0.1:8099/orders
Authorization: Bearer tok-ana
{ "item": "book", "quantity": 2 }

HTTP 201
[Asserts]
duration < 500
jsonpath "$.id" > 0
jsonpath "$.status" == "new"
```

**Venom**

```yaml
name: Orders
testcases:
- name: creates an order
  steps:
  - type: http
    method: POST
    url: http://127.0.0.1:8099/orders
    headers:
      Authorization: Bearer tok-ana
      Content-Type: application/json
    body: '{"item": "book", "quantity": 2}'
    assertions:
    - result.statuscode ShouldEqual 201
    - result.timeseconds ShouldBeLessThan 0.5
    - result.bodyjson.id ShouldBeGreaterThan 0
    - result.bodyjson.status ShouldEqual new
```

For one request, Hurl is as short as it gets. The difference appears when the test has to log in once, wait for a payment, look in the database and clean up: in Soyyo these are [components](/learn/reuse), [`eventually`](/learn/wait) and [`after`](/learn/reuse).

## With an OpenAPI contract

Many tools can start from a contract. What changes is what happens after that: whether the test keeps following it.

| Tool | What it does with the contract | Checks the answers against it |
|---|---|---|
| **Soyyo** | reads the file in every run; each operation is a step | always: status, `content-type` and body |
| Venom | — | — |
| Hurl | a community tool [creates the files](https://lib.rs/crates/openapi-to-hurl) | in the files that it creates |
| Karate | — | — |
| Postman | [creates a collection](https://learning.postman.com/docs/design-apis/specifications/generate-collections), with a request for each operation | with [Portman](https://classic.yarnpkg.com/en/package/@apideck/portman), another project |
| Bruno | [creates a collection](https://docs.usebruno.com/open-api/importOAS), and [updates it](https://docs.usebruno.com/open-api/openapi-sync) when the contract changes | — |
| k6 | an official tool [creates a TypeScript client](https://grafana.com/docs/k6/latest/using-k6/test-authoring/create-test-script-using-openapi/) | — |

- **Better in the others:** Postman and Bruno turn the contract into a collection, to click and explore. In Soyyo, `soyyo list` shows a step ready for every operation, but it is text: you copy the ones that you want to test.
- **Better in Soyyo:** nothing is generated, so nothing gets old. If the API answers something that the contract does not promise, the test fails and shows the line of the contract. See [Test from your OpenAPI contract](/openapi).
- **Worth using together:** [Schemathesis](https://schemathesis.readthedocs.io/en/stable/explanations/data-generation/) does another job. It creates hundreds of requests from an OpenAPI or GraphQL schema, looking for failures that nobody thought of. It works well next to tests written by hand.

## Test data

Most of these tools can invent a value. What changes is where the value comes from, and what happens when a test fails because of it.

| Tool | Creates | Repeats the same data |
|---|---|---|
| **Soyyo** | whole objects, from the shape that checks the answer | `--seed`; the failure shows the command |
| Venom | [random letters and digits](https://github.com/ovh/venom) | — |
| Hurl | [a UUID and the current date](https://hurl.dev/docs/templates.html) | — |
| Karate | [names, emails and numbers](https://github.com/karatelabs/karate-v2/blob/main/docs/MIGRATION_GUIDE.md), with `karate.faker` | — |
| Postman | [realistic values of many kinds](https://learning.postman.com/docs/tests-and-scripts/write-scripts/variables-list/), from the Faker library | — |
| Bruno | [realistic values of many kinds](https://docs.usebruno.com/testing/script/dynamic-variables), from the Faker library | — |
| k6 | [realistic values of many kinds](https://faker.x.k6.io/classes/Faker.html), with an extension | a seed, given in the script |

In the others, you pick a generator for each field, and describe the same fields again to check the answer. In Soyyo, the rule is written once:

```soyyo
let Customer = { name: string & len(>2 & <40), email: email, age: int & >=18 & <=90 }

scenario "the same rule, both ways" {
  let customer = fake(Customer)  # creates
  check customer is Customer  # checks
  check fake(Customer, { age: 17 }).age == 17  # wrong on purpose, only where you say
}
```

- **Better in the others:** data that looks real. Postman, Bruno and k6 have names, addresses and much more, and Karate has names and emails; in Soyyo, a `string` is just letters, unless you give it a list with [`one_of`](/guide/fake-data).

## In the editor and with AI

| Tool | Help in the editor | MCP server, for AI assistants |
|---|---|---|
| **Soyyo** | language server inside the binary, for any editor with LSP; extensions for VS Code and Zed | inside the binary: `soyyo mcp` |
| Venom | [community extension](https://github.com/Thiht/vscode-venom) for VS Code, with a schema that completes and validates the YAML | — |
| Hurl | [community language server](https://docs.rs/hurl-lsp) | [community](https://glama.ai/mcp/servers/@Oungseik/openapi-hurl-mcp) |
| Karate | official plugins for [VS Code](https://github.com/karatelabs/karate-vscode-extension) and [IntelliJ](https://github.com/karatelabs/intellij-plugin), with paid features | [community](https://github.com/vspaswin/karate-mcp-server) |
| Postman | its own app, and a VS Code extension | [official](https://learning.postman.com/docs/developer/postman-mcp-server/), to manage what is in your Postman account |
| Bruno | its own app, and a VS Code extension | [official](https://github.com/usebruno/bruno-mcp), installed with npm |
| k6 | [types](https://grafana.com/docs/k6/latest/set-up/configure-your-code-editor/) that complete the code, and extensions for VS Code and IntelliJ | [official](https://grafana.com/docs/k6/latest/set-up/configure-ai-assistant): `k6 x mcp` |

So Soyyo is not the only one with these things. What changes is how they fit together: **the editor, the CI and the assistant use the same program**.

- **They never disagree.** The error underlined while you type is the one that `soyyo check` gives in the CI, with the same code and the same hint.
- **Nothing extra to install or keep up to date.** The language server and the MCP server are the version of your `soyyo`, because they are your `soyyo`.
- **The editor knows your test, not only the syntax.** It completes the fields of each action, the result of a previous step and the components of another file, and goes to where they were defined.
- **The assistant can check before it answers.** It reads the guide, writes a test, validates it without running, fixes it by the hints and only then runs. With `--read-only`, it never runs anything.

Not there yet: the extensions are not in the stores. For now, the VS Code one is a file in the [release](https://github.com/soyyo-lang/soyyo/releases), and the Zed one is installed from the source. See [Editors and AI assistants](/editors).

## One by one

### Venom

The closest to Soyyo in purpose, and the inspiration for it: suites with steps of several types, in one binary.

- **Better in Venom:** more types of step, such as MQTT, SMTP, IMAP, SSH and web; plain YAML, which every editor knows; years of use.
- **Better in Soyyo:** mistakes are found [before running](/guide/messages), scenarios run in parallel by default, one shape describes a whole answer instead of one assertion per line, and also [creates the data](#test-data), and the help in the editor and for AI assistants [comes in the binary](#in-the-editor-and-with-ai).

### Hurl

- **Better in Hurl:** very small format, close to HTTP itself; HTTP/3; XPath for HTML and XML; checks of the TLS certificate; built on libcurl.
- **Better in Soyyo:** databases, queues and commands in the same test; components, so you don't repeat steps; values with names and calculations between them.

### Karate

- **Better in Karate:** a large and mature project; built-in mocks; the same tests become load tests with Gatling; anything that Java can do is one call away.
- **Better in Soyyo:** nothing to install besides the binary, and databases, Kafka and RabbitMQ without writing Java and without a license.

### Postman and Bruno

They are, above all, places to **explore** an API: you click, look at the answer and save the request. The tests come after, in JavaScript.

- **Better in them:** the graphical interface, realistic test data, documentation and work with people who don't write code. Bruno keeps everything as text files in your repository.
- **Better in Soyyo:** the file is made to be read and reviewed as a test, it covers what is behind the API, and [one shape](#test-data) creates the data and checks the answer.

If you use **Newman**, note that [it no longer receives updates](https://learning.postman.com/docs/collections/using-newman-cli/command-line-integration-with-newman/): Postman recommends its own CLI.

### k6

- **Better in k6:** load. Ramps, thousands of virtual users, distributed runs and dashboards.
- **Better in Soyyo:** checking that things are **right**. Soyyo has [`perf`](/guide/performance) to notice that an operation got slower, but it is not a load generator.

They work well together: Soyyo in every push, k6 before a big launch.

## When not to choose Soyyo

- **You need WebSocket, a browser, or gRPC methods that receive a stream.** There is no action for them yet. A [plugin](/guide/plugins) or [`exec`](/reference/actions#exec) may do, but another tool will be easier.
- **You want a graphical interface.** There is none: Soyyo lives in the editor and in the terminal.
- **You need something with years on the road.** Soyyo is new, in version 0.x: the language may still change, and the community is just starting.
- **The team does not want to learn a language.** It is small, but it is one more. YAML and JavaScript are already known.

## Coming from Venom

| Venom | Soyyo |
|---|---|
| `testcases`, `steps` | [`scenario`](/guide/structure) and its steps |
| `vars`, `--var` | `var`, `--var` |
| `result.bodyjson.id ShouldEqual 1` | `expect { body.id: 1 }` |
| `ShouldBeGreaterThan 0`, `ShouldMatchRegex` | `>0`, `=~'regex'` |
| `ShouldNotExist` | `absent` |
| `vars` of a step, with `from` | `let r = http { ... }`, and then `r.body.id` |
| `retry` and `delay` | [`eventually` and `every`](/learn/wait) |
| `retry_if` | `while` |
| `range` | [`for`](/learn/cases) |
| `skip` | `when` |
| user executors, in `lib/` | [`component`](/learn/reuse) and `use` |
| `randAlpha`, `randNumeric` | [`fake`](/guide/fake-data), `random_string` |
| `secrets` | `secret(...)` |
| `tls_root_ca`, `tls_client_cert`, `tls_client_key` | [`tls: { ca, cert, key }`](/guide/https) |
| `dbfixtures` | [`sql` with `script` and `file`](/recipes#load-tables-and-data-from-files) |

Test cases in Venom run in order, and one can use what the previous one left. In Soyyo they run at the same time. When moving, put the steps that depend on each other in **the same scenario**, or use `serial: true` in the suite while you adapt.

## Coming from Hurl

| Hurl | Soyyo |
|---|---|
| each request of the file | a step, `http { ... }` |
| `HTTP 201` | `expect { status: 201 }` |
| `[Asserts]` with `jsonpath` | `expect { body: { ... } }` |
| `[Captures]` | `let r = http { ... }`, and then `r.body.id` |
| <code v-pre>{{name}}</code>, `--variable` | `${name}`, `--var` |
| <code v-pre>{{newUuid}}</code>, <code v-pre>{{newDate}}</code> | `uuid()`, `now()`; for a whole body, [`fake`](/guide/fake-data) |
| `--secret` | `secret(env("NAME"))` |
| `--cacert`, `--cert`, `--key` | [`tls: { ca, cert, key }`](/guide/https) |
| `--retry` | [`eventually`](/learn/wait), only in the step that needs it |
| `[Multipart]` | `multipart: { file: "@data.csv" }` |

Ready to try? Start with [your first test](/learn/first-test).
