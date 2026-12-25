#!/usr/bin/env bash
# Formata o que mudou. Nunca atrapalha: um arquivo pela metade é deixado como está.
cd "$CLAUDE_PROJECT_DIR" || exit 0
input="$(cat)"
case "$input" in
  *.go\"*) mise exec -- gofmt -w main.go mcp.go ./*_test.go internal examples ;;
  *.soyyo\"*) mise exec -- go run . fmt examples testdata/smoke internal/i18n/locales ;;
esac >/dev/null 2>&1
exit 0
