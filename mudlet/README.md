# Dark Pawns for Mudlet

A [Mudlet](https://www.mudlet.org/) package for Dark Pawns: hit point, mana
and movement gauges, a map that draws itself as you walk, and a chat window.
Everything it shows comes from GMCP data the game sends alongside its text;
the game text itself is exactly what any other client sees.

## Install

1. In Mudlet, make a new profile:
   - **Server address:** `darkpawns.org`
   - **Port:** `7778`
   - **Secure:** ticked
2. Connect. Mudlet downloads and installs this package on its own, and
   upgrades it when a new version ships.
3. If it doesn't, download [`darkpawns.xml`](https://darkpawns.org/darkpawns.xml)
   and import it: **Toolbox → Package Manager → Install**, then choose the file.

The dock appears on the right. Type `dp` for its commands.

If an upgrade leaves you without the dock, and `dp` answers `Huh?!?`,
disconnect and connect again: Mudlet installs the package fresh. Mudlet 5.0.1
can lose an upgrade when the download finishes while it is still saving the
profile after removing the old version; the next connection finds no package
and installs it without that step.

### Why port 7778

Port 7778 is encrypted, so your password and everything you type stay
private. Use the name `darkpawns.org`, not an IP address: the certificate is
issued for the name.

Port `7777` still works, for clients without TLS, but everything crosses the
network in the clear, your password included. If you connect there with
Mudlet, it tells you a more secure connection is available and offers to
switch. Say yes.

A self-hosted server may use different ports: its TLS port is whatever it was
started with (`-telnet-tls-port`), and Mudlet learns it the same way.

## What you get

| Part | Fed by | Notes |
|---|---|---|
| Character line | `Char.Status` | name, level, race, class, gold |
| Gauges | `Char.Vitals` | update with the prompt, on damage, and on the regeneration tick |
| Map | `Client.Map`, `Room.Info` | the whole world, downloaded on first connect; rooms added since are mapped as you walk; double-click to walk |
| Chat | `Comm.Channel.Text` | each line exactly as the game printed it |

The whole world map loads the first time you connect, if this profile has
no map yet, and updates itself when the world changes. If you already mapped
by hand, the package asks first: type `dp map` to swap in the full map.

Your position on the map follows the rooms you can see. In darkness or while
blind the game names no room, and neither does GMCP; the map picks up again
at the next lit room. Closed doors are left out of a room's exits for the same reason the
game's own exit list leaves them out.

The package adds no game commands and no triggers on game text. Dark Pawns
already understands `n`/`e`/`s`/`w`/`u`/`d` and abbreviated commands such as
`con` for `consider`.

## Commands

| Command | Does |
|---|---|
| `dp` | show the version and these commands |
| `dp hide` / `dp show` | hide or restore the dock |
| `dp clear` | clear the main window: the game's `clear` sends terminal codes Mudlet doesn't act on |
| `dp clear chat` | clear the chat window |
| `dp map` | load the whole world map (replaces this profile's map) |
| `dp live [title]` | review typed MUDcast streaming, title and clips (off by default); sends nothing |
| `dp live clips [on\|off] [title]` | review with clips on/off (bare `clips` = on); sends nothing |
| `dp live confirm` | send only the reviewed title + clips choice; request a pairing code (GMCP only) |
| `dp mask` / `dp blackout` / `dp unmask` | suppress room view/map data / black out everything / clear the mask |
| `dp panic` | purge unpublished buffered MUDcast content and black out |
| `dp clip [title]` | request a clip marker (saved only if the hub acks) |
| `dp stop` | stop the MUDcast stream (also cancels a pending pairing) |

## Streaming with MUDcast (optional)

The package can ask the server to stream your session to a [MUDcast](../docs/MUDCAST.md)
hub over GMCP (MCSP). Nothing streams until you confirm:

1. Type `dp live [title]` (clips off) or `dp live clips [on|off] [title]`
   (bare `clips` means on). The package explains the typed stream below,
   shows the exact title, clips on/off and sharing settings it would send,
   and arms those reviewed options. Nothing is sent to the server.
2. Type `dp live confirm`. The package sends one out-of-band `MUDcast.Pair`
   GMCP request carrying only the reviewed options: the title, an
   explicit `allow_clips` boolean (`false` unless you opted in at step 1,
   so this package never relies on a server default) and the `sharing`
   object frozen at step 1 — never a game
   command, never a party-chat or delay option, and never any credential
   or device secret (the server sends the package only a public pairing
   code and link). Naming a different title with `confirm` is rejected
   and re-previewed instead of sent, and `confirm` with nothing pending
   is rejected outright; change options only by reviewing again with
   `dp live`. A pending review is forgotten on disconnect/reconnect, on
   error and on `dp stop`.
3. The package checks the code format and shows the verification link only
   if it is a plain `https` address (http is accepted for a local hub
   only). Visit the link, check the domain, and enter the code there.
   That hub step — on the hub site itself, never in this package — is
   what approves the stream.
4. When the hub approves, the server connects and the package prints
   `LIVE` with the effective delay. `dp mask`, `dp blackout`, `dp panic`,
   `dp clip [title]` and `dp stop` are then GMCP controls only. `dp clip`
   only *requests* a clip; it is saved only when the hub acknowledgement
   (`ClipCreated`) arrives with its link.

What viewers receive is strictly typed data, stated plainly at step 1, all
after the server-enforced delay: a server-synthesized typed room view
(room name, description, exits and visible occupants/items as shown to
you; its only colour codes are the server's own fixed ones — cyan room
name, yellow occupants, green items, reset after every line, with a plain
description — and no colour or other terminal code from the game text
itself is streamed), `Char.Vitals`, `Char.Status` (name, level,
race and class only — no gold), `Char.Combat` and `Room.Info`. The map
mask suppresses the room view and `Room.Info`; blackout suppresses
everything.

Beyond that typed data, `dp share` chooses what else may be streamed. It
sends nothing; the choices are saved in your Mudlet profile.

| Setting | Choices (default first) | Covers |
|---|---|---|
| `combat` | on, off | combat narration as you see it |
| `prompt` | on, off | your game prompt, never the input line |
| `equipment` | on, off | visible equipment |
| `socials` | on, off | built-in socials, not freeform emotes |
| `score` | standard, off, full | standard: class, level, combat stats, XP, progress; full adds wealth and clan details |
| `say` | mine, off | your own room `say`, never anyone else's |

`dp share reset` restores the defaults. These are requests: the server may
share less under its own policy. When the stream goes live, the package lists
the categories the server reports as granted (`granted combat: on`, and so
on). If the server sends no report, as a server without sharing support would
not, the package says the scope was not confirmed; do not assume your settings
were applied. Later mask updates do not repeat the list. A change cancels a pending
review and does not alter a stream already requested; use `dp blackout` or
`dp stop` for that. Turning a category off does not remove the room view or
typed data above.

Server aliases, ordered commands and forced commands do not count as
your own speech or socials. A client alias that sends a plain command
is indistinguishable from a typed command on the server. Keep secrets out
of room speech. Combat can show automatic gold awards even when your
score omits bank and cash balances.

The package never requests other players' speech, public channels (gossip,
shout, holler, auction, grats, newbie), tells, whispers or asks, party/group
or clan chat, wiznet, mail, freeform emotes, your command input or any other
game text, and no other GMCP is forwarded (`Comm.Channel.Text`,
`Group.Info`, `Char.Items`, `Room.Entities` and the rest are all dropped).
The dock's PARTY panel is local to your screen; it is not part of the
stream.

If the stream is not configured on the server, confirming simply returns
a "MUDcast is not configured" error and nothing is streamed.

## For developers

The package is generated. Edit the Lua in [`src/`](src), then:

```bash
go run ./cmd/mudlet-package
```

Bump [`VERSION`](VERSION) and add a [`CHANGELOG.md`](CHANGELOG.md) entry for
every change: Mudlet only reinstalls a server-offered package when its version
changes. `go test ./cmd/mudlet-package` checks that the generated file is
current, loads every script into Lua 5.1 against a stub of Mudlet's API, and
replays a session through the gauges, map and chat.

The server offers the package through GMCP `Client.GUI` when
`DP_MUDLET_PACKAGE_URL` is set to a public URL of `darkpawns.xml` (Dark Pawns
itself serves it at `https://darkpawns.org/darkpawns.xml`); see
[`docs/gmcp.md`](../docs/gmcp.md) for the message set.
