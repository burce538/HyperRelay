"""Read-only aggregate memory metadata; no arguments or full environment output."""
import collections
import gzip
import json
import os
import pathlib
import re
import signal
import subprocess
import sys
import time

output_path, seconds, role = pathlib.Path(sys.argv[1]), int(sys.argv[2]), sys.argv[3]
assert role in ('ingress', 'egress') and 1 <= seconds <= 3600
pid = int(subprocess.check_output(['systemctl', 'show', 'nyanpass-node', '-p', 'MainPID', '--value'], text=True))
assert pid > 1
proc = pathlib.Path('/proc') / str(pid)
start_ticks = proc.joinpath('stat').read_text().rsplit(')', 1)[1].split()[19]
group = subprocess.check_output(['systemctl', 'show', 'nyanpass-node', '-p', 'ControlGroup', '--value'], text=True).strip()
cgroup = (pathlib.Path('/sys/fs/cgroup') / group.lstrip('/')).resolve()
assert cgroup.is_relative_to('/sys/fs/cgroup')
stop = False


def stopping(_signum, _frame):
    global stop
    stop = True


signal.signal(signal.SIGTERM, stopping)
signal.signal(signal.SIGINT, stopping)


def kv_kib(file):
    out = {}
    for line in file.read_text().splitlines():
        k, _, v = line.partition(':')
        if re.fullmatch(r'\s*\d+\s+kB\s*', v):
            out[k] = int(v.split()[0])
    return out


env = {x.split(b'=', 1)[0]: x.split(b'=', 1)[1] for x in proc.joinpath('environ').read_bytes().split(bytes([0])) if b'=' in x}
opts = dict(x.split('=', 1) for x in env.get(b'GODEBUG', b'').decode().split(',') if '=' in x)
allowed = {k: v for k, v in opts.items() if k in ('madvdontneed', 'disablethp', 'scavtrace') and re.fullmatch(r'\d+', v)}
del env
system_thp = {}
for key in ('enabled', 'defrag'):
    file = pathlib.Path('/sys/kernel/mm/transparent_hugepage') / key
    system_thp[key] = file.read_text().strip() if file.exists() else None
output_path.parent.mkdir(parents=True, exist_ok=True)
start = time.monotonic()
with gzip.open(output_path, 'wt', compresslevel=1) as output:
    for index in range(seconds + 1):
        if stop:
            break
        row = dict(role=role, pid=pid, monotonic=time.monotonic(), time_ms=int(time.time() * 1000))
        try:
            assert proc.joinpath('stat').read_text().rsplit(')', 1)[1].split()[19] == start_ticks
            status = kv_kib(proc / 'status')
            row['status_kib'] = {k: status.get(k) for k in ('VmRSS', 'VmHWM', 'RssAnon', 'RssFile', 'VmSwap', 'VmSize')}
            row['fd_count'] = len(list(proc.joinpath('fd').iterdir()))
            row['host_sockstat'] = pathlib.Path('/proc/net/sockstat').read_text().strip()
            mem = kv_kib(pathlib.Path('/proc/meminfo'))
            row['host_memory_kib'] = {k: mem.get(k) for k in ('MemAvailable', 'Slab', 'SReclaimable', 'SUnreclaim', 'KernelStack', 'PageTables', 'AnonHugePages')}
            if index % 10 == 0:
                row['smaps_kib'] = kv_kib(proc / 'smaps_rollup')
                kinds = collections.Counter()
                for fd in proc.joinpath('fd').iterdir():
                    try:
                        name = os.readlink(fd)
                        kinds['socket' if name.startswith('socket:') else 'pipe' if name.startswith('pipe:') else 'anon_inode' if name.startswith('anon_inode:') else 'file_or_other'] += 1
                    except FileNotFoundError:
                        kinds['closed_during_sample'] += 1
                row['fd_types'] = dict(kinds)
                row['cgroup'] = {k: (cgroup / k).read_text().strip() for k in ('memory.current', 'memory.peak', 'memory.max', 'memory.events') if (cgroup / k).exists()}
                row['allowed_godebug'] = allowed
                row['host_thp'] = system_thp
        except (OSError, ValueError, AssertionError) as exc:
            row['error_type'] = type(exc).__name__
        output.write(json.dumps(row) + '\n')
        output.flush()
        latest = pathlib.Path(str(output_path) + '.latest.json')
        temp = pathlib.Path(str(latest) + '.tmp')
        temp.write_text(json.dumps(row))
        temp.replace(latest)
        remaining = start + index + 1 - time.monotonic()
        if remaining > 0:
            time.sleep(remaining)
