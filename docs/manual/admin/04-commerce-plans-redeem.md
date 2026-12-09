# 第 4 章：套餐、订单、返佣与卡密管理

本章覆盖站内商业化、账务流水、返佣结算以及流量计费的核心规则。

---

## 1. 套餐管理（`#/admin/plans`）

![套餐管理页面](../assets/screenshots/admin-plans.png)

### 1.1 字段字典

| 字段 | 类型与默认值 | 说明 |
|---|---|---|
| **名称 (`name`) / 描述 (`desc`)** | 必填字符串 / 文本 | 商城展示用标题与详细介绍。 |
| **类型 (`type`)** | `PlanType_Month`（月付，默认）/ `PlanType_Day`（天付）/ `PlanType_TrafficPack`（一次性流量包）/ `PlanType_TrafficPack_CanStacked`（可叠加流量包） | `Month`/`Day` 按 `multiple × (30 或 1)` 天累计到期；两种 `TrafficPack` 均把用户到期时间设为 `0`（不限期），区别在于 `CanStacked` 购买时累加 `traffic_enable` 而不清零 `traffic_used`。 |
| **价格 (`price`)** | 字符串金额，默认 `0.00` | 购买与续费时扣除的用户账户余额面额。 |
| **周期倍数 (`multiple`)** | 整数 `>= 1`（默认 `1`） | 仅对月付/天付生效（如月付+倍数 `3` = `90` 天）。 |
| **绑定用户组 (`group_id`)** | 默认 `1` | 购买或兑换该套餐后，用户账号自动切入该用户组（决定能用哪些公共设备组）。 |
| **流量额度（GB） (`traffic`)** | 非负数字（单位 GB，`1 GB = 1024³ = 1,073,741,824` 字节；新建后端默认 `500 GiB`） | 界面直接按 **GB** 填写与回填展示，支持整数与小数（如 `0.5` = `512 MiB`、`100` = `107,374,182,400 B`），拒绝负数；提交自动换算为字节落盘，未修改该字段时保留原精确字节（零舍入漂移）。购买、续费或同步订阅时写入用户 `traffic_enable`（可叠加流量包则累加）。 |
| **最大规则数 (`max_rules`) / 限速 (`speed_limit`) / IP 上限 (`ip_limit`) / 连接上限 (`connection_limit`)** | 整数 / `B/s`（`0` 为不限） | 随购买、续费或“同步订阅”下发至用户并应用到节点转发规则。 |
| **隐藏 (`hide`) / 排序 (`show_order`)** | 布尔（默认 `false`）/ 整数 | 设为隐藏后不再在商城列表展示，**但已持有该套餐的存量用户仍可正常手动或自动续费**。 |

![编辑套餐弹窗（流量额度按 GB 输入）](../assets/screenshots/admin-plan-edit-gb.png)

### 1.2 “同步订阅（Push）”功能详解

点击套餐行的 **同步订阅** 按钮（`POST /admin/shop/plan/:id/push`），可选择将当前套餐的最新配置批量推送到**所有 `plan_id == 当前套餐ID` 的存量用户**：
- **勾选 `同步流量 (update_traffic)`**：更新 `traffic_enable = 套餐流量`（**注意：不会清零用户已用的 `traffic_used`**）。
- **勾选 `同步用户组 (update_group)`**：更新 `users.group_id = plan.group_id`。
- **勾选 `同步规则数 (update_max_rules)`**：更新 `users.max_rules = plan.max_rules`（只影响之后新建规则）。
- **勾选 `同步速率与连接限制 (update_limits)`**：更新 `speed_limit`、`ip_limit`、`connection_limit`。
- 提交后主控立刻向涉及用户所有运行中规则的节点下发新配额与启停状态。

---

## 2. 订单管理（`#/admin/orders`）

![订单管理页面](../assets/screenshots/admin-orders.png)

- **全站筛选**：除了用户端支持的按 `订单号`、`说明`、`金额`、`类型`、`状态` 过滤外，管理员额外支持按 **用户 ID (`uid`)** 精确筛选。
- **手工记账**：直接输入目标 `UID`、调整金额（正数为加余额、负数为扣余额；扣款后不可为负）与备注说明。前端会自动预览调账后余额，后端生成一条 `OrderType_Accounting`（`MANUAL_` 前缀）的已完成订单并发送个人 `balance` 余额变动通知。
- **确认收款（手动回调）**：对于处于 `待支付 (OrderStatus_Open)` 的在线充值订单（`OrderType_DepositToBalance`），管理员核实已收款后可直接点击 **确认收款**（`POST /admin/shop/order/:id/manual_callback`），幂等完成上分、记账并推送 `income`/`order_paid`/`balance` 通知。
- **删除订单**：支持单条或批量物理删除记录（**仅删流水，不会回滚已发放余额或套餐**）。

---

## 3. 返佣记录（`#/admin/afflog`）

![管理员返佣记录页面](../assets/screenshots/admin-afflog.png)

- 查看全站佣金发放（`AffiliateLogType_Commission`）、人工调账（`AffiliateLogType_Accounting`）与佣金转余额（`AffiliateLogType_Deposit`）流水；支持按 `uid` 精确过滤。
- 支持 **手工记账**：直接增减指定用户的 `aff_balance`（调整后不可低于 0）并留存日志；以及单条/批量删除记录。
- 返佣比例读取优先级：**邀请人个人 `user.invite_config`**（在用户管理行操作配置） **>** **全站默认 `invite_config`**（在系统设置配置）。

---

## 4. 兑换码管理（`#/admin/redeem`）

![兑换码管理页面](../assets/screenshots/admin-redeem.png)

- **功能定位**：目前系统内的卡密**均为套餐兑换/折扣码**（不存在单纯充值余额的卡密），需绑定一个 `套餐ID (plan_id)`、设置 `折扣比例 (discount_ratio)`（`0–1`，`0` 表示免费全额兑换，`0.5` 表示按原价五折从余额扣款，`1` 表示原价）和 `可用次数 (count)`（默认 `1`）。
- **批量导入与覆盖机制**：在 **导入卡密** 弹窗中每行填写一个卡密字符串（需自行生成或粘贴好字符列表）；若导入的卡密 `code` 与库内已有记录冲突，后端会自动执行 **`UPSERT` 覆盖更新**其绑定套餐、折扣与可用次数。
- **无过期字段与硬删除机制**：`RedeemCode` 模型目前**没有过期时间字段**；每次被用户兑换后 `count` 减 1，当 **`count <= 0` 时该卡密行会被物理硬删除**，且没有单独的独立兑换明细表（可在订单列表搜索前缀 `REDEEM_` 查看历史兑换消费订单）。

---

## 5. 流量计费精确公式与配额停转联动

理解这套引擎可以精确回答用户“为什么用量和预期不同”的疑问：

1. **计费公式**（`internal/master/service/traffic_billing.go#L30-L46`）：
   $$\text{用户本次扣除额度} = \left\lfloor \text{节点上报原始字节} \times (\text{入口倍率} + \text{出口倍率}) + \text{历史余数} \right\rfloor$$
   - 直连规则（`device_group_out = 0`）出口倍率为 `0`；经过出口设备组时为 `入口倍率 + 出口倍率`（倍率为空或非法时按 `1.0` 计）。
   - 不足 1 字节的分数部分会精确保留到 `forward_rules.billing_remainder` 跨批次结转，小包/重启均不丢精度。
   - **计数器区分**：`forward_rules.traffic_used` 与 `device_groups.traffic_used` 累加的是**原始转发字节**；只有 `users.traffic_used` 累加的是**乘完倍率后的计费字节**。
2. **即时超限停转与自动恢复**：
   - 节点流量上报后，主控每 **5 秒**批量落库一次，随后立即触发 `enforceQuotas()`：一旦发现用户满足 `(expire > 0 && expire <= now) || (traffic_enable > 0 && traffic_used >= traffic_enable)`，会立刻向对应入口节点重新下发规则（节点侧同时停止 **TCP 与 UDP** 监听转发，前端列表显示 `额度受限`），同时撤销出口节点上该规则的安全授权。
   - 用户**续费当前套餐**、**购买新套餐 / 叠加流量包**，或管理员上调额度后，主控会立即重新下发并**自动恢复 TCP 与 UDP 转发**，无需手工编辑或重启规则。
