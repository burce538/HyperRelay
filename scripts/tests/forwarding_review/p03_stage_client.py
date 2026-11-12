"""Low-rate UDP/TCP latency probes alongside a bounded, unpaced TCP iperf flow."""
import asyncio
import hashlib
import json
import os
import struct
import sys
import time

host, udp_port, bulk_port, tcp_port, mode = sys.argv[1], *map(int, sys.argv[2:5]), sys.argv[5]
assert mode in ('measure', 'recovery')
nonce = int.from_bytes(os.urandom(8), 'big')
sent, seen, observations = {}, set(), []
duplicates = corrupt = foreign = out_of_order = 0
highest = -1
tcp_results = []
idle, load, drain = (8, 23, 12) if mode == 'measure' else (5, 0, 0)
start = 0


def phase(at):
    if mode == 'recovery':
        return 'recovery'
    if at < 2:
        return 'idle_warm'
    if at < idle:
        return 'idle'
    if at < idle + 3:
        return 'load_warm'
    if at < idle + load:
        return 'load'
    return 'drain'


def packet(seq, size):
    return struct.pack('!4sQII', b'P02W', nonce, seq, size) + bytes([seq % 251]) * (size - 20)


def quantiles(values):
    v = sorted(values)
    return dict(samples=len(v), **({f'p{p}': v[int((len(v) - 1) * p / 100)] for p in [50, 95, 99]} if v else {}))


class Echo(asyncio.DatagramProtocol):
    def connection_made(self, transport):
        self.transport = transport

    def datagram_received(self, data, addr):
        global corrupt, duplicates, foreign, out_of_order, highest
        if len(data) < 20:
            corrupt += 1
            return
        magic, their_nonce, seq, size = struct.unpack('!4sQII', data[:20])
        if their_nonce != nonce:
            foreign += 1
            return
        if magic != b'P02W' or seq not in sent or size != sent[seq][1] or data != packet(seq, size):
            corrupt += 1
        elif seq in seen:
            duplicates += 1
        else:
            seen.add(seq)
            if seq < highest:
                out_of_order += 1
            highest = max(highest, seq)
            at, _, group = sent[seq]
            observations.append(dict(seq=seq, phase=group, size=size,
                                     rtt_ms=(time.monotonic() - at) * 1000,
                                     received_seconds=time.monotonic() - start))


async def udp_probe(transport):
    seq = 0
    until = start + idle + load
    while time.monotonic() < until:
        now = time.monotonic()
        sent[seq] = (now, 64, phase(now - start))
        transport.sendto(packet(seq, 64))
        seq += 1
        await asyncio.sleep(.01)


async def one_tcp(seq):
    at = time.monotonic()
    group = phase(at - start)
    writer = None
    result = dict(seq=seq, phase=group, started_seconds=at - start)
    try:
        async def request():
            nonlocal writer
            reader, writer = await asyncio.open_connection(host, tcp_port)
            connected = time.monotonic()
            local_port = writer.get_extra_info('sockname')[1]
            result['connection_key'] = hashlib.sha256(('P03-4:%d' % local_port).encode()).hexdigest()[:16]
            body = hashlib.sha256(f'{nonce}:{seq}'.encode()).digest() * 2
            writer.write(body)
            await writer.drain()
            response = await reader.readexactly(len(body))
            if response != body:
                raise ValueError('TCP payload mismatch')
            return dict(passed=True, connect_ms=(connected - at) * 1000,
                        first_response_ms=(time.monotonic() - at) * 1000)
        result.update(await asyncio.wait_for(request(), 3))
    except asyncio.TimeoutError:
        result.update(passed=False, error='timeout')
    except (OSError, asyncio.IncompleteReadError, ValueError) as e:
        result.update(passed=False, error=type(e).__name__)
    finally:
        result['completed_seconds'] = time.monotonic() - start
        if writer:
            writer.close()
            try:
                await asyncio.wait_for(writer.wait_closed(), .3)
            except (OSError, asyncio.TimeoutError):
                pass
        tcp_results.append(result)


async def tcp_probe():
    tasks, seq = set(), 0
    while time.monotonic() < start + idle + load:
        tasks = {t for t in tasks if not t.done()}
        if len(tasks) < 6:
            tasks.add(asyncio.create_task(one_tcp(seq)))
            seq += 1
        await asyncio.sleep(.5)
    if tasks:
        await asyncio.gather(*tasks)


async def bulk():
    if mode != 'measure':
        return None
    await asyncio.sleep(idle)
    proc = await asyncio.create_subprocess_exec('iperf3', '-c', host, '-p', str(bulk_port),
                                              '-t', '20', '-O', '3', '-P', '1', '-A', '1',
                                              '-J', '--get-server-output',
                                              stdout=asyncio.subprocess.PIPE, stderr=asyncio.subprocess.PIPE)
    try:
        out, err = await asyncio.wait_for(proc.communicate(), 30)
    except asyncio.TimeoutError:
        proc.kill()
        out, err = await proc.communicate()
    try:
        parsed = json.loads(out)
    except (json.JSONDecodeError, UnicodeDecodeError):
        parsed = None
    return dict(code=proc.returncode, json=parsed, stderr=err.decode(errors='replace'),
                error='output incomplete' if parsed is None else parsed.get('error'))


async def main():
    global start
    loop = asyncio.get_running_loop()
    transport, _ = await loop.create_datagram_endpoint(Echo, remote_addr=(host, udp_port))
    start = time.monotonic()
    try:
        jobs = [asyncio.create_task(udp_probe(transport)), asyncio.create_task(tcp_probe()), asyncio.create_task(bulk())]
        await asyncio.sleep(idle + load + drain)
        _, _, bulk_result = await asyncio.gather(*jobs)
    finally:
        transport.close()
    groups = ['idle', 'load'] if mode == 'measure' else ['recovery']
    summary = {}
    for g in groups:
        n = sum(x[2] == g for x in sent.values())
        got = [x for x in observations if x['phase'] == g]
        t = [x for x in tcp_results if x['phase'] == g]
        summary[g] = dict(udp_sent=n, udp_received=len(got), udp_not_echoed=n-len(got),
                          udp_rtt_ms=quantiles([x['rtt_ms'] for x in got]),
                          tcp_requests=len(t), tcp_successes=sum(x['passed'] for x in t),
                          tcp_response_ms=quantiles([x['first_response_ms'] for x in t if x['passed']]))
    result = dict(mode=mode, client_cpu=1, probe_bytes=64, probe_target_pps=100,
                  timing=dict(idle_seconds=idle, iperf_total_seconds=load, iperf_omit_seconds=3,
                              iperf_steady_seconds=20, receive_drain_seconds=drain),
                  elapsed_seconds=time.monotonic()-start, summary=summary, bulk=bulk_result,
                  corrupt=corrupt, duplicates=duplicates, foreign_late=foreign, out_of_order=out_of_order,
                  udp_received=observations, tcp_results=tcp_results)
    print(json.dumps(result))
    if corrupt or any(x.get('error') == 'ValueError' for x in tcp_results):
        return 1
    if mode == 'recovery' and (not observations or not any(x['passed'] for x in tcp_results)):
        return 2
    return 0


raise SystemExit(asyncio.run(main()))
