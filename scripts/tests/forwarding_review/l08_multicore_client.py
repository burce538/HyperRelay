import concurrent.futures
import json
import subprocess
import sys
import time

# Four independent iperf processes; Debian's iperf3 -P4 otherwise saturates one CPU.
host, first_port = sys.argv[1], int(sys.argv[2])


def run(cpu):
    args = ['taskset', '-c', str(cpu), 'iperf3', '-c', host, '-p', str(first_port + cpu),
            '-u', '-P', '1', '-b', '250000000', '-l', '1400', '-t', '30', '-O', '3',
            '-J', '--get-server-output', '--connect-timeout', '5000']
    started = time.monotonic()
    p = subprocess.run(args, capture_output=True, text=True, timeout=43)
    return dict(cpu=cpu, command=args, started=started, ended=time.monotonic(),
                code=p.returncode, stdout=p.stdout, stderr=p.stderr)


with concurrent.futures.ThreadPoolExecutor(max_workers=4) as pool:
    rows = list(pool.map(run, range(4)))
print(json.dumps(dict(processes=rows)))
sys.exit(0 if all(r['code'] == 0 for r in rows) else 1)
