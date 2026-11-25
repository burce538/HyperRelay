"""Count QUIC socket writes and interface transmit events during a Linux A/B."""

import json
import os
from pathlib import Path
import re
import subprocess
import sys
import time


def collect(pid, start, duration, iface, perf_home):
    sockets = subprocess.check_output(["ss", "-H", "-a", "-u", "-n", "-p"], text=True)
    fds = sorted({int(fd) for fd in re.findall(rf"\bpid={pid},fd=(\d+)\b", sockets)})
    if not fds:
        raise RuntimeError(f"process {pid} has no UDP sockets")
    fd_filter = " || ".join(f"fd == {fd}" for fd in fds)
    device_filter = f'name == "{iface}"'
    events = [
        ("sendto", "syscalls:sys_enter_sendto", fd_filter),
        ("sendmsg", "syscalls:sys_enter_sendmsg", fd_filter),
        ("sendmmsg", "syscalls:sys_enter_sendmmsg", fd_filter),
        ("write", "syscalls:sys_enter_write", fd_filter),
        ("driver_tx", "net:net_dev_start_xmit", device_filter),
        ("driver_tx_gso", "net:net_dev_start_xmit", device_filter + " && gso_segs > 1"),
    ]
    env = os.environ.copy()
    perf = "perf"
    if perf_home:
        root = Path(perf_home)
        perf = str(root / "usr/bin/perf")
        env["LD_LIBRARY_PATH"] = ":".join(
            str(root / folder) for folder in ("usr/lib/x86_64-linux-gnu", "lib/x86_64-linux-gnu")
        )
    cmd = [perf, "stat", "-x,", "--no-big-num", "-p", pid]
    for _, event, condition in events:
        cmd.extend(["-e", event, "--filter", condition])
    cmd.extend(["--", "sleep", duration])
    time.sleep(max(0, float(start) - time.time()))
    stat = subprocess.run(cmd, capture_output=True, text=True, env=env, check=False)
    if stat.returncode:
        raise RuntimeError(stat.stderr)
    rows = [line.strip().split(",") for line in stat.stderr.splitlines() if line.strip()]
    if len(rows) != len(events) or any(row[2] != event for (_, event, _), row in zip(events, rows)):
        raise RuntimeError(stat.stderr)
    metrics = {label: int(row[0]) for (label, _, _), row in zip(events, rows)}
    return {"udpFds": fds, "interface": iface, "events": metrics}


if __name__ == "__main__":
    print(json.dumps(collect(*sys.argv[1:])))
