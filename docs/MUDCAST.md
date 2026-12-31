# Native broadcasting on Dark Pawns

This build is a candidate for the MCSP v0.2 native reference. Installing a Mudlet
package alone cannot enable server capture. The game server owns the stream and
the client only sends GMCP controls. Nothing is enabled on a stock build.

## Try it locally

With Go and a checkout of the [MUDcast hub](https://github.com/mudcast/mudcast),
run this from the Dark Pawns repository root.

```sh
scripts/check-mudcast.sh /path/to/mudcast
```

Use hub revision `c4e9af4bc21f` to reproduce the SDK pin. The script builds the
hub into a temporary directory. With a prebuilt hub, set `MUDCAST_TEST_HUB` to
its executable path instead. The test uses a synthetic player and local storage.
It needs no site account, public DNS, or signing key.

## Enable an integrated server

1. Build and install this server using your [normal process](../DEPLOYMENT.md).
2. Give the game your trusted hub URL. The hub must be reachable by both
   game server and browser.

   - Direct service install: add one environment setting:

     ```sh
     DP_MUDCAST_HUB_URL=https://hub.example.org
     ```

   - Portable instance: put the URL in one instance-local file instead,
     `<instance>/mudcast-hub.url`, as a single line:

     ```text
     https://hub.example.org
     ```

     The launcher validates the file and passes it to the bundled server as
     `DP_MUDCAST_HUB_URL`; a `DP_MUDCAST_HUB_URL` inherited in the launcher's
     own environment is ignored. The URL must use `https` and name only the
     hub base: no credentials, query, fragment, or path (one trailing slash
     is fine), and the file must be a regular file, not a symlink. The URL
     never goes in `instance.json`, so older launchers and rollback keep
     working, and an update backup copies the file with the rest of the
     instance. Portable installs pass the hub URL only; the delay and
     signing settings keep their server defaults.

3. Restart the game (or the portable instance) at a planned maintenance
   window. Check startup logs before inviting a test player. An absent or
   blank hub file leaves broadcasting off; an invalid one leaves the game
   running with broadcasting disabled, a warning in the launcher log, and
   a failed `MUDcast hub` check in `doctor`. To disable, remove the setting
   (or the `mudcast-hub.url` file) and restart.
4. Use the [matching Dark Pawns Mudlet package](../mudlet/README.md#streaming-with-mudcast-optional).
   In play, type `dp live`, read the preview, then type `dp live confirm`.
   Check the hub domain and approve there. Never paste credentials into the game.
   Stop any separate client-side broadcast first. The generic `mc` aliases
   operate a different broadcaster.

The default game minimum is 30 seconds. Existing installations that relied
on the previous 90-second default should set the admin minimum to 90 before
admitting players if they want to retain it. Direct-service operators can
set a deployment floor with `DP_MUDCAST_MIN_DELAY` (0 to 3600 seconds). A
larger hub policy still wins.
Clips are off unless reviewed and enabled. Test panic with a harmless unique
room change before its deadline. Wait for confirmation and check a late-joining
viewer. A normal stop does not undo already published material.

## What is shared

In the admin console under **Staff tools → Configuration**, a HIGOD can set
**Minimum delay (seconds)** in the **MUDcast broadcasting** card and choose
what players may share. The card's value is a minimum floor: it combines
with `DP_MUDCAST_MIN_DELAY` and any player-requested `delay_sec`, and the
hub's own minimum can raise the effective delay further. Stop live streams
and cancel pending pairings before saving. The hub URL still needs to be configured separately.
Turning on the admin switch alone cannot connect a game to a hub.

On the Dark Pawns Mudlet package 1.7.0, type `dp share` to review the options
before pairing.
For example, `dp share say off` keeps even your own speech out. Use
`dp share reset` to restore the player defaults. Re-pair to apply a change.
A server limit wins over a more permissive player choice.

| Category | Fresh settings |
| --- | --- |
| Combat | Share attacks, death, wounds, XP and automatic gold awards |
| Prompt | Show a prompt from character state without command input |
| Equipment | Show the broadcaster's equipment when they check it, with the three glow tags noted below |
| Inventory | Off. When the server allows it and the player also turns it on: the items the broadcaster carries when they check, by item name only |
| Consume | Off. When the server allows it and the player also turns it on: the broadcaster's own `eat`, `taste`, `drink` and `sip` that succeeded, with the item's name |
| Movement | Off. When the server allows it and the player also turns it on: a move the broadcaster typed that did not happen, and the state of a door they met, by direction |
| Trade | Off. When the server allows it and the player also turns it on: what the broadcaster buys, and the item names a shop lists |
| Autoloot | Off. When the server allows it and the player also turns it on: the items the broadcaster's auto-loot takes, by name |
| Score | Standard. Full can also show money, bank balance and clan details |
| Say | The broadcaster’s own room speech |
| Socials | Share supported built-in social actions |

The adapter uses specific game events and retains the room and GMCP
projections for older clients. Clients that omit sharing choices get
no additional event text. Turning off a text category still leaves
the base vitals, combat status and room data. Room descriptions can
identify places, occupants and objects. Use a quiet room and consenting
players. Map masking suppresses new room views, room metadata and the
additional event text. It cannot recall a prior disclosure.

Direct room speech and built-in socials exclude forced commands, orders
and server alias expansions. The server cannot distinguish a client-side
macro from typed input. Check client triggers before enabling speech.
Automatic gold awards can appear during combat even if balances stay hidden.

Equipment names follow inventory's rule: a visible item that nothing has
renamed is listed by its world short name, and a renamed or unseen item is
"Something." with no tag. A named item keeps three glow tags from the
broadcaster's own equipment screen: `(blue glow)` when the broadcaster has
detect-align up, `(yellow glow)` when they have detect-magic up, and
`(glowing)`. The `(invisible)`, `(humming)` and `(covered)` tags are left out.
Because the blue and yellow tags depend on the broadcaster's active
detect-align and detect-magic affects, a viewer can see from the stream that
those affects are up.

Inventory needs two yeses. It is off in the server's first-run settings and
off in the Mudlet package's defaults; a stream carries it only when the
operator allows it and the player chooses `dp share inventory on` before
pairing. The server lists a carried item by the name the world gives it,
and only while nothing in play has renamed it. An item a player molded, an
item that took its wearer's name, money, mail, and anything made without a
world name is carried but listed as "Something.". The stream never carries
an item's weight, properties or contents, or anything written on it. An
older Mudlet package never asks for the category and is never granted it.

Consume, movement, trade and autoloot need the same two yeses, chosen with
`dp share consume on` and so on before pairing. Each is typed from the game's
state at the moment of the act, never read from what the game printed, and
sends less than the player's own screen shows:

- Consume: the command that succeeded and the item's name. Not the liquid,
  not whether the food was poisoned or what the mouthful did to the
  character, and not a refused bite.
- Movement: a move in a direction the broadcaster typed that did not happen,
  for the three reasons that are theirs alone (no way, need a boat, too
  exhausted), and the state of a door their typed move, look or door command
  met. Never a door's name, which for a concealed exit is what concealment
  keeps. A failure that is about someone else, such as another player in the
  next room, a master or a mount, is not sent. Neither is a move whose
  direction the game picked (flee, a follower's step, `enter`, `leave`).
- Trade: what the broadcaster bought and the item names a shop listed. Not
  prices, the purse, how many are in stock, or anything the shopkeeper says.
- Autoloot: each item the broadcaster's auto-loot took after a kill. Not
  coins, not whose corpse, and not a `get` the broadcaster typed.

Item names follow inventory's rule, so an item renamed in play is
"Something." here too. As with speech, acts run through server aliases,
forced commands and orders are not the broadcaster's own and are not sent.

Closed by decision, with no category of their own:

- Food and drink: a refused use, and `quaff`, `use`, `fill` and `pour`.
- Movement: a move that happened (the room view carries the room), a failure
  that is about someone else, and a move whose direction the game picked.
- Shops: `sell` and `value`, and every refused `buy` or `list`.
- Items: a `get` the broadcaster typed, and `put`, `drop`, `give`, `junk` and
  `donate`.

An older Mudlet package cannot ask for consume, movement, trade or autoloot,
so it is never granted them. They need a package whose `dp share` lists them.

A policy saved from this version has an `inventory` key, and `consume`,
`movement`, `trade` and `autoloot` keys. A server from before those keys
refuses that file and keeps broadcasting disabled, with
`MUDcast policy file unusable; native broadcasting disabled until it is
repaired or removed` in the log, until the keys are removed from the file or
the file is deleted (an absent file restores the first-run settings). A file
saved before those keys existed loads with those categories off.

In private rooms and player houses the adapter withholds room views,
room metadata and additional gameplay text. Base status and vitals can
still update. Use blackout for full suppression.

Tells, replies, whispers, asks, other players' speech, freeform emotes,
public channels, group and clan chat, mail, private notes, staff traffic,
logins and passwords, editor and admin text, and raw command input have no
broadcast category. Other players' speech and public channels stay out
until the game can verify speaker permission. Never put private
information into a shared `say` message.

## Discord go-live announcements

Off by default, and off until three separate yeses are in place. When they
are, the server posts one line to its Discord channel for a stream that has
become publicly watchable: the broadcaster's public character name and the
hub's watch link. Never the title, a room, or anything from the stream.

- As a HIGOD, set up and enable the Discord alerts destination under
  **Staff tools → Notifications**. On **Staff tools → Configuration**, under
  **MUDcast broadcasting → Discord stream announcements**, turn on
  **Announce new streams**. The switch leaves unrelated alerts alone.
  Pausing the destination, replacing its webhook or removing its credentials
  turns announcements off. The consent belongs to the destination, not to
  one webhook: after a replacement, turn the switch on again. A webhook
  from `DP_NOTIFY_DISCORD_WEBHOOK` does not keep the consent across a
  restart: each startup turns announcements off, because the environment
  can change the webhook between runs. To keep the consent across
  restarts, save the webhook under **Staff tools → Notifications** instead.
- In the Dark Pawns Mudlet package 1.7.0, use `dp live discord on [title]` to
  request an announcement for this broadcast only. Review the choices before
  `dp live confirm`. Older packages never request an announcement.
- The hub must list the stream in its public directory, live, as that
  character's stream. The directory advances only at the publication
  horizon, so an announcement cannot run ahead of the delay. A stream the
  hub does not list is never announced, whether it is still inside its
  delay, unlisted, revoked, or stopped early.

Two similarly named settings belong to these different layers. The
broadcaster's per-stream GMCP field `announce_discord` (set by `dp live
discord`) is their yes for one broadcast and is never saved. The operator's
`announce_stream_live` in the notification settings is what **Announce new
streams** saves on the server. Neither one turns the other on.

The hub's link must agree with the hub URL the server was given, and that
URL must be public `https`: a plaintext or loopback hub, such as a local
test hub, never produces an announcement. One line per stream, and one per
character in ten minutes, so a stop and re-pair does not post twice. A
blackout or a panic ends a stream's chance for good. Map masking, an
invisible character and a switched session hold the announcement until
they clear, for at most ten minutes past the stream's own horizon. A test
send from the console is a test line, not an announcement.

## Optional domain verification

Domain verification is separate from privacy. For an operator who controls the
MUD domain, generate a key with the hub CLI, publish only the public part in
`/.well-known/mudcast.json`, and configure `DP_MUDCAST_DOMAIN`,
`DP_MUDCAST_SIGNING_KID` and `DP_MUDCAST_SIGNING_KEY` in the game's private
service environment. Portable instances do not pass these through (see
step 2), so verified streaming needs a direct service install. Never add a
private key to a client package. Check the
hub's verified status before advertising a verified stream. A successful
unsigned stream exercises the adapter only.

## Porting effort

Against Dark Pawns d7b8780c0, the first reference patch adds 36 lines to five
existing session files, 193 lines to server startup, 1,813 lines in three Go
adapter files and 319 lines in the Mudlet control module. These counts exclude
tests, generated XML and supporting edits. The single hub setting applies
after integration. For a new engine, first identify where it can distinguish
a public room observation from private text before rendering. Start with that
event and test it alongside a private message through a real hub.
