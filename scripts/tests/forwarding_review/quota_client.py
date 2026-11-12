import json
import socket
import time

started = time.monotonic()
streams = []
try:
    for port in (19181, 19183):
        stream = socket.create_connection(('192.168.0.235', port), timeout=5)
        stream.settimeout(5)
        stream.sendall(b'q')
        assert stream.recv(1) == b'q'
        streams.append(stream)
    udp = socket.socket(socket.AF_INET, socket.SOCK_DGRAM)
    udp.settimeout(5)
    udp.connect(('192.168.0.235', 19182))
    udp.send(b'q')
    assert udp.recv(64) == b'q'
    streams[0].sendall(b'x' * 6000)
    received = b''
    while len(received) < 6000:
        part = streams[0].recv(6000 - len(received))
        assert part
        received += part
    assert received == b'x' * 6000
    closed = set()
    deadline = time.monotonic() + 25
    while len(closed) < len(streams) and time.monotonic() < deadline:
        for index, stream in enumerate(streams):
            if index in closed:
                continue
            stream.settimeout(0.1)
            try:
                if stream.recv(64) == b'':
                    closed.add(index)
            except socket.timeout:
                pass
            except OSError:
                closed.add(index)
    udp.settimeout(0.5)
    udp.send(b'after-quota')
    udp_blocked = False
    try:
        udp.recv(64)
    except OSError:
        udp_blocked = True
    result = {'passed': len(closed) == 2 and udp_blocked, 'closed_tcp_streams': len(closed), 'udp_blocked': udp_blocked, 'elapsed': round(time.monotonic() - started, 3)}
    print(json.dumps(result))
    if not result['passed']:
        raise SystemExit(1)
finally:
    for stream in streams:
        stream.close()
