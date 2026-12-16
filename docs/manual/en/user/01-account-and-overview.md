# Chapter 1: Account, Overview & Profile

This chapter covers the three core account areas: **Sign-In & Registration**, **Overview (`/`)**, and **Profile (`#/userinfo`)**.

---

## 1. Sign-In & Registration

### 1.1 Sign In (`#/login`)

![Sign-In Page](../../assets/screenshots/auth-login.png)

- **Fields & Validation**:
  | Field | Rules & Notes |
  |---|---|
  | **Username** | Required, trimmed automatically, up to `255` characters, supports browser autofill (`autocomplete="username"`). |
  | **Password** | Required, supports show/hide toggle, up to `1024` characters, preserves leading/trailing spaces verbatim. |
  | **2FA Code / Recovery Code** | Appears automatically if Two-Factor Authentication (TOTP) is enabled on the account. |
- **Session & Password Manager**:
  - Sessions are stored in the browser tab's `sessionStorage` (valid **7 days** for standard users; banning an account immediately invalidates sessions with `401`).
  - On trusted HTTPS origins, browsers such as Chrome and Edge offer to save credentials via `PasswordCredential`.
- **Brute-Force Rate Limiting**: Up to `30` attempts/minute per source IP (IPv6 `/64`) and `8` attempts/minute per account; exceeding returns HTTP `429`.

### 1.2 Register Account (`#/register`)

![Register Page](../../assets/screenshots/auth-register.png)

Registration fields depend on the administrator's **System Settings (`site_info`)**:

| Site Setting | Effect on Registration |
|---|---|
| `allow_register` | When disabled, registration is blocked and the Register link is hidden. |
| `register_policy` | `0` = Invite code **optional**; `1` = Invite code **hidden & disallowed**; `2` = Valid invite code **required**. Visiting `#/register/<code>` pre-fills the invite field. |
| `register_captcha_policy` | `0` = Disabled; `1` = Enables **Click Captcha**. |

- **Password Length**: Registration passwords are capped at **72 bytes** (bcrypt limit) and must match confirmation.
- **Click Captcha**: Click **Get Captcha** to fetch a 5-minute challenge image and click the prompted characters in order (15px tolerance). Use **Reset Selection** to clear clicks or **Refresh Image** after a failed submission.
- **Downstream Linkage**: Your inviter relationship is permanently recorded at registration, determining affiliate commissions and whether first-purchase Telegram binding is required.

---

## 2. Overview (`/`)

![User Overview](../../assets/screenshots/user-dashboard.png)

The Overview page summarizes your quota remaining, recent traffic, subscription expiry, and site announcements.

### 2.1 Top 6 Core Metrics

| Metric Card | Unit / Source | Accounting Scope ("Billed" vs "Raw") |
|---|---|---|
| **Forward Rules** | `Used Rules / Max Rules` | Capped by your active plan; `Unlimited` means `max_rules = 0`. |
| **Quota Used** | Binary bytes (`B / KiB / MiB / GiB / TiB`, base `1024`) | **Billed cumulative traffic**: multiplied by ingress and egress group `ratio`. |
| **Forwarded Today** | Binary bytes (reset at `00:00` panel time) | **Raw bytes** forwarded today (before ratio multipliers). |
| **Forwarded Yesterday** | Binary bytes | **Raw bytes** forwarded yesterday. |
| **Total Forwarded** | Binary bytes | Sum of raw `traffic_used` across all existing rules. |
| **Traffic Quota** | Binary bytes | Total billed quota for the account; when `Quota Used >= Traffic Quota` (and quota > 0), all rules automatically pause and display **Quota Limited**. |

> **Why is "Quota Used" larger than "Total Forwarded"?**
> If a rule uses an ingress with ratio `1.0` and an egress with ratio `1.5`, forwarding `10 GiB` raw traffic deducts `10 × (1.0 + 1.5) = 25 GiB` from **Quota Used**. Direct rules have an egress ratio of `0`.

### 2.2 Lower Info Panels

- **Subscription & Balance**: Shows `Current Plan`, `Expiration` (`—` for non-expiring packs), and `Account Balance`, with a quick link to [Shop & Plans](04-shop-orders-affiliate.md).
- **Site Announcement**: Renders safe Markdown / sanitized HTML posted by administrators.
- **Site Info / Backend Info**: Expandable panels showing site switches and Master version.

### 2.3 UI Styles, Dark/Light Mode & Language

- **Light / Dark Toggle**: Top-right theme button persists in `localStorage` across tabs. When the site uses **Swiss Industrial Light**, unpinned visitors default to Light mode.
- **Transparent Background**: When enabled by the site admin (`theme_policy` = `2` or `3`), a background toggle appears in the top bar.
- **4 Built-In UI Styles**: `Obsidian Minimal Carbon` (default), `Infra Engineering Orange`, `Terminal Emerald Graphite`, and `Swiss Industrial Light` (configured globally by admins).
- **EN / 中文 Switcher**: Click **EN** / **中文** in the top bar to switch the entire console and manual links between English and Simplified Chinese instantly.

---

## 3. Profile (`#/userinfo`)

![User Profile](../../assets/screenshots/user-profile.png)

### 3.1 Account Settings

- **Read-Only Fields**: `Username`, `Account Role`, `User Group`, `Account Balance`, and `Invite Code`.
- **Actions**:
  - **Top Up**: Jumps to [Shop & Plans (Online Top Up)](04-shop-orders-affiliate.md#12-online-top-up).
  - **Change Password**: Requires `Current Password`. Leaving both `New Password` and `Confirm New Password` blank auto-generates a 12-character strong password. Changing password immediately revokes all other active sessions.
  - **Edit / Generate Invite Code**: Custom codes must be `4–32` unique non-empty characters; **Generate Invite Code** creates a 16-char random code and invalidates the old link.

### 3.2 Plan & Renewal

Shows active resource limits pushed directly to forwarding nodes:

| Field | Behavior & Effective Timing |
|---|---|
| **Current Plan / Expiration** | When expired, rules are marked **Quota Limited** and stopped on nodes. |
| **Traffic** | `Quota Used / Traffic Quota`. |
| **Max Rules** | Maximum rules allowed (`0` = unlimited); enforced on create/import without deleting existing rules on downgrade. |
| **Speed Limit** | Per-user bandwidth cap stored in `B/s`, displayed in `Mbps` (`B/s × 8 ÷ 1,000,000`); `0` = unlimited. |
| **IP Limit** | Maximum distinct client source IPs connected simultaneously across your rules (`0` = unlimited). |
| **Connection Limit** | Maximum concurrent active TCP/UDP connections across your rules (`0` = unlimited). |
| **Renewal Price / Auto-Renew** | When **Auto-Renew** is enabled, the background worker checks every **15 seconds** and automatically renews from balance upon expiry or quota exhaustion, resuming stopped rules immediately. |
| **Manual Renew** | Available whenever `plan_id > 0` (even if the plan was later hidden). Resets `Quota Used` to 0, extends expiry from `max(current_expiry, now)`, and automatically restores stopped TCP/UDP rules. |

### 3.3 Telegram Binding & Notifications

1. **One-Time Bind Command**:
   - Click **Bind Telegram** to generate a **5-minute one-time command** (`/bind <uid>.<48-char-token>`).
   - Send that command via private DM to the site's Telegram Bot to bind your account. Click **Unbind Telegram** to unlink immediately.
2. **Notification Preferences**:
   Click **Edit Notifications** to configure 3 personal Telegram event types:
   | Event (`msg_type`) | Modes | Trigger |
   |---|---|---|
   | **Order Paid (`order_paid`)** | `Disabled (0)` / `Receive (1)` | Plan purchase, manual/auto renewal, online top-up settlement, code redeem. |
   | **Balance / Renewal (`balance`)** | `Disabled (0)` / `Receive (1)` | All order/renewal events plus admin accounting and commission transfers. |
   | **Node Offline (`device_offline`)** | `Disabled (0)` / `All (1)` / `Allow List (2)` | Offline/recovery alerts for **your own Single Tunnel** groups. |

### 3.4 Two-Factor Auth (2FA / TOTP), Password Recovery & Language

- **Two-Factor Auth (2FA / TOTP)**: In **Profile → Two-Factor Auth (2FA)**, click **Enable 2FA** to generate a Base32 secret and `otpauth://` URI for Google Authenticator / Authy, then confirm with a 6-digit code. Enabling outputs **8 one-time recovery codes**—store them safely. If you lose your authenticator device, contact an admin to click **Reset 2FA** in **Users**.
- **Self-Service Password Reset via Telegram**: If your account has Telegram bound and the site Bot is enabled, click **Forgot password?** (`#/forgot-password`) on the sign-in screen to receive a 6-digit one-time code (valid 10 minutes), reset your password, and revoke all existing sessions.
- **Language Switcher (`EN / 中文`)**: Available in the top bar of both Sign-In and Console; persists in `localStorage`.
