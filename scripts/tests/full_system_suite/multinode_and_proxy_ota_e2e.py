#!/usr/bin/env python3
"""
Self-contained Linux real-machine E2E regression for:
  Part 1: Reverse-Proxy HTTPS (Caddy/Nginx topology) + Installer OTA Contract +
          Untrusted X-Forwarded-Proto Spoofing Guard + Real Linux PTY Remote Terminal +
          Real RSA-4096 Signed OTA Upgrade Lifecycle
  Part 2: 5-Namespace 1:N Multi-Node (N:M Mesh) Data-Plane Acceptance:
          2 physical inbounds sharing 1 token + 2 physical outbounds sharing 1 token + 1 fallback
          (simultaneous rule sync, independent traffic metering aggregation, exact 3:1 TCP/UDP
          weighted routing, single-instance weight=0 drain, double-drain fallback takeover,
          and SIGKILL instant failover).

Requires: Linux root (for ip netns), python3 stdlib, openssl.
"""
import argparse
import base64
import hashlib
import json
import os
import pathlib
import select
import shutil
import socket
import ssl
import struct
import subprocess
import sys
import tempfile
import threading
import time
import urllib.error
import urllib.request

REPO_ROOT = pathlib.Path(__file__).resolve().parents[3]


def run(cmd, check=True, cwd=None):
    return subprocess.run(cmd, shell=isinstance(cmd, str), check=check, cwd=cwd, capture_output=True, text=True)


def free_port(host="127.0.0.1"):
    with socket.socket(socket.AF_INET, socket.SOCK_STREAM) as s:
        s.bind((host, 0))
        return s.getsockname()[1]


def wait_until(desc, fn, timeout=25.0, interval=0.35):
    deadline = time.time() + timeout
    last_err = None
    while time.time() < deadline:
        try:
            res = fn()
            if res:
                return res
        except Exception as e:
            last_err = e
        time.sleep(interval)
    raise RuntimeError(f"Timeout waiting for {desc}; last_err={last_err}")


def api(base_url, method, path, body=None, token=None, ctx=None):
    data = None if body is None else json.dumps(body).encode("utf-8")
    headers = {"Content-Type": "application/json"}
    if token:
        headers["Authorization"] = token
    req = urllib.request.Request(base_url + path, data=data, headers=headers, method=method)
    try:
        with urllib.request.urlopen(req, timeout=15, context=ctx) as resp:
            return resp.status, json.loads(resp.read().decode("utf-8"))
    except urllib.error.HTTPError as e:
        raw = e.read().decode("utf-8", errors="replace")
        raise RuntimeError(f"HTTP {e.code} {method} {path}: {raw}")


class TLSReverseProxy:
    """Minimal TLS-terminating HTTP/1.1 + WebSocket reverse proxy (models Caddy/Nginx)."""

    def __init__(self, listen_host, listen_port, backend_host, backend_port, cert_file, key_file):
        self.listen_host = listen_host
        self.listen_port = listen_port
        self.backend_host = backend_host
        self.backend_port = backend_port
        self.ssl_ctx = ssl.SSLContext(ssl.PROTOCOL_TLS_SERVER)
        self.ssl_ctx.load_cert_chain(cert_file, key_file)
        self.stop_evt = threading.Event()
        self.sock = None

    def start(self):
        raw = socket.socket(socket.AF_INET, socket.SOCK_STREAM)
        raw.setsockopt(socket.SOL_SOCKET, socket.SO_REUSEADDR, 1)
        raw.bind((self.listen_host, self.listen_port))
        raw.listen(128)
        raw.settimeout(0.5)
        self.sock = raw
        threading.Thread(target=self._accept_loop, daemon=True).start()

    def _accept_loop(self):
        while not self.stop_evt.is_set():
            try:
                client, _ = self.sock.accept()
            except socket.timeout:
                continue
            except OSError:
                break
            threading.Thread(target=self._handle, args=(client,), daemon=True).start()

    def _handle(self, raw_client):
        tls_client = None
        backend = None
        try:
            raw_client.settimeout(15.0)
            tls_client = self.ssl_ctx.wrap_socket(raw_client, server_side=True)
            # Read initial HTTP request head (enough for headers)
            buf = b""
            while b"\r\n\r\n" not in buf and len(buf) < 65536:
                chunk = tls_client.recv(4096)
                if not chunk:
                    return
                buf += chunk
            sep = buf.find(b"\r\n\r\n")
            if sep < 0:
                return
            head_bytes, rest = buf[:sep], buf[sep + 4:]
            lines = head_bytes.decode("latin1").split("\r\n")
            # Strip client-supplied X-Forwarded-Proto and inject trusted https
            filtered = [lines[0]]
            is_upgrade = False
            for ln in lines[1:]:
                low = ln.lower()
                if low.startswith("x-forwarded-proto:") or low.startswith("connection: keep-alive"):
                    continue
                if low.startswith("upgrade:") and "websocket" in low:
                    is_upgrade = True
                filtered.append(ln)
            filtered.append("X-Forwarded-Proto: https")
            if not is_upgrade:
                filtered.append("Connection: close")
            forwarded = ("\r\n".join(filtered) + "\r\n\r\n").encode("latin1") + rest

            backend = socket.create_connection((self.backend_host, self.backend_port), timeout=10.0)
            backend.sendall(forwarded)
            tls_client.settimeout(None)
            backend.settimeout(None)

            def pipe(src, dst):
                try:
                    while True:
                        d = src.recv(65536)
                        if not d:
                            break
                        dst.sendall(d)
                except Exception:
                    pass
                finally:
                    try:
                        dst.shutdown(socket.SHUT_WR)
                    except Exception:
                        pass

            t1 = threading.Thread(target=pipe, args=(tls_client, backend), daemon=True)
            t2 = threading.Thread(target=pipe, args=(backend, tls_client), daemon=True)
            t1.start()
            t2.start()
            t1.join()
            t2.join()
        except Exception:
            pass
        finally:
            for s in (tls_client, backend, raw_client):
                if s:
                    try:
                        s.close()
                    except Exception:
                        pass

    def close(self):
        self.stop_evt.set()
        if self.sock:
            try:
                self.sock.close()
            except Exception:
                pass


def ws_send_frame(sock, opcode, payload_bytes):
    mask = os.urandom(4)
    n = len(payload_bytes)
    if n < 126:
        head = bytes([0x80 | opcode, 0x80 | n])
    elif n < 65536:
        head = bytes([0x80 | opcode, 0x80 | 126]) + struct.pack("!H", n)
    else:
        head = bytes([0x80 | opcode, 0x80 | 127]) + struct.pack("!Q", n)
    masked = bytes(payload_bytes[i] ^ mask[i & 3] for i in range(n))
    sock.sendall(head + mask + masked)


def ws_recv_frame(sock, timeout=8.0):
    sock.settimeout(timeout)

    def read_exact(k):
        out = bytearray()
        while len(out) < k:
            chunk = sock.recv(k - len(out))
            if not chunk:
                raise EOFError("websocket closed")
            out.extend(chunk)
        return bytes(out)

    h = read_exact(2)
    opcode = h[0] & 0x0F
    masked = (h[1] & 0x80) != 0
    length = h[1] & 0x7F
    if length == 126:
        length = struct.unpack("!H", read_exact(2))[0]
    elif length == 127:
        length = struct.unpack("!Q", read_exact(8))[0]
    mask_key = read_exact(4) if masked else None
    data = read_exact(length)
    if mask_key:
        data = bytes(data[i] ^ mask_key[i & 3] for i in range(length))
    return opcode, data


def open_wss(host, port, path, origin, subprotocols, ssl_ctx, extra_headers=None, bind_host=None, use_tls=True):
    raw = socket.socket(socket.AF_INET, socket.SOCK_STREAM)
    raw.settimeout(10.0)
    if bind_host:
        raw.bind((bind_host, 0))
    raw.connect((host, port))
    sock = ssl_ctx.wrap_socket(raw, server_hostname=host) if use_tls else raw
    ws_key = base64.b64encode(os.urandom(16)).decode("ascii")
    hdrs = [
        f"GET {path} HTTP/1.1",
        f"Host: {host}:{port}",
        "Upgrade: websocket",
        "Connection: Upgrade",
        f"Sec-WebSocket-Key: {ws_key}",
        "Sec-WebSocket-Version: 13",
    ]
    if origin:
        hdrs.append(f"Origin: {origin}")
    if subprotocols:
        hdrs.append(f"Sec-WebSocket-Protocol: {', '.join(subprotocols)}")
    for k, v in (extra_headers or {}).items():
        hdrs.append(f"{k}: {v}")
    sock.sendall(("\r\n".join(hdrs) + "\r\n\r\n").encode("latin1"))
    resp = b""
    while b"\r\n\r\n" not in resp:
        chunk = sock.recv(4096)
        if not chunk:
            raise RuntimeError("WebSocket handshake EOF")
        resp += chunk
    status_line = resp.split(b"\r\n", 1)[0].decode("latin1")
    if "101" not in status_line:
        sock.close()
        raise RuntimeError(f"WebSocket handshake failed: {status_line}")
    return sock


def resolve_binaries(args, work_dir):
    if args.master_bin and args.node_bin:
        return args.master_bin, args.node_bin
    build_dir = os.environ.get("CONSOLE_TEST_BUILD_DIR")
    if build_dir:
        m = os.path.join(build_dir, "master")
        n = os.path.join(build_dir, "node")
        if os.path.isfile(m) and os.path.isfile(n):
            return m, n
    m = os.path.join(work_dir, "master")
    n = os.path.join(work_dir, "node")
    print("Building master and node binaries...", flush=True)
    run(["go", "build", "-o", m, "./cmd/master"], cwd=str(REPO_ROOT))
    run(["go", "build", "-o", n, "./cmd/node"], cwd=str(REPO_ROOT))
    return m, n


def verify_installer_scripts():
    scripts = [
        REPO_ROOT / "public" / "download" / "hyperrelay-install.sh",
        REPO_ROOT / "scripts" / "release" / "offline.sh",
    ]
    for p in scripts:
        if not p.is_file():
            continue
        run(["bash", "-n", str(p)])
        text = p.read_text(encoding="utf-8")
        assert "Environment=HYPERRELAY_REMOTE_UPDATE=${HYPERRELAY_REMOTE_UPDATE:-1}" in text, (
            f"{p} missing default HYPERRELAY_REMOTE_UPDATE=1"
        )
    print("[PASS] 1. Installer scripts (hyperrelay-install.sh & offline.sh) bash -n & default HYPERRELAY_REMOTE_UPDATE=1", flush=True)


def run_part1_reverse_proxy_ota_and_terminal(master_bin, node_bin, work_dir):
    print("\n=== PART 1: Reverse-Proxy HTTPS + Spoofing Guard + Real PTY Terminal + Real Signed OTA ===", flush=True)
    p1 = os.path.join(work_dir, "part1")
    dl_dir = os.path.join(p1, "public", "download")
    os.makedirs(dl_dir, exist_ok=True)
    os.makedirs(os.path.join(p1, "public", "console"), exist_ok=True)

    # Generate self-signed TLS cert with IP SAN 127.0.0.1 for TLS reverse proxy
    cert_path = os.path.join(p1, "proxy.crt")
    key_path = os.path.join(p1, "proxy.key")
    ext_path = os.path.join(p1, "san.cnf")
    with open(ext_path, "w") as f:
        f.write("[req]\ndistinguished_name=dn\nx509_extensions=v3_req\nprompt=no\n"
                "[dn]\nCN=127.0.0.1\n"
                "[v3_req]\nsubjectAltName=IP:127.0.0.1\n"
                "basicConstraints=critical,CA:TRUE\n"
                "keyUsage=critical,digitalSignature,keyEncipherment,keyCertSign\n")
    run(["openssl", "req", "-x509", "-newkey", "rsa:2048", "-nodes",
         "-keyout", key_path, "-out", cert_path, "-days", "2", "-config", ext_path])

    # Generate RSA-4096 signing keypair for OTA update verification
    sign_priv = os.path.join(p1, "sign.key")
    sign_pub = os.path.join(p1, "sign.pub")
    run(["openssl", "genrsa", "-out", sign_priv, "4096"])
    run(["openssl", "rsa", "-in", sign_priv, "-pubout", "-out", sign_pub])

    # Prepare two distinct signed versions of the real node binary (v1 and v2)
    arch = "arm64" if os.uname().machine in ("aarch64", "arm64") else "amd64"
    rel_name = f"node_linux_{arch}"
    node_exec = os.path.join(p1, "live_node")
    shutil.copy2(node_bin, node_exec)
    os.chmod(node_exec, 0o755)
    v1_sha = hashlib.sha256(open(node_exec, "rb").read()).hexdigest()

    v2_stage = os.path.join(p1, "node_v2")
    shutil.copy2(node_bin, v2_stage)
    with open(v2_stage, "ab") as f:
        f.write(b"\n#hyperrelay-ota-e2e-v2-marker\n")
    os.chmod(v2_stage, 0o755)
    v2_sha = hashlib.sha256(open(v2_stage, "rb").read()).hexdigest()
    assert v1_sha != v2_sha

    # Publish signed v2 release artifact in master public/download/
    rel_bin = os.path.join(dl_dir, rel_name)
    rel_sig = rel_bin + ".sig"
    shutil.copy2(v2_stage, rel_bin)
    run(["openssl", "dgst", "-sha256", "-sign", sign_priv, "-out", rel_sig, rel_bin])

    master_port = free_port("127.0.0.1")
    proxy_port = free_port("127.0.0.1")
    cfg_path = os.path.join(p1, "config.yml")
    with open(cfg_path, "w") as f:
        f.write(f"""listen: "0.0.0.0:{master_port}"
database-path: "sqlite3://{p1}/master.db"
html-path: "{p1}/public"
disable-queue: true
trusted-proxies:
  - "127.0.0.1"
tls-cert: ""
tls-key: ""
""")

    procs = []
    proxy = TLSReverseProxy("127.0.0.1", proxy_port, "127.0.0.1", master_port, cert_path, key_path)
    proxy_url = f"https://127.0.0.1:{proxy_port}"
    client_ssl = ssl.create_default_context(cafile=cert_path)
    spoof_sock = None
    term_ws = None
    stop_sup = threading.Event()
    sup_proc_holder = {"p": None, "restarts": 0}

    try:
        mlog = open(os.path.join(p1, "master.log"), "w")
        mp = subprocess.Popen([master_bin, "-config", cfg_path, "-admin-pass", "ProxyPass123!"], stdout=mlog, stderr=mlog)
        procs.append(mp)
        proxy.start()

        wait_until("reverse-proxy master ready", lambda: api(proxy_url, "GET", "/api/v1/system/info", ctx=client_ssl)[0] == 200)
        _, login = api(proxy_url, "POST", "/api/v1/auth/login", {"username": "admin", "password": "ProxyPass123!"}, ctx=client_ssl)
        jwt = login["data"]
        print(f"[PASS] 2. Master (plaintext + trusted-proxies=[127.0.0.1]) + TLS Reverse Proxy booted ({proxy_url})", flush=True)

        # Create 2 groups: spoof-check group + real reverse-proxy OTA/terminal group
        api(proxy_url, "PUT", "/api/v1/admin/devicegroup", {
            "name": "SpoofGuardIn", "type": "DeviceGroupType_Inbound", "port_range": "10000-20000", "down_sec": 30,
        }, jwt, client_ssl)
        api(proxy_url, "PUT", "/api/v1/admin/devicegroup", {
            "name": "ProxyOTAIn", "type": "DeviceGroupType_Inbound", "port_range": "10000-20000", "down_sec": 30,
        }, jwt, client_ssl)
        _, dgs = api(proxy_url, "GET", "/api/v1/admin/devicegroup", token=jwt, ctx=client_ssl)
        by_name = {g["name"]: g for g in dgs["data"]}
        spoof_dg = by_name["SpoofGuardIn"]
        ota_dg = by_name["ProxyOTAIn"]

        # Test 3: Untrusted IP (127.0.0.2, NOT in trusted-proxies=[127.0.0.1]) spoofing X-Forwarded-Proto: https -> MUST be denied
        spoof_sock = open_wss(
            "127.0.0.1", master_port, "/api/v1/client/ws",
            origin=None, subprotocols=None, ssl_ctx=None,
            extra_headers={"X-Forwarded-Proto": "https"},
            bind_host="127.0.0.2", use_tls=False,
        )
        # Generate a valid Ed25519 raw public key (32 bytes base64)
        ed_priv = os.path.join(p1, "ed.key")
        run(["openssl", "genpkey", "-algorithm", "ED25519", "-out", ed_priv])
        ed_der = subprocess.check_output(["openssl", "pkey", "-in", ed_priv, "-pubout", "-outform", "DER"])
        ed_pub_b64 = base64.b64encode(ed_der[-32:]).decode("ascii").rstrip("=")
        auth_msg = json.dumps({
            "type": "auth",
            "payload": {
                "token": spoof_dg["token"], "version": "e2e", "hostname": "spoof-host",
                "boot_id": os.urandom(16).hex(), "target_policy_version": 1,
                "security_version": 1, "policy_version": 1, "outbound_version": 1,
                "plan_version": 1, "plan_capabilities": ["rules-v1", "user-policy-v1", "outbound-policy-v1", "tunnel-auth-v1"],
                "traffic_version": 2, "traffic_stream": os.urandom(16).hex(),
                "tunnel_public_key": ed_pub_b64,
                "maintenance": {"terminal": True, "update": True, "arch": arch, "build": "0" * 64},
            },
        }).encode("utf-8")
        ws_send_frame(spoof_sock, 0x1, auth_msg)

        def spoof_online():
            _, st = api(proxy_url, "GET", "/api/v1/system/node/status", token=jwt, ctx=client_ssl)
            g = next((x for x in st["data"] if x["id"] == spoof_dg["id"]), None)
            return g if g and g.get("online") else None

        sg = wait_until("spoof node online", spoof_online, timeout=10)
        sv0 = sg["servers"][0]
        assert sv0["remote_update"] is False and sv0["remote_terminal"] is False, f"Spoofed header was trusted! {sv0}"
        spoof_sock.close()
        spoof_sock = None
        print("[PASS] 3. Untrusted source (127.0.0.2) spoofing X-Forwarded-Proto: https strictly denied remote_update & remote_terminal", flush=True)

        # Test 4: Launch real Linux node v1 under simulated systemd Restart=always supervisor via TLS Reverse Proxy
        node_state = os.path.join(p1, "node-state")
        os.makedirs(node_state, exist_ok=True)
        nlog_path = os.path.join(p1, "node.log")

        def node_supervisor():
            nenv = os.environ.copy()
            nenv["SSL_CERT_FILE"] = cert_path
            nenv["HYPERRELAY_RELEASE_PUBLIC_KEY"] = sign_pub
            nenv["HYPERRELAY_REMOTE_UPDATE"] = "1"
            nenv["HYPERRELAY_REMOTE_TERMINAL"] = "1"
            nenv["INVOCATION_ID"] = "e2e-systemd-unit-01"
            while not stop_sup.is_set():
                with open(nlog_path, "a") as lf:
                    p = subprocess.Popen(
                        [node_exec, "-u", proxy_url, "-t", ota_dg["token"], "-state-dir", node_state],
                        env=nenv, stdout=lf, stderr=lf,
                    )
                    sup_proc_holder["p"] = p
                    p.wait()
                if stop_sup.is_set():
                    break
                sup_proc_holder["restarts"] += 1
                time.sleep(0.3)

        sup_thread = threading.Thread(target=node_supervisor, daemon=True)
        sup_thread.start()

        def ota_node_ready():
            _, st = api(proxy_url, "GET", "/api/v1/system/node/status", token=jwt, ctx=client_ssl)
            g = next((x for x in st["data"] if x["id"] == ota_dg["id"]), None)
            if not g or not g.get("online"):
                return None
            sv = g["servers"][0]
            return sv if sv.get("remote_update") is True and sv.get("remote_terminal") is True else None

        ota_sv = wait_until("real node online via reverse proxy with remote_update & remote_terminal", ota_node_ready, timeout=20)
        handle = ota_sv["handle"]
        print(f"[PASS] 4. Real Linux node connected via TLS Reverse Proxy reports remote_update=true & remote_terminal=true ({handle})", flush=True)

        # Test 5: Real Reverse-Proxy Remote Terminal PTY WebSocket E2E
        _, term_resp = api(proxy_url, "POST", f"/api/v1/system/node/terminal/{handle}", {}, jwt, client_ssl)
        ticket = term_resp["data"]
        assert isinstance(ticket, str) and len(ticket) == 48, f"invalid terminal ticket: {term_resp}"
        term_ws = open_wss(
            "127.0.0.1", proxy_port, f"/api/v1/system/node/terminal_ws/{ticket}",
            origin=proxy_url,
            subprotocols=["hyperrelay-terminal", f"session.{jwt}"],
            ssl_ctx=client_ssl,
            use_tls=True,
        )
        time.sleep(0.4)
        ws_send_frame(term_ws, 0x2, b"echo REVERSE_PROXY_PTY_OK\n")
        pty_buf = ""
        deadline = time.time() + 10.0
        while time.time() < deadline and "REVERSE_PROXY_PTY_OK" not in pty_buf:
            op, data = ws_recv_frame(term_ws, timeout=5.0)
            if op in (0x1, 0x2):
                pty_buf += data.decode("utf-8", errors="replace")
            elif op == 0x9:  # Ping -> Pong
                ws_send_frame(term_ws, 0xA, data)
        assert "REVERSE_PROXY_PTY_OK" in pty_buf, f"PTY output missing marker: {pty_buf!r}"
        term_ws.close()
        term_ws = None
        print("[PASS] 5. Reverse-proxy HTTPS Remote Terminal PTY WebSocket executed command & returned live output", flush=True)

        # Test 6: Real Reverse-Proxy Signed OTA Upgrade E2E (v1 -> v2)
        _, upd_resp = api(proxy_url, "POST", "/api/v1/system/node/update", {"target": [handle]}, jwt, client_ssl)
        jobs = upd_resp["data"]
        assert len(jobs) == 1 and jobs[0]["state"] == "queued", f"unexpected update jobs: {upd_resp}"
        job_id = jobs[0]["id"]

        def ota_succeeded():
            _, j = api(proxy_url, "GET", f"/api/v1/system/node/update/{job_id}", token=jwt, ctx=client_ssl)
            state = j["data"]["state"]
            if state == "failed":
                raise RuntimeError(f"OTA job failed: {j['data']}")
            return j["data"] if state == "succeeded" else None

        done_job = wait_until("OTA update job succeeded", ota_succeeded, timeout=30)
        new_sha = hashlib.sha256(open(node_exec, "rb").read()).hexdigest()
        assert new_sha == v2_sha, f"Replaced binary SHA mismatch: got {new_sha} want {v2_sha}"
        assert os.path.isfile(node_exec + ".previous"), "Expected .previous backup file after OTA upgrade"
        assert sup_proc_holder["restarts"] >= 1, "Expected node process to restart during OTA"
        print(f"[PASS] 6. Reverse-proxy HTTPS Signed OTA Upgrade verified (v1 -> v2, .previous backup & state={done_job['state']})", flush=True)
    except Exception:
        print("\n--- PART 1 DIAGNOSTICS ---", flush=True)
        for fn in ("master.log", "node.log"):
            lp = os.path.join(p1, fn)
            if os.path.exists(lp):
                print(f"=== {fn} ===\n" + open(lp).read()[-2000:], flush=True)
        raise
    finally:
        stop_sup.set()
        if term_ws:
            try:
                term_ws.close()
            except Exception:
                pass
        if spoof_sock:
            try:
                spoof_sock.close()
            except Exception:
                pass
        if sup_proc_holder["p"]:
            try:
                sup_proc_holder["p"].kill()
            except Exception:
                pass
        proxy.close()
        for p in procs:
            try:
                p.terminate()
            except Exception:
                pass
        time.sleep(0.4)
        for p in procs:
            try:
                p.kill()
            except Exception:
                pass


class EchoRecorder:
    def __init__(self, bind_ip, port):
        self.bind_ip = bind_ip
        self.port = port
        self.lock = threading.Lock()
        self.tcp_peers = {}
        self.udp_peers = {}
        self.stop_evt = threading.Event()

    def reset_counts(self):
        with self.lock:
            self.tcp_peers.clear()
            self.udp_peers.clear()

    def snapshot(self):
        with self.lock:
            return dict(self.tcp_peers), dict(self.udp_peers)

    def start(self):
        self.tcp_sock = socket.socket(socket.AF_INET, socket.SOCK_STREAM)
        self.tcp_sock.setsockopt(socket.SOL_SOCKET, socket.SO_REUSEADDR, 1)
        self.tcp_sock.bind((self.bind_ip, self.port))
        self.tcp_sock.listen(128)
        self.tcp_sock.settimeout(0.5)

        self.udp_sock = socket.socket(socket.AF_INET, socket.SOCK_DGRAM)
        self.udp_sock.setsockopt(socket.SOL_SOCKET, socket.SO_REUSEADDR, 1)
        self.udp_sock.bind((self.bind_ip, self.port))
        self.udp_sock.settimeout(0.5)

        threading.Thread(target=self._tcp_loop, daemon=True).start()
        threading.Thread(target=self._udp_loop, daemon=True).start()

    def _tcp_loop(self):
        while not self.stop_evt.is_set():
            try:
                conn, addr = self.tcp_sock.accept()
            except socket.timeout:
                continue
            except OSError:
                break
            with self.lock:
                self.tcp_peers[addr[0]] = self.tcp_peers.get(addr[0], 0) + 1
            threading.Thread(target=self._handle_tcp, args=(conn,), daemon=True).start()

    def _handle_tcp(self, conn):
        try:
            conn.settimeout(5.0)
            while True:
                data = conn.recv(65536)
                if not data:
                    break
                conn.sendall(data)
        except Exception:
            pass
        finally:
            try:
                conn.close()
            except Exception:
                pass

    def _udp_loop(self):
        while not self.stop_evt.is_set():
            try:
                data, addr = self.udp_sock.recvfrom(65535)
            except socket.timeout:
                continue
            except OSError:
                break
            with self.lock:
                self.udp_peers[addr[0]] = self.udp_peers.get(addr[0], 0) + 1
            try:
                self.udp_sock.sendto(data, addr)
            except Exception:
                pass

    def close(self):
        self.stop_evt.set()
        for s in (self.tcp_sock, self.udp_sock):
            try:
                s.close()
            except Exception:
                pass


def tcp_echo(host, port, payload):
    with socket.create_connection((host, port), timeout=5.0) as s:
        s.settimeout(5.0)
        s.sendall(payload)
        got = bytearray()
        while len(got) < len(payload):
            chunk = s.recv(len(payload) - len(got))
            if not chunk:
                raise RuntimeError(f"EOF after {len(got)}/{len(payload)} bytes from {host}:{port}")
            got.extend(chunk)
        if bytes(got) != payload:
            raise RuntimeError(f"TCP echo mismatch from {host}:{port}")


def udp_echo(host, port, payload):
    with socket.socket(socket.AF_INET, socket.SOCK_DGRAM) as s:
        s.settimeout(5.0)
        s.sendto(payload, (host, port))
        data, _ = s.recvfrom(65535)
        if data != payload:
            raise RuntimeError(f"UDP echo mismatch from {host}:{port}")


def run_part2_multinode_mesh(master_bin, node_bin, work_dir):
    print("\n=== PART 2: 5-Namespace 1:N Multi-Node (N:M Mesh) Live Data-Plane Acceptance ===", flush=True)
    p2 = os.path.join(work_dir, "part2")
    os.makedirs(p2, exist_ok=True)
    master_host = "10.99.0.1"
    echo_host = "10.99.0.99"
    master_port = 18992
    echo_port = 29992
    listen_port = 15082
    master_url = f"http://{master_host}:{master_port}"

    namespaces = ("ns-in1", "ns-in2", "ns-out1", "ns-out2", "ns-fb1")
    veths = ("v-in1", "v-in2", "v-out1", "v-out2", "v-fb1")
    procs = []

    def cleanup_netns():
        for p in procs:
            try:
                p.terminate()
            except Exception:
                pass
        time.sleep(0.4)
        for p in procs:
            try:
                p.kill()
            except Exception:
                pass
        for ns in namespaces:
            run(f"ip netns del {ns} 2>/dev/null || true", check=False)
        for v in veths:
            run(f"ip link del {v} 2>/dev/null || true", check=False)
        run("ip link del br-hrtest 2>/dev/null || true", check=False)

    cleanup_netns()
    run("ip link add br-hrtest type bridge")
    run("ip addr add 10.99.0.1/24 dev br-hrtest")
    run("ip addr add 10.99.0.99/24 dev br-hrtest")
    run("ip link set br-hrtest up")
    specs = [
        ("ns-in1", "v-in1", "p-in1", "10.99.0.11/24"),
        ("ns-in2", "v-in2", "p-in2", "10.99.0.12/24"),
        ("ns-out1", "v-out1", "p-out1", "10.99.0.21/24"),
        ("ns-out2", "v-out2", "p-out2", "10.99.0.22/24"),
        ("ns-fb1", "v-fb1", "p-fb1", "10.99.0.23/24"),
    ]
    for ns, hv, pv, cidr in specs:
        run(f"ip netns add {ns}")
        run(f"ip link add {hv} type veth peer name {pv}")
        run(f"ip link set {hv} master br-hrtest")
        run(f"ip link set {hv} up")
        run(f"ip link set {pv} netns {ns}")
        run(f"ip netns exec {ns} ip link set lo up")
        run(f"ip netns exec {ns} ip addr add {cidr} dev {pv}")
        run(f"ip netns exec {ns} ip link set {pv} up")
        run(f"ip netns exec {ns} ip route add default via 10.99.0.1")

    echo = EchoRecorder(echo_host, echo_port)
    echo.start()
    try:
        cfg_path = os.path.join(p2, "config.yml")
        with open(cfg_path, "w") as f:
            f.write(f"""listen: "{master_host}:{master_port}"
database-path: "sqlite3://{p2}/master.db"
disable-queue: true
""")
        mlog = open(os.path.join(p2, "master.log"), "w")
        mp = subprocess.Popen([master_bin, "-config", cfg_path, "-admin-pass", "MeshPass123!"], stdout=mlog, stderr=mlog)
        procs.append(mp)

        wait_until("mesh master ready", lambda: api(master_url, "GET", "/api/v1/system/info")[0] == 200)
        _, login = api(master_url, "POST", "/api/v1/auth/login", {"username": "admin", "password": "MeshPass123!"})
        jwt = login["data"]

        api(master_url, "PUT", "/api/v1/admin/devicegroup", {
            "name": "MultiFB", "type": "DeviceGroupType_OutboundBySite", "connect_host": "",
            "config": json.dumps({"protocol": "tls_simple"}), "enable_for_gid": [1], "down_sec": 30,
        }, jwt)
        api(master_url, "PUT", "/api/v1/admin/devicegroup", {
            "name": "MultiOut", "type": "DeviceGroupType_OutboundBySite", "connect_host": "",
            "config": json.dumps({"protocol": "tls_simple"}), "enable_for_gid": [1], "down_sec": 30,
        }, jwt)
        api(master_url, "PUT", "/api/v1/admin/devicegroup", {
            "name": "MultiIn", "type": "DeviceGroupType_Inbound", "connect_host": "10.99.0.11",
            "port_range": "10000-20000", "config": json.dumps({"protocol": "tls_simple"}),
            "enable_for_gid": [1], "down_sec": 30,
        }, jwt)
        _, dg_list = api(master_url, "GET", "/api/v1/admin/devicegroup", token=jwt)
        by_name = {g["name"]: g for g in dg_list["data"]}
        in_dg, out_dg, fb_dg = by_name["MultiIn"], by_name["MultiOut"], by_name["MultiFB"]

        api(master_url, "POST", f"/api/v1/admin/devicegroup/{out_dg['id']}", {
            "name": "MultiOut", "type": "DeviceGroupType_OutboundBySite", "connect_host": "",
            "fallback_group": fb_dg["id"], "config": json.dumps({"protocol": "tls_simple"}),
            "enable_for_gid": [1], "down_sec": 30,
        }, jwt)

        def spawn_node(name, ns, token, is_out=False):
            st_dir = os.path.join(p2, f"state-{name}")
            os.makedirs(st_dir, exist_ok=True)
            lf = open(os.path.join(p2, f"{name}.log"), "w")
            cmd = [
                "ip", "netns", "exec", ns, node_bin,
                "-u", master_url, "-t", token, "-state-dir", st_dir,
                "-trust-private-network", "-allow-targets", f"{echo_host}/32",
            ]
            if is_out:
                cmd += ["-o", "-ws-port", "28888"]
            p = subprocess.Popen(cmd, stdout=lf, stderr=lf)
            procs.append(p)
            return p

        spawn_node("in1", "ns-in1", in_dg["token"])
        spawn_node("in2", "ns-in2", in_dg["token"])
        out1_p = spawn_node("out1", "ns-out1", out_dg["token"], is_out=True)
        spawn_node("out2", "ns-out2", out_dg["token"], is_out=True)
        spawn_node("fb1", "ns-fb1", fb_dg["token"], is_out=True)

        def counts_ok():
            _, dgs = api(master_url, "GET", "/api/v1/admin/devicegroup", token=jwt)
            m = {g["name"]: g["display_num"] for g in dgs["data"]}
            return m.get("MultiIn") == 2 and m.get("MultiOut") == 2 and m.get("MultiFB") == 1

        wait_until("5 multi-node instances online", counts_ok, timeout=20)
        _, st = api(master_url, "GET", "/api/v1/system/node/status", token=jwt)
        by_gid = {g["id"]: g for g in st["data"]}
        out_by_ip = {s["ip4"]: s for s in by_gid[out_dg["id"]]["servers"]}
        h_out1, h_out2 = out_by_ip["10.99.0.21"]["handle"], out_by_ip["10.99.0.22"]["handle"]
        print(f"[PASS] 7. 5-namespace 1:N mounting verified (MultiIn=2, MultiOut=2 [{h_out1}, {h_out2}], MultiFB=1)", flush=True)

        api(master_url, "PUT", f"/api/v1/system/node/weight/{out_dg['id']}/{h_out1}", {"value": 3}, jwt)
        api(master_url, "PUT", f"/api/v1/system/node/weight/{out_dg['id']}/{h_out2}", {"value": 1}, jwt)
        _, st = api(master_url, "GET", "/api/v1/system/node/status", token=jwt)
        out_w = {s["ip4"]: s["weight"] for s in {g["id"]: g for g in st["data"]}[out_dg["id"]]["servers"]}
        assert out_w == {"10.99.0.21": 3, "10.99.0.22": 1}, out_w
        print(f"[PASS] 8. Per-instance weights (3:1) set & verified independently: {out_w}", flush=True)

        api(master_url, "POST", "/api/v1/user/forward", {
            "name": "multi-node-rule", "listen_port": listen_port,
            "device_group_in": in_dg["id"], "device_group_out": out_dg["id"],
            "config": json.dumps({"dest": [f"{echo_host}:{echo_port}"], "protocol": "all", "dest_policy": "round"}),
        }, jwt)

        def all_applied():
            for gid in (in_dg["id"], out_dg["id"]):
                _, rs = api(master_url, "GET", f"/api/v1/admin/devicegroup/{gid}/rule_status", token=jwt)
                insts = rs["data"].get("instances") or []
                if len(insts) != 2 or not all(i.get("plan_phase") == "applied" and not i.get("pending") for i in insts):
                    return False
            return True

        wait_until("both inbound and outbound instances applied rule", all_applied, timeout=20)
        print("[PASS] 9. Simultaneous inbound rule sync applied on BOTH physical inbound instances (instances[] verified)", flush=True)

        echo.reset_counts()
        payload = os.urandom(4096)
        for i in range(12):
            tcp_echo("10.99.0.11", listen_port, payload)
            tcp_echo("10.99.0.12", listen_port, payload)
        for i in range(8):
            udp_echo("10.99.0.11", listen_port, f"u1-{i:02d}".encode() + b"X" * 128)
            udp_echo("10.99.0.12", listen_port, f"u2-{i:02d}".encode() + b"Y" * 128)
        tcp_hits, udp_hits = echo.snapshot()
        assert tcp_hits == {"10.99.0.21": 18, "10.99.0.22": 6}, tcp_hits
        assert udp_hits == {"10.99.0.21": 12, "10.99.0.22": 4}, udp_hits
        print(f"[PASS] 10. Both inbounds forwarded TCP+UDP simultaneously with EXACT 3:1 outbound weighted ratio (TCP={tcp_hits}, UDP={udp_hits})", flush=True)

        expected_min = 24 * 4096 * 2
        def traffic_sum():
            _, flist = api(master_url, "GET", "/api/v1/user/forward", token=jwt)
            r = next(x for x in flist["data"] if x["name"] == "multi-node-rule")
            return r["traffic_used"] if r["traffic_used"] >= expected_min else None

        total_bytes = wait_until("multi-node traffic aggregated", traffic_sum, timeout=15)
        print(f"[PASS] 11. Independent per-instance traffic metering aggregated cleanly: {total_bytes} bytes (>= {expected_min})", flush=True)

        api(master_url, "PUT", f"/api/v1/system/node/weight/{out_dg['id']}/{h_out1}", {"value": 0}, jwt)
        time.sleep(2.0)
        wait_until("drain1 applied", all_applied, timeout=15)
        echo.reset_counts()
        for _ in range(4):
            tcp_echo("10.99.0.11", listen_port, b"drain1-a")
            tcp_echo("10.99.0.12", listen_port, b"drain1-b")
        for _ in range(2):
            udp_echo("10.99.0.11", listen_port, b"udrain1-a")
            udp_echo("10.99.0.12", listen_port, b"udrain1-b")
        tcp_hits, udp_hits = echo.snapshot()
        assert tcp_hits == {"10.99.0.22": 8} and udp_hits == {"10.99.0.22": 4}, (tcp_hits, udp_hits)
        print(f"[PASS] 12. Single-instance weight=0 drain routed 100% to surviving sibling (TCP={tcp_hits}, UDP={udp_hits})", flush=True)

        api(master_url, "PUT", f"/api/v1/system/node/weight/{out_dg['id']}/{h_out2}", {"value": 0}, jwt)
        time.sleep(2.0)
        wait_until("fallback applied", all_applied, timeout=15)
        echo.reset_counts()
        for _ in range(3):
            tcp_echo("10.99.0.11", listen_port, b"fb-a")
            tcp_echo("10.99.0.12", listen_port, b"fb-b")
        for _ in range(2):
            udp_echo("10.99.0.11", listen_port, b"ufb-a")
            udp_echo("10.99.0.12", listen_port, b"ufb-b")
        tcp_hits, udp_hits = echo.snapshot()
        assert tcp_hits == {"10.99.0.23": 6} and udp_hits == {"10.99.0.23": 4}, (tcp_hits, udp_hits)
        print(f"[PASS] 13. Double weight=0 drain automatically failed over TCP+UDP 100% to fallback_group (TCP={tcp_hits}, UDP={udp_hits})", flush=True)

        api(master_url, "PUT", f"/api/v1/system/node/weight/{out_dg['id']}/{h_out1}", {"value": 1}, jwt)
        api(master_url, "PUT", f"/api/v1/system/node/weight/{out_dg['id']}/{h_out2}", {"value": 1}, jwt)
        time.sleep(2.0)
        wait_until("1:1 restored", all_applied, timeout=15)
        echo.reset_counts()
        for _ in range(4):
            tcp_echo("10.99.0.11", listen_port, b"both-live")
        tcp_hits, _ = echo.snapshot()
        assert tcp_hits == {"10.99.0.21": 2, "10.99.0.22": 2}, tcp_hits

        out1_p.kill()
        out1_p.wait()
        time.sleep(0.2)
        echo.reset_counts()
        for _ in range(6):
            tcp_echo("10.99.0.11", listen_port, b"crash-failover")
        tcp_hits, _ = echo.snapshot()
        assert tcp_hits == {"10.99.0.22": 6}, tcp_hits
        print(f"[PASS] 14. Hard SIGKILL crash of out1 -> instant zero-error failover to out2 ({tcp_hits})", flush=True)
    except Exception:
        print("\n--- PART 2 DIAGNOSTICS ---", flush=True)
        for fn in ("master.log", "in1.log", "in2.log", "out1.log", "out2.log", "fb1.log"):
            lp = os.path.join(p2, fn)
            if os.path.exists(lp):
                print(f"=== {fn} ===\n" + open(lp).read()[-1500:], flush=True)
        raise
    finally:
        echo.close()
        cleanup_netns()


def main():
    if os.name != "posix" or os.uname().sysname != "Linux":
        raise SystemExit("This E2E regression requires Linux.")
    if os.geteuid() != 0:
        raise SystemExit("This E2E regression requires root privileges (ip netns).")

    parser = argparse.ArgumentParser()
    parser.add_argument("--master-bin", default="")
    parser.add_argument("--node-bin", default="")
    args = parser.parse_args()

    work_dir = tempfile.mkdtemp(prefix="hr-multinode-proxy-ota-")
    try:
        master_bin, node_bin = resolve_binaries(args, work_dir)
        verify_installer_scripts()
        run_part1_reverse_proxy_ota_and_terminal(master_bin, node_bin, work_dir)
        run_part2_multinode_mesh(master_bin, node_bin, work_dir)
        print("\nALL_MULTINODE_AND_PROXY_OTA_E2E_PASSED", flush=True)
    finally:
        shutil.rmtree(work_dir, ignore_errors=True)


if __name__ == "__main__":
    main()
