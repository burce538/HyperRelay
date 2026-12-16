# Chapter 3: Node Deployment, Probe Operations & Remote Terminal/Updates

This chapter details node binary deployment, the signed public-key security model, the complete CLI reference, probe weights, remote terminal access, and OTA upgrades.

---

## 1. Node Installation & Release Signing Public Key

### 1.1 Signing Public Key Prerequisite (Required)

Both the HyperRelay node installer and OTA updater strictly verify **RSA/ECDSA SHA-256 signatures**, and the installer **intentionally does not auto-download the public key from the master** (preventing MITM tampering of both binary and signature).

- On the panel server, the public key lives at `/etc/hyperrelay/release-signing.pub` (and in the release directory `/opt/hyperrelay/public/download/release-signing.pub`).
- Before deploying on any new Linux node, install that public key to `/etc/hyperrelay/release-signing.pub` (or set `HYPERRELAY_RELEASE_PUBLIC_KEY` to a custom path):

```bash
mkdir -p /etc/hyperrelay
curl -fLSs 'https://your-panel-domain:18888/download/release-signing.pub' -o /etc/hyperrelay/release-signing.pub
```

> If the panel still uses an untrusted self-signed certificate, add `-k` to `curl` (or import the panel CA into the node OS trust store); using a domain with Let's Encrypt or a trusted IP certificate is strongly recommended.

### 1.2 Online, Overseas & Offline Installation

Click **Deploy (🚀)** on any device group in **Device Groups** to generate commands using `/download/hyperrelay_config.json`:

- **Online Install** (`Linux x86_64` and `Linux aarch64`):
  ```bash
  bash <(curl -fLSs 'https://your-panel-url/download/hyperrelay-install.sh') rel_nodeclient [-o] -t '<Token>' -u 'https://your-panel-url' [--allow-targets '<target-whitelist>']
  ```
  The script automatically detects CPU architecture → downloads binary & `.sig` → verifies signature via `openssl` → installs to `/opt/hyperrelay/node` → tunes kernel TCP queues & congestion control (`-m 1` Cubic+fq_codel, `-m 2` BBR+fq) → registers and starts `hyperrelay-node.service`.
- **Offline Install**: Download the matching architecture `.tar.gz` archive from the Deploy dialog, upload it as `offline.tar.gz`, and execute the provided `tar -xzf ... && bash "$work_dir/offline.sh" ...` command (also supports `--allow-targets` and signature verification).

### 1.3 Automatic `--allow-targets` & Network Security Policy

The node enforces a three-tier anti-SSRF destination policy (see `pkg/forwarder/destination.go#L67-L134`):

1. **Always Denied (Non-Overridable)**: Loopback (`127.0.0.1/::1`), link-local (`169.254.x.x`), `0.0.0.0/8`, `100.64.0.0/10` reserved ranges, and **the resolved IP of the master panel itself**.
2. **Local Interface IPs (`Local`)**: Traffic targeting the node's own public or private NIC IP is blocked by default to prevent self-looping; **it is permitted only when explicitly listed with a port suffix in `--allow-targets` (e.g., `198.51.100.20/32@1445`)**.
3. **Private RFC 1918 IPs**: Blocked by default; may be allowed via `--allow-targets '10.0.0.0/8'` or `'192.168.1.5/32@3306'`.

**Automatic Computation by Master** (`internal/master/service/allow_targets.go`):
- When generating a deploy command, the master scans all rules targeting this device group (direct rules, fallback takeover rules, and chain last-hop rules) and appends deduplicated, sorted `IP/32@port` (or `IP/128@port` for IPv6) entries to `--allow-targets '...'`.
- Private IP targets are included only when created by an **admin** or by the **single-end tunnel owner**, preventing regular users from probing operator LANs via shared outbounds.
- If you **deploy a node first and add a same-host target rule later**, re-open **Deploy** and re-run the updated command to refresh the `systemd` unit flags.

---

## 2. Full Node Binary CLI Reference & Environment Variables

Main node binary version `nc20260412-open` (`cmd/node/main.go`):

| Flag / Subcommand | Env Fallback | Default | Description |
|---|---|---|---|
| `-t <Token>` | — | Required | Device group authentication token |
| `-u <MasterURL>` | — | Required | Master URL (`https://`; `http://` requires `--trust-private-network` on private LANs only) |
| `-o` | — | `false` | Enable outbound mode (starts local `QUIC/UDP` and `TLS/TCP` tunnel servers) |
| `-ws-port <Port>` | — | `0` | Outbound tunnel listen port. If `<= 0` and `--state-dir` is set, uses `28888`; otherwise attempts to read the port from master `connect_host`, falling back to `28888` |
| `-tunnel-type` | — | `"quic"` | Compatibility startup label (actual transport is governed by master rule sync) |
| `--allow-targets` | `HYPERRELAY_ALLOW_TARGETS` | `""` | Permitted private or local-NIC target exceptions, comma-separated `CIDR` or `CIDR@port` |
| `--block-targets` | `HYPERRELAY_BLOCK_TARGETS` | `""` | Additional forced block CIDRs (takes precedence over `--allow-targets`), comma-separated |
| `--trust-private-network` | `HYPERRELAY_TRUST_PRIVATE_NETWORK=1` | `false` | Allows `http://` master URLs and plaintext `http`/`ws` tunnels in isolated private-network test labs |
| `--state-dir` | `HYPERRELAY_STATE_DIR` | OS app state dir | Absolute path for persistent traffic ledger; Linux root defaults to per-master/per-group paths under `/var/lib/hyperrelay/state` |
| `--pool-size` | `HYPERRELAY_TUNNEL_POOL_SIZE` | `4` | Multiplexed tunnel pool slots per inbound-to-outbound pair (`1..16`) |
| `--tls-smux-v2` | `HYPERRELAY_TLS_SMUX_V2` | `true` (`"1"`) | Enable TLS SMUX v2 protocol negotiation |
| `--quic-udp-mode` | `HYPERRELAY_QUIC_UDP_MODE` | `"auto"` | QUIC UDP transport mode: `auto` or `stream` |
| `--rust-quic-binary` | `NYANPASS_RUST_QUIC_BINARY` | `""` | Optional Linux Rust QUIC worker binary path |
| `--no-prewarm` | `HYPERRELAY_NO_PREWARM=1` | `false` | Disable tunnel pool prewarming |
| Concurrency & Admission Limits | `HYPERRELAY_PROCESS_TCP_LIMIT`, etc. | `16384` / `1024` / `128` / `64 MiB`, etc. | Covers `process-tcp-limit`, `process-pending-limit`, `peer-pending-limit`, `user-udp-buffer-bytes`, `inbound-transport-limit`, `inbound-auth-limit`, `authorized-udp-limit`, `outbound-slot-limit`, `peer-outbound-slot-limit`, `listener-limit` |
| `traffic-migrate` subcommand | — | — | `node traffic-migrate -from <old-dir> -to <new-dir>`: migrate a stopped node's local traffic ledger |

**Environment-Only Advanced Ops Flags** (no CLI flags; see `cmd/node/main.go#L159-L161`):
- `HYPERRELAY_REMOTE_TERMINAL=1`: Allow admins to open a remote web terminal on this node (requires Linux + HTTPS master link).
- `HYPERRELAY_REMOTE_UPDATE=1`: Allow admins to trigger remote OTA binary upgrades from the console.
- `HYPERRELAY_RELEASE_PUBLIC_KEY`: Custom signing public key path (default `/etc/hyperrelay/release-signing.pub`).

---

## 3. Node Probe, Weight Scheduling, Remote Terminal & OTA Updates

![Admin Node Probe Page](../../assets/screenshots/admin-nodes-probe.png)

### 3.1 Node Probe (`#/nodes`) Metrics & Quick Actions

- **Admin View Metrics**: Shows online status, region/IP scope (`public`/`private`), CPU %, memory, disk, live inbound/outbound throughput, TCP/UDP connections, and last heartbeat. Click **Details** for public IPv4/IPv6, hostname, uptime, boot time, last rule sync, OS/arch/version, CPU model, Swap, 1/5/15-min load averages, process count, cumulative traffic, and expandable "Group Traffic Summary".
- **Admin Quick Actions**:
  - **Weight (`0–10` integer, `Site Outbound` only)**: Takes effect immediately upon save. **Setting weight to `0` drains the outbound**: the master treats it as `Disabled` and immediately fails traffic over to its `fallback_group` (if none is configured, affected rules pause with `egress disabled by weight`).
  - **Disconnect / Clean Offline**: Kick an active node session, or clean offline nodes — note that if an offline device group has **no referencing rules and is a single-end tunnel (`uid > 0`)**, Clean Offline **deletes the device group**; otherwise it sets `hide_status = 1` (hides from probe).
  - **Update / Update All Upgradable Nodes**: Pushes a binary upgrade command to selected nodes (max 16 per batch). Each node verifies SHA-256 and signature, backs up the old binary to `.previous`, replaces the executable, and restarts via systemd (3-minute timeout; requires `HYPERRELAY_REMOTE_UPDATE=1`).
  - **Terminal (`#/terminal/:handle`)**: Requires `Admin` + `HTTPS control link` + `Linux` + `HYPERRELAY_REMOTE_TERMINAL=1`. Generates a one-time **30-second** `/terminal.html` ticket; max 1 active session per node, max **30 minutes** per session, with admin session validity re-verified every 5 seconds.

---

## 4. Node Deployment & Forwarding Troubleshooting

| Symptom / Error | Root Cause | Solution |
|---|---|---|
| `curl: (60) SSL certificate problem` | Panel uses a self-signed cert without a trusted domain | Configure a domain + Let's Encrypt cert (recommended), or change `curl -fLSs` to `curl -kfLSs` |
| `Please install the release signing public key from a trusted channel` | Missing `/etc/hyperrelay/release-signing.pub` on the node | Copy the current panel's public key to `/etc/hyperrelay/release-signing.pub` (see Section 1.1) |
| `Verification failure / RSA_padding_check...` | Stale public key from an **older panel** does not match the current private key | Re-download and overwrite `/etc/hyperrelay/release-signing.pub` from the active panel |
| `Auth failed: metering identity confirmation failed` | Node was reinstalled/migrated without its old local traffic ledger, generating a new `stream` ID while the token was not reset | Click **Reset Token** on the device group (sets `allow_stream_replace = true`) and redeploy with the new token |
| Rule is `Active` but unreachable; diagnostics report `destination denied by node network policy` | Target points to the node's **own NIC IP** (e.g., co-located Shadowsocks) without `--allow-targets` | Open **Deploy** in the panel and re-run the updated command with `--allow-targets 'IP/32@port'` |
| Node logs `context deadline exceeded` or `TLS Tunnel` timeout | Panel `18888/TCP` or outbound `28888/TCP+UDP` is blocked by a firewall/security group | Open required ports in cloud security groups / `ufw` / `iptables`, and verify `connect_host` is not set to an inbound IP or `127.0.0.1` |
