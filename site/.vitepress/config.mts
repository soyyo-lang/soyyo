import { readFileSync } from 'node:fs';
import { defineConfig, type DefaultTheme } from 'vitepress';

const json = (p: string) => JSON.parse(readFileSync(new URL(p, import.meta.url), 'utf8'));
const menu = json('./menu.json'); // gerado por pages.mjs, com os títulos das páginas
const grammar = json('../../editors/vscode/syntaxes/soyyo.tmLanguage.json');

const repo = 'https://github.com/soyyo-lang/soyyo';
const base = process.env.SITE_BASE ?? '/';

type Lang = 'en' | 'pt-BR';
const learn = ['first-test', 'describe', 'connect', 'wait', 'reuse', 'cases', 'project'];

// O título de uma página escrita à mão é o primeiro # dela.
const title = (dir: string, page: string) => readFileSync(new URL(`..${dir}${page}.md`, import.meta.url), 'utf8').match(/^# (.+)$/m)![1];

function sidebar(lang: Lang, t: Record<'learn' | 'tasks' | 'language' | 'services' | 'reference', string>): DefaultTheme.SidebarItem[] {
  const dir = lang === 'en' ? '/' : `/${lang}/`;
  const own = (...pages: string[]) => pages.map((p) => ({ text: title(dir, p), link: dir + p }));
  const made = (folder: string, ...pages: string[]) => pages.map((p) => ({ text: menu[lang][p], link: dir + folder + p }));
  return [
    { text: t.learn, items: own('start', 'openapi', ...learn.map((p) => 'learn/' + p)) },
    { text: t.tasks, items: [...own('recipes'), ...made('', 'examples', 'editors'), ...made('guide/', 'good-practices'), ...own('compare')] },
    { text: t.language, collapsed: false, items: made('guide/', 'language', 'structure', 'steps', 'assertions', 'fake-data', 'schemas', 'values', 'reuse', 'data-driven', 'options', 'parallelism', 'performance', 'running', 'reports', 'messages') },
    { text: t.services, collapsed: false, items: made('guide/', 'https', 'grpc', 'databases', 'mongodb', 'kafka', 'rabbitmq', 'plugins') },
    { text: t.reference, collapsed: false, items: made('reference/', 'actions', 'functions', 'cli') },
  ];
}

export default defineConfig({
  base,
  title: 'Soyyo',
  cleanUrls: true,
  head: [
    ['link', { rel: 'icon', type: 'image/svg+xml', href: base + 'icon.svg' }],
    ['meta', { property: 'og:image', content: 'https://soyyo.dev/icon.png' }],
    ['meta', { name: 'theme-color', content: '#17332A' }],
  ],
  markdown: {
    languages: [{ ...grammar, name: 'soyyo' }],
    // ```soyyo [pedidos.soyyo] e ```json [pedido.json] mostram o nome do arquivo acima do código.
    config: (md) => {
      const fence = md.renderer.rules.fence!;
      md.renderer.rules.fence = (tokens, i, ...rest) => {
        const name = tokens[i].info.match(/^(?:soyyo|json) \[(.+)\]$/)?.[1];
        return (name ? `<div class="file-name">${md.utils.escapeHtml(name)}</div>` : '') + fence(tokens, i, ...rest);
      };
    },
  },
  sitemap: { hostname: 'https://soyyo.dev' + base },
  themeConfig: {
    logo: '/icon.svg',
    socialLinks: [{ icon: 'github', link: repo }],
    search: {
      provider: 'local',
      options: {
        locales: {
          'pt-BR': {
            translations: {
              button: { buttonText: 'Buscar', buttonAriaLabel: 'Buscar' },
              modal: {
                displayDetails: 'Mostrar detalhes', resetButtonTitle: 'Limpar a busca', backButtonTitle: 'Fechar a busca', noResultsText: 'Nada encontrado para',
                footer: { selectText: 'abrir', navigateText: 'navegar', closeText: 'fechar' },
              },
            },
          },
        },
      },
    },
    editLink: {
      // As páginas geradas levam à origem delas, não ao arquivo que pages.mjs criou.
      pattern: ({ filePath, frontmatter }) => 'https://github.com/soyyo-lang/soyyo/edit/main/' + (frontmatter.source ?? 'site/' + filePath),
      text: 'Suggest a change to this page',
    },
    footer: { message: 'Released under the Apache 2.0 License.', copyright: 'La garantía soy yo.' },
  },
  locales: {
    root: {
      label: 'English',
      lang: 'en',
      description: 'Readable integration tests, in a single binary.',
      themeConfig: {
        nav: [
          { text: 'Learn', link: '/start', activeMatch: '^/(start|openapi|learn/)' },
          { text: 'Recipes', link: '/recipes' },
          { text: 'Guide', link: '/guide/language', activeMatch: '^/guide/' },
          { text: 'Reference', link: '/reference/actions', activeMatch: '^/reference/' },
          { text: 'Releases', link: repo + '/releases' },
        ],
        sidebar: sidebar('en', { learn: 'Learn', tasks: 'Get things done', language: 'The language', services: 'Services', reference: 'Reference' }),
      },
    },
    'pt-BR': {
      label: 'Português',
      lang: 'pt-BR',
      link: '/pt-BR/',
      description: 'Testes de integração fáceis de ler, em um único binário.',
      themeConfig: {
        nav: [
          { text: 'Aprender', link: '/pt-BR/start', activeMatch: '^/pt-BR/(start|openapi|learn/)' },
          { text: 'Receitas', link: '/pt-BR/recipes' },
          { text: 'Guia', link: '/pt-BR/guide/language', activeMatch: '^/pt-BR/guide/' },
          { text: 'Referência', link: '/pt-BR/reference/actions', activeMatch: '^/pt-BR/reference/' },
          { text: 'Versões', link: repo + '/releases' },
        ],
        sidebar: sidebar('pt-BR', { learn: 'Aprender', tasks: 'Resolver tarefas', language: 'A linguagem', services: 'Serviços', reference: 'Referência' }),
        outline: { label: 'Nesta página' },
        docFooter: { prev: 'Anterior', next: 'Próxima' },
        editLink: {
          pattern: ({ filePath, frontmatter }) => 'https://github.com/soyyo-lang/soyyo/edit/main/' + (frontmatter.source ?? 'site/' + filePath),
          text: 'Sugerir uma mudança nesta página',
        },
        footer: { message: 'Publicado sob a licença Apache 2.0.', copyright: 'La garantía soy yo.' },
        darkModeSwitchLabel: 'Aparência',
        lightModeSwitchTitle: 'Usar o tema claro',
        darkModeSwitchTitle: 'Usar o tema escuro',
        sidebarMenuLabel: 'Menu',
        returnToTopLabel: 'Voltar ao topo',
        langMenuLabel: 'Mudar o idioma',
        skipToContentLabel: 'Ir para o conteúdo',
        notFound: { title: 'Página não encontrada', quote: 'Este endereço não existe ou mudou.', linkText: 'Ir para o início', linkLabel: 'Ir para o início' },
      },
    },
  },
});
