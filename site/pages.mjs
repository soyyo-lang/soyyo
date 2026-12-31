// Gera as páginas que já existem no projeto: o guia e a referência (os mesmos de `soyyo docs`), os editores e os exemplos.
// O que sai daqui fica fora do git. Para mudar um texto, mude a origem.
import { execFileSync } from 'node:child_process';
import { copyFileSync, mkdirSync, readFileSync, readdirSync, rmSync, writeFileSync } from 'node:fs';

const root = new URL('../', import.meta.url);
const read = (p) => readFileSync(new URL(p, root), 'utf8').replaceAll('\r\n', '\n');
const repo = 'https://github.com/soyyo-lang/soyyo';

// O endereço de cada seção do guia, na ordem, com o título em inglês: a montagem confere se um corresponde ao outro.
// O endereço é igual nos dois idiomas.
const sections = {
  language: 'The Soyyo language',
  structure: 'Structure of a file',
  steps: 'Steps',
  https: 'HTTPS and certificates',
  databases: 'Databases',
  grpc: 'gRPC',
  mongodb: 'MongoDB',
  kafka: 'Messages in Kafka',
  rabbitmq: 'Messages in RabbitMQ',
  assertions: 'Assertions',
  'fake-data': 'Fake data',
  schemas: 'JSON Schema and OpenAPI',
  reuse: 'Reuse',
  'data-driven': 'One scenario, many inputs',
  parallelism: 'Parallelism',
  performance: 'Performance',
  options: 'Options of a scenario',
  values: 'Values',
  plugins: 'Plugins',
  running: 'Running',
  reports: 'Reports and telemetry',
  messages: 'Messages',
  'good-practices': 'Good practices',
};
const slugs = Object.keys(sections);

const langs = {
  en: {
    dir: '', editors: 'docs/editors-and-ai.md', examples: 'Examples',
    ref: {
      actions: 'Actions', functions: 'Functions and types', cli: 'Command line', field: 'Field', result: 'Result', what: 'What it is', fn: 'Function', type: 'Type', types: 'Types', fns: 'Functions',
      actionsIntro: 'Every action, with the fields it accepts and what it returns. Besides these, every action accepts `expect`, `eventually`, `while`, `every`, `timeout` and `when`: see [Steps](/guide/steps). The operations of an OpenAPI contract are steps too: see [Test from your OpenAPI contract](/openapi).',
      functionsIntro: 'Use them in any value. The types go where you describe a result: see [Assertions](/guide/assertions).',
      cliIntro: 'This is what `soyyo help` shows.',
    },
    intro: `These files are in the [examples folder](${repo}/tree/main/examples), and all of them run on every change to the project.\n\n\`\`\`\ngit clone ${repo}\ncd soyyo\nsoyyo run examples\n\`\`\`\n\nThey start a demo API by themselves, so you need Go. The ones that use a server are skipped if you don't set its address.`,
  },
  'pt-BR': {
    dir: 'pt-BR/', editors: 'docs/pt-BR/editores-e-ia.md', examples: 'Exemplos',
    ref: {
      actions: 'Ações', functions: 'Funções e tipos', cli: 'Linha de comando', field: 'Campo', result: 'Resultado', what: 'O que é', fn: 'Função', type: 'Tipo', types: 'Tipos', fns: 'Funções',
      actionsIntro: 'Todas as ações, com os campos que aceitam e o que devolvem. Além deles, toda ação aceita `expect`, `eventually`, `while`, `every`, `timeout` e `when`: veja [Passos](/pt-BR/guide/steps). As operações de um contrato OpenAPI também são passos: veja [Teste a partir do seu contrato OpenAPI](/pt-BR/openapi).',
      functionsIntro: 'Use em qualquer valor. Os tipos entram onde você descreve um resultado: veja [Assertions](/pt-BR/guide/assertions).',
      cliIntro: 'É o que o `soyyo help` mostra.',
    },
    intro: `Estes arquivos estão na [pasta de exemplos](${repo}/tree/main/examples), e todos rodam a cada mudança no projeto. Os comentários estão em inglês.\n\n\`\`\`\ngit clone ${repo}\ncd soyyo\nsoyyo run examples\n\`\`\`\n\nEles sobem sozinhos uma API de demonstração, então é preciso ter Go. Os que usam um servidor são pulados se você não disser o endereço dele.`,
  },
};

const write = (path, source, body) => writeFileSync(new URL('site/' + path, root), `---\nsource: ${source}\n---\n\n${body.trim()}\n`);

// Texto que vem do binário, dentro de uma célula de tabela.
const cell = (t) => t.replaceAll('|', '\\|').replaceAll('<', '&lt;').replaceAll('{{', '{&#123;');
const table = (heads, rows) => `| ${heads.join(' | ')} |\n|${heads.map(() => '---|').join('')}\n${rows.map((r) => `| ${r.join(' | ')} |`).join('\n')}`;

// O exemplo das funções é um cenário que roda no CI.
const sample = read('examples/12-values.soyyo').match(/^scenario "what each function returns"[\s\S]+/m)[0].trim();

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
    if (lang === 'en' && menu.en[slugs[i]] !== sections[slugs[i]]) {
      throw new Error(`site/pages.mjs espera "${sections[slugs[i]]}" em guide/${slugs[i]}, mas a seção nessa posição é "${menu.en[slugs[i]]}"`);
    }
    write(`${l.dir}guide/${slugs[i]}.md`, source, body);
  });

  const docs = JSON.parse(execFileSync('go', ['run', '.', 'docs', '--json', '--lang', lang], { cwd: root, encoding: 'utf8', maxBuffer: 1 << 24 }));
  const t = l.ref;
  mkdirSync(new URL(`site/${l.dir}reference`, root), { recursive: true });
  const fields = (list, head) => table([head, t.what], list.map((f) => [`\`${f.name}\``, cell(f.doc)]));
  const actions = Object.values(docs.actions).sort((a, b) => a.name.localeCompare(b.name));
  write(`${l.dir}reference/actions.md`, 'internal/engine/actions.go', `# ${t.actions}\n\n${t.actionsIntro}\n\n` + actions.map((a) =>
    `## ${a.name}\n\n${cell(a.doc)}\n\n\`\`\`soyyo\n${a.example}\n\`\`\`\n\n${fields(a.fields, t.field)}\n\n${fields(a.outputs, t.result)}`).join('\n\n'));
  // "base64(text)" ou "env("NAME", default?) explicação": a chamada termina no parêntese que fecha o primeiro.
  const split = (s) => {
    let depth = 0;
    const end = [...s].findIndex((c) => (c === '(' && ++depth, c === ')' && --depth === 0));
    return ['`' + s.slice(0, end + 1).replaceAll('|', '\\|') + '`', cell(s.slice(end + 1).trim())];
  };
  write(`${l.dir}reference/functions.md`, 'internal/engine/actions.go', `# ${t.functions}\n\n${t.functionsIntro}\n\n\`\`\`soyyo\n${sample}\n\`\`\`\n\n## ${t.fns}\n\n${table([t.fn, t.what], Object.values(docs.functions).map(split))}\n\n## ${t.types}\n\n${table([t.type, t.what], Object.entries(docs.types).map(([k, v]) => [`\`${k}\``, cell(v)]))}`);
  write(`${l.dir}reference/cli.md`, `internal/i18n/locales/${lang}/usage.txt`, `# ${t.cli}\n\n${t.cliIntro}\n\n\`\`\`\n${read(`internal/i18n/locales/${lang}/usage.txt`).trim()}\n\`\`\``);
  for (const k of ['actions', 'functions', 'cli']) menu[lang][k] = t[k];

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
