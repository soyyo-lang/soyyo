---
paths:
  - "mcp.go"
---
- O servidor atende a duas gerações do protocolo. Requisição com versão em `_meta` segue 2026-07-28, sem sessão; `initialize` segue as antigas. Teste as duas.
- Nada além de JSON-RPC pode ir para stdout. Diagnóstico vai para stderr.
- Erro de uso volta como resultado com `isError`, para o modelo se corrigir; erro JSON-RPC é só para falha de protocolo.
- Todo caminho recebido passa por `inside`.
