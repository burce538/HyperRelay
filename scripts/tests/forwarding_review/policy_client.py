import concurrent.futures
import json
import socket
import sys
import time

cfg = json.load(sys.stdin)
HOST = "192.168.0.235"

def connect(kind, port):
    if kind == "tcp":
        conn = socket.create_connection((HOST, port), timeout=2)
    else:
        conn = socket.socket(socket.AF_INET, socket.SOCK_DGRAM)
        conn.connect((HOST, port))
    conn.settimeout(1)
    return conn

def echo(conn, payload):
    conn.sendall(payload)
    received = bytearray()
    while len(received) < len(payload):
        part = conn.recv(65535)
        if not part:
            raise RuntimeError("connection closed")
        received.extend(part)
    if received != payload:
        raise RuntimeError("payload mismatch")

def rate_worker(item, started):
    successful_bytes, rounds, error = 0, 0, None
    try:
        with connect(item["kind"], item["port"]) as conn:
            payload = bytes([item["port"] % 251]) * 1000
            while time.monotonic() - started < 7:
                echo(conn, payload)
                at = time.monotonic() - started
                if 2 <= at < 7:
                    successful_bytes += 2 * len(payload)
                    rounds += 1
    except Exception as exc:
        error = str(exc)
    return {"kind": item["kind"], "port": item["port"], "successful_duplex_bytes": successful_bytes, "rounds": rounds, "error": error}

mode = cfg["mode"]
report = {"mode": mode}
try:
    if mode == "admission":
        with connect("tcp", cfg["tcp_port"]) as tcp, connect("udp", cfg["udp_port"]) as udp:
            echo(tcp, b"ok")
            echo(udp, b"ok")
            with connect("tcp", cfg["tcp_port"]) as extra:
                try:
                    echo(extra, b"denied")
                    denied = False
                except OSError:
                    denied = True
                except RuntimeError as exc:
                    denied = str(exc) == "connection closed"
            report.update(passed=denied, tcp_and_udp_worked=True, third_connection_denied=denied)
    elif mode == "ip_hold":
        with connect("udp", cfg["udp_port"]) as conn:
            started = time.monotonic()
            while time.monotonic() - started < 4:
                echo(conn, b"ip-hold")
                time.sleep(.1)
        report["passed"] = True
    elif mode == "ip_denied":
        with connect("udp", cfg["udp_port"]) as conn:
            try:
                echo(conn, b"different-ip")
                report["passed"] = False
            except socket.timeout:
                report["passed"] = True
    elif mode == "rate":
        started = time.monotonic()
        with concurrent.futures.ThreadPoolExecutor(max_workers=len(cfg["streams"])) as workers:
            results = list(workers.map(lambda item: rate_worker(item, started), cfg["streams"]))
        transferred = sum(r["successful_duplex_bytes"] for r in results)
        boundary_allowance = 2 * 1000 * len(results) + 2000
        upper = cfg["bytes_per_second"] * 5 + boundary_allowance
        lower = cfg["bytes_per_second"] * 5 * .6
        report.update(results=results, measured_seconds=5, warmup_seconds=2, transferred_duplex_bytes=transferred,
                      allowed_upper_bytes=upper, minimum_expected_bytes=lower,
                      passed=lower <= transferred <= upper and all(r["error"] is None for r in results))
    elif mode == "delete":
        with connect("tcp", cfg["tcp_port"]) as conn:
            echo(conn, b"before-delete")
            conn.settimeout(6)
            try:
                part = conn.recv(64)
                report["passed"] = part == b""
            except ConnectionResetError:
                report["passed"] = True
    else:
        raise RuntimeError("unknown test mode")
except Exception as exc:
    report.update(passed=False, error=str(exc))
print(json.dumps(report))
raise SystemExit(0 if report["passed"] else 1)
