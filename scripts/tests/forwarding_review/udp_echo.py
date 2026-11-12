"""Temporary payload fixture on the existing VM3, with a bounded lifetime."""
import selectors
import socket
import time
import sys

udp = socket.socket(socket.AF_INET, socket.SOCK_DGRAM)
udp.bind(("0.0.0.0", 53531))
udp.setblocking(False)
selector = selectors.DefaultSelector()
selector.register(udp, selectors.EVENT_READ)
lifetime = int(sys.argv[1]) if len(sys.argv) > 1 else 180
if not 1 <= lifetime <= 7200:
    raise ValueError('fixture lifetime must be 1..7200 seconds')
end = time.monotonic() + lifetime
while time.monotonic() < end:
    for key, _ in selector.select(1):
        data, address = key.fileobj.recvfrom(65535)
        key.fileobj.sendto(data, address)
udp.close()
