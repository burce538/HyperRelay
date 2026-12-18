# Chapter 3: Single-End Tunnels, Node Probe & Looking Glass

This chapter explains how regular users can deploy their own servers as private outbound nodes (**Single-End Tunnels**), and how to inspect node status and test network latency via **Node Probe** and **Looking Glass**.

---

## 1. Single-End Tunnels (`#/device_group`)

![Single-End Tunnels List](../../assets/screenshots/user-single-tunnel.png)

### 1.1 What Is a Single-End Tunnel? How Does It Differ from a "Site Outbound"?

- **Site Outbound**: Provided and managed by the site operator, shared among all permitted user groups.
- **Single-End Tunnel**: An outbound node you deploy on your own remote server (VPS) exclusively for your own account (**strict multi-tenant isolation**: other regular users cannot view or select your single-end nodes). The site only provides the domestic inbound entry node and encrypted tunnel transit, while you keep full control over the outbound exit.

### 1.2 Eligibility & Quota Limit

- **Eligibility** (either condition grants access):
  - The administrator has enabled `allow_single_tunnel` globally in System Settings;
  - Or the administrator has individually enabled `allow_device` (personal single-end permission) on your account.
- **Quantity Limit**: Each regular user may create up to **50** single-end tunnels (administrators are unrestricted).

### 1.3 Create & Edit Field Reference

Click **New Single-End Tunnel** or the Edit icon to open the form (regular users cannot edit admin-only fields such as traffic ratio or allowed user groups):

| Field | Requirement & Default | Description & When It Takes Effect |
|---|---|---|
| **Name** | Required | Display name of the tunnel (max 256 bytes). |
| **Connect Host (`connect_host`)** | Recommended for single node; leave blank or `:28888` for multi-node | **The IP or domain that inbound nodes dial to reach your outbound server** (defaults to `:28888` if no port is specified; if left blank, the panel uses each connected node's own public source IP and reported port). **A single-end tunnel supports mounting multiple physical exit servers (up to 32)** with weighted load balancing and failover. Changes are **pushed to inbound nodes immediately**. |
| **Offline Threshold (s, `down_sec`)** | Default `30` s (`< 20` treated as `30`) | Control-plane disconnect timeout in seconds. WebSocket deadlines update when the node reconnects; rule orchestration reads the updated value every 10 seconds. |
| **Note (`note`)** | Optional | Personal memo for your own reference. |
| **Fallback Device Group (`fallback_group`)** | Default `Not Set` | Choose a site-provided public outbound or another of your own single-end tunnels. If **all physical nodes** in this single-end tunnel go offline, time out, or have weight `0`, the master automatically fails rules over to the fallback outbound and switches back once any primary instance recovers. *(Single-level failover only; recursive fallback is not performed.)* |
| **Tunnel Protocol (`protocol`)** | Default `TLS` (`tls_simple`) | Supports `TLS` (`28888/TCP`), `QUIC` (`28888/UDP`), `TLS (legacy config tag)` (plus restricted private-network test protocols `WebSocket`/`HTTP` — do not select those on public networks). Changes push immediately to inbound nodes. |
| **Advanced Config (JSON)** | Default `{}` | Must be a valid JSON object (≤ 64 KiB). Can specify outbound upstream proxy fields such as `outbound_type` / `outbound_config` (see the Admin Manual JSON reference). |

### 1.4 Node Deployment, Automatic Whitelist & Reset Token

Click **Deploy (🚀)** in the tunnel's action column to open the installation command modal:

![Node Deployment Dialog](../../assets/screenshots/user-deploy-dialog.png)

1. **Automatic `--allow-targets` Whitelist**:
   - If you have already created a forwarding rule whose target address resides on this same outbound server (for example, a Shadowsocks backend running locally on `192.0.2.50:1445`), the panel automatically computes and appends `--allow-targets '192.0.2.50/32@1445'`.
   - **Security Explanation**: For anti-SSRF protection, nodes refuse to dial their own local network interface IPs by default. With a port-scoped `--allow-targets` entry, the node permits **only** port `1445` while continuing to block SSH (`22`), the tunnel control port (`28888`), loopback (`127.0.0.1`), and cloud metadata endpoints (`169.254.169.254`).
   - If you **deploy the node first and add a same-host target rule later**, simply open **Deploy** again and re-run the updated command containing `--allow-targets` on your outbound server.
2. **Deployment Prerequisites (root access required; Linux x86_64 / aarch64 only)**:
   - Place the master's release signing public key (obtained from the site operator via a trusted channel) at `/etc/hyperrelay/release-signing.pub` before installing (otherwise signature verification will abort installation).
   - Open **28888/TCP** on your outbound firewall if using `TLS` tunnels, or **28888/UDP** if using `QUIC`.
   - If the node cannot reach the panel directly to download binaries, use the **Offline Download** archive (`offline.tar.gz`) and offline install command shown at the bottom of the modal (also supports `--allow-targets`).
3. **Multi-Server Scale-Out & Reset Token (`🔄`)**:
   - **Attaching multiple servers to one Single-End Tunnel**: Run the same install command on multiple VPSes (with `Connect Host` left blank or `:28888`). Each server registers as an independent instance under the same tunnel (the **Online Nodes** column displays the exact count), and inbound nodes automatically perform weighted load balancing and failover across them.
   - **Reset Token**: If you suspect token leakage or hit the 32 historical stream limit after many reinstalls, click **Reset Token** to **immediately disconnect** old sessions and reclaim idle streams, then redeploy with the new token while keeping all existing rules.
4. **Other Actions**: Supports **Batch Reset Traffic** (resets displayed counters without affecting your account plan usage), **Sort Order**, **View Token**, and **Delete**.

---

## 2. Node Probe (`#/nodes`)

![Node Probe Page](../../assets/screenshots/user-nodes-probe.png)

- **Visibility Scope**: Displays only public nodes configured as `Visible (hide_status = 0)` that your current user group is authorized to use, plus your own single-end tunnels (nodes with `hide_status = 1` hidden from probe or `2` hidden everywhere are excluded).
- **User View Columns**: For security isolation, regular users see only `Node Name`, `Device Type`, and `Online/Offline Status` — real IP addresses, system load, hostnames, and exact versions are hidden.
- **View Preferences** (stored in browser `localStorage`, never uploaded):
  - Switch between **Table** and **Card** views;
  - Sort by `Default`, `Name`, or **Custom Order** (enable `Manual Sort` and use the up/down arrows);
  - Add a **local note** (up to 160 characters) per node and optionally check `Prefer Note Display`;
  - Customize the **live refresh interval** (foreground 2–300 s, default 4 s; background tab default 15 s; or switch to standard WebSocket real-time streaming).
- Click **Compact Mode (`/nodes/compact`)** beside the page title for a borderless status screen suitable for wallboards or embeds.

---

## 3. Looking Glass (`#/looking_glass`)

![Looking Glass Page](../../assets/screenshots/user-looking-glass.png)

- **Prerequisite**: The administrator must enable `allow_looking_glass` in System Settings; otherwise the page displays "Looking Glass is disabled on this site".
- **How to Use**: Select any visible online node instance (`node-<id>`, or `node-<id>-<instanceID>` when a group has multiple physical servers), enter a target **IPv4 / IPv6 address or domain**, and click **Start Test**. The master instructs that specific server to run 4 ICMP `ping` probes and returns raw output (8 s node execution timeout, 10 s master wait timeout).
- **Concurrency & Security Restrictions**:
  - Each user may run only **1** test at a time, with a **3-second cooldown** between runs.
  - Targets starting with `-` or containing shell metacharacters are rejected, and **only public addresses are allowed**: loopback (`127.0.0.1`), link-local (`169.254.x.x`), RFC 1918 private IPs, the master server IP, and the node's own interface IPs are blocked with `destination denied by node network policy`.
