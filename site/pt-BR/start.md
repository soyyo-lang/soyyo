# Começar

## Instalar

Com Go:

```
go install github.com/soyyo-lang/soyyo@latest
```

Sem Go, baixe o arquivo do seu sistema em [Releases](https://github.com/soyyo-lang/soyyo/releases) e coloque no PATH com o nome `soyyo`.

::: tip No macOS
Um arquivo baixado pelo navegador precisa ser liberado antes:

```
chmod +x soyyo-darwin-arm64
xattr -d com.apple.quarantine soyyo-darwin-arm64
```
:::

## Mensagens em português

O padrão é inglês. Para mudar, use `--lang pt-BR` ou defina a variável:

```
export SOYYO_LANG=pt-BR
```

## Seu primeiro teste

```
soyyo init
soyyo run example.soyyo
```

O `init` cria este arquivo. Ele chama um site público, então é preciso ter internet:

<<< ../../internal/i18n/locales/pt-BR/starter.soyyo

## Três comandos para o dia a dia

| Comando | O que faz |
|---|---|
| `soyyo check` | acha erros nos arquivos, sem executar nada |
| `soyyo run` | roda os cenários da pasta atual |
| `soyyo fmt` | formata os arquivos |

O `soyyo help` mostra os outros, e o `soyyo docs` mostra o guia no terminal.

## Para onde ir agora

- **Está começando?** Siga as [sete lições](/pt-BR/learn/first-test). Elas vão do primeiro pedido até os testes rodando no CI.
- **Sua API tem um contrato OpenAPI ou Swagger?** Comece [por ele](/pt-BR/openapi): as respostas são conferidas sem você escrever nenhuma forma.
- **Tem uma tarefa para resolver?** Veja as [receitas](/pt-BR/recipes).
- **Vem de outra ferramenta?** Veja o [comparativo](/pt-BR/compare), leia [a linguagem](/pt-BR/guide/language) e veja os [exemplos](/pt-BR/examples).
