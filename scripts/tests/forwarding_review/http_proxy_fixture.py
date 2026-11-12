import base64
import json
import select
import socket
import socketserver
import sys
import threading

with open(sys.argv[1]) as source:
    config = json.load(source)
lock = threading.Lock()

class Handler(socketserver.BaseRequestHandler):
    def handle(self):
        self.request.settimeout(8)
        data = b''
        try:
            while b'\r\n\r\n' not in data and len(data) < 16384:
                chunk = self.request.recv(4096)
                if not chunk:
                    return
                data += chunk
            header, extra = data.split(b'\r\n\r\n', 1)
            lines = header.decode('latin1').split('\r\n')
            method, target, _ = lines[0].split(' ')
            headers = dict(line.split(':', 1) for line in lines[1:])
            auth = next((v.strip() for k, v in headers.items() if k.lower() == 'proxy-authorization'), '')
            expected = 'Basic ' + base64.b64encode(config['credentials'].encode()).decode()
            allowed = method == 'CONNECT' and auth == expected and target in config['targets']
            with lock, open(config['events'], 'a') as events:
                events.write(json.dumps({'peer': self.client_address[0], 'target': target, 'allowed': allowed}) + '\n')
            if not allowed:
                self.request.sendall(b'HTTP/1.1 407 Proxy Authentication Required\r\nContent-Length: 0\r\n\r\n')
                return
            host, port = target.rsplit(':', 1)
            with socket.create_connection((host.strip('[]'), int(port)), timeout=5) as upstream:
                self.request.sendall(b'HTTP/1.1 200 Connection Established\r\n\r\n')
                if extra:
                    upstream.sendall(extra)
                streams = [self.request, upstream]
                while streams:
                    ready, _, _ = select.select(streams, [], [], 10)
                    if not ready:
                        return
                    for source in ready:
                        destination = upstream if source is self.request else self.request
                        chunk = source.recv(65536)
                        if chunk:
                            destination.sendall(chunk)
                        else:
                            streams.remove(source)
                            destination.shutdown(socket.SHUT_WR)
        except (OSError, ValueError):
            return

class Server(socketserver.ThreadingTCPServer):
    allow_reuse_address = True
    daemon_threads = True

with Server(('0.0.0.0', 53540), Handler) as server:
    server.serve_forever()
