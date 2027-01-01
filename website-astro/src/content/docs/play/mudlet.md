---
title: "Play in Mudlet"
description: "Set up Mudlet for Dark Pawns: connect over TLS, get the dock with your health, a map of the whole world and chat, and fix it if the dock goes missing."
type: guide
audience: players
verified: v1.0.7
---

Mudlet is a free MUD client for Windows, macOS and Linux. The first time you connect it to Dark Pawns, it installs a package that adds a dock: your health, a map of the whole world, and a chat window. The game's text stays exactly what every other player sees.

![Mudlet connected to Dark Pawns, with the player dock, vitals and the Temple Altar map.](/media/docs/mudlet-dock.png)

## Before you start

- **Mudlet**, from [mudlet.org](https://www.mudlet.org/download/).
- **A character name.** If the game doesn't know the name, it starts a new character.

## Connect

1. In Mudlet's connection window, choose **New** and name the profile.
2. Enter the server address `darkpawns.org` and the port `7778`, and tick **Secure**.
3. Connect. Mudlet downloads the Dark Pawns package, installs it, and opens the dock on the right.
4. Log in, or create the character.

Port 7778 uses TLS, so your password stays between you and the game. Use the name `darkpawns.org` and not an IP address, because the certificate belongs to the name. If you connect to port 7777 instead, Mudlet offers to move you to the secure port. Say yes.

To play more than one character, [make a profile for each](/docs/play/connect-client/#run-a-party-of-three).

## Use the dock

- **Character line:** your name, level, race, class and gold.
- **Hit points, mana and movement:** numbers over thin bars.
- **Map:** your marker follows you from room to room. Double-click a room to walk there. In darkness, or while you're blind, the game names no room, so the map waits for the next one you can see.
- **Chat:** each channel line, as the game printed it.

The whole world map loads the first time you connect, and updates itself when the world changes. If the profile already holds a map you made, the package asks before replacing it.

## Commands

The package adds one word, `dp`. Everything else you type goes to the game untouched.

| Type | To |
|---|---|
| `dp` | see the package version and these commands |
| `dp hide`, `dp show` | put the dock away, and bring it back |
| `dp clear` | clear the main window |
| `dp clear chat` | clear the chat window |
| `dp map` | load the world map, replacing this profile's map |
| `dp share` | review what a stream may include and change it (sends nothing) |
| `dp share gameplay [on\|off]` | turn inventory, food and drink, movement, trade and auto-loot on or off together |
| `dp live [title]` | preview a broadcast with your title, clips and Discord announce choices (sends nothing) |
| `dp live confirm` | send the reviewed choices and ask for a hub pairing code |
| `dp mask`, `dp blackout`, `dp unmask` | hide room and map data from viewers, suppress stream content, clear the mask |
| `dp panic` | purge unpublished buffered stream data and black out |
| `dp clip [title]` | ask to save a clip; it counts as saved only when the hub confirms with a link |
| `dp stop` | stop your stream or cancel a pending pairing |

The game's own `clear` sends terminal codes that Mudlet doesn't act on. Use `dp clear`.

## Broadcast your session

`dp share` shows your saved preferences. `dp live` previews one broadcast.
Neither starts a stream. You approve it in your browser.

If the server operator has set up a MUDcast hub, the Dark Pawns package can
ask the server to broadcast your session. Streaming runs on the server, not
in Mudlet, and viewers watch on the hub after a delay. The server default
minimum delay is 30 seconds; the operator or the hub can set a longer one.

1. Type `dp share` to see your saved choices. Use `dp share details` for
   the full list. Mudlet saves changes in this profile. The server can
   limit what you share.
2. Type `dp live`, `dp live clips on` or `dp live discord on`, with a title
   you like after the command (for example `dp live Saturday run`). The
   package prints the exact choices for this stream. Clips and Discord
   announcements are both off unless you turn them on for this broadcast.
   For example, use `dp live discord on Saturday run` to request a post.
3. Read the review, then type `dp live confirm`. Mudlet asks the server for
   a pairing code and shows the code with a hub web address. Open that
   address in your browser, check the domain, and enter the code on the
   hub's page. Never type a hub password or token into the game.
4. Wait for Mudlet's LIVE line. It shows the delay viewers are running
   behind you.

New `dp share` choices apply the next time you pair; they don't change a
stream that's already requested or live. Changing a `dp share` setting while
a review is pending cancels that review. Type `dp share reset` to restore the
package defaults.

### What viewers see

Every stream starts with typed room views (room name, description, exits and
occupants or items visible to you), vitals, public identity (name, level,
race and class, never gold), combat status and map data. In private rooms
and player houses, room views and extra gameplay categories are withheld.
Room descriptions can identify where you are, who is with you and what is on
the floor. Use a quiet room and ask consenting players before streaming
them.

By default `combat`, `prompt`, `equipment` and `socials` are on, `score` is
`standard`, and `say` is `mine` (your own room speech only). `inventory`,
`consume`, `movement`, `trade` and `autoloot` start off and each needs both
your `dp share` choice and the operator's setting. Type `dp share gameplay`
or `dp share gameplay on` to turn all five on together, or
`dp share gameplay off` to turn all five off together. Every other choice,
including `score` and your own speech, stays unchanged. `say` `everyone`
and public channels are never available.

With `equipment` on, named items you can see are listed by their world short
name along with the glow tags your own equipment screen shows you:
`(blue glow)` while you have detect-align, `(yellow glow)` while you have
detect-magic, and `(glowing)`. Viewers can see those two detect affects from
the tags. Items renamed in play, or items you cannot see, are listed as
`Something.` with no tags. `(invisible)`, `(humming)` and `(covered)` tags
are left out. In inventory, consume, trade and auto-loot, an item renamed
in play is also listed as `Something.`.

Tells, replies, whispers, asks, other players' speech, freeform emotes,
public channels, group and clan chat, mail, private notes, staff traffic,
logins and passwords, editor and admin text, and raw command input are never
streamed. Keep private details out of room `say` anyway.

### Masks, panic and Discord announcements

- **`dp mask`** hides room views and map data from new stream frames. It
  cannot recall material already published.
- **`dp blackout`** suppresses stream content at once and stays in force
  until you clear the mask or the stream ends. Clearing a mask takes effect
  once the hub confirms it.
- **`dp panic`** drops unpublished buffered data immediately, blacks out
  the stream and asks the hub to purge it. If the hub does not confirm,
  the server stops the stream.
- **`dp stop`** (or disconnecting) stops the stream or cancels pairing. A
  normal stop does not remove clips or material already published.

With `dp live discord on`, you ask for one Discord announcement of this
broadcast. It is never saved for later streams. The server posts it only if
the operator has also enabled announcements and the hub lists your stream as
publicly watchable after its delay. The post is one line with your public
character name and watch link, never your title or room. Blackout or panic
ends that stream's chance of an announcement for good.

The full reference is in the [package
README](https://github.com/zax0rz/darkpawns/blob/main/mudlet/README.md#streaming-with-mudcast-optional).

## Did it work?

The dock is open on the right, and the map shows where you're standing. Type `dp` to see the package's version.

## If it didn't work

- **No dock, and `dp` answers `Huh?!?`.** The package isn't installed. Disconnect and connect again, and Mudlet installs it fresh. Mudlet 5.0.1 can lose an upgrade this way.
- **Still no dock.** Install the package by hand: download [darkpawns.xml](https://darkpawns.org/darkpawns.xml), then choose **Toolbox → Package Manager → Install** and pick the file.
- **You want Mudlet plain.** Uninstall `darkpawns` in the Package Manager. The dock goes with it, and the game plays the same.

## How it works

The dock is drawn from data the game sends beside its text, over a channel called GMCP. The package adds no triggers on game text. You can use the same data in your own scripts: the messages are documented in [docs/gmcp.md](https://github.com/zax0rz/darkpawns/blob/main/docs/gmcp.md), and the package's source is in [mudlet/](https://github.com/zax0rz/darkpawns/tree/main/mudlet).

## Related

- [Connect a MUD client](/docs/play/connect-client/)
- [Your first hour](/docs/play/first-hour/)
- [Can't connect or sign in](/docs/support/cannot-connect/)
