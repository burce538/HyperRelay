"""Temporary echo services on existing VM2/VM3, bounded by the caller's unit."""
import selectors
import socket
import sys
import threading
import time

mode, lifetime = sys.argv[1], int(sys.argv[2])
assert mode in ('target', 'canary') and 1 <= lifetime <= 7200
end = time.monotonic() + lifetime
sel = selectors.DefaultSelector()
udp = socket.socket(socket.AF_INET, socket.SOCK_DGRAM)
udp.bind(('0.0.0.0', 53531 if mode == 'target' else 29191))
udp.setblocking(False)
sel.register(udp, selectors.EVENT_READ, 'udp')


def echo(c):
    try:
        c.settimeout(3)
        while time.monotonic() < end:
            b = c.recv(65536)
            if not b:
                return
            c.sendall(b)
    except OSError:
        pass
    finally:
        c.close()


if mode == 'target':
    tcp = socket.socket()
    tcp.setsockopt(socket.SOL_SOCKET, socket.SO_REUSEADDR, 1)
    tcp.bind(('0.0.0.0', 53533))
    tcp.listen(128)
    tcp.setblocking(False)
    sel.register(tcp, selectors.EVENT_READ, 'tcp')
while time.monotonic() < end:
    for key, _ in sel.select(.5):
        if key.data == 'udp':
            for _ in range(256):
                try:
                    b, addr = key.fileobj.recvfrom(65535)
                    key.fileobj.sendto(b, addr)
                except BlockingIOError:
                    break
                except OSError:
                    break
        else:
            c, _ = key.fileobj.accept()
            threading.Thread(target=echo, args=(c,), daemon=True).start()
for key in sel.get_map().values():
    key.fileobj.close()
