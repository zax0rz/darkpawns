// An in-memory stand-in for the server's notification routing, for browser
// smokes that must not reach a game server:
//   node --test scripts/notifications-fixture.test.mjs
//
// It keeps what the server keeps and answers by the rules the server
// enforces, in the server's fixed sentences, so a console that saves the
// wrong thing is refused here as it would be there:
//   save         pkg/notify/service.go, Save
//   credentials  pkg/notify/credentials.go, SaveCredentials and newCredentialVault
//   shape        pkg/notify/providers.go, validCredentials and providerURL
//   sentences    the errors those files define, mapped to status codes as
//                pkg/admin/notifications.go maps them and written as huma
//                writes them (title, status, detail)
//
// State can also change behind the console's back, between what it displayed
// and what it saved: another administrator's save, a credential change, a
// restart.
// That is the race the console's consent handling has to survive, and a mock
// that answers every read from one variable set before the page loaded
// cannot show it.
//
// Nothing here delivers anything. A test send is recorded and answered.

const CHANNELS = ['pushover', 'discord', 'gossip', 'heartbeat'];
const CONFIG_KEYS = ['revision', 'pushover', 'discord', 'heartbeat', 'gossip', 'gossip_notice', 'announce_stream_live'];
// The decoder behind both credentials operations knows the three value fields;
// a removal ignores them (pkg/admin/notifications.go).
const CREDENTIAL_FIELDS = ['revision', 'token', 'user', 'url'];
const TITLES = { 404: 'Not Found', 409: 'Conflict', 422: 'Unprocessable Entity', 503: 'Service Unavailable' };

export const EVENT_IDS = ['player.created', 'player.login', 'player.logout', 'player.death', 'player.level'];
export const SENTENCES = {
  unavailable: 'Notifications unavailable on this server',
  invalid: 'unknown notification event',
  conflict: 'settings changed; reload before saving',
  notReady: 'provider credentials are missing or invalid; configure this destination',
  streamLive: 'stream announcements need the Discord alerts destination enabled with ready credentials',
  credentials: 'invalid credentials: use both 30-character Pushover keys, a canonical Discord webhook URL, or a hosted Healthchecks ping URL',
  credentialRequest: 'Invalid credential request',
};
// Shaped like a Discord webhook, so the server's validation accepts it, and
// not one: nothing here delivers to it. A second one stands in for the
// webhook an operator replaces it with.
export const SYNTHETIC_WEBHOOK = 'https://discord.com/api/webhooks/0/synthetic';
export const REPLACEMENT_WEBHOOK = 'https://discord.com/api/webhooks/0/replacement';

const KEY = /^[A-Za-z0-9]{30}$/;
const WEBHOOK = /^\/api\/webhooks\/[0-9]+\/[A-Za-z0-9_-]+$/;
const HEARTBEAT = /^[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}$/;
const isObject = (value) => typeof value === 'object' && value !== null && !Array.isArray(value);

// providerURL: https, the provider's host written exactly (no user, port or
// other spelling), no query, fragment or encoded path, and the provider's own
// path shape.
function providerURL(raw, host, path) {
  if (typeof raw !== 'string' || /[%\s]/.test(raw)) return false;
  const match = /^([a-z][a-z0-9+.-]*):\/\/([^/?#]*)([^#?]*)/i.exec(raw);
  return match !== null
    && match[1].toLowerCase() === 'https'
    && match[2] === host
    && match[0].length === raw.length
    && path.test(match[3]);
}

export function validCredentials(channel, body) {
  const token = body.token ?? '';
  const user = body.user ?? '';
  const url = body.url ?? '';
  switch (channel) {
    case 'pushover': return url === '' && KEY.test(token) && KEY.test(user);
    case 'discord':
    case 'gossip': return token === '' && user === '' && providerURL(url, 'discord.com', WEBHOOK);
    case 'heartbeat': return token === '' && user === '' && providerURL(url, 'hc-ping.com', HEARTBEAT);
  }
  return false;
}

const refusal = (status, detail) => ({ status, json: { title: TITLES[status], status, detail } });

// What the request schema refuses before the handler runs. Every key is
// required: a console built before the switch existed is refused rather than
// read as leaving it alone.
function schemaProblem(body) {
  if (!isObject(body)) return 'body: expected an object';
  const unknown = Object.keys(body).filter((key) => !CONFIG_KEYS.includes(key));
  if (unknown.length) return `body.${unknown[0]}: unexpected property`;
  const missing = CONFIG_KEYS.filter((key) => !(key in body));
  if (missing.length) return `body.${missing[0]}: expected required property to be present`;
  if (!Number.isInteger(body.revision)) return 'body.revision: expected an integer';
  for (const key of ['pushover', 'discord']) {
    const destination = body[key];
    if (!isObject(destination) || Object.keys(destination).length !== 2 || typeof destination.enabled !== 'boolean'
      || !Array.isArray(destination.events) || !destination.events.every((id) => typeof id === 'string')) {
      return `body.${key}: expected { enabled: boolean, events: [string] }`;
    }
  }
  for (const key of ['heartbeat', 'gossip', 'gossip_notice', 'announce_stream_live']) {
    if (typeof body[key] !== 'boolean') return `body.${key}: expected a boolean`;
  }
  return '';
}

// Save's own check: the revision counts from one, and the events are the
// server's five, each once.
function invalidProblem(body) {
  if (body.revision < 1) return SENTENCES.invalid;
  for (const { events } of [body.pushover, body.discord]) {
    if (events.length > EVENT_IDS.length || events.some((id, index) => !EVENT_IDS.includes(id) || events.indexOf(id) !== index)) return SENTENCES.invalid;
  }
  return '';
}

// The server's first-run settings (pkg/notify/service.go, New).
const freshConfig = () => ({
  revision: 1, pushover: { enabled: false, events: [] }, discord: { enabled: false, events: [] },
  heartbeat: false, gossip: false, gossip_notice: true, announce_stream_live: false,
});

export function notificationsFixture() {
  let config = freshConfig();
  const saved = new Map();        // channel -> 'admin': credentials saved through the console
  const environment = new Set();  // channels whose credentials come from the server's environment
  const removed = new Set();      // channels whose credentials were removed, which overrides the environment
  let unavailable = false;
  let landing = null;             // the change that lands when the console's next write is judged
  const writes = [];              // every write the console made, as it was answered
  const tests = [];               // the test sends the console asked for; none is performed
  const changes = [];             // what changed behind the console's back, in order

  const ready = (channel) => !removed.has(channel) && (saved.has(channel) || environment.has(channel));
  const source = (channel) => (ready(channel) ? saved.get(channel) ?? 'environment' : 'none');
  const view = () => ({
    config: structuredClone(config),
    status: Object.fromEntries(CHANNELS.map((channel) => [channel, {
      queued: 0, source: source(channel), ready: ready(channel),
      last_success: null, last_failure: null, last_error: '', dropped: 0,
    }])),
  });

  // Save, in the server's order. Consent is not a subscription: it is refused
  // while the destination that would carry it is off or unproven. The server
  // has no way to tell a destination this body re-enabled from one an
  // operator enabled on purpose; only the revision stops a stale body.
  const save = (body) => {
    const schema = schemaProblem(body);
    if (schema) return refusal(422, `validation failed: ${schema}`);
    if (unavailable) return refusal(503, SENTENCES.unavailable);
    if (invalidProblem(body)) return refusal(422, SENTENCES.invalid);
    if (body.revision !== config.revision) return refusal(409, SENTENCES.conflict);
    for (const [channel, on] of [['pushover', body.pushover.enabled], ['discord', body.discord.enabled], ['heartbeat', body.heartbeat], ['gossip', body.gossip]]) {
      if (on && !ready(channel)) return refusal(422, SENTENCES.notReady);
    }
    if (body.announce_stream_live && (!body.discord.enabled || !ready('discord'))) return refusal(422, SENTENCES.streamLive);
    config = { ...structuredClone(body), revision: body.revision + 1 };
    return { status: 200, json: view() };
  };

  // SaveCredentials. Removing the Discord credentials disables the
  // destination. Removing them or replacing them withdraws consent to
  // stream announcements, which that destination carries: the consent is
  // given to the destination, not to one webhook, and a changed webhook
  // asks for it again. A replacement moves nothing else. It comes back only
  // through a save that sets it, at the revision this change leaves behind.
  const saveCredentials = (channel, method, body) => {
    if (!CHANNELS.includes(channel)) return refusal(422, `validation failed: path.provider must be one of ${CHANNELS.join(', ')}`);
    if (unavailable) return refusal(503, SENTENCES.unavailable);
    // Decoded as the server decodes it: no unknown field, nothing after the
    // body, a revision of at least one. The value is judged and not kept.
    if (!isObject(body) || Object.keys(body).some((key) => !CREDENTIAL_FIELDS.includes(key))
      || !Number.isInteger(body.revision) || body.revision < 1) return refusal(422, SENTENCES.credentialRequest);
    if (method === 'PUT' && !validCredentials(channel, body)) return refusal(422, SENTENCES.credentials);
    if (body.revision !== config.revision) return refusal(409, SENTENCES.conflict);
    if (method === 'DELETE') {
      // An explicit removal also overrides credentials from the environment.
      removed.add(channel);
      saved.delete(channel);
      if (channel === 'heartbeat') config.heartbeat = false;
      else if (channel === 'gossip') config.gossip = false;
      else if (channel === 'discord') config.discord.enabled = false;
      else config.pushover.enabled = false;
    } else {
      saved.set(channel, 'admin');
      removed.delete(channel);
    }
    if (channel === 'discord') config.announce_stream_live = false;
    config.revision++;
    return { status: 200, json: view() };
  };

  // Test uses the saved credentials, so it needs them ready, and queues one line.
  const sendTest = (channel) => {
    if (!CHANNELS.includes(channel)) return refusal(422, `validation failed: path.provider must be one of ${CHANNELS.join(', ')}`);
    if (unavailable) return refusal(503, SENTENCES.unavailable);
    if (!ready(channel)) return refusal(422, SENTENCES.notReady);
    return { status: 202, json: { status: 'queued' } };
  };

  // A change lands between the console's read and its write: it is applied
  // before the write is judged.
  const judge = (write) => {
    const change = landing;
    landing = null;
    change?.();
    return write();
  };

  // What the console asks for. Answered as the server would answer, and kept
  // as evidence: settings bodies whole (they are flags and event ids), a
  // credential request by its keys and revision, never its values.
  const handle = (method, path, body) => {
    const credential = /^\/admin\/notifications\/([a-z]+)\/credentials$/.exec(path);
    const test = /^\/admin\/notifications\/([a-z]+)\/test$/.exec(path);
    let answer;
    if (method === 'GET' && path === '/admin/notifications') answer = unavailable ? refusal(503, SENTENCES.unavailable) : { status: 200, json: view() };
    else if (method === 'PUT' && path === '/admin/notifications') answer = judge(() => save(body));
    else if (credential && ['PUT', 'DELETE'].includes(method)) answer = judge(() => saveCredentials(credential[1], method, body));
    else if (test && method === 'POST') { tests.push({ path }); answer = sendTest(test[1]); }
    else answer = refusal(404, 'not mocked');
    if (method !== 'GET' && !test) {
      writes.push(credential
        ? { method, path, status: answer.status, keys: Object.keys(body ?? {}).sort(), revision: body?.revision }
        : { method, path, status: answer.status, body: structuredClone(body) });
    }
    return answer;
  };

  // The server is caught reading this view: its settings file and credential
  // vault already say so. null is a server without the service.
  const load = (state) => {
    unavailable = state === null;
    if (state) {
      config = structuredClone(state.config);
      saved.clear();
      environment.clear();
      removed.clear();
      for (const channel of CHANNELS) {
        if (!state.status?.[channel]?.ready) continue;
        if (state.status[channel].source === 'environment') environment.add(channel);
        else saved.set(channel, 'admin');
      }
    }
    return view();
  };

  // What changes behind the console's back: another administrator's console,
  // or the server itself. Each is a write the server would accept, applied to
  // what is saved now. One it would refuse is a mistake in the test, not a
  // state worth smoking, so it throws and changes nothing.
  const changed = (label, attempt) => {
    const answer = attempt(structuredClone(config));
    if (answer.status !== 200) throw new Error(`the server would refuse this change (${label}): ${answer.json.detail}`);
    changes.push(label);
    return answer.json;
  };
  const elsewhere = {
    pauseDiscord: () => changed('another administrator paused Discord alerts',
      (now) => save({ ...now, discord: { ...now.discord, enabled: false }, announce_stream_live: false })),
    enableDiscord: () => changed('another administrator enabled Discord alerts',
      (now) => save({ ...now, discord: { ...now.discord, enabled: true } })),
    consentDiscord: (on) => changed(`another administrator turned stream announcements ${on ? 'on' : 'off'}`,
      (now) => save({ ...now, announce_stream_live: on })),
    removeDiscordCredentials: () => changed('another administrator removed the Discord credentials',
      () => saveCredentials('discord', 'DELETE', { revision: config.revision })),
    saveDiscordCredentials: () => changed('another administrator saved Discord credentials',
      () => saveCredentials('discord', 'PUT', { revision: config.revision, url: SYNTHETIC_WEBHOOK })),
    replaceDiscordCredentials: () => changed('another administrator replaced the Discord webhook',
      () => saveCredentials('discord', 'PUT', { revision: config.revision, url: REPLACEMENT_WEBHOOK })),
  };

  return {
    handle,
    view,
    load,
    elsewhere,
    onNextWrite: (change) => { landing = change; },
    writes,
    tests,
    changes,
  };
}
