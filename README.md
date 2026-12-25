# Soyyo

> La garantía soy yo.

Testes de integração legíveis, em um binário só, sem dependências.

```
soyyo init            # cria exemplo.soyyo
soyyo run             # executa tudo a partir da pasta atual
soyyo check           # confere sem executar
soyyo docs            # a linguagem inteira, boa para ler ou dar a uma IA
```

A linguagem está em [docs/linguagem.md](docs/linguagem.md). Exemplos em [examples/](examples): `soyyo run examples` sobe a API de exemplo sozinho (precisa de Go instalado).

## Editores e IA

`soyyo lsp` e `soyyo mcp`. Configuração em [docs/editores-e-ia.md](docs/editores-e-ia.md).

## Desenvolver

As versões das ferramentas e as tarefas ficam no [`mise.toml`](mise.toml). Com o [mise](https://mise.jdx.dev) instalado:

```
mise trust && mise install
mise run check        # lint e testes, igual ao CI
mise run build        # gera ./soyyo
mise tasks            # todas as tarefas
```

Sem o mise, basta Go 1.24 ou mais novo: `go build -o soyyo .` e `go test ./...`. O projeto usa só a biblioteca padrão.

Para publicar uma versão, envie uma tag `v0.2.0`: o GitHub Actions compila para todas as plataformas e cria a release.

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
- Se o pipeline define `TRACEPARENT`, cada cenário ganha um link para ele.

## Código

| Pasta | Conteúdo |
|---|---|
| `internal/lang` | lexer, parser, verificador, formatador |
| `internal/engine` | avaliação, formas, ações, execução paralela |
| `internal/report` | console, HTML, JUnit, JSON, OTLP |
| `internal/lsp`, `mcp.go` | servidor de linguagem e servidor MCP |
| `editors/vscode`, `editors/zed` | extensões de editor |
| `editors/tree-sitter-soyyo` | gramática usada pelo Zed; serve também a Neovim e Helix |
| `CLAUDE.md`, `.claude`, `.mcp.json` | configuração para o Claude Code |

Para criar uma ação nativa, acrescente uma entrada no mapa de `internal/engine/actions.go`: verificador e `soyyo docs` passam a conhecê-la.
