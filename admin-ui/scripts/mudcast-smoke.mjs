// Browser smoke for the MUDcast card on the real Configuration page. Every
// server call is mocked in the browser, so no game server is needed:
//   node scripts/mudcast-smoke.mjs [screenshot-dir]
// CHROMIUM_PATH picks a browser; ADMIN_EVIDENCE_DIR also sets the screenshot dir.
import { chromium, expect } from '@playwright/test';
import { existsSync } from 'node:fs';
import { mkdir } from 'node:fs/promises';
import { fileURLToPath } from 'node:url';
import { resolve } from 'node:path';
import { createServer } from 'vite';

const out = process.argv[2] || process.env.ADMIN_EVIDENCE_DIR;
if (out) await mkdir(out, { recursive: true });

// Stored with both unavailable choices on: the card must not offer or resend them.
let policy = {
  enabled: true, delay_sec: 30, combat: true, prompt: true, equipment: true, socials: true,
  score: 'standard', say: 'everyone', channels: true,
};
let live = 0;
let pairing = 0;
const writes = [];
const unexpected = [];

const settings = {
  format: 1, revision: 1, sessions: {}, access: {}, meta: {},
  staff_push: { url: '', min_level: 0, min_type: 0, rate_per_minute: 0, token_set: false },
  contact: { to: '', smtp_host: '', smtp_port: 0, smtp_user: '', smtp_password_set: false, turnstile_secret_set: false, effective: false },
};
const listener = { enabled: false, port: 0, scope: 'loopback' };
const fixed = {
  '/health': { status: 'ok' },
  '/admin/session': { role: 'admin', player_name: 'Synthetic' },
  '/admin/settings': settings,
  '/admin/settings/audit': [],
  '/admin/players': [],
  '/admin/network': {
    managed: false, revision: 1, tls_certificate_configured: false,
    http: { port: 1, bind: '127.0.0.1', read_only: true, how_to_change: 'Synthetic.' },
    telnet: listener, telnet_tls: listener, whod: listener,
  },
};

// The terminal page imports a client from ../web, which a partial checkout may
// lack. The card never uses it, so stand in only when the file is not there.
const client = fileURLToPath(new URL('../../web/public/mud-client.js', import.meta.url));
const stubbed = !existsSync(client);
const stubClient = {
  name: 'stub-missing-mud-client',
  enforce: 'pre',
  resolveId: (source) => (source.endsWith('/web/public/mud-client.js') ? '\0mud-client' : null),
  load: (id) => (id === '\0mud-client' ? 'export const createMudClient = () => { throw new Error("stubbed"); };' : null),
};
if (stubbed) console.log('NOTE web/public/mud-client.js is missing: stubbed, so the terminal page is not covered');

const server = await createServer({
  root: fileURLToPath(new URL('..', import.meta.url)),
  plugins: stubbed ? [stubClient] : [],
  server: { host: '127.0.0.1', port: 0 },
  logLevel: 'error',
});
let browser;
try {
  await server.listen();
  const base = `http://127.0.0.1:${server.httpServer.address().port}`;
  browser = await chromium.launch({ executablePath: process.env.CHROMIUM_PATH || undefined });
  const context = await browser.newContext({ viewport: { width: 1440, height: 1000 } });

  // Fetches are answered here; page loads and source modules stay on Vite.
  await context.route('**/*', async (route) => {
    const request = route.request();
    const url = new URL(request.url());
    if (url.origin !== base) return route.abort();
    if (!['fetch', 'xhr', 'eventsource'].includes(request.resourceType())) return route.continue();
    if (url.pathname === '/admin/mudcast') {
      if (request.method() === 'PUT') {
        const body = request.postDataJSON();
        writes.push({ body, header: request.headers()['x-requested-with'] });
        if (live > 0 || pairing > 0) return route.fulfill({ status: 409, json: { error: 'a broadcast is active' } });
        policy = body;
      }
      return route.fulfill({ json: { policy, live, pairing, configured: true } });
    }
    if (request.method() === 'GET' && url.pathname in fixed) return route.fulfill({ json: fixed[url.pathname] });
    unexpected.push(`${request.method()} ${url.pathname}`);
    return route.fulfill({ status: 404, json: { error: 'not mocked' } });
  });

  const page = await context.newPage();
  const errors = [];
  page.on('pageerror', (e) => errors.push(e.message));

  const card = page.getByRole('region', { name: 'MUDcast broadcasting' });
  const speech = card.getByRole('combobox', { name: 'Room speech' });
  const score = card.getByRole('combobox', { name: 'Score' });
  const channels = card.getByRole('switch', { name: 'Public channels' });
  const combat = card.getByRole('switch', { name: 'Combat' });
  const delay = card.getByRole('spinbutton', { name: 'Delay (seconds)' });
  const save = card.getByRole('button', { name: 'Save broadcast settings' });
  const open = async () => { await page.goto(`${base}/admin/staff/settings`); await expect(card.getByRole('button', { name: 'Save broadcast settings' })).toBeVisible(); };
  const shoot = async (name) => { if (out) await card.screenshot({ path: resolve(out, `${name}.png`) }); };
  const fits = async (width) => {
    // Tall, because the app scrolls inside a pane that would clip the screenshot.
    await page.setViewportSize({ width, height: 2000 });
    const spill = await card.evaluate((el) => {
      const box = el.getBoundingClientRect();
      const bad = [...el.querySelectorAll('input, select, button, label, p, legend')].filter((node) => {
        const r = node.getBoundingClientRect();
        return r.width > 0 && (r.left < box.left - 1 || r.right > box.right + 1);
      }).map((node) => node.textContent || node.tagName);
      return { bad, overflow: el.scrollWidth - el.clientWidth };
    });
    expect(spill, `card at ${width}px`).toEqual({ bad: [], overflow: 0 });
    // Nothing overflowing is not enough: a wide control can crush its hint.
    const narrowest = await card.locator('p[id$="-hint"]').evaluateAll((all) => Math.min(...all.map((p) => p.clientWidth)));
    expect(narrowest, `narrowest hint at ${width}px`).toBeGreaterThanOrEqual(140);
  };

  await open();
  // Unavailable choices: shown as such, explained, and not selectable.
  await expect(speech).toHaveValue('mine');
  await expect(speech.locator('option[value="everyone"]')).toBeDisabled();
  await expect(speech).toHaveAccessibleDescription(/Everyone is unavailable/);
  await expect(channels).toBeDisabled();
  await expect(channels).not.toBeChecked();
  await expect(channels).toHaveAccessibleDescription(/^Unavailable/);
  await expect(save).toBeDisabled();
  // Every control has a name and a description.
  // (Radix adds aria-hidden checkboxes beside each switch for form submission.)
  const visibleControls = 'input:not([aria-hidden="true"]), select, [role="switch"]';
  for (const control of await card.locator(visibleControls).all()) {
    await expect(control).toHaveAccessibleName(/\S/);
    await expect(control).toHaveAccessibleDescription(/\S/);
  }

  await expect(delay).toHaveValue('30');
  await shoot('defaults');
  await delay.fill('3601');
  await expect(delay).toHaveAttribute('aria-invalid', 'true');
  await expect(save).toBeDisabled();
  await delay.fill('45');
  await combat.focus();
  await page.keyboard.press('Space');
  await expect(combat).not.toBeChecked();
  await speech.selectOption('off');
  await score.selectOption('full');
  await shoot('desktop-draft');
  await save.focus();
  await page.keyboard.press('Enter');
  await expect(page.getByText('Broadcast settings saved. New broadcasts will use them.')).toBeVisible();
  await expect(save).toBeDisabled();
  expect(writes).toHaveLength(1);
  expect(writes[0].header).toBe('darkpawns-admin');
  expect(writes[0].body).toEqual({
    enabled: true, delay_sec: 45, combat: false, prompt: true, equipment: true, socials: true,
    score: 'full', say: 'off', channels: false,
  });
  await open();
  await expect(delay).toHaveValue('45');
  await expect(speech).toHaveValue('off');

  // A broadcast starts while there is a draft: the save is refused, then locked.
  await speech.selectOption('mine');
  pairing = 1;
  await save.click();
  await expect(card.getByText('Not saved: a broadcast is active')).toBeVisible();
  await expect(card.getByText(/Settings are locked/)).toBeVisible();
  await expect(save).toBeDisabled();
  await expect(speech).toBeDisabled();
  await card.getByRole('button', { name: 'Discard broadcast edits' }).click();
  await expect(speech).toHaveValue('off');

  // Loading during a live broadcast: everything is read only.
  pairing = 0;
  live = 1;
  await open();
  await expect(card.getByText('1 live · 0 pairing')).toBeVisible();
  await expect(card.getByText(/Settings are locked/)).toBeVisible();
  const controls = await card.locator(visibleControls).all();
  expect(controls).toHaveLength(9);
  for (const control of controls) await expect(control).toBeDisabled();
  await expect(save).toBeDisabled();
  await shoot('desktop-locked');
  expect(writes).toHaveLength(2);

  for (const width of [1440, 768, 390, 320]) {
    await fits(width);
    await shoot(`locked-${width}`);
  }

  expect(errors).toEqual([]);
  expect(unexpected).toEqual([]);
  console.log('PASS MUDcast card: unavailable choices, names, keyboard save, refused save, live lock, 320-1440px');
} finally {
  await browser?.close();
  await server.close();
}
