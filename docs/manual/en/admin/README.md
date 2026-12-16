# HyperRelay Administrator & Operations Manual

Welcome to the **HyperRelay Administrator & Operations Manual**. This manual is written for site operators, system administrators, and node maintainers, covering all 10 admin console modules, every `Advanced Config JSON` parameter, the signed node CLI deployment system, and exact propagation boundaries and cross-module linkages.

> End-user instructions are maintained separately in the [User Manual](../user/README.md).

---

## Table of Contents

| Chapter | Topics Covered | Key Scenarios |
|---|---|---|
| [Chapter 1: Admin Dashboard, Users & User Groups](01-dashboard-users-groups.md) | KPI definitions, full user fields & managed rules, force password reset, inactive user & orphan rule cleanup, cross-user rule search, user group & device access linkage | Reviewing revenue/traffic, banning or managing user rules, designing VIP user group tiers |
| [Chapter 2: Device Groups, Routing Policies & Advanced JSON](02-device-groups-and-json.md) | 5 device types, all form metadata fields, full `Advanced Config JSON` dictionary (`direct_policy` / `protocol` / `outbound_type`, etc.), immediate vs reconnect boundaries | Configuring inbound/outbound routes, multi-hop chains, failover, SOCKS5/SS upstream proxies |
| [Chapter 3: Node Deployment, Probe Operations & Remote Terminal/Updates](03-node-deployment-and-ops.md) | Online/offline scripts, `--allow-targets` & network security policy, signing public key model, TLS certs, full node CLI reference, probe weights, remote terminal, OTA updates, troubleshooting | Deploying new nodes, diagnosing "Active but unreachable", remote maintenance & OTA upgrades |
| [Chapter 4: Plans, Orders, Affiliate & Redeem Codes](04-commerce-plans-redeem.md) | 4 plan types, **traffic quota (GB)** & zero-drift conversion, **Sync Subscriptions (`Push`)**, manual callback, manual accounting, per-user commission override, redeem import & hard delete, billing formula & quota suspend/resume | Designing commercial plans, pushing plan edits to existing subscribers, auditing billing & suspension |
| [Chapter 5: System Settings, Telegram Push & Site-Wide Linkage Matrix](05-settings-push-and-linkage.md) | `site_info`, **4 built-in UI styles**, background themes, `site_notice`, `invite_config`, `payment_info` (`ePay` / `EPUSDT`), auto-backup, Prometheus `/metrics`, audit logs, Telegram Bot, offline grace precedence & linkage cheat sheet | Initial site setup, switching UI themes, configuring payments, backups, metrics & Telegram alerts |

---

## Standard Site Launch Checklist

```mermaid
flowchart TD
    S1["1. System Settings (#/admin/settings)<br/>Configure title, UI style, registration, ePay/EPUSDT, notice"] --> S2["2. Plan User Groups & Plans (#/admin/user_group · #/admin/plans)<br/>e.g. #1 Default, #2 VIP, set GB traffic quotas"]
    S2 --> S3["3. Create Device Groups (#/admin/device_group)<br/>Create Site Inbound (In) & Site Outbound (Out) with host/ports/ratio"]
    S3 --> S4["4. Deploy Physical Nodes<br/>Copy /etc/hyperrelay/release-signing.pub to each node<br/>Run panel Deploy command and confirm online in Probe"]
    S4 --> S5["5. Failover & Smoke Test<br/>(Optional) Assign Fallback Group on primary outbound<br/>Create and verify a test forwarding rule"]
    S5 --> S6["6. Configure Push Alerts (#/admin/push_settings)<br/>Enable Telegram Bot, DM /bind, subscribe to offline & payment alerts"]
```

1. **Security Baseline**: Default bootstrap device group tokens are randomly generated on initial database creation (you can rotate them anytime via **Reset Token** in **Device Groups**). Ensure the panel uses a domain with a trusted TLS certificate (otherwise node scripts require `-k` and browsers will not save credentials).
2. **Firewall Port Checklist**:
   - **Master Panel Server**: Allow the panel listen port (default `18888/TCP`).
   - **Site Inbound Nodes**: Allow `Allowed Port Range` (e.g., `10000-65535/TCP+UDP`).
   - **Site Outbound / Single-End Nodes**: Allow inter-node tunnel ports (default `28888/TCP` for TLS, `28888/UDP` for QUIC) — keep these distinct from business target ports.
