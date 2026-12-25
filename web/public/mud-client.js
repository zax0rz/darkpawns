// The one MUD client. Three surfaces speak this protocol — the self-host splash
// (web/public), the /play page on darkpawns.org, and the admin console's
// Terminal — and until 2026-09-17 each carried its own implementation of it.
// They had drifted apart in both directions, and each had a defect the other
// two did not:
//
//   splash   rendered `state` into the terminal as invented prose, so every
//            room appeared twice: once as the game wrote it, once paraphrased
//   admin    displayed char_create prompts but never sent char_input, so
//            character creation could not be completed there at all
//   all three dropped `prompt` and `token_refresh`, which the server sends
//
// Terminal construction stays with the host: the three run different xterm
// versions and mount differently (a DOM id here, a React ref there), and that
// difference is legitimate. What must not differ — the wire protocol, the
// login and character-creation state machine, typeahead, and secret masking —
// lives here and is written once.
//
// This file is served verbatim to the splash, which has no build step, so it
// must stay plain ESM with no bare-specifier imports. The two bundled hosts
// import it by relative path.
//
// Panels are optional. A host that provides its own dock (like /play) attaches
// through callbacks (`onGMCP`, `onOut`, `onPlayerState`, `onStatus`); one that
// does not (splash, admin) gets the terminal and optional status bar alone.

// Vitals thresholds. Exported because the admin console renders its status bar
// as React components and so cannot use the DOM writers below — without a
// shared definition the two would drift, which is the failure this file exists
// to end. The bands are the same ones the bars have always used.
export function pct(cur, max) {
  return max > 0 ? Math.round((cur / max) * 100) : 0;
}

export function hpColor(p) {
  if (p > 75) return '#4a8a4a';
  if (p > 25) return '#b8960a';
  return '#8b0000';
}

export function manaColor(p) {
  if (p > 75) return '#3a6a9a';
  if (p > 25) return '#2a5a7a';
  return '#1a3a5a';
}

export function moveColor(p) {
  if (p > 75) return '#6a8a3a';
  if (p > 25) return '#8a7a2a';
  return '#5a4a1a';
}

// ── Narrow-screen client-side display wrapping ──
// The server always emits canonical C-faithful bytes. Only when a host opts in
// (`wrapNarrow: true`) and the terminal is narrower than 76 columns, we break
// individual lines that exceed `cols` at spaces (or at the edge for spaceless
// tokens), never joining lines and never counting ANSI CSI escapes toward width.
const NARROW_MAX_COLS = 76;

function skipANSICSI(s, start) {
  if (start + 1 >= s.length || s.charCodeAt(start) !== 0x1b || s.charCodeAt(start + 1) !== 0x5b) {
    return start;
  }
  let i = start + 2;
  while (i < s.length) {
    const code = s.charCodeAt(i);
    i += 1;
    if (code >= 0x40 && code <= 0x7e) return i;
  }
  return start;
}

function visibleWidthANSI(s) {
  let width = 0;
  for (let i = 0; i < s.length;) {
    if (s.charCodeAt(i) === 0x1b) {
      const end = skipANSICSI(s, i);
      if (end > i) {
        i = end;
        continue;
      }
    }
    i += 1;
    width += 1;
  }
  return width;
}

function splitLongTokenANSI(tok, cols) {
  const pieces = [];
  let cur = '';
  let vis = 0;
  for (let i = 0; i < tok.length;) {
    if (tok.charCodeAt(i) === 0x1b) {
      const end = skipANSICSI(tok, i);
      if (end > i) {
        cur += tok.slice(i, end);
        i = end;
        continue;
      }
    }
    if (vis >= cols) {
      pieces.push(cur);
      cur = '';
      vis = 0;
    }
    cur += tok[i];
    i += 1;
    vis += 1;
  }
  if (cur.length > 0) pieces.push(cur);
  return pieces;
}

function wrapSingleLineANSI(line, cols) {
  let indentLen = 0;
  while (indentLen < line.length && line[indentLen] === ' ') indentLen += 1;
  const indent = indentLen < cols - 4 ? line.slice(0, indentLen) : '';
  const body = indent ? line.slice(indentLen) : line;

  const tokens = [];
  for (let i = 0; i < body.length;) {
    if (body[i] === ' ' || body[i] === '\t') {
      const start = i;
      while (i < body.length && (body[i] === ' ' || body[i] === '\t')) i += 1;
      tokens.push({ text: body.slice(start, i), isSpace: true, width: i - start });
      continue;
    }
    const start = i;
    let vis = 0;
    while (i < body.length && body[i] !== ' ' && body[i] !== '\t') {
      if (body.charCodeAt(i) === 0x1b) {
        const end = skipANSICSI(body, i);
        if (end > i) {
          i = end;
          continue;
        }
      }
      i += 1;
      vis += 1;
    }
    tokens.push({ text: body.slice(start, i), isSpace: false, width: vis });
  }

  const out = [];
  let cur = indent;
  let curWidth = indent.length;
  let pendingSpace = null;

  for (const tok of tokens) {
    if (tok.isSpace) {
      if (curWidth > 0 && (out.length > 0 || curWidth > indent.length)) {
        pendingSpace = tok;
      }
      continue;
    }
    if (tok.width === 0) {
      if (pendingSpace) {
        cur += pendingSpace.text;
        curWidth += pendingSpace.width;
        pendingSpace = null;
      }
      cur += tok.text;
      continue;
    }
    const lineHasContent = curWidth > 0 && (out.length > 0 || curWidth > indent.length);
    const needed = tok.width + (pendingSpace ? pendingSpace.width : 0);
    if (lineHasContent && curWidth + needed > cols) {
      out.push(cur);
      cur = '';
      curWidth = 0;
      pendingSpace = null;
    }
    if (tok.width > cols && curWidth === 0) {
      const pieces = splitLongTokenANSI(tok.text, cols);
      for (let p = 0; p < pieces.length - 1; p += 1) {
        out.push(pieces[p]);
      }
      cur = pieces[pieces.length - 1] || '';
      curWidth = visibleWidthANSI(cur);
      continue;
    }
    if (pendingSpace) {
      cur += pendingSpace.text;
      curWidth += pendingSpace.width;
      pendingSpace = null;
    }
    cur += tok.text;
    curWidth += tok.width;
  }

  if (cur.length > 0 || out.length === 0) out.push(cur);
  return out;
}

const WIDE_GREETING_RE =
  /[ ]{9}\(_____\)[ ]{11}\(_\)[ ]{4}\(_____\)\r?\n[\s\S]*?H\. Staerfeldt, M\. Seifert, and S\. Hammer/;

const COMPACT_GREETING_BLOCK =
  ' .***.                            .***.\r\n' +
  ' ~~~~~      D A R K  P A W N S    ~~~~~\r\n\r\n' +
  '  Based on CircleMUD 3.0 created by J.\r\n' +
  ' Elson and DikuMUD Gamma 0.0 created by\r\n' +
  ' K. Nyboe, T. Madsen, H. Staerfeldt, M.\r\n' +
  '         Seifert, and S. Hammer';

/**
 * Swap the 75-column ASCII art login banner for a 40-column version on narrow
 * screens while preserving the server's pwipe/operator line and name prompt.
 */
export function compactNarrowGreeting(text, cols) {
  if (!text || !cols || cols < 1 || cols >= NARROW_MAX_COLS) return text;
  if (!WIDE_GREETING_RE.test(text)) return text;
  return text.replace(WIDE_GREETING_RE, COMPACT_GREETING_BLOCK);
}

/**
 * Wrap only lines wider than `cols` at spaces (or at the edge for spaceless
 * tokens), never joining lines and never counting ANSI CSI codes toward width.
 * Latin-1 characters are preserved byte-for-byte.
 */
export function wrapNarrowOutput(text, cols) {
  if (!text || !cols || cols < 1 || cols >= NARROW_MAX_COLS) return text;
  const eol = text.includes('\r\n') ? '\r\n' : '\n';
  const parts = text.split(/(\r\n|\n)/);
  let out = '';
  for (let i = 0; i < parts.length; i += 1) {
    const part = parts[i];
    if (i % 2 === 1) {
      out += part;
      continue;
    }
    if (visibleWidthANSI(part) <= cols) {
      out += part;
    } else {
      out += wrapSingleLineANSI(part, cols).join(eol);
    }
  }
  return out;
}

// The game's prose was broken by hand at about 75 columns. Wrapping those lines
// again on a phone leaves a stray word or two after every full line. This joins
// a line to the next only where the break was plainly a forced one: a long line
// that stops mid-sentence, followed by an unindented word that would not have
// fitted. Anything with columns, a prompt, speech, a next line that opens in color, or
// punctuation at the break stays as the server sent it.
const PROSE_WIDTH = 66;
const PROSE_MAX_WIDTH = 85;
const PROMPT_RE = /\d+H \d+M \d+V/;
const COLUMNS_RE = /\S {3,}\S/;

function isForcedBreak(line, next) {
  if (!/^[A-Za-z'"(]/.test(next) || /^\S+: /.test(next)) return false;
  const text = line.replace(/\x1b\[[0-9;?]*[ -/]*[@-~]/g, '').trimEnd();
  if (text.length > PROSE_MAX_WIDTH || !/[A-Za-z0-9,-]$/.test(text)) return false;
  if (PROMPT_RE.test(text) || COLUMNS_RE.test(text) || COLUMNS_RE.test(next)) return false;
  return text.length + 1 + next.split(' ', 1)[0].length >= PROSE_WIDTH;
}

/** Rejoin hand-broken prose on narrow terminals, ready for wrapNarrowOutput. */
export function reflowNarrowProse(text, cols) {
  if (!text || !cols || cols < 1 || cols >= NARROW_MAX_COLS) return text;
  const parts = text.split(/(\r\n|\n)/);
  let out = parts[0];
  for (let i = 1; i < parts.length; i += 2) {
    const next = parts[i + 1];
    out = isForcedBreak(parts[i - 1], next) ? out.trimEnd() + ' ' + next : out + parts[i] + next;
  }
  return out;
}

// The server's pager breaks text after 22 lines of 78 columns (pkg/session/
// pager.go, C's next_page). A page that fills all 22 has another after it.
const PAGE_LINES = 22;
const PAGE_COLS = 78;

function fillsPage(text) {
  let line = 1;
  let col = 1;
  for (const c of text.replace(/\x1b[^m]*m/g, '')) {
    if (c === '\r') {
      col = 1;
    } else if (c === '\n' || col > PAGE_COLS) {
      col = 1;
      line += 1;
    } else {
      col += 1;
    }
  }
  return line > PAGE_LINES;
}

/**
 * Attach a Dark Pawns client to a terminal.
 *
 * @param {object}   options
 * @param {object}   options.terminal      an opened xterm Terminal, owned by the host
 * @param {string}   [options.wsUrl]       defaults to /ws on the current origin
 * @param {Document} [options.doc]         document to query for optional panels
 * @param {boolean}  [options.wrapNarrow]  opt-in: wrap over-wide lines in the browser below 76 cols
 * @returns {{ connect: () => void, disconnect: () => void, sendLine: (line: string) => void, isInGame: () => boolean }}
 */
export function createMudClient(options) {
  'use strict';

  const term = options.terminal;
  const doc = options.doc || document;
  const proto = location.protocol === 'https:' ? 'wss:' : 'ws:';
  const wsUrl = options.wsUrl || `${proto}//${location.host}/ws`;
  const wrapNarrow = Boolean(options.wrapNarrow);
  const announce = options.announceConnection !== false;

  // Every one of these is optional. The splash has the connection chrome and
  // the status bar; the admin Terminal has neither; /play drives its own dock
  // through callbacks. Absent elements simply mean that feature does not render.
  const statusEl = doc.querySelector('.conn-status');
  const reconnectBtn = doc.getElementById('reconnect-btn');
  const statusBar = doc.getElementById('status-bar');
  const chatMessages = doc.getElementById('chat-messages');
  const chatEmpty = doc.getElementById('chat-empty');
  let inputBuffer = '';
  let ws;

  function clearChat() {
    if (chatMessages) chatMessages.replaceChildren();
    if (chatEmpty) chatEmpty.classList.remove('hidden');
  }

  // ── Status Bar State ──
  const playerState = {
    health: 0, maxHealth: 0,
    mana: 0, maxMana: 0,
    move: 0, maxMove: 0,
    level: 0, gold: 0,
    name: '', race: '', className: '',
    roomVnum: 0,
  };

  function updateBar(id, cur, max, colorFn) {
    const bar = doc.getElementById(id);
    if (!bar) return;
    const p = pct(cur, max);
    bar.style.width = (max > 0 ? p : 0) + '%';
    bar.style.backgroundColor = colorFn(p);
  }

  function updateStatusBar() {
    // Fires before the DOM guard below. Hosts that render their own status
    // bar (admin console, /play) take vitals through this hook.
    if (typeof options.onPlayerState === 'function') {
      options.onPlayerState(Object.assign({}, playerState));
    }
    if (!statusBar) return;
    const identity = doc.getElementById('character-identity');
    if (identity) identity.textContent = [playerState.name, playerState.race, playerState.className].filter(Boolean).join(' · ');
    updateBar('hp-bar', playerState.health, playerState.maxHealth, hpColor);
    const hpText = doc.getElementById('hp-text');
    if (hpText) hpText.textContent = playerState.maxHealth > 0 ? `${playerState.health}/${playerState.maxHealth}` : '—';

    updateBar('mana-bar', playerState.mana, playerState.maxMana, manaColor);
    const manaText = doc.getElementById('mana-text');
    if (manaText) manaText.textContent = playerState.maxMana > 0 ? `${playerState.mana}/${playerState.maxMana}` : '—';

    updateBar('move-bar', playerState.move, playerState.maxMove, moveColor);
    const moveText = doc.getElementById('move-text');
    if (moveText) moveText.textContent = playerState.maxMove > 0 ? `${playerState.move}/${playerState.maxMove}` : '—';

    const lvlInfo = doc.getElementById('level-info');
    if (lvlInfo) lvlInfo.textContent = playerState.level > 0 ? `Lv ${playerState.level}` : 'Lv —';

    const goldInfo = doc.getElementById('gold-info');
    if (goldInfo) goldInfo.textContent = playerState.gold > 0 ? `Gold ${playerState.gold}` : 'Gold —';

    if (playerState.maxHealth > 0) {
      statusBar.classList.remove('hidden');
    }
  }

  function handleGMCPMessage(data) {
    if (!data || typeof data.package !== 'string') return;
    let payload = null;
    try {
      payload = JSON.parse(data.json);
    } catch {
      return;
    }

    if (data.package === 'Char.Vitals' && payload) {
      if (typeof payload.hp === 'number') playerState.health = payload.hp;
      if (typeof payload.maxhp === 'number') playerState.maxHealth = payload.maxhp;
      if (typeof payload.mp === 'number') playerState.mana = payload.mp;
      if (typeof payload.maxmp === 'number') playerState.maxMana = payload.maxmp;
      if (typeof payload.mv === 'number') playerState.move = payload.mv;
      if (typeof payload.maxmv === 'number') playerState.maxMove = payload.maxmv;
      updateStatusBar();
    } else if (data.package === 'Char.Status' && payload) {
      if (typeof payload.name === 'string') playerState.name = payload.name;
      if (typeof payload.level === 'number') playerState.level = payload.level;
      if (typeof payload.race === 'string') playerState.race = payload.race;
      if (typeof payload.class === 'string') playerState.className = payload.class;
      if (typeof payload.gold === 'number') playerState.gold = payload.gold;
      updateStatusBar();
    } else if (data.package === 'Room.Info' && payload && Number.isInteger(payload.num)) {
      playerState.roomVnum = payload.num;
    }

    if (typeof options.onGMCP === 'function') {
      options.onGMCP(data.package, payload);
      return;
    }

    if (!chatMessages || data.package !== 'Comm.Channel.Text') return;
    if (!payload || typeof payload.text !== 'string' || typeof payload.channel !== 'string') return;
    const item = doc.createElement('li');
    const label = doc.createElement('small');
    label.textContent = payload.channel;
    item.append(label, doc.createTextNode(' ' + payload.text));
    const following = chatMessages.scrollHeight - chatMessages.scrollTop - chatMessages.clientHeight < 24;
    chatMessages.append(item);
    while (chatMessages.childElementCount > 80) chatMessages.firstElementChild.remove();
    if (following) chatMessages.scrollTop = chatMessages.scrollHeight;
    if (chatEmpty) chatEmpty.classList.add('hidden');
  }

  function handleStateMsg(data) {
    if (!data || !data.player) return;
    const p = data.player;
    if (p.name !== undefined) playerState.name = p.name;
    if (p.race !== undefined) playerState.race = p.race;
    if (p.class !== undefined) playerState.className = p.class;
    playerState.health = p.health || 0;
    playerState.maxHealth = p.max_health || 0;
    playerState.level = p.level || 0;
    if (p.mana !== undefined) playerState.mana = p.mana;
    if (p.max_mana !== undefined) playerState.maxMana = p.max_mana;
    if (p.move !== undefined) playerState.move = p.move;
    if (p.max_move !== undefined) playerState.maxMove = p.max_move;
    if (p.gold !== undefined) playerState.gold = p.gold;
    if (data.room && data.room.vnum) {
      playerState.roomVnum = data.room.vnum;
    }
    const connectPanel = doc.getElementById('sidebar-connect-panel');
    if (connectPanel && data.room) connectPanel.classList.add('hidden');
    updateStatusBar();
  }

  function handleVarsMsg(data) {
    if (!data) return;

    const connectPanel = doc.getElementById('sidebar-connect-panel');
    if (connectPanel) connectPanel.classList.add('hidden');

    if (data.HEALTH !== undefined) playerState.health = data.HEALTH;
    if (data.MAX_HEALTH !== undefined) playerState.maxHealth = data.MAX_HEALTH;
    if (data.MANA !== undefined) playerState.mana = data.MANA;
    if (data.MAX_MANA !== undefined) playerState.maxMana = data.MAX_MANA;
    if (data.MOVE !== undefined) playerState.move = data.MOVE;
    if (data.MAX_MOVE !== undefined) playerState.maxMove = data.MAX_MOVE;
    if (data.LEVEL !== undefined) playerState.level = data.LEVEL;
    if (data.GOLD !== undefined) playerState.gold = data.GOLD;
    if (data.ROOM_VNUM !== undefined) playerState.roomVnum = data.ROOM_VNUM;
    updateStatusBar();
  }

  // The server drives the terminal (DP-1320): it sends the greeting, every
  // prompt and every line of output as the bytes telnet would write, and it
  // routes each typed line the way telnet does. The client echoes what the
  // player types, as a telnet client does, and never echoes a secret.
  //
  // inGame is true once a command prompt has arrived and false again at the
  // next login or menu prompt. Outside the game, typeahead waits for the
  // server's reply to each line, so a pasted name and password cannot echo
  // the password before the server has asked for it without echo.
  let inGame = false;
  let charInputSecret = false;
  let awaitingEntryReply = false;
  let queuedInput = '';

  // The main menu's background story is the one reply outside the game that
  // comes without an entry or prompt flag: the server pages it as plain text.
  // So while the story is being read, a plain frame answers the line. Nowhere
  // else may one do so, because the server also sends plain frames between a
  // password and its next question.
  let atMenu = false;
  let readingStory = false;
  let storyHasMore = false;

  // Record what a line sent outside the game must wait for.
  function awaitReplyTo(line) {
    if (inGame) return;
    awaitingEntryReply = true;
    if (atMenu) {
      atMenu = false;
      readingStory = /^[ \t]*3/.test(line);
      storyHasMore = false;
    } else if (readingStory && storyHasMore && /^\s*q/i.test(line)) {
      // Quitting before the last page gets no reply at all; the next line
      // brings the menu back. On the last page, q brings the menu itself.
      awaitingEntryReply = false;
      readingStory = false;
    }
  }

  function noteStoryFrame(text) {
    // The pager's complaint about an unknown command leaves the page as it was.
    if (!text.startsWith('Valid commands while paging')) storyHasMore = fillsPage(text);
  }

  function resetEntryWait() {
    awaitingEntryReply = false;
    atMenu = false;
    readingStory = false;
    storyHasMore = false;
  }

  // Server output waits while the terminal is unfitted. A terminal measured
  // before its box is laid out gets xterm's two-column minimum; text written
  // then wraps two characters to a line, and xterm cannot reflow the cursor's
  // line back when the fit arrives. Hosts refit on resize (ResizeObserver),
  // and the held text is written at the real width.
  const MIN_COLS = 20;
  let heldOutput = '';
  function formatForTerminal(text) {
    if (!wrapNarrow || typeof term.cols !== 'number' || term.cols < MIN_COLS || term.cols >= NARROW_MAX_COLS) {
      return text;
    }
    let formatted = !inGame ? compactNarrowGreeting(text, term.cols) : text;
    formatted = reflowNarrowProse(formatted, term.cols);
    formatted = wrapNarrowOutput(formatted, term.cols);
    return formatted;
  }

  function writeOutput(text) {
    if (typeof term.cols === 'number' && term.cols < MIN_COLS) {
      heldOutput += text;
      return;
    }
    if (heldOutput) {
      term.write(formatForTerminal(heldOutput));
      heldOutput = '';
    }
    if (text) {
      term.write(formatForTerminal(text));
    }
  }

  if (typeof term.onResize === 'function') {
    term.onResize(function () {
      if (heldOutput && term.cols >= MIN_COLS) writeOutput('');
    });
  }

  function setStatus(state) {
    if (statusEl) {
      statusEl.className = 'conn-status ' + state;
      const label = state === 'connected' ? 'Connected' : 'Disconnected';
      const slot = statusEl.querySelector('span:last-child');
      if (slot) slot.textContent = label;
    }
    if (reconnectBtn) {
      reconnectBtn.classList.toggle('visible', state === 'disconnected');
    }
    if (typeof options.onStatus === 'function') options.onStatus(state);
  }

  function connect() {
    setStatus('disconnected');
    if (announce) term.writeln('\x1b[2mConnecting to ' + wsUrl + '...\x1b[0m');
    try {
      ws = new WebSocket(wsUrl);
    } catch (e) {
      term.writeln('\x1b[31mConnection failed: ' + e.message + '\x1b[0m');
      return;
    }

    ws.onopen = function () {
      setStatus('connected');
      if (announce) term.writeln('\x1b[32mConnected.\x1b[0m\r\n');
      ws.send(JSON.stringify({ type: 'terminal' }));
      // The admin console already knows who is signed in, so it answers the
      // name prompt for them. The server still asks for the password.
      if (options.autoLogin) {
        queuedInput += options.autoLogin + '\r';
        drainInput();
      }
    };

    ws.onmessage = function (evt) {
      let msg;
      try {
        msg = JSON.parse(evt.data);
      } catch {
        term.write(evt.data);
        return;
      }
      try {
        if (msg.type === 'out') {
          const out = msg.data || {};
          writeOutput(out.text || '');
          const storyFrame = readingStory && !out.entry && !out.prompt && Boolean(out.text);
          if (out.entry) {
            inGame = false;
            charInputSecret = Boolean(out.secret);
          } else if (out.prompt) {
            inGame = true;
            charInputSecret = false;
          }
          if (typeof options.onOut === 'function') {
            options.onOut(out);
          }
          if (out.entry || out.prompt) {
            resetEntryWait();
            atMenu = Boolean(out.entry) && !out.secret && /Make your choice: $/.test(out.text || '');
            drainInput();
          } else if (storyFrame) {
            noteStoryFrame(out.text);
            awaitingEntryReply = false;
            drainInput();
          }
        } else if (msg.type === 'vars') {
          handleVarsMsg(msg.data);
        } else if (msg.type === 'state') {
          if (msg.data) {
            handleStateMsg(msg.data);
          }
        } else if (msg.type === 'gmcp') {
          handleGMCPMessage(msg.data);
        }
      } catch (err) {
        if (typeof console !== 'undefined' && console.error) {
          console.error('mud-client: message handler failed', msg && msg.type, err);
        }
      }
    };

    ws.onclose = function () {
      setStatus('disconnected');
      term.writeln('\x1b[31m\r\n--- Connection lost ---\x1b[0m');
      inGame = false;
      charInputSecret = false;
      resetEntryWait();
      queuedInput = '';
      inputBuffer = '';
      heldOutput = '';
      clearChat();
      if (statusBar) statusBar.classList.add('hidden');
      const connectPanel = doc.getElementById('sidebar-connect-panel');
      if (connectPanel) connectPanel.classList.remove('hidden');
    };

    ws.onerror = function () {
      term.writeln('\x1b[31m\r\nConnection error.\x1b[0m');
    };
  }

  // Tab and Shift+Tab move focus out of the terminal instead of reaching the
  // game (WCAG 2.1.2); the game's input is line mode and has no use for Tab.
  if (typeof term.attachCustomKeyEventHandler === 'function') {
    term.attachCustomKeyEventHandler(function (event) {
      return !(event.key === 'Tab' && !event.ctrlKey && !event.altKey && !event.metaKey);
    });
  }

  term.onData(function (data) {
    if (!ws || ws.readyState !== WebSocket.OPEN) return;
    // Arrow and function keys arrive as escape sequences. Input is line mode,
    // so drop them whole; dropping only ESC typed their tails into the command.
    queuedInput += data.replace(/\x1b(?:\[[0-9;?<=>]*[ -/]*[@-~]|O[ -~])/g, '').replace(/\r\n/g, '\r');
    drainInput();
  });

  function drainInput() {
    while (!awaitingEntryReply && queuedInput.length) {
      const character = queuedInput[0];
      queuedInput = queuedInput.slice(1);
      handleInputCharacter(character);
    }
  }

  function handleInputCharacter(data) {
    if (data === '\r' || data === '\n') {
      if (!charInputSecret) term.writeln('');
      const input = inputBuffer;
      inputBuffer = '';
      awaitReplyTo(input);
      ws.send(JSON.stringify({ type: 'line', data: { line: input } }));
    } else if (data === '\x7f' || data === '\b') {
      if (inputBuffer.length > 0) {
        inputBuffer = inputBuffer.slice(0, -1);
        if (!charInputSecret) {
          term.write('\b \b');
        }
      }
    } else if (data.charCodeAt(0) >= 32) {
      inputBuffer += data;
      if (!charInputSecret) {
        term.write(data);
      }
    }
  }

  function sendLine(line) {
    if (!ws || ws.readyState !== WebSocket.OPEN) return;
    const text = String(line ?? '').replace(/[\r\n]/g, '');
    if (!charInputSecret) {
      if (inputBuffer.length > 0) {
        term.write('\b \b'.repeat(inputBuffer.length));
        inputBuffer = '';
      }
      term.writeln(text);
    } else {
      inputBuffer = '';
    }
    awaitReplyTo(text);
    ws.send(JSON.stringify({ type: 'line', data: { line: text } }));
  }

  function resetSession() {
    inGame = false;
    charInputSecret = false;
    resetEntryWait();
    inputBuffer = '';
    queuedInput = '';
  }

  if (reconnectBtn) {
    reconnectBtn.addEventListener('click', function () {
      resetSession();
      connect();
    });
  }

  connect();

  return {
    connect: function () {
      resetSession();
      connect();
    },
    disconnect: function () {
      if (ws) {
        ws.onclose = null;
        ws.close();
        ws = null;
      }
      resetSession();
      clearChat();
    },
    sendLine: sendLine,
    isInGame: function () {
      return inGame;
    },
  };
}
