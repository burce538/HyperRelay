# Chapter 1: Admin Dashboard, Users & User Groups

---

## 1. Admin Dashboard (`#/admin/main`)

![Admin Dashboard Page](../../assets/screenshots/admin-dashboard.png)

### 1.1 Metrics & Exact Calculation Formulas

- **Header Info**: Displays the master build version (`GET /api/v1/system/info`) and optional queue status (`GET /api/v1/system/info/queue`; returns `disabled: true` when no queue is configured).
- **Core KPIs**:
  | KPI | Calculation Rule |
  |---|---|
  | **Total Users / Device Groups / Rules** | Direct row counts from `users`, `device_groups`, and `forward_rules`. |
  | **Today / Yesterday Site Traffic** | Covers Today and Yesterday only (no monthly/all-time traffic card), split at server `00:00`, computed as `max(total_traffic, sum of billed user traffic, sum of inbound + single-end measured traffic)`. |
  | **Today / Yesterday / This Month / Last Month Recharge Revenue** | Sums finished balance deposit orders (`type = OrderType_DepositToBalance`, status `Finished`), **automatically excluding `AFF_` commission-to-balance transfers** to avoid double counting. |
- **Dual-Dimension Traffic Rankings** (toggle `Today & Yesterday` / `Today` / `Yesterday`; `top_users` defaults to top 20, max 100):
  - **User Billed Traffic Ranking**: Sourced from `user_traffic` (billed bytes after device group multipliers).
  - **Node Measured Traffic Ranking**: Sourced from `node_traffic` (raw bytes forwarded by nodes, without multipliers).
  *(Note: There is currently no per-user-group or per-rule ranking view.)*

---

## 2. User Management (`#/admin/users`) & Managed Rules

![User Management Page](../../assets/screenshots/admin-users.png)

### 2.1 Create & Edit User Field Reference

- **Create User**: Enter only `Username`; the backend assigns initial password **`123456`**, user group `#1` (Default), balance `0.00`, affiliate balance `0.00`, and traffic limit `0`.
- **Edit User Modal (`POST /admin/user/:id`) Full Field Dictionary**:

| Field | Type & Constraints | Purpose & Linkage |
|---|---|---|
| **Username (`username`)** | Required unique string | Updates login credential and affiliate log display. |
| **Balance (`balance`) / Affiliate Balance (`aff_balance`)** | Decimal string (e.g. `100.00`) | Directly overwrites account balances (**does not create an audit order**; to leave an accounting trail, use "Manual Accounting" in Orders or Affiliate Logs). |
| **User Group (`group_id`)** | Select User Group ID | **Immediately determines which public device groups the user can see and use** (matched against `DeviceGroup.enable_for_gid`). |
| **Current Plan (`plan_id`)** | Select Plan ID | Association reference only; to reset expiry and quotas according to a plan, use the dedicated **Edit User Plan** row action below. |
| **Traffic Quota (GB) (`traffic_enable`)** | Non-negative number in GB (`1 GB = 1024³ = 1,073,741,824` bytes) | Input and displayed in GB (supports integers and decimals like `100` or `2.5`) and converted to bytes on submit; if a legacy record has non-integer GB bytes and you leave this field untouched, exact bytes are preserved (**zero drift**). Immediately re-evaluates `used >= enable` to lift or trigger `Quota Limited`. |
| **Used Traffic (Bytes) (`traffic_used`)** | Non-negative integer bytes | Kept in exact bytes for billing reconciliation and troubleshooting; lowering or zeroing immediately re-evaluates quotas and resumes suspended rules. |
| **Expiration (`expire`)** | Unix timestamp in seconds (`0` = never expires) | Setting a past timestamp immediately suspends all user rules; extending it immediately resumes them. |
| **Max Rules (`max_rules`)** | Non-negative integer (`0` = unlimited) | Limits new rule creation only; lowering it does not delete existing rules. |
| **Speed Limit (`speed_limit`)** | Bytes/sec (`B/s`, `0` = unlimited) | Immediately pushed via `PushSubscriptionRules` and enforced per-user on nodes. |
| **IP Limit (`ip_limit`) / Connection Limit (`connection_limit`)** | Non-negative integer (`0` = unlimited) | Pushed immediately to nodes. |
| **Inviter (`inviter`) / Invite Code (`invite_code`) / Invite Config (`invite_config`)** | UID / 4–32 char unique code / JSON | Immediately affects attribution and commission rates for future purchases/renewals. |
| **Allow Single-End (`allow_device`)** | Boolean (`true/false`) | When enabled, allows this user to create single-end tunnels even if global `allow_single_tunnel` is disabled. |
| **Auto Renew (`auto_renew`)** | Boolean | Background scheduler scans expired/exhausted users every 15 seconds and attempts balance auto-renewal. |
| **Banned (`banned`)** | Boolean | Takes effect **immediately**: (1) active sessions are kicked with `401` on the next request and login is blocked; (2) all running rules stop on nodes immediately; (3) Telegram notifications stop. |
| **Admin (`admin`)** | Boolean | Grants or revokes admin privileges (admin sessions last 12 hours; regular user sessions last 7 days). |
| **Note (`note`)** | Text | Internal admin memo. |

*(Note: The user table supports toggling hidden columns such as `aff_balance`, `telegram_id`, `invite_config`, and `allow_device`; users bind/unbind their own Telegram ID in Profile, and admins can force-reset 2FA from the row actions if a user loses their authenticator.)*

![Edit User Modal (Traffic Quota in GB)](../../assets/screenshots/admin-user-edit-gb.png)

### 2.2 High-Frequency Admin Actions & Effects

- **Edit User Plan** (row action): Select a target plan and optionally check:
  - `calc_expire`: automatically extend expiry from `max(current_expire, now)` using the plan cycle;
  - Reset/sync `traffic_enable` (and zero `traffic_used`), `group_id`, `max_rules`, `speed_limit`, `ip_limit`, and `connection_limit`;
  - Immediately pushes updated rules/quotas to nodes.
- **Affiliate Config** (row action): Choose "Follow Site Settings" (clears `user.invite_config`) or **override per promoter** for `Enable`, `Commission Rate (0–100%)`, `Recurring Commission`, and `Require Telegram Bind Before First Purchase`.
- **Reset Password**: Leaving the input blank auto-generates a **20-character high-entropy random password** displayed once; saving **revokes all active sessions** for that user.
- **Reset 2FA**: Force-disables TOTP 2FA if a user lost their authenticator device (recorded in Audit Logs).
- **Manage Rules (`#/admin/users/:id/rules`)**: Click **Manage Rules** on any user row to manage that user's folders, forwarding rules, batch operations, and diagnostics as admin (selectable device groups include site resources plus that user's own single-end tunnels).
- **Search User Rules (Cross-User Batch Ops)**: The top button lets you query rules across all users by `uid`, `rule name`, `inbound`, `outbound`, `listen port`, `target`, and `status`, and perform **cross-user batch pause, resume, route change, tuning, or deletion**.
- **Cleanup Tools & Delete Protection**:
  - **Clean Inactive Users**: Matches only non-admin users with `id > 1`, `group_id = 0`, and `balance = 0`; previews before deleting.
  - **Clean Orphan Rules**: Removes residual rules whose `uid`, inbound `device_group_in`, or non-zero outbound `device_group_out` no longer exists.
  - **Delete User Protection**: `id <= 1` (initial super admin) is protected. Deleting a regular user cascades to sessions, Telegram bind challenges, and rules, and instructs nodes to unload listeners immediately.

---

## 3. User Groups (`#/admin/user_group`)

![User Groups Page](../../assets/screenshots/admin-user-groups.png)

### 3.1 How User Groups Act as the "Permission Hub"

A user group itself holds only `id`, `name`, `show_order`, and read-only `user_count`, yet it is the central bridge connecting **Users, Plans, and Device Groups**:

```mermaid
flowchart LR
    PLAN["Plan (Plan.group_id)"] -->|"Purchase / Redeem / Push Sync"| USER["User (User.group_id)"]
    USER -->|"Controls visibility & access"| DG["Device Group (DeviceGroup.enable_for_gid)"]
    DG -->|"Controls selectable routes"| RULE["Rule Creation & Live Enforcement"]
```

- **Special Group IDs**:
  - `id = 0`: **Ungrouped** (you may explicitly create group ID `0` to give it a custom display name);
  - `id = 1`: **Default User Group** (bootstrapped automatically; newly registered and admin-created users start in `#1`).
  - **Delete Protection & Migration**: `id <= 1` (`0` and `1`) cannot be deleted. Deleting any other group (e.g., `#2 VIP`) atomically migrates all its members back to **`group_id = 1`** and triggers full rule recompilation (rules using `#2`-only nodes stop immediately with `device group access revoked`).
- **Linkage with `DeviceGroup.enable_for_gid`**:
  - When a device group's `Allowed User Groups` is empty, all user groups can view and use it. Once one or more group IDs are selected (e.g., `#2 VIP` only), users outside those groups cannot see the node and API rule creation is rejected.
- **Linkage with `Plan.group_id`**:
  - When a user **purchases/switches a plan** or **redeems a code**, `User.group_id` automatically switches to `Plan.group_id`. *(Note: Renewing the same existing plan does not overwrite an admin-customized `User.group_id` unless an admin runs **Sync Subscriptions (`Push`)** with `update_group` checked.)*
