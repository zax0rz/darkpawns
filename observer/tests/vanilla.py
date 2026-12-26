"""Local-only end-to-end fixture. Pass a directory with server and grant binaries.

The player is the system telnet program on a private pty. The operator, the
game, the viewer and the player do not share a socket. With --interactive the
fixture pauses at each milestone for a packaged desktop or manual review.
"""
import contextlib
import hashlib
import json
import os
from pathlib import Path
import pty
import re
import select
import shutil
import signal
import sqlite3
import sys
import tempfile
import time

from local import BIN, api, create, game, grant, setup


@contextlib.contextmanager
def mortal(port):
    binary = shutil.which("telnet")
    if not binary:
        raise RuntimeError("Install a vanilla telnet client first")
    pid, fd = pty.fork()
    if not pid:
        os.execve(binary, [binary, "127.0.0.1", str(port)],
                  {"TERM": "vt100", "HOME": "/nonexistent", "LANG": "C"})
    try:
        def read(line=None):
            if line is not None:
                os.write(fd, line.encode() + b"\r")
            result = b""
            while select.select([fd], [], [], (1.6 if line == "testpass42" else 0.5) if result else 5)[0]:
                part = os.read(fd, 16384)
                if not part:
                    break
                result += part
            if not result:
                raise RuntimeError("The telnet client stopped responding")
            return result

        read()
        # Never record login or password exchange, even with synthetic accounts.
        for line in ["Wren", "y", "testpass42", "testpass42", "N", "M", "H", "W", "K", "Y", "", "1"]:
            read(line)
        initial = read("look")
        deadline = time.monotonic() + 15
        while b"Temple Infirmary" not in initial and time.monotonic() < deadline:
            initial += read()
        assert b"Temple Infirmary" in initial, "character did not enter the world"
        yield read
    finally:
        os.close(fd)
        if not os.waitpid(pid, os.WNOHANG)[0]:
            with contextlib.suppress(ProcessLookupError):
                os.kill(pid, signal.SIGTERM)
            os.waitpid(pid, 0)


def main():
    interactive = "--interactive" in sys.argv
    def pause(stage):
        if interactive:
            input(stage + " · press Enter to continue\n")

    with tempfile.TemporaryDirectory(prefix="observer-local-") as tmp:
        d = Path(tmp)
        setup(d)
        token = grant(d)
        with game(d, clock=False) as (port, url), create(port, "Vigil"):
            if interactive:
                with (d / "token").open("x") as f:
                    os.fchmod(f.fileno(), 0o600)
                    f.write(token)
                print("Local game", url.split("/observer")[0], "token file", d / "token", flush=True)
            pause("Connect the desktop and tick Record permitted sessions")
            with mortal(port) as read:
                with sqlite3.connect(d / "game.sqlite") as db:
                    assert db.execute("SELECT id,level FROM players WHERE name='Wren'").fetchone() == (2, 1)
                sessions = api(url, token, "roster")["Sessions"]
                assert len(sessions) == 1 and sessions[0]["Name"] == "Wren"
                session = sessions[0]
                print("Vanilla telnet · Wren, mortal level 1", flush=True)
                pause("Open Wren")
                commands = ["inventory", "equipment", "abilities", "score", "look", "wimpy", "wear all", "kill phantom", "flee"]
                for command in commands:
                    if command == "wear all":
                        pause("Rewind or pause the viewer")
                    cursor = api(url, token, "roster")["Sessions"][0]["Last"]
                    actual = read(command)
                    deadline = time.monotonic() + 8
                    while not actual.endswith(b"> ") and time.monotonic() < deadline:
                        actual += read()
                    events = api(url, token, "history?id=" + session["ID"] + "&after=" + str(cursor))["Events"]
                    assert [e["ID"] for e in events] == list(range(cursor + 1, cursor + len(events) + 1))
                    verbs = [(e["Kind"], e["Text"]) for e in events if e["Kind"] in ("received", "executed")]
                    assert verbs == [("received", command), ("executed", command)], verbs
                    frames = [e for e in events if e["Kind"] in ("prompt", "output")]
                    assert frames and frames[-1]["Kind"] == "prompt", (command, [e["Kind"] for e in events], repr(actual[:90]))
                    observed = "".join(e["Text"] for e in frames).encode()
                    # The local tty echoes the command. It is a separate input
                    # event in Observer and is never added to terminal output.
                    actual = actual.removeprefix(command.encode() + b"\r\n")
                    # inetutils-telnet's tty output maps bare LF to CRLF
                    # (notably score's LF CR). Model the display transformation
                    # in the expectation. local.py also checks raw socket bytes.
                    observed = re.sub(rb"(?<!\r)\n", b"\r\n", observed)
                    if actual != observed:
                        first = next((i for i,(a,b) in enumerate(zip(actual,observed)) if a != b),min(len(actual),len(observed)))
                        raise AssertionError((command, first, actual[first-12:first+54], observed[first-12:first+54],len(actual),len(observed)))
                    state = frames[-1]["State"]
                    assert len(state["Abilities"]) == 6 and state["Level"] == 1
                    if command == "inventory":
                        assert len(state["Inventory"]) == 3 and not state["Equipment"]
                        start = state["Vitals"]["Move"]
                    if command == "wear all":
                        assert len(state["Equipment"]) == 3 and not state["Inventory"]
                    # Real time changes the draw sequence. If the game
                    # rejects this escape (src/act.offensive.c:415), walk
                    # through the infirmary's exit to check movement.
                    if command == "flee" and b"PANIC!  You couldn't escape!" in actual:
                        commands.append("north")
                    elif command in ("flee", "north"):
                        assert state["Vitals"]["Move"] < start
                    print(command, events[0]["ID"], events[-1]["ID"], len(actual),
                          hashlib.sha256(actual).hexdigest(), flush=True)
                read("tell Vigil sentinelPrivate")
                page = api(url, token, "history?id=" + session["ID"])
                assert not any(secret in json.dumps(page) for secret in ("testpass42", "sentinelPrivate"))
                print(f"PASS · {len(commands)} terminal responses, prompts, commands and snapshots", flush=True)
                pause("Follow live and inspect equipment")
            pause("Inspect link loss")
            for path in (d / "grants").glob("*.json"):
                path.unlink()
            time.sleep(1.25)
            pause("Inspect revoked access")
        assert b"DATA RACE" not in (d / "server.log").read_bytes()


if __name__ == "__main__":
    main()
