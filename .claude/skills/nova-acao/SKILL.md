---
name: nova-acao
description: Acrescenta uma ação nativa à linguagem Soyyo, como kafka, grpc ou mysql. Use quando pedirem suporte a um novo protocolo ou serviço.
---
Antes de tudo, confirme que um plugin não resolve: ação nativa só vale para algo comum e viável com a biblioteca padrão. Outro banco SQL não é ação nova: entra em `schemes`, em `internal/engine/sql.go`.

1. Combine a sintaxe com a pessoa mostrando um exemplo de uso em `.soyyo`.
2. Registre a ação no mapa de `internal/engine/actions.go`, com `in`, `out`, `oneOf` e `example`, e descreva tudo em `action.<nome>.*` nos dois `ui.json`. Isso já alimenta verificador, LSP, MCP e `soyyo docs`.
3. Na função da ação:
   - respeite `ctx`: cancelar precisa interromper a espera de rede na hora;
   - preencha `c.step.Request` antes da chamada e `Response` depois, sem senhas nem DSN;
   - preencha `Phases` e `Attrs`, com nomes das convenções semânticas do OpenTelemetry;
   - devolva `time` nos resultados;
   - passe todo erro de rede por `explain` e crie códigos próprios em `errors.json` para o que a pessoa pode corrigir.
4. Se for uma chamada de rede, inclua o nome na lista de spans `CLIENT` em `internal/report/otlp.go`.
5. Se houver um campo que descreve bem o passo, inclua-o em `stepLabel`, em `run.go`.
6. Teste sucesso, erro do serviço, conexão recusada e cancelamento. Se depender de um servidor, acrescente-o a `compose.yaml`, ao job `examples` do CI e a `examples/10-database.soyyo`, com `when`.
7. Rode `mise run check` e `mise run examples`.
