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

## No seu CI

O `soyyo run` sai com erro se um cenário falhar. Para um relatório que o CI consiga mostrar:

```
soyyo run --report junit=report.xml --report html=report.html
```

A seguir: [a linguagem](/pt-BR/guide/language) ou [os exemplos](/pt-BR/examples).
