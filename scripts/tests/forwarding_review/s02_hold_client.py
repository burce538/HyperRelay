import json
import socket
import time

started = time.monotonic()
successful = 0
closed = False
try:
    with socket.create_connection(('192.168.0.235', 19181), timeout=5) as stream:
        stream.settimeout(1)
        while time.monotonic() - started < 20:
            payload = b's02-live'
            stream.sendall(payload)
            received = b''
            while len(received) < len(payload):
                chunk = stream.recv(len(payload)-len(received))
                if not chunk:
                    raise ConnectionError('closed')
                received += chunk
            assert received == payload
            successful += 1
            time.sleep(0.1)
except OSError:
    closed = True
result = {'passed': closed and successful > 0, 'successful_echoes': successful, 'closed': closed, 'elapsed': round(time.monotonic()-started, 3)}
print(json.dumps(result))
if not result['passed']:
    raise SystemExit(1)
