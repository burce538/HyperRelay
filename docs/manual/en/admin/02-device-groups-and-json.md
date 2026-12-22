# Chapter 2: Device Groups, Routing Policies & Advanced JSON

Device groups form the physical and logical backbone of the forwarding architecture. Understanding the 5 device types and the exact **propagation timing** of each field is essential for stable operations.

![Device Groups List](../../assets/screenshots/admin-device-groups.png)

---

## 1. The Five Device Group Types

| UI Name | DB / API Identifier | Requires Node Process? | Routing & Isolation Behavior |
|---|---|---|---|
| **Site Inbound** | `DeviceGroupType_Inbound` (`in`) | ✅ Yes (start without `-o`) | Listens on client-facing ports; controlled by `direct_policy` for direct forwarding or tunnel ingress; supports `port_range` and `allowed_out`. |
| **Site Outbound** | `DeviceGroupType_OutboundBySite` (`out`) | ✅ Yes (start with **`-o`**) | Shared site exit node; automatically listens on `QUIC (UDP)` + `TLS (TCP)` tunnel servers; supports `fallback_group`, `allowed_in`, probe weight, and upstream proxy. |
| **Single-End Tunnel** | `DeviceGroupType_OutboundByUser` (`tunnel`) | ✅ Yes (start with **`-o`**) | Multi-tenant private outbound: regular users see/use only `uid == self`, while admins manage all; also supports `fallback_group` and protocol settings. |
| **Chain Outbound** | `DeviceGroupType_ChainOutbound` (`chain`) | ❌ No (virtual group; no Deploy button) | Ordered sequence of `2–16` existing regular outbounds (`out`/`tunnel`); the master automatically synthesizes `127.0.0.1:(29000+ruleID)` relay rules on intermediate hops. **Chain outbounds themselves do not trigger `fallback_group`.** |
| **Monitor Only** | `DeviceGroupType_AgentOnly` (`agent`) | ✅ Yes (start without `-o`) | Probe-only monitoring node; **prohibited** from being selected as inbound or outbound in any rule, and excluded from `--allow-targets`. |

### 1.1 1-to-N Physical Node Mounting (N-to-M Mesh & Weighted Routing)

Starting in `v1.0.8`, every physical device group (`Site Inbound`, `Site Outbound`, `Single-End Tunnel`, `Monitor Only`) supports **mounting multiple physical servers under a single device group** (up to **32** concurrent physical instances per group), forming a full **N-Inbound ↔ M-Outbound** mesh (including multi-node hops inside Chain Outbounds):

- **Mounting multiple servers**: Simply run the same **Deploy (🚀)** install command (`-t <Token>`) on multiple Linux servers. Each server generates its own persistent traffic ledger stream (`TrafficStream`), stays online concurrently without evicting siblings, and increments the **Online Nodes** counter (`display_num`).
- **Multi-Inbound (N nodes)**: The master pushes compiled rules simultaneously to all online inbound instances. Each inbound listens and meters traffic independently; the master aggregates billing totals and enforces quota/expiry pauses across every inbound instance. Set the inbound group's `Connect Host` to a domain with multiple A/AAAA records (DNS round-robin / GeoDNS / Anycast) to distribute client traffic.
- **Multi-Outbound (M nodes)**: Every inbound receives all healthy outbound endpoints (`TunnelBackends`) with their individual mTLS public keys and weights, while every outbound automatically grants access to all online inbound public keys. Traffic is distributed via smooth weighted round-robin (**TCP streams and UDP packet channels tracked independently**) according to each instance's probe weight (`1–10`), with 5-second failure cooldown and instant per-dial failover.
- **Single-Instance Drain vs. Fallback Group**: Setting one outbound instance's weight to `0` drains **only that machine** while remaining siblings continue serving traffic. `fallback_group` takes over only when **all** physical instances in the primary outbound group are offline, timed out, or set to weight `0`.
- **Chain Outbounds**: Every hop in a chain can point to a multi-node device group (`N → M₁ → M₂ → …`) with full cross-hop mTLS grants and weighted routing.
- **VM Cloning Note**: If you scale out by cloning a VM disk image after installing `hyperrelay-node`, delete `/var/lib/hyperrelay/state` (or your custom `--state-dir`) on the clone before starting it so it generates a distinct `TrafficStream` ID instead of colliding with the source VM.

---

## 2. Device Group Form Fields & Propagation Timing

![Edit Outbound Device Group](../../assets/screenshots/admin-device-edit-outbound.png)

> On every save, the backend refreshes chain topologies (`SyncChainOutbounds`), pushes updated rules to the device group, and recalculates failover (`CheckAndPushFailoverRules`). Due to node architecture, fields take effect with the following boundaries:

| Field | Range & Default | Purpose & Linkage | Takes Effect Immediately? |
|---|---|---|---|
| **Name (`name`)** | Required, ≤ 256 bytes | Display and log identifier | **Immediate** (in-memory node handshake name updates on next reconnect) |
| **Connect Host (`connect_host`)** | ≤ 512 bytes, `host[:port]` or `:port` | Tunnel address dialed by inbound nodes. For single-node outbounds you may specify a fixed IP/domain/NAT endpoint; **for multi-node outbounds, leave it blank or use `:28888` (port-only)** so the master automatically dials each physical node's own public IP and reported tunnel port. For inbound groups, this is display-only (use a multi-A-record domain for multi-inbound). | **Immediate on inbound** (dials new address); if you change a custom tunnel port (e.g., `:29999`) and the outbound was not pinned via `-ws-port`, **restart the outbound node** to rebind its listener |
| **Allowed Port Range (`port_range`)** | Comma-separated ports, ranges, or NAT mappings (e.g., `10000-20000,30001-30050->10001-10050,23456->10001`); empty = unlimited | Validates and auto-allocates public inbound ports (empty defaults to `19020-19080`). With `public->local` mappings, rules display the public NAT port while the master automatically translates and binds the local listen port on the node | **Immediate**: blocks new rules outside range, stops non-compliant existing rules, and re-syncs updated NAT mappings immediately |
| **Traffic Ratio (`ratio`)** | Default `1.0`, non-negative decimal | Billing formula: `bytes × (inbound_ratio + outbound_ratio)` | **Immediate** (applies to newly reported traffic only) |
| **Offline Threshold (`down_sec`)** | Default `30` s (`< 20` treated as `30`) | Control-plane timeout and failover detection | **⚠️ Semi-immediate**: probe status and 10 s rule compiler read the new value immediately; **existing WebSocket `SetReadDeadline` applies after the node reconnects** |
| **Visibility (`hide_status`)** | `0` Visible / `1` Hidden from Probe & Looking Glass / `2` Hidden Everywhere (for regular users) | Controls regular user visibility in probe, Looking Glass, and selectors | **Immediate** |
| **Fallback Group (`fallback_group`)** | Shown on `Site Outbound` / `Single-End Tunnel`; single-level link to another regular outbound | Automatically takes over only when **all physical instances** in the primary outbound group are offline, timed out, or set to weight `0` (pre-authorized with primary rule whitelists for seamless cutover; setting a single instance to weight `0` drains only that server) | **Immediate** (takes over immediately if all primary instances are unavailable; clearing stops takeover immediately) |
| **Allowed User Groups (`enable_for_gid`)** | Multi-select group IDs (incl. `#0 Ungrouped`); empty = all allowed | Controls regular user visibility and rule creation eligibility | **Immediate** (**existing rules violating the new whitelist stop immediately**) |
| **Allowed Outbounds (`allowed_out`)** | Multi-select outbound IDs + special option `Disallow Single-End` | Controls selectable outbounds for an inbound and whether user single-end tunnels are permitted | **Immediate** (non-compliant existing rules stop on the node) |
| **Allowed Inbounds (`allowed_in`)** | Multi-select inbound IDs | Restricts which inbounds may route to this outbound | **Immediate** (non-compliant existing rules stop on the node) |
| **Device Type (`type`)** | `Inbound` / `OutboundBySite` / `OutboundByUser` / `ChainOutbound` / `AgentOnly` | Changes node role (switching to a non-outbound type automatically clears `fallback_group`) | **⚠️ Requires reconnect/reinstall**: whether the tunnel server (`-o`) listens is set at node startup; switching between inbound and outbound requires reinstalling with the matching command |
| **Inbound Direct Policy (`direct_policy`)** | Shown on `Site Inbound`: `0` Disallow Direct / `1` Allow Direct / `2` Force Direct | Controls whether rules must pick an outbound or must forward directly | **Immediate** (conflicting existing rules stop and auto-resume once compliant) |
| **TLS Inbound Policy (`tls_inbound_policy`)** | Shown on `Site Inbound`: `0` Disabled / `1` Allowed (supports shared-port SNI multiplexing) / `2` Required | Enables ingress TLS termination compatible with Nyanpass `{"tls":[{"sni":"baidu.com","alpn":["http/1.1"]}]}`. When custom `cert`/`key` are omitted, the node dynamically signs and caches per-SNI certs in memory (ideal for `force_close_ssl=true` backends) | **Immediate** (disabling immediately pauses existing TLS inbound rules on that ingress) |
| **UDP Source-IP Binding (`udp_smart_bind`)** | Shown on `Site Inbound` (default off) | Linux nodes reply to UDP packets from the exact local NIC IP that received the client packet (fixes multi-homed UDP asymmetric return) | **Immediate** (requires Linux node with handshake capability `udp-source-bind-v1`) |
| **Outbound Protocol (`protocol`)** | Shown on `Site Outbound` / `Single-End Tunnel` | Inter-node tunnel transport: `Default/TLS (tls_simple)` uses `28888/TCP`, `QUIC` uses `28888/UDP`, `TLS (legacy)` normalizes to `tls_simple`; `ws`/`http` are restricted to private-network testing with `--trust-private-network` and rejected on public networks | **Immediate** (inbounds rebuild tunnel pools; can be overridden per rule via `tunnel_type`) |
| **Chain Hops (`chain`)** | Shown on `Chain Outbound`; `1–16` ordered hops + `Mux` toggle | Defines multi-hop relay path | **Immediate** |

---

## 3. `Advanced Config (JSON)` Full Key Dictionary

A device group's **Advanced Config (JSON)** supports up to `64 KiB` (must be a valid JSON object). Beyond the keys already exposed as UI controls (`direct_policy`, `udp_smart_bind`, `protocol`, `chain`), there are two JSON-only upstream proxy keys and two legacy compatibility keys:

### 3.1 Outbound Upstream Proxy (`outbound_type` + `outbound_config`)

Use this when an **outbound node** (or direct-mode inbound) should dial final destinations through an external proxy protocol (SOCKS5 / Shadowsocks / Trojan / TUIC / HTTP):

```json
{
  "protocol": "quic",
  "outbound_type": "socks5",
  "outbound_config": "socks5://user:pass@198.51.100.88:1080"
}
```

- **Supported Protocol Families**:
  - `socks5` (alias `socks`): `socks5://[user:pass@]host:port` (TCP + UDP)
  - `shadowsocks` (alias `ss`): standard `ss://...` URI (TCP + UDP)
  - `trojan` (alias `trojan-go`): `trojan://password@host:port` (TCP + UDP)
  - `tuic`: `tuic://...` (TCP + UDP)
  - `http` / `https`: `http://[user:pass@]host:port` (**TCP only**, UDP rules unsupported; path must be empty or `/` with no query string)
  - `direct` (or empty): direct outbound dialing
- **Hot Reload & Security**:
  - **Hot-reloads immediately**: the master compiles a new `OutboundPolicy` in `RuleSync` to hot-swap the outbound dialer and bumps inbound `TunnelEpoch` upon receiving the node's `Generation` ACK;
  - Targets dialed via `outbound_config` remain subject to node network policy, and regular users cannot read admin proxy credentials from list APIs.
  - **Clarification**: This causes the **outbound node to route rule traffic through an external upstream proxy**; it does **not** turn an inbound listen port into an open HTTP/SOCKS5 proxy server.

### 3.2 Legacy Compatibility Keys (`server_ips`, `features`)

In `internal/master/model/config_device_group.go#L38-L39`, `server_ips` (`[]string`) and `features` (`[]string`) are still parsed for backward compatibility when importing legacy configs; **neither the frontend nor the forwarding engine reads them, so setting them has no runtime effect**.

---

## 4. Device Group Actions & Folders

- **Deploy (🚀)**: Generates online / overseas / offline install commands (hidden on Chain Outbounds). Automatically computes `--allow-targets` from all referencing rules (including `FallbackGroup` and chain last-hop rules — see Chapter 3).
- **Reset Token (🔄)**: Generates a new 48-character token, sets `allow_stream_replace = true` to reclaim idle historical traffic streams, and **immediately disconnects** all active sessions in the group.
- **More Actions (`...`)**: Includes **View Token**, **Sync Status** (inspect per-instance `instances[]` sync status, per-rule listener binding results, and traffic ledger diagnostics), **Reset Traffic** (supports batch; clears displayed counter without affecting user quotas), **Move Folder**, and **Sort Order**.
- **Folders**: Admin-only feature to create/rename/delete folders and organize device groups with independent sort order per folder.
