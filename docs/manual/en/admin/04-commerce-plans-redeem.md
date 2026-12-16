# Chapter 4: Plans, Orders, Affiliate & Redeem Codes

This chapter covers commercial plans, accounting records, commission payouts, and the exact traffic billing & quota enforcement engine.

---

## 1. Plan Management (`#/admin/plans`)

![Plan Management Page](../../assets/screenshots/admin-plans.png)

### 1.1 Field Reference

| Field | Type & Default | Description |
|---|---|---|
| **Name (`name`) / Description (`desc`)** | Required string / Text | Plan title and detailed description shown in the Store. |
| **Type (`type`)** | `PlanType_Month` (default) / `PlanType_Day` / `PlanType_TrafficPack` / `PlanType_TrafficPack_CanStacked` | `Month`/`Day` add `multiple × (30 or 1)` days; both `TrafficPack` types set user expiry to `0` (unlimited time), with `CanStacked` adding to `traffic_enable` without resetting `traffic_used`. |
| **Price (`price`)** | Decimal string, default `0.00` | Balance deducted on purchase or renewal. |
| **Cycle Multiplier (`multiple`)** | Integer `>= 1` (default `1`) | Applies to Monthly/Daily plans only (e.g., Monthly × `3` = `90` days). |
| **Bound User Group (`group_id`)** | Default `1` | Users automatically switch into this group upon buying or redeeming the plan (controls accessible public device groups). |
| **Traffic Quota (GB) (`traffic`)** | Non-negative number in GB (`1 GB = 1024³ = 1,073,741,824` bytes; backend default `500 GiB`) | Input and displayed directly in **GB** (supports integers and decimals such as `0.5` = `512 MiB`, `100` = `107,374,182,400 B`; rejects negatives). Automatically converted to bytes on submit; unchanged values preserve exact original bytes (**zero rounding drift**). Written to user `traffic_enable` on purchase, renewal, or Sync Subscriptions (added for stackable packs). |
| **Max Rules (`max_rules`) / Speed Limit (`speed_limit`) / IP Limit (`ip_limit`) / Connection Limit (`connection_limit`)** | Integer / `B/s` (`0` = unlimited) | Applied to users and pushed to forwarding nodes on purchase, renewal, or Sync Subscriptions. |
| **Hidden (`hide`) / Sort Order (`show_order`)** | Boolean (default `false`) / Integer | Hidden plans are omitted from the Store, **but existing subscribers can still manually or automatically renew them**. |

![Edit Plan Modal (Traffic Quota in GB)](../../assets/screenshots/admin-plan-edit-gb.png)

### 1.2 "Sync Subscriptions (`Push`)" Explained

Click **Sync Subscriptions** (`POST /admin/shop/plan/:id/push`) on any plan row to batch-push its latest parameters to **all existing users whose `plan_id == this plan ID`**:
- **Check `Sync Traffic (update_traffic)`**: Updates `traffic_enable = plan.traffic` (**does NOT reset each user's `traffic_used`**).
- **Check `Sync User Group (update_group)`**: Updates `users.group_id = plan.group_id`.
- **Check `Sync Max Rules (update_max_rules)`**: Updates `users.max_rules = plan.max_rules` (affects future rule creation only).
- **Check `Sync Speed & Connection Limits (update_limits)`**: Updates `speed_limit`, `ip_limit`, and `connection_limit`.
- On submit, the master immediately pushes updated quotas and start/stop states to all nodes hosting those users' active rules.

---

## 2. Order Management (`#/admin/orders`)

![Order Management Page](../../assets/screenshots/admin-orders.png)

- **Site-Wide Filtering**: Supports all user-side filters (`Order No.`, `Description`, `Amount`, `Type`, `Status`) plus exact filtering by **User ID (`uid`)**.
- **Manual Accounting**: Enter target `UID`, adjustment amount (positive credits balance, negative deducts; resulting balance cannot be negative), and memo. The UI previews the post-adjustment balance, and the backend writes a completed `OrderType_Accounting` (`MANUAL_`) order plus sends a personal `balance` notification.
- **Confirm Payment (Manual Callback)**: For `Pending (OrderStatus_Open)` online deposit orders (`OrderType_DepositToBalance`), admins who verified receipt off-band can click **Confirm Payment** (`POST /admin/shop/order/:id/manual_callback`) to idempotently credit the account, finalize the order, and fire `income`/`order_paid`/`balance` alerts.
- **Delete Orders**: Single or batch hard-delete of order rows (**deletes records only; never rolls back credited balances or plans**).

---

## 3. Affiliate Logs (`#/admin/afflog`)

![Admin Affiliate Logs Page](../../assets/screenshots/admin-afflog.png)

- View all site-wide commission grants (`AffiliateLogType_Commission`), manual adjustments (`AffiliateLogType_Accounting`), and commission-to-balance transfers (`AffiliateLogType_Deposit`), with exact `uid` filtering.
- Supports **Manual Accounting** to credit/debit a user's `aff_balance` (cannot drop below 0) with an audit log entry, as well as single/batch record deletion.
- Commission config precedence: **Inviter's personal `user.invite_config`** (configured in User Management) **>** **Global `invite_config`** (configured in System Settings).

---

## 4. Redeem Code Management (`#/admin/redeem`)

![Redeem Code Management Page](../../assets/screenshots/admin-redeem.png)

- **Design Scope**: All redeem codes in HyperRelay are **plan redemption / discount codes** (there are no balance-only top-up codes). Each code binds a `Plan ID (plan_id)`, a `Discount Ratio (discount_ratio)` (`0–1`, where `0` = free redemption, `0.5` = 50% off paid from balance, `1` = full price), and `Uses Remaining (count)` (default `1`).
- **Batch Import & Upsert**: In **Import Codes**, enter one code string per line. If an imported `code` already exists in the database, the backend performs an **`UPSERT` overwrite** of its plan, discount, and count.
- **No Expiry & Hard Deletion**: `RedeemCode` currently has **no expiration field**. Each redemption decrements `count` by 1; when **`count <= 0`, the code row is permanently hard-deleted**. There is no separate redemption history table — filter Orders by prefix `REDEEM_` to audit past redemptions.

---

## 5. Exact Traffic Billing Formula & Quota Enforcement Linkage

Understanding this engine makes it straightforward to answer user questions about traffic accounting:

1. **Billing Formula** (`internal/master/service/traffic_billing.go#L30-L46`):
   $$\text{User Billed Bytes} = \left\lfloor \text{Raw Node Reported Bytes} \times (\text{Inbound Ratio} + \text{Outbound Ratio}) + \text{Previous Remainder} \right\rfloor$$
   - Direct rules (`device_group_out = 0`) use an outbound ratio of `0`; tunneled rules use `inbound_ratio + outbound_ratio` (empty/invalid ratios default to `1.0`).
   - Fractional sub-byte remainders are preserved in `forward_rules.billing_remainder` across batches so small packets and restarts never lose precision.
   - **Counter Separation**: `forward_rules.traffic_used` and `device_groups.traffic_used` record **raw forwarded bytes**; only `users.traffic_used` accumulates **ratio-multiplied billed bytes**.
2. **Instant Quota Suspension & Automatic Recovery**:
   - After nodes report traffic, the master flushes to the database every **5 seconds** and immediately runs `enforceQuotas()`: any user matching `(expire > 0 && expire <= now) || (traffic_enable > 0 && traffic_used >= traffic_enable)` has their rules re-pushed immediately (**both TCP and UDP forwarding stop on the inbound node**, the UI shows `Quota Limited`, and outbound authorizations are revoked).
   - As soon as the user **renews their plan**, **purchases a new plan / stackable traffic pack**, or an admin raises their quota, the master immediately re-pushes rules and **automatically restores both TCP and UDP forwarding** without manual edits or restarts.
