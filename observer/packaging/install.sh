#!/bin/sh
# Unprivileged Linux install. Keep the library and keyring outside this path.
set -eu
cd "$(dirname "$0")"
base="$HOME/.local"
app="$base/opt/dark-pawns-observer"
command="$base/bin/dark-pawns-observer"
desktop="$base/share/applications/org.darkpawns.Observer.desktop"
icon="$base/share/icons/hicolor/512x512/apps/org.darkpawns.Observer.png"
case "$HOME" in
  /*) ;;
  *) echo "An absolute HOME is required." >&2; exit 2;;
esac
case "$HOME" in
  *['"%$\`']*) echo "Use the portable binary in this folder." >&2; exit 2;;
esac
if [ -L "$app" ] || { [ -e "$app" ] && [ ! -f "$app/.observer-managed" ]; }; then
  echo "Unmanaged installation found at $app" >&2; exit 1
fi
if [ "${1-}" = --remove ]; then
  test -f "$app/.observer-managed"
  if [ "$(readlink "$command" || true)" = "$app/dark-pawns-observer" ]; then rm "$command"; fi
  rm -f "$desktop" "$icon" "$app/.observer-managed" "$app/dark-pawns-observer" "$app/NOTICES.txt" "$app/START.txt"
  rmdir "$app" || true
  echo "Removed Observer. Saved games, recordings, preferences and credentials were left alone."
  exit 0
fi
if [ -e "$command" ] || [ -L "$command" ]; then
  test "$(readlink "$command" || true)" = "$app/dark-pawns-observer" || { echo "Command already in use." >&2; exit 1; }
fi
if [ ! -f "$app/.observer-managed" ] && { [ -e "$desktop" ] || [ -e "$icon" ]; }; then
  echo "Existing desktop entry or icon found. Use the portable binary." >&2; exit 1
fi
mkdir -p "$app" "$base/bin" "$(dirname "$desktop")" "$(dirname "$icon")"
install -m 755 dark-pawns-observer "$app/dark-pawns-observer.new"
install -m 644 NOTICES.txt START.txt "$app"
install -m 644 org.darkpawns.Observer.png "$icon"
mv "$app/dark-pawns-observer.new" "$app/dark-pawns-observer"
touch "$app/.observer-managed"
ln -sfn "$app/dark-pawns-observer" "$command"
while IFS= read -r line; do
  case "$line" in
    Exec=*) printf 'Exec="%s"\n' "$command";;
    Icon=*) printf 'Icon=%s\n' "$icon";;
    *) printf '%s\n' "$line";;
  esac
done < org.darkpawns.Observer.desktop > "$desktop"
chmod 644 "$desktop"
printf 'Installed Dark Pawns Observer. Launch %s\n' "$command"
