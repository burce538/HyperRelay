"""Bounded EOF-triggered response fixture on existing VM3."""
import hashlib
import socket
import threading
import time


def serve(conn):
    try:
        conn.settimeout(8)
        data = bytearray()
        while True:
            part = conn.recv(65536)
            if not part:
                break
            data.extend(part)
            if len(data) > 1048576:
                return
        conn.sendall(b"sha256:" + hashlib.sha256(data).digest() + bytes(data)[::-1] + b"z" * 262144)
    except OSError:
        pass
    finally:
        conn.close()


with socket.socket() as listener:
    listener.setsockopt(socket.SOL_SOCKET, socket.SO_REUSEADDR, 1)
    listener.bind(("0.0.0.0", 53532))
    listener.listen()
    listener.settimeout(1)
    end = time.monotonic() + 180
    while time.monotonic() < end:
        try:
            conn, _ = listener.accept()
        except socket.timeout:
            continue
        threading.Thread(target=serve, args=(conn,), daemon=True).start()
