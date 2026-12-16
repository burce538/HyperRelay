# Chapter 4: Shop, Orders & Affiliate

This chapter covers the complete user-side commercial flow: **Shop (`#/shop`)**, **My Orders (`#/orders`)**, and **Affiliate (`#/afflog`)**.

---

## 1. Shop (`#/shop`)

![Shop Page](../../assets/screenshots/user-shop.png)

### 1.1 Four Plan Types & Purchase/Renewal Rules

All plans are purchased using your **Account Balance** (if your balance is insufficient, click **Top Up** on this page first):

| Plan Type | Expiration Calculation | Traffic & Quota Behavior on Purchase / Switch |
|---|---|---|
| **Monthly (`PlanType_Month`)** | Adds `multiple × 30 days` starting from `max(current_expire, now)` | Overwrites `traffic_enable = plan.traffic`, **resets `traffic_used = 0`**, and updates `plan_id`, `group_id`, speed limit, and max rules. |
| **Daily (`PlanType_Day`)** | Adds `multiple × 1 day` starting from `max(current_expire, now)` | Same as above. |
| **One-Time Traffic Pack (`PlanType_TrafficPack`)** | **Clears expiry (`expire = 0`)** — valid until exhausted | Overwrites `traffic_enable = plan.traffic`, **resets `traffic_used = 0`**, and switches `plan_id` and `group_id`. |
| **Stackable Traffic Pack (`PlanType_TrafficPack_CanStacked`)** | **Clears expiry (`expire = 0`)** | **Stacks traffic**: `traffic_enable = current_enable + plan.traffic` while **preserving `traffic_used`** — ideal for topping up quota before exhaustion. *(Note: Clicking manual Renew on this plan in Profile resets it to a single pack and zeroes `traffic_used`.)* |

> **Before Purchasing**:
> - Immediately after purchase, the master pushes updates to nodes and automatically restores any forwarding rules previously marked **Quota Limited**.
> - **First-Purchase Telegram Requirement**: If your inviter's policy requires binding Telegram first and you have not completed [Telegram Binding](01-account-and-overview.md#33-telegram-binding-notifications), your first balance plan purchase/switch will prompt you to bind Telegram in Profile first.
> - **Switching Plans Caution**: Buying a non-stackable Traffic Pack while on a Monthly plan sets `expire = 0` and overwrites your total quota. To add extra data without replacing your existing plan, choose a **Stackable Traffic Pack**.

### 1.2 Online Top Up

Click **Top Up** in the top-right corner (available whenever the administrator has enabled at least 1 payment gateway such as `ePay` or `EPUSDT`):
- **Minimum Deposit**: Governed by `min_deposit` in System Settings (default `10`).
- **Gateway Fee**: If a gateway defines `fee_ratio` (e.g., `2%`), checkout charges `deposit_amount + fee`, while your account balance is credited the exact **deposit amount** (e.g., topping up `100` with a `2%` fee charges `102` and credits `100.00`).
- Submitting redirects to the payment checkout page; once the payment callback arrives, the order completes automatically and sends a Telegram notification.

### 1.3 Redeem Code

Click **Redeem Code** for a two-step verified redemption (preventing accidental balance deduction):
1. Enter your redeem code to preview the bound **Plan Name** and **Discounted Price** (discount ratio `0` = `0.00` free redemption; `0.5` = 50% off deducted from balance).
2. Confirm to deduct any discounted balance and immediately activate the plan, decrementing the code's remaining uses by `1` (exhausted codes are deleted automatically). *(Redeem codes do not trigger affiliate commissions.)*

---

## 2. My Orders (`#/orders`)

![My Orders Page](../../assets/screenshots/user-orders.png)

### 2.1 Order Types & Statuses

| Field | Values |
|---|---|
| **Type (`type`)** | **Balance Deposit (`OrderType_DepositToBalance`)**: Online top-up (`DEP_`) or affiliate transfer (`AFF_`)<br>**Plan Purchase / Renewal (`OrderType_PurchaseByBalance`)**: Purchase (`PURCHASE_`), renewal (`RENEW_`), redeem (`REDEEM_`)<br>**Manual Accounting (`OrderType_Accounting`)**: Admin balance adjustment (`MANUAL_`) |
| **Status (`status`)** | **Pending (`OrderStatus_Open`)**: Awaiting payment callback (does not auto-close)<br>**Finished (`OrderStatus_Finished`)**: Credited or deducted and active<br>**Closed (`OrderStatus_Closed`)**: Canceled by user |

### 2.2 Common Actions & Filtering

- Filter by **Order No.**, **Description**, **Amount**, **Type**, and **Status**, and sort by created time, paid time, or amount.
- Click **Details (👁)** on any row to view complete order metadata and copy the order number.
- For **Pending** deposit orders, click **Continue Payment** to reopen the checkout URL, or **Cancel Order** to close it.

---

## 3. Affiliate (`#/afflog`)

![Affiliate Page](../../assets/screenshots/user-affiliate.png)

### 3.1 Referral Link & Commission Model

- The top of the page displays your `Available Commission Balance` and personal referral link (`https://domain/console/#/register/<invite_code>`). Click to copy and share.
- To customize or rotate your invite code, click **Configure Invite Code in Profile** (see [Chapter 1](01-account-and-overview.md#31-account-settings)).

### 3.2 When Are Commissions Credited?

- **Instant Settlement (No Hold Period)**: Whenever a referred user purchases or renews a plan using account balance (excluding redeem codes) with paid amount `> 0`, the system computes `round(paid_amount × commission_rate)` within the **same database transaction** (minimum `0.01`) and credits your `aff_balance` immediately.
- **First-Order vs Recurring Commission**: Controlled by site settings (or your personal admin override):
  - `cycle = false` (default): Commission is paid on the invitee's **first purchase only**.
  - `cycle = true`: Commission is paid on every purchase, manual renewal, and auto-renewal.

### 3.3 Transfer Commission to Balance

Click **Transfer to Balance** in the top-right corner:
- Enter an amount up to your current `aff_balance`. Confirming immediately deducts `aff_balance`, credits the same amount to your `balance`, records an `AFF_` deposit order and affiliate log entry, and triggers a personal `balance` Telegram alert if subscribed. Transferred balance can be spent immediately on plans or renewals.
