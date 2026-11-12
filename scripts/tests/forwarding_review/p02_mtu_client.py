"""Low-rate, exact-body probes; loss/timeouts remain visible in results."""
import hashlib
import json
import os
import socket
import sys
import time

host, udp_port, tcp_port = sys.argv[1], int(sys.argv[2]), int(sys.argv[3])
sizes = [64, 1000, 1150, 1180, 1200, 1250, 1400, 1472, 2000, 60000]
nonce = os.urandom(16)
rows = []
with socket.socket(socket.AF_INET, socket.SOCK_DGRAM) as s:
    s.connect((host, udp_port))
    for size in sizes:
        for rep in range(5):
            body = (hashlib.sha256(nonce + size.to_bytes(4, 'big') + bytes([rep])).digest()
                    * ((size + 31) // 32))[:size]
            t = time.monotonic()
            r = dict(kind='udp', size=size, rep=rep + 1, success=False)
            try:
                s.send(body)
                while True:
                    remaining = 2 - (time.monotonic() - t)
                    if remaining <= 0:
                        raise TimeoutError('No matching response within 2s')
                    s.settimeout(remaining)
                    reply = s.recv(65535)
                    if reply != body:
                        # Sequential sends, unique bodies; do not accept stale bytes.
                        r['unexpected_bodies'] = r.get('unexpected_bodies', 0) + 1
                        continue
                    r.update(success=True, rtt_ms=(time.monotonic() - t) * 1000,
                             sha256=hashlib.sha256(reply).hexdigest())
                    break
            except OSError as e:
                r.update(error=type(e).__name__ + ': ' + str(e))
            rows.append(r)
            time.sleep(.02)

for rep in range(3):
    body = hashlib.sha256(nonce + bytes([rep])).digest() * 2048
    t = time.monotonic()
    r = dict(kind='tcp', size=len(body), rep=rep + 1, success=False)
    try:
        with socket.create_connection((host, tcp_port), timeout=3) as c:
            c.settimeout(3)
            c.sendall(body)
            reply = bytearray()
            while len(reply) < len(body):
                b = c.recv(len(body) - len(reply))
                if not b:
                    raise OSError('Unexpected EOF')
                reply.extend(b)
            assert reply == body, 'TCP content mismatch'
            r.update(success=True, rtt_ms=(time.monotonic() - t) * 1000,
                     sha256=hashlib.sha256(reply).hexdigest())
    except (OSError, AssertionError) as e:
        r.update(error=type(e).__name__ + ': ' + str(e))
    rows.append(r)

print(json.dumps(dict(client_cpu=sorted(os.sched_getaffinity(0)), sizes=sizes,
                     timeout_udp_seconds=2, rows=rows,
                     success=sum(r['success'] for r in rows), count=len(rows))))
