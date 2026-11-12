import json
import socketserver
import threading

lock = threading.Lock()
def record(kind, peer):
    with lock, open('/opt/nyanpass/review-tests/S02/target-events.jsonl', 'a') as events:
        events.write(json.dumps({'protocol': kind, 'peer': peer}) + '\n')

class TCP(socketserver.BaseRequestHandler):
    def handle(self):
        record('tcp', self.client_address[0])
        self.request.settimeout(30)
        try:
            while True:
                data = self.request.recv(65536)
                if not data:
                    return
                self.request.sendall(data)
        except OSError:
            return

class UDP(socketserver.BaseRequestHandler):
    def handle(self):
        record('udp', self.client_address[0])
        data, sock = self.request
        sock.sendto(data, self.client_address)

class Server(socketserver.ThreadingTCPServer):
    allow_reuse_address = True
    daemon_threads = True

with Server(('0.0.0.0', 53533), TCP) as tcp, socketserver.ThreadingUDPServer(('0.0.0.0', 53531), UDP) as udp:
    threading.Thread(target=udp.serve_forever, daemon=True).start()
    tcp.serve_forever()
