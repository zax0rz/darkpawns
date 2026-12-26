#!/bin/bash
# Called under Xvfb or on a desktop. Never install into the operator's real home.
set -eu -o pipefail
cd "$(dirname "$0")/../out"
name=${1:?pass the package basename without its extension}
temp=$(mktemp -d)
trap 'rm -rf "$temp"' EXIT
export HOME="$temp/home with spaces"
export XDG_CONFIG_HOME="$HOME/.config"
export XDG_CACHE_HOME="$HOME/.cache"
export XDG_DATA_HOME="$HOME/.local/share"
mkdir -p "$HOME" "$temp/deb"
sha256sum -c "$name.sha256"
tar -xzf "$name.tar.gz" -C "$temp"
dpkg-deb --info "$name.deb"
dpkg-deb --extract "$name.deb" "$temp/deb"
cmp "$temp/deb/usr/bin/dark-pawns-observer" "$temp/$name/dark-pawns-observer"
for rel in \
  32x32/apps/org.darkpawns.Observer.png \
  48x48/apps/org.darkpawns.Observer.png \
  64x64/apps/org.darkpawns.Observer.png \
  128x128/apps/org.darkpawns.Observer.png \
  256x256/apps/org.darkpawns.Observer.png \
  512x512/apps/org.darkpawns.Observer.png \
  scalable/apps/org.darkpawns.Observer.svg; do
  test -f "$temp/deb/usr/share/icons/hicolor/$rel"
done
desktop-file-validate "$temp/deb/usr/share/applications/org.darkpawns.Observer.desktop"
"$temp/deb/usr/bin/dark-pawns-observer" --smoke
cd "$temp/$name"
./install.sh
./install.sh
for rel in \
  32x32/apps/org.darkpawns.Observer.png \
  48x48/apps/org.darkpawns.Observer.png \
  64x64/apps/org.darkpawns.Observer.png \
  128x128/apps/org.darkpawns.Observer.png \
  256x256/apps/org.darkpawns.Observer.png \
  512x512/apps/org.darkpawns.Observer.png \
  scalable/apps/org.darkpawns.Observer.svg; do
  test -f "$HOME/.local/share/icons/hicolor/$rel"
done
# A cache made here would hide icons that other apps add later.
test ! -e "$HOME/.local/share/icons/hicolor/icon-theme.cache"
grep -q '^Icon=org\.darkpawns\.Observer$' "$HOME/.local/share/applications/org.darkpawns.Observer.desktop"
grep -q 'JetBrains\|jetbrains-mono' "$HOME/.local/opt/dark-pawns-observer/NOTICES.txt"
desktop-file-validate "$HOME/.local/share/applications/org.darkpawns.Observer.desktop"
"$HOME/.local/bin/dark-pawns-observer" --smoke
mkdir -p "$XDG_CONFIG_HOME/DarkPawnsObserver"
touch "$XDG_CONFIG_HOME/DarkPawnsObserver/library.sqlite"
./install.sh --remove
test ! -L "$HOME/.local/bin/dark-pawns-observer"
test ! -f "$HOME/.local/share/applications/org.darkpawns.Observer.desktop"
for rel in \
  32x32/apps/org.darkpawns.Observer.png \
  48x48/apps/org.darkpawns.Observer.png \
  64x64/apps/org.darkpawns.Observer.png \
  128x128/apps/org.darkpawns.Observer.png \
  256x256/apps/org.darkpawns.Observer.png \
  512x512/apps/org.darkpawns.Observer.png \
  scalable/apps/org.darkpawns.Observer.svg; do
  test ! -f "$HOME/.local/share/icons/hicolor/$rel"
done
test -f "$XDG_CONFIG_HOME/DarkPawnsObserver/library.sqlite"
