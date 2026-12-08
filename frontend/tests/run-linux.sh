#!/usr/bin/env bash
set -euo pipefail

repo=$(cd "$(dirname "$0")/../.." && pwd)
cd "$repo"
if [[ $(uname -s) != Linux ]]; then
  echo 'Run the console regression on Linux.' >&2
  exit 1
fi

sandbox=$(mktemp -d "${TMPDIR:-/tmp}/hyperrelay-console-test.XXXXXX")
pid=''
cleanup() {
  if [[ -n $pid ]]; then
    kill "$pid" 2>/dev/null || true
    wait "$pid" 2>/dev/null || true
  fi
  rm -rf -- "$sandbox"
}
trap cleanup EXIT

if [[ -n ${CONSOLE_TEST_BUILD_DIR:-} ]]; then
  build=$(realpath "$CONSOLE_TEST_BUILD_DIR")
  master="$build/master"
  assets="$build/public/console"
else
  npm --prefix frontend ci --no-fund --no-audit
  npm --prefix frontend run build
  master="$sandbox/master"
  go build -o "$master" ./cmd/master
  assets="$repo/frontend/dist"
fi
[[ -x $master && -f $assets/index.html ]]
mkdir -p "$sandbox/public/console"
cp -a "$assets/." "$sandbox/public/console/"
mkdir -p "$sandbox/public/download"
cp public/download/hyperrelay_config.json "$sandbox/public/download/"

port=$(python3 -c 'import socket; s = socket.socket(); s.bind(("127.0.0.1", 0)); print(s.getsockname()[1])')
export CONSOLE_TEST_ADMIN=console-admin
export CONSOLE_TEST_PASSWORD
CONSOLE_TEST_PASSWORD=$(python3 -c 'import secrets; print(secrets.token_hex(18))')
export CONSOLE_TEST_BASE="http://127.0.0.1:$port"

cat > "$sandbox/config.yml" <<EOF
listen: "127.0.0.1:$port"
database-path: "sqlite3://$sandbox/test.db"
html-path: "$sandbox/public"
disable-queue: true
EOF

ADMIN="$CONSOLE_TEST_ADMIN" ADMIN_PASS="$CONSOLE_TEST_PASSWORD" GIN_MODE=release \
  "$master" -config "$sandbox/config.yml" > "$sandbox/master.log" 2>&1 &
pid=$!
ready=false
for _ in {1..300}; do
  if curl -fsS "$CONSOLE_TEST_BASE/console/" -o /dev/null 2>/dev/null; then
    ready=true
    break
  fi
  if ! kill -0 "$pid" 2>/dev/null; then break; fi
  sleep .2
done
if ! $ready; then
  echo 'The isolated Master did not start.' >&2
  exit 1
fi

node frontend/tests/regression.mjs
