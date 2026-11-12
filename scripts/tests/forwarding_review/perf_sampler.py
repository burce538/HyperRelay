"""Low-frequency Linux counters. No process arguments or environments are read."""
import json
import gzip
import pathlib
import re
import signal
import subprocess
import sys
import time

path, seconds, role = pathlib.Path(sys.argv[1]), int(sys.argv[2]), sys.argv[3]
path.parent.mkdir(parents=True, exist_ok=True)
stop_requested = False


def stop_sampling(_signum, _frame):
    global stop_requested
    stop_requested = True


signal.signal(signal.SIGTERM, stop_sampling)
signal.signal(signal.SIGINT, stop_sampling)


def text(name):
    try:
        return pathlib.Path(name).read_text()
    except OSError:
        return None


def tables(name):
    lines = (text(name) or '').splitlines()
    result = {}
    for i in range(0, len(lines) - 1, 2):
        key, values = lines[i].split(), lines[i + 1].split()
        if key[0] == values[0]:
            result[key[0].rstrip(':')] = dict(zip(key[1:], [int(v) for v in values[1:]]))
    return result


def process(pid):
    try:
        root = pathlib.Path('/proc') / str(pid)
        fields = (root / 'stat').read_text().rsplit(')', 1)[1].split()
        status = dict(line.split(':', 1) for line in (root / 'status').read_text().splitlines())
        return dict(pid=int(pid), ticks=int(fields[11]) + int(fields[12]),
                    rss_kib=int(status.get('VmRSS', '0 kB').split()[0]), threads=int(status.get('Threads', '0')))
    except (OSError, ValueError, IndexError):
        return dict(pid=pid, unavailable=True)


pid = None
dynamic_unit = None
socket_every = int(sys.argv[5]) if len(sys.argv) > 5 else 1
assert 1 <= socket_every <= 60
if len(sys.argv) > 4:
    selector = sys.argv[4]
    if selector == '-':
        pass
    elif selector.startswith('unit:'):
        assert role == 'egress_fixture'
        dynamic_unit = selector[5:]
        assert re.fullmatch(r'nyanpass-review-(?:p02-sn|p07-n)-[0-9]+', dynamic_unit)
        group = subprocess.check_output(['systemctl', 'show', dynamic_unit, '-p', 'ControlGroup', '--value'], text=True).strip()
        group_file = (pathlib.Path('/sys/fs/cgroup') / group.lstrip('/') / 'cgroup.procs').resolve()
        assert group_file.is_relative_to('/sys/fs/cgroup')
    else:
        assert role == 'egress_fixture' and selector.isdigit() and int(selector) > 1
        pid = selector
try:
    if role in ['ingress', 'egress']:
        pid = subprocess.check_output(['systemctl', 'show', 'nyanpass-node', '-p', 'MainPID', '--value'], text=True).strip()
    elif role == 'master':
        pid = subprocess.check_output(['docker', 'inspect', '--format', '{{.State.Pid}}', 'nyanpass-master'], text=True).strip()
except (OSError, subprocess.SubprocessError):
    pass
start = time.monotonic()
opener = gzip.open(path, 'wt', compresslevel=1) if path.suffix == '.gz' else path.open('w')
with opener as output:
    for index in range(seconds + 1):
        if stop_requested:
            break
        sample = dict(time_ms=int(time.time() * 1000), monotonic=time.monotonic(),
                      cpu=[line for line in (text('/proc/stat') or '').splitlines() if line.startswith('cpu')],
                      snmp=tables('/proc/net/snmp'), softnet=text('/proc/net/softnet_stat'),
                      netdev=text('/proc/net/dev'), memory=[line for line in (text('/proc/meminfo') or '').splitlines()
                                                          if line.startswith(('MemAvailable:', 'MemFree:', 'SwapFree:'))])
        if dynamic_unit:
            candidates = (text(group_file) or '').split()
            pid = candidates[0] if len(candidates) == 1 else None
            sample['agent_unit'] = dynamic_unit
            if not pid:
                sample['agent_process'] = dict(unavailable=True, reason='unit has no single live process')
        if pid:
            sample['agent_process'] = process(pid)
        try:
            sample['udp_socket_memory_sampled'] = index % socket_every == 0
            sample['udp_socket_memory'] = subprocess.check_output(['ss', '-u', '-a', '-n', '-m'], text=True, timeout=1) if index % socket_every == 0 else None
        except (OSError, subprocess.SubprocessError):
            sample['udp_socket_memory'] = None
        output.write(json.dumps(sample) + '\n')
        output.flush()
        remaining = start + index + 1 - time.monotonic()
        if remaining > 0:
            time.sleep(remaining)
