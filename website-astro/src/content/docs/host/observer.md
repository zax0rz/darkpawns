---
title: "Enable Observer"
description: "Give one spectator read-only access to a mortal on a local Dark Pawns game, check the live feed and revoke access without changing the player's login."
type: guide
audience: operators
verified: v0.1.0
---

Observer is off by default. As the server operator, you can let one spectator watch a named character without sharing the player's login. These steps use a disposable game and the Observer review build on the same computer.

## Before you start

- Use the supplied Linux review checkout (`codex/observer`) with Go 1.27.5, Python 3 and the Observer desktop app. Check that `cmd/dp-observer-grant` exists before you build.
- Use a stopped test game with an existing mortal and a copy of its SQLite database. The example uses `game.sqlite` in the checkout root. Keep any live game separate.
- Get the player's permission for the spectator, the character and any recording. An [immortal](/docs/reference/glossary/) has no feed.

:::caution
Anyone with a token can use its permissions until it expires or you revoke it. Issue one token per spectator. Run the grant command in a private terminal without session logging.
:::

## Build the review server

1. Open a terminal in the checkout root.
2. Build the game with the commit ID shown to spectators.

   ```sh
   export GOEXPERIMENT=nojsonv2
   go build -trimpath -ldflags "-X main.commit=$(git rev-parse --short=12 HEAD)" -o server ./cmd/server
   ```

3. Build the grant tool.

   ```sh
   go build -trimpath -o dp-observer-grant ./cmd/dp-observer-grant
   ```

## Give one spectator access

1. Look up the character in the test database. Replace `Wren` with the exact character name.

   ```sh
   python3 - <<'SQL'
   import sqlite3
   with sqlite3.connect("file:game.sqlite?mode=ro",uri=True) as db:
       print(db.execute("SELECT id, name, level FROM players WHERE name = ?", ("Wren",)).fetchall())
   SQL
   ```

   In the test result `[(2, 'Wren', 1)]`, the first number is the player ID and the last is the level.

2. Issue a 2-hour token using the name and ID from your own result.

   ```sh
   ./dp-observer-grant -dir "$HOME/.observer-review/grants" -players Wren:2 -ttl 2h
   ```

   The tool prints a file path, an expiry and a 64-character token. The file holds a hash of the token. You can't recover the token from it.

3. Keep the file path with your private record of the permission.

4. Give the token to that spectator through a private channel.

   This token lists Wren and permits live viewing. For rewind into retained history, include `-history` when issuing a token. To permit local recording and interval exports, include both `-history` and `-export`. These flags can expose earlier play still held by the server.

## Start the game

1. Start the review server with the same grants directory.

   ```sh
   ENVIRONMENT=development ./server -db "$PWD/game.sqlite" \
     -http-bind 127.0.0.1 -telnet-bind 127.0.0.1 -whod-port 0 \
     -observer-grants "$HOME/.observer-review/grants"
   ```

   The default game HTTP port is 4350. Players can use telnet on port 7777.

2. Enter the local game's web address in Observer's **Server address** field, `http://127.0.0.1:4350`.
3. Choose **Check compatibility**.

   The reply includes **Observer v1** and the build ID. This check needs no token.

   ![Check compatibility sits below Server address. Use the game's HTTP address and leave Observer token empty for this check.](/media/docs/observer-first.png)

4. Ask the spectator to [sign in with the token](/docs/play/observer/).
5. Have the player enter the game or reconnect.

   A player already online when you first grant access needs to reconnect. The player can use an ordinary client.

For a remote spectator, keep the game HTTP listener on loopback behind a same-host HTTPS proxy. Forward `/observer/` with the authorization header intact. Disable buffering for the event stream and keep credentials out of access logs. Give the spectator the HTTPS origin without the path. Keep the development example local.

## Did it work?

With observation enabled, Wren appears under **Sessions** after entering the game. The spectator can see her next prompt. A token for Wren alone shows no other character's session.

## Withdraw access when you're done

1. Move that spectator's grant file out of the grants directory into a private folder.

   The server checks the directory once a second and keeps other valid tokens active. Revocation can't recall an existing copy.

2. Check that the withdrawn token can no longer sign in.
3. To disable observation for everyone, restart the game without `-observer-grants`.

   The Observer paths disappear. The character's login stays the same.

## If it didn't work

- If the server refuses the directory, check that the game process can read it. On Linux and macOS, use mode `0700` for the directory and `0600` for each grant file.
- On Windows, the server does not check who can open the directory. Keep it in a folder that only your account can use. Anyone who can write there can grant themselves access.
- If the list is empty, check the name, numeric ID and expiry before the player reconnects.
- If the app can't verify the game, follow [Observer can't connect](/docs/host/observer-troubleshooting/).

## Related

- [Watch a game with Observer](/docs/play/observer/)
- [Observer events and replay](/docs/reference/observer/)
- [Run a local server](/docs/build/local-server/)
