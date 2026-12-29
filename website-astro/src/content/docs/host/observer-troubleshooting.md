---
title: "Observer can't connect or a session is missing"
description: "Check a Dark Pawns Observer address, expired token, empty character list or interrupted stream, and find out why a session wasn't saved."
type: troubleshooting
audience: operators
verified: v0.1.0
---

Start with **Check compatibility**. It tests the game address without sending an observer token. Use these checks with the spectator who reported the problem. Keep tokens and player passwords out of screenshots and logs.

## Observer v1 unavailable

**Why it happens**

The spectator may be using the telnet port or a server without observation enabled.

**Fix it**

1. Check that **Server address** contains the game web address without a path. Use `https://game.example.org` as the pattern for a remote game.
2. On the game computer, check the local HTTP address with your configured port, such as `http://127.0.0.1:4350`.
3. If that check fails, verify the running build and [enable Observer](/docs/host/observer/).
4. Choose **Check compatibility** again.

   A compatible server returns **Observer v1** and a build ID.

## Server unreachable

**Why it happens**

The game may be offline, the proxy may redirect the request or the address may fail the certificate check.

**Fix it**

1. Check the HTTP listener on the game computer using [Players can't connect](/docs/host/players-cannot-connect/).
2. For remote play, verify that the certificate covers the host in **Server address**.
3. Give the spectator the final HTTPS address because Observer refuses redirects.

## Access denied or expired

**Why it happens**

A missing, expired or withdrawn token stops access. A grant without roster permission can't open the session list.

**Fix it**

1. Check the expiry and permissions on the spectator's grant file. If every token stops working at once, check the server log for a grants directory error.
2. Check the whole grants directory for unreadable, malformed or duplicate JSON files. A failed reload denies access to everyone until a valid reload.
3. If the token has expired, [issue a new token](/docs/host/observer/) with the player's permission.
4. Have the spectator enter that token under **Observer token** before choosing **Sign in**.

   If the keyring is locked, leave **Remember token in system keyring** clear to sign in without storing it.

## No sessions available

**Why it happens**

The token lists only granted characters with a matching name and player ID. Observation begins at entry or reconnect.

**Fix it**

1. Check the exact character name and ID against the running game's database.
2. Check that the player chose a mortal character. An [immortal](/docs/reference/glossary/) has no feed.
3. If the player was already online when you first granted access, ask them to reconnect. Otherwise, have them enter the game.
4. Clear the character search under **Sessions** and choose **All**.

## The feed says Interrupted or misses part of a fight

**Why it happens**

The spectator lost the connection or fell behind the history the server still holds.

**Fix it**

1. Check the game address from the spectator's computer while Observer retries.
2. If the address works but events arrive in bursts, check that the HTTPS proxy passes `/observer/live` without buffering.
3. Check the grant for history permission before expecting a replay of missed events.
4. After the connection returns, choose **Follow live**.

   Missing events stay marked when play resumes beyond the retained history. Restarting the server starts a new run and clears its in-memory history.

## The recording is missing after restart

**Why it happens**

Temporary viewing ends when Observer closes. Saving also requires permission and a recording within the local retention period.

**Fix it**

1. Check **Sessions → Saved** and clear any search text.
2. Check the retention period under **Library settings → Days to keep**. The limit includes bookmarked recordings.
3. For the next session, confirm that the grant includes history and export permissions.
4. Have the spectator select **Record permitted sessions locally** before signing in.

   A session marked **Recording** is being saved. A new token can't restore a deleted recording.

## Related

- [Enable Observer](/docs/host/observer/)
- [Watch a game with Observer](/docs/play/observer/)
- [Observer events and replay](/docs/reference/observer/)
