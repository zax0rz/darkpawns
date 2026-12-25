import { showSetupStatus } from './setup-status.js';
import { showConnections } from './connection-info.js';

(function connectionInfo() {
  function refresh() {
    fetch(new URL('./connection-info', import.meta.url), { cache: 'no-store' })
      .then(function (res) { if (!res.ok) throw new Error('connection info unavailable'); return res.json(); })
      .then(function (info) { showConnections(info, window.location.hostname, document); })
      .catch(function () { showConnections({}, window.location.hostname, document); });
  }
  refresh();
  setInterval(refresh, 15000);
})();

// Liveness for the page the setup wizard sends people to on success
// (docs/specs/tui-setup-wizard.md). /health is unauthenticated on this server
// and answers the one question a self-hoster has just opened the page to ask.
//
// The landing page reports liveness, not operational counts; those belong in admin.
(function serverStatus() {
  var section = document.querySelector('.status');
  var text = document.getElementById('status-text');
  if (!section || !text) return;

  function setState(state, message) {
    section.classList.remove('is-up', 'is-down');
    if (state) section.classList.add(state);
    text.textContent = message;
  }

  function refresh() {
    fetch('/health', { cache: 'no-store' })
      .then(function (res) {
        // 503 is the server's own answer: it is up, but its game loop stalled.
        if (res.status === 503) {
          setState('is-down', 'The game has stopped responding');
          return;
        }
        if (!res.ok) throw new Error('health ' + res.status);
        setState('is-up', 'This server is running');
      })
      .catch(function () {
        // A failed request proves the page could not reach the server, not
        // that the server is down; say the smaller thing.
        setState('is-down', 'Cannot reach this server');
      });
  }

  refresh();
  setInterval(refresh, 15000);
})();


// The terminal. Until 2026-09-17 this file carried its own copy of the client,
// which had drifted from the one on /play and rendered `state` messages into
// the terminal as invented prose — so a self-hoster saw every room twice, once
// as the game wrote it and once paraphrased. The protocol now lives in
// mud-client.js, shared verbatim with /play and the admin console.
//
// xterm arrives as a UMD global from the two <script> tags above rather than as
// a bare import, because this page is served straight off disk with no build
// step. The shared module takes the constructed terminal, so that difference
// stops at this file.
import { createMudClient } from './mud-client.js';

(function bootTerminal() {
  'use strict';

  const mount = document.getElementById('terminal');
  if (!mount || typeof Terminal === 'undefined') return;

  const term = new Terminal({
    cursorBlink: true,
    // Game text (MOTD, room/help files) uses bare "\n" line endings. Without
    // convertEol, xterm treats a lone LF as line-feed-only — the cursor drops a
    // row but keeps its column — producing runaway "staircase" indentation.
    // convertEol makes every "\n" behave as "\r\n" so lines return to column 0.
    convertEol: true,
    fontSize: 15,
    fontFamily: '"IM Fell English", "Courier New", monospace',
    theme: {
      background: '#0a0908',
      foreground: '#c8b896',
      cursor: '#8b0000',
      selectionBackground: '#3a2a1a',
    },
  });

  const fit = new FitAddon.FitAddon();
  term.loadAddon(fit);
  term.open(mount);
  fit.fit();
  // Refit whenever the terminal's own box changes size, not only the window,
  // and once web fonts finish loading. A terminal measured before its container
  // is laid out gets xterm's two-column minimum, and output written then wraps
  // at two columns; xterm reflows it once the fit is right.
  new ResizeObserver(() => fit.fit()).observe(mount);
  document.fonts?.ready.then(() => fit.fit());

  // No sidebar panels on this page, so the shared client renders the terminal
  // and the status bar and skips the rest. Nothing to configure for that.
  createMudClient({ terminal: term });
})();

// This status is read-only and never changes first-character or listener behavior.
(function setupStatus() {
  function refresh() {
    fetch('/setup-status', { cache: 'no-store' })
      .then(res => { if (!res.ok) throw new Error('setup status unavailable'); return res.json(); })
      .then(info => showSetupStatus(info, document))
      .catch(() => { /* Keep the conditional first-character warning visible. */ });
  }
  refresh();
  setInterval(refresh, 15000);
})();

// The terminal may be below the fold on a small screen. One click brings its
// input into view and gives it keyboard focus without inserting game input.
document.querySelector('a[href="#terminal-section"]')?.addEventListener('click', () => {
  requestAnimationFrame(() => document.querySelector('#terminal textarea')?.focus({ preventScroll: true }));
});
