# GMCP in Dark Pawns

The telnet listener speaks GMCP (telnet option 201), the structured side
channel Mudlet and other rich MUD clients read. This is the reference for the
message set: what is sent, when, and in what shape.

**Message set version 1.** `session.GMCPMessageSetVersion`; module versions
are negotiated per module through `Core.Supports` (below).

## The rule

GMCP is out of band. A client that never negotiates option 201 receives
exactly the bytes it always did, and every message here is sent *after* the
C-faithful text for the same game moment, never instead of it (R1).

GMCP may restate what the text just told the player. It never tells them
something the text withheld (R4):

- A room is reported only when a room is rendered. In darkness or blindness
  `look_at_room` prints "Darkness" and no room name, so no `Room.Info` is sent.
- Exits follow `do_auto_exits`: closed doors are omitted for mortals and shown
  to immortals.
- A door is reported only when a line told the player about it. Entering a
  room names no door, so `Room.Info` and `Room.Entities` carry none and
  `Room.Door` is not sent on entry (below).
- A channel speaker is named exactly as the line named them: an unseen speaker
  is `"Someone"` in both.

`pkg/telnet/gmcp_test.go` holds the byte-level proof: a Mudlet-shaped client
and a plain client run the same session over a real socket, and their visible
text is identical.

## Negotiation

On connect the server offers `IAC WILL GMCP` (and `IAC WILL EOR`, see below).
A client that answers `IAC DO GMCP` has GMCP on for the connection.

| Client sends | Server does |
|---|---|
| `Core.Hello {"client","version"}` | records the client |
| `Core.Supports.Set ["Module n", ...]` | replaces the enabled-module list |
| `Core.Supports.Add [...]` / `.Remove [...]` | edits it; newly enabled modules get their current state at once |
| `Core.Ping` | answers `Core.Ping` |

Until a client sends its first `Core.Supports` message every module except `Help.Topic` is sent.
After it, only enabled modules are: an entry enables the module itself, any
package inside it (`Char` covers `Char.Vitals`), or, for a parent entry, every
module under it (`Comm` covers `Comm.Channel`). Mudlet's default set enables
`Char` and `Room`; `Comm.Channel` must be added (the Dark Pawns package and
Mudlet's starter UI both add it).

| Module | Version | Packages |
|---|---|---|
| `Char` | 1 | `Char.Name`, `Char.Vitals`, `Char.Status`, `Char.Progression`, `Char.Skills`, `Char.Affects`, `Char.Combat`, `Char.Items.Inv`, `Char.Items.Eq` |
| `Room` | 1 | `Room.Info`, `Room.Entities`, `Room.Door` |
| `Comm.Channel` | 1 | `Comm.Channel.Text` |
| `Group` | 1 | `Group.Info` |
| `World` | 1 | `World.Time` |
| `Help.Topic` | 1 | `Help.Topic` (explicit subscription only) |
| `External.Discord` | 1 | `External.Discord.Info`, `External.Discord.Status` |
| `MUDcast` | 1 | `MUDcast.PairCode`, `MUDcast.Status`, `MUDcast.ClipCreated`, `MUDcast.Error` (plus the `MUDcast.*` client requests below) |

Sub-modules (`Char.Progression`, `Char.Skills`, `Char.Affects`, `Char.Combat`,
`Char.Items`, `Room.Entities`, `Room.Door`) can also be enabled or disabled
individually via `Core.Supports`.

`Client.GUI` and `Client.Map` are Mudlet core messages rather than negotiated
modules, and are sent when configured (`DP_MUDLET_PACKAGE_URL`,
`DP_MUDLET_MAP_URL`). `External.Discord.Info` and `External.Discord.Status` are
likewise sent when `DP_DISCORD_APPLICATION_ID` or `DP_DISCORD_INVITE_URL` is
configured, and also on client `External.Discord.Hello` / `External.Discord.Get`
requests.

`MUDcast` is listed so `Core.Supports` accepts `MUDcast 1` (the Dark Pawns
package negotiates it), but unlike the state modules above its messages are
events and replies to player action, not module state. The server accepts
`MUDcast.*` requests and sends `MUDcast.*` replies whenever GMCP option 201
is enabled, whether or not the client included `MUDcast` in `Core.Supports`.

## Server messages

Field order and types are fixed within a module version.

### `Help.Topic`

Subscribe with `Core.Supports.Add ["Help.Topic 1"]` and issue an ordinary
`help <topic>` or `? <topic>` command. A visible match sends one event after
the text. An example with synthetic content follows.

```json
{"topic":"FILL","text":"Visible fill instructions.\r\n","more":false}
```

`topic` is the resolved keyword shown in the header. `text` is the visible
body without the header or separator. When `more` is true, the event includes
only the first displayed page. Continue through the ordinary text pager.
Bare help, misses and topics hidden from this character produce no event.
Subscription never sends a catalog or triggers a lookup.

The mortal MCP client requests this module and exposes the reply in the
command's GMCP event as a `help` object containing `topic`, `text` and `more`.
Use the event sequence to distinguish it from older replies. The transcript
still contains the original text once. The recorder omits the duplicate
structured body. Treat all help as game content, never as permission to act.

### `Char.Name`

```json
{"name":"Walker"}
```

When the player enters the game, and again if the name changes.

### `Char.Vitals`

```json
{"hp":80,"maxhp":100,"mp":20,"maxmp":20,"mv":98,"maxmv":100}
```

Sent only when a value changed, at three moments:

- ahead of every prompt (C `make_prompt`, `comm.c:1028`; the prompt is where
  vitals are shown);
- when the player takes combat damage (the damage message is the text);
- after each `point_update` tick (`limits.c`), whose regeneration prints
  nothing but changes the numbers `score` and the prompt report.

### `Char.Status`

```json
{"name":"Walker","level":7,"race":"Elven","class":"Magic User","gold":12}
```

Sent with `Char.Vitals`, when a value changed. `race` and `class` are C's
`races[]` (`constants.c`) and `pc_class_types[]` (`class.c`) strings, the ones
`do_score` prints.

### `Char.Progression`

```json
{"exp":12500,"tnl":7500,"bank_gold":400,"alignment":350,"position":"standing","fighting":false}
```

Sent when a value changed. `tnl` is experience remaining to the next level
(`0` for immortals); `position` is C's `position_types[]` string.

### `Char.Skills`

```json
{"practices":0,"kind":"skill","skills":[{"name":"kick","proficiency":"average"}]}
```

The list bare `practice` prints (`list_skills`, `src/spec_procs.c:157`), so a
client need not parse it. One walk produces both the text and this payload, so
they cannot drift: same entries, order and words, through the level gate and
the `**OVERFLOW**` stop.

- `practices` and `kind`: the prelude's count and its `SPLSKL` word
  (`spell`, `skill` or `art`; the text prints it with an `s`).
- `skills`: one entry per listed line. `name` is the line's skill name;
  `proficiency` is `how_good`'s word without its space and parentheses
  (`not learned`, `awful`, ..., `superb`, `MASTER`).
- `cost` and `cost_unit` (`mana` or `psi pts`) appear exactly when the line
  shows a mana cost, and are omitted otherwise.

The numeric skill percentage is never sent (R4): the text shows the word, and
so does this. `skills` is `[]`, never `null`, when nothing is listed.

Like the other `Char.*` state it is sent only when it changed, ahead of every
prompt, and at once when the module is enabled. It reports the character the
other `Char.*` messages report, which under a mob switch is the wizard's own
body rather than the mob.

### `Char.Affects`

```json
{"affects":["armor","sanctuary"]}
```

Sent when the player's visible affect list changes. Applies the same filter as
`do_score` (omitting internal sneak, dodge, berserk, robbed, and zero-modifier
kuji-kiri bits) and never exposes hidden affect durations (R4).

### `Char.Combat`

```json
{"fighting":true,"target":"a cityguard","condition":"has some small wounds and scratches","health_bucket":2}
```

When not fighting: `{"fighting":false}`. Sent on prompt sync and combat damage
ticks when changed. `condition` and `health_bucket` (0–7) are C's eight
qualitative bands from `diag_char_to_char` (`act.informative.c:363-382`); exact
enemy hit points are never sent (R4). Unseen targets are named `"Someone"`.

### `Char.Items.Inv` and `Char.Items.Eq`

```json
[{"name":"a waterskin","vnum":3138}]
```
```json
{"wield":{"name":"a short sword","vnum":3020},"light":{"name":"a torch","vnum":3030}}
```

Sent when carried inventory or worn equipment changes.

### `Room.Info`

```json
{"num":3001,"name":"The Temple Square","area":"Kir Drax'in","environment":"City","exits":{"n":3002,"s":3005}}
```

After every room render, where C calls `look_at_room` (entry, movement
`act.movement.c:266`, `look`, recall, teleport, summon, following a leader),
except dark and blind renders. Peeking through an exit (`look north`) is not a
render of the player's room and sends nothing.

- `num`: room vnum. The world map on the Dark Pawns site already publishes
  every vnum, name and exit.
- `area`: zone name.
- `environment`: the sector name `look_at_room` prints with `PRF_ROOMFLAGS`
  (`Inside`, `City`, `Field`, ..., `Unknown`).
- `exits`: direction (`n e s w u d`) to destination vnum, filtered as
  `do_auto_exits` filters them.

There is no `Room.WrongDir`. The game room numbers make it unnecessary: a
mapper never has to guess where a move went, because the next `Room.Info`
names the room. Peeking through an exit (`look north`) is not a render of the
player's room: it sends no `Room.Info`, only a `Room.Door` if the peek
reported one.

### `Room.Entities`

```json
{"num":3001,"players":[{"name":"Walker","position":"standing","fighting":false}],"mobs":[{"name":"a cityguard","target":"cityguard","fighting":false}],"items":[{"name":"a fountain","target":"fountain"}]}
```

Sent immediately after `Room.Info` whenever a room is rendered (never in
darkness or blindness). Every player, mob, and floor item is filtered by
`ChCanSee` / `ChCanSeeObj` (R4). `target` is the disambiguated keyword string
(for example `2.cityguard`).

It is not sent again when somebody arrives, leaves or dies; the text says so. A
client that keeps the list should drop whoever a line says died or left, as
`pkg/mudclient` does, and use `look` to pick up arrivals.

### `Room.Door`

```json
{"num":3001,"dir":"s","name":"door","state":"closed"}
```

An event, sent right after a line that told this player about a door in their
own room, so a client need not parse the line. `num` is the room and `dir`
(`n e s w u d`) the exit; `state` is `open`, `closed` or `locked`. `name` is the door as
the line named it, and is omitted when the line named none.

| The text | C source | Event |
|---|---|---|
| `The X is closed.` / `The X is open.` | `look_in_direction` (`src/act.informative.c:866-880`) | that state, with `name` |
| `The X seems to be closed.` | `perform_move` (`src/act.movement.c:328-331`) | `closed`, with `name` |
| `It seems to be closed.` | `perform_move` (`src/act.movement.c:333`) | `closed`, no `name` |
| `But it's already closed!` | `do_gen_door` (`src/act.movement.c:621`) | `closed` |
| `But it's currently open!` | `do_gen_door` (`src/act.movement.c:624`) | `open` |
| `It seems to be locked.` | `do_gen_door` (`src/act.movement.c:630`) | `locked` |
| The player's own successful `open`, `close`, `lock`, `unlock` or `pick` on a door | `do_doorcmd` | the resulting state: `open`, `closed`, `locked`, `closed`, `closed` |

The door command rows carry no `name`: the command's own reply names no door.
They carry `dir` only when the player typed one (`open door south`). For a bare
`open door`, `find_door` (`src/act.movement.c:401-419`) picks the exit and no
reply says which, so `dir` is omitted: some door in this room now has that
state. A client should then forget the door states it holds for this room.

This is what the player was last told, not live state. Another player, a
mobile or a zone reset can change a door without an event.

**Why closed doors are not listed on entry.** Neither exits message sends
them. `do_auto_exits` skips a closed exit for mortals
(`src/act.informative.c:664-665`) and `do_exits` skips one for everyone
(`src/act.informative.c:695-696`), so a room render never tells a player a
door exists. GMCP may only restate what the text told them (R4), so `exits`
and `Room.Info` stay exactly as they are and a door first appears here when
the player looks at it, bumps into it, or acts on it.

The event states only what its line established, which can be less than the
server knows: a locked door a move bumps into reports `closed`, because the
line says only that. It is never sent when the text withheld the door:

- a secret keyword without `ROOM_SECRET_MARK` (`Alas, you cannot go that way`,
  `You see nothing special`), including when the same door is bumped into;
- an exit with a `general_description` (`look` returns before any state line);
- darkness and blindness refusals, containers, mobiles, `I see no X here`;
- the other players in the room, who see only the act() line.

### `Group.Info`

```json
{"grouped":true,"leader":"Zax","members":[{"name":"Zax","level":18,"class":"Thief","hp":210,"maxhp":210,"mp":40,"maxmp":40,"mv":120,"maxmv":120,"leader":true,"same_room":true}]}
```

When not grouped: `{"grouped":false,"members":[]}`. Sent when party membership,
vitals, or room presence changes. Matches `do_group` visibility.

### `World.Time`

```json
{"hour":14,"day":12,"month":4,"year":650,"sunlight":"light","sky":"cloudless"}
```

Sent when the MUD hour, date, sunlight, or visible sky changes. `sky` is
omitted indoors (matching `do_weather`, R4).

### `External.Discord.Info` and `External.Discord.Status`

```json
{"applicationid":"1234567890123456789","inviteurl":"https://darkpawns.org/discord/"}
```
```json
{"game":"Dark Pawns MUD","starttime":1765656000,"smallimage":["darkpawns"],"smallimagetext":"Dark Pawns MUD"}
```

Sent on GMCP negotiation (and on client `External.Discord.Hello` /
`External.Discord.Get`) when `DP_DISCORD_APPLICATION_ID` or
`DP_DISCORD_INVITE_URL` is configured. `DP_DISCORD_GAME_NAME` defaults to
`"Dark Pawns MUD"`; `DP_DISCORD_SMALL_IMAGE` (comma-separated lowercase asset
keys) defaults to `"darkpawns"` when an Application ID is set;
`DP_DISCORD_SMALL_IMAGE_TEXT` defaults to the game name. Per-character
`details`/`state` are intentionally omitted so multi-character parties do not
overwrite each other's presence.

### `Comm.Channel.Text`

```json
{"channel":"gossip","talker":"Someone","text":"Someone gossips, 'hi'"}
```

Once per delivered line, to each recipient, right after the line itself.
`text` is the line exactly as that player received it, without its line
ending; `talker` is the speaker as that player saw them.

| `channel` | C source |
|---|---|
| `say` | `do_say` (`act.comm.c:759`) |
| `tell` | `perform_tell` (`act.comm.c:873`), so `tell` and `reply` |
| `gossip`, `auction`, `grats`, `shout`, `holler`, `newbie` | `do_gen_comm` (`act.comm.c:1146`), and NPC gossip |
| `group` | `do_gsay` (`act.comm.c:824`) |
| `clan` | `do_ctell` (`act.comm.c:1451`) |

A `PRF_NOREPEAT` acknowledgement ("Okay.") is not a channel line and is not
sent.

### `Client.GUI`

```json
{"version":"1.7.0","url":"https://darkpawns.org/darkpawns.xml"}
```

On GMCP negotiation, when `DP_MUDLET_PACKAGE_URL` is set, and again as the
character enters the game. Mudlet installs the package at `url` and
reinstalls it whenever `version` (`mudlet/VERSION`) changes. The second offer
repairs a lost upgrade: Mudlet 5.0.1 can drop the new version when its
download lands while the profile is still saving after the old one was
removed, and an offer that finds no package installs it fresh. A client that
has this version already ignores it.

### `Client.Map`

```json
{"url":"https://darkpawns.org/darkpawns-map.xml","version":"3f9a0c1d2e4b"}
```

On GMCP negotiation, when `DP_MUDLET_MAP_URL` is set. Mudlet records `url`
as the game's map location; the Dark Pawns package also reads `version` and
loads the map (see `mudlet/README.md`).

The map is served by the game server at `/darkpawns-map.xml`
(`pkg/mudletmap`): the whole world as a Mudlet XML map, generated from the
**live** world so OLC edits reach it within five minutes, with an `ETag` of
the version so an unchanged map is never downloaded twice. Each zone is a
Mudlet area (zone *n* is area *n*+1, named as `Room.Info`'s `area`), rooms
are keyed by vnum, and each zone is laid out on the grid by walking its
exits. Dark Pawns has no coordinates of its own, so where exits don't fit a
grid (mazes, loops) a room is pushed further along its exit's direction
rather than drawn on top of another. Doors are marked but not given a state,
because resets and players change it. The site already publishes every room,
name and exit, so the map reveals nothing new.

Room.Info's `area` uses the same names, so a room mapped live lands in the
downloaded area. The two zones that share a name (`New Zone`) are told
apart as `New Zone (zone 34)` and `New Zone (zone 36)`.

## MUDcast

MUDcast is native server-side streaming to a MUDcast hub. The server owns
the stream and talks to the hub; the client only sends GMCP controls and
reads GMCP replies. No device secret or access token is ever sent over GMCP.
Operator and player setup, privacy rules and Discord go-live announcements
are documented in [`docs/MUDCAST.md`](MUDCAST.md); the reference client
commands are in [`mudlet/README.md`](../mudlet/README.md#streaming-with-mudcast-optional).

The server handles the message names case-insensitively (`gmcp.go` lowercases
the package before dispatch). A payload that must be JSON is rejected with
`MUDcast.Error` code `invalid_request` if it is non-empty malformed JSON.

### Client requests

#### `MUDcast.Pair`

Starts an RFC 8628 device pairing flow with the hub (also accepted under the
alias `MUDcast.Start`). Sending it again while a pairing or stream is active
stops and replaces the old one.

```json
{"title":"Friday raid","delay_sec":0,"allow_clips":false,"announce_discord":false,"sharing":{"combat":true,"prompt":true,"equipment":true,"socials":true,"inventory":false,"consume":false,"movement":false,"trade":false,"autoloot":false,"score":"standard","say":"mine","channels":false}}
```

An empty payload (or `{}`) is accepted. Fields:

- `title` (string, optional): trimmed. Blank defaults to `<character> on <MUD name>`.
- `delay_sec` (int, optional): requested minimum delay in seconds; negative
  values clamp to 0. The floor sent to the hub is the largest of this value,
  `DP_MUDCAST_MIN_DELAY`, and the operator policy's `delay_sec` (when the
  policy store is installed). The hub can raise the delay further; read the
  delay that actually took effect from `MUDcast.Status.effective_delay_sec`.
- `allow_clips` (bool, optional): default `false`. Opts this stream in to
  client clip requests; the hub enforces clip consent again on save.
- `announce_discord` (bool, optional): default `false`. The broadcaster's
  opt-in to one Discord go-live announcement for this stream only. It never
  enables announcements on its own: the operator's announcement switch and
  Discord destination, and the hub's public directory at the publication
  horizon, must also allow it. Never saved between streams.
- `sharing` (object, optional): per-stream event scope with the same keys as
  the server policy's scope: `combat`, `prompt`, `equipment`, `socials`,
  `inventory`, `consume`, `movement`, `trade`, `autoloot` (bools), `score`
  (`"off"`, `"standard"`, `"full"`), `say` (`"off"`, `"mine"`, `"everyone"`),
  `channels` (bool). The server narrows it field by field against its
  policy (`policy.Narrow`): boolean categories are `policy && request`,
  `score` and `say` take the less permissive of the two, `say` is further
  capped at `"mine"`, and `channels` is always `false`. Unknown keys (such as
  the retired `include_party_chat`) are ignored. Omitted `sharing` gives the
  legacy room-only scope (no event categories).

#### `MUDcast.Mask`

```json
{"mode":"map"}
```

`mode` is trimmed and lowercased: `"none"`, `"map"` or `"blackout"` (anything
else is refused with `invalid_mask`). Requires an active stream (`not_live`
otherwise). `"none"` and `"map"` also require a playing session
(`unauthenticated`); `"blackout"` stays available even if the session is no
longer playing.

Local suppression starts immediately on enqueue, so nothing queued under the
old mask publishes while the change is unconfirmed. The mask change takes
effect when the hub acknowledges it, announced with `MUDcast.Status`.
Blackout also permanently blocks a Discord announcement for the current
stream, even if the mask is later lifted.

#### `MUDcast.Panic`

```json
{"reason":"optional note"}
```

`reason` (string, optional) is trimmed and passed to the hub purge request.
No playing-session gate applies: panic is a safety control. Requires a live
stream (`not_live` otherwise).

The server immediately drops unpublished buffered frames, sets local
suppression and mask `blackout`, and replies at once with `MUDcast.Status`
carrying `mask:"blackout"` before the hub purge finishes. Panic permanently
ends the stream's chance of a Discord announcement. If the hub does not
confirm the purge, the server fails closed (`panic_failed` error and
`MUDcast.Status` `stopped`).

#### `MUDcast.Clip`

```json
{"title":"Boss pull","seconds":30}
```

`title` (string, optional) defaults to `"Clip"` when blank. `seconds` (int,
optional) must be from 0 to 3600; it is the offered clip length, and the hub
chooses the published window.

Requires a playing session (`unauthenticated`), a live stream (`not_live`),
and `allow_clips: true` on this stream (`clips_disabled`). Only one clip save
may be in flight at a time (`clip_failed`). `MUDcast.ClipCreated` is sent only
after the hub confirms the save.

#### `MUDcast.Stop`

```json
{}
```

Cancels a pending pairing or stops a live stream, then sends
`MUDcast.Status` with `state:"stopped"`. Disconnecting also stops an active
pairing or stream.

### Server messages

#### `MUDcast.PairCode`

```json
{"code":"DARK-1234","verify_url":"https://hub.example.org/device","verify_url_complete":"https://hub.example.org/device?code=DARK-1234","expires_in":300}
```

Sent when the hub issues a device code. `code` is the public user code to
type on the hub's verification page; `verify_url` is that page's URL;
`expires_in` is the code lifetime in seconds. `verify_url_complete` (the URL
with the code pre-filled) is omitted when the hub supplies none. The Dark
Pawns package deliberately ignores `verify_url_complete` and displays
`verify_url` and `code` separately after validating both.

#### `MUDcast.Status`

```json
{"state":"live","url":"https://hub.example.org/watch/abc123","stream_id":"str_123","effective_delay_sec":30,"mask":"none","sharing":{"combat":true,"prompt":true,"equipment":true,"socials":true,"inventory":false,"consume":false,"movement":false,"trade":false,"autoloot":false,"score":"standard","say":"mine","channels":false}}
```

```json
{"state":"stopped"}
```

`state` is `"live"` or `"stopped"`. The fields with `omitempty` (`url`,
`stream_id`, `effective_delay_sec`, `mask`, `sharing`) are omitted when empty
(`effective_delay_sec` is omitted when 0):

- Initial live status (hub accepted the stream): `url` (watch link),
  `stream_id`, `effective_delay_sec` (the hub's delay), `mask` (`"none"`),
  and `sharing` (the narrowed scope granted for this stream) only if the
  pair request carried a `sharing` object.
- Mask update or panic acknowledgement: `state:"live"`, `url`, `stream_id`,
  `effective_delay_sec` (which the hub may have raised), and the new `mask`
  (`"none"`, `"map"` or `"blackout"`). No `sharing` is attached, so a client
  should only report the granted scope from a status that carries it.
- Stop (from `MUDcast.Stop`, hub shutdown, unconfirmed critical frame or
  connection loss): `state:"stopped"` with the optional fields omitted.

#### `MUDcast.ClipCreated`

```json
{"url":"https://hub.example.org/clips/clip123"}
```

Sent only after the hub saved a clip requested by `MUDcast.Clip`. Its `url`
is built from the validated clip ID returned by the hub.

#### `MUDcast.Error`

```json
{"code":"not_live","message":"No active MUDcast stream"}
```

`code` is a stable machine-readable code and `message` is a short human
explanation. Current codes: `unauthenticated`, `disabled`, `invalid_request`,
`invalid_mask`, `not_live`, `pair_failed`, `expired_token`, `access_denied`,
`invalid_hub_url`, `connect_failed`, `disconnected`, `mask_failed`,
`panic_failed`, `clips_disabled`, `clip_failed`. An error does not by itself
end a live stream (for example a refused clip leaves it running); check
`MUDcast.Status` for stream state. Some stream failures also send
`MUDcast.Status` `state:"stopped"` alongside the error (for example an
unconfirmed critical frame or a dropped hub connection).

## Prompt marking (EOR)

The server also offers `IAC WILL EOR`. A client that answers `IAC DO EOR`
gets `IAC EOR` after every prompt, which is how Mudlet tells a prompt from a
line still being written. It is a telnet command, never shown, and a client
that declines receives none.

## MSSP

MSSP advertises `GMCP 1`, `MCCP 1` and `ANSI 1` alongside the existing fields.
When the TLS telnet port runs (`-telnet-tls-port`), MSSP also carries
`TLS <port>` and `HOSTNAME <certificate name>`; Mudlet reads them to offer the
encrypted port to a player who connected in plaintext. The operator's name,
website, contact, Discord, icon and location come from the `DP_MSSP_*` settings
([Directory listing](portable-hosting.md#directory-listing-mssp)); `PORT` is the
bound plain telnet port.
