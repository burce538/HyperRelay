"""Read-only Linux evidence; never read process arguments, environments or config."""
import json
import pathlib
import subprocess
import time


def read(path):
    try:
        return pathlib.Path(path).read_text()
    except OSError:
        return None


def command(args):
    try:
        p = subprocess.run(args, capture_output=True, text=True, timeout=4)
        return {"code": p.returncode, "stdout": p.stdout, "stderr": p.stderr}
    except (OSError, subprocess.TimeoutExpired) as error:
        return {"unavailable": type(error).__name__}


files = ["/proc/stat", "/proc/net/snmp", "/proc/net/netstat", "/proc/net/dev",
         "/proc/net/softnet_stat", "/proc/meminfo",
         "/proc/sys/net/core/rmem_max", "/proc/sys/net/core/wmem_max",
         "/proc/sys/net/ipv4/udp_rmem_min", "/proc/sys/net/ipv4/udp_wmem_min"]
interfaces = {}
for interface in pathlib.Path("/sys/class/net").iterdir():
    interfaces[interface.name] = {"mtu": read(interface / "mtu"),
                                  "offload": command(["ethtool", "-k", interface.name])}
print(json.dumps({"sampled_at_ms": int(time.time() * 1000),
                  "files": {p: read(p) for p in files},
                  "interfaces": interfaces,
                  "udp_sockets": command(["ss", "-u", "-a", "-n", "-m"]),
                  "tcp_sockets": command(["ss", "-t", "-a", "-n", "-i"])}))
