---
title: "Can't connect or sign in"
description: "Fix a Dark Pawns connection that won't open, a name or password the game refuses, a forgotten password, or a character left standing after a dropped line."
type: troubleshooting
audience: players
verified: v1.0.1
---

Use this page when you're trying to play on darkpawns.org and something stops you before, during or just after login. If you run your own server, go to [Players can't connect](/docs/host/players-cannot-connect/).

## The connection fails or times out

**Why it happens:** The address or port is wrong, your network blocks the port, or the server is down.

**Fix it:**

1. Look at the server line at the bottom of any page on this site. If it says the server is offline, wait and try again, or tell us on [Discord](https://darkpawns.org/discord/).
2. Open the [web client](/play/), which runs in your browser. If it connects, the game is fine and the trouble is in the program you're using or a blocked port.
3. In a separate MUD client, a program such as Mudlet, check the address: host `darkpawns.org`, port `7778` with TLS (sometimes called Secure or SSL) turned on. TLS keeps your password private.
4. If the program has no TLS setting, use port `7777`. Anything you send there can be read on the way, your password included.

## "Invalid name, please try another"

**Why it happens:** Names are 2 to 20 letters, with no spaces, numbers or punctuation. The game also refuses ordinary words it reserves and names on its banned list. You also see this for your own character when another window or program is partway through signing in with the same name.

**Fix it:** If the character is yours, close the other window and connect again. Otherwise, type a different name at the `Name:` prompt.

## "Illegal password"

**Why it happens:** You're choosing a new password, and the original game's limits still apply: 3 to 10 characters, and not your character's name.

**Fix it:** Type a password that fits. Use one you don't use anywhere else.

## "Wrong password"

**Why it happens:** The password doesn't match that character. The third wrong try disconnects you.

**Fix it:**

1. Reconnect, check the spelling of the character's name, and try again.
2. If it's lost, send the character's name through [the contact form](/contact/). There's no reset link, because the game never asked for your email address. Never send a password.

## The game treats your character as new

**Why it happens:** The game doesn't know the name you typed, so it offers to make a new character.

**Fix it:** When it asks `Did I get that right`, type `n`, then check the spelling and try again.

## The connection dropped while you were playing

**Why it happens:** Your network, browser or client closed the line. Your character doesn't leave with you: it stays in the game, which players call [linkdead](/docs/reference/glossary/). If it was in a fight, it keeps taking hits.

**Fix it:** Connect again as soon as you can and sign in with the same name and password. You take over the character where it stands.

## Related

- [Connect a client](/docs/play/connect-client/)
- [Your first hour](/docs/play/first-hour/)
- [Get help](/docs/support/)
