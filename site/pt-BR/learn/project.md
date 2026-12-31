# 7. Leve para o seu projeto

Você já conhece a linguagem. Falta organizar os arquivos, escolher o ambiente e rodar tudo no CI.

## Organize

```
testes/
├── lib/
│   └── loja.soyyo        componentes e formas que todos usam
├── pedidos.soyyo         um arquivo por assunto
├── pagamentos.soyyo
└── casos/
    └── pedidos.json
```

`soyyo run testes` roda a pasta inteira. Arquivos sem cenário, como `lib/loja.soyyo`, não são testes.

## Escolha o ambiente

Em `loja.soyyo`, você escreveu `var base = env("BASE_URL", "http://127.0.0.1:8099")`. Uma `var` pode ser mudada de fora:

```
BASE_URL=https://homologacao.example.com soyyo run testes
```

Senhas também vêm do ambiente, sempre dentro de `secret`. Um token que chega em uma resposta é marcado no `expect`, e fica escondido mesmo se o passo falhar:

```soyyo [ambiente.soyyo]
var base = env("BASE_URL", "http://127.0.0.1:8099")
let senha = secret(env("SHOP_PASSWORD", "secret123"))

scenario "entra em qualquer ambiente" {
  http { post: "${base}/login", body: { user: "ana", password: senha }, expect { body.token: secret(string) } }
}
```

## Escolha o que rodar

```
soyyo run testes --tag smoke         # só com esta tag
soyyo run testes --tag '!lento'      # tudo, menos esta tag
soyyo run testes/pedidos.soyyo:12    # só o cenário da linha 12
soyyo run testes --match 'pagamento' # pelo nome
```

As tags ficam na suite ou no cenário: `tags: ["smoke"]`.

## Rode no CI

Um exemplo com o GitHub Actions:

```yaml
name: Testes de integração
on: [push]

jobs:
  testes:
    runs-on: ubuntu-latest
    env: { SOYYO_LANG: pt-BR }
    steps:
      - uses: actions/checkout@v4

      - name: Instala o Soyyo
        run: |
          curl -fsSL -o soyyo https://github.com/soyyo-lang/soyyo/releases/download/v0.8.0/soyyo-linux-amd64
          sudo install soyyo /usr/local/bin/soyyo

      - name: Sobe a aplicação
        run: docker compose up -d --wait

      - name: Procura erros antes de rodar
        run: soyyo check testes

      - name: Roda
        run: soyyo run testes --report junit=relatorio.xml --report html=relatorio.html

      - uses: actions/upload-artifact@v4
        if: always()
        with: { name: relatorio-soyyo, path: relatorio.* }
```

O `soyyo run` sai com 1 se um teste falhar e com 2 se um arquivo tiver erro, então o job falha sozinho. O relatório HTML é um arquivo só, com cada pedido e resposta: abra no navegador.

## Terminou

Daqui em diante, siga pelo que você precisa:

- **Seguir o contrato da sua API:** [OpenAPI](/pt-BR/openapi).
- **Resolver uma tarefa:** as [receitas](/pt-BR/recipes), como testar com um banco, uma fila ou um programa.
- **Testar algo além de HTTP:** [gRPC](/pt-BR/guide/grpc), [bancos de dados](/pt-BR/guide/databases), [MongoDB](/pt-BR/guide/mongodb), [Kafka](/pt-BR/guide/kafka), [RabbitMQ](/pt-BR/guide/rabbitmq).
- **Consultar:** as [ações](/pt-BR/reference/actions), as [funções e tipos](/pt-BR/reference/functions) e a [linha de comando](/pt-BR/reference/cli).
- **Escrever mais rápido:** configure [seu editor e seu assistente de IA](/pt-BR/editors).
