"""Fixed-rate four-source UDP echo workload for the Linux lab."""

import json
import selectors
import socket
import struct
import sys
import time


def server(host, port):
    with socket.socket(socket.AF_INET, socket.SOCK_DGRAM) as sock:
        sock.setsockopt(socket.SOL_SOCKET, socket.SO_RCVBUF, 4 * 1024 * 1024)
        sock.bind((host, port))
        print("ready", flush=True)
        while True:
            payload, peer = sock.recvfrom(65535)
            sock.sendto(payload, peer)


def client(host, port, start, duration, pps, size):
    with selectors.SelectSelector() as selector:
        sockets = []
        for index in range(4):
            sock = socket.socket(socket.AF_INET, socket.SOCK_DGRAM)
            sock.connect((host, port))
            # Establish each association and give PMTU discovery time before measurement.
            sock.settimeout(2)
            sock.send(b"warmup")
            if sock.recv(64) != b"warmup":
                raise RuntimeError("warmup echo mismatch")
            sock.setblocking(False)
            selector.register(sock, selectors.EVENT_READ, index)
            sockets.append(sock)
        try:
            return run_load(selector, sockets, start, duration, pps, size)
        finally:
            for sock in sockets:
                sock.close()


def run_load(selector, sockets, start, duration, pps, size):
    planned = duration * pps
    trailer = bytes([size % 251]) * (size - 16)
    received = bytearray(planned)
    latency = []
    sent = 0
    attempts = 0
    failed = 0
    invalid = 0
    duplicates = 0
    first = time.monotonic_ns() + int((start - time.time()) * 1e9)
    end = first + duration * 1_000_000_000
    grace = end + 350_000_000
    now = time.monotonic_ns()
    interval = 1_000_000_000 / pps
    while now < grace:
        # Bound burst size when a scheduler wakeup is late.
        for _ in range(8):
            if attempts >= planned or now >= end or first + attempts * interval > now:
                break
            index = attempts % len(sockets)
            payload = struct.pack("!QQ", attempts, now) + trailer
            try:
                if sockets[index].send(payload) != size:
                    raise RuntimeError("short UDP send")
                sent += 1
            except BlockingIOError:
                failed += 1
            attempts += 1
            now = time.monotonic_ns()
        next_send = first + attempts * interval if attempts < planned and now < end else grace
        for key, _ in selector.select(max(0, min(next_send - now, 1_000_000) / 1e9)):
            for _ in range(32):
                try:
                    packet = key.fileobj.recv(65535)
                except BlockingIOError:
                    break
                arrive = time.monotonic_ns()
                if len(packet) != size or packet[16:] != trailer:
                    invalid += 1
                    continue
                sequence, stamp = struct.unpack_from("!QQ", packet)
                if sequence >= planned or sequence % len(sockets) != key.data or not first <= stamp <= arrive:
                    invalid += 1
                elif received[sequence]:
                    duplicates += 1
                else:
                    received[sequence] = 1
                    latency.append((arrive - stamp) / 1e6)
        now = time.monotonic_ns()
    latency.sort()
    count = len(latency)
    return {
        "planned": planned,
        "sent": sent,
        "received": count,
        "sendBlocked": failed,
        "invalid": invalid,
        "duplicates": duplicates,
        "p99Ms": latency[min(count - 1, int(count * 0.99))] if count else None,
    }


if __name__ == "__main__":
    role, host, port, *args = sys.argv[1:]
    if role == "server":
        server(host, int(port))
    else:
        start, duration, pps, size = args
        print(json.dumps(client(host, int(port), float(start), int(duration), int(pps), int(size))))
