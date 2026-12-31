# Examples

```
soyyo run examples                          # everything
soyyo run examples/02-shapes.soyyo -v       # one file, showing every step
soyyo run examples/02-shapes.soyyo:20       # only the scenario at line 20
soyyo run examples --tag smoke              # by tag
soyyo run examples --report html=out.html   # with a report
```

The suites start the demo API in [`api/`](api) by themselves, so you need Go. To use an API that is already running, set `BASE_URL`.

| File | Shows |
|---|---|
| [01-basics](01-basics.soyyo) | a request, `expect`, `check`, `before` |
| [02-shapes](02-shapes.soyyo) | everything an assertion can say; needs no server |
| [03-reuse](03-reuse.soyyo) | components, modules and automatic cleanup |
| [04-data-driven](04-data-driven.soyyo) | one scenario for many inputs, inline or from a JSON file |
| [05-http](05-http.soyyo) | query, headers, authentication, forms, upload, cookies, redirects, tracing, client certificates (mTLS) |
| [06-waiting-and-parallel](06-waiting-and-parallel.soyyo) | `eventually`, `tcp`, `parallel`, `timeout` |
| [07-order-and-locks](07-order-and-locks.soyyo) | `serial`, `lock`, `before each` |
| [08-performance](08-performance.soyyo) | `repeat` and limits on p50, p95 and errors |
| [09-commands](09-commands.soyyo) | `exec`: code, output, input, environment |
| [10-database](10-database.soyyo) | `sql` on SQLite, PostgreSQL and MySQL, and `redis`; each server is skipped without `DATABASE_URL`, `MYSQL_URL` or `REDIS_URL`; `mise run examples:infra` starts them in Docker and sets these |
| [11-plugins](11-plugins.soyyo) | an action written in Python |
| [12-values](12-values.soyyo) | texts, numbers, functions, `var`, `secret` |
| [13-kafka](13-kafka.soyyo) | `kafka`: publish, wait for messages, filter with `where`; skipped without `KAFKA_BROKERS` |
| [14-rabbitmq](14-rabbitmq.soyyo) | `rabbitmq`: listen, publish, wait for messages, send to a queue; skipped without `RABBITMQ_URL` |
| [15-mongodb](15-mongodb.soyyo) | `mongo`: insert, find, update, delete, aggregate and commands; skipped without `MONGO_URL` |
| [16-fixtures](16-fixtures.soyyo) | tables and data loaded from `.sql` files with `script` and `file`, in a database of its own for each scenario; PostgreSQL and MySQL are skipped without `DATABASE_URL` or `MYSQL_URL` |
| [17-grpc](17-grpc.soyyo) | `grpc`: calls, errors, streams, with reflection or a `.proto` file |
| [18-fake-data](18-fake-data.soyyo) | `fake`, `one_of`, `format` and `check_digits`: test data from shapes; needs no server |
| [19-json-schema](19-json-schema.soyyo) | shapes and test data from [a JSON Schema](schemas/order.json) |
| [20-openapi](20-openapi.soyyo) | the answers checked against the schemas of [an OpenAPI contract](api/openapi.yaml) |
| [21-openapi-operations](21-openapi-operations.soyyo) | the API called by the names in the contract, with every answer checked |
| [lib/](lib) | the components the others import; [br](lib/br.soyyo) (CPF, CNPJ, CEP...) and [codes](lib/codes.soyyo) (EAN, ISBN, IMEI) are ready to copy |

To see what the messages look like when something is wrong, read [`testdata/_messages`](../testdata/_messages).
