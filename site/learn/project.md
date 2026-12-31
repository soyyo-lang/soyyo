# 7. Take it to your project

You know the language. What is left is to organize the files, choose the environment and run everything in the CI.

## Organize

```
tests/
├── lib/
│   └── shop.soyyo        components and shapes that everyone uses
├── orders.soyyo          one file per subject
├── payments.soyyo
└── cases/
    └── orders.json
```

`soyyo run tests` runs the whole folder. Files with no scenario, such as `lib/shop.soyyo`, are not tests.

## Choose the environment

In `shop.soyyo` you wrote `var base = env("BASE_URL", "http://127.0.0.1:8099")`. A `var` can be changed from outside:

```
BASE_URL=https://staging.example.com soyyo run tests
```

Passwords also come from the environment, always inside `secret`. A token that arrives in an answer is marked in the `expect`, so it is hidden even if the step fails:

```soyyo [environment.soyyo]
var base = env("BASE_URL", "http://127.0.0.1:8099")
let password = secret(env("SHOP_PASSWORD", "secret123"))

scenario "logs in to any environment" {
  http { post: "${base}/login", body: { user: "ana", password: password }, expect { body.token: secret(string) } }
}
```

## Choose what to run

```
soyyo run tests --tag smoke         # only with this tag
soyyo run tests --tag '!slow'       # everything but this tag
soyyo run tests/orders.soyyo:12     # only the scenario at line 12
soyyo run tests --match 'payment'   # by name
```

Tags go in the suite or in the scenario: `tags: ["smoke"]`.

## Run in the CI

An example with GitHub Actions:

```yaml
name: Integration tests
on: [push]

jobs:
  tests:
    runs-on: ubuntu-latest
    steps:
      - uses: actions/checkout@v4

      - name: Install Soyyo
        run: |
          curl -fsSL -o soyyo https://github.com/soyyo-lang/soyyo/releases/download/v0.8.0/soyyo-linux-amd64
          sudo install soyyo /usr/local/bin/soyyo

      - name: Start the application
        run: docker compose up -d --wait

      - name: Find mistakes before running
        run: soyyo check tests

      - name: Run
        run: soyyo run tests --report junit=report.xml --report html=report.html

      - uses: actions/upload-artifact@v4
        if: always()
        with: { name: soyyo-report, path: report.* }
```

`soyyo run` exits with 1 if a test fails and with 2 if a file has a mistake, so the job fails by itself. The HTML report is one file, with every request and answer: open it in the browser.

## You are done

From here, go by what you need:

- **Follow the contract of your API:** [OpenAPI](/openapi).
- **Solve a specific task:** [recipes](/recipes), such as testing with a database, a queue or a program.
- **Test something other than HTTP:** [gRPC](/guide/grpc), [databases](/guide/databases), [MongoDB](/guide/mongodb), [Kafka](/guide/kafka), [RabbitMQ](/guide/rabbitmq).
- **Look something up:** [actions](/reference/actions), [functions and types](/reference/functions) and the [command line](/reference/cli).
- **Write faster:** set up [your editor and your AI assistant](/editors).
