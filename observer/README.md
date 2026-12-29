# Dark Pawns Observer

Dark Pawns Observer is a read-only desktop app for watching and replaying Dark Pawns character sessions. This guide is for maintainers reviewing the code and packages. Run the examples from `observer/` unless the section specifies the repository root.

## Source documents

- [Design system](DESIGN.md) records the app's colors, type, layout and components.
- [Watch a game](../website-astro/src/content/docs/play/observer.md) walks through the sample and live controls.
- [Connection help](../website-astro/src/content/docs/host/observer-troubleshooting.md) covers missing sessions and recordings.
- [Spectator start notes](packaging/START.txt) ship inside every package.
- [CI workflow](../.github/workflows/observer.yml) defines the gates.
- [Observer events and replay](../website-astro/src/content/docs/reference/observer.md) lists permissions, events and limits.
- [Enable Observer](../website-astro/src/content/docs/host/observer.md) covers grants and revocation for operators.

## Toolchain

| Tool | Version |
| --- | --- |
| Go | 1.27.5, from `go.mod`, with `GOEXPERIMENT=nojsonv2` |
| Node | 22.24.0, from `.node-version` |
| Python | 3.12 |
| Wails CLI | v3.2.0 |
| Linux | GTK 3 and WebKitGTK 4.1 |
| Windows | NSIS 3 to build (CI fallback 3.11). WebView2 runtime to run. |
| macOS | Xcode command line tools, deployment target macOS 12.0 |

The primary references for Wails setup are [Wails installation](https://v3.wails.io/getting-started/installation/) and [Wails releases](https://github.com/wailsapp/wails/releases).

On Debian or Ubuntu, install the build libraries.

```sh
sudo apt-get install -y build-essential pkg-config libgtk-3-dev libwebkit2gtk-4.1-dev
```

## Set up

```sh
export GOEXPERIMENT=nojsonv2
go install -tags desktop,gtk3 github.com/wailsapp/wails/v3/cmd/wails3@v3.2.0   # use -tags desktop on macOS and Windows
npm ci --prefix frontend
python3 scripts/build.py bindings
```

The build script stops if the Go or Node version differs from the pinned version, if `frontend/node_modules` is missing, or if `frontend/bindings` is missing.

## Build and package

| Goal | Command |
| --- | --- |
| Development build with dev tools | `python3 scripts/build.py build --dev` |
| Release build | `python3 scripts/build.py build` |
| Packages for this computer | `python3 scripts/build.py package` |
| Windows packages from any host | `python3 scripts/build.py package --target windows` |
| Regenerate or check desktop icons | `python3 scripts/generate_icons.py` (`--check` verifies). Needs Pillow. |
| Other architecture | add `--arch arm64` or `--arch amd64` |

The Linux binary lands at `bin/linux/amd64/dark-pawns-observer`. The Windows binary lands at `bin/windows/amd64/Dark Pawns Observer.exe`. Packages and a `.sha256` file land in `out/`.

| Target | Packages |
| --- | --- |
| Linux | `.deb` and portable `.tar.gz` with `install.sh` |
| Windows | `.zip` and NSIS `-setup.exe` |
| macOS | `.dmg` holding `Dark Pawns Observer.app` |

Package names follow `dark-pawns-observer-<version>+<commit>-<target>-<arch>`. The version comes from `frontend/package.json`. Uncommitted changes add `.dirty`. File times come from the last commit through `SOURCE_DATE_EPOCH`. The build uses `-trimpath`, `-mod=readonly` and locked npm packages. `NOTICES.txt` collects licenses for every linked module.

Build Linux and macOS packages on those systems. The script refuses to run if a leftover `observer_windows_<arch>.syso` exists. Inspect that file before you remove it.

Run `bin/linux/amd64/dark-pawns-observer` after a native Linux build. Select **Watch a sample** for the offline party. For the live fixture, run `python3 tests/party.py "$dir" --interactive` after building the two test binaries below. Copy the loopback address and the contents of the private token file into Observer. Type `Wren inventory` in the fixture terminal. Finish with `/end`.

## Release status

- **No publishing.** The build script never signs, installs or uploads. CI has read-only repository access.
- **Unsigned review builds.** CI keeps packages as artifacts for 7 days for manual review. Follow your organization's signing rules before any wider release.
- **Native testing is separate.** Each operating system tests its own packages on its own runner.
- **CI.** The workflow runs on pull requests that touch Observer, server or packaging paths, and on manual dispatch. Ubuntu 24.04, macOS 15 and Windows 2025 run independently with a 45 minute limit.

## Design choices

**Wails v3.** Electron was the realistic alternative. Wails runs the Go replay engine and the server's `pkg/observer/wire` types in the same process and uses the system web view. This keeps packages small and avoids shipping a browser engine. The cost is three native web views to test, which is why each platform has native checks.

**Resumable server-sent events.** WebSocket was the alternative. The feed only flows from server to viewer, so a one-way stream fits. Server-sent events use plain HTTP, pass through an ordinary HTTPS proxy and carry the bearer token in a normal header. Streams renew after 18 seconds. With history permission, the viewer resumes from the last durable `Last-Event-ID`. The game WebSocket accepts commands. A separate GET-only endpoint keeps this path independent of play.

**One column, one stage, one bar.** The column lists who is playing and past runs, named by their goal. The stage shows the game. Whatever passes between an owner and their character happens in the bar at the bottom. The game keeps room for its 80 columns, so the runs column folds first in a small window.

**Three voices, two shades.** The serif is the character's: a name, a goal, a choice. The mono is the game's. Everything the app says is in the system's own font. The page follows the desktop's light or dark setting unless its owner picks one in Settings, and on Linux the menus take the page's colors. The game pane stays dark in both because the game's colors are made for a dark ground. The website keeps its own paperback look.

**Native menus.** The menu bar, the right-click menu on a run, file drops and the single window come from Wails. A menu only tells the page what was picked, so a menu and a button run the same code.

## Trust and visibility

- The operator issues one 64-character token per spectator with `dp-observer-grant`. The server stores only a hash.
- A token names exact characters and grants Roster, Live, History or Export. Recording requires History and Export. Active sessions require Live as well. The desktop needs Roster.
- HTTPS is required off loopback.
- The server rechecks grants every second. A bad token gets 401 and missing scope gets 403.
- Login secrets, editor input and private channels never appear as text. Only a granted, unswitched mortal can start a feed at entry or reconnect.
- Visible room, exits, target, equipment, abilities and effects come from that character's perspective. Prompt copies travel with the queued message. Server producers never wait for spectators. They report gaps on overflow. No hidden commands or wizard snoop are involved.
- The importer reads only selected local files. It treats unclassified text conservatively and omits unsupported lines. Keep raw recordings private. A redacted interval is a separate evidence file and cannot reconstruct a session.
- The app never asks for a player password. A remembered token goes only to the system keyring. `preferences.json` holds addresses, the retention period and each server's choices to stay signed in and keep runs. Both are ticked for a new server. Observer signs in to the last remembered server when it opens, unless the viewer signed out.
- A copied moment link grants no access.
- The only command line flag is `--smoke`, which opens a throwaway library, checks startup and quits.

## Limits

| Item | Limit |
| --- | --- |
| Server retention | 64 sessions, each up to 8,192 events or 4 MiB |
| Temporary viewing | 4,096 events or 1 MiB per perspective, cleared at sign out |
| Saved recordings | 2,000,000 events or 2 GiB per perspective |
| Import | 128 files, each up to 2 GiB |
| View, timeline, search | 140 events, 180 points, 50 matches per page |

## Security limitations

- Packages are unsigned, so operating systems may warn on first launch.
- Anyone holding a token keeps its rights until expiry or revocation. Revocation cannot recall copied data.
- Client input cannot tell a person from a script.
- The local library is unencrypted. Protect the user account.
- Uninstalling leaves personal data in place.

## Library data

The library sits in the user configuration folder.

| System | Folder |
| --- | --- |
| Linux | `$XDG_CONFIG_HOME/DarkPawnsObserver/`, normally `~/.config/DarkPawnsObserver/` |
| macOS | `~/Library/Application Support/DarkPawnsObserver/` |
| Windows | `%AppData%\DarkPawnsObserver\` |

It holds `library.sqlite` (SQLite schema 3), `preferences.json` and `window.json` with the last window size and shade. The sample lives in memory and leaves nothing here. Version 2 adds event size accounting and secure FTS deletion. Version 3 repairs orphan events and notes from earlier review builds. Migration runs on open. A newer schema is refused.

**Retention.** The default keeps recordings for 30 days from their last local append, including favorites. The app prunes at startup and whenever the setting changes.

**Notes.** Bookmark notes stay in the local library, separate from events. Interval exports drop notes, names, arguments and transcript text. Notes on a temporary live view are discarded at sign out.

**Back up.** Quit the app. Copy the whole folder, including every file whose name starts with `library.sqlite`.

**Upgrade.** Back up first, install the new build, then open the library.

**Roll back the app.** Quit, install the older build, and restore the backup taken before the upgrade. Keep the newer folder aside, because recordings made after the upgrade exist only there.

**Roll back the server.** Observer only reads from the game. Test against a copy of the game database. Grant files live apart from player saves. To disable Observer, restart the game without `-observer-grants`. Player logins and saves stay unchanged.

## Tests

Run these from `observer/` with `GOEXPERIMENT=nojsonv2` exported. Use tags `desktop,gtk3` on Linux and `desktop` elsewhere.

```sh
npm test --prefix frontend
python3 scripts/build.py bindings
git diff --exit-code -- frontend/bindings
go vet -tags desktop,gtk3 ./...
go test -count=1 -race -tags desktop,gtk3 ./...        # Windows omits -race
golangci-lint run --build-tags desktop,gtk3 ./...      # golangci-lint v2.15.0
```

Browser checks for keyboard use, layout, accessibility and replay run in Chromium.

```sh
(cd frontend && npx --no-install playwright install --with-deps chromium)
npm run build:test --prefix frontend
OBSERVER_UI=1 go test -tags observerui -count=1 -v -run '^TestBrowser$' .
```

The desktop notification test plays the part of the notification service, so give it a private session bus.

```sh
OBSERVER_POPUP=1 dbus-run-session -- go test -tags desktop,gtk3 -count=1 -v -run '^TestPopup$' .
```

Server contract tests run from the repository root. `tests/vanilla.py` needs `inetutils-telnet`.

```sh
dir=$(mktemp -d)
go test -race -count=1 ./pkg/observer/...
go test -race -count=1 -run '^(TestObserver|TestPracticeCache)' ./pkg/session
go build -trimpath -ldflags "-X main.commit=$(git rev-parse --short=12 HEAD)" -o "$dir/server" ./cmd/server
go build -trimpath -o "$dir/grant" ./cmd/dp-observer-grant
python3 observer/tests/local.py "$dir"
python3 observer/tests/vanilla.py "$dir"
python3 observer/tests/party.py "$dir"
```

Return to `observer/` with `cd observer`. The native Linux GUI test uses the same folder and must run with the system Python at `/usr/bin/python3`. It needs Xvfb, xauth, dbus-run-session, gdbus, `xdotool`, `at-spi2-core`, `python3-gi` and `gir1.2-atspi-2.0`.

```sh
/usr/bin/python3 -B tests/desktop_linux.py "$dir"
```

Package checks per platform.

| System | Check |
| --- | --- |
| Linux | `xvfb-run -a dbus-run-session --config-file="$PWD/tests/session-bus.conf" -- ./tests/package-linux.sh <name>` |
| macOS | Verify the `.sha256`, mount the DMG, copy the app, run `dark-pawns-observer --smoke` |
| Windows | `./tests/package-windows.ps1` |

## Performance tests

Both are opt-in. Run one at a time. The live test also checks ordering, party membership and sample completeness.

```sh
OBSERVER_BENCH=1 go test -count=1 -v -run '^TestDay$' ./internal/replay
OBSERVER_LIVE_BENCH=1 go test -count=1 -v -run '^TestSustained$' ./internal/replay
```

`TestDay` writes 432,000 events across 5 sessions and measures seek, search and timeline speed. `TestSustained` streams 8 sessions at 80 events per second and needs POSIX folder permissions, so it skips on Windows.

## Watching a harness's choices

A program such as Pawn Harness can say why its character acts. Name it in a JSON file that only you can read, and start Observer with `OBSERVER_HARNESS` set to that file's path:

```json
{
  "Origin": "http://127.0.0.1:4391",
  "World": "live",
  "Command": ["/absolute/path/to/pawn"],
  "Env": { "PAWN_MISSION": "1", "PAWN_DB": "/absolute/path/to/pawn.db" }
}
```

For characters on that server, Observer runs the command with `mission.decisions --json` and shows a **Choices** panel: what the character picked, what the game said back and the odds of each option. When a character asks for help, Observer opens a strip for your answer on every screen, and raises a desktop notification if its window isn't in front. An answer runs `mission.answer`, and **Carry on without help** runs `mission.resume`. A goal in your own words ends only when you say so: the same strip asks whether it's done, and **Yes, it's done** runs `mission.answer` with `"done": true`. All of these go to the harness, never to the game. The panel can show game text that the server's privacy filter hides, so it reads only from your own machine. Exports don't include it.

To send a character out from Observer, add two more fields:

```json
"Start": ["/absolute/path/to/start-program"],
"Characters": ["Wren"]
```

While you're signed in to that server, Observer shows **Start** for each character. It gives the program `{"character":"Wren","goal":"bread-water"}` on standard input. The goal is what you typed under **What should Wren do?**, or `bread-water` or `water-bread` for the two errands the harness checks by itself. The program gets the character ready, leaves the errand running and prints `{"id":"..."}` within two minutes, or `{"error":"..."}` to say why it couldn't. Keys and passwords stay with that program. Observer opens the session once the character has made a choice, and **Stop errand** runs `mission.stop`.

To choose the model that plays, add one more:

```json
"Models": ["/absolute/path/to/models-program"]
```

**Settings** then lists what that program prints. It reads `{}`, or `{"check":"jev"}` when you press **Check**, and answers in the format of `mission.models --json`. The program can load your keys and run that command. Observer learns which key a model needs and whether there is one, never the key. Your choice goes to the start program as `"model"`.
