import { Terminal } from '@xterm/xterm';
import { FitAddon } from '@xterm/addon-fit';
import { createMudClient, pct, type MudConnectionState, type MudOutFrame, type MudPlayerState } from '../../../../web/public/mud-client.js';
import type { RoutesData } from '../../lib/routes/planner';
import { RoomPanel, type GMCPInfoRoom } from './room-panel';
import { ChatPanel, type ChannelLine } from './chat-panel';
import { DirectionsPanel } from './directions-panel';
import { Arrival, PASSWORD_MAX } from './arrival.ts';
import { ArrivalPanel } from './arrival-panel.ts';

const SCREEN_READER_KEY = 'dp.play.screenReader';
const PHONE_QUERY = '(max-width: 800px)';

function readScreenReaderPref(): boolean {
  try {
    return window.localStorage.getItem(SCREEN_READER_KEY) === 'on';
  } catch {
    return false;
  }
}

function saveScreenReaderPref(on: boolean) {
  try {
    window.localStorage.setItem(SCREEN_READER_KEY, on ? 'on' : 'off');
  } catch {
    // Storage unavailable; keep choice for this visit.
  }
}

export function initPlayApp() {
  const app = document.getElementById('play-app');
  if (!app) return;
  const root: HTMLElement = app;

  const isPhone = () => window.matchMedia(PHONE_QUERY).matches;

  // Measure header height so the app fills 100dvh cleanly with no page scroll.
  const masthead = document.querySelector('.masthead');
  const syncHeaderHeight = () => {
    if (masthead) {
      document.documentElement.style.setProperty(
        '--masthead-h',
        `${Math.round(masthead.getBoundingClientRect().height)}px`,
      );
    }
  };
  syncHeaderHeight();
  if (masthead) new ResizeObserver(syncHeaderHeight).observe(masthead);

  // Build xterm using site CRT/ANSI tokens.
  const rootStyle = getComputedStyle(document.documentElement);
  const tok = (name: string) => rootStyle.getPropertyValue(name).trim();
  const term = new Terminal({
    screenReaderMode: readScreenReaderPref(),
    // The command line below takes all typing; the terminal only shows the game.
    disableStdin: true,
    cursorBlink: false,
    cursorInactiveStyle: 'none',
    convertEol: true,
    fontSize: isPhone() ? 12.5 : 15,
    fontFamily: tok('--font-mono'),
    theme: {
      background: tok('--crt'),
      foreground: tok('--crt-ink'),
      cursor: tok('--crt-cursor'),
      cursorAccent: tok('--crt'),
      selectionBackground: tok('--crt-select'),
      black: tok('--crt'),
      red: tok('--ansi-red'),
      green: tok('--ansi-green'),
      yellow: tok('--ansi-yellow'),
      blue: tok('--ansi-blue'),
      magenta: tok('--ansi-magenta'),
      cyan: tok('--ansi-cyan'),
      white: tok('--ansi-white'),
      brightBlack: tok('--crt-dim'),
      brightRed: tok('--ansi-red'),
      brightGreen: tok('--ansi-green'),
      brightYellow: tok('--ansi-yellow'),
      brightBlue: tok('--ansi-blue'),
      brightMagenta: tok('--ansi-magenta'),
      brightCyan: tok('--ansi-cyan'),
      brightWhite: tok('--ansi-white'),
    },
    minimumContrastRatio: 4.5,
  });

  const fit = new FitAddon();
  term.loadAddon(fit);
  const mount = document.getElementById('terminal-screen');
  if (!mount) return;
  term.open(mount);
  fit.fit();

  const refit = () => {
    const targetFont = isPhone() ? 12.5 : 15;
    if (term.options.fontSize !== targetFont) {
      term.options.fontSize = targetFont;
    }
    fit.fit();
  };
  new ResizeObserver(refit).observe(mount);
  window.matchMedia(PHONE_QUERY).addEventListener('change', refit);
  document.fonts?.ready.then(refit);

  // ── Character bar & connection controls ──
  const charIdentityGroup = document.getElementById('char-identity-group');
  const charNameEl = document.getElementById('char-name');
  const charMetaEl = document.getElementById('char-meta');
  const vitalsGroup = document.getElementById('vitals-group');
  const hpText = document.getElementById('hp-text');
  const hpBar = document.getElementById('hp-bar');
  const manaText = document.getElementById('mana-text');
  const manaBar = document.getElementById('mana-bar');
  const moveText = document.getElementById('move-text');
  const moveBar = document.getElementById('move-bar');
  const connStatusEl = document.getElementById('session-status');
  const connLabelEl = document.getElementById('conn-label');
  const screenReaderBtn = document.getElementById('screen-reader-btn');
  const quitBtn = document.getElementById('quit-btn');

  // Phone pinned vitals
  const phoneVitalsBar = document.getElementById('phone-vitals');
  const phoneCharName = document.getElementById('phone-char-name');
  const phoneHpText = document.getElementById('phone-hp-text');
  const phoneHpBar = document.getElementById('phone-hp-bar');
  const phoneManaText = document.getElementById('phone-mana-text');
  const phoneManaBar = document.getElementById('phone-mana-bar');
  const phoneMoveText = document.getElementById('phone-move-text');
  const phoneMoveBar = document.getElementById('phone-move-bar');

  // Room panel, shown once the character is in a room
  const roomPanelEl = document.getElementById('room-panel');

  // Desktop dock tabs (Chat / Directions)
  const dockTabChat = document.getElementById('dock-tab-chat');
  const dockTabDirections = document.getElementById('dock-tab-directions');
  const dockPanelChat = document.getElementById('dock-panel-chat');
  const dockPanelDirections = document.getElementById('dock-panel-directions');
  const dockChatBadge = document.getElementById('dock-chat-badge');

  // Phone bottom tabs (Game / Room / Directions / Chat)
  const phoneTabs = Array.from(document.querySelectorAll<HTMLButtonElement>('.phone-tabbar [data-phone-view]'));
  const phoneChatBadge = document.getElementById('phone-chat-badge');

  // Command line
  const cmdForm = document.getElementById('cmd-form') as HTMLFormElement;
  const cmdInput = document.getElementById('cmd-input') as HTMLInputElement;
  const cmdLabel = document.getElementById('cmd-label');
  const setCommandPrompt = (label: string, secret = false) => {
    cmdInput.type = secret ? 'password' : 'text';
    cmdInput.placeholder = label;
    if (cmdLabel) cmdLabel.textContent = label;
  };
  // On a phone, focusing the box opens the keyboard, so only a tap does that.
  const focusCommand = () => {
    if (!isPhone()) cmdInput.focus({ preventScroll: true });
  };

  // Arrival guide: explains each sign-in question and offers its answers
  const arrival = new Arrival();
  const arrivalEl = document.getElementById('arrival-guide')!;
  const arrivalIdentity = document.getElementById('arrival-identity');
  const arrivalName = document.getElementById('arrival-name');
  const arrivalDetail = document.getElementById('arrival-detail');
  const cmdHelp = document.getElementById('cmd-help');
  const cmdCount = document.getElementById('cmd-count');
  const cmdOver = document.getElementById('cmd-over');
  const arrivalPanel = new ArrivalPanel({
    root: arrivalEl,
    onSend: (value) => {
      if (!client || connState !== 'connected') return;
      answerArrival(value);
      client.sendLine(value);
      term.scrollToBottom();
      focusCommand();
    },
    onHide: () => {
      arrival.hide();
      showArrival();
      focusCommand();
    },
  });
  function showPasswordCount() {
    const choosing = arrival.choosingPassword();
    const over = cmdInput.value.length - PASSWORD_MAX;
    cmdHelp?.classList.toggle('hidden', !choosing);
    cmdInput.setAttribute('aria-describedby', choosing ? 'terminal-help cmd-help' : 'terminal-help');
    if (cmdCount) cmdCount.textContent = choosing && over <= 0 ? `${cmdInput.value.length} of ${PASSWORD_MAX}` : '';
    if (cmdOver) cmdOver.textContent = choosing && over > 0 ? `${over} too many` : '';
  }
  function answerArrival(value: string) {
    const before = arrival.step;
    arrival.answered(value);
    if (arrival.step === before) return;
    setCommandPrompt(arrival.label());
    showArrival();
  }
  function showArrival() {
    arrivalPanel.show(arrival.guide());
    const { name, detail } = arrival.summary();
    if (arrivalName) arrivalName.textContent = name;
    if (arrivalDetail) arrivalDetail.textContent = detail;
    arrivalIdentity?.classList.toggle('hidden', loggedIn);
    showPasswordCount();
  }
  cmdInput.addEventListener('input', showPasswordCount);
  // On a phone the side panel is another view, so the guide sits with the game.
  const placeArrival = () => {
    if (isPhone()) document.getElementById('conn-notice')?.before(arrivalEl);
    else roomPanelEl?.after(arrivalEl);
  };
  placeArrival();
  window.matchMedia(PHONE_QUERY).addEventListener('change', placeArrival);

  // Lost-connection notice and the phone's Options row
  const noticeText = document.getElementById('conn-notice-text');
  const noticeBtn = document.getElementById('conn-notice-btn');
  const phoneOptionsBtn = document.getElementById('phone-options-btn');
  const showNotice = (text: string) => {
    if (noticeText) noticeText.textContent = text;
    noticeText?.classList.toggle('hidden', !text);
    noticeBtn?.classList.toggle('hidden', !text);
    root.classList.toggle('offline', Boolean(text));
  };
  const setOptionsOpen = (open: boolean) => {
    root.classList.toggle('show-options', open);
    phoneOptionsBtn?.setAttribute('aria-expanded', open ? 'true' : 'false');
  };
  phoneOptionsBtn?.addEventListener('click', () => setOptionsOpen(!root.classList.contains('show-options')));

  let connState: MudConnectionState = 'disconnected';
  let desktopTab: 'chat' | 'directions' = 'chat';
  let phoneView: 'game' | 'room' | 'directions' | 'chat' = 'game';
  let loggedIn = false;
  const cmdHistory: string[] = [];
  let historyIndex = -1;
  let draft = '';
  // True from a connection attempt until it opens or fails.
  let opening = true;
  let attemptStarted = false;
  let lastName = '';
  let offerLastName = false;

  function syncChatVisibility() {
    const chatVisible = isPhone() ? phoneView === 'chat' : desktopTab === 'chat';
    chatPanel.setVisible(chatVisible);
  }

  function setDesktopTab(tab: 'chat' | 'directions') {
    desktopTab = tab;
    dockTabChat?.setAttribute('aria-selected', tab === 'chat' ? 'true' : 'false');
    dockTabDirections?.setAttribute('aria-selected', tab === 'directions' ? 'true' : 'false');
    dockPanelChat?.toggleAttribute('hidden', tab !== 'chat');
    dockPanelDirections?.toggleAttribute('hidden', tab !== 'directions');
    syncChatVisibility();
  }

  function setPhoneView(view: 'game' | 'room' | 'directions' | 'chat') {
    phoneView = view;
    root.dataset.phoneView = view;
    for (const btn of phoneTabs) {
      btn.setAttribute('aria-selected', btn.dataset.phoneView === view ? 'true' : 'false');
    }
    if (view === 'chat') setDesktopTab('chat');
    if (view === 'directions') setDesktopTab('directions');
    if (view === 'game') {
      requestAnimationFrame(refit);
    }
    syncChatVisibility();
  }

  function wireTablistKeyboard(buttons: (HTMLElement | null)[], activate: (index: number) => void) {
    const valid = buttons.filter((b): b is HTMLElement => Boolean(b));
    valid.forEach((btn, idx) => {
      btn.addEventListener('keydown', (e) => {
        let next = -1;
        if (e.key === 'ArrowRight') next = (idx + 1) % valid.length;
        else if (e.key === 'ArrowLeft') next = (idx - 1 + valid.length) % valid.length;
        else if (e.key === 'Home') next = 0;
        else if (e.key === 'End') next = valid.length - 1;
        if (next >= 0) {
          e.preventDefault();
          valid[next].focus();
          activate(next);
        }
      });
    });
  }

  dockTabChat?.addEventListener('click', () => setDesktopTab('chat'));
  dockTabDirections?.addEventListener('click', () => setDesktopTab('directions'));
  wireTablistKeyboard([dockTabChat, dockTabDirections], (i) => setDesktopTab(i === 0 ? 'chat' : 'directions'));

  phoneTabs.forEach((btn) => {
    btn.addEventListener('click', () => {
      const view = btn.dataset.phoneView as 'game' | 'room' | 'directions' | 'chat';
      if (view) setPhoneView(view);
    });
  });
  wireTablistKeyboard(phoneTabs, (i) => {
    const view = phoneTabs[i]?.dataset.phoneView as 'game' | 'room' | 'directions' | 'chat';
    if (view) setPhoneView(view);
  });

  // Screen reader toggle
  const showScreenReaderState = (on: boolean) => {
    if (!screenReaderBtn) return;
    screenReaderBtn.setAttribute('aria-pressed', on ? 'true' : 'false');
    screenReaderBtn.textContent = on ? 'Screen reader: on' : 'Screen reader: off';
  };
  showScreenReaderState(term.options.screenReaderMode === true);
  screenReaderBtn?.addEventListener('click', () => {
    const on = !term.options.screenReaderMode;
    term.options.screenReaderMode = on;
    saveScreenReaderPref(on);
    showScreenReaderState(on);
  });

  // Panels
  let client: ReturnType<typeof createMudClient> | undefined;

  const roomPanel = new RoomPanel({
    root: roomPanelEl!,
    onMove: (dir) => {
      client?.sendLine(dir);
      focusCommand();
    },
  });

  const chatPanel = new ChatPanel({
    chipsEl: document.getElementById('chat-chips')!,
    listEl: document.getElementById('chat-messages') as HTMLOListElement,
    emptyEl: document.getElementById('chat-empty')!,
    onUnreadChange: (count) => {
      const text = count > 0 ? String(count) : '';
      if (dockChatBadge) {
        dockChatBadge.textContent = text;
        dockChatBadge.classList.toggle('hidden', count === 0);
      }
      if (phoneChatBadge) {
        phoneChatBadge.textContent = text;
        phoneChatBadge.classList.toggle('hidden', count === 0);
      }
    },
  });

  const directionsPanel = new DirectionsPanel({
    root: document.getElementById('directions-root')!,
  });

  function updateVitalsUI(state: MudPlayerState) {
    const hasPlayer = state.maxHealth > 0 || Boolean(state.name);
    loggedIn = hasPlayer;
    if (state.name) lastName = state.name;
    root.classList.toggle('in-game', hasPlayer);
    charIdentityGroup?.classList.toggle('hidden', !hasPlayer);
    vitalsGroup?.classList.toggle('hidden', !hasPlayer);
    phoneVitalsBar?.classList.toggle('hidden', !hasPlayer);
    if (hasPlayer) {
      roomPanelEl?.classList.remove('hidden');
    }

    if (charNameEl) charNameEl.textContent = state.name || 'Adventurer';
    if (phoneCharName) phoneCharName.textContent = state.name || 'Adventurer';

    const raceClass = [state.race, state.className].filter(Boolean).join(' ').toLowerCase();
    const parts: string[] = [];
    if (state.level > 0) {
      parts.push(raceClass ? `Level ${state.level} ${raceClass}` : `Level ${state.level}`);
    } else if (raceClass) {
      parts.push(raceClass);
    }
    if (state.gold > 0 || state.level > 0) {
      parts.push(`${state.gold.toLocaleString()} gold`);
    }
    if (charMetaEl) charMetaEl.textContent = parts.join(' · ');

    const hpPct = `${pct(state.health, state.maxHealth)}%`;
    const mpPct = `${pct(state.mana, state.maxMana)}%`;
    const mvPct = `${pct(state.move, state.maxMove)}%`;
    const hpStr = state.maxHealth > 0 ? `${state.health}/${state.maxHealth}` : 'Waiting';
    const mpStr = state.maxMana > 0 ? `${state.mana}/${state.maxMana}` : 'Waiting';
    const mvStr = state.maxMove > 0 ? `${state.move}/${state.maxMove}` : 'Waiting';

    if (hpText) hpText.textContent = hpStr;
    if (hpBar) hpBar.style.width = hpPct;
    if (manaText) manaText.textContent = mpStr;
    if (manaBar) manaBar.style.width = mpPct;
    if (moveText) moveText.textContent = mvStr;
    if (moveBar) moveBar.style.width = mvPct;

    if (phoneHpText) phoneHpText.textContent = hpStr;
    if (phoneHpBar) phoneHpBar.style.width = hpPct;
    if (phoneManaText) phoneManaText.textContent = mpStr;
    if (phoneManaBar) phoneManaBar.style.width = mpPct;
    if (phoneMoveText) phoneMoveText.textContent = mvStr;
    if (phoneMoveBar) phoneMoveBar.style.width = mvPct;

    directionsPanel.updateContext({
      level: state.level,
      className: state.className,
      charName: state.name,
      move: state.move,
    });
  }

  function updateConnectionUI(state: MudConnectionState) {
    connState = state;
    // The client reports 'disconnected' as each attempt starts, before the
    // socket exists; that first report means "connecting", not "lost".
    const connecting = state === 'disconnected' && opening && !attemptStarted;
    const wasInGame = client?.isInGame() ?? false;
    if (connStatusEl) {
      connStatusEl.classList.remove('connected', 'connecting', 'disconnected');
      connStatusEl.classList.add(connecting ? 'connecting' : state);
    }
    if (connLabelEl) {
      connLabelEl.textContent = connecting ? 'Connecting' : state === 'connected' ? 'Connected' : 'Disconnected';
    }
    if (quitBtn) {
      quitBtn.textContent = state === 'connected' ? 'Quit' : 'Reconnect';
    }
    if (state === 'connected') {
      opening = false;
      showNotice('');
      arrival.reset('name');
      showArrival();
      setCommandPrompt(arrival.label());
      if (offerLastName && lastName && !cmdInput.value) {
        cmdInput.value = lastName;
        cmdInput.select();
      }
      offerLastName = false;
      return;
    }
    if (connecting) {
      attemptStarted = true;
      showNotice('');
    } else {
      if (opening) {
        showNotice("Can't reach the game. Check your connection, then try again. If it still fails, the server may be down.");
      } else if (wasInGame) {
        offerLastName = true;
        showNotice('Connection lost. Your character may still be in the game, so sign back in as soon as you can.');
      } else {
        showNotice("You're disconnected from the game.");
      }
      setPhoneView('game');
    }
    loggedIn = false;
    root.classList.remove('in-game');
    setOptionsOpen(false);
    charIdentityGroup?.classList.add('hidden');
    vitalsGroup?.classList.add('hidden');
    phoneVitalsBar?.classList.add('hidden');
    roomPanelEl?.classList.add('hidden');
    roomPanel.setRoom(null);
    chatPanel.clear();
    setCommandPrompt(connecting ? 'Connecting…' : 'Not connected');
    arrival.reset(connecting ? null : 'offline');
    showArrival();
  }

  function reconnect() {
    opening = true;
    attemptStarted = false;
    client?.connect();
    focusCommand();
  }

  noticeBtn?.addEventListener('click', reconnect);

  quitBtn?.addEventListener('click', () => {
    if (!client || connState === 'disconnected') {
      reconnect();
    } else if (client.isInGame()) {
      client.sendLine('quit');
      focusCommand();
    } else {
      client.disconnect();
      updateConnectionUI('disconnected');
    }
  });

  function submitCommand() {
    if (!client) return;
    if (connState !== 'connected') {
      // Keep what was typed; the notice says what to do next.
      noticeBtn?.focus();
      return;
    }
    const value = cmdInput.value;
    // Only game commands are worth repeating, and nothing typed at a name or
    // password prompt belongs in the history.
    if (client.isInGame() && value.trim() && value !== cmdHistory[0]) {
      cmdHistory.unshift(value);
      if (cmdHistory.length > 50) cmdHistory.pop();
    }
    historyIndex = -1;
    draft = '';
    if (cmdInput.type !== 'password') answerArrival(value);
    cmdInput.value = '';
    client.sendLine(value);
    showPasswordCount();
    term.scrollToBottom();
  }

  function stepHistory(step: 1 | -1) {
    if (cmdInput.type === 'password') return;
    const next = Math.max(-1, Math.min(historyIndex + step, cmdHistory.length - 1));
    if (next === historyIndex) return;
    if (historyIndex === -1) draft = cmdInput.value;
    historyIndex = next;
    cmdInput.value = next === -1 ? draft : cmdHistory[next];
    cmdInput.setSelectionRange(cmdInput.value.length, cmdInput.value.length);
  }

  // Keys that act on the game from the command line or the game text alike.
  function handleGameKey(e: KeyboardEvent): boolean {
    if (e.ctrlKey || e.metaKey || e.altKey || e.isComposing) return false;
    if (e.key === 'ArrowUp') stepHistory(1);
    else if (e.key === 'ArrowDown') stepHistory(-1);
    else if (e.key === 'PageUp') term.scrollPages(-1);
    else if (e.key === 'PageDown') term.scrollPages(1);
    else return false;
    e.preventDefault();
    return true;
  }

  // Several pasted lines run as several commands, as they do in any MUD
  // client. The last line stays in the box until Enter.
  function pasteLines(text: string): boolean {
    const lines = text.replace(/\r\n?/g, '\n').split('\n');
    if (lines.length < 2 || cmdInput.type === 'password' || connState !== 'connected' || !client?.isInGame()) return false;
    const rest = lines.pop() ?? '';
    for (const line of lines) {
      cmdInput.setRangeText(line, cmdInput.selectionStart ?? 0, cmdInput.selectionEnd ?? 0, 'end');
      submitCommand();
    }
    cmdInput.value = rest;
    return true;
  }

  cmdForm.addEventListener('submit', (e) => {
    e.preventDefault();
    submitCommand();
  });
  cmdInput.addEventListener('keydown', handleGameKey);
  cmdInput.addEventListener('paste', (e) => {
    if (pasteLines(e.clipboardData?.getData('text') ?? '')) e.preventDefault();
  });

  // Typing while the game text has focus goes to the command line, and a click
  // that selects nothing does too. Selecting and copying text still works.
  mount.addEventListener('keydown', (e) => {
    if (handleGameKey(e)) {
      e.stopPropagation();
      return;
    }
    // Moving focus before the browser acts on the shortcut pastes into the box.
    if ((e.ctrlKey || e.metaKey) && e.key.toLowerCase() === 'v') {
      e.stopPropagation();
      cmdInput.focus({ preventScroll: true });
      return;
    }
    if (e.ctrlKey || e.metaKey || e.altKey) return;
    if (e.key.length === 1 || e.key === 'Backspace' || e.key === 'Enter') {
      e.stopPropagation();
      cmdInput.focus({ preventScroll: true });
      if (e.key === 'Enter') {
        e.preventDefault();
        submitCommand();
      }
    }
  }, true);
  mount.addEventListener('click', () => {
    if (!term.hasSelection() && !term.options.screenReaderMode) focusCommand();
  });

  // On phone, keep tapping the terminal from popping a competing OS keyboard
  // while keeping touch scrolling smooth; keyboard input goes through the bar.
  if (mount) {
    const syncTerminalKeyboard = () => {
      const helper = mount.querySelector<HTMLTextAreaElement>('.xterm-helper-textarea');
      if (helper) {
        helper.inputMode = isPhone() ? 'none' : 'text';
      }
    };
    syncTerminalKeyboard();
    window.matchMedia(PHONE_QUERY).addEventListener('change', syncTerminalKeyboard);
  }

  // Esc anywhere inside the dock returns focus to the command line.
  document.addEventListener('keydown', (e) => {
    if (e.key !== 'Escape') return;
    const active = document.activeElement;
    if (!active || active === document.body) return;
    if (active.closest('.play-dock') || active.closest('.char-bar')) {
      e.preventDefault();
      if (isPhone()) setPhoneView('game');
      cmdInput.focus({ preventScroll: true });
    }
  });

  // Connect the shared MUD client with client-side narrow-screen display wrapping.
  client = createMudClient({
    terminal: term,
    wrapNarrow: true,
    announceConnection: false,
    onStatus: updateConnectionUI,
    onPlayerState: updateVitalsUI,
    onOut: (out: MudOutFrame) => {
      if (out.prompt === true) {
        setCommandPrompt('Enter command');
      } else if (out.entry) {
        arrival.asked(out.text ?? '');
        setCommandPrompt(arrival.label(), out.secret === true);
        showArrival();
      }
    },
    onGMCP: (pkg: string, payload: unknown) => {
      if (pkg === 'Room.Info' && payload && typeof payload === 'object') {
        const info = payload as GMCPInfoRoom;
        if (Number.isInteger(info.num) && typeof info.name === 'string') {
          roomPanelEl?.classList.remove('hidden');
          roomPanel.setRoom(info);
          arrival.entered(info.num);
          showArrival();
          directionsPanel.onRoomInfo(info.num, info.name);
        }
      } else if (pkg === 'Comm.Channel.Text' && payload && typeof payload === 'object') {
        const line = payload as ChannelLine;
        if (typeof line.channel === 'string' && typeof line.text === 'string') {
          chatPanel.push(line);
        }
      }
    },
  });

  // Load routes.json once in the background for both the Room chart and Directions.
  fetch('/map/routes.json')
    .then((r) => {
      if (!r.ok) throw new Error(`routes.json failed (${r.status})`);
      return r.json() as Promise<RoutesData>;
    })
    .then((data) => {
      roomPanel.setRoutes(data);
      directionsPanel.setRoutes(data);
    })
    .catch((err) => {
      console.warn('Could not load routes.json:', err);
    });

  // Initialize default view state.
  focusCommand();
  setDesktopTab('chat');
  setPhoneView('game');
  if (!loggedIn) {
    showArrival();
    roomPanelEl?.classList.add('hidden');
  }
}
