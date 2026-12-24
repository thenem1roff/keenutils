#!/bin/sh
# No downloads, package installation, root escalation or service changes.
set -eu
HERE=$(CDPATH= cd -- "$(dirname -- "$0")" && pwd)
case "$(uname -m)" in
  aarch64|arm64) BIN="$HERE/torrbench-linux-arm64" ;;
  x86_64|amd64) BIN="$HERE/torrbench-linux-amd64" ;;
  *) echo "Unsupported CPU: $(uname -m)" >&2; exit 2 ;;
esac
[ -x "$BIN" ] || { echo "Binary missing or not executable: $BIN" >&2; exit 2; }
exec "$BIN" "$@"
