# Dark Pawns for Mudlet — changelog

Every change to `src/` bumps `VERSION` and adds an entry here. The server
announces the version through GMCP `Client.GUI`, and Mudlet reinstalls the
package when it changes, so an unbumped change never reaches players.

## 1.7.1 (unreleased)

- Compact, accessible sharing controls: `dp share` now prints grouped
  choices in a few short lines, and `dp share details` keeps the full
  explanations. Changing one choice prints one specific line (for
  example `[MUDcast] Food and drink (consume): ON for next stream.`),
  with no menu dump. `dp share food` is an alias for `consume`, now
  shown in `dp` help (`dp share food on|off`) and in `dp share details`.
- The `dp` alias accepts any case (`DP`, `Dp`, `dP`); the argument's
  case is preserved for titles. A `dp live` title containing `<` or `>`
  previews with those characters stripped (cecho safety) and exactly
  that previewed title is armed and sent on confirm.
- `dp share gameplay [on|off]` sets Inventory, Food and drink,
  Movement, Trade and Auto-loot together (bare `gameplay` means on),
  lists each choice, and leaves every other choice — including score
  and own speech — unchanged.
- Confirmation refusals (`dp live confirm` with nothing pending, a
  changed title while confirming, and a confirm while pairing or
  already live) and the "server did not confirm a sharing scope" report
  now fit 80 columns like the review; a confirm while pairing or live
  says so directly instead of asking for a fresh review.
- The `dp live` review is concise plain language wrapped at 80 columns
  with no wire names: it states the title, grouped choices, the
  privacy meaning of full score and own speech, what is never
  included, clips, the conditional Discord announcement and the
  enforced delay, and how to see details or confirm. Consent
  mechanics are unchanged.

## 1.7.0 (unreleased)

- Use `dp share` to review sharing choices in an 80-column window.
  Inventory, eating and drinking, movement feedback, shop activity and
  automatic looting each start off. The game must also allow each choice.
- Use `dp live discord on [title]` to request a Discord announcement for
  this broadcast. Review the choices before typing `dp live confirm`.
  Announcements start off and require operator setup.
- Corrected the `dp` help and live preview copy for 1.7.0: help lines fit
  80 columns in one dash column, the never-requested list now includes
  replies, quest chat, thoughts and snoop feeds, and the equipment
  choice names the glow tags a named item keeps (`(blue glow)`,
  `(yellow glow)`, `(glowing)`).

## 1.6.0 (2026-12-28)

- Added `dp share`: saved, per-category choices for what a MUDcast stream may
  include (combat, prompt, equipment, socials, score off/standard/full, own
  `say` off/mine). Public channels and other players' speech are not offered.
- `dp live` previews these choices and `dp live confirm` sends exactly the
  reviewed copy as `sharing`. Changing a choice cancels a pending review and
  does not change a stream already requested.
- The server may narrow further; a server without sharing support ignores it.
- A new `LIVE` lists the sharing the server granted, or says the server did not
  confirm a scope. A report from an earlier stream is never reused.

## 1.5.1 (2026-12-28)

- Corrected the `dp live` preview and the README to the styled stream. The
  typed room view carries colour now, and the preview used to say
  "without colour codes":
  - Its only colour codes are the server's own fixed ones: cyan room name,
    yellow occupants, green items, reset after every line. The description
    stays plain.
  - No colour code or other terminal code from the game text itself is
    streamed; the server strips every one before the stream.
  - Nothing else changed. The package sends the same GMCP controls as 1.5.0
    and still handles no credentials.

## 1.5.0 (2026-12-27)

- Corrected the MUDcast consent preview, help and README to the server's
  strictly typed capture (superseding the 1.4.0 scope description, which
  described the retired heuristic line tee):
  - Streamed: only a typed room view (room name, description, exits and
    visible occupants/items, without colour codes) plus the `Char.Vitals`,
    `Char.Status` (no gold), `Char.Combat` and `Room.Info` projections.
    There is no ordinary line channel: public speech, tells/whispers/asks,
    party/group and clan chat, wiznet, mail, prompts, inventory/score/help
    output, combat prose, anything typed, and every other GMCP package
    (`Comm.Channel.Text`, `Group.Info`, `Char.Items`, `Room.Entities`, ...)
    are never streamed. No party chat is ever requested.
  - Clips are now an explicit opt-in at review time: `dp live [title]`
    previews and arms clips off; `dp live clips [on|off] [title]` (bare
    `clips` = on) previews and arms clips on/off. The preview always shows
    the exact title and clips state.
  - `dp live confirm` sends ONLY the previously reviewed options,
    including an explicit `allow_clips` boolean (`false` by default, so
    this package never relies on a server default). A confirm naming a
    changed title is rejected and re-previewed, never sent; a confirm
    with nothing pending is rejected. Pending/pairing/live state clears
    on disconnect/reconnect, error and stop.
  - `dp clip [title]` now only *requests* a clip and says so; "saved" is
    shown only when the hub acknowledgement arrives. No credentials are
    handled by the package at any step.

## 1.4.0 (2026-12-27)

- MUDcast going live now needs explicit consent and validates the pairing
  link before showing it:
  - `dp live [title]` only explains what the server streams and arms the
    request (sends nothing); `dp live confirm [title]` sends the single
    `MUDcast.Pair` GMCP request with the title only. No game commands are
    sent and no pairing/device secrets are handled by the package.
  - Pairing codes are format-checked and verification links must be plain
    `https` URLs (http only for a local hub) with no userinfo disguise;
    anything else is withheld with instructions to open the hub directly.
    The `verify_url_complete` duplicate is never shown.
  - The consent notice states the server's real scope: room text, public
    combat/speech and non-private printed output, plus `Char.Vitals`,
    `Char.Status`, `Room.Info` and public-channel GMCP. Tells, whispers,
    clan and group/party chat, wiznet, mail and all other GMCP (party
    info included) are never included by this package; no party-chat
    option is ever requested.
  - Local pairing/pending state is tracked so repeat `dp live` while a
    pairing is in progress does not spam requests, and errors or a
    stopped/live status clear it.

## 1.3.0 (2026-12-26)

- Added client-swallowed MUDcast out-of-band GMCP controls (`MUDcast 1`):
  - `dp live [title]`, `dp mask`, `dp blackout`, `dp unmask`, `dp panic`, `dp clip [title]`, and `dp stop` (never send game commands or alter game text; title casing preserved).
  - Event handlers for `gmcp.MUDcast.PairCode`, `gmcp.MUDcast.Status`, `gmcp.MUDcast.ClipCreated`, and `gmcp.MUDcast.Error`, maintaining `DarkPawns.mudcast` state.

## 1.2.0 (2026-12-13)

- Expanded dock powered by the new GMCP packages:
  - Compact progression and world-time meta line (`Char.Progression`, `World.Time`).
  - Qualitative combat target bar (`Char.Combat`, mapped from C's eight `diag_char_to_char` bands).
  - Active spell-affect badges (`Char.Affects`).
  - Always-visible `PARTY` snapshot above the map (`Group.Info`).
  - Tabbed lower panel (`CHAT` | `ROOM` | `GEAR`) surfacing `Room.Entities` and `Char.Items` alongside chat, with an unread dot on `CHAT` when another tab is active and `dp tab <chat|room|gear>`.

## 1.1.6 (2026-09-23)

- Double-clicking a room on the map walks there. The package read the path
  from variables Mudlet only sets in its custom pathfinding mode, so in the
  default mode every double-click was a Lua error and nothing moved. It now
  sends the steps Mudlet has already found. Found in the Mudlet acceptance
  run (case 11).

## 1.1.5 (2026-09-23)

- The map shows after an upgrade. A profile has one map widget, made with
  the first dock; the dock 1.1.4 builds after an upgrade was drawn over it,
  leaving the map panel blank. The map is raised whenever the dock is built.
- `dp clear` clears the main window. The game's `clear` sends terminal
  clear-screen codes, which Mudlet's scrollback doesn't act on. `dp clear
  chat` clears the chat window, which `dp clear` used to do.
- `dp` takes more than one word after it, so `dp clear chat` reaches the
  package instead of the game.

## 1.1.4 (2026-09-23)

- An upgrade builds a new dock. Mudlet upgrades a package inside the running
  profile, and the new version found the old version's dock still in memory
  and showed it again, so 1.1.3's header never appeared until Mudlet was
  restarted. Each version now names its own widgets. Found in the Mudlet
  acceptance run (upgrade from 1.1.2).

## 1.1.3 (2026-09-23)

- The dock's header is the site header's lockup, as a picture: the pawn,
  then DARK over PAWNS in DM Serif Display. The package can't install fonts,
  so the lettering had fallen back to a sans-serif, and the pawn, stretched to
  fit its label, read as broken. The picture is drawn at its own size and
  never scaled; high-density screens get a 2x copy.

## 1.1.2 (2026-09-23)

- The world map offer is announced once, not twice: the load-time check
  and the `Client.Map` event could both see the same offer. A second map
  download can't start while one is running.

## 1.1.1 (2026-09-23)

- The world map offer is acted on even when it arrived before the package
  finished loading. The server offers the package and the map together, so
  on a first install or an upgrade the map offer landed while the package
  was still downloading, and neither the automatic load nor `dp map` saw
  it. Found in the Mudlet acceptance run (upgrade from 1.0.0).

## 1.1.0 (2026-09-22)

- The whole world as a map. When the server offers its world map (GMCP
  `Client.Map`), a profile with no map loads it on first connect, and a
  profile that loaded it takes each new version automatically. A map you
  built by hand is never replaced without asking: `dp map` loads the full
  one on request. Rooms the download doesn't have yet are still mapped as
  you walk.
- `dp map` command.

## 1.0.0 (2026-09-22)

First release, built against Dark Pawns GMCP message set 1 (`docs/gmcp.md`).

- Dock on the right, styled as the website's /play page: a Paper-Deep
  chassis with the Dark Pawns lockup (the pawn, DARK over PAWNS), the
  character line (`Char.Status`), hit point, mana and movement readings with
  thin gauges (`Char.Vitals`), then the map and a chat window on the game's
  dark canvas. DESIGN.md colours and fonts only; all text clears WCAG AA, and
  no reading depends on colour alone.
- Mapper built from `Room.Info` as you walk, keyed by the game's room
  numbers; double-click a room to walk there.
- Chat window fed by `Comm.Channel.Text`: say, tell, gossip, auction,
  grats, shout, holler, newbie, group and clan lines, as the game printed
  them.
- `dp` command: `dp hide`, `dp show`, `dp clear`.
- Asks Mudlet's built-in starter interface to stand aside, so gauges and
  chat are not drawn twice.
- Removes Mudlet's preinstalled generic mapper, which scrapes room text and,
  when a map window opens, sends a blank line and `look` to the game on its
  own: at the name prompt that ended the connection.
