#!/bin/sh
# Unprivileged Linux install. Keep the library and keyring outside this path.
set -eu
cd "$(dirname "$0")"
base="$HOME/.local"
app="$base/opt/dark-pawns-observer"
command="$base/bin/dark-pawns-observer"
desktop="$base/share/applications/org.darkpawns.Observer.desktop"
icon_root="$base/share/icons/hicolor"
icon_files="
32x32/apps/org.darkpawns.Observer.png
48x48/apps/org.darkpawns.Observer.png
64x64/apps/org.darkpawns.Observer.png
128x128/apps/org.darkpawns.Observer.png
256x256/apps/org.darkpawns.Observer.png
512x512/apps/org.darkpawns.Observer.png
scalable/apps/org.darkpawns.Observer.svg
"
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
refresh_caches() {
  # Refresh an icon cache but never start one: a new cache would hide icons
  # that other apps add later without refreshing it.
  if [ -d "$icon_root" ]; then touch "$icon_root"; fi
  if [ -f "$icon_root/icon-theme.cache" ] && command -v gtk-update-icon-cache >/dev/null 2>&1; then
    gtk-update-icon-cache -f -t "$icon_root" >/dev/null 2>&1 || true
  fi
  if command -v update-desktop-database >/dev/null 2>&1 && [ -d "$base/share/applications" ]; then
    update-desktop-database "$base/share/applications" >/dev/null 2>&1 || true
  fi
}
if [ "${1-}" = --remove ]; then
  test -f "$app/.observer-managed"
  if [ "$(readlink "$command" || true)" = "$app/dark-pawns-observer" ]; then rm "$command"; fi
  rm -f "$desktop" "$app/.observer-managed" "$app/dark-pawns-observer" "$app/NOTICES.txt" "$app/START.txt"
  for rel in $icon_files; do
    rm -f "$icon_root/$rel"
  done
  rmdir "$app" || true
  refresh_caches
  echo "Removed Observer. Saved games, recordings, preferences and credentials were left alone."
  exit 0
fi
if [ -e "$command" ] || [ -L "$command" ]; then
  test "$(readlink "$command" || true)" = "$app/dark-pawns-observer" || { echo "Command already in use." >&2; exit 1; }
fi
if [ ! -f "$app/.observer-managed" ]; then
  if [ -e "$desktop" ]; then
    echo "Existing desktop entry or icon found. Use the portable binary." >&2; exit 1
  fi
  for rel in $icon_files; do
    if [ -e "$icon_root/$rel" ]; then
      echo "Existing desktop entry or icon found. Use the portable binary." >&2; exit 1
    fi
  done
fi
mkdir -p "$app" "$base/bin" "$(dirname "$desktop")"
install -m 755 dark-pawns-observer "$app/dark-pawns-observer.new"
install -m 644 NOTICES.txt START.txt "$app"
for rel in $icon_files; do
  mkdir -p "$(dirname "$icon_root/$rel")"
  install -m 644 "icons/hicolor/$rel" "$icon_root/$rel"
done
mv "$app/dark-pawns-observer.new" "$app/dark-pawns-observer"
touch "$app/.observer-managed"
ln -sfn "$app/dark-pawns-observer" "$command"
while IFS= read -r line; do
  case "$line" in
    Exec=*) printf 'Exec="%s"\n' "$command";;
    *) printf '%s\n' "$line";;
  esac
done < org.darkpawns.Observer.desktop > "$desktop"
chmod 644 "$desktop"
refresh_caches
printf 'Installed Dark Pawns Observer. Launch %s\n' "$command"
