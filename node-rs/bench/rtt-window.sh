#!/usr/bin/env bash
# Run on Linux with iproute2, iperf3 and Python as root.
set -euo pipefail

rust=$(realpath "$1")
output=$(realpath -m "$2")
work=$(mktemp -d)
tag=$(basename "$work" | cut -c 6-11)
left="rsq-$tag-in"
right="rsq-$tag-out"
edge_left="ri$tag"
edge_right="ro$tag"
ingress_pid=
egress_pid=
server_pid=
client_pid=
created_left=
created_right=

stop_roles() {
    for pid in "$client_pid" "$ingress_pid" "$egress_pid"; do
        if [[ -n "$pid" ]]; then
            kill "$pid" 2>/dev/null || true
            wait "$pid" 2>/dev/null || true
        fi
    done
    ingress_pid=
    egress_pid=
    client_pid=
}

cleanup() {
    stop_roles
    if [[ -n "$server_pid" ]]; then
        kill "$server_pid" 2>/dev/null || true
        wait "$server_pid" 2>/dev/null || true
    fi
    [[ -z "$created_left" ]] || ip netns del "$left"
    [[ -z "$created_right" ]] || ip netns del "$right"
    rm -f -- "$work"/*
    rmdir -- "$work"
}
trap cleanup EXIT
trap 'exit 1' HUP INT TERM
umask 077

ip netns add "$left"
created_left=1
ip netns add "$right"
created_right=1
ip link add name "$edge_left" netns "$left" type veth peer name "$edge_right" netns "$right"
ip -n "$left" link set lo up
ip -n "$right" link set lo up
ip -n "$left" addr add 10.233.0.1/30 dev "$edge_left"
ip -n "$right" addr add 10.233.0.2/30 dev "$edge_right"
ip -n "$left" link set "$edge_left" up
ip -n "$right" link set "$edge_right" up
ip netns exec "$left" tc qdisc add dev "$edge_left" root netem delay 40ms limit 20000
ip netns exec "$right" tc qdisc add dev "$edge_right" root netem delay 40ms limit 20000

ingress_key=$("$rust" keygen "$work/in.pk8")
egress_key=$("$rust" keygen "$work/out.pk8")
ip netns exec "$right" iperf3 -s -B 127.0.0.1 -p 5201 >"$work/iperf-server" 2>&1 &
server_pid=$!

ready() {
    local file=$1 pid=$2
    for _ in {1..120}; do
        if grep -q '^ready ' "$file"; then return; fi
        if ! kill -0 "$pid" 2>/dev/null; then break; fi
        sleep .1
    done
    cat "$file" "$file.err" >&2
    return 1
}

for window in 32 8 16; do
    ip netns exec "$right" env NYANPASS_QUIC_SEND_WINDOW_MIB="$window" NYANPASS_QUIC_STATS=1 \
        "$rust" egress 10.233.0.2:4433 127.0.0.1:5201 7 "$work/out.pk8" "$ingress_key" >"$work/egress" 2>"$work/egress.err" &
    egress_pid=$!
    ready "$work/egress" "$egress_pid"
    ip netns exec "$left" env NYANPASS_QUIC_SEND_WINDOW_MIB="$window" NYANPASS_QUIC_STATS=1 \
        "$rust" ingress 127.0.0.1:5202 10.233.0.2:4433 127.0.0.1:5201 7 "$work/in.pk8" "$egress_key" >"$work/ingress" 2>"$work/ingress.err" &
    ingress_pid=$!
    ready "$work/ingress" "$ingress_pid"
    for streams in 1 4; do
        rate=0
        if [[ "$streams" == 4 ]]; then rate=150; fi
        options=()
        if ((rate)); then options+=(-b "$rate"M); fi
        timeout 26s ip netns exec "$left" iperf3 -J -c 127.0.0.1 -p 5202 -O 3 -t 8 -P "$streams" "${options[@]}" >"$work/iperf" &
        client_pid=$!
        status=0
        wait "$client_pid" || status=$?
        client_pid=
        python3 - "$window" "$streams" "$work" "$status" "$rate" "$ingress_pid" "$egress_pid" >>"$output" <<'PY'
import json, pathlib, sys
window, streams, work, status, rate, *pids = sys.argv[1:]
logs = pathlib.Path(work)
raw = (logs / "iperf").read_text()
try:
    iperf = json.loads(raw)
except json.JSONDecodeError:
    iperf = {"error": raw}
valid = not int(status) and bool(iperf.get("end", {}).get("sum_received", {}).get("bytes"))
roles = {}
for role, pid in zip(("ingress", "egress"), pids):
    status_lines = pathlib.Path(f"/proc/{pid}/status").read_text().splitlines()
    peak = next(int(line.split()[1]) for line in status_lines if line.startswith("VmHWM:"))
    stats = [line for line in (logs / (role + ".err")).read_text().splitlines() if line.startswith("quic-stats ")]
    roles[role] = {"processPeakRssMiB": peak / 1024, "quic": stats[-4:]}
print(json.dumps({"windowMiB": int(window), "streams": int(streams), "netemRttMs": 80,
                  "offeredMbps": int(rate) * int(streams), "valid": valid, "exitCode": int(status),
                  "roles": roles, "iperf": iperf}))
PY
    done
    stop_roles
done
