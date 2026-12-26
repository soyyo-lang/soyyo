#!/usr/bin/env bash
# Se há código alterado, só deixa encerrar quando lint e testes passam.
# Sem mudança desde a última verificação que passou, sai na hora.
cd "$CLAUDE_PROJECT_DIR" || exit 0
files() { git ls-files -m -o --exclude-standard -- '*.go' '*.soyyo' '*.html' 'internal/i18n/locales/*' 'testdata/_messages/*' go.mod; }
[ -n "$(files)" ] || exit 0
stamp="$(git rev-parse --git-dir)/soyyo-check"
state="$(files | while IFS= read -r f; do echo "$f"; [ -f "$f" ] && git hash-object "$f"; done | git hash-object --stdin)"
[ "$(cat "$stamp" 2>/dev/null)" = "$state" ] && exit 0
if out="$(mise run check 2>&1)"; then
  echo "$state" > "$stamp"
  exit 0
fi
{ echo "mise run check falhou:"; echo "$out" | tail -60; } >&2
exit 2
