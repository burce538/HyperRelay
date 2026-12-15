#!/usr/bin/env python3
"""
HyperRelay Cross-Module Linkage & Live Data-Plane E2E Regression Suite.

Self-contained on a single Linux host (uses isolated ephemeral ports, temp SQLite DB,
1 real Master, 3 real Node agents [ingress + primary egress + fallback egress],
2 tagged TCP/UDP echo targets, 1 iperf3 server, 1 mock Telegram Bot API server, and
Linux loopback multi-IP 127.0.0.1 / 127.0.0.2 / 127.0.0.3).

Covers all 10 upstream->downstream runtime chains:
  1. max_rules single + batch_create cap + plan push raise/lower
  2. speed_limit TCP + UDP via plan push + user edit + BOTH TCP & UDP uncap (0) recovery
  3. ip_limit across 3 real source IPs (same-rule + cross-rule user-shared + live slot release while active)
  4. connection_limit cross-rule user-shared TCP+UDP cap + live slot release recovery (TCP & UDP)
  5. traffic quota exhaustion -> TCP+UDP stop + quota_blocked ('额度受限') + ALL 6 live recovery triggers:
     (a) manual /user/renew, (b) 15s auto_renew worker, (c) /user/shop/purchase new plan,
     (d) PlanType_TrafficPack_CanStacked, (e) /user/shop/redeem, (f) admin traffic_enable raise / traffic_used reset
  6. User banned=true -> immediate live TCP+UDP stop + unban auto-recovery
  7. UserGroup delete -> member migrated to group #1 + immediate live TCP+UDP stop on restricted DeviceGroup
  8. DeviceGroup live policy mutations: port_range shrink, allowed_in/allowed_out, connect_host change,
     weight=0 failover to fallback_group (TCP+UDP) & sole-exit weight=0 stop (TCP+UDP)
  9. batch_change live data-plane target switch (TAG-A -> TAG-B on TCP & UDP)
 10. Personal balance Telegram notification end-to-end delivery (manual accounting -> mock Bot sendMessage)
"""

import argparse
import http.server
import json
import os
import pathlib
import shutil
import socket
import subprocess
import sys
import tempfile
import threading
import time
import urllib.error
import urllib.request

REPO_ROOT = pathlib.Path(__file__).resolve().parents[3]


def detect_host_ip() -> str:
    try:
        out = subprocess.check_output(["hostname", "-I"], text=True).strip().split()
        for ip in out:
            if "." in ip and not ip.startswith("127."):
                return ip
    except Exception:
        pass
    raise RuntimeError("Could not detect non-loopback IPv4 address for echo/iperf3 targets")


def free_port(kind="tcp", host="127.0.0.1"):
    st = socket.SOCK_STREAM if kind == "tcp" else socket.SOCK_DGRAM
    with socket.socket(socket.AF_INET, st) as s:
        s.bind((host, 0))
        return s.getsockname()[1]


def start_tagged_echo_server(tag: str, host: str = "127.0.0.1"):
    """Starts a TCP + UDP echo server on the same ephemeral port that prefixes replies with `<tag>:`."""
    tcp_sock = socket.socket(socket.AF_INET, socket.SOCK_STREAM)
    tcp_sock.setsockopt(socket.SOL_SOCKET, socket.SO_REUSEADDR, 1)
    tcp_sock.bind((host, 0))
    port = tcp_sock.getsockname()[1]
    tcp_sock.listen(64)

    udp_sock = socket.socket(socket.AF_INET, socket.SOCK_DGRAM)
    udp_sock.setsockopt(socket.SOL_SOCKET, socket.SO_REUSEADDR, 1)
    udp_sock.bind((host, port))

    stop_ev = threading.Event()
    prefix = (tag + ":").encode()

    def handle_tcp(conn):
        with conn:
            conn.settimeout(30)
            while not stop_ev.is_set():
                try:
                    data = conn.recv(4096)
                    if not data:
                        break
                    conn.sendall(prefix + data)
                except Exception:
                    break

    def tcp_loop():
        tcp_sock.settimeout(0.5)
        while not stop_ev.is_set():
            try:
                conn, _ = tcp_sock.accept()
                threading.Thread(target=handle_tcp, args=(conn,), daemon=True).start()
            except socket.timeout:
                continue
            except Exception:
                break

    def udp_loop():
        udp_sock.settimeout(0.5)
        while not stop_ev.is_set():
            try:
                data, addr = udp_sock.recvfrom(4096)
                udp_sock.sendto(prefix + data, addr)
            except socket.timeout:
                continue
            except Exception:
                break

    t1 = threading.Thread(target=tcp_loop, daemon=True)
    t2 = threading.Thread(target=udp_loop, daemon=True)
    t1.start()
    t2.start()

    def stop():
        stop_ev.set()
        for sk in (tcp_sock, udp_sock):
            try:
                sk.close()
            except Exception:
                pass

    return port, stop


def start_mock_telegram_server():
    """Starts a local mock Telegram Bot API HTTP server capturing sendMessage calls."""
    messages = []
    lock = threading.Lock()

    class Handler(http.server.BaseHTTPRequestHandler):
        def log_message(self, format, *args):
            pass

        def do_POST(self):
            length = int(self.headers.get("Content-Length", "0"))
            raw = self.rfile.read(length).decode("utf-8", "replace")
            try:
                body = json.loads(raw) if raw else {}
            except Exception:
                body = {"raw": raw}
            if "/sendMessage" in self.path:
                with lock:
                    messages.append(body)
            resp = json.dumps({"ok": True, "result": True}).encode()
            self.send_response(200)
            self.send_header("Content-Type", "application/json")
            self.send_header("Content-Length", str(len(resp)))
            self.end_headers()
            self.wfile.write(resp)

        def do_GET(self):
            resp = json.dumps({"ok": True, "result": []}).encode()
            self.send_response(200)
            self.send_header("Content-Type", "application/json")
            self.send_header("Content-Length", str(len(resp)))
            self.end_headers()
            self.wfile.write(resp)

    srv = http.server.ThreadingHTTPServer(("127.0.0.1", 0), Handler)
    port = srv.server_address[1]
    t = threading.Thread(target=srv.serve_forever, daemon=True)
    t.start()
    return port, messages, lock, srv.shutdown


class Client:
    def __init__(self, base_url: str, default_token: str = ""):
        self.base = base_url.rstrip("/") + "/api/v1"
        self.default_token = default_token

    def call(self, path: str, method: str = "GET", body=None, token=None, expect_ok: bool = True):
        tok = self.default_token if token is None else token
        headers = {"Content-Type": "application/json"}
        if tok:
            headers["Authorization"] = tok
        data = json.dumps(body).encode() if body is not None else None
        req = urllib.request.Request(self.base + path, data=data, headers=headers, method=method)
        try:
            with urllib.request.urlopen(req, timeout=15) as r:
                res = json.load(r)
        except urllib.error.HTTPError as e:
            raw = e.read().decode("utf-8", "replace")
            try:
                res = json.loads(raw)
            except Exception:
                res = {"code": e.code, "msg": raw}
        if expect_ok and res.get("code") != 0:
            raise AssertionError(f"API {method} {path} failed: {res}")
        return res


def try_tcp_echo(port: int, payload: bytes = b"ping-tcp\n", expect_prefix: bytes = b"TAG-A:", src_ip: str = "127.0.0.1"):
    try:
        s = socket.socket(socket.AF_INET, socket.SOCK_STREAM)
        s.settimeout(2.0)
        s.bind((src_ip, 0))
        s.connect(("127.0.0.1", port))
        s.sendall(payload)
        data = s.recv(128)
        s.close()
        return data == expect_prefix + payload
    except Exception:
        return False


def open_tcp_hold(port: int, payload: bytes = b"hold\n", expect_prefix: bytes = b"TAG-A:", src_ip: str = "127.0.0.1"):
    s = socket.socket(socket.AF_INET, socket.SOCK_STREAM)
    s.settimeout(2.5)
    try:
        s.bind((src_ip, 0))
        s.connect(("127.0.0.1", port))
        s.sendall(payload)
        data = s.recv(128)
        if data != expect_prefix + payload:
            s.close()
            return None
        return s
    except Exception:
        s.close()
        return None


def try_udp_echo(port: int, payload: bytes = b"ping-udp", expect_prefix: bytes = b"TAG-A:", src_ip: str = "127.0.0.1"):
    try:
        with socket.socket(socket.AF_INET, socket.SOCK_DGRAM) as s:
            s.settimeout(1.5)
            s.bind((src_ip, 0))
            s.sendto(payload, ("127.0.0.1", port))
            data, _ = s.recvfrom(128)
            return data == expect_prefix + payload
    except Exception:
        return False


def wait_probe(port: int, proto: str = "both", expect: bool = True, expect_prefix: bytes = b"TAG-A:", src_ip: str = "127.0.0.1", timeout: float = 25.0):
    deadline = time.time() + timeout
    while time.time() < deadline:
        t_ok = try_tcp_echo(port, expect_prefix=expect_prefix, src_ip=src_ip) if proto in ("both", "tcp") else True
        u_ok = try_udp_echo(port, expect_prefix=expect_prefix, src_ip=src_ip) if proto in ("both", "udp") else True
        ok = (t_ok and u_ok) if expect else (
            (not t_ok if proto in ("both", "tcp") else True)
            and (not u_ok if proto in ("both", "udp") else True)
        )
        if ok:
            return True
        time.sleep(0.4)
    raise AssertionError(
        f"wait_probe timeout port={port} proto={proto} expect={expect} prefix={expect_prefix!r} src={src_ip} "
        f"(last tcp={try_tcp_echo(port, expect_prefix=expect_prefix, src_ip=src_ip)}, "
        f"udp={try_udp_echo(port, expect_prefix=expect_prefix, src_ip=src_ip)})"
    )


def run_iperf3_tcp(port: int, seconds: int = 4) -> float:
    out = subprocess.check_output(
        ["iperf3", "-c", "127.0.0.1", "-p", str(port), "-t", str(seconds), "-J"],
        text=True, timeout=seconds + 20,
    )
    data = json.loads(out)
    assert "sum_received" in data.get("end", {}), data
    return data["end"]["sum_received"]["bits_per_second"] / 1e6


def run_iperf3_udp(port: int, bitrate: str = "150M", seconds: int = 4) -> float:
    out = subprocess.check_output(
        ["iperf3", "-c", "127.0.0.1", "-p", str(port), "-u", "-b", bitrate, "-l", "1200", "-t", str(seconds), "-J"],
        text=True, timeout=seconds + 20,
    )
    data = json.loads(out)
    rx = data.get("end", {}).get("sum_received") or data.get("end", {}).get("sum")
    assert rx is not None, data
    return rx["bits_per_second"] / 1e6


def resolve_binaries(work_dir: pathlib.Path, build_dir: str):
    if build_dir:
        bd = pathlib.Path(build_dir)
        m = bd / "master"
        n = bd / "node"
        if not n.exists():
            n = bd / "node_linux_amd64"
        if m.exists() and n.exists():
            return str(m), str(n)
    m = work_dir / "master"
    n = work_dir / "node"
    env = {**os.environ, "CGO_ENABLED": "0"}
    subprocess.check_call(["go", "build", "-o", str(m), "./cmd/master"], cwd=str(REPO_ROOT), env=env)
    subprocess.check_call(["go", "build", "-o", str(n), "./cmd/node"], cwd=str(REPO_ROOT), env=env)
    return str(m), str(n)


def main():
    ap = argparse.ArgumentParser()
    ap.add_argument("--build-dir", default=os.environ.get("CONSOLE_TEST_BUILD_DIR", ""))
    ap.add_argument("--target-ip", default=os.environ.get("HYPERRELAY_LINKAGE_TARGET_IP", ""))
    ap.add_argument("--output", default="", help="Optional path to write JSON result report")
    args = ap.parse_args()

    if sys.platform != "linux":
        raise SystemExit("linkage_dataplane_e2e.py must run on Linux")
    if not shutil.which("iperf3"):
        raise SystemExit("iperf3 is required on Linux test host")

    work = pathlib.Path(tempfile.mkdtemp(prefix="hr-linkage-e2e-"))
    procs = []
    stops = []
    results = []

    def record(name, detail):
        results.append({"name": name, "status": "PASS", "detail": detail})
        print(f"[PASS] {name}: {detail}", flush=True)

    try:
        master_bin, node_bin = resolve_binaries(work, args.build_dir)

        target_ip = args.target_ip or detect_host_ip()

        # Start auxiliary servers on non-loopback host IP: Echo-A, Echo-B, iperf3, Mock Telegram
        echo_a_port, stop_a = start_tagged_echo_server("TAG-A", host=target_ip)
        echo_b_port, stop_b = start_tagged_echo_server("TAG-B", host=target_ip)
        stops.extend([stop_a, stop_b])
        tg_port, tg_msgs, tg_lock, stop_tg = start_mock_telegram_server()
        stops.append(stop_tg)

        iperf_port = free_port("tcp", host=target_ip)
        iperf_proc = subprocess.Popen(
            ["iperf3", "-s", "-B", target_ip, "-p", str(iperf_port)],
            stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL,
        )
        procs.append(iperf_proc)

        # Start isolated Master
        master_port = free_port("tcp")
        db_path = work / "data.db"
        cfg_path = work / "config.yml"
        cfg_path.write_text(
            f'database-path: "sqlite3://{db_path}"\n'
            f'listen: "127.0.0.1:{master_port}"\n'
            f'listen-network: "tcp"\n'
            f'html-path: "{REPO_ROOT / "public"}"\n'
            f'debug: false\n'
            f'default-rate-limit: 1000\n'
            f'user-rate-limit: 1000\n',
            encoding="utf-8",
        )
        admin_pass = "LinkageE2E_Pass_2026!"
        subprocess.check_call(
            [master_bin, "-config", str(cfg_path)],
            env={**os.environ, "MIGRATE": "1", "ADMIN": "admin", "ADMIN_PASS": admin_pass},
            stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL,
        )
        master_log = open(work / "master.log", "wb")
        master_proc = subprocess.Popen([master_bin, "-config", str(cfg_path)], stdout=master_log, stderr=master_log)
        procs.append(master_proc)

        root_url = f"http://127.0.0.1:{master_port}"
        adm = Client(root_url)
        deadline = time.time() + 20
        while time.time() < deadline:
            try:
                if adm.call("/system/info", token="", expect_ok=False).get("code") == 0:
                    break
            except Exception:
                pass
            time.sleep(0.25)
        else:
            raise RuntimeError("Isolated master failed to start")

        admin_tok = adm.call("/auth/login", "POST", {"username": "admin", "password": admin_pass}, token="")["data"]
        adm.default_token = admin_tok

        # Enable registration and configure Device Groups (Ingress + Primary Egress + Fallback Egress + VIP Egress)
        adm.call("/admin/kv/site_info", "PUT", {
            "title": "Linkage-QA", "allow_register": True,
            "allow_single_tunnel": True, "allow_looking_glass": True,
        })

        out_p1_ws = free_port("tcp")
        out_p2_ws = free_port("tcp")
        rule_base = 34200
        port_r1 = rule_base + 1  # Echo-A primary rule
        port_r2 = rule_base + 2  # iperf3 rule
        port_r3 = rule_base + 3  # Echo-A secondary rule (cross-rule tests)
        port_r4 = rule_base + 4  # VIP restricted group test rule

        dg_bak = adm.call("/admin/devicegroup", "PUT", {
            "name": "qa-out-backup", "type": "DeviceGroupType_OutboundBySite",
            "connect_host": f"127.0.0.1:{out_p2_ws}", "ratio": "1.0",
            "config": {"protocol": "tls_simple"},
        })["data"]
        dg_out = adm.call("/admin/devicegroup", "PUT", {
            "name": "qa-out-primary", "type": "DeviceGroupType_OutboundBySite",
            "connect_host": f"127.0.0.1:{out_p1_ws}", "fallback_group": dg_bak["id"],
            "ratio": "1.0", "config": {"protocol": "tls_simple"},
        })["data"]
        dg_in = adm.call("/admin/devicegroup", "PUT", {
            "name": "qa-in-main", "type": "DeviceGroupType_Inbound",
            "connect_host": "127.0.0.1", "port_range": f"{rule_base}-{rule_base+50}",
            "ratio": "1.0", "config": {"direct_policy": 1},
        })["data"]

        # Start 3 real Linux Node agents with explicit allow-targets for host echo/iperf3 targets
        allow_targets = f"{target_ip}/32@{echo_a_port},{target_ip}/32@{echo_b_port},{target_ip}/32@{iperf_port}"
        node_specs = [
            ("in", dg_in["token"], ["-t", dg_in["token"], "-u", root_url, "-trust-private-network", "-allow-targets", allow_targets]),
            ("out1", dg_out["token"], ["-o", "-ws-port", str(out_p1_ws), "-t", dg_out["token"], "-u", root_url, "-trust-private-network", "-allow-targets", allow_targets]),
            ("out2", dg_bak["token"], ["-o", "-ws-port", str(out_p2_ws), "-t", dg_bak["token"], "-u", root_url, "-trust-private-network", "-allow-targets", allow_targets]),
        ]
        for label, _, n_args in node_specs:
            st_dir = work / f"state-{label}"
            st_dir.mkdir(exist_ok=True)
            nlog = open(work / f"node-{label}.log", "wb")
            p = subprocess.Popen(
                [node_bin, "-state-dir", str(st_dir), *n_args],
                stdout=nlog, stderr=nlog,
            )
            procs.append(p)

        # Wait for all 3 nodes online
        need_gids = {dg_in["id"], dg_out["id"], dg_bak["id"]}
        deadline = time.time() + 25
        while time.time() < deadline:
            st = adm.call("/system/node/status")["data"]
            online_gids = {row["id"] for row in st if row.get("online")}
            if need_gids.issubset(online_gids):
                break
            time.sleep(0.3)
        else:
            raise RuntimeError("Timeout waiting for 3 local nodes to come online")

        # Register tester user + credit 500 CNY + create Plans
        u_tok = adm.call("/auth/register", "POST", {"username": "linkage-u", "password": "UserPass_12345!"}, token="")["data"]
        usr = Client(root_url, u_tok)
        uid = usr.call("/user/info")["data"]["id"]
        adm.call("/admin/shop/order/accounting", "POST", {"uid": uid, "amount": "500.00", "message": "init-credit"})

        plan_a = adm.call("/admin/shop/plan", "PUT", {
            "name": "Plan-A", "type": "PlanType_Month", "price": "5.00", "multiple": 1,
            "group_id": 1, "traffic": 5 * 1024**3, "max_rules": 2,
            "speed_limit": 0, "ip_limit": 0, "connection_limit": 0,
        })["data"]
        plan_b = adm.call("/admin/shop/plan", "PUT", {
            "name": "Plan-B-New", "type": "PlanType_Month", "price": "10.00", "multiple": 1,
            "group_id": 1, "traffic": 20 * 1024**3, "max_rules": 10,
            "speed_limit": 0, "ip_limit": 0, "connection_limit": 0,
        })["data"]
        plan_stack = adm.call("/admin/shop/plan", "PUT", {
            "name": "Plan-Stack-2G", "type": "PlanType_TrafficPack_CanStacked", "price": "3.00", "multiple": 1,
            "group_id": 1, "traffic": 2 * 1024**3, "max_rules": 10,
            "speed_limit": 0, "ip_limit": 0, "connection_limit": 0,
        })["data"]
        plan_redeem = adm.call("/admin/shop/plan", "PUT", {
            "name": "Plan-Redeem-5G", "type": "PlanType_Month", "price": "8.00", "multiple": 1,
            "group_id": 1, "traffic": 5 * 1024**3, "max_rules": 10,
            "speed_limit": 0, "ip_limit": 0, "connection_limit": 0,
        })["data"]

        usr.call("/user/shop/purchase", "POST", {"plan_id": plan_a["id"]})

        # =====================================================================
        # 1. MAX_RULES: single + batch_create + plan push raise & lower
        # =====================================================================
        r1 = usr.call("/user/forward", "PUT", {
            "name": "r1-echo", "device_group_in": dg_in["id"], "device_group_out": dg_out["id"],
            "listen_port": port_r1, "config": {"dest": [f"{target_ip}:{echo_a_port}"], "protocol": "all"},
        })["data"]
        # At 1/2: batch_create 2 lines -> creates 1 (r2), rejects 1!
        bc_res = usr.call("/user/forward/batch_create", "POST", {
            "device_group_in": dg_in["id"], "device_group_out": dg_out["id"],
            "content": f'{{"name":"r2-iperf","listen_port":{port_r2},"dest":["{target_ip}:{iperf_port}"],"protocol":"all"}}\n'
                       f'{{"name":"r-over","listen_port":{port_r3},"dest":["{target_ip}:{echo_a_port}"],"protocol":"all"}}',
        })
        rules_now = usr.call("/user/forward")["data"]
        assert len(rules_now) == 2, rules_now
        # At 2/2: batch_create again -> rejected upfront!
        bc_full = usr.call("/user/forward/batch_create", "POST", {
            "device_group_in": dg_in["id"], "device_group_out": dg_out["id"],
            "content": f"r-full,{target_ip}:{echo_a_port}",
        }, expect_ok=False)
        assert bc_full["code"] != 0 and "最大规则数" in bc_full.get("msg", ""), bc_full

        # Plan push raise max_rules 2 -> 3 -> create r3
        adm.call(f"/admin/shop/plan/{plan_a['id']}", "POST", {**plan_a, "max_rules": 3})
        adm.call(f"/admin/shop/plan/{plan_a['id']}/push", "POST", {"update_max_rules": True})
        r3 = usr.call("/user/forward", "PUT", {
            "name": "r3-echo2", "device_group_in": dg_in["id"], "device_group_out": dg_out["id"],
            "listen_port": port_r3, "config": {"dest": [f"{target_ip}:{echo_a_port}"], "protocol": "all"},
        })["data"]
        # Plan push lower max_rules 3 -> 2 -> existing 3 intact, 4th blocked!
        adm.call(f"/admin/shop/plan/{plan_a['id']}", "POST", {**plan_a, "max_rules": 2})
        adm.call(f"/admin/shop/plan/{plan_a['id']}/push", "POST", {"update_max_rules": True})
        r4_fail = usr.call("/user/forward", "PUT", {
            "name": "r4-blocked", "device_group_in": dg_in["id"], "device_group_out": dg_out["id"],
            "listen_port": port_r4, "config": {"dest": [f"{target_ip}:{echo_a_port}"], "protocol": "all"},
        }, expect_ok=False)
        assert r4_fail["code"] != 0 and len(usr.call("/user/forward")["data"]) == 3
        wait_probe(port_r1, "both", True)
        wait_probe(port_r3, "both", True)
        record("1. max_rules", "single + batch_create cap + plan push raise(2->3) & lower(3->2)")

        # =====================================================================
        # 2. SPEED_LIMIT: Plan Push TCP+UDP throttle + User Edit TCP+UDP uncap (0)
        # =====================================================================
        adm.call(f"/admin/shop/plan/{plan_a['id']}", "POST", {**plan_a, "max_rules": 10, "speed_limit": 2097152})
        adm.call(f"/admin/shop/plan/{plan_a['id']}/push", "POST", {"update_max_rules": True, "update_limits": True})
        time.sleep(2.5)
        lim_tcp = run_iperf3_tcp(port_r2, seconds=4)
        time.sleep(1.5)
        lim_udp = run_iperf3_udp(port_r2, bitrate="80M", seconds=4)
        assert 11.0 <= lim_tcp <= 22.0, f"TCP speed_limit out of bounds: {lim_tcp}"
        assert 10.0 <= lim_udp <= 22.0, f"UDP speed_limit out of bounds: {lim_udp}"

        # Uncap speed_limit -> 0 via admin user edit -> BOTH TCP & UDP recover full speed!
        adm.call(f"/admin/user/{uid}", "POST", {"speed_limit": 0})
        time.sleep(2.5)
        uncap_tcp = run_iperf3_tcp(port_r2, seconds=3)
        time.sleep(1.5)
        uncap_udp = run_iperf3_udp(port_r2, bitrate="150M", seconds=3)
        assert uncap_tcp >= 200.0, f"Uncapped TCP too low: {uncap_tcp}"
        assert uncap_udp >= 80.0, f"Uncapped UDP too low: {uncap_udp}"
        record("2. speed_limit", f"plan-push cap TCP={lim_tcp:.1f}M UDP={lim_udp:.1f}M -> uncap(0) TCP={uncap_tcp:.1f}M UDP={uncap_udp:.1f}M")

        # =====================================================================
        # 3. IP_LIMIT: 3 source IPs, cross-rule user-shared cap + live release recovery
        # =====================================================================
        adm.call(f"/admin/user/{uid}", "POST", {"ip_limit": 1, "connection_limit": 0})
        time.sleep(2.0)
        # Hold 2 conns from 127.0.0.1 on Rule 1
        h1 = open_tcp_hold(port_r1, src_ip="127.0.0.1")
        h2 = open_tcp_hold(port_r1, src_ip="127.0.0.1")
        assert h1 is not None and h2 is not None
        # 127.0.0.2 MUST be blocked on BOTH Rule 1 (same-rule) AND Rule 3 (cross-rule user-shared) for TCP & UDP!
        wait_probe(port_r1, "both", False, src_ip="127.0.0.2", timeout=6)
        wait_probe(port_r3, "both", False, src_ip="127.0.0.2", timeout=6)
        # Release 127.0.0.1 while ip_limit=1 stays active -> 127.0.0.2 IMMEDIATELY recovers (TCP & UDP)!
        h1.close()
        h2.close()
        time.sleep(0.6)
        wait_probe(port_r3, "both", True, src_ip="127.0.0.2", timeout=10)

        # Raise ip_limit=2 -> hold 127.0.0.1 + 127.0.0.2 simultaneously -> 127.0.0.3 blocked!
        adm.call(f"/admin/user/{uid}", "POST", {"ip_limit": 2})
        time.sleep(2.0)
        ha = open_tcp_hold(port_r1, src_ip="127.0.0.1")
        hb = open_tcp_hold(port_r3, src_ip="127.0.0.2")
        assert ha is not None and hb is not None
        wait_probe(port_r1, "tcp", False, src_ip="127.0.0.3", timeout=6)
        ha.close()
        hb.close()
        time.sleep(0.5)
        record("3. ip_limit", "ip_limit=1 cross-rule block(127.0.0.2 TCP+UDP) + live release recovery + ip_limit=2 block(127.0.0.3)")

        # =====================================================================
        # 4. CONNECTION_LIMIT: cross-rule user-shared TCP+UDP + live release recovery
        # =====================================================================
        adm.call(f"/admin/user/{uid}", "POST", {"ip_limit": 0, "connection_limit": 2})
        time.sleep(2.0)
        c1 = open_tcp_hold(port_r1)
        c2 = open_tcp_hold(port_r3)
        assert c1 is not None and c2 is not None
        # 3rd TCP conn AND new UDP session MUST both be blocked!
        assert open_tcp_hold(port_r1) is None
        assert not try_udp_echo(port_r1)
        # Close c1 -> new TCP conn succeeds, then close it -> new UDP session succeeds (live release recovery)!
        c1.close()
        time.sleep(0.5)
        c3 = open_tcp_hold(port_r1)
        assert c3 is not None
        c3.close()
        time.sleep(0.5)
        wait_probe(port_r1, "udp", True, timeout=8)
        c2.close()
        adm.call(f"/admin/user/{uid}", "POST", {"connection_limit": 0})
        time.sleep(1.5)
        record("4. connection_limit", "connection_limit=2 cross-rule TCP+UDP shared cap + live slot release recovery (TCP & UDP)")

        # =====================================================================
        # 5. QUOTA EXHAUSTION + '额度受限' + ALL 6 LIVE TCP+UDP AUTO-RECOVERY PATHS
        # =====================================================================
        def exhaust_and_verify_stop(label: str):
            uinfo = usr.call("/user/info")["data"]
            adm.call(f"/admin/user/{uid}", "POST", {
                "auto_renew": False,
                "traffic_enable": uinfo["traffic_used"] + 2 * 1024**2,
            })
            time.sleep(1.5)
            # Push ~5M real forwarded TCP bytes through tunnel
            subprocess.run(
                ["iperf3", "-c", "127.0.0.1", "-p", str(port_r2), "-n", "5M", "-J"],
                stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL, timeout=25,
            )
            dl = time.time() + 30
            while time.time() < dl:
                inf = usr.call("/user/info")["data"]
                if inf["traffic_used"] >= inf["traffic_enable"] and inf["traffic_enable"] > 0:
                    break
                time.sleep(1.0)
            else:
                raise AssertionError(f"[{label}] Timeout waiting traffic exhaustion report")
            # Verify API reports quota_blocked=True (which frontend renders as '额度受限')
            flist = usr.call("/user/forward")["data"]
            assert any(r.get("quota_blocked") is True for r in flist), flist
            # Verify BOTH TCP & UDP stop on live node
            wait_probe(port_r1, "both", False, timeout=20)

        # (5a) Exhaust -> Manual Renew (/user/renew)
        exhaust_and_verify_stop("5a-manual-renew")
        usr.call("/user/renew", "POST", {})
        wait_probe(port_r1, "both", True, timeout=20)

        # (5b) Exhaust -> Auto-Renewal background worker (runs every 15s)
        exhaust_and_verify_stop("5b-auto-renew")
        bal_before = float(usr.call("/user/info")["data"]["balance"])
        adm.call(f"/admin/user/{uid}", "POST", {"auto_renew": True})
        dl = time.time() + 30
        while time.time() < dl:
            inf = usr.call("/user/info")["data"]
            if inf["traffic_used"] == 0 and float(inf["balance"]) < bal_before:
                break
            time.sleep(1.0)
        else:
            raise AssertionError("auto_renew worker did not renew within 30s")
        wait_probe(port_r1, "both", True, timeout=20)

        # (5c) Exhaust -> Buy New Plan (/user/shop/purchase)
        exhaust_and_verify_stop("5c-buy-new")
        usr.call("/user/shop/purchase", "POST", {"plan_id": plan_b["id"]})
        wait_probe(port_r1, "both", True, timeout=20)

        # (5d) Exhaust -> Buy Stackable Traffic Pack (CanStacked: stacks traffic_enable WITHOUT zeroing traffic_used!)
        exhaust_and_verify_stop("5d-can-stacked")
        before_stack = usr.call("/user/info")["data"]
        usr.call("/user/shop/purchase", "POST", {"plan_id": plan_stack["id"]})
        after_stack = usr.call("/user/info")["data"]
        assert after_stack["traffic_used"] >= before_stack["traffic_used"] > 0, (before_stack, after_stack)
        assert after_stack["traffic_enable"] == before_stack["traffic_enable"] + 2 * 1024**3, (before_stack, after_stack)
        wait_probe(port_r1, "both", True, timeout=20)

        # (5e) Exhaust -> Redeem Code (/user/shop/redeem)
        exhaust_and_verify_stop("5e-redeem")
        rc_code = f"QA-REDEEM-{int(time.time())}"
        adm.call("/admin/shop/redeem/import", "POST", {
            "codes": [rc_code], "plan_id": plan_redeem["id"], "discount_ratio": 0, "count": 1,
        })
        usr.call("/user/shop/redeem", "POST", {"code": rc_code})
        wait_probe(port_r1, "both", True, timeout=20)

        # (5f) Exhaust -> Admin direct traffic_enable raise AND traffic_used=0 reset
        exhaust_and_verify_stop("5f-admin-raise")
        cur_u = usr.call("/user/info")["data"]
        adm.call(f"/admin/user/{uid}", "POST", {"traffic_enable": cur_u["traffic_used"] + 5 * 1024**3})
        wait_probe(port_r1, "both", True, timeout=20)
        exhaust_and_verify_stop("5f-admin-reset-used")
        adm.call(f"/admin/user/{uid}", "POST", {"traffic_used": 0, "traffic_enable": 10 * 1024**3})
        wait_probe(port_r1, "both", True, timeout=20)
        record("5. quota_exhaustion_&_6_recoveries", "quota_blocked + TCP/UDP stop + all 6 live recovery triggers passed")

        # =====================================================================
        # 6. USER BANNED -> immediate live TCP+UDP stop + UNBAN recovery
        # =====================================================================
        adm.call(f"/admin/user/{uid}", "POST", {"banned": True})
        assert usr.call("/user/info", expect_ok=False)["code"] != 0
        wait_probe(port_r1, "both", False, timeout=20)
        adm.call(f"/admin/user/{uid}", "POST", {"banned": False})
        wait_probe(port_r1, "both", True, timeout=20)
        record("6. user_ban_unban_dataplane", "banned=true immediately stops TCP+UDP & rejects JWT; unban restores TCP+UDP")

        # =====================================================================
        # 7. USERGROUP DELETE -> migrate to #1 + immediate live TCP+UDP stop on restricted DG
        # =====================================================================
        vip_ug = adm.call("/admin/usergroup", "PUT", {"name": "VIP-Temp"})["data"]
        adm.call(f"/admin/user/{uid}", "POST", {"group_id": vip_ug["id"]})
        adm.call(f"/admin/devicegroup/{dg_out['id']}", "POST", {
            "name": dg_out["name"], "type": dg_out["type"], "connect_host": dg_out["connect_host"],
            "fallback_group": dg_bak["id"], "enable_for_gid": str(vip_ug["id"]),
            "ratio": "1.0", "config": {"protocol": "tls_simple"},
        })
        time.sleep(1.5)
        wait_probe(port_r1, "both", True, timeout=15)
        # Delete VIP usergroup -> user migrates to group #1 -> dg_out (enable_for_gid=vip) rule immediately stops!
        adm.call("/admin/usergroup", "DELETE", {"ids": [vip_ug["id"]]})
        assert usr.call("/user/info")["data"]["group_id"] == 1
        wait_probe(port_r1, "both", False, timeout=20)
        # Restore dg_out enable_for_gid="" -> immediately recovers!
        adm.call(f"/admin/devicegroup/{dg_out['id']}", "POST", {
            "name": dg_out["name"], "type": dg_out["type"], "connect_host": dg_out["connect_host"],
            "fallback_group": dg_bak["id"], "enable_for_gid": "",
            "ratio": "1.0", "config": {"protocol": "tls_simple"},
        })
        wait_probe(port_r1, "both", True, timeout=20)
        record("7. usergroup_delete_revocation", "deleting VIP group migrates user->#1 and stops restricted live TCP+UDP rules")

        # =====================================================================
        # 8. DEVICEGROUP LIVE MUTATIONS: port_range shrink, allowed_out, connect_host, weight=0 failover & sole stop
        # =====================================================================
        # 8a. port_range shrink excludes port_r1 -> live TCP+UDP stop -> expand back -> recover!
        adm.call(f"/admin/devicegroup/{dg_in['id']}", "POST", {
            "name": dg_in["name"], "type": dg_in["type"], "connect_host": "127.0.0.1",
            "port_range": f"{port_r2}-{rule_base+50}", "ratio": "1.0", "config": {"direct_policy": 1},
        })
        wait_probe(port_r1, "both", False, timeout=20)
        adm.call(f"/admin/devicegroup/{dg_in['id']}", "POST", {
            "name": dg_in["name"], "type": dg_in["type"], "connect_host": "127.0.0.1",
            "port_range": f"{rule_base}-{rule_base+50}", "ratio": "1.0", "config": {"direct_policy": 1},
        })
        wait_probe(port_r1, "both", True, timeout=20)

        # 8b. allowed_out (top-level field on dg_in) & allowed_in (on dg_out) restrict existing rule -> live TCP+UDP stop -> restore -> recover!
        adm.call(f"/admin/devicegroup/{dg_in['id']}", "POST", {
            "name": dg_in["name"], "type": dg_in["type"], "connect_host": "127.0.0.1",
            "port_range": f"{rule_base}-{rule_base+50}", "ratio": "1.0",
            "allowed_out": str(dg_bak["id"]), "config": {"direct_policy": 1},
        })
        wait_probe(port_r1, "both", False, timeout=20)
        adm.call(f"/admin/devicegroup/{dg_in['id']}", "POST", {
            "name": dg_in["name"], "type": dg_in["type"], "connect_host": "127.0.0.1",
            "port_range": f"{rule_base}-{rule_base+50}", "ratio": "1.0",
            "allowed_out": "", "config": {"direct_policy": 1},
        })
        wait_probe(port_r1, "both", True, timeout=20)
        adm.call(f"/admin/devicegroup/{dg_out['id']}", "POST", {
            "name": dg_out["name"], "type": dg_out["type"], "connect_host": f"127.0.0.1:{out_p1_ws}",
            "fallback_group": dg_bak["id"], "ratio": "1.0",
            "allowed_in": "999999", "config": {"protocol": "tls_simple"},
        })
        wait_probe(port_r1, "both", False, timeout=20)
        adm.call(f"/admin/devicegroup/{dg_out['id']}", "POST", {
            "name": dg_out["name"], "type": dg_out["type"], "connect_host": f"127.0.0.1:{out_p1_ws}",
            "fallback_group": dg_bak["id"], "ratio": "1.0",
            "allowed_in": "", "config": {"protocol": "tls_simple"},
        })
        wait_probe(port_r1, "both", True, timeout=20)

        # 8c. connect_host change -> point dg_out to dead port (with fallback=0) -> stops -> restore real port -> recovers!
        dead_port = free_port("tcp")
        adm.call(f"/admin/devicegroup/{dg_out['id']}", "POST", {
            "name": dg_out["name"], "type": dg_out["type"], "connect_host": f"127.0.0.1:{dead_port}",
            "fallback_group": 0, "ratio": "1.0", "config": {"protocol": "tls_simple"},
        })
        wait_probe(port_r1, "both", False, timeout=20)
        adm.call(f"/admin/devicegroup/{dg_out['id']}", "POST", {
            "name": dg_out["name"], "type": dg_out["type"], "connect_host": f"127.0.0.1:{out_p1_ws}",
            "fallback_group": dg_bak["id"], "ratio": "1.0", "config": {"protocol": "tls_simple"},
        })
        wait_probe(port_r1, "both", True, timeout=20)

        # 8d. Node weight=0 WITH fallback_group -> TCP+UDP failover continues seamlessly!
        #     Then remove fallback_group while weight=0 -> BOTH TCP & UDP stop! Restore weight=1 -> recovers!
        st_nodes = adm.call("/system/node/status")["data"]
        out_row = next(r for r in st_nodes if r["id"] == dg_out["id"])
        out_handle = out_row["servers"][0]["handle"]
        adm.call(f"/system/node/weight/{dg_out['id']}/{out_handle}", "PUT", {"value": 0})
        time.sleep(2.0)
        wait_probe(port_r1, "both", True, timeout=15)  # Failing over to dg_bak!
        # Remove fallback -> sole exit has weight=0 -> BOTH TCP & UDP must stop!
        adm.call(f"/admin/devicegroup/{dg_out['id']}", "POST", {
            "name": dg_out["name"], "type": dg_out["type"], "connect_host": f"127.0.0.1:{out_p1_ws}",
            "fallback_group": 0, "ratio": "1.0", "config": {"protocol": "tls_simple"},
        })
        wait_probe(port_r1, "both", False, timeout=20)
        adm.call(f"/admin/devicegroup/{dg_out['id']}", "POST", {
            "name": dg_out["name"], "type": dg_out["type"], "connect_host": f"127.0.0.1:{out_p1_ws}",
            "fallback_group": dg_bak["id"], "ratio": "1.0", "config": {"protocol": "tls_simple"},
        })
        adm.call(f"/system/node/weight/{dg_out['id']}/{out_handle}", "PUT", {"value": 1})
        wait_probe(port_r1, "both", True, timeout=20)
        record("8. devicegroup_live_mutations", "port_range shrink + allowed_out + connect_host + weight=0 failover & sole-exit TCP/UDP stop")

        # =====================================================================
        # 9. BATCH_CHANGE REAL DATA-PLANE TARGET SWITCH (TAG-A -> TAG-B on TCP & UDP)
        # =====================================================================
        wait_probe(port_r1, "both", True, expect_prefix=b"TAG-A:", timeout=10)
        usr.call("/user/forward/batch_change", "POST", {
            "device_group_in": dg_in["id"],
            "content": json.dumps({"listen_port": port_r1, "dest": [f"{target_ip}:{echo_b_port}"], "protocol": "all"}),
        })
        wait_probe(port_r1, "both", True, expect_prefix=b"TAG-B:", timeout=20)
        record("9. batch_change_dataplane", "batch_change live switched TCP+UDP forwarding from TAG-A to TAG-B")

        # =====================================================================
        # 10. PERSONAL BALANCE TELEGRAM NOTIFICATION END-TO-END DELIVERY
        # =====================================================================
        bot_secret = "qa-tg-webhook-secret-token-32chars-ok"
        adm.call("/admin/kv/telegram-bot-config", "PUT", {
            "enable": True,
            "token": "123456:ABC-DEF1234ghIkl-zyx57W2v1u123ew11",
            "bot_username": "QAHyperRelayBot",
            "webhook_url": f"{root_url}/api/v1/guest/telegram/webhook",
            "webhook_secret": bot_secret,
            "api_base_url": f"http://127.0.0.1:{tg_port}",
        })
        # Request one-shot /bind command and simulate Telegram webhook update
        bind_res = usr.call("/user/telegram/bind", "POST", {})
        import re as _re
        m_bind = _re.search(r"(/bind\s+\S+)", bind_res.get("msg", ""))
        assert m_bind, bind_res
        bind_cmd = m_bind.group(1)
        tg_chat_id = 987654321
        req_wh = urllib.request.Request(
            f"{root_url}/api/v1/guest/telegram/webhook",
            json.dumps({
                "update_id": 1001,
                "message": {"message_id": 1, "from": {"id": tg_chat_id}, "chat": {"id": tg_chat_id, "type": "private"}, "text": bind_cmd},
            }).encode(),
            {"Content-Type": "application/json", "X-Telegram-Bot-Api-Secret-Token": bot_secret},
            method="POST",
        )
        with urllib.request.urlopen(req_wh, timeout=10) as r:
            assert r.status == 200
        assert usr.call("/user/info")["data"]["telegram_id"] == tg_chat_id

        # Enable personal 'balance' notification (channel=1, msg_type='balance', mode=1)
        usr.call("/user/notification/settings", "PUT", [
            {"channel": 1, "msg_type": "balance", "mode": 1, "list": ""},
        ])
        with tg_lock:
            tg_msgs.clear()
        # Admin manual accounting -> MUST deliver Telegram sendMessage to tg_chat_id!
        adm.call("/admin/shop/order/accounting", "POST", {"uid": uid, "amount": "12.34", "message": "QA-BALANCE-TG-E2E"})
        dl = time.time() + 15
        delivered = None
        while time.time() < dl:
            with tg_lock:
                for m in tg_msgs:
                    if str(m.get("chat_id")) == str(tg_chat_id) and ("12.34" in str(m.get("text", "")) or "QA-BALANCE-TG-E2E" in str(m.get("text", "")) or "余额" in str(m.get("text", ""))):
                        delivered = m
                        break
            if delivered:
                break
            time.sleep(0.3)
        assert delivered is not None, f"Expected personal balance TG notification, got: {tg_msgs}"
        record("10. personal_balance_tg_e2e", f"manual accounting delivered real TG sendMessage to chat_id={tg_chat_id}")

        if args.output:
            out_p = pathlib.Path(args.output)
            out_p.parent.mkdir(parents=True, exist_ok=True)
            out_p.write_text(json.dumps({"passed": len(results), "failed": 0, "results": results}, ensure_ascii=False, indent=2), encoding="utf-8")

        print(f"\nALL_LINKAGE_DATAPLANE_E2E_PASSED ({len(results)}/10 chains)", flush=True)

    finally:
        for st_fn in stops:
            try:
                st_fn()
            except Exception:
                pass
        for p in procs:
            try:
                p.terminate()
            except Exception:
                pass
        time.sleep(0.5)
        for p in procs:
            try:
                p.kill()
            except Exception:
                pass
        shutil.rmtree(work, ignore_errors=True)


if __name__ == "__main__":
    main()
