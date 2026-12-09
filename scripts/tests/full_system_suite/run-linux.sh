#!/usr/bin/env bash
set -euo pipefail

suite=$(cd "$(dirname "$0")" && pwd)
repo=$(cd "$suite/../../.." && pwd)
cd "$repo"
if [[ $(uname -s) != Linux ]]; then
  echo 'Run station regressions on Linux.' >&2
  exit 1
fi

output=$(mktemp -d "${TMPDIR:-/tmp}/hyperrelay-stations.XXXXXX")
echo "Station logs: $output"
export NODE_PATH="${NODE_PATH:-$repo/frontend/node_modules}"
build=${CONSOLE_TEST_BUILD_DIR:-$output}
if [[ $build == "$output" ]]; then
  go build -o "$build/master" ./cmd/master
  go build -o "$build/node" ./cmd/node
  npm --prefix frontend ci --no-fund --no-audit
  npm --prefix frontend run build
  mkdir -p "$build/public/console"
  cp -a frontend/dist/. "$build/public/console/"
  if [[ -f docs/manual/site/index.html ]]; then
    mkdir -p "$build/public/docs"
    cp -a docs/manual/site/. "$build/public/docs/"
  fi
fi
build=$(realpath "$build")
[[ -x "$build/master" && -x "$build/node" && -f "$build/public/console/index.html" ]] || {
  echo 'The build directory must contain Linux master, node and public/console/index.html.' >&2
  exit 1
}

local_port() {
  python3 -c 'import socket; s = socket.socket(); s.bind(("127.0.0.1", 0)); print(s.getsockname()[1])'
}

run_station() (
  file=$1
  folder="$output/station-${file#station}"
  folder=${folder%.js}
  mkdir -p "$folder"
  export CONSOLE_TEST_ARTIFACTS="$folder"
  export CONSOLE_TEST_PASSWORD
  CONSOLE_TEST_PASSWORD=$(python3 -c 'import secrets; print(secrets.token_hex(18))')
  port=$(local_port)
  export CONSOLE_TEST_BASE="http://127.0.0.1:$port"
  cat > "$folder/config.yml" <<EOF
listen: "127.0.0.1:$port"
database-path: "sqlite3://$folder/test.db"
html-path: "$build/public"
EOF

  master_pid=''
  node_pid=''
  fixture_pid=''
  cleanup() {
    for pid in "$node_pid" "$fixture_pid" "$master_pid"; do
      if [[ -n $pid ]]; then kill "$pid" 2>/dev/null || true; wait "$pid" 2>/dev/null || true; fi
    done
  }
  trap cleanup EXIT
  ADMIN=admin ADMIN_PASS="$CONSOLE_TEST_PASSWORD" GIN_MODE=release \
    "$build/master" -config "$folder/config.yml" > "$folder/master.log" 2>&1 &
  master_pid=$!
  for attempt in {1..300}; do
    if curl -fsS "$CONSOLE_TEST_BASE/console/" -o /dev/null 2>/dev/null; then break; fi
    kill -0 "$master_pid" 2>/dev/null || return 1
    sleep .2
  done
  curl -fsS "$CONSOLE_TEST_BASE/console/" -o /dev/null || return 1

  case "$file" in
    station9_*|station12_*)
      export CONSOLE_TEST_GATEWAY="http://127.0.0.1:$(local_port)"
      export CONSOLE_TEST_PAYMENT_SECRET
      CONSOLE_TEST_PAYMENT_SECRET=$(python3 -c 'import secrets; print(secrets.token_hex(18))')
      node "$suite/mock-integrations.js" "$folder" > "$folder/gateway.log" 2>&1 &
      fixture_pid=$!
      for attempt in {1..50}; do
        if curl -fsS "$CONSOLE_TEST_GATEWAY/health" -o /dev/null 2>/dev/null; then break; fi
        sleep .1
      done
      curl -fsS "$CONSOLE_TEST_GATEWAY/health" -o /dev/null || return 1
      ;;
    station18_*)
      inbound_token=$(python3 - "$folder/test.db" <<'PY'
import sqlite3, sys
with sqlite3.connect(sys.argv[1]) as db:
    row = db.execute("SELECT token FROM device_groups WHERE type IN ('in', 'DeviceGroupType_Inbound') ORDER BY id LIMIT 1").fetchone()
    if not row or not row[0]:
        raise SystemExit("missing inbound device_group token")
    print(row[0])
PY
)
      "$build/node" -u "$CONSOLE_TEST_BASE" -t "$inbound_token" --trust-private-network \
        --state-dir "$folder/node-state" > "$folder/node.log" 2>&1 &
      node_pid=$!
      ;;
  esac

  if ! timeout 100s node "$suite/run-isolated-station.js" "$file" > "$folder/station.log" 2>&1; then
    tail -12 "$folder/station.log" >&2
    return 1
  fi
  python3 - "$folder/test.db" <<'PY'
import sqlite3
import sys

with sqlite3.connect(sys.argv[1]) as db:
    assert db.execute('PRAGMA quick_check').fetchall() == [('ok',)]
PY
  grep '^STATION ' "$folder/station.log"
)

failed=0
files=("$@")
if (("${#files[@]}" == 0)); then
  mapfile -t files < <(cd "$suite" && printf '%s\n' station*.js | sort -V)
fi
for file in "${files[@]}"; do
  if [[ ! $file =~ ^station[0-9]+_[a-z0-9_]+\.js$ ]] || [[ ! -f "$suite/$file" ]]; then
    echo "Unknown station: $file" >&2
    exit 1
  fi
  run_station "$file" || failed=1
done
exit "$failed"
