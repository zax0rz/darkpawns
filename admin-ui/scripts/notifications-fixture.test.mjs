// The rules of the notification routing fixture, checked without a browser.
// The fixture stands in for pkg/notify in browser smokes, so it has to refuse
// what the server refuses and accept what the server accepts: a smoke built
// on a mock that cannot refuse proves nothing.
//   node --test scripts/notifications-fixture.test.mjs
import assert from 'node:assert/strict';
import { readFile } from 'node:fs/promises';
import { test } from 'node:test';
import { EVENT_IDS, REPLACEMENT_WEBHOOK, SENTENCES, SYNTHETIC_WEBHOOK, notificationsFixture } from './notifications-fixture.mjs';

// The console saves the whole configuration at the server's revision.
const put = (fixture, patch = {}) => fixture.handle('PUT', '/admin/notifications', { ...fixture.view().config, ...structuredClone(patch) });
const removeDiscord = (fixture) => fixture.handle('DELETE', '/admin/notifications/discord/credentials', { revision: fixture.view().config.revision });
const saveDiscord = (fixture, url = SYNTHETIC_WEBHOOK) => fixture.handle('PUT', '/admin/notifications/discord/credentials', { revision: fixture.view().config.revision, url });
const replaceDiscord = (fixture) => fixture.handle('PUT', '/admin/notifications/discord/credentials', { revision: fixture.view().config.revision, url: REPLACEMENT_WEBHOOK });
const paused = {
  revision: 7, pushover: { enabled: false, events: [] }, discord: { enabled: false, events: [] },
  heartbeat: false, gossip: false, gossip_notice: true, announce_stream_live: false,
};
// Discord alerts as its credentials leave it: ready from the named source, or not.
const withDiscord = (fixture, source = 'admin') => {
  const ready = source !== null;
  fixture.load({ config: paused, status: { discord: { ready, source } } });
  return fixture;
};
// Destination enabled with ready credentials, and consent given on top of that.
const consentOn = (fixture) => {
  withDiscord(fixture);
  assert.equal(put(fixture, { discord: { enabled: true, events: [] }, announce_stream_live: true }).status, 200);
  return fixture;
};
const discord = (fixture) => [fixture.view().config.discord.enabled, fixture.view().config.announce_stream_live, fixture.view().status.discord.ready, fixture.view().status.discord.source];

test('a fresh server is off everywhere and ready nowhere', () => {
  const answer = notificationsFixture().handle('GET', '/admin/notifications');
  assert.equal(answer.status, 200);
  assert.deepEqual(answer.json.config, { ...paused, revision: 1 });
  assert.deepEqual(Object.keys(answer.json.status).sort(), ['discord', 'gossip', 'heartbeat', 'pushover']);
  for (const status of Object.values(answer.json.status)) {
    assert.deepEqual(status, { queued: 0, source: 'none', ready: false, last_success: null, last_failure: null, last_error: '', dropped: 0 });
  }
});

test('the switch is in every read and required in every save', () => {
  const fixture = withDiscord(notificationsFixture());
  const { announce_stream_live, ...withoutSwitch } = fixture.view().config;
  for (const [body, names] of [
    [withoutSwitch, /announce_stream_live/],
    [{ ...fixture.view().config, announce_stream_live: 'yes' }, /announce_stream_live/],
    [{ ...fixture.view().config, extra: true }, /extra/],
    [{ ...fixture.view().config, discord: { enabled: 'yes', events: [] } }, /discord/],
  ]) {
    const answer = fixture.handle('PUT', '/admin/notifications', body);
    assert.equal(answer.status, 422, JSON.stringify(body));
    assert.match(answer.json.detail, names);
  }
  assert.equal(fixture.view().config.revision, 7, 'a refused save changes nothing');
  assert.deepEqual(fixture.writes.map((write) => write.status), [422, 422, 422, 422]);
});

test('the errors are written as the server writes them, and named by their status', () => {
  const fixture = withDiscord(notificationsFixture());
  const answer = put(fixture, { announce_stream_live: true });
  assert.deepEqual(answer, { status: 422, json: { title: 'Unprocessable Entity', status: 422, detail: SENTENCES.streamLive } });
  fixture.elsewhere.pauseDiscord();
  const stale = fixture.handle('PUT', '/admin/notifications', { ...paused, discord: { enabled: false, events: [] } });
  assert.deepEqual(stale, { status: 409, json: { title: 'Conflict', status: 409, detail: SENTENCES.conflict } });
});

test('consent is refused while the destination is off or unproven, and nothing is stored', () => {
  const fixture = notificationsFixture();
  fixture.load({ config: paused, status: { discord: { ready: false, source: 'none' } } });
  assert.equal(put(fixture, { announce_stream_live: true }).json.detail, SENTENCES.streamLive, 'off and unproven');
  withDiscord(fixture);
  assert.equal(put(fixture, { announce_stream_live: true }).json.detail, SENTENCES.streamLive, 'off, proven');
  fixture.load({ config: { ...paused, discord: { enabled: true, events: [] } }, status: { discord: { ready: false, source: 'none' } } });
  assert.equal(put(fixture, { announce_stream_live: true }).json.detail, SENTENCES.notReady, 'on but unproven: the destination is checked first');
  assert.deepEqual(fixture.view().config, { ...paused, discord: { enabled: true, events: [] } }, 'every refusal left the settings and the revision alone');
});

test('the server cannot tell a destination the console re-enabled from one enabled on purpose', () => {
  // A body that turns the destination on together with the consent, at the
  // current revision, is a valid save. When the console's cached view is
  // stale, its own fresh read before saving is the only protection.
  const fixture = withDiscord(notificationsFixture());
  assert.equal(put(fixture, { discord: { enabled: true, events: [] }, announce_stream_live: true }).status, 200);
  assert.deepEqual(discord(fixture), [true, true, true, 'admin']);
});

test('a stale save is refused by its revision, so a pause made elsewhere stays', () => {
  const fixture = consentOn(notificationsFixture());
  const read = structuredClone(fixture.view().config);
  fixture.elsewhere.pauseDiscord();
  const answer = fixture.handle('PUT', '/admin/notifications', { ...read, announce_stream_live: true });
  assert.equal(answer.status, 409);
  assert.deepEqual(fixture.view().config, { ...read, revision: read.revision + 1, discord: { enabled: false, events: [] }, announce_stream_live: false });
});

test('pausing clears the consent in the same save, and enabling again does not bring it back', () => {
  const fixture = consentOn(notificationsFixture());
  const oneShort = put(fixture, { discord: { enabled: false, events: [] } });
  assert.deepEqual([oneShort.status, oneShort.json.detail], [422, SENTENCES.streamLive]);
  assert.deepEqual(discord(fixture), [true, true, true, 'admin'], 'a refused pause leaves both on');
  assert.equal(put(fixture, { discord: { enabled: false, events: [] }, announce_stream_live: false }).status, 200);
  assert.equal(put(fixture, { discord: { enabled: true, events: [] } }).status, 200);
  assert.deepEqual(discord(fixture), [true, false, true, 'admin']);
});

test('an unrelated save carries the consent as it was saved', () => {
  const fixture = consentOn(notificationsFixture());
  assert.equal(put(fixture, { gossip_notice: false }).status, 200);
  assert.equal(fixture.view().config.announce_stream_live, true);
  assert.equal(put(fixture, { pushover: { enabled: false, events: ['player.login'] } }).status, 200);
  assert.equal(fixture.view().config.announce_stream_live, true);
  assert.equal(put(fixture, { announce_stream_live: false }).status, 200);
  assert.equal(put(fixture, { gossip_notice: true }).status, 200);
  assert.equal(fixture.view().config.announce_stream_live, false);
});

test('removing the Discord credentials withdraws the consent and disables the destination; new credentials restore neither', () => {
  const fixture = consentOn(notificationsFixture());
  const answer = removeDiscord(fixture);
  assert.equal(answer.status, 200);
  assert.deepEqual([answer.json.config.discord.enabled, answer.json.config.announce_stream_live, answer.json.status.discord.ready, answer.json.status.discord.source], [false, false, false, 'none']);
  assert.equal(saveDiscord(fixture).status, 200);
  assert.deepEqual(discord(fixture), [false, false, true, 'admin']);
  assert.equal(put(fixture, { announce_stream_live: true }).status, 422, 'consent still takes the destination first');
  assert.equal(put(fixture, { discord: { enabled: true, events: [] }, announce_stream_live: true }).status, 200);
});

test('replacing the credentials withdraws the consent and moves nothing else: only a removal moves the switch', () => {
  // Consent is given to the destination, not to one webhook. Both of
  // SaveCredentials' branches withdraw it (pkg/notify/credentials.go); a
  // replacement leaves the destination's switch, its events and every
  // other channel as they were.
  const fixture = consentOn(notificationsFixture());
  const shown = structuredClone(fixture.view().config);
  const answer = replaceDiscord(fixture);
  assert.equal(answer.status, 200);
  assert.deepEqual(answer.json.config, { ...shown, revision: shown.revision + 1, announce_stream_live: false });
  assert.deepEqual([answer.json.status.discord.ready, answer.json.status.discord.source], [true, 'admin']);
  assert.deepEqual(discord(fixture), [true, false, true, 'admin']);
  // Saving the same webhook again is still a save of the credentials, and
  // still withdraws: the server does not compare one secret with another.
  assert.equal(put(fixture, { announce_stream_live: true }).status, 200);
  assert.equal(saveDiscord(fixture).status, 200);
  assert.deepEqual(discord(fixture), [true, false, true, 'admin']);
});

test('after a replacement the consent comes back only through a save that sets it, at the new revision', () => {
  // No automatic re-enable. A body written before the change is refused by
  // its revision; a body that does not change the consent cannot carry it.
  const fixture = consentOn(notificationsFixture());
  const shown = structuredClone(fixture.view().config);
  replaceDiscord(fixture);
  const stale = fixture.handle('PUT', '/admin/notifications', shown);
  assert.deepEqual([stale.status, stale.json.detail], [409, SENTENCES.conflict]);
  assert.equal(fixture.view().config.announce_stream_live, false);
  for (const patch of [{ gossip_notice: true }, { discord: { enabled: true, events: ['player.login'] } }, { discord: { enabled: false, events: [] } }, { discord: { enabled: true, events: [] } }]) {
    assert.equal(put(fixture, patch).status, 200, JSON.stringify(patch));
    assert.equal(fixture.view().config.announce_stream_live, false, `an unrelated save turned the consent back on: ${JSON.stringify(patch)}`);
  }
  assert.equal(put(fixture, { announce_stream_live: true }).status, 200, 'the fresh, explicit opt-in at the current revision');
  assert.deepEqual(discord(fixture), [true, true, true, 'admin']);
  assert.equal(fixture.view().config.revision, shown.revision + 6);
});

test('another destination’s credentials never touch the consent', () => {
  const fixture = consentOn(notificationsFixture());
  const shown = structuredClone(fixture.view().config);
  const revision = shown.revision;
  const pushover = (body) => fixture.handle('PUT', '/admin/notifications/pushover/credentials', { revision: fixture.view().config.revision, ...body });
  assert.equal(pushover({ token: 'a'.repeat(30), user: 'b'.repeat(30) }).status, 200);
  assert.equal(fixture.handle('DELETE', '/admin/notifications/pushover/credentials', { revision: fixture.view().config.revision }).status, 200);
  assert.equal(fixture.handle('DELETE', '/admin/notifications/heartbeat/credentials', { revision: fixture.view().config.revision }).status, 200);
  assert.deepEqual(fixture.view().config, { ...shown, revision: revision + 3 });
  assert.deepEqual(discord(fixture), [true, true, true, 'admin']);
});

test('a removal overrides credentials from the environment', () => {
  const fixture = withDiscord(notificationsFixture(), 'environment');
  assert.equal(fixture.view().status.discord.source, 'environment');
  assert.equal(put(fixture, { discord: { enabled: true, events: [] }, announce_stream_live: true }).status, 200);
  removeDiscord(fixture);
  assert.deepEqual(discord(fixture), [false, false, false, 'none']);
  assert.equal(fixture.handle('POST', '/admin/notifications/discord/test').json.detail, SENTENCES.notReady);
});

test('credentials are judged by the server’s rules', () => {
  const fixture = withDiscord(notificationsFixture());
  const revision = fixture.view().config.revision;
  const refused = [
    'https://discord.com.evil.test/api/webhooks/1/token',
    'http://discord.com/api/webhooks/1/token',
    'https://discord.com/api/webhooks/1/token?wait=true',
    'https://user@discord.com/api/webhooks/1/token',
    'https://discord.com:443/api/webhooks/1/token',
    'https://discord.com/api/webhooks/1/to%2Fken',
    'https://DISCORD.COM/api/webhooks/1/token',
    'https://discord.com/api/webhooks/1/',
    'https://discord.com/api/webhooks/1/token/extra',
    'https://hc-ping.com/0f0f0f0f-0f0f-0f0f-0f0f-0f0f0f0f0f0f',
  ];
  for (const url of refused) {
    const answer = fixture.handle('PUT', '/admin/notifications/discord/credentials', { revision, url });
    assert.deepEqual([answer.status, answer.json.detail], [422, SENTENCES.credentials], url);
  }
  assert.equal(fixture.handle('PUT', '/admin/notifications/discord/credentials', { revision, url: SYNTHETIC_WEBHOOK }).status, 200);
  const pushover = (token, user) => fixture.handle('PUT', '/admin/notifications/pushover/credentials', { revision: revision + 1, token, user });
  assert.equal(pushover('a'.repeat(30), 'b'.repeat(30)).status, 200);
  assert.equal(pushover('a'.repeat(29), 'b'.repeat(30)).json.detail, SENTENCES.credentials);
  assert.equal(pushover('a'.repeat(30), '').json.detail, SENTENCES.credentials);
});

test('a credential request is decoded as the server decodes it', () => {
  const fixture = withDiscord(notificationsFixture());
  const revision = fixture.view().config.revision;
  for (const body of [{ url: SYNTHETIC_WEBHOOK }, { revision: 0, url: SYNTHETIC_WEBHOOK }, { revision, url: SYNTHETIC_WEBHOOK, extra: 1 }, null]) {
    const answer = fixture.handle('PUT', '/admin/notifications/discord/credentials', body);
    assert.deepEqual([answer.status, answer.json.detail], [422, SENTENCES.credentialRequest], JSON.stringify(body));
  }
  assert.equal(fixture.handle('DELETE', '/admin/notifications/discord/credentials', { revision: revision - 1 }).status, 409);
  assert.equal(fixture.handle('PUT', '/admin/notifications/telegram/credentials', { revision }).status, 422);
  assert.equal(fixture.view().config.revision, revision, 'nothing was saved');
});

test('a credential value is judged for its request and kept nowhere', () => {
  const fixture = withDiscord(notificationsFixture());
  const revision = fixture.view().config.revision;
  assert.equal(saveDiscord(fixture).status, 200);
  assert.equal(JSON.stringify([fixture.view(), fixture.writes, fixture.changes]).includes(SYNTHETIC_WEBHOOK), false);
  assert.deepEqual(fixture.writes, [{ method: 'PUT', path: '/admin/notifications/discord/credentials', status: 200, keys: ['revision', 'url'], revision }]);
  fixture.elsewhere.removeDiscordCredentials();
  assert.equal(JSON.stringify(fixture.changes).includes(SYNTHETIC_WEBHOOK), false);
  fixture.elsewhere.replaceDiscordCredentials();
  assert.equal(JSON.stringify([fixture.view(), fixture.writes, fixture.changes]).includes(REPLACEMENT_WEBHOOK), false);
});

test('a test send is recorded and answered, and the fixture cannot perform one', async () => {
  const fixture = consentOn(notificationsFixture());
  assert.deepEqual(fixture.handle('POST', '/admin/notifications/discord/test'), { status: 202, json: { status: 'queued' } });
  assert.deepEqual(fixture.tests, [{ path: '/admin/notifications/discord/test' }]);
  assert.equal(fixture.handle('POST', '/admin/notifications/pushover/test').status, 422);
  const source = await readFile(new URL('./notifications-fixture.mjs', import.meta.url), 'utf8');
  assert.doesNotMatch(source, /^\s*import\s/m, 'imports nothing');
  assert.doesNotMatch(source, /\bfetch\s*\(|node:http|node:https|node:net|node:dns|require\(/, 'has no way to reach a network');
});

test('a change the server would refuse is a mistake in the test: it throws and changes nothing', () => {
  const fixture = withDiscord(notificationsFixture());
  const before = fixture.view();
  assert.throws(() => fixture.elsewhere.consentDiscord(true), new RegExp(SENTENCES.streamLive));
  fixture.elsewhere.consentDiscord(false); // withdrawal is always a valid save
  assert.deepEqual(fixture.changes, ['another administrator turned stream announcements off']);
  fixture.changes.length = 0;
  withDiscord(fixture, null);
  const unproven = fixture.view();
  assert.throws(() => fixture.elsewhere.enableDiscord(), new RegExp(SENTENCES.notReady));
  assert.deepEqual(fixture.view(), unproven);
  assert.deepEqual(fixture.writes, [], 'a change made elsewhere is not a console write');
  assert.deepEqual(fixture.changes, []);
});

test('a server without the service answers 503 in the server’s words, until it has it', () => {
  const fixture = notificationsFixture();
  fixture.load(null);
  const body = { ...paused, revision: 1 };
  for (const [method, path, request] of [['GET', '/admin/notifications'], ['PUT', '/admin/notifications', body], ['DELETE', '/admin/notifications/discord/credentials', { revision: 1 }], ['POST', '/admin/notifications/discord/test']]) {
    const answer = fixture.handle(method, path, request);
    assert.deepEqual([answer.status, answer.json.detail], [503, SENTENCES.unavailable], `${method} ${path}`);
  }
  withDiscord(fixture);
  assert.equal(fixture.handle('GET', '/admin/notifications').status, 200);
  assert.deepEqual(fixture.view().status.discord, { queued: 0, source: 'admin', ready: true, last_success: null, last_failure: null, last_error: '', dropped: 0 });
});

test('a change can land between the console’s read and its write', () => {
  const fixture = withDiscord(notificationsFixture());
  fixture.elsewhere.enableDiscord();
  const read = structuredClone(fixture.view().config);
  fixture.onNextWrite(() => fixture.elsewhere.pauseDiscord());
  assert.deepEqual(fixture.view().config, read, 'the pause has not landed yet');
  assert.equal(fixture.handle('PUT', '/admin/notifications', { ...read, announce_stream_live: true }).status, 409);
  assert.deepEqual(fixture.changes, ['another administrator enabled Discord alerts', 'another administrator paused Discord alerts']);
  assert.equal(put(fixture).status, 200, 'the hook is spent: the next write is judged against what is saved now');
  assert.deepEqual(discord(fixture), [false, false, true, 'admin']);
});

test('events follow the server’s five, each once', () => {
  const fixture = withDiscord(notificationsFixture());
  for (const events of [[...EVENT_IDS, 'player.level'], ['player.banned'], EVENT_IDS]) {
    const answer = put(fixture, { discord: { enabled: false, events } });
    assert.equal(answer.status, events === EVENT_IDS ? 200 : 422, JSON.stringify(events));
  }
  assert.equal(put(fixture, { revision: 0 }).json.detail, SENTENCES.invalid);
});

test('a request outside the routing is not mocked', () => {
  assert.equal(notificationsFixture().handle('POST', '/admin/notifications/discord/test/extra').status, 404);
  assert.equal(notificationsFixture().handle('PATCH', '/admin/notifications').status, 404);
});
