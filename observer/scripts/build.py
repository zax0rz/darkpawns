#!/usr/bin/env python3
"""Deterministic inputs, native packaging, no signing, installation or publishing."""

import argparse
import hashlib
import json
import os
from pathlib import Path
import platform
import plistlib
import re
import shutil
import subprocess
import tempfile
import time
import zipfile

ROOT = Path(__file__).resolve().parents[1]
WEB = ROOT / "frontend"
SOURCE = ROOT / "packaging"
OUT = ROOT / "out"
BIN = ROOT / "bin"
APP = "Dark Pawns Observer"
COMMAND = "dark-pawns-observer"
DOMAIN = "org.darkpawns.Observer"
ICONS = SOURCE / "icons"
LINUX_ICONS = ICONS / "hicolor"
LINUX_ICON = LINUX_ICONS / "512x512" / "apps" / (DOMAIN + ".png")
WINDOWS_ICO = ICONS / "windows" / "pawn.ico"
MACOS_ICON = ICONS / "macos" / "icon-1024.png"
MACOS_ICNS = ICONS / "macos" / "pawn.icns"
HICOLOR_FILES = (
    "32x32/apps/" + DOMAIN + ".png",
    "48x48/apps/" + DOMAIN + ".png",
    "64x64/apps/" + DOMAIN + ".png",
    "128x128/apps/" + DOMAIN + ".png",
    "256x256/apps/" + DOMAIN + ".png",
    "512x512/apps/" + DOMAIN + ".png",
    "scalable/apps/" + DOMAIN + ".svg",
)
HOST = {"Linux": "linux", "Darwin": "darwin", "Windows": "windows"}[platform.system()]
os.environ["GOEXPERIMENT"] = "nojsonv2"


def capture(*args, env=None):
    return subprocess.check_output(args, cwd=ROOT, text=True, env=env).strip()


def run(*args, cwd=ROOT, env=None):
    subprocess.run(args, cwd=cwd, check=True, env=env)


def sha(path):
    with path.open("rb") as stream:
        return hashlib.file_digest(stream, "sha256").hexdigest()


def notices(destination, tags, env):
    # Derive the module set from packages linked for this particular target.
    modules = capture(
        "go",
        "list",
        "-mod=readonly",
        "-deps",
        "-tags",
        tags,
        "-f",
        "{{with .Module}}{{.Path}}|{{.Version}}|{{.Dir}}{{end}}",
        ".",
        env=env,
    )
    entries = {}
    for row in sorted(set(modules.splitlines())):
        if not row:
            continue
        name, version, directory = row.split("|", 2)
        if directory and Path(directory).resolve() != ROOT:
            entries[name] = (version, Path(directory))
    runtime = entries["github.com/wailsapp/wails/v3"]
    entries["Go"] = (
        capture("go", "env", "GOVERSION"),
        Path(capture("go", "env", "GOROOT")),
    )
    packages = json.loads((WEB / "package-lock.json").read_text())["packages"]
    for key, pkg in packages.items():
        if not key.startswith("node_modules/") or pkg.get("dev"):
            continue
        name = key.removeprefix("node_modules/")
        directory = WEB / key
        if name == "@wailsio/runtime" and pkg["version"] == runtime[0].removeprefix(
            "v"
        ):
            # npm omits the file. This package is part of the same MIT release.
            directory = runtime[1]
        entries[name] = (pkg["version"], directory)
    with destination.open("w", encoding="utf-8", newline="\n") as out:
        for package, (version, directory) in sorted(entries.items()):
            files = sorted(
                f
                for f in directory.iterdir()
                if f.is_file()
                and re.match(r"^(licen[cs]e|notice|copying|ofl)($|[.-])", f.name, re.I)
            )
            if not files:
                raise SystemExit(f"No license for {package} in {directory}")
            for path in files:
                out.write(f"\n{'=' * 72}\n{package} {version} | {path.name}\n\n")
                out.write(path.read_text(encoding="utf-8", errors="replace"))
                out.write("\n")


def linux(stage, out, version, arch, epoch):
    for rel in HICOLOR_FILES:
        dest = stage / "icons" / "hicolor" / rel
        dest.parent.mkdir(parents=True, exist_ok=True)
        shutil.copy(LINUX_ICONS / rel, dest)
    shutil.copy(SOURCE / (DOMAIN + ".desktop"), stage)
    shutil.copy(SOURCE / "install.sh", stage)
    base = stage.parent / "deb"
    entries = [
        (COMMAND, "usr/bin/" + COMMAND),
        (DOMAIN + ".desktop", "usr/share/applications/" + DOMAIN + ".desktop"),
        ("START.txt", "usr/share/doc/" + COMMAND + "/START.txt"),
        ("NOTICES.txt", "usr/share/doc/" + COMMAND + "/copyright"),
    ]
    for rel in HICOLOR_FILES:
        entries.append(("icons/hicolor/" + rel, "usr/share/icons/hicolor/" + rel))
    for path, dest in entries:
        to = base / dest
        to.parent.mkdir(parents=True, exist_ok=True)
        shutil.copy(stage / path, to)
    (base / "DEBIAN").mkdir()
    (base / "DEBIAN/control").write_text(
        f"Package: {COMMAND}\nVersion: {version}\nArchitecture: {arch}\n"
        "Maintainer: Dark Pawns <observer@localhost.invalid>\n"
        "Section: games\nPriority: optional\n"
        "Depends: libc6, libgtk-3-0, libwebkit2gtk-4.1-0\n"
        "Recommends: gnome-keyring | kwalletmanager\n"
        "Description: Read-only Dark Pawns spectator and replay library\n"
    )
    run("dpkg-deb", "--root-owner-group", "--build", base, out + ".deb")
    # gzip -n omits timestamps and paths from the gzip header.
    tar = stage.parent / "portable.tar"
    run(
        "tar",
        "--sort=name",
        "--owner=0",
        "--group=0",
        "--numeric-owner",
        f"--mtime=@{epoch}",
        "-cf",
        tar,
        "-C",
        stage.parent,
        stage.name,
    )
    with open(out + ".tar.gz", "wb") as dest:
        subprocess.run(["gzip", "-n", "-c", tar], stdout=dest, check=True)


def windows(stage, out, epoch):
    with zipfile.ZipFile(out + ".zip", "w", compression=zipfile.ZIP_DEFLATED) as zipout:
        for file in sorted(stage.iterdir()):
            info = zipfile.ZipInfo(file.name, time.gmtime(epoch)[:6])
            zipout.writestr(info, file.read_bytes(), compress_type=zipfile.ZIP_DEFLATED)
    shutil.copy(WINDOWS_ICO, stage / "pawn.ico")
    shutil.copy(SOURCE / "installer.nsi", stage)
    for item in stage.iterdir():
        os.utime(item, (epoch, epoch))
    run("makensis", "installer.nsi", cwd=stage)
    shutil.copy(stage / "DarkPawnsObserverInstall.exe", out + "-setup.exe")


def darwin(stage, out, version, epoch):
    bundle = stage / (APP + ".app") / "Contents"
    res = bundle / "Resources"
    res.mkdir(parents=True)
    mac = bundle / "MacOS"
    mac.mkdir()
    shutil.move(stage / COMMAND, mac / COMMAND)
    shutil.copy(MACOS_ICNS, res / "pawn.icns")
    shutil.copy(stage / "NOTICES.txt", res)
    (bundle / "Info.plist").write_bytes(
        plistlib.dumps(
            dict(
                CFBundleExecutable=COMMAND,
                CFBundleName=APP,
                CFBundleIdentifier=DOMAIN,
                CFBundleInfoDictionaryVersion="6.0",
                CFBundlePackageType="APPL",
                CFBundleIconFile="pawn.icns",
                CFBundleShortVersionString=version,
                CFBundleVersion=str(epoch),
                NSHighResolutionCapable=True,
                LSMinimumSystemVersion="12.0",
            )
        )
    )
    (stage / "Applications").symlink_to("/Applications", target_is_directory=True)
    run(
        "hdiutil",
        "create",
        "-ov",
        "-format",
        "UDZO",
        "-volname",
        APP,
        "-srcfolder",
        stage,
        out + ".dmg",
    )


def main():
    parser = argparse.ArgumentParser()
    parser.add_argument("mode", choices=["build", "package", "bindings"])
    parser.add_argument(
        "--target", choices=["linux", "windows", "darwin"], default=HOST
    )
    parser.add_argument(
        "--arch", choices=["amd64", "arm64"], default=capture("go", "env", "GOARCH")
    )
    parser.add_argument("--dev", action="store_true", help="Include development tools")
    args = parser.parse_args()
    if args.target != HOST and args.target != "windows":
        parser.error("Build Linux and macOS packages natively")
    if args.mode == "package" and args.dev:
        parser.error("Developer tools are disabled for packages")
    go_version = re.search(r"^go (\S+)", (ROOT / "go.mod").read_text(), re.M)[1]
    if capture("go", "env", "GOVERSION") != "go" + go_version:
        parser.error("Use Go " + go_version)
    if args.mode == "bindings":
        dist = WEB / "dist"
        dist.mkdir(exist_ok=True)
        (dist / ".placeholder").touch()
        tags = "desktop,gtk3" if HOST == "linux" else "desktop"
        run(
            "wails3",
            "generate",
            "bindings",
            "-ts",
            "-i",
            "-names",
            "-f",
            "-tags " + tags,
        )
        # The generated empty events index ends in a blank line. Normalize
        # all generated endings so fresh checkouts pass git diff --check.
        for path in (WEB / "bindings").rglob("*.ts"):
            raw = path.read_bytes()
            normalized = raw.rstrip(b"\r\n") + b"\n"
            if normalized != raw:
                path.write_bytes(normalized)
        return
    if capture("node", "-v") != "v" + (ROOT / ".node-version").read_text().strip():
        parser.error("Use the Node version pinned in observer/.node-version")
    if not (WEB / "node_modules").is_dir():
        parser.error("Run npm ci in observer/frontend first")
    if not (WEB / "bindings").is_dir():
        parser.error("Run python3 scripts/build.py bindings first")
    target, arch = args.target, args.arch
    tags = (
        "desktop"
        + (",gtk3" if target == "linux" else "")
        + ("" if args.dev else ",production")
    )
    rev = capture("git", "rev-parse", "--short=12", "HEAD")
    dirty = bool(
        capture("git", "status", "--porcelain", "--", ".", "../pkg/observer/wire")
    )
    epoch = int(capture("git", "show", "-s", "--format=%ct", "HEAD"))
    os.environ["SOURCE_DATE_EPOCH"] = str(epoch)
    version = json.loads((WEB / "package.json").read_text())["version"]
    build = version + "+" + rev + (".dirty" if dirty else "")
    name = f"{COMMAND}-{build}-{target}-{arch}"
    executable = APP + ".exe" if target == "windows" else COMMAND
    BIN.mkdir(exist_ok=True)
    OUT.mkdir(exist_ok=True)
    dest = BIN / target / arch / executable
    dest.parent.mkdir(parents=True, exist_ok=True)
    run(shutil.which("npm"), "run", "build", cwd=WEB)
    required_icons = [MACOS_ICON, MACOS_ICNS] if target == "darwin" else (
        [LINUX_ICON, WINDOWS_ICO] if target == "windows" else [LINUX_ICONS / rel for rel in HICOLOR_FILES]
    )
    for required in required_icons:
        if not required.is_file():
            raise SystemExit(
                f"Missing generated icon {required}. Run python3 scripts/generate_icons.py first."
            )
    shutil.copy(MACOS_ICON if target == "darwin" else LINUX_ICON, WEB / "dist/pawn.png")
    env = dict(
        os.environ,
        GOOS=target,
        GOARCH=arch,
        CGO_ENABLED="0" if target == "windows" else "1",
    )
    if target == "darwin":
        env["MACOSX_DEPLOYMENT_TARGET"] = "12.0"
    with tempfile.TemporaryDirectory(prefix="observer-") as folder:
        temporary = Path(folder)
        resource = ROOT / f"observer_windows_{arch}.syso"
        if resource.exists():
            raise SystemExit(
                "Unexpected existing Windows resource. Inspect it before rebuilding."
            )
        flags = f"-X main.build={build}"
        if not args.dev:
            flags += " -s -w"
        try:
            if target == "windows":
                manifest = temporary / "observer.manifest"
                manifest.write_text(
                    (SOURCE / "observer.manifest")
                    .read_text(encoding="utf-8")
                    .replace("@VERSION@", version),
                    encoding="utf-8",
                    newline="\n",
                )
                run(
                    "wails3",
                    "generate",
                    "syso",
                    "-arch",
                    arch,
                    "-icon",
                    WINDOWS_ICO,
                    "-manifest",
                    manifest,
                    "-out",
                    resource,
                )
                if not args.dev:
                    flags += " -H windowsgui"
            run(
                "go",
                "build",
                "-mod=readonly",
                "-buildvcs=false",
                "-trimpath",
                "-tags",
                tags,
                "-ldflags",
                flags,
                "-o",
                dest,
                ".",
                env=env,
            )
        finally:
            if target == "windows":
                resource.unlink(missing_ok=True)
        print("Built", dest, sha(dest))
        if args.mode == "build":
            return
        stage = temporary / name
        stage.mkdir()
        shutil.copy(dest, stage)
        shutil.copy(SOURCE / "START.txt", stage)
        notices(stage / "NOTICES.txt", tags, env)
        out = str(OUT / name)
        if target == "linux":
            linux(stage, out, build, arch, epoch)
        elif target == "windows":
            windows(stage, out, epoch)
        else:
            darwin(stage, out, version, epoch)
        with (OUT / (name + ".sha256")).open("w", newline="\n") as sums:
            for path in sorted(OUT.glob(name + "*")):
                if path.suffix in {".zip", ".exe", ".dmg", ".gz", ".deb"}:
                    sums.write(f"{sha(path)}  {path.name}\n")
                    print("Packaged", path)


if __name__ == "__main__":
    main()
