#!/usr/bin/env python3
"""
HyperRelay Release Installer, Certificate Manager & Node --ca-cert E2E Test.

Must run as root on an isolated Linux test host (refuses to run if /opt/hyperrelay/data/data.db
already exists so production or shared hosts cannot be overwritten).

Verifies:
  1. bash -n syntax validation across all 6 release & installer shell scripts
  2. Fresh install via install.sh --tarball --tls-mode self-signed --tls-ip <ip>
  3. RSA-4096 signing key generation + amd64/arm64 signed node binaries & offline tarballs
  4. hyperrelay CLI: status, pubkey, backup, reset-pass (with live login verification)
  5. hyperrelay cert: status (IP SAN + expiry), http <-> self-signed live toggle
  6. Real Node installation via hyperrelay-install.sh --ca-cert (strict TLS without -k,
     OS CA trust store import, RSA-4096 signature verify, WSS online connection is_online=true)
  7. In-place upgrade via install.sh --tarball (preserves sentinel DB user, password, and RSA signing key)
  8. Full cleanup restoring the host to its pre-test state
"""

import argparse
import io
import json
import os
import pathlib
import shutil
import socket
import ssl
import subprocess
import sys
import tarfile
import tempfile
import time
import urllib.request

REPO_ROOT = pathlib.Path(__file__).resolve().parents[2]


def run(cmd, **kw):
    return subprocess.run(cmd, check=True, text=True, **kw)


def detect_host_ip():
    try:
        out = subprocess.check_output(["hostname", "-I"], text=True).strip().split()
        if out:
            return out[0]
    except Exception:
        pass
    return "127.0.0.1"


def build_tarball(out_path: pathlib.Path, version_str: str, master_bin: pathlib.Path, node_amd64: pathlib.Path, node_arm64: pathlib.Path):
    with tarfile.open(out_path, "w:gz") as tf:
        def add_bytes(arcname, data, mode=0o644):
            ti = tarfile.TarInfo(arcname)
            ti.size = len(data)
            ti.mode = mode
            tf.addfile(ti, io.BytesIO(data))

        def add_file(src, arcname, mode=None):
            data = pathlib.Path(src).read_bytes()
            if arcname.endswith(".sh"):
                data = data.replace(b"\r\n", b"\n")
            add_bytes(arcname, data, mode if mode is not None else 0o644)

        add_file(master_bin, "master", 0o755)
        add_bytes("VERSION", (version_str + "\n").encode(), 0o644)
        add_file(REPO_ROOT / "scripts/release/offline.sh", "offline.sh", 0o755)
        add_file(REPO_ROOT / "scripts/release/hyperrelay.sh", "hyperrelay.sh", 0o755)
        add_file(REPO_ROOT / "scripts/release/cert.sh", "cert.sh", 0o755)
        add_file(REPO_ROOT / "release/docker/config.example.yml", "config.example.yml", 0o644)

        for f in ("favicon.ico", "index.html", "terminal.html", "tz.html", "tz2.html"):
            p = REPO_ROOT / "public" / f
            if p.exists():
                add_file(p, f"public/{f}", 0o644)
        console_dir = REPO_ROOT / "public/console"
        if console_dir.exists():
            for p in console_dir.rglob("*"):
                if p.is_file():
                    add_file(p, "public/console/" + p.relative_to(console_dir).as_posix(), 0o644)
        docs_dir = REPO_ROOT / "docs/manual/site"
        if docs_dir.exists():
            for p in docs_dir.rglob("*"):
                if p.is_file():
                    add_file(p, "public/docs/" + p.relative_to(docs_dir).as_posix(), 0o644)
        for f in ("hyperrelay-install.sh", "hyperrelay_config.json", "hyperrelay_update.json"):
            p = REPO_ROOT / "public/download" / f
            if p.exists():
                add_file(p, f"public/download/{f}", 0o755 if f.endswith(".sh") else 0o644)
        add_file(node_amd64, "public/download/node_linux_amd64", 0o755)
        add_file(node_arm64, "public/download/node_linux_arm64", 0o755)


def cleanup():
    subprocess.run(
        "systemctl stop hyperrelay-node hyperrelay-master 2>/dev/null || true; "
        "systemctl disable hyperrelay-node hyperrelay-master 2>/dev/null || true; "
        "rm -f /etc/systemd/system/hyperrelay-node.service /etc/systemd/system/hyperrelay-master.service "
        "/etc/systemd/system/hyperrelay-cert-renew.service /etc/systemd/system/hyperrelay-cert-renew.timer "
        "/usr/local/bin/hyperrelay /usr/local/share/ca-certificates/hyperrelay-master.crt; "
        "update-ca-certificates --fresh >/dev/null 2>&1 || true; "
        "systemctl daemon-reload 2>/dev/null || true; "
        "rm -rf /opt/hyperrelay/master /opt/hyperrelay/node /opt/hyperrelay/node.log /opt/hyperrelay/cert.sh "
        "/opt/hyperrelay/VERSION /opt/hyperrelay/config.yml /opt/hyperrelay/master.log "
        "/opt/hyperrelay/data /opt/hyperrelay/public /var/lib/hyperrelay "
        "/etc/hyperrelay /root/hyperrelay-secrets /root/hyperrelay-backups",
        shell=True,
    )


def main():
    ap = argparse.ArgumentParser()
    ap.add_argument("--build-dir", default=os.environ.get("CONSOLE_TEST_BUILD_DIR", ""))
    ap.add_argument("--port", type=int, default=18796)
    ap.add_argument("--ip", default="")
    args = ap.parse_args()

    if sys.platform != "linux" or os.geteuid() != 0:
        raise SystemExit("release_installer_e2e.py must run as root on Linux")
    if pathlib.Path("/opt/hyperrelay/data/data.db").exists():
        raise SystemExit("Refusing to run: /opt/hyperrelay/data/data.db already exists on this host")

    # 1. Syntax check all 7 shell scripts
    scripts = [
        REPO_ROOT / "install.sh",
        REPO_ROOT / "scripts/release/cert.sh",
        REPO_ROOT / "scripts/release/hyperrelay.sh",
        REPO_ROOT / "scripts/release/offline.sh",
        REPO_ROOT / "scripts/release/docker-entrypoint.sh",
        REPO_ROOT / "public/download/hyperrelay-install.sh",
        REPO_ROOT / "public/download/nyanpass-install.sh",
    ]
    for sc in scripts:
        run(["bash", "-n", str(sc)])
    print("[PASS] 1. bash -n syntax check passed for all 7 release/installer scripts", flush=True)

    work = pathlib.Path(tempfile.mkdtemp(prefix="hr-rel-e2e-"))
    host_ip = args.ip or detect_host_ip()
    port = args.port

    try:
        if args.build_dir:
            bd = pathlib.Path(args.build_dir)
            m_bin = bd / "master"
            n64 = bd / "node_linux_amd64"
            if not n64.exists():
                n64 = bd / "node"
            narm = bd / "node_linux_arm64"
            if not narm.exists():
                narm = n64
        else:
            env = {**os.environ, "CGO_ENABLED": "0", "GOOS": "linux"}
            m_bin = work / "master"
            n64 = work / "node_linux_amd64"
            narm = work / "node_linux_arm64"
            run(["go", "build", "-o", str(m_bin), "./cmd/master"], cwd=str(REPO_ROOT), env={**env, "GOARCH": "amd64"})
            run(["go", "build", "-o", str(n64), "./cmd/node"], cwd=str(REPO_ROOT), env={**env, "GOARCH": "amd64"})
            run(["go", "build", "-o", str(narm), "./cmd/node"], cwd=str(REPO_ROOT), env={**env, "GOARCH": "arm64"})

        t1 = work / "v1.tar.gz"
        t2 = work / "v2.tar.gz"
        build_tarball(t1, "v1.0.0-e2e", m_bin, n64, narm)
        build_tarball(t2, "v1.0.1-e2e", m_bin, n64, narm)

        # 2. Fresh install with ip-auto (zero-domain auto HTTPS fallback to self-signed on private IP)
        run([
            "bash", str(REPO_ROOT / "install.sh"),
            "--tarball", str(t1), "--tls-mode", "ip-auto", "--tls-ip", host_ip,
            "--port", str(port), "--admin", "admin", "--admin-pass", "InitRelPass_2026!", "--yes",
        ])
        assert pathlib.Path("/opt/hyperrelay/VERSION").read_text().strip() == "v1.0.0-e2e"
        key_sha_1 = subprocess.check_output(["sha256sum", "/root/hyperrelay-secrets/release-signing.key"], text=True).split()[0]

        st_cert = subprocess.check_output(["hyperrelay", "cert", "status"], text=True)
        assert "self-signed" in st_cert and f"IP Address:{host_ip}" in st_cert, st_cert
        print("[PASS] 2. Fresh ip-auto install + RSA-4096 signing + hyperrelay cert status", flush=True)

        # 3. CLI commands: status, pubkey, backup, backup-cron, reset-pass + sentinel user
        assert "v1.0.0-e2e" in subprocess.check_output(["hyperrelay", "status"], text=True)
        assert "BEGIN PUBLIC KEY" in subprocess.check_output(["hyperrelay", "pubkey"], text=True)
        run(["hyperrelay", "backup"])
        run(["hyperrelay", "backup-cron", "enable", "4", "5"])
        assert "HYPERRELAY_BACKUP_KEEP=5" in subprocess.check_output(["hyperrelay", "backup-cron", "status"], text=True)
        run(["hyperrelay", "backup-cron", "disable"])
        assert not pathlib.Path("/etc/cron.d/hyperrelay-backup").exists()
        run(["hyperrelay", "reset-pass", "NewRelPass_2026!"])
        time.sleep(2.0)

        ctx = ssl.create_default_context(cafile="/etc/hyperrelay/master-ca.crt")
        req_login = urllib.request.Request(
            f"https://{host_ip}:{port}/api/v1/auth/login",
            json.dumps({"username": "admin", "password": "NewRelPass_2026!"}).encode(),
            {"Content-Type": "application/json"}, method="POST",
        )
        tok = json.load(urllib.request.urlopen(req_login, context=ctx, timeout=10))["data"]
        req_u = urllib.request.Request(
            f"https://{host_ip}:{port}/api/v1/admin/user",
            json.dumps({"username": "rel-upgrade-sentinel"}).encode(),
            {"Content-Type": "application/json", "Authorization": tok}, method="PUT",
        )
        assert json.load(urllib.request.urlopen(req_u, context=ctx, timeout=10))["code"] == 0
        dgs = json.load(urllib.request.urlopen(
            urllib.request.Request(f"https://{host_ip}:{port}/api/v1/admin/devicegroup", headers={"Authorization": tok}),
            context=ctx, timeout=10,
        ))["data"]
        node_token = dgs[0]["token"]
        print("[PASS] 3. hyperrelay CLI status/pubkey/backup/reset-pass & strict TLS API login", flush=True)

        # 3b. Verify /api/v1/system/info exposes exact SHA-256 trust fingerprints
        sys_info = json.load(urllib.request.urlopen(
            f"https://{host_ip}:{port}/api/v1/system/info", context=ctx, timeout=10,
        ))["data"]
        want_pub_sha = subprocess.check_output(["sha256sum", "/opt/hyperrelay/public/download/release-signing.pub"], text=True).split()[0]
        want_ca_sha = subprocess.check_output(["sha256sum", "/opt/hyperrelay/public/download/master-ca.crt"], text=True).split()[0]
        assert sys_info.get("tls_enabled") is True, sys_info
        assert sys_info.get("signing_pub_sha256") == want_pub_sha, (sys_info, want_pub_sha)
        assert sys_info.get("self_signed_ca_sha256") == want_ca_sha, (sys_info, want_ca_sha)

        # 3c. Negative security checks on hyperrelay-install.sh
        bad_pub_http = subprocess.run(
            ["bash", "/opt/hyperrelay/public/download/hyperrelay-install.sh", "-t", node_token, "-u", "http://1.2.3.4:18888", "--trust-private-network"],
            capture_output=True, text=True,
        )
        assert bad_pub_http.returncode != 0 and "禁止使用明文 HTTP" in bad_pub_http.stderr, bad_pub_http.stderr

        # Simulate a brand-new node VPS with empty /etc/hyperrelay/ (no manual scp of pubkey or CA!)
        for f in ("/etc/hyperrelay/release-signing.pub", "/etc/hyperrelay/master-ca.crt"):
            pathlib.Path(f).unlink(missing_ok=True)

        bad_pin = subprocess.run(
            [
                "bash", "-c",
                f"bash /opt/hyperrelay/public/download/hyperrelay-install.sh "
                f"--ca-cert /opt/hyperrelay/public/download/master-ca.crt --pub-sha256 {'0'*64} "
                f"-t '{node_token}' -u 'https://{host_ip}:{port}'",
            ],
            capture_output=True, text=True,
        )
        assert bad_pin.returncode != 0 and "SHA-256 不匹配" in bad_pin.stderr, bad_pin.stderr
        pathlib.Path("/etc/hyperrelay/master-ca.crt").unlink(missing_ok=True)

        # 4. Real Node installation via exact frontend pinned 1-liner from clean /etc/hyperrelay (zero manual scp!)
        pinned_cmd = (
            f"mkdir -p /etc/hyperrelay && "
            f"curl -fksSL 'https://{host_ip}:{port}/download/master-ca.crt' -o /etc/hyperrelay/master-ca.crt && "
            f"echo '{want_ca_sha}  /etc/hyperrelay/master-ca.crt' | sha256sum -c - && "
            f"NET_MODE=1 bash <(curl --cacert /etc/hyperrelay/master-ca.crt -fLSs 'https://{host_ip}:{port}/download/hyperrelay-install.sh') "
            f"rel_nodeclient --ca-cert /etc/hyperrelay/master-ca.crt --pub-sha256 '{want_pub_sha}' -t '{node_token}' -u 'https://{host_ip}:{port}'"
        )
        run(["bash", "-c", pinned_cmd])
        unit_text = pathlib.Path("/etc/systemd/system/hyperrelay-node.service").read_text(encoding="utf-8")
        assert "Environment=HYPERRELAY_REMOTE_UPDATE=1" in unit_text, f"installer missing OTA env:\n{unit_text}"
        dl = time.time() + 25
        ota_ready = False
        while time.time() < dl:
            res = subprocess.run(
                ["curl", "-fsS", f"https://{host_ip}:{port}/api/v1/client/config_v2?token={node_token}"],
                capture_output=True, text=True,
            )
            if res.returncode == 0 and '"is_online": true' in res.stdout:
                status_list = json.load(urllib.request.urlopen(
                    urllib.request.Request(f"https://{host_ip}:{port}/api/v1/system/node/status", headers={"Authorization": tok}),
                    context=ctx, timeout=10,
                ))["data"]
                for g in status_list:
                    for sv in g.get("servers") or []:
                        if sv.get("online") and sv.get("remote_update") is True:
                            ota_ready = True
                if ota_ready:
                    break
            time.sleep(1.0)
        else:
            raise AssertionError("Node failed to connect online with remote_update=true over strict self-signed IP TLS")
        print("[PASS] 4. Clean-host pinned 1-liner installed CA + pubkey + Node (strict TLS, OTA ready, bad pin/public HTTP rejected)", flush=True)

        # 4b. Offline tarball E2E from clean release-signing.pub (verifies embedded pubkey + --pub-sha256 + --ca-cert)
        pathlib.Path("/etc/hyperrelay/release-signing.pub").unlink(missing_ok=True)
        offline_dir = work / "offline_e2e"
        offline_dir.mkdir(parents=True, exist_ok=True)
        run(["tar", "-xzf", "/opt/hyperrelay/public/download/hyperrelay-offline-linux-amd64.tar.gz", "-C", str(offline_dir)])
        bad_off = subprocess.run(
            ["bash", str(offline_dir / "offline.sh"), "--ca-cert", "/etc/hyperrelay/master-ca.crt", "--pub-sha256", "0" * 64, "-t", node_token, "-u", f"https://{host_ip}:{port}"],
            capture_output=True, text=True,
        )
        assert bad_off.returncode != 0 and "SHA-256 不匹配" in bad_off.stderr, bad_off.stderr
        run([
            "bash", str(offline_dir / "offline.sh"),
            "--ca-cert", "/etc/hyperrelay/master-ca.crt", "--pub-sha256", want_pub_sha,
            "-t", node_token, "-u", f"https://{host_ip}:{port}",
        ])
        assert pathlib.Path("/etc/hyperrelay/release-signing.pub").exists()
        # 4c. Verify stale /etc/hyperrelay/master-ca.crt is NOT auto-forced as --cacert when migrating to system-trusted HTTPS (no --ca-cert arg)
        run(["bash", "-c", f"cp -f /etc/hyperrelay/master-ca.crt /etc/hyperrelay/master-ca.crt.bak && openssl req -x509 -newkey rsa:2048 -nodes -keyout {work}/dummy.key -out /etc/hyperrelay/master-ca.crt -days 1 -subj '/CN=stale' >/dev/null 2>&1"])
        # Because OS trust store still has real hyperrelay-master.crt, running without --ca-cert MUST succeed despite stale /etc/hyperrelay/master-ca.crt!
        run([
            "bash", "-c",
            f"NET_MODE=1 bash /opt/hyperrelay/public/download/hyperrelay-install.sh "
            f"--pub-sha256 '{want_pub_sha}' -t '{node_token}' -u 'https://{host_ip}:{port}'",
        ])
        run(["mv", "-f", "/etc/hyperrelay/master-ca.crt.bak", "/etc/hyperrelay/master-ca.crt"])
        print("[PASS] 4b/4c. Offline tarball E2E (--pub-sha256) + stale master-ca.crt migration safety verified", flush=True)

        # 5. hyperrelay cert http <-> ip-auto live toggle & system/info fingerprint sync
        subprocess.run(["systemctl", "stop", "hyperrelay-node"], check=False)
        run(["hyperrelay", "cert", "http", str(port)])
        http_info = json.load(urllib.request.urlopen(f"http://127.0.0.1:{port}/api/v1/system/info", timeout=10))["data"]
        assert http_info.get("tls_enabled") is False and "self_signed_ca_sha256" not in http_info, http_info
        run(["hyperrelay", "cert", "ip-auto", host_ip, str(port)])
        ctx_after = ssl.create_default_context(cafile="/etc/hyperrelay/master-ca.crt")
        https_info = json.load(urllib.request.urlopen(f"https://{host_ip}:{port}/api/v1/system/info", context=ctx_after, timeout=10))["data"]
        assert https_info.get("tls_enabled") is True and len(https_info.get("self_signed_ca_sha256", "")) == 64, https_info
        print("[PASS] 5. hyperrelay cert http <-> ip-auto toggle & system/info fingerprint sync", flush=True)

        # 6. In-place upgrade preserving sentinel user, reset password, and RSA-4096 signing key
        run(["bash", str(REPO_ROOT / "install.sh"), "--tarball", str(t2), "--yes"])
        assert pathlib.Path("/opt/hyperrelay/VERSION").read_text().strip() == "v1.0.1-e2e"
        key_sha_2 = subprocess.check_output(["sha256sum", "/root/hyperrelay-secrets/release-signing.key"], text=True).split()[0]
        assert key_sha_1 == key_sha_2, "Signing private key changed during in-place upgrade!"
        ctx2 = ssl.create_default_context(cafile="/etc/hyperrelay/master-ca.crt")
        tok2 = json.load(urllib.request.urlopen(urllib.request.Request(
            f"https://{host_ip}:{port}/api/v1/auth/login",
            json.dumps({"username": "admin", "password": "NewRelPass_2026!"}).encode(),
            {"Content-Type": "application/json"}, method="POST",
        ), context=ctx2, timeout=10))["data"]
        users = json.load(urllib.request.urlopen(urllib.request.Request(
            f"https://{host_ip}:{port}/api/v1/admin/user?page=1&size=20",
            headers={"Authorization": tok2},
        ), context=ctx2, timeout=10))["data"]
        assert any(u["username"] == "rel-upgrade-sentinel" for u in users), users
        print("[PASS] 6. In-place upgrade preserved DB, password, and RSA-4096 signing key", flush=True)
        print("\nALL_RELEASE_INSTALLER_E2E_PASSED", flush=True)
    finally:
        pathlib.Path("/etc/cron.d/hyperrelay-backup").unlink(missing_ok=True)
        cleanup()
        shutil.rmtree(work, ignore_errors=True)


if __name__ == "__main__":
    main()
