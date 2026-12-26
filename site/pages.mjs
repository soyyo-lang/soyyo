// Gera as páginas que já existem no projeto: o guia (o mesmo de `soyyo docs`), os editores e os exemplos.
// O que sai daqui fica fora do git. Para mudar um texto, mude a origem.
import { copyFileSync, mkdirSync, readFileSync, readdirSync, rmSync, writeFileSync } from 'node:fs';

const root = new URL('../', import.meta.url);
const read = (p) => readFileSync(new URL(p, root), 'utf8').replaceAll('\r\n', '\n');
const repo = 'https://github.com/soyyo-lang/soyyo';

// Uma por seção do guia, na ordem; a primeira é a introdução. O endereço é igual nos dois idiomas.
const slugs = ['language', 'structure', 'steps', 'databases', 'mongodb', 'kafka', 'rabbitmq', 'assertions', 'reuse', 'data-driven',
  'parallelism', 'performance', 'options', 'values', 'plugins', 'running', 'messages', 'good-practices'];

const langs = {
  en: {
    dir: '', editors: 'docs/editors-and-ai.md', examples: 'Examples',
    intro: `These files are in the [examples folder](${repo}/tree/main/examples), and all of them run on every change to the project.\n\n\`\`\`\ngit clone ${repo}\ncd soyyo\nsoyyo run examples\n\`\`\`\n\nThey start a demo API by themselves, so you need Go. The ones that use a server are skipped if you don't set its address.`,
  },
  'pt-BR': {
    dir: 'pt-BR/', editors: 'docs/pt-BR/editores-e-ia.md', examples: 'Exemplos',
    intro: `Estes arquivos estão na [pasta de exemplos](${repo}/tree/main/examples), e todos rodam a cada mudança no projeto. Os comentários estão em inglês.\n\n\`\`\`\ngit clone ${repo}\ncd soyyo\nsoyyo run examples\n\`\`\`\n\nEles sobem sozinhos uma API de demonstração, então é preciso ter Go. Os que usam um servidor são pulados se você não disser o endereço dele.`,
  },
};

const write = (path, source, body) => writeFileSync(new URL('site/' + path, root), `---\nsource: ${source}\n---\n\n${body.trim()}\n`);

const menu = {};
for (const [lang, l] of Object.entries(langs)) {
  const source = `internal/i18n/locales/${lang}/guide.md`;
  const parts = read(source).split(/^(?=## )/m);
  if (parts.length !== slugs.length) {
    throw new Error(`${source} tem ${parts.length - 1} seções, e site/pages.mjs conhece ${slugs.length - 1}: inclua a nova em slugs e no menu (.vitepress/config.mts)`);
  }
  rmSync(new URL(`site/${l.dir}guide`, root), { recursive: true, force: true });
  mkdirSync(new URL(`site/${l.dir}guide`, root), { recursive: true });
  menu[lang] = {};
  parts.forEach((text, i) => {
    const body = text.replace(/^## /, '# ');
    menu[lang][slugs[i]] = body.match(/^# (.+)$/m)[1].replaceAll('`', '');
    write(`${l.dir}guide/${slugs[i]}.md`, source, body);
  });

  // A linha com o link para o outro idioma não faz falta: o site tem o seletor.
  const editors = read(l.editors).replace(/^.*\*\*(English|Português)\*\*.*\n/m, '');
  menu[lang].editors = editors.match(/^# (.+)$/m)[1];
  write(`${l.dir}editors.md`, l.editors, editors);

  const examples = readdirSync(new URL('examples', root)).filter((f) => /^\d.*\.soyyo$/.test(f)).sort().map((f) => {
    const src = read('examples/' + f);
    const about = src.match(/^(# .*\n)+/)?.[0] ?? '';
    const name = f.replace(/^\d+-|\.soyyo$/g, '').replaceAll('-', ' ');
    const text = about.replace(/^# /gm, '').trim().replace(/[<>]/g, (c) => (c === '<' ? '&lt;' : '&gt;'));
    return `## ${name[0].toUpperCase() + name.slice(1)}\n\n${text}\n\n\`\`\`soyyo [examples/${f}]\n${src.slice(about.length).trim()}\n\`\`\``;
  });
  menu[lang].examples = l.examples;
  write(`${l.dir}examples.md`, 'examples/README.md', `# ${l.examples}\n\n${l.intro}\n\n${examples.join('\n\n')}`);
}
writeFileSync(new URL('site/.vitepress/menu.json', root), JSON.stringify(menu, null, 2) + '\n');

mkdirSync(new URL('site/public', root), { recursive: true });
for (const f of ['icon.svg', 'icon.png', 'mark.svg']) copyFileSync(new URL('docs/logo/' + f, root), new URL('site/public/' + f, root));
