# HyperRelay Relay Panel User & Operations Manual

Welcome to the **HyperRelay Console Complete Manual**. Written directly against the codebase and live console UI, this documentation is split by role into two dedicated guides with real screenshots, field references, effective timing notes, and cross-module linkage diagrams.

- **Open-Source Repository**: [GitHub - burce538/HyperRelay](https://github.com/burce538/HyperRelay)
- **Telegram Community**: [https://t.me/ourhyperrelay](https://t.me/ourhyperrelay)

---

## Choose Your Guide

### 1. [User Manual](user/README.md)
For end users who purchase plans, configure forwarding rules, deploy personal single-tunnel nodes, and manage balances or affiliate commissions.
- [Chapter 1: Sign-In, Registration, Overview & Profile](user/01-account-and-overview.md)
- [Chapter 2: Complete Forward Rules Guide (Create, Tune, Batch, Diagnose & Status)](user/02-forward-rules.md)
- [Chapter 3: Single Tunnels, Node Probe & Looking Glass](user/03-single-tunnel-and-tools.md)
- [Chapter 4: Shop, Orders, Top-Up & Affiliate](user/04-shop-orders-affiliate.md)

### 2. [Admin Operations Manual](admin/README.md)
For site owners and infrastructure operators covering administration, node deployment, routing policies, billing, and global system settings.
- [Chapter 1: Admin Overview, Users & User Groups](admin/01-dashboard-users-groups.md)
- [Chapter 2: Device Groups, Routing Policies & Advanced JSON](admin/02-device-groups-and-json.md)
- [Chapter 3: Node Deployment, Probe Operations, Terminal & Signed OTA](admin/03-node-deployment-and-ops.md)
- [Chapter 4: Plans, Orders, Affiliate Logs & Redeem Codes](admin/04-commerce-plans-redeem.md)
- [Chapter 5: System Settings, Telegram Push & Cross-Module Reference](admin/05-settings-push-and-linkage.md)

---

## End-to-End Architecture & Linkages

HyperRelay integrates **Control Plane (Master)**, **Data Plane (Node)**, and **Commercial Billing** into a single closed loop:

```mermaid
flowchart LR
    SYS["System Settings<br/>(site_info / payment / invite)"] --> REG["Accounts & Entitlements<br/>(UserGroup / Plan)"]
    REG --> RULE["Forward Rules<br/>(Ingress + Egress/Direct + Port/Target)"]
    DG["Device Groups<br/>(Inbound / Outbound / Single / Chain / Probe)"] --> NODE["Node Agent Deployment<br/>(--allow-targets / Signing PubKey)"]
    DG --> RULE
    RULE -->|Compile & Validate| NODE
    NODE -->|Live Heartbeat & Metrics| PROBE["Node Probe / Looking Glass / Diagnostics"]
    NODE -->|Traffic Reports| BILL["Traffic Billing Engine<br/>(raw x (Ingress Ratio + Egress Ratio))"]
    BILL -->|Quota / Expiry Stop| RULE
    BILL -->|Trigger Auto-Renew| ORDER["Orders / Balance / Affiliate"]
    PROBE -->|Offline / Recovery Events| TG["Telegram Push Notifications"]
    ORDER -->|Payment / Accounting Events| TG
```

---

## Core Concepts at a Glance

| Concept | Plain Summary | What It Controls |
|---|---|---|
| **Site Ingress (`Inbound`)** | Entry nodes listening on public ports to accept client traffic | Provides `Listen Port` and `Allowed Port Range`; supports direct forwarding or tunneling to egress |
| **Site Egress (`OutboundBySite`)** | Shared exit nodes managed by site administrators | Accepts tunnel connections from ingress and dials final targets; supports fallback & upstream proxy |
| **Single Tunnel (`OutboundByUser`)** | Private exit node deployed by a user on their own server | Visible and usable only by its owner and admins; site provides ingress & encrypted relay |
| **Chain Outbound (`ChainOutbound`)** | Virtual group chaining 2–16 physical egress hops | Traffic traverses each hop in sequence; the terminal hop dials the final destination |
| **Monitor Only (`AgentOnly`)** | Probe-only nodes reporting CPU, memory, disk, network, and sockets | Cannot be selected as ingress or egress in forwarding rules |
| **Traffic Ratio (`ratio`)** | Billing multiplier per device group | Forwarding 1 GiB raw traffic deducts `1 × (Ingress Ratio + Egress Ratio)` from user quota (direct egress ratio = `0`) |
