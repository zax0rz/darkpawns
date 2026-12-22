import { Terminal } from '@xterm/xterm';
import { FitAddon } from '@xterm/addon-fit';
import { createMudClient, pct, type MudConnectionState, type MudOutFrame, type MudPlayerState } from '../../../../web/public/mud-client.js';
import type { RoutesData } from '../../lib/routes/planner';
import { RoomPanel, type GMCPInfoRoom } from './room-panel';
import { ChatPanel, type ChannelLine } from './chat-panel';
import { DirectionsPanel } from './directions-panel';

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
  const root = document.getElementById('play-app');
  if (!root) return;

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
    cursorBlink: true,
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
  const connStatusEl = document.getElementById('conn-status');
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

  // Pre-login vs in-game dock panels
  const connectHelpEl = document.getElementById('sidebar-connect-panel');
  const phoneConnectHelpEl = document.getElementById('phone-connect-help');
  const showConnectHelp = (visible: boolean) => {
    connectHelpEl?.classList.toggle('hidden', !visible);
    phoneConnectHelpEl?.classList.toggle('hidden', !visible);
  };
  const roomPanelEl = document.getElementById('room-panel');

  // Desktop dock tabs (Chat / Directions)
  const dockTabChat = document.getElementById('dock-tab-chat');
  const dockTabDirections = document.getElementById('dock-tab-directions');
  const dockPanelChat = document.getElementById('dock-panel-chat');
  const dockPanelDirections = document.getElementById('dock-panel-directions');
  const dockChatBadge = document.getElementById('dock-chat-badge');

  // Phone bottom tabs (Game / Room / Directions / Chat)
  const phoneTabs = Array.from(document.querySelectorAll<HTMLButtonElement>('[data-phone-view]'));
  const phoneChatBadge = document.getElementById('phone-chat-badge');

  // Phone input form
  const phoneForm = document.getElementById('phone-input-form') as HTMLFormElement | null;
  const phoneInput = document.getElementById('phone-cmd') as HTMLInputElement | null;
  const phoneInputLabel = document.getElementById('phone-cmd-label');

  let connState: MudConnectionState = 'disconnected';
  let desktopTab: 'chat' | 'directions' = 'chat';
  let phoneView: 'game' | 'room' | 'directions' | 'chat' = 'game';
  let loggedIn = false;
  const cmdHistory: string[] = [];
  let historyIndex = -1;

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
  let client: ReturnType<typeof createMudClient>;

  const roomPanel = new RoomPanel({
    root: roomPanelEl!,
    onMove: (dir) => {
      client.sendLine(dir);
      if (!isPhone()) term.focus();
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
    charIdentityGroup?.classList.toggle('hidden', !hasPlayer);
    vitalsGroup?.classList.toggle('hidden', !hasPlayer);
    phoneVitalsBar?.classList.toggle('hidden', !hasPlayer);
    if (hasPlayer) {
      showConnectHelp(false);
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
    if (connStatusEl) {
      connStatusEl.className = `conn-status ${state}`;
    }
    if (connLabelEl) {
      connLabelEl.textContent = state === 'connected' ? 'Connected' : 'Disconnected';
    }
    if (quitBtn) {
      quitBtn.textContent = state === 'connected' ? 'Quit' : 'Reconnect';
    }
    if (state === 'disconnected') {
      loggedIn = false;
      charIdentityGroup?.classList.add('hidden');
      vitalsGroup?.classList.add('hidden');
      phoneVitalsBar?.classList.add('hidden');
      showConnectHelp(true);
      roomPanelEl?.classList.add('hidden');
      roomPanel.setRoom(null);
      chatPanel.clear();
      if (phoneInput) {
        phoneInput.type = 'text';
        phoneInput.placeholder = 'Character name, or guest';
      }
      if (phoneInputLabel) phoneInputLabel.textContent = 'Character name';
    }
  }

  quitBtn?.addEventListener('click', () => {
    if (connState === 'disconnected') {
      client.connect();
      if (!isPhone()) term.focus();
      return;
    }
    if (client.isInGame()) {
      client.sendLine('quit');
      if (!isPhone()) term.focus();
    } else {
      client.disconnect();
      updateConnectionUI('disconnected');
    }
  });

  // Phone input form with secret masking and command history
  phoneForm?.addEventListener('submit', (e) => {
    e.preventDefault();
    if (!phoneInput) return;
    const value = phoneInput.value;
    const isSecret = phoneInput.type === 'password';
    if (!isSecret && value.trim()) {
      cmdHistory.unshift(value);
      if (cmdHistory.length > 50) cmdHistory.pop();
    }
    historyIndex = -1;
    phoneInput.value = '';
    client.sendLine(value);
  });

  phoneInput?.addEventListener('keydown', (e) => {
    if (phoneInput.type === 'password') return;
    if (e.key === 'ArrowUp' && cmdHistory.length > 0) {
      e.preventDefault();
      historyIndex = Math.min(historyIndex + 1, cmdHistory.length - 1);
      phoneInput.value = cmdHistory[historyIndex];
    } else if (e.key === 'ArrowDown') {
      e.preventDefault();
      if (historyIndex <= 0) {
        historyIndex = -1;
        phoneInput.value = '';
      } else {
        historyIndex -= 1;
        phoneInput.value = cmdHistory[historyIndex];
      }
    }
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

  // Esc anywhere inside the dock returns focus to the terminal (or phone input).
  document.addEventListener('keydown', (e) => {
    if (e.key !== 'Escape') return;
    const active = document.activeElement;
    if (!active || active === document.body) return;
    if (active.closest('.play-dock') || active.closest('.char-bar')) {
      e.preventDefault();
      if (isPhone() && phoneView === 'game' && phoneInput) {
        phoneInput.focus();
      } else {
        term.focus();
      }
    }
  });

  // Connect the shared MUD client with client-side narrow-screen display wrapping.
  client = createMudClient({
    terminal: term,
    wrapNarrow: true,
    onStatus: updateConnectionUI,
    onPlayerState: updateVitalsUI,
    onOut: (out: MudOutFrame) => {
      if (phoneInput) {
        if (out.entry) {
          phoneInput.type = out.secret ? 'password' : 'text';
          phoneInput.placeholder = out.secret ? 'Password' : 'Character name, or guest';
          if (phoneInputLabel) phoneInputLabel.textContent = out.secret ? 'Password' : 'Character name';
        } else if (out.prompt) {
          phoneInput.type = 'text';
          phoneInput.placeholder = 'Enter command';
          if (phoneInputLabel) phoneInputLabel.textContent = 'Game command';
        }
      }
    },
    onGMCP: (pkg: string, payload: unknown) => {
      if (pkg === 'Room.Info' && payload && typeof payload === 'object') {
        const info = payload as GMCPInfoRoom;
        if (Number.isInteger(info.num) && typeof info.name === 'string') {
          showConnectHelp(false);
          roomPanelEl?.classList.remove('hidden');
          roomPanel.setRoom(info);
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
  setDesktopTab('chat');
  setPhoneView('game');
  if (!loggedIn) {
    showConnectHelp(true);
    roomPanelEl?.classList.add('hidden');
  }
}
