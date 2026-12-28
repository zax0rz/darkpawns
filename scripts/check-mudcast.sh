#!/bin/sh
# Run the adapter against a disposable local hub. Never reads the live hub configuration.
set -eu
cd "$(dirname "$0")/.."
export GOEXPERIMENT=nojsonv2
unset DP_MUDCAST_HUB_URL DP_MUDCAST_SIGNING_KEY DP_MUDCAST_DOMAIN DP_MUDCAST_SIGNING_KID DP_MUDCAST_MIN_DELAY
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT
if [ -z "${MUDCAST_TEST_HUB:-}" ]; then
  hub=${1:-../mudcast}
  if [ ! -f "$hub/cmd/mudcast-server/main.go" ]; then
    echo "Use scripts/check-mudcast.sh /path/to/mudcast or set MUDCAST_TEST_HUB to the hub executable." >&2
    exit 2
  fi
  (cd "$hub" && go build -o "$tmp/hub" ./cmd/mudcast-server)
  export MUDCAST_TEST_HUB="$tmp/hub"
fi
if [ ! -x "$MUDCAST_TEST_HUB" ]; then
  echo "MUDCAST_TEST_HUB must be an executable file" >&2
  exit 2
fi
export MUDCAST_TEST_HUB="$(realpath "$MUDCAST_TEST_HUB")"
go test -race -count=1 -run 'MUDcast|Mudcast|MudCast|MCSP' ./cmd/mudlet-package ./cmd/server ./pkg/session
