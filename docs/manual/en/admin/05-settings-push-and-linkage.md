# Chapter 5: System Settings, Telegram Push & Site-Wide Linkage Matrix

---

## 1. System Settings (`#/admin/settings`)

![System Settings Page](../../assets/screenshots/admin-settings.png)

System Settings organizes site-wide configuration into 6 cards persisted in the database `kvs` table (each card includes an "Edit JSON" toggle), plus a shortcut button at the top to **View Audit Logs** (`#/admin/audit_logs`):

### 1.1 Site & Registration (`site_info`)

| Key | Default | Purpose & Downstream Impact |
|---|---|---|
| `title` | `"HyperRelay"` | Site title shown on the login page, sidebar, and overview. |
| `allow_register` | `true` (seed) | Controls whether public user registration is open and whether the "Register" link appears on login. |
| `allow_single_tunnel` | `true` | Global toggle for regular users creating single-end tunnels (when off, only admins and users with `allow_device` enabled may create them). |
| `allow_looking_glass` | `true` | Controls whether `#/looking_glass` is accessible to regular users. |
| `register_policy` | `0` | Registration invite-code policy: `0` Optional, `1` Disabled, `2` Valid invite code required. |
| `register_captcha_policy` | `0` | Registration CAPTCHA: `0` Disabled, `1` Click-text CAPTCHA (requires cache; 5-minute TTL, 15 px click tolerance). |
| `diagnose_hide_ip` | `0` | Whether **Rule Diagnostics** masks real IPs: `0` Show all, `1` Hide for non-admins, `2` Hide for everyone. *(Affects Rule Diagnostics only; does not mask raw ping output in Looking Glass.)* |
| `theme_policy` | `0` | Console background theme: `0` Classic only, `1` Force Transparent, `2` Toggleable (default Classic), `3` Toggleable (default Transparent) (`2`/`3` show the background toggle in the top bar). |
| `ui_style` | `"obsidian"` | **Site-wide console UI style** with 4 built-in presets: `obsidian` (Obsidian Minimal Carbon, default), `infra` (Infra Engineering Orange / Cloudflare-inspired), `emerald` (Terminal Emerald Graphite / Supabase-inspired), and `swiss` (Swiss Industrial Light / Tailscale-inspired). Takes effect site-wide immediately on save. |
| `transparent_theme_bg_desktop` / `_mobile` | `""` | Desktop and mobile-portrait background image URLs for Transparent theme (accepts credential-free `http://` or `https://` URLs only). |

*(Note: Node download endpoint config `/download/hyperrelay_config.json` is a static file on disk rather than a `kvs` row; edit `/opt/hyperrelay/public/download/hyperrelay_config.json` directly on the server if needed.)*

#### Multi-UI Style Selector (4 Built-In Console Presets)

Select a site-wide visual theme in **System Settings → Site & Registration → UI Style**. Saving applies immediately across Login, User Console, and Admin Console:

| Config Value (`ui_style`) | Display Name | Visual Character | Default Light/Dark Policy |
|---|---|---|---|
| `obsidian` | **Obsidian Minimal Carbon (Default)** | Neutral carbon black surfaces + crisp monochrome primary buttons (Linear / Vercel aesthetic) | Follows OS/browser preference |
| `infra` | **Infra Engineering Orange (Cloudflare-inspired)** | Warm charcoal surfaces + engineering orange accents (infrastructure console aesthetic) | Follows OS/browser preference |
| `emerald` | **Terminal Emerald Graphite (Supabase-inspired)** | Deep graphite surfaces + signal emerald accents (developer ops terminal aesthetic) | Follows OS/browser preference |
| `swiss` | **Swiss Industrial Light (Tailscale-inspired)** | Warm industrial paper white + deep teal accents (crisp high-contrast daylight aesthetic) | Defaults to **Light Mode** for visitors without a locked local preference |

- **Combining with Light/Dark Toggle & Transparent Backgrounds**: All 4 styles support both light and dark modes; individual users can override with the top-bar **Light/Dark button** (saved in `localStorage`). When `theme_policy` enables a transparent background image, frosted glass layers automatically adapt to the active style.
- **Backward Compatibility**: Selecting the default `obsidian` omits `ui_style` from the saved JSON to keep configuration clean.

![Obsidian Minimal Carbon Style](../../assets/screenshots/ui-style-obsidian.png)

![Infra Engineering Orange Style](../../assets/screenshots/ui-style-infra.png)

![Terminal Emerald Graphite Style](../../assets/screenshots/ui-style-emerald.png)

![Swiss Industrial Light Style](../../assets/screenshots/ui-style-swiss.png)

### 1.2 Site Notice (`site_notice`)

Supports simple Markdown (`# Headings`, `- Lists`) and a safe HTML tag subset (dangerous tags like `script`/`iframe`/`svg` are stripped automatically). Includes a live preview in the editor and displays immediately on every user's Overview page.

### 1.3 Affiliate & Invite (`invite_config`)

| Key | Default | Description |
|---|---|---|
| `enable` | `true` | Global affiliate commission master switch. |
| `commission_rate` | `10%` (`"0.10"`) | Commission rate (`0–100%` in UI, stored as `0–1` decimal). |
| `cycle` | `false` | When enabled, pays commission on **every purchase/renewal**; when disabled, pays on first purchase only. |
| `force_bind_telegram` | `false` | When enabled, referred users must **bind Telegram before their first balance plan purchase/switch** (renewals and redeem codes are exempt). |

*(Per-promoter overrides set in "Users → Affiliate Config" take precedence over these global defaults.)*

### 1.4 Online Payments (`payment_info`)

- **Minimum Deposit (`min_deposit`)**: Default `10`.
- **Payment Gateways (`gateways`)**: Supports multiple ordered gateways with `name`, `type` (**`epay`** and **`epusdt`** for automated USDT TRC20/BEP20 settlement), `enable`, `url` (gateway base URL, cannot start with `/api/`), `pid` (merchant ID; **required for ePay, optional for EPUSDT**), `secret` (signing secret / EPUSDT API token), `callback_host` (public callback origin: ePay uses `/api/v1/payment/epay/notify`, EPUSDT uses `/api/v1/payment/epusdt/notify`), and `fee_ratio` (e.g., `0.02` adds a 2% surcharge).
- **Important Notes**: EPUSDT caches the checkout URL per order so clicking "Continue Payment" reuses the existing transaction without creating duplicates. Async callbacks strictly validate MD5 signatures, paid amounts, and `status=2`, crediting idempotently. Legacy mock payment endpoints are permanently disabled (HTTP `410`).

### 1.5 Automated Scheduled Backups (`auto_backup_config`)

- Enable online consistent SQLite hot backups (using `VACUUM INTO`, zero forwarding downtime) with configurable interval (hours), retention count, and backup directory (defaults to `backups/` beside the database file, auto-pruning excess old backups).
- Click **Backup Now** to trigger an on-demand backup and browse existing archives. Hosts installed via the one-click script can also manage systemd/cron backups via `hyperrelay backup-cron enable [hours] [keep]`.

### 1.6 Prometheus Monitoring Metrics (`metrics_config`)

- Disabled by default (`GET /metrics` returns `404`). Once enabled with a strong random **Bearer Token** (or injected via `METRICS_TOKEN`), scrape `GET /metrics` (using header `Authorization: Bearer <token>` or `?token=<token>`) from Prometheus / Grafana to export build info, online/total nodes, user/rule/open-order counts, and today/yesterday traffic & revenue.

### 1.7 Operation Audit Logs (`#/admin/audit_logs`) & Admin 2FA Reset

- **Operation Audit Logs**: Automatically records all successful admin write operations (manual accounting/callback, user CRUD/ban/password reset/2FA reset, device group/plan/user group/system settings edits, remote terminal & OTA updates). Sensitive keys (`password`/`secret`/`token`/`key`/`totp`) in payloads are auto-redacted to `[REDACTED]`. Access via **View Audit Logs** on the Admin Dashboard or System Settings to filter by admin, action, or keyword.
- **Emergency 2FA Reset**: If a user loses their authenticator app, click **Reset 2FA** on their row in **Users** (`#/admin/users`) to forcibly remove 2FA (logged in Audit Logs).

---

## 2. Push Settings (`#/admin/push_settings`)

![Push Settings Page](../../assets/screenshots/admin-push-settings.png)

### 2.1 Telegram Bot Configuration (`telegram-bot-config`)

| Field | Description |
|---|---|
| **Enable (`enable`)** | Master switch; active once enabled with a valid `token`. |
| **Bot Token (`token`)** | Validated against `digits:alphanumeric-dash` (issued by Telegram `@BotFather`). |
| **Bot Username (`bot_username`)** | Optional, e.g. `@OurHyperRelayBot` (auto-strips `https://t.me/` prefix); displayed as a clickable link in the user bind dialog. |
| **Webhook URL (`webhook_url`)** | When filled (use "Auto-Fill Webhook" for `/api/v1/guest/telegram/webhook`), the master calls Telegram `setWebhook`. **When left blank, the master calls `deleteWebhook` and switches to 3-second long polling (`getUpdates`)** — ideal when the panel cannot expose a public webhook. |
| **Webhook Secret (`webhook_secret`)** | 32–256 valid characters; if blank, the master derives a stable secret from the Bot Token. |
| **API Base URL (`api_base_url`)** | Defaults to `https://api.telegram.org`; set a reverse proxy URL if the panel cannot reach Telegram directly. |

### 2.2 Admin Subscriptions (`channel = 0`)

After binding their own account via Telegram `/bind`, admins can subscribe to site-wide operational alerts:
- **Payment Received (`income`)**: `Off (0)` / `Receive (2)` — fires on online deposit completion or admin manual callback confirmation.
- **Node Offline & Recovery (`updown`)**: `Off (0)` / `Whitelist (1)` (listed device group IDs only) / `Blacklist (2)` (all device groups except listed IDs).

### 2.3 Node Offline Alert Policy & Grace Precedence (`device-offline-notify-config`)

Controls how long a node's heartbeat may lapse before it is declared offline and triggers an alert, supporting both global defaults and per-device-group overrides (**constraint: when both are enabled, `Retention Period` must be strictly greater than `Grace Period`**):

**Precedence from highest to lowest**:
1. Per-device-group `groups[<gid>]` grace / retention (if enabled and `> 0`);
2. Global `default` grace / retention in Push Settings (if enabled and `> 0`);
3. `offline-node-time` / `offline-node-retention-time` in master `config.yml`;
4. Fallback: grace uses the device group's own `controlTimeout(down_sec)` (minimum 30 s), and retention defaults to `24 hours`.

The master scans node heartbeats every 2 seconds, triggers a single offline alert upon timeout (tracking `pendingRecovery` to prevent spam), and immediately sends a recovery notice once the node reconnects.

---

## 3. Site-Wide Core Field Linkage Matrix ("What Happens If I Change This?")

Use this reverse index to verify downstream effects whenever you modify a key parameter:

| Modified Configuration | Directly Affected Modules & Behavior | Propagation |
|---|---|---|
| **User `group_id`** or **Deleting a User Group** | User's accessible public device groups; **existing rules** violating the new `enable_for_gid` stop immediately | **Real-time** |
| **User `banned` / `expire` / `traffic_enable` / `traffic_used`** | Login session (ban kicks with `401` immediately) and all owned rules (`Quota Limited` suspend & auto-resume) | **Real-time** |
| **User `speed_limit` / `ip_limit` / `connection_limit`** | Bandwidth and concurrency caps enforced by nodes across all of the user's rules | **Real-time** |
| **Editing Plan Parameters** | **Affects new purchases/renewals only**; click **Sync Subscriptions** on the plan row to update existing subscribers | **Manual Push required** |
| **Device Group `port_range`** | Port validation for new rules + **existing rules** outside the new range stop on nodes | **Real-time** |
| **Device Group `direct_policy` / `allowed_in` / `allowed_out`** | Selector dropdown filtering + non-compliant **existing rules** stop on nodes | **Real-time** |
| **Device Group `connect_host` (with/without port)** | Inbound dials the new target immediately; **outbound custom port changes require restarting the outbound node unless `-ws-port` was fixed** | **Inbound immediate / Outbound port restart** |
| **Device Group `ratio`** | Newly reported traffic is immediately billed at the new ratio (historical usage untouched) | **Real-time** |
| **Device Group `fallback_group`** | Immediately recalculates and pushes primary/fallback security authorizations and inbound failover targets | **Real-time** |
| **Device Group `down_sec`** | Rule compiler and probe read new value immediately; active WS `SetReadDeadline` updates on reconnect | **Semi-immediate (WS reconnect)** |
| **Setting Node Weight to `0`** (in Probe) | Master treats node as disabled and immediately fails over to fallback or suspends affected rules | **Real-time** |
| **Adding/Editing "Same-Host IP" Rule Targets** | Backend recalculates `--allow-targets` for the outbound; **re-run the updated Deploy command on existing nodes to refresh startup whitelist** | **Re-run Deploy command** |
| **System Settings `ui_style`** | Site-wide console theme across Login, User & Admin views (`obsidian` / `infra` / `emerald` / `swiss`; `swiss` defaults to light mode for unset visitors) | **Real-time** |
| **System Settings `allow_register` / `register_policy` / `captcha`** | Registration link visibility, form fields, and server-side registration validation | **Real-time** |
