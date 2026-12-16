# HyperRelay User Manual

Welcome to the HyperRelay Console. This guide is written for end users and covers registration, plans, forward rules, personal single tunnels, live traffic stats, 2FA security, and Telegram notifications.

> If you are a site administrator or server operator, please refer to the [Admin Operations Manual](../admin/README.md).

---

## Table of Contents

| Chapter | Modules Covered | When to Read |
|---|---|---|
| [Chapter 1: Account, Overview & Profile](01-account-and-overview.md) | Sign-in/register, click captcha, dashboard metrics, password, invite codes, renewals, 2FA, Telegram `/bind` & notifications | First-time setup, binding Telegram, enabling 2FA, or managing auto-renew |
| [Chapter 2: Complete Forward Rules Guide](02-forward-rules.md) | Create/edit/duplicate rules, direct vs egress, load balancing & limits, batch import/port update, diagnostics, folders & status | Creating ports or troubleshooting `Quota Limited` / `Sync Error` |
| [Chapter 3: Single Tunnels, Probe & Looking Glass](03-single-tunnel-and-tools.md) | Self-hosted private exit nodes, online/offline install commands, `--allow-targets`, fallback, node probe & Ping | Bringing your own VPS as private egress or testing connectivity |
| [Chapter 4: Shop, Orders, Top-Up & Affiliate](04-shop-orders-affiliate.md) | Plan types (monthly/daily/pack/stackable), balance checkout, redeem codes, ePay/EPUSDT top-up, orders & affiliate commissions | Buying/upgrading plans, topping up balance, or withdrawing commissions |

---

## 3-Minute Quick Start

```mermaid
flowchart LR
    A["1. Register & Sign In<br/>(#/login · #/register)"] --> B["2. Activate Quota<br/>(#/shop Buy Plan or Redeem Code)"]
    B --> C["3. (Optional) Private Egress<br/>(#/device_group Create & Deploy)"]
    B --> D["4. Create Forward Rule<br/>(#/forward_rules Ingress + Egress + Target)"]
    C --> D
    D --> E["5. Bind Telegram & 2FA<br/>(#/userinfo Alerts & Security)"]
```

1. **Check Entitlements**: Open [Overview](01-account-and-overview.md#2-overview-) to inspect your active plan, traffic quota, and rule limit. If you do not have an active plan, visit [Shop & Plans](04-shop-orders-affiliate.md#1-shop-shop) to purchase or redeem a code.
2. **Create a Forward Rule**: Go to [Forward Rules](02-forward-rules.md), click **Create Rule**, choose an **Ingress Group**, select an **Egress Group** (or **Direct** if allowed), and enter your **Destination** (`host:port`).
3. **Verify & Diagnose**: Once the badge shows **Enabled**, connect to `Ingress Endpoint:Listen Port`. For connectivity issues, use `More → Run Diagnostics` or [Looking Glass](03-single-tunnel-and-tools.md#3-looking-glass-lookingglass).
