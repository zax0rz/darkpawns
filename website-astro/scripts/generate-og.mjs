// Render the social card (website/static/og-image.png) from the lockup in
// DESIGN.md, so the image every shared link shows cannot drift from the mark.
// Run it after changing the mark, the lockup or the palette:
//
//   node website-astro/scripts/generate-og.mjs
//
// It loads the three brand fonts from Google Fonts. Offline, point
// OG_FONTS_DIR at a folder holding dm-serif-display-latin-400-normal.woff2,
// source-serif-4-latin-400-normal.woff2 and jetbrains-mono-latin-400-normal.woff2
// (the @fontsource file names). CHROMIUM_PATH works as it does for Mermaid.
import { readFileSync, existsSync } from 'node:fs';
import { join } from 'node:path';
import { chromium } from 'playwright';

const web = new URL('..', import.meta.url).pathname;
const out = join(web, '../website/static/og-image.png');

// The palette, read from the one source so the card follows any token change.
const css = readFileSync(join(web, 'src/styles/global.css'), 'utf8');
const token = (name) => css.match(new RegExp(`--${name}:\\s*(#[0-9A-Fa-f]{6})`))[1];
const paper = token('paper');
const ink = token('ink');
const inkMuted = token('ink-muted');
const accent = token('accent');

const fontsDir = process.env.OG_FONTS_DIR;
const face = (family, file) => `@font-face { font-family: '${family}'; src: url(data:font/woff2;base64,${readFileSync(join(fontsDir, file)).toString('base64')}) format('woff2'); }`;
const fonts = fontsDir
  ? `<style>${face('DM Serif Display', 'dm-serif-display-latin-400-normal.woff2')}
${face('Source Serif 4', 'source-serif-4-latin-400-normal.woff2')}
${face('JetBrains Mono', 'jetbrains-mono-latin-400-normal.woff2')}</style>`
  : '<link rel="stylesheet" href="https://fonts.googleapis.com/css2?family=DM+Serif+Display&family=Source+Serif+4:opsz@8..60&family=JetBrains+Mono&display=block">';

// The pawn: DESIGN.md, Identity. Five shapes on a 24 8 52 88 viewBox.
const pawn = `<svg viewBox="24 8 52 88" aria-hidden="true"><circle cx="50" cy="23" r="12"/><rect x="37" y="38" width="26" height="5"/><polygon points="43,46 57,46 62,75 38,75"/><rect x="31" y="77" width="38" height="6"/><rect x="26" y="85" width="48" height="7"/></svg>`;

const html = `<!doctype html><html><head><meta charset="utf-8">${fonts}<style>
  * { box-sizing: border-box; margin: 0; }
  body { width: 1200px; height: 630px; background: ${paper}; color: ${ink}; }
  .frame { position: absolute; inset: 40px; border: 2px solid ${ink}; display: flex; flex-direction: column; justify-content: center; padding: 0 96px; gap: 44px; }
  .lockup { display: flex; align-items: center; gap: 28px; }
  .lockup svg { height: 236px; width: auto; fill: ${ink}; flex: none; }
  .name { font-family: 'DM Serif Display', Georgia, serif; font-size: 144px; line-height: 0.82; letter-spacing: 0.01em; text-transform: uppercase; text-align: left; }
  .name span { display: block; }
  .name .pawns { color: ${accent}; }
  .foot { display: flex; justify-content: space-between; align-items: baseline; border-top: 1px solid ${ink}; padding-top: 22px; }
  .lede { font-family: 'Source Serif 4', Georgia, serif; font-size: 32px; color: ${inkMuted}; white-space: nowrap; }
  .host { font-family: 'JetBrains Mono', monospace; font-size: 24px; letter-spacing: 0.08em; }
</style></head><body><div class="frame">
  <div class="lockup">${pawn}<div class="name"><span>Dark</span><span class="pawns">Pawns</span></div></div>
  <div class="foot"><p class="lede">A multiplayer text RPG, first opened in 1994.</p><p class="host">darkpawns.org</p></div>
</div></body></html>`;

const executablePath = process.env.CHROMIUM_PATH && existsSync(process.env.CHROMIUM_PATH) ? process.env.CHROMIUM_PATH : undefined;
const browser = await chromium.launch({ executablePath });
try {
  const page = await browser.newPage({ viewport: { width: 1200, height: 630 } });
  await page.setContent(html, { waitUntil: 'networkidle' });
  await page.evaluate(() => document.fonts.ready);
  const missing = await page.evaluate(() => ['DM Serif Display', 'Source Serif 4', 'JetBrains Mono'].filter((f) => !document.fonts.check(`40px "${f}"`)));
  if (missing.length) throw new Error(`fonts did not load: ${missing.join(', ')}`);
  await page.screenshot({ path: out, type: 'png' });
  console.log('wrote website/static/og-image.png');
} finally {
  await browser.close();
}
