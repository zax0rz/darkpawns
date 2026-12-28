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

The default game minimum is 90 seconds. Override with
`DP_MUDCAST_MIN_DELAY` (0–3600 seconds). A larger hub policy still wins.
Clips are off unless reviewed and enabled. Test panic with a harmless unique
room change before its deadline. Wait for confirmation and check a late-joining
viewer. A normal stop does not undo already published material.

## What is shared

The adapter projects a viewer-visible room observation and a small set of
GMCP fields. It leaves ordinary socket output alone. This means combat state
rather than blow-by-blow narration. Chat, mail, player commands and arbitrary
text have no route into the stream. Room content can still identify occupants
and places. Obtain consent and use a test character. Map masking suppresses
new room observations and room metadata. It cannot recall a prior disclosure.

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
