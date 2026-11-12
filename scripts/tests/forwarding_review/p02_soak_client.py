"""Bounded continuous traffic on VM4. All latency clocks originate on VM4."""
import asyncio
import gzip
import hashlib
import json
import math
import os
import pathlib
import signal
import socket
import struct
import sys
import time

config_path = pathlib.Path(sys.argv[1])
cfg = json.loads(config_path.read_text())
folder = config_path.parent
duration = int(cfg['duration_seconds'])
assert 60 <= duration <= 4000
nonce = bytes.fromhex(cfg['nonce'])
header = struct.Struct('!16sHIQ')
record = struct.Struct('<BBHIQQI')
assert len(nonce) == 16 and record.size == 28
names = [p['name'] for p in cfg['protocols']]
start_ns = time.monotonic_ns()
start_wall = time.time()
end_ns = start_ns + duration * 1000000000
raw = gzip.open(folder / 'udp-events.bin.gz', 'wb', compresslevel=1)
tcp_log = gzip.open(folder / 'tcp-events.jsonl.gz', 'wt', compresslevel=1)
interval_log = gzip.open(folder / 'intervals.jsonl.gz', 'wt', compresslevel=1)
udp = {n: dict(sent=0, received=0, on_time=0, late=0, send_errors=0, recv_errors=0,
               duplicate=0, out_of_order=0, corrupt=0, foreign=0, bytes_sent=0,
               bytes_received=0, rtt_sum_ms=0, rtt_max_ms=0) for n in names}
tcp = {n: dict(attempts=0, success=0, errors=0, corrupt=0, fresh_connections=0,
               bytes_written=0, bytes_received=0) for n in names}
udp_flows, tcp_flows, tasks = [], [], []
clock_discontinuities, examples = [], []
scheduler_stall_max = 0
cancelled = False


def cancel(_signum, _frame):
    global cancelled
    cancelled = True


signal.signal(signal.SIGTERM, cancel)
signal.signal(signal.SIGINT, cancel)


def atomic(name, value):
    p = folder / name
    temp = p.with_suffix(p.suffix + '.tmp')
    temp.write_text(json.dumps(value))
    temp.replace(p)


def body(fid, seq, sent_ns, size):
    h = header.pack(nonce, fid, seq, sent_ns)
    tail = hashlib.sha256(h).digest()
    return h + (tail * math.ceil((size - len(h)) / len(tail)))[:size - len(h)]


def offset(ns):
    return (ns - start_ns) / 1e9


def event(kind, proto, fid, seq, now_ns, sent_ns, detail):
    raw.write(record.pack(kind, proto, fid, seq, now_ns, sent_ns, detail))


def example(value):
    if len(examples) < 20:
        examples.append(value)


def receive(flow):
    s, stat = flow['socket'], udp[flow['name']]
    for _ in range(64):
        try:
            packet = s.recv(65535)
        except BlockingIOError:
            return
        except OSError as e:
            stat['recv_errors'] += 1
            event(4, flow['proto'], flow['id'], 0, time.monotonic_ns(), 0, e.errno or 0)
            return
        now = time.monotonic_ns()
        if len(packet) != cfg['udp_size'] or len(packet) < header.size:
            stat['corrupt'] += 1
            event(5, flow['proto'], flow['id'], 0, now, 0, len(packet))
            example(dict(kind='udp_length', flow=flow['id'], length=len(packet)))
            continue
        tag, fid, seq, sent = header.unpack_from(packet)
        if tag != nonce or fid != flow['id']:
            stat['foreign'] += 1
            continue
        if seq >= flow['seq'] or sent < start_ns or sent > now or packet != body(fid, seq, sent, len(packet)):
            stat['corrupt'] += 1
            example(dict(kind='udp_content', flow=fid, seq=seq, sha256=hashlib.sha256(packet).hexdigest()))
            event(5, flow['proto'], fid, seq, now, sent, len(packet))
            continue
        byte, bit = seq >> 3, 1 << (seq & 7)
        if flow['seen'][byte] & bit:
            stat['duplicate'] += 1
            event(6, flow['proto'], fid, seq, now, sent, len(packet))
            continue
        flow['seen'][byte] |= bit
        if seq < flow['highest']:
            stat['out_of_order'] += 1
        flow['highest'] = max(flow['highest'], seq)
        rtt = (now - sent) / 1e6
        stat['received'] += 1
        stat['bytes_received'] += len(packet)
        stat['on_time' if rtt <= 2000 else 'late'] += 1
        stat['rtt_sum_ms'] += rtt
        stat['rtt_max_ms'] = max(stat['rtt_max_ms'], rtt)
        t = offset(now)
        if flow['last_reply'] is not None:
            flow['max_gap'] = max(flow['max_gap'], t - flow['last_reply'])
        flow['last_reply'] = t
        flow['last_send_reply'] = max(flow['last_send_reply'] or 0, offset(sent))
        flow['received'] += 1
        event(2, flow['proto'], fid, seq, now, sent, len(packet))


async def produce_udp(flow):
    global scheduler_stall_max
    interval = 1 / cfg['udp_pps']
    due = start_ns / 1e9 + flow['id'] * interval / cfg['udp_total_sources']
    while not cancelled:
        now = time.monotonic()
        if now * 1e9 >= end_ns:
            break
        if due > now:
            await asyncio.sleep(due - now)
            continue
        delay = now - due
        scheduler_stall_max = max(scheduler_stall_max, delay)
        if delay >= interval:
            skipped = int(delay / interval)
            flow['schedule_skips'] += skipped
            due += skipped * interval
        seq, sent = flow['seq'], time.monotonic_ns()
        flow['seq'] += 1
        packet = body(flow['id'], seq, sent, cfg['udp_size'])
        try:
            n = flow['socket'].send(packet)
            assert n == len(packet)
            flow['sent'] += 1
            udp[flow['name']]['sent'] += 1
            udp[flow['name']]['bytes_sent'] += n
            event(1, flow['proto'], flow['id'], seq, sent, sent, n)
        except OSError as e:
            udp[flow['name']]['send_errors'] += 1
            event(3, flow['proto'], flow['id'], seq, sent, sent, e.errno or 0)
        due += interval


async def close_writer(writer):
    if writer:
        writer.close()
        try:
            await asyncio.wait_for(writer.wait_closed(), 1)
        except (OSError, asyncio.TimeoutError):
            writer.transport.abort()


async def produce_tcp(flow):
    reader, writer = None, None
    due = start_ns / 1e9 + flow['index'] / cfg['tcp_total_streams']
    stat = tcp[flow['name']]
    try:
        while not cancelled and time.monotonic_ns() < end_ns:
            await asyncio.sleep(max(0, due - time.monotonic()))
            if cancelled or time.monotonic_ns() >= end_ns:
                break
            sent, seq = time.monotonic_ns(), flow['seq']
            flow['seq'] += 1
            stat['attempts'] += 1
            row = dict(proto=flow['name'], flow=flow['id'], seq=seq, start_ns=sent, success=False,
                       bytes_written=0, bytes_received=0, fresh=False)
            async def request():
                nonlocal reader, writer
                if writer is None:
                    reader, writer = await asyncio.open_connection(cfg['host'], flow['port'])
                    row['fresh'] = True
                    stat['fresh_connections'] += 1
                payload = body(flow['id'], seq, sent, cfg['tcp_size'])
                writer.write(payload)
                await writer.drain()
                row['bytes_written'] = len(payload)
                reply = await reader.readexactly(len(payload))
                row['bytes_received'] = len(reply)
                if reply != payload:
                    raise ValueError('TCP content mismatch')
            try:
                await asyncio.wait_for(request(), 3)
                row['success'] = True
                stat['success'] += 1
                flow['success'] += 1
                t = offset(time.monotonic_ns())
                if flow['last_reply'] is not None:
                    flow['max_gap'] = max(flow['max_gap'], t - flow['last_reply'])
                flow['last_reply'] = t
                flow['last_send_reply'] = offset(sent)
            except (OSError, asyncio.TimeoutError, asyncio.IncompleteReadError, ValueError) as e:
                row['error'] = type(e).__name__ + ': ' + str(e)
                stat['errors'] += 1
                if isinstance(e, ValueError):
                    stat['corrupt'] += 1
                if isinstance(e, asyncio.IncompleteReadError):
                    row['bytes_received'] = len(e.partial)
                await close_writer(writer)
                reader, writer = None, None
            row['end_ns'] = time.monotonic_ns()
            stat['bytes_written'] += row['bytes_written']
            stat['bytes_received'] += row['bytes_received']
            tcp_log.write(json.dumps(row) + '\n')
            due += cfg['tcp_interval_seconds']
            if due < time.monotonic():
                flow['schedule_skips'] += max(0, int((time.monotonic() - due) / cfg['tcp_interval_seconds']))
                due = time.monotonic() + .05
    finally:
        await close_writer(writer)


def view(done=False):
    return dict(done=done, cancelled=cancelled, elapsed_seconds=offset(time.monotonic_ns()),
                planned_send_seconds=duration, start_monotonic_ns=start_ns, start_wall_ms=int(start_wall * 1000),
                client_cpu=sorted(os.sched_getaffinity(0)), udp=udp, tcp=tcp,
                udp_flows=[{k: f[k] for k in ['id', 'name', 'sent', 'received', 'last_reply', 'last_send_reply', 'max_gap', 'schedule_skips']} for f in udp_flows],
                tcp_flows=[{k: f[k] for k in ['id', 'name', 'success', 'last_reply', 'last_send_reply', 'max_gap', 'schedule_skips']} for f in tcp_flows],
                scheduler_stall_max_seconds=scheduler_stall_max, clock_discontinuities=clock_discontinuities, examples=examples)


async def progress():
    global cancelled
    while True:
        elapsed = offset(time.monotonic_ns())
        skew = time.time() - start_wall - elapsed
        if abs(skew) > 3 and len(clock_discontinuities) < 20:
            clock_discontinuities.append(dict(elapsed=elapsed, wall_minus_monotonic_seconds=skew))
        if (folder / 'CANCEL').exists():
            cancelled = True
        state = view()
        atomic('progress.json', state)
        interval_log.write(json.dumps(state) + '\n')
        interval_log.flush()
        raw.flush()
        tcp_log.flush()
        await asyncio.sleep(1)


async def main():
    loop = asyncio.get_running_loop()
    max_sequences = math.ceil(duration * cfg['udp_pps']) + 16
    for pi, p in enumerate(cfg['protocols']):
        for _ in range(cfg['udp_sources_per_protocol']):
            fid = len(udp_flows)
            s = socket.socket(socket.AF_INET, socket.SOCK_DGRAM)
            s.setsockopt(socket.SOL_SOCKET, socket.SO_RCVBUF, 4 * 1024 * 1024)
            s.connect((cfg['host'], p['udp_port']))
            s.setblocking(False)
            f = dict(id=fid, name=p['name'], proto=pi, socket=s, seq=0, highest=-1,
                     seen=bytearray((max_sequences + 7) // 8), sent=0, received=0,
                     last_reply=None, last_send_reply=None, max_gap=0, schedule_skips=0)
            udp_flows.append(f)
            loop.add_reader(s.fileno(), receive, f)
        for _ in range(cfg['tcp_streams_per_protocol']):
            tcp_flows.append(dict(id=cfg['udp_total_sources'] + len(tcp_flows), index=len(tcp_flows),
                                  name=p['name'], port=p['tcp_port'], seq=0, success=0,
                                  last_reply=None, last_send_reply=None, max_gap=0, schedule_skips=0))
    atomic('client-metadata.json', dict(config=cfg, start_monotonic_ns=start_ns,
        start_wall_ms=int(start_wall * 1000), udp_record_format='<BBHIQQI', udp_record_bytes=28,
        udp_record_fields=['type', 'proto_index', 'flow', 'seq', 'event_monotonic_ns', 'send_monotonic_ns', 'bytes_or_errno'],
        udp_event_types={'1': 'send', '2': 'unique_valid_reply', '3': 'send_error', '4': 'recv_error', '5': 'corrupt', '6': 'duplicate'}))
    tasks.extend(asyncio.create_task(produce_udp(f)) for f in udp_flows)
    tasks.extend(asyncio.create_task(produce_tcp(f)) for f in tcp_flows)
    logger = asyncio.create_task(progress())
    try:
        while time.monotonic_ns() < end_ns and not cancelled:
            await asyncio.sleep(.25)
        await asyncio.wait_for(asyncio.gather(*tasks), 6)
        remaining = end_ns / 1e9 + cfg['drain_seconds'] - time.monotonic()
        if remaining > 0 and not cancelled:
            await asyncio.sleep(remaining)
    finally:
        for task in tasks:
            if not task.done():
                task.cancel()
        await asyncio.gather(*tasks, return_exceptions=True)
        logger.cancel()
        await asyncio.gather(logger, return_exceptions=True)
        for f in udp_flows:
            loop.remove_reader(f['socket'].fileno())
            f['socket'].close()
        result = view(True)
        result['execution_passed'] = not cancelled and not clock_discontinuities and scheduler_stall_max <= 2 and all(
            x['corrupt'] == 0 for x in list(udp.values()) + list(tcp.values()))
        atomic('result.json', result)
        raw.close()
        tcp_log.close()
        interval_log.close()
        print(json.dumps(dict(done=True, execution_passed=result['execution_passed'], elapsed_seconds=result['elapsed_seconds'])))

asyncio.run(main())
