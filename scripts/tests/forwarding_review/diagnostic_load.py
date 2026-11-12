"""Fixed offered load for O01 overhead comparison; not a peak throughput test."""
import json
import select
import socket
import struct
import sys
import time

host, port = sys.argv[1], int(sys.argv[2])
rate, duration = 5000, 8
total, size = rate * duration, 1200
sent_at, seen, rtts = {}, set(), []
sent = duplicates = corrupt = 0


def payload(i):
    return struct.pack('!I', i) + bytes([i % 251]) * (size - 4)


with socket.socket(socket.AF_INET, socket.SOCK_DGRAM) as conn:
    conn.connect((host, port))
    conn.setsockopt(socket.SOL_SOCKET, socket.SO_RCVBUF, 4 * 1024 * 1024)
    conn.setblocking(False)
    start = time.monotonic()
    while time.monotonic() < start + duration + 1:
        now = time.monotonic()
        available = min(total, int((now - start) * rate) + 1)
        for _ in range(min(64, available - sent)):
            try:
                conn.send(payload(sent))
            except BlockingIOError:
                break
            sent_at[sent] = time.monotonic()
            sent += 1
        for _ in range(256):
            try:
                data = conn.recv(65535)
            except BlockingIOError:
                break
            i = struct.unpack('!I', data[:4])[0] if len(data) >= 4 else -1
            if i not in sent_at or data != payload(i):
                corrupt += 1
            elif i in seen:
                duplicates += 1
            else:
                seen.add(i)
                rtts.append((time.monotonic() - sent_at[i]) * 1000)
        if sent == total and len(seen) == sent:
            break
        wait = max(0, start + sent / rate - time.monotonic()) if sent < total else .002
        select.select([conn], [], [], min(wait, .002))
    elapsed = time.monotonic() - start

rtts.sort()
quantile = lambda p: rtts[min(len(rtts) - 1, int((len(rtts) - 1) * p))] if rtts else None
result = dict(offered_pps=rate, duration_seconds=duration, payload_bytes=size,
              sent=sent, received=len(seen), duplicates=duplicates, corrupt=corrupt,
              elapsed_seconds=elapsed, received_mbps=len(seen) * size * 8 / elapsed / 1e6,
              rtt_ms=dict(p50=quantile(.50), p95=quantile(.95), p99=quantile(.99)))
print(json.dumps(result))
sys.exit(0 if sent == total and corrupt == 0 else 1)
