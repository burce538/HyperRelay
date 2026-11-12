import socketserver
import threading

class TCP(socketserver.BaseRequestHandler):
    def handle(self):
        self.request.settimeout(10)
        try:
            if self.server.server_address[1] == 53542:
                self.request.sendall(b'd' * 131071)
            while True:
                data = self.request.recv(65536)
                if not data:
                    return
                if self.server.server_address[1] == 53533:
                    self.request.sendall(data)
        except OSError:
            return

class UDP(socketserver.BaseRequestHandler):
    def handle(self):
        data, sock = self.request
        port = self.server.server_address[1]
        if port == 53531:
            sock.sendto(data, self.client_address)
        elif port == 53544:
            sock.sendto(b'r' * 13007, self.client_address)

class TCPServer(socketserver.ThreadingTCPServer):
    allow_reuse_address = True
    daemon_threads = True

class UDPServer(socketserver.ThreadingUDPServer):
    # UDPServer otherwise truncates recvfrom at its 8192-byte default.
    max_packet_size = 65535
    daemon_threads = True

servers = [TCPServer(('0.0.0.0', p), TCP) for p in [53533, 53541, 53542]]
servers += [UDPServer(('0.0.0.0', p), UDP) for p in [53531, 53543, 53544]]
for server in servers:
    threading.Thread(target=server.serve_forever, daemon=True).start()
threading.Event().wait()
