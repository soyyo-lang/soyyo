import { readFileSync } from 'node:fs';
import { defineConfig, type DefaultTheme } from 'vitepress';

const json = (p: string) => JSON.parse(readFileSync(new URL(p, import.meta.url), 'utf8'));
const menu = json('./menu.json'); // gerado por pages.mjs, com os títulos das páginas
const grammar = json('../../editors/vscode/syntaxes/soyyo.tmLanguage.json');

const repo = 'https://github.com/soyyo-lang/soyyo';
const base = process.env.SITE_BASE ?? '/soyyo/';

function sidebar(lang: 'en' | 'pt-BR', start: string, groups: Record<string, string[]>): DefaultTheme.SidebarItem[] {
  const dir = lang === 'en' ? '/' : `/${lang}/`;
  const item = (slug: string) => {
    if (slug === 'start') return { text: start, link: dir + 'start' };
    return { text: menu[lang][slug], link: dir + (['editors', 'examples'].includes(slug) ? slug : 'guide/' + slug) };
  };
  return Object.entries(groups).map(([text, slugs]) => ({ text, items: slugs.map(item) }));
}

const groups = [
  ['start', 'language', 'structure', 'steps', 'examples'],
  ['assertions', 'values', 'reuse', 'data-driven', 'options', 'parallelism', 'performance'],
  ['databases', 'mongodb', 'kafka', 'rabbitmq', 'plugins'],
  ['running', 'messages', 'editors', 'good-practices'],
];
const named = (names: string[]) => Object.fromEntries(names.map((n, i) => [n, groups[i]]));

export default defineConfig({
  base,
  title: 'Soyyo',
  cleanUrls: true,
  head: [
    ['link', { rel: 'icon', type: 'image/svg+xml', href: base + 'icon.svg' }],
    ['meta', { property: 'og:image', content: 'https://soyyo-lang.github.io/soyyo/icon.png' }],
    ['meta', { name: 'theme-color', content: '#17332A' }],
  ],
  markdown: { languages: [{ ...grammar, name: 'soyyo' }] },
  sitemap: { hostname: 'https://soyyo-lang.github.io' + base },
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
          { text: 'Get started', link: '/start' },
          { text: 'Guide', link: '/guide/language', activeMatch: '/guide/' },
          { text: 'Examples', link: '/examples' },
          { text: 'Releases', link: repo + '/releases' },
        ],
        sidebar: sidebar('en', 'Get started', named(['Start here', 'Writing tests', 'Services', 'Day to day'])),
      },
    },
    'pt-BR': {
      label: 'Português',
      lang: 'pt-BR',
      link: '/pt-BR/',
      description: 'Testes de integração fáceis de ler, em um único binário.',
      themeConfig: {
        nav: [
          { text: 'Começar', link: '/pt-BR/start' },
          { text: 'Guia', link: '/pt-BR/guide/language', activeMatch: '/pt-BR/guide/' },
          { text: 'Exemplos', link: '/pt-BR/examples' },
          { text: 'Versões', link: repo + '/releases' },
        ],
        sidebar: sidebar('pt-BR', 'Começar', named(['Comece aqui', 'Escrever testes', 'Serviços', 'No dia a dia'])),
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
