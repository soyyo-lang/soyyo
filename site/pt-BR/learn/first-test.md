# 1. Seu primeiro teste

Em sete lições curtas, você vai testar uma pequena loja online, de um único pedido HTTP até um projeto inteiro rodando no CI. Cada lição parte da anterior.

## Abra a loja

A loja é uma API de demonstração. Ela guarda tudo na memória, então não há o que estragar. Em um terminal, inicie e deixe rodando:

```
go run github.com/soyyo-lang/soyyo/examples/api@latest
```

É preciso ter o [Go](https://go.dev/dl/). Ela atende em `http://127.0.0.1:8099` e não mostra nada na tela: é assim mesmo.

## Escreva o teste

Em outro terminal, crie uma pasta vazia e, nela, o arquivo `health.soyyo`:

```soyyo [health.soyyo]
scenario "a loja está aberta" {
  http "pergunta à loja" {
    get: "http://127.0.0.1:8099/health"
    expect { status: 200, body: { ok: true } }
  }
}
```

Leia em voz alta: *no cenário "a loja está aberta", faça um pedido HTTP; espero status 200 e um corpo em que `ok` é true.*

- Um **cenário** é um teste. O nome dele é uma frase comum.
- `http` é uma **ação**: um passo que faz algo. O texto depois dela é só uma descrição.
- `expect` diz como o resultado tem de ser.

## Rode

```
soyyo run health.soyyo
```

```
✓ health › a loja está aberta 5.0ms

PASSOU  1 passou  1 passos, 2 verificações em 5.6ms
```

As mensagens aparecem assim se você [escolheu o português](/pt-BR/start#mensagens-em-portugues).

## Quebre de propósito

Não dá para confiar em um teste que você nunca viu falhar. Troque `true` por `false` e rode de novo:

<!-- fails: esperado  false -->
```soyyo [health-quebrado.soyyo]
scenario "a loja está aberta" {
  http "pergunta à loja" {
    get: "http://127.0.0.1:8099/health"
    expect { status: 200, body: { ok: false } }
  }
}
```

```
✗ health › a loja está aberta 1.4ms
    http pergunta à loja  health.soyyo:2
      body.ok  linha 4
        esperado  false
        obtido    true
      → GET http://127.0.0.1:8099/health
      ← 200 OK
        content-type: application/json

        {"ok":true}
```

Aparecem o campo, a linha, o que você esperava, o que veio e toda a conversa com o servidor. Raramente é preciso rodar de novo só para entender.

## Ache erros sem rodar

Agora escreva `gett` no lugar de `get` e use o `check`:

```
soyyo check health.soyyo
```

```
health.soyyo:3:5: erro: `gett` não existe em http  [field.unknown]
     3 |     gett: "http://127.0.0.1:8099/health"
       |     ^^^^
  dica: você quis dizer `get`?
```

O `check` nunca usa a rede. No [VS Code e no Zed](/pt-BR/editors), os mesmos erros aparecem enquanto você digita.

## Experimente

Pare a loja com Ctrl+C e rode o teste. O que a mensagem sugere fazer?

::: details Resposta
Ela diz que nada está atendendo em `127.0.0.1:8099` e sugere acrescentar `eventually: 30s`, caso o serviço ainda esteja subindo. É o assunto da lição 4. Inicie a loja de novo antes de continuar.
:::

A seguir: [descreva o resultado](/pt-BR/learn/describe).
