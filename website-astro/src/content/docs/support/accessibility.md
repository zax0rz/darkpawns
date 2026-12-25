---
title: "Accessibility"
description: "Play Dark Pawns with a screen reader or a keyboard, cut down the text the game sends, and set up your own server with plain prompts, one line at a time."
type: explainer
audience: players
verified: v1.0.1
---

Dark Pawns is played by typing commands and reading text, so you can play it without seeing a picture or touching a mouse. This page covers what helps, and what doesn't work yet.

## Which client should I use with a screen reader?

A MUD client is a program for playing games like this one. Any that works with your screen reader will work here, because the game sends text. If you already have one, use it: [Connect a client](/docs/play/connect-client/) has the address and ports.

The [web client](/play/) also has a **Screen reader** button in the bar above the game. Turn it on and new game text is announced as it arrives. Your browser remembers the choice. On a phone or in a narrow window, once you're playing, press **Options** first.

## Can I play with only a keyboard?

Yes. In the web client:

- type in the box below the game text and press Enter to send;
- press the Up and Down arrows to bring back earlier commands;
- press Page Up and Page Down to scroll the game text;
- press Tab and Shift+Tab to reach the other controls;
- press Escape in the side panel to go back to the box.

While you make a character, a panel explains each question and has a button for each answer. You never need the buttons: type the letter the game asks for.

## Can I make the game send less text?

Each of these is a command you type in the game. Type `brief` or `compact` again to undo them, and `color on` to bring color back.

| Type | To |
| --- | --- |
| `brief` | skip room descriptions and keep the room's name, people and objects |
| `compact` | drop the blank line after each command |
| `color off` | turn off color, which also removes the color codes from the text |

`help BRIEF` has a fair warning: skip the descriptions and you'll miss "small but vital hints".

## Can I set up my own server without the full-screen setup?

Yes. Run `darkpawns setup --plain`. It asks one question per line and never redraws the screen. `darkpawns status` and `darkpawns update` take `--plain` too.

## What hasn't been checked

The site and web client are checked with automated tools. They haven't been tested with a real screen reader, so expect rough edges. If something here doesn't work with your screen reader or your hands, [tell us](/contact/). Say which client or browser you use and where it went wrong.

## Related

- [Connect a client](/docs/play/connect-client/)
- [Color](/docs/play/color/)
- [Get help](/docs/support/)
