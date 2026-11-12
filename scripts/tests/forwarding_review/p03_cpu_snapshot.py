"""Read-only, paired Linux CPU counters; no process argv or environment."""
import json
import os
import pathlib
import subprocess
import time


def proc_stat(pid):
    raw = (pathlib.Path('/proc') / str(pid) / 'stat').read_text()
    fields = raw.rsplit(')', 1)[1].split()
    return dict(pid=int(pid), utime=int(fields[11]), stime=int(fields[12]),
                starttime=int(fields[19]))


pid = int(subprocess.check_output(
    ['systemctl', 'show', 'nyanpass-node', '-p', 'MainPID', '--value'], text=True))
assert pid > 1
root = pathlib.Path('/proc') / str(pid)
group = next(line.split(':', 2)[2] for line in (root / 'cgroup').read_text().splitlines()
             if line.startswith('0::'))
cg = (pathlib.Path('/sys/fs/cgroup') / group.lstrip('/')).resolve()
assert cg.is_relative_to('/sys/fs/cgroup')
cpu_max = (cg / 'cpu.max').read_text().strip() if (cg / 'cpu.max').exists() else None
rows = []
start = time.monotonic()
for i in range(21):
    before = time.monotonic_ns()
    cpu = [line for line in pathlib.Path('/proc/stat').read_text().splitlines()
           if line.startswith('cpu')]
    process = proc_stat(pid)
    tasks = []
    for task in (root / 'task').iterdir():
        try:
            fields = (task / 'stat').read_text().rsplit(')', 1)[1].split()
            tasks.append(dict(tid=int(task.name), utime=int(fields[11]), stime=int(fields[12]),
                              schedstat=[int(x) for x in (task / 'schedstat').read_text().split()]))
        except FileNotFoundError:
            pass
    cgroup_cpu = dict((line.split()[0], int(line.split()[1]))
                     for line in (cg / 'cpu.stat').read_text().splitlines())
    rows.append(dict(before_ns=before, after_ns=time.monotonic_ns(), cpu=cpu,
                     process=process, threads=tasks, cgroup_cpu=cgroup_cpu))
    remaining = start + i + 1 - time.monotonic()
    if i < 20 and remaining > 0:
        time.sleep(remaining)
print(json.dumps(dict(boot_id=pathlib.Path('/proc/sys/kernel/random/boot_id').read_text().strip(),
                      clk_tck=os.sysconf('SC_CLK_TCK'), cpu_count=os.cpu_count(),
                      cgroup=group, cpu_max=cpu_max,
                      cpu_controller_available=cpu_max is not None, rows=rows)))
