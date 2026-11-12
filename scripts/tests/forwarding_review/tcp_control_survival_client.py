import json
import socket
import sys
import time

cfg = json.load(sys.stdin)
started = time.monotonic()
successes, error = [], None
try:
    with socket.create_connection(("192.168.0.235", cfg["port"]), timeout=3) as conn:
        sequence = 0
        while time.monotonic() - started < 35:
            payload = ("control-survival-%08d" % sequence).encode()
            conn.sendall(payload)
            received = bytearray()
            while len(received) < len(payload):
                part = conn.recv(len(payload) - len(received))
                if not part:
                    raise RuntimeError("existing TCP connection was closed")
                received.extend(part)
            if received != payload:
                raise RuntimeError("response payload mismatch")
            successes.append(round(time.monotonic() - started, 3))
            sequence += 1
            time.sleep(.1)
except Exception as exc:
    error = str(exc)
passed = error is None and bool(successes) and successes[0] < 3 and successes[-1] > 33
print(json.dumps({"passed": passed, "error": error, "successful_echoes": len(successes), "first_success": successes[0] if successes else None, "last_success": successes[-1] if successes else None}))
raise SystemExit(0 if passed else 1)
