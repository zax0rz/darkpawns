---
title: "Play in Mudlet"
description: "Set up Mudlet for Dark Pawns: connect over TLS, get the dock with your health, a map of the whole world and chat, and fix it if the dock goes missing."
type: guide
audience: players
verified: v1.0.1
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

The game's own `clear` sends terminal codes that Mudlet doesn't act on. Use `dp clear`.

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
