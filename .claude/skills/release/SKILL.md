---
name: release
description: Publica uma nova versão do Soyyo criando a tag que dispara o workflow de release.
disable-model-invocation: true
argument-hint: "[versão, ex.: 0.3.0]"
---
Versão pedida: $ARGUMENTS

1. Confirme que está em `main`, com a árvore limpa e atualizada com `origin/main`. Se não, pare e pergunte.
2. Sem versão pedida, proponha uma a partir dos commits desde a última tag: quebra de sintaxe, de CLI ou do JSON sobe o menor enquanto estivermos em 0.x; o resto sobe o patch.
3. Mova os itens de "Não lançado" do `CHANGELOG.md` para a nova versão, com a data. Só o que muda para quem usa.
4. Ajuste a versão da extensão: `npm version <versão> --no-git-tag-version` em `editors/vscode`.
5. Rode `mise run check`, faça o commit `release: v<versão>` e mostre o resultado.
6. Com o ok da pessoa, crie a tag `v<versão>` e envie commit e tag. O GitHub Actions compila e publica; nunca publique da máquina local.
