"""Bounded producer for P02-A. No API credentials; receiver cohorts stay paired."""
import json
import select
import socket
import struct
import sys
import time

host, port, mode = sys.argv[1], int(sys.argv[2]), sys.argv[3]
assert mode in ('burst', 'sustained', 'sessions')
count, duration, drain, pps = ((1, 1, 5, 2000) if mode == 'burst' else
                              (4, 30, 10, 2000) if mode == 'sustained' else
                              (1100, 11, 5, 100))
size = 1200
conns, sent_at, seen, rtts = [], {}, set(), []
sent = received = corrupt = duplicate = errors = 0
timeline = []


def payload(seq):
    return struct.pack('!Q', seq) + bytes([seq % 251]) * (size - 8)


start = time.monotonic()
try:
    for _ in range(count):
        c = socket.socket(socket.AF_INET, socket.SOCK_DGRAM)
        c.connect((host, port))
        c.setblocking(False)
        conns.append(c)
    # Exclude socket construction from offered-load time, retain it separately.
    constructed = time.monotonic()
    next_send, end = constructed, constructed + duration
    snapshot = constructed
    while time.monotonic() < end + drain:
        now = time.monotonic()
        for _ in range(32):
            if now < next_send or now >= end or (mode == 'sessions' and sent >= count):
                break
            seq = sent
            c = conns[seq if mode == 'sessions' else seq % count]
            try:
                assert c.send(payload(seq)) == size
            except (BlockingIOError, ConnectionRefusedError):
                errors += 1
                next_send = now + 1 / pps
                break
            sent_at[seq] = time.monotonic()
            sent += 1
            next_send += 1 / pps
        # select() has FD_SETSIZE limitations; poll handles 1100 source sockets.
        import select as select_module
        if mode == 'sessions':
            if 'poller' not in locals():
                poller = select_module.poll()
                mapping = {c.fileno(): c for c in conns}
                for fd in mapping:
                    poller.register(fd, select_module.POLLIN | select_module.POLLERR)
            ready = [mapping[fd] for fd, _ in poller.poll(0)]
        else:
            ready = select.select(conns, [], [], 0)[0]
        for c in ready:
            for _ in range(128):
                try:
                    data = c.recv(65535)
                except BlockingIOError:
                    break
                except ConnectionRefusedError:
                    errors += 1
                    break
                seq = struct.unpack('!Q', data[:8])[0] if len(data) >= 8 else -1
                if seq not in sent_at or data != payload(seq):
                    corrupt += 1
                elif seq in seen:
                    duplicate += 1
                else:
                    seen.add(seq)
                    received += 1
                    rtts.append((time.monotonic() - sent_at[seq]) * 1000)
        if now >= snapshot:
            timeline.append(dict(seconds=now - constructed, sent=sent, received=received))
            snapshot += 1
        time.sleep(.0005)
    elapsed = time.monotonic() - constructed
finally:
    for c in conns:
        c.close()

rtts.sort()
q = lambda p: rtts[int((len(rtts) - 1) * p)] if rtts else None
print(json.dumps(dict(mode=mode, source_sockets=count, source_cpu=1,
                      payload_bytes=size, target_pps=pps, send_seconds=duration,
                      drain_seconds=drain, elapsed_seconds=elapsed,
                      construction_seconds=constructed - start,
                      sent=sent, received=received, not_echoed=sent - received,
                      actual_sender_mbps=sent * size * 8 / duration / 1e6,
                      corrupt=corrupt, duplicate=duplicate, socket_errors=errors,
                      rtt_ms=dict(samples=len(rtts), p50=q(.5), p95=q(.95), p99=q(.99)),
                      timeline=timeline)))
sys.exit(0 if not corrupt and sent else 1)
