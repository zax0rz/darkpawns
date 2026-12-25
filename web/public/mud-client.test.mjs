import assert from 'node:assert/strict';
import test from 'node:test';

import { createMudClient, wrapNarrowOutput, reflowNarrowProse, compactNarrowGreeting } from './mud-client.js';

test('a greeting cannot release a pasted password before the secret prompt', async () => {
  const previous = {
    WebSocket: globalThis.WebSocket,
    fetch: globalThis.fetch,
    location: globalThis.location,
  };
  class FakeWebSocket {
    static OPEN = 1;

    constructor() {
      this.readyState = FakeWebSocket.OPEN;
      this.sent = [];
      FakeWebSocket.latest = this;
    }

    send(message) { this.sent.push(JSON.parse(message)); }
    close() {}
  }
  globalThis.WebSocket = FakeWebSocket;
  globalThis.fetch = async () => ({ json: async () => ({}) });
  globalThis.location = { search: '', protocol: 'https:', host: 'darkpawns.org' };

  const writes = [];
  let input;
  const terminal = {
    write: text => writes.push(text),
    writeln: text => writes.push(text + '\n'),
    onData: callback => { input = callback; },
    cols: 80,
  };
  const doc = {
    querySelector: () => null,
    querySelectorAll: () => [],
    getElementById: () => null,
  };

  try {
    const client = createMudClient({ terminal, doc });
    const socket = FakeWebSocket.latest;
    socket.onopen();
    input('Aiko\rhunter2\r');
    assert.deepEqual(socket.sent.map(message => message.type), ['terminal', 'line']);

    // The name line can reach the server before its greeting reaches us.
    socket.onmessage({ data: JSON.stringify({ type: 'out', data: { text: 'By what name?' } }) });
    assert.equal(socket.sent.length, 2);
    assert.equal(writes.join('').includes('hunter2'), false);

    socket.onmessage({ data: JSON.stringify({ type: 'out', data: {
      text: 'Password: ', entry: true, secret: true,
    } }) });
    assert.equal(socket.sent.length, 3);
    assert.deepEqual(socket.sent[2], { type: 'line', data: { line: 'hunter2' } });
    assert.equal(writes.join('').includes('hunter2'), false);
    client.disconnect();
  } finally {
    globalThis.WebSocket = previous.WebSocket;
    globalThis.fetch = previous.fetch;
    globalThis.location = previous.location;
  }
});

test('the dock reveals supplied data and clears stale panels on disconnect', async () => {
  const previous = {
    WebSocket: globalThis.WebSocket,
    fetch: globalThis.fetch,
    location: globalThis.location,
  };
  class FakeWebSocket {
    static OPEN = 1;
    constructor() {
      this.readyState = FakeWebSocket.OPEN;
      FakeWebSocket.latest = this;
    }
    send() {}
    close() {}
  }
  const element = () => {
    const classes = new Set(['hidden']);
    return {
      classList: {
        add: name => classes.add(name),
        remove: name => classes.delete(name),
        contains: name => classes.has(name),
      },
      contains: () => false,
      style: {},
      innerHTML: '',
      textContent: '',
    };
  };
  const ids = Object.fromEntries([
    'status-bar', 'character-identity', 'hp-bar', 'hp-text', 'mana-bar', 'mana-text', 'move-bar',
    'move-text', 'level-info', 'gold-info', 'sidebar-connect-panel',
  ].map(id => [id, element()]));
  globalThis.WebSocket = FakeWebSocket;
  globalThis.location = { search: '', protocol: 'https:', host: 'darkpawns.org' };
  const doc = {
    activeElement: null,
    querySelector: () => null,
    querySelectorAll: () => [],
    getElementById: id => ids[id] || null,
  };
  const terminal = { write() {}, writeln() {}, onData() {}, cols: 80 };
  const gmcpEvents = [];

  try {
    const client = createMudClient({
      terminal,
      doc,
      onGMCP: (pkg, payload) => gmcpEvents.push([pkg, payload]),
    });
    const socket = FakeWebSocket.latest;
    await new Promise(resolve => setImmediate(resolve));
    socket.onmessage({ data: JSON.stringify({ type: 'state', data: {
      player: { name: 'Tester', race: 'Kenderkin', class: 'Thief', health: 23, max_health: 23 },
      room: { vnum: 8004 },
    } }) });
    socket.onmessage({ data: JSON.stringify({ type: 'vars', data: {
      HEALTH: 23, MAX_HEALTH: 23, ROOM_VNUM: 8004,
    } }) });
    socket.onmessage({ data: JSON.stringify({ type: 'gmcp', data: {
      package: 'Room.Info', json: JSON.stringify({ num: 8004, name: 'At the Temple Altar' }),
    } }) });
    assert.equal(ids['character-identity'].textContent, 'Tester · Kenderkin · Thief');
    assert.equal(ids['hp-text'].textContent, '23/23');
    assert.deepEqual(gmcpEvents, [['Room.Info', { num: 8004, name: 'At the Temple Altar' }]]);
    assert.equal(typeof client.sendLine, 'function');
    socket.onclose();
    assert.equal(ids['status-bar'].classList.contains('hidden'), true);
    assert.equal(ids['sidebar-connect-panel'].classList.contains('hidden'), false);
  } finally {
    globalThis.WebSocket = previous.WebSocket;
    globalThis.fetch = previous.fetch;
    globalThis.location = previous.location;
  }
});

test('client always sends bare terminal handshake and never sends size messages', () => {
  const previous = { WebSocket: globalThis.WebSocket, location: globalThis.location };
  const sent = [];
  class FakeWebSocket {
    static OPEN = 1;
    constructor() { this.readyState = FakeWebSocket.OPEN; FakeWebSocket.latest = this; }
    send(msg) { sent.push(JSON.parse(msg)); }
    close() {}
  }
  globalThis.WebSocket = FakeWebSocket;
  globalThis.location = { search: '', protocol: 'https:', host: 'darkpawns.org' };
  const doc = { querySelector: () => null, querySelectorAll: () => [], getElementById: () => null };
  let onResizeHandler = null;

  try {
    createMudClient({
      terminal: {
        write() {},
        writeln() {},
        onData() {},
        cols: 46,
        rows: 30,
        onResize(cb) { onResizeHandler = cb; },
      },
      doc,
      wrapNarrow: true,
    });
    FakeWebSocket.latest.onopen();
    if (onResizeHandler) onResizeHandler({ cols: 40, rows: 24 });
    assert.deepEqual(sent, [{ type: 'terminal' }]);
  } finally {
    globalThis.WebSocket = previous.WebSocket;
    globalThis.location = previous.location;
  }
});

test('wrapNarrowOutput preserves zone 183 ASCII map without joining lines', () => {
  // Real 40-column Checker Board map from lib/world/wld/183.wld (#18300 extra desc "map").
  const zone183Map =
    '\r\n' +
    '    F----F----F----F----F----F----F----F\r\n' +
    '    |    |    |    |    |    |    |    |\r\n' +
    '    |    |    |    |    |    |    |    |\r\n' +
    '    F----F----F----F----F----F----F----F\r\n' +
    '    |    |    |    |    |    |    |    |\r\n' +
    '    |    |    |    |    |    |    |    |\r\n' +
    '    F----F----F----F----F----F----F----F---F\r\n' +
    '    |    |    |    |    |    |    |    |\r\n' +
    '    |    |    |    |    |    |    |    |\r\n' +
    '    F----F----F----F----F----F----F----F\r\n\r\n' +
    'Map brought to you by Orodreth.\r\n';

  // At 46 cols (phone width), every line fits and is returned byte-for-byte unchanged.
  assert.equal(wrapNarrowOutput(zone183Map, 46), zone183Map);

  // At 40 cols, all 40-column rows stay intact and lines are never joined; only the 44-col row wraps at the edge.
  const at40 = wrapNarrowOutput(zone183Map, 40);
  const lines40 = at40.split('\r\n');
  assert.equal(lines40[1], '    F----F----F----F----F----F----F----F');
  assert.equal(lines40[2], '    |    |    |    |    |    |    |    |');
  assert.equal(lines40[4], '    F----F----F----F----F----F----F----F');
  assert.ok(lines40.includes('Map brought to you by Orodreth.'));
});

test('wrapNarrowOutput wraps over-long prose at spaces and never joins lines', () => {
  const prose =
    '   This busy square lies in the heart of the city.  Travelers come from\r\n' +
    'miles around to drink from the magical fountain here and explore the\r\n' +
    'splendors of the surrounding streets.\r\n';
  const wrapped = wrapNarrowOutput(prose, 46);
  const lines = wrapped.trimEnd().split('\r\n');
  assert.ok(lines.length >= 5, `expected each over-long line wrapped without joining, got ${lines.length}`);
  assert.ok(lines[0].startsWith('   This busy'), `expected 3-space indent preserved: ${lines[0]}`);
  for (const line of lines) {
    assert.ok(line.length <= 46, `line exceeds 46 cols (${line.length}): ${line}`);
  }
  // Wide terminal (>= 76) or unset (0) is byte-for-byte unchanged.
  assert.equal(wrapNarrowOutput(prose, 76), prose);
  assert.equal(wrapNarrowOutput(prose, 80), prose);
  assert.equal(wrapNarrowOutput(prose, 0), prose);
});

test('wrapNarrowOutput ignores ANSI colour codes when measuring width and keeps them intact', () => {
  const colored =
    '\x1b[0;36mA tall marble \x1b[0;1mfountain\x1b[0;36m spills sparkling water across the wide stone plaza.\x1b[0m\r\n';
  const wrapped = wrapNarrowOutput(colored, 40);
  assert.ok(wrapped.includes('\x1b[0;1mfountain\x1b[0;36m'), 'ANSI sequence should stay intact');
  for (const line of wrapped.trimEnd().split('\r\n')) {
    const plain = line.replace(/\x1b\[[0-9;]*[A-Za-z]/g, '');
    assert.ok(plain.length <= 40, `visible width exceeds 40 (${plain.length}): ${plain}`);
  }
});

test('wrapNarrowOutput breaks a spaceless line at the edge and preserves Latin-1 characters', () => {
  const noSpaces = '============================================================\r\n';
  const wrapped = wrapNarrowOutput(noSpaces, 20);
  assert.deepEqual(wrapped.trimEnd().split('\r\n'), [
    '====================',
    '====================',
    '====================',
  ]);

  const latin1 = 'Caf\u00e9 na\u00efve \u00fcber stra\u00dfe \u00a350 for travellers in the old tavern square.\r\n';
  const wrappedLatin1 = wrapNarrowOutput(latin1, 35);
  assert.ok(wrappedLatin1.includes('Caf\u00e9'));
  assert.ok(wrappedLatin1.includes('na\u00efve'));
  assert.ok(wrappedLatin1.includes('\u00fcber'));
  assert.ok(wrappedLatin1.includes('stra\u00dfe'));
  assert.ok(wrappedLatin1.includes('\u00a350'));
  for (const line of wrappedLatin1.trimEnd().split('\r\n')) {
    assert.ok(line.length <= 35, `latin1 line exceeds 35 (${line.length}): ${line}`);
  }
});

test('compactNarrowGreeting swaps 75-col banner on narrow screens and preserves prompt', () => {
  const wide =
    '\r\n\r\n' +
    '         (_____)           (_)    (_____)\r\n' +
    '   _     /  __ \\           | |    |  __ \\                            _\r\n' +
    '  ;*;   /| |  | | __ _ _ __| | __ | |__) |_ _(_      _)_ __ (___)   ;*;\r\n' +
    '   =    /| |  | |/ _` | \'__| |/ / |  ___/ _` \\ \\ /\\ / / \'_ \\/ __|    =\r\n' +
    ' .***.  /| |__| | (_| | |  |   <  | |  | (_| |\\ V  V /| | | \\__ \\  .***.\r\n' +
    ' ~~~~~  /|_____/ \\__,_|_|  |_|\\_\\ |||   \\__,_| \\_/\\_/ |_| |_|___/  ~~~~~\r\n' +
    '                                  |||\r\n' +
    '                                  |||\r\n' +
    '                                  `.\'\r\n\r\n' +
    '             Based on CircleMUD 3.0 created by J. Elson and\r\n' +
    '            DikuMUD Gamma 0.0 created by K. Nyboe, T. Madsen,\r\n' +
    '                H. Staerfeldt, M. Seifert, and S. Hammer\r\n\r\n' +
    '   As of 10-17-2008 there has been a pwipe.  Enjoy your new adventures!\r\n\r\n\r\n' +
    'By what name do you wish to be known? ';

  assert.equal(compactNarrowGreeting(wide, 80), wide);
  const narrow = wrapNarrowOutput(compactNarrowGreeting(wide, 46), 46);
  assert.ok(narrow.includes('D A R K  P A W N S'));
  assert.ok(narrow.includes('By what name do you wish to be known? '));
  for (const line of narrow.split('\r\n')) {
    assert.ok(line.length <= 46, `compact greeting line exceeds 46 (${line.length}): ${line}`);
  }
});

test('structured channel messages fill chat without changing terminal output', () => {
  const previous = {
    WebSocket: globalThis.WebSocket,
    fetch: globalThis.fetch,
    location: globalThis.location,
  };
  class FakeWebSocket {
    static OPEN = 1;
    constructor() { this.readyState = FakeWebSocket.OPEN; FakeWebSocket.latest = this; }
    send() {}
    close() {}
  }
  const children = [];
  const chatMessages = {
    append: node => children.push(node),
    replaceChildren: () => { children.length = 0; },
    get childElementCount() { return children.length; },
    get firstElementChild() { return { remove: () => children.shift() }; },
  };
  const classes = new Set();
  const chatEmpty = { classList: {
    add: name => classes.add(name),
    remove: name => classes.delete(name),
  } };
  const nodes = { 'chat-messages': chatMessages, 'chat-empty': chatEmpty };
  const doc = {
    getElementById: id => nodes[id] || null,
    querySelector: () => null,
    querySelectorAll: () => [],
    createElement: tag => ({ tag, append(...parts) { this.parts = parts; } }),
    createTextNode: text => ({ text }),
  };
  const writes = [];
  const terminal = { write: text => writes.push(text), writeln: text => writes.push(text), onData() {}, cols: 80 };
  globalThis.WebSocket = FakeWebSocket;
  globalThis.fetch = async () => ({ ok: true, json: async () => ({}) });
  globalThis.location = { search: '', protocol: 'https:', host: 'darkpawns.org' };
  try {
    const client = createMudClient({ terminal, doc });
    const socket = FakeWebSocket.latest;
    const before = writes.join('');
    socket.onmessage({ data: JSON.stringify({ type: 'gmcp', data: {
      package: 'Comm.Channel.Text',
      json: JSON.stringify({ channel: 'say', talker: 'Walker', text: 'Walker says hi' }),
    } }) });
    assert.equal(children.length, 1);
    assert.equal(children[0].parts[0].textContent, 'say');
    assert.equal(children[0].parts[1].text, ' Walker says hi');
    assert.equal(writes.join(''), before);
    assert.equal(classes.has('hidden'), true);
    socket.onclose();
    assert.equal(children.length, 0);
    assert.equal(classes.has('hidden'), false);
    client.disconnect();
  } finally {
    globalThis.WebSocket = previous.WebSocket;
    globalThis.fetch = previous.fetch;
    globalThis.location = previous.location;
  }
});

test('a failing dock handler never writes the protocol envelope to the terminal', async () => {
  const previous = {
    WebSocket: globalThis.WebSocket,
    fetch: globalThis.fetch,
    location: globalThis.location,
    consoleError: console.error,
  };
  class FakeWebSocket {
    static OPEN = 1;
    constructor() { this.readyState = FakeWebSocket.OPEN; FakeWebSocket.latest = this; }
    send() {}
    close() {}
  }
  globalThis.WebSocket = FakeWebSocket;
  globalThis.fetch = async () => ({ json: async () => ({}) });
  globalThis.location = { search: '', protocol: 'https:', host: 'darkpawns.org' };
  console.error = () => {};

  const writes = [];
  const terminal = {
    write: text => writes.push(text),
    writeln: text => writes.push(text + '\n'),
    onData: () => {},
    cols: 80,
  };
  // A chat panel whose DOM throws, standing in for any handler bug.
  const broken = { replaceChildren() {}, append() { throw new Error('boom'); } };
  const doc = {
    querySelector: () => null,
    querySelectorAll: () => [],
    getElementById: id => (id === 'chat-messages' ? broken : null),
    createElement: () => ({ append() {} }),
    createTextNode: text => text,
  };

  try {
    const client = createMudClient({ terminal, doc });
    const socket = FakeWebSocket.latest;
    socket.onopen();
    const frame = JSON.stringify({ type: 'gmcp', data: {
      package: 'Comm.Channel.Text',
      json: JSON.stringify({ channel: 'say', talker: 'Aiko', text: "Aiko says, 'hi'" }),
    } });
    socket.onmessage({ data: frame });
    assert.equal(writes.join('').includes('"type"'), false);
    assert.equal(writes.join('').includes('Comm.Channel.Text'), false);
    client.disconnect();
  } finally {
    globalThis.WebSocket = previous.WebSocket;
    globalThis.fetch = previous.fetch;
    globalThis.location = previous.location;
    console.error = previous.consoleError;
  }
});

test('Tab leaves the terminal instead of reaching the game', async () => {
  const previous = { WebSocket: globalThis.WebSocket, fetch: globalThis.fetch, location: globalThis.location };
  class FakeWebSocket {
    static OPEN = 1;
    constructor() { this.readyState = FakeWebSocket.OPEN; FakeWebSocket.latest = this; }
    send() {}
    close() {}
  }
  globalThis.WebSocket = FakeWebSocket;
  globalThis.fetch = async () => ({ json: async () => ({}) });
  globalThis.location = { search: '', protocol: 'https:', host: 'darkpawns.org' };
  let keyHandler;
  const terminal = {
    write() {}, writeln() {}, onData() {}, cols: 80,
    attachCustomKeyEventHandler(handler) { keyHandler = handler; },
  };
  const doc = { querySelector: () => null, querySelectorAll: () => [], getElementById: () => null };
  try {
    const client = createMudClient({ terminal, doc });
    assert.equal(typeof keyHandler, 'function');
    // false: xterm leaves the event to the browser, which moves focus.
    assert.equal(keyHandler({ key: 'Tab', shiftKey: false }), false);
    assert.equal(keyHandler({ key: 'Tab', shiftKey: true }), false);
    assert.equal(keyHandler({ key: 'a' }), true);
    assert.equal(keyHandler({ key: 'Enter' }), true);
    client.disconnect();
  } finally {
    globalThis.WebSocket = previous.WebSocket;
    globalThis.fetch = previous.fetch;
    globalThis.location = previous.location;
  }
});

test('a host query parameter cannot redirect the WebSocket away from the current origin', () => {
  const previous = { WebSocket: globalThis.WebSocket, fetch: globalThis.fetch, location: globalThis.location };
  class FakeWebSocket {
    static OPEN = 1;
    constructor(url) {
      this.url = url;
      this.readyState = FakeWebSocket.OPEN;
      FakeWebSocket.latest = this;
    }
    send() {}
    close() {}
  }
  globalThis.WebSocket = FakeWebSocket;
  globalThis.fetch = async () => ({ json: async () => ({}) });
  globalThis.location = {
    search: '?host=wss://example.invalid/',
    protocol: 'https:',
    host: 'darkpawns.org',
  };
  const terminal = { write() {}, writeln() {}, onData() {}, cols: 80 };
  const doc = { querySelector: () => null, querySelectorAll: () => [], getElementById: () => null };
  try {
    const client = createMudClient({ terminal, doc });
    assert.equal(FakeWebSocket.latest.url, 'wss://darkpawns.org/ws');
    client.disconnect();

    const explicit = createMudClient({ terminal, doc, wsUrl: 'ws://127.0.0.1:4350/ws' });
    assert.equal(FakeWebSocket.latest.url, 'ws://127.0.0.1:4350/ws');
    explicit.disconnect();
  } finally {
    globalThis.WebSocket = previous.WebSocket;
    globalThis.fetch = previous.fetch;
    globalThis.location = previous.location;
  }
});

test('arrow and function keys never type into the command', () => {
  const previous = { WebSocket: globalThis.WebSocket, location: globalThis.location };
  const sent = [];
  class FakeWebSocket {
    static OPEN = 1;
    constructor() { this.readyState = FakeWebSocket.OPEN; FakeWebSocket.latest = this; }
    send(message) { sent.push(JSON.parse(message)); }
    close() {}
  }
  globalThis.WebSocket = FakeWebSocket;
  globalThis.location = { search: '', protocol: 'https:', host: 'darkpawns.org' };
  let input;
  const terminal = { write() {}, writeln() {}, onData: (callback) => { input = callback; }, cols: 80 };
  const doc = { querySelector: () => null, querySelectorAll: () => [], getElementById: () => null };
  try {
    const client = createMudClient({ terminal, doc });
    FakeWebSocket.latest.onopen();
    for (const data of ['l', '\x1b[A', 'o', '\x1b[1;5C', 'o', '\x1bOP', 'k', '\x1b[3~', '\r']) input(data);
    assert.deepEqual(sent.at(-1), { type: 'line', data: { line: 'look' } });
    client.disconnect();
  } finally {
    globalThis.WebSocket = previous.WebSocket;
    globalThis.location = previous.location;
  }
});

test('announceConnection: false keeps connection notes out of the terminal', () => {
  const previous = { WebSocket: globalThis.WebSocket, location: globalThis.location };
  class FakeWebSocket {
    static OPEN = 1;
    constructor() { this.readyState = FakeWebSocket.OPEN; FakeWebSocket.latest = this; }
    send() {}
    close() {}
  }
  globalThis.WebSocket = FakeWebSocket;
  globalThis.location = { search: '', protocol: 'https:', host: 'darkpawns.org' };
  const doc = { querySelector: () => null, querySelectorAll: () => [], getElementById: () => null };
  const run = (options) => {
    const lines = [];
    const client = createMudClient({ terminal: { write() {}, writeln: (line) => lines.push(line), onData() {}, cols: 80 }, doc, ...options });
    FakeWebSocket.latest.onopen();
    client.disconnect();
    return lines.join('\n');
  };
  try {
    assert.match(run({}), /Connecting to wss:\/\/darkpawns\.org\/ws[\s\S]*Connected\./);
    assert.equal(run({ announceConnection: false }), '');
  } finally {
    globalThis.WebSocket = previous.WebSocket;
    globalThis.location = previous.location;
  }
});

test('reflowNarrowProse rejoins hand-broken room text and leaves everything else alone', () => {
  const room = [
    '   This vestibule is perfectly circular, with four marble columns supporting',
    'the arched ceiling high above your head.  The floor here is made of perfect,',
    'veinless white marble and inlaid with obsidian rings, forming a pattern of',
    'concentric circles on the floor.  Ornate marble arches lead north, south,',
    'and east.',
    '[ Exits: north east south ]',
  ].join('\r\n');
  const joined = reflowNarrowProse(room, 45).split('\r\n');
  assert.equal(joined.length, 2);
  assert.match(joined[0], /supporting the arched .* a pattern of concentric .* south, and east\.$/);
  // No character is lost: only line breaks become spaces.
  assert.equal(joined.join(' ').replace(/\s+/g, ' '), room.replace(/\s+/g, ' '));
  assert.equal(reflowNarrowProse(room, 80), room);

  // A colored word later in the next line doesn't stop the join.
  assert.equal(
    reflowNarrowProse('intrepid mortals who came before you.  A spiral staircase leads down\r\nto another part of this room.  There is a \x1b[1msign\x1b[0m here.', 45),
    'intrepid mortals who came before you.  A spiral staircase leads down to another part of this room.  There is a \x1b[1msign\x1b[0m here.',
  );

  const long = 'x'.repeat(66);
  for (const kept of [
    // a prompt, then the next line of output
    `398H 269M 216V Ghostwheel:(awful) Ying:(quite a few wounds) > headbutt\r\nYou bang heads with Ghostwheel, leaving it dazed!`,
    // two spoken lines
    `Kiljaeden tells the group, 'tell me when you are ready for ghostwheel'\r\nJyan says, 'get all'`,
    // chat history
    `Crowley: But unless he pickes the exact number again hatsumi has it on the dot\r\nJyan: boo`,
    // two finished sentences, columns, color, indentation, a short line
    `${long} blood!\r\nLady Amber punches Jamaro very hard.`,
    `sword                 dagger                shield                 helmet\r\nboots                 cloak                 ring                   belt`,
    `${long}\r\n\x1b[33mNimos is standing here.\x1b[0m`,
    `${long}\r\n   An indented paragraph starts here.`,
    `You are standing.\r\nYou are hungry.`,
  ]) assert.equal(reflowNarrowProse(kept, 45), kept);
});

// The main menu and the background story, as the server frames them
// (pkg/session/menu.go choice 3; frames captured from a running server).
const MENU = {
  text: '\n\rWelcome to Dark Pawns!\n\r0) Exit from Dark Pawns.\n\r1) Enter the game.\r\n' +
    '2) Enter description.\r\n3) Read the background story.\r\n4) Change password.\r\n' +
    '5) Delete this character.\r\n\r\n   Make your choice: ',
  entry: true,
};
const STORY_PAGE_1 = { text: [
  '',
  '  The gods have always been, and always will be. And having free will, given ',
  'to them by Chaos, they created on their own, and brought forth likenesses, ',
  'who strive to become as gods, and join them in their omnipotence.',
  '  Like a great game of chess, the world has become a board filled with bishops',
  'and kings, stately queens, white knights and dark pawns striving to rise ',
  'through the ranks into godhood.',
  '  The races of the world have become holed up in their cities and towns, hiding',
  'behind mortar walls and fending off the forces of nature (and other races) with',
  'cold steel and blood spilt by the persuasion of gold. Outside those thick walls',
  'that enable "civilised" persons to sleep so well lies an untamed land, some',
  'parts still ruled by the power of fangs, claws, and magick. The other parts',
  'of the savage land are not ruled at all; twisted and warped by forgotten arts',
  "into a vision that would make any sane man's nightmare seem like a pleasant",
  'summer daydream.',
  '  Beware the unseen, adventurer. The power is there, cloaked in a forgotten',
  "tomb or a dragon's hoard, but it is there. But beware.",
  '-"The letter of Friar Drake to the cities of Kir-Oshi, Kir Drax\'in, and Haven",',
  '',
].join('\r\n') };
const STORY_PAGE_2 = { text: ' circa 185\r\n' };
const PAGER_HELP = { text: 'Valid commands while paging are RETURN, Q, R, B, or a numeric value.\r\n' };
const OLD_PASSWORD = { text: '\r\nEnter your old password: ', entry: true, secret: true };

function withMenuClient(run) {
  const previous = { WebSocket: globalThis.WebSocket, location: globalThis.location };
  class FakeWebSocket {
    static OPEN = 1;
    constructor() { this.readyState = FakeWebSocket.OPEN; this.sent = []; FakeWebSocket.latest = this; }
    send(message) { this.sent.push(JSON.parse(message)); }
    close() {}
  }
  globalThis.WebSocket = FakeWebSocket;
  globalThis.location = { search: '', protocol: 'https:', host: 'darkpawns.org' };
  const writes = [];
  let type;
  const terminal = {
    write: text => writes.push(text),
    writeln: text => writes.push(text + '\n'),
    onData: callback => { type = callback; },
    cols: 80,
  };
  const doc = { querySelector: () => null, querySelectorAll: () => [], getElementById: () => null };
  try {
    const client = createMudClient({ terminal, doc });
    const socket = FakeWebSocket.latest;
    socket.onopen();
    const receive = data => socket.onmessage({ data: JSON.stringify({ type: 'out', data }) });
    receive(MENU);
    run({
      type,
      receive,
      lines: () => socket.sent.filter(m => m.type === 'line').map(m => m.data.line),
      screen: () => writes.join(''),
    });
    client.disconnect();
  } finally {
    globalThis.WebSocket = previous.WebSocket;
    globalThis.location = previous.location;
  }
}

test('the background story can be read through and leads back to a working menu', () => {
  withMenuClient(({ type, receive, lines }) => {
    type('3\r');
    receive(STORY_PAGE_1);
    type('\r');
    assert.deepEqual(lines(), ['3', '']);
    receive(STORY_PAGE_2);
    type('\r');
    assert.deepEqual(lines(), ['3', '', '']);
    receive(MENU);
    type('1\r');
    assert.deepEqual(lines(), ['3', '', '', '1']);
  });
});

test('quitting the story before its last page does not wait for a reply that never comes', () => {
  withMenuClient(({ type, receive, lines }) => {
    type('3\r');
    receive(STORY_PAGE_1);
    type('zz\r');
    receive(PAGER_HELP);
    type('q\r'); // The server says nothing.
    type('\r');
    assert.deepEqual(lines(), ['3', 'zz', 'q', '']);
    receive(MENU);
    type('1\r');
    assert.deepEqual(lines(), ['3', 'zz', 'q', '', '1']);
  });
});

test('a password pasted behind the story is held until the secret prompt', () => {
  // [pasted lines, replies in order; null where the server says nothing]
  const paths = [
    [['3', '', '', '4'], [STORY_PAGE_1, STORY_PAGE_2, MENU]],
    [['3', 'q', '', '4'], [STORY_PAGE_1, null, MENU]],
    [['3', '', 'q', '4'], [STORY_PAGE_1, STORY_PAGE_2, MENU]],
  ];
  for (const [pasted, replies] of paths) {
    withMenuClient(({ type, receive, lines, screen }) => {
      type([...pasted, 'hunter2'].join('\r') + '\r');
      for (const reply of replies) {
        if (reply) receive(reply);
      }
      assert.deepEqual(lines(), pasted);
      assert.equal(screen().includes('hunter2'), false);
      receive(OLD_PASSWORD);
      assert.deepEqual(lines(), [...pasted, 'hunter2']);
      assert.equal(screen().includes('hunter2'), false);
    });
  }
});

test('plain frames elsewhere at the menu never release typeahead', () => {
  withMenuClient(({ type, receive, lines, screen }) => {
    // A wrong password on the first try, with more pasted behind it.
    type('4\rwrong\r4\rhunter2\r');
    receive(OLD_PASSWORD);
    receive({ text: '\r\n\r\nIncorrect password.\r\n' });
    assert.deepEqual(lines(), ['4', 'wrong']);
    receive(MENU);
    receive({ text: '\r\n' });
    assert.deepEqual(lines(), ['4', 'wrong', '4']);
    assert.equal(screen().includes('hunter2'), false);
    receive(OLD_PASSWORD);
    assert.deepEqual(lines(), ['4', 'wrong', '4', 'hunter2']);
    assert.equal(screen().includes('hunter2'), false);
  });
});
