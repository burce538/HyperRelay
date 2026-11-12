import json
import socket

sock = socket.socket(socket.AF_INET, socket.SOCK_DGRAM)
sock.bind(("0.0.0.0", 53534))
while True:
    payload, addr = sock.recvfrom(65535)
    sock.sendto(json.dumps({"source": addr[0], "echo": payload.decode()}).encode(), addr)
