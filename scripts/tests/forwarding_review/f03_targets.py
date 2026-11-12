import socketserver
import threading

class TCP(socketserver.BaseRequestHandler):
    def handle(self):
        self.request.settimeout(10)
        data = b''
        try:
            while True:
                chunk = self.request.recv(65536)
                if not chunk:
                    break
                data += chunk
            label = b'A' if self.server.server_address[1] == 53533 else b'B'
            self.request.sendall(label + data)
        except OSError:
            return

class UDP(socketserver.BaseRequestHandler):
    def handle(self):
        data, sock = self.request
        label = b'A' if self.server.server_address[1] == 53531 else b'B'
        sock.sendto(label + data, self.client_address)

class TCPServer(socketserver.ThreadingTCPServer):
    allow_reuse_address = True
    daemon_threads = True

servers = [TCPServer(('0.0.0.0', port), TCP) for port in (53533, 53535)]
servers += [socketserver.ThreadingUDPServer(('0.0.0.0', port), UDP) for port in (53531, 53536)]
for server in servers:
    threading.Thread(target=server.serve_forever, daemon=True).start()
threading.Event().wait()
