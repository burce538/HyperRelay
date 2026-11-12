"""Fixed 100Mbps mixed-size echo cohort; separate from one-way iperf results."""
import json
import select
import socket
import struct
import sys
import time

host, port = sys.argv[1], int(sys.argv[2])
sizes, bitrate, omit, duration = [64, 1200, 1400, 60000], 100000000, 3, 30
sent_at, seen = {}, set()
latencies = {size: [] for size in sizes}
sent = sent_bytes = duplicates = corrupt = out_of_order = 0
steady_sent = steady_sent_bytes = steady_received = steady_received_bytes = 0
max_seen = -1


def payload(seq, size):
    return struct.pack('!II', seq, size) + bytes([seq % 251]) * (size - 8)


with socket.socket(socket.AF_INET, socket.SOCK_DGRAM) as conn:
    conn.connect((host, port))
    conn.setsockopt(socket.SOL_SOCKET, socket.SO_RCVBUF, 4 * 1024 * 1024)
    conn.setblocking(False)
    start = time.monotonic()
    next_send, end_send = start, start + omit + duration
    while time.monotonic() < end_send + 2:
        now = time.monotonic()
        for _ in range(64):
            if next_send > now or now >= end_send:
                break
            size = sizes[sent % len(sizes)]
            try:
                written = conn.send(payload(sent, size))
            except BlockingIOError:
                break
            assert written == size
            at = time.monotonic()
            steady = at >= start + omit
            sent_at[sent] = (at, size, steady)
            if steady:
                steady_sent += 1
                steady_sent_bytes += size
            sent += 1
            sent_bytes += size
            next_send += size * 8 / bitrate
        for _ in range(256):
            try:
                data = conn.recv(65535)
            except BlockingIOError:
                break
            seq, size = struct.unpack('!II', data[:8]) if len(data) >= 8 else (-1, -1)
            if seq not in sent_at or size not in sizes or data != payload(seq, size):
                corrupt += 1
            elif seq in seen:
                duplicates += 1
            else:
                seen.add(seq)
                if seq < max_seen:
                    out_of_order += 1
                max_seen = max(max_seen, seq)
                at, expected_size, steady = sent_at[seq]
                if steady:
                    steady_received += 1
                    steady_received_bytes += expected_size
                    # A stride coprime with the size cycle avoids size aliasing.
                    if seq % 61 == 0:
                        latencies[size].append((time.monotonic() - at) * 1000)
        if now >= end_send and len(seen) == sent:
            break
        wait = max(0, next_send - time.monotonic()) if now < end_send else .002
        select.select([conn], [], [], min(wait, .002))


def quantiles(values):
    values.sort()
    if not values:
        return dict(samples=0)
    q = lambda p: values[int((len(values) - 1) * p)]
    return dict(samples=len(values), p50=q(.50), p95=q(.95), p99=q(.99))


result = dict(profile='mixed-size duplex echo', sizes=sizes, target_outbound_bps=bitrate,
              omit_seconds=omit, steady_seconds=duration, receive_drain_seconds=2,
              sent=sent, sent_bytes=sent_bytes, received=len(seen), duplicates=duplicates,
              corrupt=corrupt, out_of_order=out_of_order, steady_sent=steady_sent,
              steady_received=steady_received, steady_sender_mbps=steady_sent_bytes * 8 / duration / 1e6,
              steady_receiver_mbps=steady_received_bytes * 8 / duration / 1e6,
              rtt_ms_by_size={size: quantiles(values) for size, values in latencies.items()},
              rate_basis='payloads sent in [3,33) seconds and echoed by 35 seconds; not one-way iperf')
print(json.dumps(result))
sys.exit(0 if corrupt == 0 else 1)
