// Browser smoke for the MUDcast card on the real Configuration page, and for
// the Notifications page it hands the Discord destination to. Every server
// call is mocked in the browser, so no game server is needed:
//   node scripts/mudcast-smoke.mjs [screenshot-dir]
// CHROMIUM_PATH picks a browser; ADMIN_EVIDENCE_DIR also sets the screenshot dir.
import { chromium, expect } from '@playwright/test';
import { existsSync } from 'node:fs';
import { mkdir } from 'node:fs/promises';
import { fileURLToPath } from 'node:url';
import { resolve } from 'node:path';
import { createServer } from 'vite';
import { REPLACEMENT_WEBHOOK, SYNTHETIC_WEBHOOK, notificationsFixture } from './notifications-fixture.mjs';

const out = process.argv[2] || process.env.ADMIN_EVIDENCE_DIR;
if (out) await mkdir(out, { recursive: true });

// Stored with both unavailable choices on: the card must not offer or resend them.
// Inventory and the everyday categories are stored off, the server's
// first-run settings for them.
let policy = {
  enabled: true, delay_sec: 30, combat: true, prompt: true, equipment: true, socials: true,
  score: 'standard', say: 'everyone', channels: true, inventory: false,
  consume: false, movement: false, trade: false, autoloot: false,
};
let live = 0;
let pairing = 0;
const writes = [];
const unexpected = [];
// Anything the page asked of another origin. It is aborted, and there must be none.
const offOrigin = [];
// Discord alerts destination as the existing notifications read reports it.
// null stands for a server that cannot read it.
const destination = (ready, enabled, announce = false) => ({
  config: { revision: 1, gossip: false, gossip_notice: true, heartbeat: false, pushover: { enabled: false, events: [] }, discord: { enabled, events: [] }, announce_stream_live: announce },
  status: { discord: { queued: 0, source: ready ? 'admin' : 'none', ready, last_success: null, last_failure: null, last_error: '', dropped: 0 } },
});
// The notification routing keeps what is saved and refuses what the server
// refuses (notifications-fixture.mjs), so its state can change between what a
// page displayed and what it saved, the way another administrator's save does.
const routing = notificationsFixture();
routing.load(destination(false, false));
// Every settings save the console sent, the refused ones too.
const notifyWrites = [];
const notifyHeaders = [];
// The injected refusal below is answered before its request reaches the routing.
let failNextNotifyPut = false;
let injectedRefusals = 0;
// Reads of the routing can be refused as a restarting server refuses them
// (503), after a number of reads have passed: -1 arms nothing.
let failReadsAfter = -1;
let refusedReads = 0;
// Reads of the routing can be parked, so a page keeps showing what it loaded
// while the saved state changes under it (the Notifications page reads again
// every five seconds).
let parked = null;
const holdReads = () => (parked = []);
const releaseReads = async (reads) => {
  if (parked === reads) parked = null;
  for (const read of reads) await read.fulfill({ json: routing.view() });
};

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
    if (url.origin !== base) { offOrigin.push(`${request.method()} ${url.origin}${url.pathname}`); return route.abort(); }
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
    if (url.pathname.startsWith('/admin/notifications')) {
      const method = request.method();
      const body = request.postData() ? request.postDataJSON() : undefined;
      if (method === 'GET' && parked) { parked.push(route); return; }
      if (method === 'GET' && failReadsAfter === 0) {
        failReadsAfter = -1;
        refusedReads++;
        return route.fulfill({ status: 503, json: { title: 'Service Unavailable', status: 503, detail: 'Notifications unavailable on this server' } });
      }
      if (method === 'GET' && failReadsAfter > 0) failReadsAfter--;
      if (method !== 'GET') notifyHeaders.push(request.headers()['x-requested-with']);
      if (method === 'PUT' && url.pathname === '/admin/notifications') {
        notifyWrites.push(body);
        if (failNextNotifyPut) {
          failNextNotifyPut = false;
          injectedRefusals++;
          return route.fulfill({ status: 422, json: { error: 'stream announcements need the Discord alerts destination enabled with ready credentials' } });
        }
      }
      const answer = routing.handle(method, url.pathname, body);
      return route.fulfill({ status: answer.status, json: answer.json });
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
  const inventory = card.getByRole('switch', { name: 'Inventory' });
  const announce = card.getByRole('switch', { name: 'Announce new streams' });
  const everyday = {
    consume: card.getByRole('switch', { name: 'Eating and drinking' }),
    movement: card.getByRole('switch', { name: 'Failed moves and doors' }),
    trade: card.getByRole('switch', { name: 'Shopping' }),
    autoloot: card.getByRole('switch', { name: 'Auto-loot' }),
  };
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
  // Inventory shows what the server stored (off to begin with), says the
  // player has to opt in too, and is a control like the others.
  await expect(inventory).not.toBeChecked();
  await expect(inventory).toHaveAccessibleDescription(/Off unless the player also turns it on/);
  // The everyday rows are off to begin with too, say the player has to opt
  // in, and state what each one never sends.
  await expect(everyday.consume).not.toBeChecked();
  await expect(everyday.consume).toHaveAccessibleDescription(/Never what it held or what it did\. Off unless the player also turns it on/);
  await expect(everyday.movement).not.toBeChecked();
  await expect(everyday.movement).toHaveAccessibleDescription(/Never a door’s name\. Off unless the player also turns it on/);
  await expect(everyday.trade).not.toBeChecked();
  await expect(everyday.trade).toHaveAccessibleDescription(/Never prices, the purse or the shopkeeper’s words\. Off unless the player also turns it on/);
  await expect(everyday.autoloot).not.toBeChecked();
  await expect(everyday.autoloot).toHaveAccessibleDescription(/Never coins or whose corpse\. Off unless the player also turns it on/);
  // Stream announcements: operator consent for one line per stream. Off to
  // begin with, held until the Discord destination is set up, and on only
  // when the saved config says so.
  for (const [state, text, expected] of [
    [destination(false, false), 'Discord alerts destination: setup needed.', { checked: false, disabled: true, description: /Set up the Discord alerts destination first/ }],
    [destination(true, false), 'Discord alerts destination: set up, but paused.', { checked: false, disabled: true, description: /Enable the Discord alerts destination in Notifications first/ }],
    [destination(true, true), 'Discord alerts destination: set up and enabled for character events.', { checked: false, disabled: false, description: /The broadcaster also has to opt in/ }],
    [destination(true, true, true), 'Discord alerts destination: set up and enabled for character events.', { checked: true, disabled: false, description: /The broadcaster also has to opt in/ }],
    [null, 'Discord destination status unavailable: Notifications unavailable on this server', { checked: false, disabled: true, description: /^Discord destination status unavailable/ }],
  ]) {
    routing.load(state);
    await open();
    await expect(card.getByText(text)).toBeVisible();
    await expect(card.getByRole('link', { name: 'Discord setup in Notifications' })).toHaveAttribute('href', '/admin/staff/notifications');
    if (expected.disabled) await expect(announce).toBeDisabled();
    else await expect(announce).toBeEnabled();
    await expect(announce).toBeChecked({ checked: expected.checked });
    await expect(announce).toHaveAccessibleDescription(expected.description);
  }
  routing.load(destination(true, true));
  await open();
  // The consent says what withdraws it, now that a replaced webhook does.
  await expect(announce).toHaveAccessibleDescription(/publicly watchable\. Pausing that destination, or replacing or removing its webhook, turns this off\. The broadcaster also has to opt in\.$/);
  // Turning announcements on saves the latest config with the destination
  // enabled, and leaves the broadcast draft untouched. A save the server
  // refuses keeps the switch off and says why, in the server's words. (That
  // refusal is injected here. The card reads again before it saves, so a
  // refusal reached by changing the state is raced below, after the lock.)
  await expect(announce).toBeEnabled();
  await expect(announce).not.toBeChecked();
  await announce.focus();
  await page.keyboard.press('Space');
  await expect(announce).toBeChecked();
  expect(notifyWrites).toHaveLength(1);
  expect(notifyWrites[0]).toEqual({
    revision: 1, gossip: false, gossip_notice: true, heartbeat: false,
    pushover: { enabled: false, events: [] }, discord: { enabled: true, events: [] }, announce_stream_live: true,
  });
  await expect(save).toBeDisabled();
  await announce.focus();
  await page.keyboard.press('Space');
  await expect(announce).not.toBeChecked();
  expect(notifyWrites).toHaveLength(2);
  expect(notifyWrites[1]).toEqual({
    revision: 2, gossip: false, gossip_notice: true, heartbeat: false,
    pushover: { enabled: false, events: [] }, discord: { enabled: true, events: [] }, announce_stream_live: false,
  });
  failNextNotifyPut = true;
  await announce.focus();
  await page.keyboard.press('Space');
  await expect(card.getByText(/stream announcements need the Discord alerts destination/)).toBeVisible();
  await expect(announce).not.toBeChecked();
  // A refusal makes the card read the routing again (below). Here nothing
  // changed, so it shows what it showed, and the switch is not left waiting.
  await expect(card.getByText('Discord alerts destination: set up and enabled for character events.')).toBeVisible();
  await expect(announce).toBeEnabled();
  await announce.focus();
  await page.keyboard.press('Space');
  await expect(announce).toBeChecked();
  expect(notifyWrites).toHaveLength(4);
  expect(notifyWrites[3]).toEqual({
    revision: 3, gossip: false, gossip_notice: true, heartbeat: false,
    pushover: { enabled: false, events: [] }, discord: { enabled: true, events: [] }, announce_stream_live: true,
  });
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
  await inventory.focus();
  await page.keyboard.press('Space');
  await expect(inventory).toBeChecked();
  // Two of the everyday rows go on by keyboard and two stay off, so the
  // saved body has to carry both states exactly.
  await everyday.trade.focus();
  await page.keyboard.press('Space');
  await expect(everyday.trade).toBeChecked();
  await everyday.autoloot.focus();
  await page.keyboard.press('Space');
  await expect(everyday.autoloot).toBeChecked();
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
    score: 'full', say: 'off', channels: false, inventory: true,
    consume: false, movement: false, trade: true, autoloot: true,
  });
  await open();
  await expect(delay).toHaveValue('45');
  await expect(speech).toHaveValue('off');
  await expect(inventory).toBeChecked();
  await expect(everyday.trade).toBeChecked();
  await expect(everyday.autoloot).toBeChecked();
  await expect(everyday.consume).not.toBeChecked();
  await expect(everyday.movement).not.toBeChecked();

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
  expect(controls).toHaveLength(15);
  for (const control of controls) await expect(control).toBeDisabled();
  await expect(save).toBeDisabled();
  await shoot('desktop-locked');
  expect(writes).toHaveLength(2);

  for (const width of [1440, 768, 390, 320]) {
    await fits(width);
    await shoot(`locked-${width}`);
  }

  // ---- Consent stays where it was put (review N-1, N-7) ----
  // The card is unlocked again. The destination is enabled with ready
  // credentials, and the switch is on from the last save above.
  live = 0;
  pairing = 0;
  await page.setViewportSize({ width: 1440, height: 1000 });
  // A confirm is answered yes, and every one asked is accounted for at the end.
  const dialogs = [];
  page.on('dialog', (dialog) => { dialogs.push(dialog.type() === 'beforeunload' ? 'beforeunload' : dialog.message()); return dialog.accept(); });
  // The server kept exactly what the console saved, one revision on.
  const savedWhole = async (expected) => {
    expect(notifyWrites.at(-1), 'the console saved something other than the whole configuration with that one change').toEqual(expected);
    expect(routing.view().config, 'the server kept something other than what the console saved').toEqual({ ...expected, revision: expected.revision + 1 });
  };
  // The card's switch saves at once: one PUT carrying the latest
  // configuration with only the consent changed.
  const consent = async (on) => {
    const count = notifyWrites.length;
    const expected = { ...structuredClone(routing.view().config), announce_stream_live: on };
    await expect(announce).toBeEnabled();
    await announce.click();
    await expect(announce).toBeChecked({ checked: on });
    expect(notifyWrites, 'the switch did not save once').toHaveLength(count + 1);
    await savedWhole(expected);
  };

  await open();
  await expect(announce).toBeChecked();
  // Withdrawal: the consent and nothing else in the save, and it stays off.
  await consent(false);
  await open();
  await expect(announce).not.toBeChecked();
  await expect(announce).toBeEnabled();

  // The Notifications page the card hands the Discord destination to.
  const block = (name) => page.locator('[data-slot="card"]').filter({ has: page.getByRole('heading', { name, exact: true }) });
  const discord = block('Discord alerts');
  const enableDiscord = discord.getByRole('switch', { name: 'Enable Discord alerts' });
  const delivery = discord.getByText(/^(Delivering|Ready, paused|Setup needed)$/);
  const saveBar = page.getByText(/^(All settings saved|Unsaved: .+|Unsaved credentials: .+)$/);
  const saveSettings = page.getByRole('button', { name: 'Save settings', exact: true });
  const gossipNotice = page.getByRole('switch', { name: 'Show the automatic gossip notice in the MOTD' });

  // N-1. The card loaded with the destination enabled, so the switch is
  // offered. Another administrator pauses the destination before it is
  // touched. The server cannot tell a destination the console re-enabled
  // from one an operator enabled on purpose, so what stands between a paused
  // destination and a re-enabled one is the card's own read before it saves:
  // no PUT, and the sentence says what to do. (The card does not poll, so
  // nothing refreshes its view first.)
  routing.elsewhere.pauseDiscord();
  const before = notifyWrites.length;
  await announce.click();
  // Settled either way: nothing saved and the sentence shown, or the save
  // that was made printed here.
  await expect(async () => {
    expect(notifyWrites, 'N-1: the card saved a consent while the destination was paused elsewhere').toHaveLength(before);
    await expect(card.getByRole('alert')).toHaveText(/^Stream announcement not saved: Enable the Discord alerts destination in Notifications first\.$/, { timeout: 500 });
  }).toPass({ timeout: 5000 });
  await expect(announce).not.toBeChecked();
  expect(routing.view().config, 'N-1: the paused destination did not stay paused').toMatchObject({ discord: { enabled: false }, announce_stream_live: false });
  // R-1. The view the guard just read is the one the card keeps. Without a
  // reload, its text and its switch say the destination is paused: the state
  // that made the guard refuse, and the withdrawal that came with it.
  await expect(card.getByText('Discord alerts destination: set up, but paused.')).toBeVisible();
  await expect(announce).toBeDisabled();
  await expect(announce).toHaveAccessibleDescription(/Enable the Discord alerts destination in Notifications first/);
  await shoot('refused-while-paused-elsewhere');
  // The Notifications page the sentence points at shares that cache. Its
  // reads are parked, so what it shows first can only be what the guard
  // read: paused with the consent off, not the enabled destination the card
  // showed before the click.
  const guardPolls = holdReads();
  await card.getByRole('link', { name: 'Discord setup in Notifications' }).click();
  await expect(delivery).toHaveText('Ready, paused');
  await expect(enableDiscord).not.toBeChecked();
  await expect(enableDiscord).toBeEnabled();
  await expect(saveBar).toHaveText(/^All settings saved$/);
  await releaseReads(guardPolls);
  expect(notifyWrites, 'opening Notifications from the refused card saved something').toHaveLength(before);
  // A reload shows what is saved, and holds the switch.
  await open();
  await expect(card.getByText('Discord alerts destination: set up, but paused.')).toBeVisible();
  await expect(announce).toBeDisabled();
  await expect(announce).not.toBeChecked();

  // The same pause landing after the card's read and before its save. The
  // revision is what the server refuses the stale save by: the destination
  // the console asked for is not what stayed saved.
  routing.elsewhere.enableDiscord();
  await open();
  await expect(announce).toBeEnabled();
  routing.onNextWrite(() => routing.elsewhere.pauseDiscord());
  await announce.click();
  await expect(card.getByRole('alert')).toHaveText(/^Stream announcement not saved: settings changed; reload before saving$/);
  await expect(announce).not.toBeChecked();
  expect(notifyWrites, 'the refused save was sent more than once, or not at all').toHaveLength(before + 1);
  expect(notifyWrites.at(-1), 'the stale save did not carry what the card had read').toMatchObject({ discord: { enabled: true }, announce_stream_live: true });
  expect(routing.view().config, 'the refused stale save changed what was saved').toMatchObject({ discord: { enabled: false }, announce_stream_live: false });
  // R-1. A refusal is itself the sign that the card's view is out of date.
  // It reads the routing again before it shows the sentence, so the text
  // beside the sentence is the pause the server kept, without a reload.
  await expect(card.getByText('Discord alerts destination: set up, but paused.')).toBeVisible();
  await expect(announce).toBeDisabled();
  await open();
  await expect(card.getByText('Discord alerts destination: set up, but paused.')).toBeVisible();

  // R-1. What that refresh leaves alone. A broadcast draft is open on this
  // card when the destination is paused elsewhere, and the refused switch
  // makes the card read the routing again. The draft is exactly as it was,
  // none of it was sent, and the saved policy did not move: only the
  // routing was read again, and nothing was written.
  routing.elsewhere.enableDiscord();
  await open();
  await expect(announce).toBeEnabled();
  await combat.focus();
  await page.keyboard.press('Space');
  await expect(combat).toBeChecked();
  await expect(card.getByText('Unsaved broadcast settings')).toBeVisible();
  const mudcastWrites = writes.length;
  const policyBefore = structuredClone(policy);
  routing.elsewhere.pauseDiscord();
  const routingWrites = notifyWrites.length;
  await announce.click();
  await expect(card.getByRole('alert')).toHaveText(/^Stream announcement not saved: Enable the Discord alerts destination in Notifications first\.$/);
  await expect(card.getByText('Discord alerts destination: set up, but paused.')).toBeVisible();
  await expect(announce).toBeDisabled();
  await expect(combat).toBeChecked();
  await expect(card.getByText('Unsaved broadcast settings')).toBeVisible();
  expect(writes, 'the refresh saved the broadcast draft').toHaveLength(mudcastWrites);
  expect(notifyWrites, 'the refused switch saved the routing').toHaveLength(routingWrites);
  expect(policy).toEqual(policyBefore);
  await card.getByRole('button', { name: 'Discard broadcast edits' }).click();
  await expect(combat).not.toBeChecked();
  await expect(save).toBeDisabled();

  // R-1. The correction does not hang on a second request. The read the
  // guard made is the truth the card keeps; the read a refusal asks for
  // afterwards is refused here, as a restarting server refuses it, and the
  // card still says the destination is paused. The next full read works.
  routing.elsewhere.enableDiscord();
  await open();
  await expect(announce).toBeEnabled();
  routing.elsewhere.pauseDiscord();
  const beforeRefusedRead = refusedReads;
  failReadsAfter = 1;
  await announce.click();
  await expect(card.getByRole('alert')).toHaveText(/^Stream announcement not saved: Enable the Discord alerts destination in Notifications first\.$/);
  await expect(card.getByText('Discord alerts destination: set up, but paused.')).toBeVisible();
  await expect(announce).toBeDisabled();
  await expect(announce).not.toBeChecked();
  expect(refusedReads, 'the read after the refusal was not refused, so this segment proved nothing').toBe(beforeRefusedRead + 1);
  await open();
  await expect(card.getByText('Discord alerts destination: set up, but paused.')).toBeVisible();
  await expect(announce).toBeDisabled();

  // Consent on, then the destination paused elsewhere, which withdraws the
  // consent with it. This card still shows the switch on from its own last
  // save. Turning it off must leave the pause alone.
  routing.elsewhere.enableDiscord();
  await open();
  await consent(true);
  routing.elsewhere.pauseDiscord();
  await consent(false);
  await expect(card.getByText('Discord alerts destination: set up, but paused.')).toBeVisible();
  await expect(announce).toBeDisabled();

  // N-7. The Notifications page owns the destination, and its draft carries
  // the consent. Every path there that touches the Discord destination is
  // checked for what it saves.
  // The page scrolls inside its pane: a capture starts from the top, where the
  // save bar and the Discord block are.
  const shootNotifications = async (name) => {
    if (!out) return;
    await page.locator('main').evaluate((main) => { main.scrollTop = 0; });
    await page.screenshot({ path: resolve(out, `${name}.png`) });
  };
  const openNotifications = async () => {
    await page.goto(`${base}/admin/staff/notifications`);
    await expect(enableDiscord).toBeVisible();
    await expect(saveBar).toHaveText(/^All settings saved$/);
  };
  // A draft saved from this page: one PUT, the whole configuration with only
  // the draft's change in it.
  const saveDraft = async (unsaved, change, edit) => {
    const count = notifyWrites.length;
    const expected = { ...structuredClone(routing.view().config), ...structuredClone(change) };
    await edit();
    // The bar names what the save will change, so the draft is read before it is sent.
    await expect(saveBar, `the draft is not the one change expected (${unsaved})`).toHaveText(unsaved);
    await saveSettings.click();
    await expect(saveBar, 'the draft did not save: the server refused it, or it is still saving').toHaveText(/^All settings saved$/);
    await expect(saveSettings).toBeDisabled();
    expect(notifyWrites, 'the draft was not saved in one request').toHaveLength(count + 1);
    await savedWhole(expected);
  };

  await openNotifications();
  await expect(enableDiscord).not.toBeChecked();
  await expect(delivery).toHaveText('Ready, paused');
  // Enabling the destination here is not consent to stream announcements.
  await saveDraft(/^Unsaved: Discord alerts$/, { discord: { enabled: true, events: [] } }, () => enableDiscord.click());
  await expect(delivery).toHaveText('Delivering');
  await open();
  await consent(true);
  // An unrelated save carries the consent as it was saved.
  await openNotifications();
  await saveDraft(/^Unsaved: Gossip mirror$/, { gossip_notice: false }, () => gossipNotice.click());
  // Pausing the destination withdraws the consent in the same save: the
  // server refuses the one without the other.
  await saveDraft(/^Unsaved: Discord alerts, Discord stream announcements$/,
    { discord: { enabled: false, events: [] }, announce_stream_live: false }, () => enableDiscord.click());
  await expect(delivery).toHaveText('Ready, paused');
  await shootNotifications('notifications-paused-with-consent-withdrawn');
  // Enabling it again does not bring the consent back.
  await saveDraft(/^Unsaved: Discord alerts$/, { discord: { enabled: true, events: [] } }, () => enableDiscord.click());
  await expect(delivery).toHaveText('Delivering');
  await open();
  await expect(announce).toBeEnabled();
  await expect(announce).not.toBeChecked();

  // Removing the credentials turns the destination off, and the consent off
  // with it. One request, carrying the revision and nothing else.
  await consent(true);
  await openNotifications();
  await expect(discord.getByText(/^Configured$/)).toBeVisible();
  const removedAt = routing.view().config.revision;
  const beforeRemoval = notifyWrites.length;
  await discord.getByRole('button', { name: 'Remove credentials', exact: true }).click();
  const confirmation = page.getByRole('alertdialog');
  await expect(confirmation.getByText(/stream announcements are turned off/)).toBeVisible();
  await confirmation.getByRole('button', { name: 'Remove credentials', exact: true }).click();
  await expect(discord.getByText(/^Not configured$/)).toBeVisible();
  await expect(delivery).toHaveText('Setup needed');
  await expect(enableDiscord).toBeDisabled();
  await expect(enableDiscord).not.toBeChecked();
  await expect(saveBar, 'removing the credentials left the consent, or the destination, in the draft').toHaveText(/^All settings saved$/);
  expect(notifyWrites, 'removing the credentials also saved the settings').toHaveLength(beforeRemoval);
  expect(routing.writes.at(-1)).toEqual({ method: 'DELETE', path: '/admin/notifications/discord/credentials', status: 200, keys: ['revision'], revision: removedAt });
  expect(routing.view().config).toMatchObject({ discord: { enabled: false }, announce_stream_live: false });
  expect(routing.view().status.discord).toMatchObject({ ready: false, source: 'none' });
  // Both stay withdrawn after a reload, on either page.
  await openNotifications();
  await expect(delivery).toHaveText('Setup needed');
  await expect(discord.getByText(/^Not configured$/)).toBeVisible();
  await open();
  await expect(card.getByText('Discord alerts destination: setup needed.')).toBeVisible();
  await expect(announce).toBeDisabled();
  await expect(announce).not.toBeChecked();

  // New credentials make the destination ready again, and restore neither its
  // enabling nor the consent.
  await openNotifications();
  const beforeCredentials = notifyWrites.length;
  const savedAt = routing.view().config.revision;
  await discord.getByLabel('Channel webhook URL', { exact: true }).fill(SYNTHETIC_WEBHOOK);
  await discord.getByRole('button', { name: 'Save credentials', exact: true }).click();
  await expect(discord.getByText(/^Configured$/)).toBeVisible();
  await expect(delivery).toHaveText('Ready, paused');
  await expect(enableDiscord).toBeEnabled();
  await expect(enableDiscord).not.toBeChecked();
  await expect(saveBar, 'new credentials changed the draft').toHaveText(/^All settings saved$/);
  expect(notifyWrites, 'saving credentials also saved the settings').toHaveLength(beforeCredentials);
  expect(routing.writes.at(-1)).toEqual({ method: 'PUT', path: '/admin/notifications/discord/credentials', status: 200, keys: ['revision', 'url'], revision: savedAt });
  expect(routing.view().config).toMatchObject({ discord: { enabled: false }, announce_stream_live: false });
  expect(routing.view().status.discord).toMatchObject({ ready: true, source: 'admin' });
  // The value was for its request alone: no read returns it, and neither the
  // page nor the fixture keeps it.
  await expect(discord.getByLabel('Channel webhook URL', { exact: true })).toHaveCount(0);
  expect(await page.content()).not.toContain(SYNTHETIC_WEBHOOK);
  expect(await page.locator('input').evaluateAll((inputs) => inputs.map((input) => input.value))).not.toContain(SYNTHETIC_WEBHOOK);
  expect(JSON.stringify([routing.view(), routing.writes, routing.changes])).not.toContain(SYNTHETIC_WEBHOOK);
  await saveDraft(/^Unsaved: Discord alerts$/, { discord: { enabled: true, events: [] } }, () => enableDiscord.click());

  // Another administrator removes the credentials while this page is open,
  // which withdraws the consent. Until the page reads again it shows the
  // state it loaded, and an operator changes something unrelated and saves
  // that draft: destination on and consent on, from before the removal.
  await open();
  await consent(true);
  await openNotifications();
  await expect(delivery).toHaveText('Delivering');
  const shown = structuredClone(routing.view().config);
  const draft = { ...shown, gossip_notice: !shown.gossip_notice };
  const polls = holdReads();
  routing.elsewhere.removeDiscordCredentials();
  const beforeStale = notifyWrites.length;
  await gossipNotice.click();
  await expect(saveBar).toHaveText(/^Unsaved: Gossip mirror$/);
  await saveSettings.click();
  // The server refuses it by its revision, so the withdrawal stays withdrawn.
  await expect(page.getByRole('alert').filter({ hasText: /^settings changed; reload before saving$/ })).toBeVisible();
  expect(notifyWrites, 'a stale draft was saved more than once, or not at all').toHaveLength(beforeStale + 1);
  expect(notifyWrites.at(-1), 'the draft was not saved as it was shown').toEqual(draft);
  expect(routing.view().config, 'a stale draft brought back the destination or the consent').toMatchObject({ discord: { enabled: false }, announce_stream_live: false });
  expect(routing.view().status.discord.ready, 'a stale draft brought back the credentials').toBe(false);
  // One revision on from the removal, and no further: the refused save changed nothing.
  expect(routing.view().config.revision, 'the refused stale save moved the revision').toBe(shown.revision + 1);
  await shootNotifications('notifications-stale-draft-refused');
  // Only now does the page read again, and it offers to load what is saved.
  await releaseReads(polls);
  await expect(page.getByText('Another administrator changed these settings. Reload before saving, or your save is refused.')).toBeVisible({ timeout: 15000 });
  await page.getByRole('button', { name: 'Reload settings', exact: true }).click();
  await expect(delivery).toHaveText('Setup needed');
  await expect(enableDiscord).toBeDisabled();
  await expect(enableDiscord).not.toBeChecked();
  await expect(saveBar).toHaveText(/^All settings saved$/);
  expect(notifyWrites).toHaveLength(beforeStale + 1);
  expect(dialogs).toEqual(['Discard your changes and load the latest settings?']);
  await shootNotifications('notifications-stale-draft-reloaded');

  // Nothing was asked of a test send, every write carried the console's
  // marker, and these, in order, are the changes made behind its back.
  expect(routing.tests).toEqual([]);
  expect(notifyHeaders).toHaveLength(routing.writes.length + injectedRefusals);
  expect(notifyHeaders).toEqual(notifyHeaders.map(() => 'darkpawns-admin'));
  expect(routing.changes).toEqual([
    'another administrator paused Discord alerts',
    'another administrator enabled Discord alerts',
    'another administrator paused Discord alerts',
    'another administrator enabled Discord alerts',
    'another administrator paused Discord alerts',
    'another administrator enabled Discord alerts',
    'another administrator paused Discord alerts',
    'another administrator enabled Discord alerts',
    'another administrator paused Discord alerts',
    'another administrator removed the Discord credentials',
  ]);
  await open();
  await expect(card.getByText('Discord alerts destination: setup needed.')).toBeVisible();
  await expect(announce).toBeDisabled();
  await expect(announce).not.toBeChecked();

  // ---- R-2: a replaced webhook asks for the consent again ----
  // The destination was left without credentials. Setting it up again says
  // what saving a webhook does to stream announcements, before it is saved.
  await openNotifications();
  await expect(delivery).toHaveText('Setup needed');
  await expect(discord.getByText(/Saving a webhook turns Discord stream announcements off/)).toBeVisible();
  await discord.getByLabel('Channel webhook URL', { exact: true }).fill(SYNTHETIC_WEBHOOK);
  await discord.getByRole('button', { name: 'Save credentials', exact: true }).click();
  await expect(discord.getByText(/^Configured$/)).toBeVisible();
  await saveDraft(/^Unsaved: Discord alerts$/, { discord: { enabled: true, events: [] } }, () => enableDiscord.click());
  await open();
  await consent(true);
  const optedIn = structuredClone(routing.view().config);

  // Replacing the webhook while opted in, from this page. The form says what
  // the save does before it does it. The save is one request, to the
  // credentials, and none to the settings. The draft follows what the server
  // kept: the destination still enabled with its events, the consent off,
  // and nothing left to save. The new value is for its request alone.
  await openNotifications();
  await expect(delivery).toHaveText('Delivering');
  const beforeReplacement = notifyWrites.length;
  await discord.getByRole('button', { name: 'Replace credentials', exact: true }).click();
  await expect(discord.getByText(/Saving a webhook turns Discord stream announcements off/)).toBeVisible();
  // The disclosure sits below the fold in the page's own scrolling pane.
  if (out) {
    await discord.getByText(/Saving a webhook turns Discord stream announcements off/).scrollIntoViewIfNeeded();
    await page.screenshot({ path: resolve(out, 'notifications-replace-webhook-disclosure.png') });
  }
  await discord.getByLabel('Channel webhook URL', { exact: true }).fill(REPLACEMENT_WEBHOOK);
  await discord.getByRole('button', { name: 'Save credentials', exact: true }).click();
  await expect(discord.getByText(/^Configured$/)).toBeVisible();
  await expect(page.getByText('Discord credentials saved. Changes take effect immediately. Stream announcements are off.')).toBeVisible();
  await expect(delivery).toHaveText('Delivering');
  await expect(enableDiscord).toBeChecked();
  await expect(enableDiscord).toBeEnabled();
  expect(notifyWrites, 'replacing the webhook also saved the settings').toHaveLength(beforeReplacement);
  expect(routing.writes.at(-1)).toEqual({ method: 'PUT', path: '/admin/notifications/discord/credentials', status: 200, keys: ['revision', 'url'], revision: optedIn.revision });
  expect(routing.view().config, 'the replacement moved more than the consent and the revision').toEqual({ ...optedIn, revision: optedIn.revision + 1, announce_stream_live: false });
  expect(routing.view().status.discord).toMatchObject({ ready: true, source: 'admin' });
  await expect(saveBar, 'the draft does not follow the server: it still carries the consent, or lost the destination').toHaveText(/^All settings saved$/);
  await expect(discord.getByLabel('Channel webhook URL', { exact: true })).toHaveCount(0);
  expect(await page.content()).not.toContain(REPLACEMENT_WEBHOOK);
  expect(JSON.stringify([routing.view(), routing.writes, routing.changes])).not.toContain(REPLACEMENT_WEBHOOK);
  await shootNotifications('notifications-webhook-replaced-while-opted-in');
  // The card shares the cache this page just wrote. Reached through the
  // console's own navigation, with no reload, it shows the consent off on a
  // destination that is still enabled: offered, and off. (Reads are parked,
  // so nothing the card could have asked for is what tells it.)
  const navPolls = holdReads();
  await page.getByRole('link', { name: 'Configuration', exact: true }).first().click();
  await expect(card.getByText('Discord alerts destination: set up and enabled for character events.')).toBeVisible();
  await expect(announce).toBeEnabled();
  await expect(announce).not.toBeChecked();
  await releaseReads(navPolls);

  // Nothing turns the consent back on by itself. No save from either page
  // has asked for it since the replacement, a reload of either page still
  // shows it off, and an unrelated save carries it off.
  const askedForIt = () => notifyWrites.slice(beforeReplacement).filter((body) => body.announce_stream_live === true).length;
  expect(askedForIt()).toBe(0);
  await open();
  await expect(announce).toBeEnabled();
  await expect(announce).not.toBeChecked();
  await openNotifications();
  await expect(delivery).toHaveText('Delivering');
  await saveDraft(/^Unsaved: Gossip mirror$/, { gossip_notice: true }, () => gossipNotice.click());
  expect(routing.view().config.announce_stream_live).toBe(false);
  expect(askedForIt()).toBe(0);
  // The fresh opt-in is the operator's own click on the card: one save of
  // the latest configuration with only the consent on. Until then the
  // server had not been asked.
  await open();
  await consent(true);
  expect(askedForIt()).toBe(1);
  await open();
  await expect(announce).toBeChecked();

  // Another administrator replaces the webhook while this page is open and
  // its reads are parked. The page still shows the consent on from before.
  // An operator saves an unrelated change to that draft: destination on and
  // consent on, written before the replacement. The server refuses it by
  // its revision, so the withdrawal stays withdrawn, and the reload shows
  // it: the destination still delivering, the consent off.
  await openNotifications();
  await expect(delivery).toHaveText('Delivering');
  const shownBefore = structuredClone(routing.view().config);
  expect(shownBefore.announce_stream_live).toBe(true);
  const draftBefore = { ...shownBefore, gossip_notice: !shownBefore.gossip_notice };
  const held = holdReads();
  routing.elsewhere.replaceDiscordCredentials();
  const beforeStaleReplacement = notifyWrites.length;
  await gossipNotice.click();
  await expect(saveBar).toHaveText(/^Unsaved: Gossip mirror$/);
  await saveSettings.click();
  await expect(page.getByRole('alert').filter({ hasText: /^settings changed; reload before saving$/ })).toBeVisible();
  expect(notifyWrites, 'a stale draft was saved more than once, or not at all').toHaveLength(beforeStaleReplacement + 1);
  expect(notifyWrites.at(-1), 'the draft was not saved as it was shown').toEqual(draftBefore);
  expect(routing.view().config, 'a stale draft brought the consent back after a replacement').toMatchObject({ discord: { enabled: true }, announce_stream_live: false });
  expect(routing.view().config.revision, 'the refused stale save moved the revision').toBe(shownBefore.revision + 1);
  await shootNotifications('notifications-stale-draft-refused-after-replacement');
  await releaseReads(held);
  await expect(page.getByText('Another administrator changed these settings. Reload before saving, or your save is refused.')).toBeVisible({ timeout: 15000 });
  await page.getByRole('button', { name: 'Reload settings', exact: true }).click();
  await expect(delivery).toHaveText('Delivering');
  await expect(enableDiscord).toBeChecked();
  await expect(enableDiscord).toBeEnabled();
  await expect(saveBar).toHaveText(/^All settings saved$/);
  expect(notifyWrites).toHaveLength(beforeStaleReplacement + 1);
  await open();
  await expect(announce).toBeEnabled();
  await expect(announce).not.toBeChecked();

  // Closing checks for this block: no test send, every write marked, exactly
  // one change behind the console's back, the broadcast policy untouched,
  // and two reload confirmations, one for each refused stale draft.
  expect(routing.tests).toEqual([]);
  expect(notifyHeaders).toHaveLength(routing.writes.length + injectedRefusals);
  expect(notifyHeaders).toEqual(notifyHeaders.map(() => 'darkpawns-admin'));
  expect(routing.changes.slice(10)).toEqual(['another administrator replaced the Discord webhook']);
  expect(writes, 'the consent segments saved the broadcast policy').toHaveLength(2);
  expect(dialogs).toEqual(['Discard your changes and load the latest settings?', 'Discard your changes and load the latest settings?']);

  expect(errors).toEqual([]);
  expect(unexpected).toEqual([]);
  expect(offOrigin, 'the console asked something of another origin').toEqual([]);
  console.log('PASS MUDcast card: unavailable choices, inventory and everyday opt-ins, stream announcements, names, keyboard save, refused save, live lock, 320-1440px; consent: withdrawal, stale card, refused stale save, pause, re-enable, credential removal, stale draft; R-1: a refused switch refreshes the card and the Notifications cache, broadcast draft kept; R-2: webhook replaced while opted in, nothing until a fresh opt-in, unrelated saves keep it off, stale draft refused after a replacement');
} finally {
  await browser?.close();
  await server.close();
}
