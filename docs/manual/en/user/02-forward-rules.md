# Chapter 2: Complete Forward Rules Guide (`#/forward_rules`)

Forward Rules are the core workspace of HyperRelay. Each rule defines an **"Ingress Listen Port → (Optional Egress Tunnel) → Destination Host:Port"** TCP/UDP forwarding pipeline.

![Forward Rules List](../../assets/screenshots/user-rules-list.png)

---

## 1. Create, Edit & Duplicate Rules

Click **Create Rule** (or click a rule name, edit icon, or `More → Duplicate Rule`) to open the editor:

![Create Rule Dialog](../../assets/screenshots/user-rule-editor.png)

### Core Field Reference

| Field | Requirements | Linkage & Validation |
|---|---|---|
| **Rule Name** | Required, up to `160` chars | Displayed in tables and diagnostic logs. |
| **Ingress Group** | Required; lists `Site Ingress` groups permitted for your User Group | Controlled by `Allowed User Groups` and `Visibility`. **Select Ingress first to unlock Egress options.** |
| **Egress Group** | Required (includes `Direct` when allowed) | Filtered in real time by the ingress group's `Direct Forwarding Policy` and `Allowed Egress / Allowed Ingress` pairing rules. |
| **Listen Port** | Integer `1–65535`; **leave blank on create to auto-assign** | Must fall inside the ingress group's `Allowed Port Range` without conflicting with another rule on the same ingress (**TLS inbound rules with distinct SNIs can share the same port**). When the ingress uses NAT port mapping (e.g., `30443->10443`), configure and share the public port (`30443`); the rule row also displays `Local :10443`. |
| **Protocol** | `TCP` / `UDP` / `TCP + UDP` (default `TCP`) | Pure `UDP` is rejected when using an HTTP-only upstream proxy or when **TLS Inbound Termination** is enabled. |
| **Destination** | Required, one `host:port` per line (`1–65535`) | Supports IPv4 (`1.2.3.4:443`), IPv6 (`[2001:db8::1]:443`), and domains. **Loopback (`localhost`, `127.0.0.1`, `::1`) and link-local (`169.254.x.x`) targets are blocked for SSRF protection.** Multiple lines work with load balancing. |
| **TLS Inbound Termination (SNI Routing)** | Shown when the ingress group enables `TLS Inbound Policy` (`Allowed` or `Required`) | Enter one or more comma-separated SNIs (exact host, wildcard `*.example.com`, or blank fallback) and optional ALPNs (e.g., `http/1.1`, `h2`). Ingress dynamically generates per-SNI self-signed certificates, terminates TLS, and forwards plaintext to the destination (ideal for `soga force_close_ssl=true` / Trojan backends) while multiplexing multiple rules on one port. Custom PEM `cert`/`key` can be added in `Edit Config JSON`. |

### Ingress Direct Policy Matrix

| Direct Policy (`direct_policy`) | Egress Dropdown Behavior | `Direct` Allowed? | Egress Group Allowed? |
|---|---|---|---|
| **Disallow Direct (`0`)** | Unlocked; defaults to unselected | No | Yes (paired egress groups) |
| **Allow Direct (`1`)** | Unlocked; pre-selects `Direct` | Yes | Yes (can switch to paired egress) |
| **Force Direct (`2`)** | **Locked** to `Direct` | Yes (mandatory) | No |

> **Duplicate Rule**: Copies limits, load balancing, Proxy Protocol, pause state, and advanced JSON config, appending `Copy` to the name so you can assign a new port.

---

## 2. Advanced Tuning & JSON Config

Click `More → Advanced Config` (or select rules and click **Batch Advanced**) to configure rule-level parameters:

| Parameter (UI / JSON Key) | Values & Default | Notes |
|---|---|---|
| **Load Balance Strategy (`dest_policy`)** | `random` (default) / `round` / `least_load` / `ip_hash` / `failover` | Selects among multiple destination lines. |
| **Accept Proxy Protocol (`accept_proxy_protocol`)** | `0` (Off, default) / `1` (On) | **TCP only**: requires upstream proxy (Nginx/HAProxy) to send Proxy Protocol headers. Keep off for normal direct clients. |
| **Send Proxy Protocol (`proxy_protocol`)** | `0` (Off, default) / `1` (v1 TCP) / `2` (v2 TCP+UDP) / `3` (v2 TCP) | Injects Proxy Protocol header to pass client real IP to the destination server (destination must expect it). |
| **Speed Limit (`speed_limit`)** | Integer `B/s` (`0` = unlimited) | Per-rule bandwidth cap. **When both user and rule caps exist, the stricter cap applies.** |
| **IP Limit (`ip_limit`)** | Integer (`0` = unlimited) | Max concurrent client source IPs for this rule. |
| **Connection Limit (`connection_limit`)** | Integer (`0` = unlimited) | Max concurrent active connections for this rule. |
| **Per-Rule Tunnel Override (`tunnel_type`)** | Set via `Edit Config JSON` (e.g. `"quic"`, `"tls_simple"`) | Overrides the egress group's default tunnel protocol for this rule. |
| **TLS Inbound (`tls`)** | Rule Editor or `Edit Config JSON`: `[{"sni":"baidu.com","alpn":["http/1.1"]}]` (Nyanpass-compatible JSON) | Terminates client TLS on ingress and routes by SNI across shared-port rules (siblings on the same port must share `accept_proxy_protocol` and use unique SNIs). Supports optional PEM `cert`/`key`; remove `tls` or set `false` to disable. |

---

## 3. Batch Tools, Export & Folders

1. **Batch Import Rules** (up to **128 lines** per batch):
   - Choose common `Ingress Group`, `Egress Group`, and optional `Default Config (JSON)`.
   - Accepts `RuleName,host:port` lines, bare `host:port` lines, or one JSON object per line (compatible with **Batch Export** output).
2. **Batch Update by Port** (up to **128 lines**):
   - Matches existing rules by `listen_port` on the selected ingress (`10022,198.51.100.20:2222` or JSON lines) and updates targets/configs in place.
3. **Multi-Select Bulk Actions**:
   - **Batch Move** (folders), **Batch Switch Group** (ingress/egress), **Batch Advanced**, **Batch Reset Traffic** (resets rule display counter only—does not refund user billed quota), **Batch Pause / Resume / Delete**, and **Batch Export**.
4. **Folders, Combined Search & Sorting**:
   - Organize rules into folders (deleting a folder moves its rules back to `Uncategorized`).
   - Filter by status cards, name, ingress, egress, listen port, and destination; sort ascending/descending and customize page size (`10–1000`).

---

## 4. Rule Status Badges & Diagnostics

### 4.1 Status Badge Meanings

| Badge | Condition | Forwarding Active? | How to Recover |
|---|---|---|---|
| **Enabled** | Not paused, quota valid, no node sync error | **Yes** | Listener is active on ingress. If target is unreachable, run Diagnostics. |
| **Paused** | Manually paused by user or admin | **No** | Click **Resume** to restart listening immediately. |
| **Quota Limited** | Account expired, traffic exhausted, or banned | **No** | Renew plan, buy stackable pack, or trigger auto-renew to **auto-recover**. |
| **Sync Error** | Node failed to apply rule (e.g. port in use or disallowed route) | **No** | Open **Rule Diagnostics** to inspect the exact node error and adjust port/route. |

### 4.2 Running Rule Diagnostics

Click `More → Run Diagnostics → Confirm`:

![Rule Diagnostics](../../assets/screenshots/user-rule-diagnose.png)

Diagnostics returns three sections:
1. **Ingress Diagnostics**: Online status, CPU/memory/version (IPs follow `diagnose_hide_ip` privacy policy).
2. **Egress Diagnostics**: Selected egress health & load (or `Direct`).
3. **Master Feedback**: Compiled config summary, sync version delta, plan phase, and recent node logs.
