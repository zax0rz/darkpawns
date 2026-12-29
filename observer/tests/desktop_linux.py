"""Run the real Linux Observer against vanilla.py's separate telnet player.

From observer/ run /usr/bin/python3 tests/desktop_linux.py DIR [APP].
DIR contains freshly built server and grant binaries. APP defaults to the
Linux amd64 release binary. Requires GTK3/WebKit, python3-gi, gir1.2-atspi-2.0,
at-spi2-core, dbus-run-session, gdbus, xvfb, xauth, xdotool and telnet.
No existing display, desktop session, credentials or game are used.
"""
import argparse
import ast
import contextlib
import hashlib
import json
import os
from pathlib import Path
import re
import shutil
import signal
import sqlite3
import subprocess
import sys
import tempfile
import time

import gi

gi.require_version("Atspi", "2.0")
from gi.repository import Atspi, GLib

TESTS = Path(__file__).resolve().parent


def wait(label, probe, timeout=30):
    deadline = time.monotonic() + timeout
    while time.monotonic() < deadline:
        try:
            if result := probe():
                return result
        except GLib.Error:
            # A WebKit accessible can disappear during a React update.
            pass
        time.sleep(0.15)
    raise TimeoutError("Waiting for " + label)


@contextlib.contextmanager
def running(*args):
    with subprocess.Popen(args, stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL) as proc:
        try:
            yield proc
        finally:
            proc.terminate()
            try:
                proc.wait(timeout=5)
            except subprocess.TimeoutExpired:
                proc.kill()


@contextlib.contextmanager
def accessibility():
    def address():
        reply = subprocess.run(
            ["gdbus", "call", "--session", "--dest", "org.a11y.Bus",
             "--object-path", "/org/a11y/bus", "--method", "org.a11y.Bus.GetAddress"],
            capture_output=True, text=True, timeout=5,
        )
        if not reply.returncode:
            return ast.literal_eval(reply.stdout)[0]

    # session-bus.conf disables service activation, including host portals.
    with running("/usr/libexec/at-spi-bus-launcher", "--launch-immediately",
                 "--a11y=1", "--screen-reader=1"):
        os.environ["AT_SPI_BUS_ADDRESS"] = wait("private AT-SPI bus", address)
        with running("/usr/libexec/at-spi2-registryd"):
            if Atspi.init() != 0:
                raise RuntimeError("Cannot initialize AT-SPI")
            try:
                yield
            finally:
                Atspi.exit()


def walk(node):
    yield node
    for index in range(node.get_child_count()):
        child = node.get_child_at_index(index)
        if child:
            yield from walk(child)


class Window:
    def __init__(self, proc):
        self.proc = proc

    def find(self, role, pattern):
        def probe():
            if self.proc.poll() is not None:
                raise RuntimeError(f"Observer exited with status {self.proc.returncode}")
            context = GLib.MainContext.default()
            while context.pending():
                context.iteration(False)
            for node in walk(Atspi.get_desktop(0)):
                # AT-SPI 2.52, in Ubuntu 24.04, calls a button a "push button".
                kind = node.get_role_name().removeprefix("push ")
                if role is not None and kind != role:
                    continue
                if role in ("status bar", "section", "paragraph"):
                    name = Atspi.Text.get_text(node, 0, -1) if node.get_text_iface() else ""
                else:
                    name = node.get_name()
                # A bookmark name may include a literal multiline prompt.
                if re.fullmatch(pattern, name, re.DOTALL) and node.get_state_set().contains(
                    Atspi.StateType.ENABLED
                ):
                    return node

        return wait(f"{role} {pattern}", probe)

    def click(self, pattern, role="button"):
        if not self.find(role, pattern).do_action(0):
            raise RuntimeError("Could not activate " + pattern)

    def enter(self, role, pattern, text):
        node = self.find(role, pattern)
        if not node.grab_focus():
            raise RuntimeError("Cannot focus " + role)
        wait("focus on " + role, lambda: node.get_state_set().contains(Atspi.StateType.FOCUSED))
        # Keep the disposable grant out of argv, the clipboard and all output.
        subprocess.run(["xdotool", "type", "--delay", "10", "--file", "-"],
                       input=text.encode(), check=True, timeout=10,
                       stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL)

    def sheet(self, state):
        self.find("heading", re.escape(state["Room"]))
        # WebKitGTK can expose <summary> with an "unknown" role. Its
        # accessible name still includes the count shown in the reader.
        for field in ("Inventory", "Equipment", "Abilities"):
            self.find(None, f"{field} {len(state[field])}")
        vitals = state["Vitals"]
        for field in ("HP", "Mana", "Move"):
            self.find("section", f"{vitals[field]} / {vitals['Max' + field]}")

    def cursor(self, event):
        self.find("button", rf".* #{event} · Jump")


@contextlib.contextmanager
def game(binaries):
    def timeout(*_):
        raise TimeoutError("vanilla.py did not reach its next milestone")

    args = [sys.executable, "-B", "-u", TESTS / "vanilla.py", binaries, "--interactive"]
    with subprocess.Popen(args, stdin=subprocess.PIPE, stdout=subprocess.PIPE,
                          stderr=subprocess.DEVNULL, text=True) as proc:
        def advance(stage):
            signal.alarm(90)
            try:
                if stage != "Connect":
                    proc.stdin.write("\n")
                    proc.stdin.flush()
                replies = []
                for line in proc.stdout:
                    if "press Enter to continue" in line:
                        if not stage or not line.startswith(stage):
                            raise RuntimeError("Unexpected fixture stage before " + stage)
                        return replies
                    replies.append(line.strip())
                if stage or proc.wait(timeout=10):
                    raise RuntimeError("vanilla.py failed before " + (stage or "shutdown"))
            finally:
                signal.alarm(0)

        previous = signal.signal(signal.SIGALRM, timeout)
        try:
            yield advance
        finally:
            signal.signal(signal.SIGALRM, previous)
            # EOF lets vanilla.py unwind its own telnet and server contexts.
            proc.stdin.close()
            try:
                proc.wait(timeout=5)
            except subprocess.TimeoutExpired:
                proc.send_signal(signal.SIGINT)
                try:
                    proc.wait(timeout=15)
                except subprocess.TimeoutExpired:
                    proc.kill()
                    raise


def commands(lines):
    result = {}
    for line in lines:
        if match := re.fullmatch(r"(.+) (\d+) (\d+) (\d+) ([a-f0-9]{64})", line):
            name, start, end, size, digest = match.groups()
            result[name] = (int(start), int(end), int(size), digest)
    return result


def recording(replies):
    path = Path(os.environ["XDG_CONFIG_HOME"]) / "DarkPawnsObserver" / "library.sqlite"
    with contextlib.closing(sqlite3.connect(path.as_uri() + "?mode=ro", uri=True)) as db:
        assert db.execute("SELECT count(*) FROM tracks").fetchone() == (1,)
        rows = db.execute("SELECT id, data FROM events ORDER BY id").fetchall()
    if not rows or rows[-1][0] < max(row[1] for row in replies.values()):
        return None
    events = {i: json.loads(data) for i, data in rows}
    assert list(events) == list(range(1, len(rows) + 1))
    for command, (start, end, size, digest) in replies.items():
        block = [events[i] for i in range(start, end + 1)]
        verbs = [(e["Kind"], e["Text"]) for e in block if e["Kind"] in ("received", "executed")]
        assert verbs == [("received", command), ("executed", command)], command
        frames = [e for e in block if e["Kind"] in ("output", "prompt")]
        assert frames[-1]["Kind"] == "prompt", command
        # Same tty transformation as vanilla.py, including score's bare LF.
        raw = "".join(e["Text"] for e in frames).encode()
        tty = re.sub(rb"(?<!\r)\n", b"\r\n", raw)
        assert (len(tty), hashlib.sha256(tty).hexdigest()) == (size, digest), command
    return events


def exercise():
    binaries, app = sys.argv[1:]
    display = int(os.environ["DISPLAY"][1:].split(".")[0])
    with contextlib.suppress(FileNotFoundError):
        owner = Path(f"/tmp/.X{display}-lock").read_text().strip()
        (Path.home() / "display").write_text(f"{display} {owner}")
    with accessibility():
        with game(binaries) as advance, running(app) as proc:
            ui = Window(proc)
            (line,) = advance("Connect")
            match = re.fullmatch(r"Local game (http://127\.0\.0\.1:\d+) token file (.+)", line)
            if not match:
                raise RuntimeError("Missing disposable loopback endpoint")
            address, token_path = match.groups()
            path = Path(token_path).resolve(strict=True)
            assert path.parent.parent == Path(os.environ["TMPDIR"]).resolve()
            assert path.name == "token" and path.parent.name.startswith("observer-local-")
            token = path.read_text()
            assert re.fullmatch(r"[a-f0-9]{64}", token)
            ui.enter("entry", "Server address.*", address)
            ui.click("Check compatibility")
            ui.find("status bar", "Observer v1 · .*")
            # This desktop has no keyring to stay signed in with.
            ui.click("Stay signed in on this computer", "check box")
            ui.enter("password text", "Observer token.*", token)
            ui.click("Connect")
            ui.find("status bar", "Connected")
            ui.find("heading", "Nobody is playing")
            print("PASS · signed into the disposable game before the mortal logged in")

            advance("Open")
            wren = "Wren .*" + re.escape(address)
            # Someone who signs in is watched without a click.
            ui.find("status bar", "Live")
            ui.find("section", "Keeping this run")
            ui.click("Playback", "toggle button")
            replies = commands(advance("Rewind"))
            before = replies["wimpy"][1]
            ui.cursor(before)
            ui.click("Pause")
            ui.find("status bar", "Paused")
            original = recording(replies)[before]["State"]
            assert len(original["Inventory"]) == 3 and not original["Equipment"]
            ui.sheet(original)
            ui.click("Abilities 6", role=None)
            for item in original["Inventory"] + original["Abilities"]:
                ui.find("list item", re.escape(item))
            ui.click("Notes", "toggle button")
            ui.click("Bookmark")
            ui.find("button", "Remove")
            ui.click("Character", "toggle button")

            lines = advance("Follow")
            replies.update(commands(lines))
            assert any(line.startswith(f"PASS · {len(replies)} terminal responses") for line in lines)
            events = wait("Observer to save the terminal responses", lambda: recording(replies))
            ui.find("status bar", ".* behind")
            ui.cursor(before)
            ui.sheet(original)
            print(f"PASS · {len(replies)} saved responses and prompts match telnet, paused at #{before}")

            ui.click("Follow live")
            ui.find("status bar", "Live")
            after = replies.get("north", replies["flee"])[1]
            current = events[after]["State"]
            assert len(current["Equipment"]) == 3 and not current["Inventory"]
            assert current["Vitals"]["Move"] < original["Vitals"]["Move"]
            ui.sheet(current)
            ui.click("Equipment 3", role=None)
            for item in current["Equipment"]:
                ui.find("list item", re.escape(item))
            print("PASS · following live shows three equipped items, six abilities and changed movement")

            advance("Inspect link")
            ui.find("section", "Link lost · Keeping this run")
            ui.find("paragraph", r"No complete sheet at this event\..*")
            ui.click("All runs", "toggle button")
            advance("Inspect revoked")
            ui.click("Connect to a game")
            ui.find("heading", "Access denied or expired.*")
            ui.click("All runs", "toggle button")
            ui.find("button", wren + " Saved .*")
            advance("")
            print("PASS · link loss invalidated the sheet and revocation interrupted the feed")

        # Neither the server nor the first Observer process exists at this point.
        root = Path(os.environ["XDG_CONFIG_HOME"]) / "DarkPawnsObserver"
        for artifact in root.rglob("*"):
            if not artifact.is_file():
                continue
            data = artifact.read_bytes()
            for secret in (token.encode(), b"testpass42", b"sentinelPrivate"):
                assert secret not in data, "private data in the saved library"
        with running(app) as proc:
            ui = Window(proc)
            ui.find("status bar", "Offline")
            ui.click("All runs", "toggle button")
            ui.click(wren + " Saved .*")
            ui.click("Notes", "toggle button")
            ui.click(rf"#{before} · .*")
            ui.cursor(before)
            ui.click("Character", "toggle button")
            ui.sheet(original)
            ui.click("Find", "toggle button")
            ui.enter("entry", "Search Wren.*", "wear all")
            wear = replies["wear all"][0]
            ui.click(rf"#{wear} · .*received wear all")
            ui.cursor(wear)
            ui.click("Character", "toggle button")
            ui.sheet(original)
            print("PASS · reopened offline, jumped to the bookmark and found wear all before execution")


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("binaries", type=Path)
    parser.add_argument("app", nargs="?", type=Path,
                        default=TESTS.parent / "bin/linux/amd64/dark-pawns-observer")
    args = parser.parse_args()
    for path in (args.binaries / "server", args.binaries / "grant", args.app):
        if not path.is_file() or not os.access(path, os.X_OK):
            parser.error(f"missing executable {path}")
    for tool in ("xvfb-run", "Xvfb", "xauth", "xdotool", "telnet", "dbus-run-session", "gdbus"):
        if not shutil.which(tool):
            parser.error(f"missing {tool}")
    with tempfile.TemporaryDirectory(prefix="observer-desktop-") as tmp:
        env = {k: os.environ[k] for k in ("PATH", "LD_LIBRARY_PATH") if k in os.environ}
        env.update(HOME=tmp, TMPDIR=tmp, XDG_RUNTIME_DIR=tmp, XDG_CONFIG_HOME=tmp + "/config",
                   XDG_CACHE_HOME=tmp + "/cache", XDG_DATA_HOME=tmp + "/data", LANG="C.UTF-8",
                   DBUS_SYSTEM_BUS_ADDRESS="unix:path=" + tmp + "/no-system-bus", GDK_BACKEND="x11",
                   LIBGL_ALWAYS_SOFTWARE="1", WEBKIT_DISABLE_DMABUF_RENDERER="1",
                   GSETTINGS_BACKEND="memory", GIO_USE_PORTALS="0", GTK_USE_PORTAL="0",
                   NO_AT_BRIDGE="0", GTK_A11Y="atspi")
        cmd = ["xvfb-run", "-n", "237", "-a", "-s", "-screen 0 1600x1000x24",
               "dbus-run-session", "--config-file=" + str(TESTS / "session-bus.conf"), "--",
               sys.executable, "-B", "-u", "-c", "from desktop_linux import exercise; exercise()",
               args.binaries.resolve(), args.app.resolve()]
        result = subprocess.run(cmd, cwd=TESTS, env=env)
        # xvfb-run sends SIGTERM but can exit before Xvfb removes its socket
        # and lock. Let our server finish cleanup, even under a process runner
        # that reaps all descendants as soon as this script returns.
        with contextlib.suppress(FileNotFoundError):
            display, owner = map(int, (Path(tmp) / "display").read_text().split())
            lock = Path(f"/tmp/.X{display}-lock")
            wait("private Xvfb shutdown", lambda: int(lock.read_text()) != owner, timeout=5)
        return result.returncode


if __name__ == "__main__":
    sys.exit(main())
