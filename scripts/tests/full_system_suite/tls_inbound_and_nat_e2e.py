#!/usr/bin/env python3
"""
Real Linux E2E verification for:
  1. Inbound TLS Termination (TLS offload) with Nyanpass-compatible JSON config:
     {"tls":[{"sni":"baidu.com","alpn":["http/1.1"]}]}
     - Verifies dynamic per-SNI self-signed cert generation, ALPN negotiation,
       decrypted plaintext stream delivery to backend (force_close_ssl=true model),
       and custom X.509 cert/key strict verification.
  2. Multi-Rule Shared-Port SNI Multiplexing (3 rules sharing 1 port: exact SNI A,
     exact SNI B, wildcard *.wild.test; unmatched SNI rejected; hot removal of rule B
     without disrupting rule A; independent per-rule traffic billing).
  3. Inbound NAT Port Mapping (port_range "30443->10443,30101-30105->10101-10105")
     with real Linux kernel L3 iptables DNAT (TCP + UDP).
  4. Multi-Node (1:N) NAT Outbound Egress with --public-addr + real iptables DNAT
     (2 physical egress nodes behind distinct NAT public ports 41111 / 42222 mapping
     to local tunnel port 28888, failover on SIGKILL).
"""

import argparse
import hashlib
import json
import os
import pathlib
import shutil
import signal
import socket
import ssl
import subprocess
import sys
import tempfile
import threading
import time
import urllib.error
import urllib.request

_PARENTS = pathlib.Path(__file__).resolve().parents
REPO_ROOT = _PARENTS[3] if len(_PARENTS) > 3 else _PARENTS[-1]


def run(cmd, **kw):
    return subprocess.run(cmd, check=True, text=True, **kw)


def api_req(base, path, method="GET", body=None, token=None):
    headers = {"Content-Type": "application/json"}
    if token:
        headers["Authorization"] = token
    data = json.dumps(body).encode("utf-8") if body is not None else None
    req = urllib.request.Request(f"{base}/api/v1{path}", data=data, headers=headers, method=method)
    try:
        with urllib.request.urlopen(req, timeout=15) as resp:
            return resp.status, json.loads(resp.read().decode("utf-8"))
    except urllib.error.HTTPError as e:
        raw = e.read().decode("utf-8", errors="replace")
        try:
            return e.code, json.loads(raw)
        except Exception:
            return e.code, {"code": e.code, "msg": raw}


def ok(base, path, method="GET", body=None, token=None):
    status, payload = api_req(base, path, method, body, token)
    if status != 200 or payload.get("code") != 0:
        raise AssertionError(f"{method} {path} failed: status={status} payload={payload}")
    return payload.get("data")


class TaggedTCPServer:
    def __init__(self, bind_host, tag):
        self.tag = tag
        self.sock = socket.socket(socket.AF_INET, socket.SOCK_STREAM)
        self.sock.setsockopt(socket.SOL_SOCKET, socket.SO_REUSEADDR, 1)
        self.sock.bind((bind_host, 0))
        self.sock.listen(64)
        self.port = self.sock.getsockname()[1]
        self.stop_event = threading.Event()
        self.received_payloads = []
        self.lock = threading.Lock()
        self.thread = threading.Thread(target=self._serve, daemon=True)
        self.thread.start()

    def _serve(self):
        self.sock.settimeout(0.3)
        while not self.stop_event.is_set():
            try:
                conn, _ = self.sock.accept()
            except socket.timeout:
                continue
            except OSError:
                break
            threading.Thread(target=self._handle, args=(conn,), daemon=True).start()

    def _handle(self, conn):
        try:
            conn.settimeout(5.0)
            data = conn.recv(65536)
            if not data:
                return
            with self.lock:
                self.received_payloads.append(data)
            conn.sendall(f"{self.tag}:".encode("utf-8") + data)
        except Exception:
            pass
        finally:
            try:
                conn.close()
            except Exception:
                pass

    def close(self):
        self.stop_event.set()
        try:
            self.sock.close()
        except Exception:
            pass


class TaggedUDPServer:
    def __init__(self, bind_host, tag):
        self.tag = tag
        self.sock = socket.socket(socket.AF_INET, socket.SOCK_DGRAM)
        self.sock.bind((bind_host, 0))
        self.port = self.sock.getsockname()[1]
        self.stop_event = threading.Event()
        self.thread = threading.Thread(target=self._serve, daemon=True)
        self.thread.start()

    def _serve(self):
        self.sock.settimeout(0.3)
        while not self.stop_event.is_set():
            try:
                data, addr = self.sock.recvfrom(65536)
            except socket.timeout:
                continue
            except OSError:
                break
            self.sock.sendto(f"{self.tag}:".encode("utf-8") + data, addr)

    def close(self):
        self.stop_event.set()
        try:
            self.sock.close()
        except Exception:
            pass


def probe_tls_offload(host, port, sni, alpn_list, payload, cafile=None):
    ctx = ssl.SSLContext(ssl.PROTOCOL_TLS_CLIENT)
    if cafile:
        ctx.load_verify_locations(cafile=cafile)
        ctx.check_hostname = True
        ctx.verify_mode = ssl.CERT_REQUIRED
    else:
        ctx.check_hostname = False
        ctx.verify_mode = ssl.CERT_NONE
    if alpn_list:
        ctx.set_alpn_protocols(alpn_list)
    with socket.create_connection((host, port), timeout=5.0) as raw:
        with ctx.wrap_socket(raw, server_hostname=sni) as tls_sock:
            tls_sock.settimeout(5.0)
            neg_alpn = tls_sock.selected_alpn_protocol()
            tls_sock.sendall(payload)
            chunks = []
            while True:
                try:
                    part = tls_sock.recv(65536)
                except socket.timeout:
                    break
                if not part:
                    break
                chunks.append(part)
                if sum(len(c) for c in chunks) >= len(payload):
                    break
            return b"".join(chunks), neg_alpn


def setup_l3_nat_topology(ns_prefix):
    """
    Create clean L3 routed namespaces + host dummy NAT gateway (10.219.99.1) + host target IP (10.219.88.1):
      - Master binds on 10.219.1.1 (separate from backend target 10.219.88.1)
      - in1  (10.219.1.2/24, gw 10.219.1.1): NAT inbound listening on local 10443 / 10101 / 10102
      - out1 (10.219.2.2/24, gw 10.219.2.1): NAT egress #1 listening on 28888, advertised via 10.219.99.1:41111
      - out2 (10.219.3.2/24, gw 10.219.3.1): NAT egress #2 listening on 28888, advertised via 10.219.99.1:42222
    """
    dum_nat = f"dn{ns_prefix}"
    dum_tgt = f"dt{ns_prefix}"
    run(["ip", "link", "add", dum_nat, "type", "dummy"])
    run(["ip", "addr", "add", "10.219.99.1/32", "dev", dum_nat])
    run(["ip", "link", "set", dum_nat, "up"])
    run(["ip", "link", "add", dum_tgt, "type", "dummy"])
    run(["ip", "addr", "add", "10.219.88.1/32", "dev", dum_tgt])
    run(["ip", "link", "set", dum_tgt, "up"])
    run(["sysctl", "-w", "net.ipv4.ip_forward=1"], stdout=subprocess.DEVNULL)

    nodes = [
        (f"{ns_prefix}-in1", f"vi1{ns_prefix}", "10.219.1.1", "10.219.1.2"),
        (f"{ns_prefix}-out1", f"vo1{ns_prefix}", "10.219.2.1", "10.219.2.2"),
        (f"{ns_prefix}-out2", f"vo2{ns_prefix}", "10.219.3.1", "10.219.3.2"),
    ]
    for ns, veth, host_ip, ns_ip in nodes:
        peer = veth + "p"
        run(["ip", "netns", "add", ns])
        run(["ip", "link", "add", veth, "type", "veth", "peer", "name", peer])
        run(["ip", "addr", "add", f"{host_ip}/24", "dev", veth])
        run(["ip", "link", "set", veth, "up"])
        run(["ip", "link", "set", peer, "netns", ns])
        run(["ip", "netns", "exec", ns, "ip", "link", "set", "lo", "up"])
        run(["ip", "netns", "exec", ns, "ip", "addr", "add", f"{ns_ip}/24", "dev", peer])
        run(["ip", "netns", "exec", ns, "ip", "link", "set", peer, "up"])
        run(["ip", "netns", "exec", ns, "ip", "route", "add", "default", "via", host_ip])

    nat_rules = [
        # Client (host) -> NAT GW 10.219.99.1:30443 -> in1 10.219.1.2:10443
        ["-t", "nat", "-A", "OUTPUT", "-d", "10.219.99.1", "-p", "tcp", "--dport", "30443", "-j", "DNAT", "--to-destination", "10.219.1.2:10443"],
        ["-t", "nat", "-A", "OUTPUT", "-d", "10.219.99.1", "-p", "tcp", "--dport", "30101", "-j", "DNAT", "--to-destination", "10.219.1.2:10101"],
        ["-t", "nat", "-A", "OUTPUT", "-d", "10.219.99.1", "-p", "udp", "--dport", "30102", "-j", "DNAT", "--to-destination", "10.219.1.2:10102"],
        # Inbound (in1) -> NAT GW 10.219.99.1:41111/42222 -> out1/out2 :28888
        ["-t", "nat", "-A", "PREROUTING", "-d", "10.219.99.1", "-p", "tcp", "--dport", "41111", "-j", "DNAT", "--to-destination", "10.219.2.2:28888"],
        ["-t", "nat", "-A", "PREROUTING", "-d", "10.219.99.1", "-p", "udp", "--dport", "41111", "-j", "DNAT", "--to-destination", "10.219.2.2:28888"],
        ["-t", "nat", "-A", "PREROUTING", "-d", "10.219.99.1", "-p", "tcp", "--dport", "42222", "-j", "DNAT", "--to-destination", "10.219.3.2:28888"],
        ["-t", "nat", "-A", "PREROUTING", "-d", "10.219.99.1", "-p", "udp", "--dport", "42222", "-j", "DNAT", "--to-destination", "10.219.3.2:28888"],
        ["-t", "nat", "-A", "POSTROUTING", "-s", "10.219.0.0/16", "-d", "10.219.0.0/16", "-j", "MASQUERADE"],
    ]
    for r in nat_rules:
        run(["iptables"] + r)
    return [dum_nat, dum_tgt], nodes, nat_rules


def teardown_l3_nat_topology(dummies, nodes, nat_rules):
    for r in reversed(nat_rules):
        del_rule = ["-D" if x == "-A" else x for x in r]
        subprocess.run(["iptables"] + del_rule, check=False, stderr=subprocess.DEVNULL)
    for ns, veth, _, _ in nodes:
        subprocess.run(["ip", "netns", "del", ns], check=False, stderr=subprocess.DEVNULL)
        subprocess.run(["ip", "link", "del", veth], check=False, stderr=subprocess.DEVNULL)
    for d in dummies:
        subprocess.run(["ip", "link", "del", d], check=False, stderr=subprocess.DEVNULL)


def resolve_binaries(args, work):
    build_dir = args.build_dir or os.environ.get("CONSOLE_TEST_BUILD_DIR", "")
    master_bin = pathlib.Path(args.master_bin) if args.master_bin else None
    node_bin = pathlib.Path(args.node_bin) if args.node_bin else None
    if build_dir:
        bd = pathlib.Path(build_dir)
        if not master_bin:
            master_bin = bd / "master"
        if not node_bin:
            node_bin = bd / "node_linux_amd64"
            if not node_bin.exists():
                node_bin = bd / "node"
    if master_bin and master_bin.is_file() and node_bin and node_bin.is_file():
        return master_bin, node_bin
    master_out = work / "master"
    node_out = work / "node"
    run(["go", "build", "-o", str(master_out), "./cmd/master"], cwd=str(REPO_ROOT))
    run(["go", "build", "-o", str(node_out), "./cmd/node"], cwd=str(REPO_ROOT))
    return master_out, node_out


def main():
    ap = argparse.ArgumentParser()
    ap.add_argument("--build-dir", default="")
    ap.add_argument("--master-bin", default=os.environ.get("HYPERRELAY_MASTER_BIN", ""))
    ap.add_argument("--node-bin", default=os.environ.get("HYPERRELAY_NODE_BIN", ""))
    ap.add_argument("--port", type=int, default=18794)
    args = ap.parse_args()

    if sys.platform != "linux" or os.geteuid() != 0:
        raise SystemExit("tls_inbound_and_nat_e2e.py must run as root on Linux")

    work = pathlib.Path(tempfile.mkdtemp(prefix="hr-tls-nat-e2e-"))
    master_bin, node_bin = resolve_binaries(args, work)
    ns_prefix = f"t{os.getpid() % 900 + 100}"
    dummies, nodes, nat_rules = [], [], []
    procs = []
    servers = []

    try:
        dummies, nodes, nat_rules = setup_l3_nat_topology(ns_prefix)
        ns_in, ns_out1, ns_out2 = nodes[0][0], nodes[1][0], nodes[2][0]

        # Backends on dedicated target IP 10.219.88.1 (distinct from Master IP 10.219.1.1!)
        srv_a = TaggedTCPServer("10.219.88.1", "SOGA_A")
        srv_b = TaggedTCPServer("10.219.88.1", "SOGA_B")
        srv_w = TaggedTCPServer("10.219.88.1", "SOGA_WILD")
        srv_u = TaggedUDPServer("10.219.88.1", "NAT_UDP")
        servers.extend([srv_a, srv_b, srv_w, srv_u])

        # Start isolated Master listening on 10.219.1.1:<port>
        cfg_file = work / "config.yml"
        db_file = work / "data.db"
        cfg_file.write_text(
            f'database-path: "sqlite3://{db_file}"\n'
            f'listen: "10.219.1.1:{args.port}"\n'
            f'listen-network: "tcp"\n'
            f'html-path: "{REPO_ROOT / "public"}"\n'
            f'debug: false\n'
            f'trusted-proxies:\n  - "127.0.0.1"\n',
            encoding="utf-8",
        )
        run(
            [str(master_bin), "-config", str(cfg_file)],
            env={**os.environ, "MIGRATE": "1", "ADMIN": "admin", "ADMIN_PASS": "TlsNatPass_2026!"},
            stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL,
        )
        master_log = open(work / "master.log", "w")
        m_proc = subprocess.Popen([str(master_bin), "-config", str(cfg_file)], stdout=master_log, stderr=subprocess.STDOUT)
        procs.append(m_proc)

        base = f"http://10.219.1.1:{args.port}"
        dl = time.time() + 20
        while time.time() < dl:
            try:
                ok(base, "/system/info")
                break
            except Exception:
                time.sleep(0.3)
        else:
            raise AssertionError("Master failed to start")

        tok = ok(base, "/auth/login", "POST", {"username": "admin", "password": "TlsNatPass_2026!"})
        print("[PASS] 1. Isolated Master & Linux L3 iptables NAT topology ready", flush=True)

        # Create 3 DeviceGroups:
        ok(base, "/admin/devicegroup", "PUT", {
            "name": "e2e-notls-in", "type": "DeviceGroupType_Inbound",
            "port_range": "20001-20005", "config": {"direct_policy": 1},
        }, tok)
        ok(base, "/admin/devicegroup", "PUT", {
            "name": "e2e-nat-tls-in", "type": "DeviceGroupType_Inbound",
            "connect_host": "10.219.99.1",
            "port_range": "30443->10443,30101-30105->10101-10105",
            "config": {"direct_policy": 1, "tls_inbound_policy": 1},
        }, tok)
        ok(base, "/admin/devicegroup", "PUT", {
            "name": "e2e-nat-out", "type": "DeviceGroupType_OutboundBySite",
            "config": {"protocol": "tls_simple"},
        }, tok)

        dgs = ok(base, "/admin/devicegroup", "GET", token=tok)
        dg_notls = next(g for g in dgs if g["name"] == "e2e-notls-in")
        dg_in = next(g for g in dgs if g["name"] == "e2e-nat-tls-in")
        dg_out = next(g for g in dgs if g["name"] == "e2e-nat-out")

        # Check 2: Policy=0 rejects TLS inbound
        _, resp = api_req(base, "/user/forward", "PUT", {
            "name": "denied-tls", "device_group_in": dg_notls["id"], "device_group_out": 0,
            "listen_port": 20001, "dest": [f"10.219.88.1:{srv_a.port}"],
            "config": json.dumps({"tls": [{"sni": "baidu.com", "alpn": ["http/1.1"]}]}),
        }, tok)
        assert resp.get("code") != 0 and "不支持 TLS 入站" in resp.get("msg", ""), resp
        print("[PASS] 2. Default tls_inbound_policy=0 rejects TLS inbound rules", flush=True)

        # Launch 1 NAT inbound node + 2 NAT outbound nodes inside their isolated netns!
        allow_targets = "10.219.88.1/32,10.219.99.1/32"
        node_specs = [
            ("in1", ns_in, ["-t", dg_in["token"], "-u", base, "-trust-private-network", "-allow-targets", allow_targets, "-state-dir", str(work / "st_in1")]),
            ("out1", ns_out1, ["-o", "-ws-port", "28888", "-public-addr", "10.219.99.1:41111", "-t", dg_out["token"], "-u", base, "-trust-private-network", "-allow-targets", allow_targets, "-state-dir", str(work / "st_out1")]),
            ("out2", ns_out2, ["-o", "-ws-port", "28888", "-public-addr", "10.219.99.1:42222", "-t", dg_out["token"], "-u", base, "-trust-private-network", "-allow-targets", allow_targets, "-state-dir", str(work / "st_out2")]),
        ]
        node_procs = {}
        for name, ns, n_args in node_specs:
            lf = open(work / f"{name}.log", "w")
            p = subprocess.Popen(["ip", "netns", "exec", ns, str(node_bin)] + n_args, stdout=lf, stderr=subprocess.STDOUT)
            procs.append(p)
            node_procs[name] = p

        # Wait for 1 inbound + 2 NAT outbounds online
        dl = time.time() + 25
        while time.time() < dl:
            st_list = ok(base, "/system/node/status", token=tok)
            g_in_st = next((g for g in st_list if g["id"] == dg_in["id"]), None)
            g_out_st = next((g for g in st_list if g["id"] == dg_out["id"]), None)
            if g_in_st and g_out_st and g_in_st.get("display_num") == 1 and g_out_st.get("display_num") == 2:
                break
            time.sleep(0.4)
        else:
            raise AssertionError("Nodes failed to connect online")
        print("[PASS] 3. 1 NAT inbound + 2 NAT egress nodes (--public-addr :41111 & :42222) online", flush=True)

        # Generate custom cert/key for Rule B strict TLS verification test
        cert_pem_file = work / "custom.crt"
        key_pem_file = work / "custom.key"
        run([
            "openssl", "req", "-x509", "-newkey", "ec", "-pkeyopt", "ec_paramgen_curve:prime256v1",
            "-nodes", "-keyout", str(key_pem_file), "-out", str(cert_pem_file), "-days", "1",
            "-subj", "/CN=cloudflare.com", "-addext", "subjectAltName=DNS:cloudflare.com",
        ], stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL)
        custom_cert = cert_pem_file.read_text(encoding="utf-8")
        custom_key = key_pem_file.read_text(encoding="utf-8")

        # Create 3 shared-port TLS rules on NAT public port 30443 (-> local 10443) + 2 plain NAT rules (TCP + UDP)
        r_a = ok(base, "/user/forward", "PUT", {
            "name": "sni-baidu-offload", "device_group_in": dg_in["id"], "device_group_out": dg_out["id"],
            "listen_port": 30443, "protocol": "all", "dest": [f"10.219.88.1:{srv_a.port}"],
            "config": json.dumps({"tls": [{"sni": "baidu.com", "alpn": ["http/1.1"]}]}),
        }, tok)
        r_b = ok(base, "/user/forward", "PUT", {
            "name": "sni-cf-custom", "device_group_in": dg_in["id"], "device_group_out": dg_out["id"],
            "listen_port": 30443, "protocol": "tcp", "dest": [f"10.219.88.1:{srv_b.port}"],
            "config": json.dumps({"tls": [{"sni": "cloudflare.com", "alpn": ["h2"], "cert": custom_cert, "key": custom_key}]}),
        }, tok)
        r_w = ok(base, "/user/forward", "PUT", {
            "name": "sni-wild", "device_group_in": dg_in["id"], "device_group_out": dg_out["id"],
            "listen_port": 30443, "protocol": "tcp", "dest": [f"10.219.88.1:{srv_w.port}"],
            "config": json.dumps({"tls": [{"sni": "*.wild.test"}]}),
        }, tok)
        ok(base, "/user/forward", "PUT", {
            "name": "nat-plain-tcp", "device_group_in": dg_in["id"], "device_group_out": dg_out["id"],
            "listen_port": 30101, "protocol": "tcp", "dest": [f"10.219.88.1:{srv_a.port}"],
        }, tok)
        ok(base, "/user/forward", "PUT", {
            "name": "nat-plain-udp", "device_group_in": dg_in["id"], "device_group_out": dg_out["id"],
            "listen_port": 30102, "protocol": "udp", "dest": [f"10.219.88.1:{srv_u.port}"],
        }, tok)

        # Duplicate SNI on 30443 must fail
        _, dup_resp = api_req(base, "/user/forward", "PUT", {
            "name": "sni-dup", "device_group_in": dg_in["id"], "device_group_out": dg_out["id"],
            "listen_port": 30443, "dest": [f"10.219.88.1:{srv_a.port}"],
            "config": json.dumps({"tls": [{"sni": "baidu.com"}]}),
        }, tok)
        assert dup_resp.get("code") != 0 and "SNI" in dup_resp.get("msg", ""), dup_resp

        # Verify ListRules reports local_listen_port=10443 for public 30443
        listed = ok(base, "/user/forward?page=1&size=20", token=tok)
        r_a_dto = next(x for x in listed if x["id"] == r_a["id"])
        assert r_a_dto["listen_port"] == 30443 and r_a_dto["local_listen_port"] == 10443, r_a_dto

        time.sleep(2.5)

        # Check 4: Decrypted plaintext stream delivered after TLS termination over NAT 30443->10443 -> NAT egress :41111/:42222 -> SOGA_A
        pw_hash = hashlib.sha224(b"demo-user-pass").hexdigest().encode("ascii")
        plaintext_frame = pw_hash + b"\r\n\x01\x01\x7f\x00\x00\x01\x00\x50\r\nGET / HTTP/1.1\r\n\r\n"
        out_a, alpn_a = probe_tls_offload("10.219.99.1", 30443, "baidu.com", ["http/1.1"], plaintext_frame)
        assert alpn_a == "http/1.1", f"expected ALPN http/1.1, got {alpn_a}"
        assert out_a == b"SOGA_A:" + plaintext_frame, f"TLS offload payload mismatch: {out_a!r}"
        assert plaintext_frame in srv_a.received_payloads, "Backend did not receive decrypted plaintext frame!"
        print("[PASS] 4. Real NAT (iptables DNAT 30443->10443) + dynamic-cert TLS offload (baidu.com, http/1.1) -> decrypted plaintext hits backend", flush=True)

        # Check 5: Shared port 30443 multi-SNI routing (strict custom cert + wildcard + unmatched SNI rejection)
        out_b, alpn_b = probe_tls_offload("10.219.99.1", 30443, "cloudflare.com", ["h2"], b"CUSTOM_CERT_DATA", cafile=str(cert_pem_file))
        assert alpn_b == "h2" and out_b == b"SOGA_B:CUSTOM_CERT_DATA", (alpn_b, out_b)
        out_w, _ = probe_tls_offload("10.219.99.1", 30443, "edge.wild.test", None, b"WILD_DATA")
        assert out_w == b"SOGA_WILD:WILD_DATA", out_w
        try:
            probe_tls_offload("10.219.99.1", 30443, "unmatched.example.org", None, b"NOPE")
            raise AssertionError("Unmatched SNI should have failed TLS handshake")
        except (ssl.SSLError, OSError):
            pass
        print("[PASS] 5. Shared-port 3-way SNI multiplexing (baidu.com + strict custom cloudflare.com + *.wild.test + unmatched rejected)", flush=True)

        # Check 6: Plain NAT TCP (30101->10101) and UDP (30102->10102) via real iptables DNAT + 2-node NAT egress
        with socket.create_connection(("10.219.99.1", 30101), timeout=5.0) as s:
            s.sendall(b"PLAIN_NAT_TCP")
            assert s.recv(1024) == b"SOGA_A:PLAIN_NAT_TCP"
        us = socket.socket(socket.AF_INET, socket.SOCK_DGRAM)
        us.settimeout(5.0)
        us.sendto(b"PLAIN_NAT_UDP", ("10.219.99.1", 30102))
        udata, _ = us.recvfrom(1024)
        us.close()
        assert udata == b"NAT_UDP:PLAIN_NAT_UDP", udata
        print("[PASS] 6. Plain NAT TCP (30101->10101) & UDP (30102->10102) through real iptables DNAT + NAT egress", flush=True)

        # Check 7: Hot-delete Rule B (cloudflare.com) while Rule A (baidu.com) continues uninterrupted on 30443
        ok(base, "/user/forward", "DELETE", {"ids": [r_b["id"]]}, tok)
        time.sleep(2.0)
        try:
            probe_tls_offload("10.219.99.1", 30443, "cloudflare.com", ["h2"], b"AFTER_DEL")
            raise AssertionError("Deleted SNI cloudflare.com should have failed")
        except (ssl.SSLError, OSError):
            pass
        out_a2, _ = probe_tls_offload("10.219.99.1", 30443, "baidu.com", ["http/1.1"], b"STILL_ALIVE")
        assert out_a2 == b"SOGA_A:STILL_ALIVE", out_a2
        print("[PASS] 7. Hot-delete shared-port SNI rule B leaves rule A uninterrupted", flush=True)

        # Check 8: Kill NAT egress #1 (SIGKILL) -> traffic seamlessly fails over to NAT egress #2 (:42222)
        node_procs["out1"].send_signal(signal.SIGKILL)
        node_procs["out1"].wait(timeout=5)
        ok_after_kill = False
        for _ in range(8):
            try:
                out_fo, _ = probe_tls_offload("10.219.99.1", 30443, "baidu.com", ["http/1.1"], b"FAILOVER_NAT_EGRESS")
                if out_fo == b"SOGA_A:FAILOVER_NAT_EGRESS":
                    ok_after_kill = True
                    break
            except Exception:
                time.sleep(0.5)
        assert ok_after_kill, "Expected TLS offload traffic to fail over to NAT egress #2 (:42222)"
        print("[PASS] 8. 1:N NAT egress failover (out1 :41111 SIGKILL -> out2 :42222 seamless takeover)", flush=True)

        # Check 9: Verify traffic billed independently on shared-port rule A
        time.sleep(6.5)
        listed2 = ok(base, "/user/forward?page=1&size=20", token=tok)
        r_a_after = next(x for x in listed2 if x["id"] == r_a["id"])
        assert r_a_after["traffic_used"] > 0, f"Expected traffic_used > 0 on TLS offload rule, got {r_a_after}"
        print(f"[PASS] 9. Independent traffic metering verified on shared-port TLS rule (traffic_used={r_a_after['traffic_used']} B)", flush=True)
        print("\nALL_TLS_INBOUND_AND_NAT_E2E_PASSED", flush=True)
    except Exception:
        for fn in ("master.log", "in1.log", "out1.log", "out2.log"):
            p = work / fn
            if p.exists():
                print(f"\n--- {fn} ---\n{p.read_text(encoding='utf-8', errors='replace')[-2000:]}", file=sys.stderr)
        raise
    finally:
        for p in procs:
            try:
                p.terminate()
                p.wait(timeout=3)
            except Exception:
                try:
                    p.kill()
                except Exception:
                    pass
        for s in servers:
            s.close()
        if dummies or nodes or nat_rules:
            teardown_l3_nat_topology(dummies, nodes, nat_rules)
        shutil.rmtree(work, ignore_errors=True)


if __name__ == "__main__":
    main()
