import concurrent.futures
import json
import random
import socket
import sys
import time
import hashlib

configuration = json.load(sys.stdin)

def halfclose(item):
    payload = random.Random(item["client"]).randbytes([0, 1400, 100000][item["client"]])
    expected = b"sha256:" + hashlib.sha256(payload).digest() + payload[::-1] + b"z" * 262144
    received = bytearray()
    error = None
    try:
        with socket.create_connection(("192.168.0.235", item["port"]), timeout=8) as conn:
            conn.sendall(payload)
            conn.shutdown(socket.SHUT_WR)
            while True:
                data = conn.recv(65536)
                if not data:
                    break
                received.extend(data)
    except OSError as err:
        error = str(err)
    return {"protocol": item["protocol"], "client": item["client"], "request_bytes": len(payload),
            "received_bytes": len(received), "expected_bytes": len(expected), "error": error,
            "passed": error is None and received == expected}


if configuration.get("halfclose"):
    with concurrent.futures.ThreadPoolExecutor(max_workers=4) as workers:
        results = list(workers.map(halfclose, configuration["cases"]))
    report = {"halfclose": True, "results": results, "passed": all(r["passed"] for r in results)}
    print(json.dumps(report))
    raise SystemExit(0 if report["passed"] else 1)

def recovery(item):
    started = time.monotonic()
    received_times = []
    seq = 0
    with socket.socket(socket.AF_INET, socket.SOCK_DGRAM) as conn:
        conn.settimeout(.3)
        conn.connect(("192.168.0.235", item["port"]))
        while time.monotonic() - started < 45:
            payload = (item["protocol"] + ":" + str(seq)).encode().ljust(64, b"x")
            seq += 1
            try:
                conn.send(payload)
                # Late replies are not evidence of content corruption. Only a
                # matching new request is evidence that forwarding recovered.
                deadline = time.monotonic() + .3
                while time.monotonic() < deadline:
                    if conn.recv(65535) == payload:
                        received_times.append(round(time.monotonic() - started, 3))
                        break
            except OSError:
                pass
            time.sleep(.05)
    return {"protocol": item["protocol"], "successful_reply_offsets": received_times,
            "passed": any(t < 3 for t in received_times) and any(t > 8 for t in received_times)}


if configuration.get("recovery"):
    with concurrent.futures.ThreadPoolExecutor(max_workers=4) as workers:
        recovered = list(workers.map(recovery, configuration["cases"]))
    report = {"recovery": True, "results": recovered, "passed": all(r["passed"] for r in recovered)}
    print(json.dumps(report))
    raise SystemExit(0 if report["passed"] else 1)


def verify(item):
    rng = random.Random(2710 + item["client"])
    lengths = [64, 1400, 100, 2000, 60000]
    if configuration["phase"] != "before":
        lengths += [0, 1, 2, 3, 65507] + [rng.randrange(1, 12001) for _ in range(25)]
    results = []
    previous = set()
    with socket.socket(socket.AF_INET, socket.SOCK_DGRAM) as conn:
        conn.settimeout(2)
        conn.connect(("192.168.0.235", item["port"]))
        for seq, length in enumerate(lengths):
            payload = rng.randbytes(length)
            timeouts = 0
            duplicates = 0
            for attempt in range(1 if configuration["phase"] == "before" else 3):
                try:
                    conn.send(payload)
                    while True:
                        received = conn.recv(65535)
                        if received == payload or received not in previous:
                            break
                        duplicates += 1
                    results.append({"sequence": seq, "length": length, "received": len(received), "equal": received == payload, "timeouts": timeouts, "duplicates": duplicates})
                    break
                except socket.timeout:
                    timeouts += 1
            else:
                results.append({"sequence": seq, "length": length, "equal": False, "error": "timed out", "timeouts": timeouts})
                if configuration.get('fail_fast'):
                    break  # Keep failure evidence; do not wait for every later packet.
            previous.add(payload)
    return {"protocol": item["protocol"], "client": item["client"], "results": results, "passed": all(r["equal"] for r in results)}


with concurrent.futures.ThreadPoolExecutor(max_workers=4) as workers:
    results = list(workers.map(verify, configuration["cases"]))
report = {"phase": configuration["phase"], "results": results, "passed": all(r["passed"] for r in results)}
print(json.dumps(report))
raise SystemExit(0 if report["passed"] else 1)
