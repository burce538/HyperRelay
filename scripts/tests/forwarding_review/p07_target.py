"""Exact echo endpoints on the existing target VM, with per-port observations."""
import asyncio
import gzip
import json
import pathlib
import signal
import socket
import struct
import sys
import time

cfg_path = pathlib.Path(sys.argv[1])
cfg = json.loads(cfg_path.read_text())
folder = cfg_path.parent
nonce = bytes.fromhex(cfg['nonce'])
header = struct.Struct('!16sHIQ')
stats = {}
udp_sockets = {}
started = time.monotonic()
log = gzip.open(folder / 'target-intervals.jsonl.gz', 'wt', compresslevel=1)


def count(port, payload, kind):
    if len(payload) < header.size or payload[:16] != nonce:
        key = str(port) + ':warmup'
    else:
        _, fid, _, _ = header.unpack_from(payload)
        index = fid // cfg['udp_sources_per_protocol'] if kind == 'udp' else (fid - cfg['udp_total_sources']) // cfg['tcp_streams_per_protocol']
        key = str(port) + ':' + (cfg['protocols'][index]['name'] if 0 <= index < len(cfg['protocols']) else 'unknown')
    r = stats.setdefault(key, dict(kind=kind, packets=0, bytes=0, first_monotonic=None, last_monotonic=None))
    now = time.monotonic()
    r['packets'] += 1
    r['bytes'] += len(payload)
    r['first_monotonic'] = r['first_monotonic'] or now
    r['last_monotonic'] = now


class Echo(asyncio.DatagramProtocol):
    def __init__(self, port):
        self.port = port

    def connection_made(self, transport):
        self.transport = transport

    def datagram_received(self, data, addr):
        count(self.port, data, 'udp')
        self.transport.sendto(data, addr)


async def echo_tcp(reader, writer):
    port = writer.get_extra_info('sockname')[1]
    try:
        while True:
            packet = await asyncio.wait_for(reader.readexactly(cfg['tcp_size']), 5)
            count(port, packet, 'tcp')
            writer.write(packet)
            await asyncio.wait_for(writer.drain(), 3)
    except (OSError, asyncio.TimeoutError, asyncio.IncompleteReadError):
        pass
    finally:
        writer.close()
        try:
            await asyncio.wait_for(writer.wait_closed(), 1)
        except (OSError, asyncio.TimeoutError):
            writer.transport.abort()


async def main():
    loop = asyncio.get_running_loop()
    stop = asyncio.Event()
    loop.add_signal_handler(signal.SIGTERM, stop.set)
    loop.add_signal_handler(signal.SIGINT, stop.set)
    endpoints, servers = [], []
    for port in [53531, 53534, 53537]:
        transport, _ = await loop.create_datagram_endpoint(lambda port=port: Echo(port), local_addr=('0.0.0.0', port))
        sock = transport.get_extra_info('socket')
        requested = int(cfg['target_udp_receive_buffer_bytes'])
        assert requested == 4 * 1024 * 1024
        sock.setsockopt(socket.SOL_SOCKET, socket.SO_RCVBUF, requested)
        actual = sock.getsockopt(socket.SOL_SOCKET, socket.SO_RCVBUF)
        assert actual >= requested
        udp_sockets[str(port)] = dict(requested_receive_bytes=requested,
                                      actual_receive_bytes=actual)
        endpoints.append(transport)
    for port in [53533, 53535, 53536]:
        servers.append(await asyncio.start_server(echo_tcp, '0.0.0.0', port))
    try:
        while not stop.is_set() and time.monotonic() - started < cfg['duration_seconds'] + 300:
            value = dict(monotonic=time.monotonic(), time_ms=int(time.time() * 1000),
                         udp_sockets=udp_sockets, stats=stats)
            p = folder / 'target-progress.tmp'
            p.write_text(json.dumps(value))
            p.replace(folder / 'target-progress.json')
            log.write(json.dumps(value) + '\n')
            log.flush()
            try:
                await asyncio.wait_for(stop.wait(), 1)
            except asyncio.TimeoutError:
                pass
    finally:
        for t in endpoints:
            t.close()
        for s in servers:
            s.close()
            await s.wait_closed()
        log.close()

asyncio.run(main())
