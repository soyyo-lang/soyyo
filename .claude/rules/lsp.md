---
paths:
  - "internal/lsp/**"
  - "internal/rpc/**"
---
- Completar, hover e definição partem dos tokens (`scan` em `context.go`), não da árvore: o arquivo quase sempre está incompleto enquanto a pessoa digita.
- São três formas de contar posição: LSP em UTF-16, lexer em caracteres, texto em bytes. Converta só com `offset`, `pos` e `langOff`.
- Um caso novo entra na tabela de `TestLSPCompletion` ou `TestLSPHoverAndDefinition`; o `|` marca o cursor.
