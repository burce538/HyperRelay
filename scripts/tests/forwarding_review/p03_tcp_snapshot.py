"""Socket metadata and paired CPU counters only, never application payload."""
import json
import os
import pathlib
import subprocess
import sys
import time

role = sys.argv[1]
filters = dict(ingress='( sport = :19182 or dport = :29190 )',
               egress='( sport = :29190 or dport = :5201 )',
               client='( dport = :19182 )', target='( sport = :5201 )')
assert role in filters
before = time.monotonic()
result = dict(role=role, monotonic=before, time_ms=int(time.time() * 1000),
              clk_tck=os.sysconf('SC_CLK_TCK'), cpu=[line for line in pathlib.Path('/proc/stat').read_text().splitlines()
                                if line.startswith('cpu')])
if role in ('ingress', 'egress'):
    pid = int(sys.argv[2])
    root = pathlib.Path('/proc') / str(pid)
    f = (root / 'stat').read_text().rsplit(')', 1)[1].split()
    group = next(line.split(':', 2)[2] for line in (root / 'cgroup').read_text().splitlines()
                 if line.startswith('0::'))
    cg = (pathlib.Path('/sys/fs/cgroup') / group.lstrip('/')).resolve()
    assert cg.is_relative_to('/sys/fs/cgroup')
    result['process'] = dict(pid=pid, utime=int(f[11]), stime=int(f[12]), starttime=int(f[19]))
    result['cgroup_cpu'] = dict((line.split()[0], int(line.split()[1]))
                                for line in (cg / 'cpu.stat').read_text().splitlines())
s = subprocess.run(['ss', '-tinmepH', 'state', 'established', filters[role]],
                   text=True, capture_output=True, timeout=3, check=True)
result.update(tcp_sockets=s.stdout, collection_seconds=time.monotonic() - before)
print(json.dumps(result))
