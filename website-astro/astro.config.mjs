import { docsHelpRedirects } from './scripts/command-taxonomy.mjs';
import { defineConfig } from 'astro/config';
import sitemap from '@astrojs/sitemap';
import starlight from '@astrojs/starlight';
import starlightOpenAPI, { openAPISidebarGroups } from 'starlight-openapi';
import mermaidBuild from './src/lib/mermaid-build.mjs';
import { sidebar, docsRedirects } from './scripts/docs-navigation.mjs';
import { markdownTwins } from './scripts/markdown-twins.mjs';
import { satteri } from '@astrojs/markdown-satteri';
import { noLiteralAutolinks } from './src/lib/no-literal-autolinks.mjs';
import { readdirSync, readFileSync } from 'node:fs';

// Records from world files the server never loads (website/scripts/
// unloaded_world.py) no longer get pages; their old URLs go to the section
// index so outside links still land somewhere.
const unloadedWorld = JSON.parse(readFileSync('./src/data/unloaded-world.json', 'utf8'));
const unloadedWorldRedirects = Object.fromEntries([
  ...unloadedWorld.rooms.map((vnum) => [`/rooms/${vnum}`, '/zones/']),
  ...unloadedWorld.mobs.map((vnum) => [`/mobs/${vnum}`, '/mobs/']),
  ...unloadedWorld.items.map((vnum) => [`/items/${vnum}`, '/items/']),
  ...unloadedWorld.zones.map((id) => [`/zones/${id}`, '/zones/']),
]);

const redirects = Object.fromEntries(Object.entries({
  ...docsRedirects,
  ...unloadedWorldRedirects,
  ...docsHelpRedirects(),
  '/mudlet': '/docs/play/mudlet/',
  '/connect': '/docs/play/connect-client/',
  '/connect/client-downloads': '/docs/play/connect-client/',
  '/connect/connection-instructions': '/docs/play/connect-client/',
  '/connect/contact-info': '/contact/',
  '/connect/external-links': '/archive/',
  '/changelog': '/',
  '/about/features': '/world/',
  '/about/site-history': '/archive/',
  '/about/archive-index': '/archive/',
  '/credits/wizlist': '/credits/#archived-staff-list',
  '/credits/player-roster': '/archive/',
  '/docs/getting-started/quick-start': '/docs/build/local-server/',
  '/docs/getting-started/installation': '/docs/host/install/',
  '/docs/development': '/docs/project/',
  '/docs/development/architecture': '/docs/project/architecture/',
  '/research': '/docs/project/',
  '/research/port-fidelity': '/docs/project/port-fidelity/',
  '/docs/game': '/world/',
  '/docs/game/commands': '/world/commands/',
  '/docs/game/mechanics': '/world/mechanics/',
  '/docs/game/progression': '/world/progression/',
  '/docs/game/zones': '/world/zones/',
  '/lore': '/world/lore/',
  '/lore/world-creation': '/world/world-creation/',
  '/world/classes/classes': '/world/classes/',
  '/world/lore/world-creation': '/world/world-creation/',
  '/world/races/races': '/world/races/',
  '/world/skills/skills': '/world/skills/',
  '/news': '/blog/',
  '/news/historical-posts': '/blog/historical-posts/',
  '/news/resurrection': '/blog/resurrection/',
  '/news/website-launch': '/blog/resurrection/',
  '/blog/website-launch': '/blog/resurrection/',
  '/community': '/archive/',
  '/community/equipment': '/database/',
  '/community/equipment/equipment-database': '/database/',
  '/community/forums': '/archive/',
  '/community/forums/forum-statistics': '/archive/',
  '/community/forums/topic-705': '/archive/topic-705/',
  '/community/forums/topic-724': '/archive/topic-724/',
  '/community/forums/topic-731': '/archive/topic-731/',
  '/community/forums/topic-737': '/archive/topic-737/',
  '/community/guides': '/docs/reference/commands/',
  '/community/guides/articles': '/docs/reference/commands/',
  '/community/history': '/archive/history/',
  '/community/history/game-logs': '/archive/',
  '/community/history/timeline': '/archive/history/',
  '/community/quotes': '/archive/player-quotes/',
  '/community/quotes/player-photos': '/archive/',
  '/community/quotes/player-quotes': '/archive/player-quotes/',
  '/categories': '/blog/',
  '/categories/game': '/blog/',
  '/tags': '/blog/',
  '/tags/game': '/blog/',
  '/tags/interactive': '/map/',
  '/tags/map': '/map/',
  '/tags/world': '/world/',
  '/pawn-lab.html': '/docs/project/',
  '/status': '/about/project/',
}).map(([from, to]) => [from.replace(/\/$/, '') || '/', to]));

// Front matter the sitemap needs, read straight from the files because the
// integration runs without the content layer.
const frontMatter = (file) => {
  const text = readFileSync(file, 'utf8');
  return text.startsWith('---') ? text.slice(3, text.indexOf('\n---', 3)) : '';
};
const field = (fm, key) => fm.match(new RegExp(`^${key}:\\s*"?([^"\\n]+)"?\\s*$`, 'm'))?.[1];
// A World page that reprints an Archive entry names the entry as canonical.
const nonCanonical = new Set(readdirSync('./src/content/world')
  .filter((name) => name.endsWith('.md') && field(frontMatter(`./src/content/world/${name}`), 'canonicalPath'))
  .map((name) => `/world/${name.replace(/\.md$/, '')}/`));
const blogDates = new Map(readdirSync('./src/content/blog').filter((name) => name.endsWith('.md')).map((name) => {
  const date = field(frontMatter(`./src/content/blog/${name}`), 'date');
  return [`/blog/${name.replace(/\.md$/, '')}/`, date && new Date(date)];
}).filter(([, date]) => date));

// Dark Pawns — Astro migration (replaces the Hugo site in ../website).
export default defineConfig({
  site: 'https://darkpawns.org',
  markdown: {
    // Smart punctuation is off site-wide. Almost every Markdown file here is
    // verbatim text somebody else wrote: 430 help entries copied out of the
    // game, the recovered archive captures, the world handbook pages. Curling
    // an apostrophe that a player typed straight in 2004, or turning their
    // "..." into an ellipsis, edits the record. The three original blog posts
    // lose typographic quotes, which is the cheaper loss.
    //
    // Bare URLs stay plain text for the same reason: see
    // src/lib/no-literal-autolinks.mjs.
    processor: satteri({
      features: { smartPunctuation: false },
      mdastPlugins: [noLiteralAutolinks, mermaidBuild],
    }),
  },
  integrations: [
    starlight({
      title: 'Dark Pawns',
      description: 'The field guide for playing, hosting and building Dark Pawns.',
      disable404Route: true,
      routeMiddleware: './src/docs-route-data.ts',
      sidebar: sidebar(openAPISidebarGroups),
      customCss: ['./src/styles/docs.css'],
      components: {
        Header: './src/components/docs/Header.astro', MobileMenuToggle: './src/components/docs/MobileMenuToggle.astro',
        Head: './src/components/docs/Head.astro',
        EditLink: './src/components/docs/EditLink.astro',
        Footer: './src/components/docs/Footer.astro',
        ThemeProvider: './src/components/docs/Theme.astro',
        ThemeSelect: './src/components/docs/Empty.astro',
        PageTitle: './src/components/docs/PageTitle.astro',
        LastUpdated: './src/components/docs/LastVerified.astro',
      },
      editLink: { baseUrl: 'https://github.com/zax0rz/darkpawns/edit/main/website-astro/' },
      credits: false,
      expressiveCode: { themes: ['github-light'], styleOverrides: { borderRadius: '2px', codeBackground: '#E5DAC1', codeFontFamily: 'JetBrains Mono, monospace' } },
      plugins: [starlightOpenAPI([
        { base: 'docs/reference/api/public', schema: './.generated/api/public.json', sidebar: { label: 'Public API' } },
        { base: 'docs/reference/api/admin', schema: './.generated/api/admin.json', sidebar: { label: 'Admin API' } },
        { base: 'docs/reference/api/observer', schema: './.generated/api/observer.json', sidebar: { label: 'Observer API' } },
      ])],
    }),
    markdownTwins(),
    // Canonical URLs only, one sitemap per section so Search Console reports
    // each on its own, and <lastmod> only where a page carries a real date.
    // scripts/check-sitemap.mjs fails the build if a listed URL redirects,
    // is noindex, or names another page as canonical.
    sitemap({
      filter: (page) => {
        const path = new URL(page).pathname;
        return !page.endsWith('.json') && !page.endsWith('.md') && path !== '/404/'
          && !path.startsWith('/rooms/') // noindex: see SITE-MAP.md, rule 5
          && path !== '/discord/' // the web server sends it straight to the invite
          && !(path.replace(/\/$/, '') in redirects) && !nonCanonical.has(path);
      },
      serialize: (item) => {
        const date = blogDates.get(new URL(item.url).pathname);
        return date ? { ...item, lastmod: date } : item;
      },
      chunks: Object.fromEntries(['mobs', 'items', 'zones', 'docs', 'archive', 'blog'].map((section) => [
        section, (item) => (new URL(item.url).pathname.startsWith(`/${section}/`) ? item : undefined),
      ])),
    }),
  ],
  // Share the generated world/database assets with the Hugo site while the
  // migration is in progress. The parsers continue to have one output tree.
  publicDir: '../website/static',
  redirects,
});
