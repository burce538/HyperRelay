import json
import socket
import sys
import time

cfg = json.load(sys.stdin)
sock = socket.socket(socket.AF_INET, socket.SOCK_DGRAM)
sock.connect(("192.168.0.235", cfg["port"]))
sock.settimeout(.25)
started = time.monotonic()
replies, timeouts, corrupt, sequence = [], 0, 0, 0
while time.monotonic() - started < cfg["duration"]:
    payload = "control-recovery-%d" % sequence
    sock.send(payload.encode())
    try:
        response = json.loads(sock.recv(4096))
        if response["echo"] == payload:
            replies.append({"at": round(time.monotonic() - started, 3), "source": response["source"]})
        else:
            corrupt += 1
    except socket.timeout:
        timeouts += 1
    sequence += 1
    time.sleep(.05)
sock.close()
primary_before = any(r["source"] == "192.168.0.206" and r["at"] < 3 for r in replies)
fallback = [r for r in replies if r["source"] == "192.168.0.107"]
recovered = any(r["source"] == "192.168.0.206" and r["at"] > 47 for r in replies)
passed = primary_before and bool(fallback) and fallback[0]["at"] < 40 and recovered and corrupt == 0
print(json.dumps({"mode": cfg["mode"], "passed": passed, "primary_before": primary_before, "first_fallback_seconds": fallback[0]["at"] if fallback else None, "primary_recovered": recovered, "timeouts": timeouts, "corrupt": corrupt, "replies": replies}))
raise SystemExit(0 if passed else 1)
