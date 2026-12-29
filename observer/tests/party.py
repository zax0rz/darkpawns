"""Run three grouped and five independent mortal clients on a disposable game.

This is an external test driver, never a desktop control path. All characters,
world files, ports, grants and saves belong to this invocation.
"""

import contextlib
import os
from pathlib import Path
import sys
import tempfile
import time

from local import api, create, drain, game, grant, setup

NAMES = ("Wren", "Rook", "Hester", "Flint", "Sable", "Lark", "Perrin", "Fen")


def command(clients, name, line):
    s = clients[name]
    drain(s, 0.01)
    s.sendall(line.encode("latin1") + b"\r\n")
    return drain(s, 1)


def check_party(url, token, clients, root):
    for name in ("Rook", "Hester"):
        text = command(clients, name, "follow Wren")
        assert b"Wren" in text, (name, text[:120])
    text = command(clients, "Wren", "group all")
    members = command(clients, "Wren", "group")
    assert all(name.encode() in members for name in NAMES[:3]), (text, members)
    for name in NAMES:
        command(clients, name, "wimpy")
    deadline = time.monotonic() + 6
    while time.monotonic() < deadline:
        roster = api(url, token, "roster")["Sessions"]
        states = {}
        for tr in roster:
            snap = api(url, token, "snapshot?id=" + tr["ID"])["Events"]
            if snap and "State" in snap[0]:
                states[tr["Name"]] = snap[0]["State"]
        if len(states) == 8 and all(states[n]["Party"] for n in NAMES[:3]):
            break
        time.sleep(0.1)
    assert set(states) == set(NAMES), sorted(states)
    assert len({states[n]["Party"] for n in NAMES[:3]}) == 1
    assert states["Wren"]["Party"], "missing group token"
    assert all(not states[n]["Party"] for n in NAMES[3:])
    assert all(v["Level"] == 1 and v["Vitals"]["MaxHP"] > 0 for v in states.values())
    print(
        "PASS · 8 granted mortals online, Wren + Rook + Hester grouped, 5 independent",
        flush=True,
    )
    limited = grant(root, "Rook:3")
    time.sleep(1.25)
    visible = api(url, limited, "roster")["Sessions"]
    assert [tr["Name"] for tr in visible] == ["Rook"]
    print("PASS · second grant sees only Rook, same group", flush=True)


def interactive(url, token, root, clients):
    path = root / "token"
    with path.open("x") as f:
        os.fchmod(f.fileno(), 0o600)
        f.write(token)
    print("Server address", url.split("/observer")[0])
    print("Temporary observer token file", path)
    print("Open Dark Pawns Observer, enter the address and paste the file contents.")
    print("Clients", ", ".join(NAMES))
    print("Type a character name, a space and a command, for example Wren inventory.")
    print(
        "Use these disposable characters only. Type /end to close the game and remove the files."
    )
    while True:
        try:
            line = input("Client > ").strip()
        except (KeyboardInterrupt, EOFError):
            return
        if line == "/end":
            return
        name, _, line = line.partition(" ")
        name = name.capitalize()
        if name not in clients or not line:
            print("Example: Wren equipment")
            continue
        try:
            result = command(clients, name, line)
            print(result.decode("latin1").strip())
        except (ConnectionError, UnicodeError) as exc:
            print("Client error", type(exc).__name__)


def main():
    with tempfile.TemporaryDirectory(prefix="observer-party-") as tmp:
        d = Path(tmp)
        setup(d)
        token = grant(d, ",".join(f"{name}:{i}" for i, name in enumerate(NAMES, 2)))
        with (
            game(d, clock="--interactive" not in sys.argv) as (port, url),
            contextlib.ExitStack() as stack,
        ):
            # The very first login on an empty world is an immortal. Close it
            # before opening the eight ordinary clients. There is no grant for it.
            with create(port, "Vigil"):
                pass
            clients = {}
            for name in NAMES:
                clients[name] = stack.enter_context(create(port, name))
                command(clients, name, "look")
            check_party(url, token, clients, d)
            if "--interactive" in sys.argv:
                interactive(url, token, d, clients)


if __name__ == "__main__":
    main()
