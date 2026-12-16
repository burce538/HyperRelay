# 第 5 章：系统设置、Telegram 推送与全站联动总表

---

## 1. 系统设置（`#/admin/settings`）

![系统设置页面](../assets/screenshots/admin-settings.png)

系统设置将全站配置分 6 张卡片持久化在数据库 `kvs` 表中（每张卡片均提供“编辑 JSON”切换），并在顶部提供一键进入 **查看审计日志**（`#/admin/audit_logs`）入口：

### 1.1 站点与注册（`site_info`）

| 键名 | 默认值 | 作用与上下游影响 |
|---|---|---|
| `title` | `"HyperRelay"` | 控制台登录页、侧边栏、概览页展示的站点标题。 |
| `allow_register` | `true`（引导种子） | 控制是否开放用户注册及登录页是否显示“注册账号”链接。 |
| `allow_single_tunnel` | `true` | 全站是否允许普通用户自建单端隧道（关闭后仅管理员与单独开过 `allow_device` 的用户可建）。 |
| `allow_looking_glass` | `true` | 控制普通用户与界面是否开放 `#/looking_glass` 网络拨测模块。 |
| `register_policy` | `0` | 注册邀请码策略：`0` 可选邀请码、`1` 禁止使用邀请码、`2` 必须使用有效邀请码。 |
| `register_captcha_policy` | `0` | 注册人机验证：`0` 关闭、`1` 开启点选文字验证码（需缓存支持，5 分钟过期，15 像素点击容差）。 |
| `diagnose_hide_ip` | `0` | **规则诊断**中是否脱敏真实 IP：`0` 不隐藏、`1` 对非管理员隐藏、`2` 对所有用户隐藏。（*注：仅作用于“规则诊断”，不影响“网络拨测”返回的原始 ping 输出。*） |
| `theme_policy` | `0` | 控制台背景主题：`0` 仅经典主题、`1` 强制透明主题、`2` 可切换且默认经典、`3` 可切换且默认透明（`2`/`3` 在顶部栏显示背景切换按钮）。 |
| `ui_style` | `"obsidian"` | **全站控制台界面风格**，内置 4 套视觉风格可选：`obsidian`（Obsidian 极简碳灰，默认）、`infra`（Infra 工程橙灰 / Cloudflare 风）、`emerald`（Terminal 翠绿石墨 / Supabase 风）、`swiss`（Swiss 工业亮灰 / Tailscale 风）。保存后立即对全站生效。 |
| `transparent_theme_bg_desktop` / `_mobile` | `""` | 透明主题下桌面端与移动端竖屏使用的背景图 URL（仅接受 `http://` 或 `https://` 无凭据 URL）。 |

*(注：节点安装包下载地址配置 `/download/hyperrelay_config.json` 为磁盘静态文件，不存储在 `kvs` 中，如需修改需直接编辑服务器 `/opt/hyperrelay/public/download/hyperrelay_config.json`。)*

#### 多 UI 风格选择（4 套内置控制台风格）

在 **系统设置 → 站点与注册 → 界面风格** 下拉框中可一键切换全站视觉风格，保存后所有页面（含登录页、用户端与管理端）即时生效：

| 配置值 (`ui_style`) | 界面名称 | 视觉定位 | 默认明暗策略 |
|---|---|---|---|
| `obsidian` | **Obsidian 极简碳灰（默认）** | 中性碳黑底色 + 高对比黑白主按钮（Linear / Vercel 极简质感） | 跟随浏览器系统明暗偏好 |
| `infra` | **Infra 工程橙灰（Cloudflare 风）** | 暖炭灰底色 + 工程橙主点缀（基础设施控制台质感） | 跟随浏览器系统明暗偏好 |
| `emerald` | **Terminal 翠绿石墨（Supabase 风）** | 深石墨底色 + 信号翠绿主点缀（开发者运维终端质感） | 跟随浏览器系统明暗偏好 |
| `swiss` | **Swiss 工业亮灰（Tailscale 风）** | 温润工业白纸 + 深海青 Teal 点缀（清爽高对比办公风） | 未手动锁定主题的访客**默认浅色** |

- **与明暗按钮及透明背景的组合**：4 套风格均完整适配亮色与暗色两套配色，终端用户仍可随时点击顶部栏的 **明暗主题按钮**（偏好保存在浏览器 `localStorage`）按个人习惯覆盖；若同时配置了 `theme_policy` 透明背景图，透明毛玻璃层次会自动适配当前所选风格。
- **向后兼容**：选回默认的 `obsidian` 保存时，前端会省略 `ui_style` 字段以保持配置 JSON 简洁。

![Obsidian 极简碳灰风格](../assets/screenshots/ui-style-obsidian.png)

![Infra 工程橙灰风格](../assets/screenshots/ui-style-infra.png)

![Terminal 翠绿石墨风格](../assets/screenshots/ui-style-emerald.png)

![Swiss 工业亮灰风格](../assets/screenshots/ui-style-swiss.png)

### 1.2 站点公告（`site_notice`）

支持 Markdown 简易语法（`# 标题`、`- 列表`）及安全 HTML 标签子集（自动过滤 `script`/`iframe`/`svg` 等危险标签）；保存弹窗带实时预览，保存后立刻展示在所有用户的概览页。

### 1.3 邀请返佣（`invite_config`）

| 键名 | 默认值 | 说明 |
|---|---|---|
| `enable` | `true` | 全站返佣总开关。 |
| `commission_rate` | `10%` (`"0.10"`) | 返佣比例（界面填 `0–100%`，后端存 `0–1` 小数）。 |
| `cycle` | `false` | 开启后对被邀请人**每次购买/续费**持续返佣；关闭则仅首单返佣。 |
| `force_bind_telegram` | `false` | 开启后，通过邀请码注册的新用户在**首次余额购买/切换套餐前必须先绑定 Telegram**（续费与卡密兑换不在此限）。 |

*(某位推广员在后台“用户管理 → 邀请返佣设置”里配置了独立策略时，优先按个人配置覆盖此全局默认值。)*

### 1.4 在线支付（`payment_info`）

- **最低充值金额 (`min_deposit`)**：默认 `10` 元。
- **支付通道列表 (`gateways`)**：支持多通道配置与排序；字段包括 `name`（显示名）、`type`（支持启用 **`epay`（易支付）** 与 **`epusdt`（USDT TRC20/BEP20 自动收款）**）、`enable`（启用开关）、`url`（网关根地址，不可 `/api/` 开头）、`pid`（商户 ID，**ePay 必填，EPUSDT 可留空**）、`secret`（通信密钥 / EPUSDT API Token）、`callback_host`（公网可回调域名，ePay 回调 `/api/v1/payment/epay/notify`，EPUSDT 回调 `/api/v1/payment/epusdt/notify`）、`fee_ratio`（通道手续费率，如 `0.02` 收取 2% 手续费）。
- **重要提示**：EPUSDT 下单会自动缓存支付链接（点击“继续支付”复用原交易不重复建单），异步回调强制校验 MD5 签名、实付金额与状态 `status=2` 并幂等入账。本地调试时的旧模拟支付接口已被永久禁用（返回 HTTP `410`）。

### 1.5 自动定时备份（`auto_backup_config`）

- 支持在后台开启 SQLite 在线一致性热备（基于 `VACUUM INTO`，不中断转发业务），配置备份间隔（小时）、保留份数与备份目录（留空默认保存在数据库同级 `backups/` 目录，自动清理超额旧备份）。
- 点击 **立即热备** 可随时手工触发一次备份并查看已有备份文件列表；通过一键脚本安装的宿主机也可使用 `hyperrelay backup-cron enable [小时] [保留份数]` 管理 systemd/cron 级定时备份。

### 1.6 Prometheus 监控指标（`metrics_config`）

- 默认关闭（访问 `/metrics` 返回 `404`）；启用并生成强随机 **Bearer Token**（或通过环境变量 `METRICS_TOKEN` 注入）后，可通过 `GET /metrics`（请求头 `Authorization: Bearer <token>` 或 `?token=<token>`）接入 Prometheus / Grafana，导出构建版本、在线/总节点数、用户/规则/待支付订单数及今日/昨日流量与收入指标。

### 1.7 操作审计日志（`#/admin/audit_logs`）与管理员重置 2FA

- **操作审计日志**：管理端自动记录所有管理员成功的写操作（人工调账/补单、用户增删改/封禁/重置密码/重置 2FA、设备组/套餐/用户组/系统设置变更、节点远程终端与 OTA 更新等），请求体内的 `password`/`secret`/`token`/`key`/`totp` 自动脱敏为 `[REDACTED]`；可在 **管理概览** 或 **系统设置** 顶部点击 **查看审计日志** 按管理员、动作或关键词分页检索。
- **管理员应急重置 2FA**：若某用户遗失两步验证器，管理员可在 **用户管理**（`#/admin/users`）对应行点击 **重置 2FA** 强制解除，该操作同步记入审计日志。

---

## 2. 推送设置（`#/admin/push_settings`）

![推送设置页面](../assets/screenshots/admin-push-settings.png)

### 2.1 Telegram Bot 配置（`telegram-bot-config`）

| 字段 | 说明 |
|---|---|
| **启用 (`enable`)** | 总开关，开启且 `token` 有效后生效。 |
| **Bot Token (`token`)** | 格式校验 `数字:字母数字横线`（由 Telegram `@BotFather` 获取）。 |
| **Bot 用户名 (`bot_username`)** | 选填，如 `@OurHyperRelayBot`（支持自动清理 `https://t.me/` 前缀）；配置后用户端绑定弹窗可直接展示跳转链接。 |
| **Webhook URL (`webhook_url`)** | 若填写（可用“自动填充 Webhook”一键填入 `/api/v1/guest/telegram/webhook`），主控自动调 Telegram `setWebhook` 接收私聊事件；**若留空，主控自动调 `deleteWebhook` 并切为每 3 秒一次的长轮询 (`getUpdates`)**（适合面板在国内无反向代理或不方便暴露回调的场景）。 |
| **Webhook Secret (`webhook_secret`)** | 32–256 位合法字符，留空则由主控根据 Token 自动派生稳定校验密钥。 |
| **API Base URL (`api_base_url`)** | 留空默认 `https://api.telegram.org`；面板网络无法直连 Telegram 时可填自建反代地址。 |

### 2.2 管理员订阅通知（`channel = 0`）

管理员个人账号在完成 Telegram `/bind` 绑定后，可在此设置接收全站管理事件：
- **收款信息 (`income`)**：`关闭 (0)` / `接收 (2)` —— 任意用户在线充值到账或管理员手工确认收款时推送。
- **设备离线与恢复 (`updown`)**：`关闭 (0)` / `白名单 (1)`（只推列表内设备组 ID）/ `黑名单 (2)`（推送除列表外全部设备组）。

### 2.3 节点离线通知策略与宽限期优先级（`device-offline-notify-config`）

控制“节点心跳消失多久后判为真正离线并发送掉线告警”，支持配置全局默认规则及针对单个设备组的覆盖规则（**前提：同时启用时 `离线保留期` 必须严格大于 `离线宽限期`**）：

**优先级从高到低依次覆盖**：
1. 单个设备组在后台设置的 `groups[<gid>]` 宽限期 / 保留期（若已启用且 > 0）；
2. 推送设置里的全站默认 `default` 宽限期 / 保留期（若已启用且 > 0）；
3. 主控 `config.yml` 中的 `offline-node-time` / `offline-node-retention-time`；
4. 兜底：宽限期取设备组自身的 `controlTimeout(down_sec)`（最小 30 秒），保留期默认 `24 小时`。

主控每 2 秒扫描一次节点心跳，超时触发一次掉线通知（并记录 `pendingRecovery` 防重复刷屏）；节点重新上线后立刻发送恢复通知。

---

## 3. 全站核心字段联动速查总表（改了它会怎样？）

这张反向索引表用于快速排查“改完某个参数后全站哪些模块会联动变化”：

| 你修改了哪个配置 | 直接受影响的模块与行为 | 生效方式 |
|---|---|---|
| **用户 `group_id`** 或 **用户组删除** | 该用户可选的公共设备组范围；不符合新 `enable_for_gid` 的**已有规则**停转 | **实时生效** |
| **用户 `banned` / `expire` / `traffic_enable` / `traffic_used`** | 用户登录态（封禁立刻 401）、所有名下转发规则启停（`额度受限` 停转与自动恢复） | **实时生效** |
| **用户 `speed_limit` / `ip_limit` / `connection_limit`** | 节点对该用户下辖所有规则执行的带宽与并发上限 | **实时生效** |
| **套餐内容调整** | **仅影响之后新购买/续费的用户**；要让存量已购用户生效必须点击套餐行 **同步订阅** | **需手动点同步** |
| **设备组 `port_range`** | 新规则可用端口检查 + 超出新范围的**已有规则**在节点停用 | **实时生效** |
| **设备组 `direct_policy` / `allowed_in` / `allowed_out`** | 新规则下拉选项过滤 + 与新策略不符的**已有规则**在节点停用 | **实时生效** |
| **设备组 `connect_host`（含/不含端口）** | 入口连出口的新目标地址立即推送生效；**出口本机若换自定义端口且未加 `-ws-port`，需重启出口节点** | **入口即时 / 出口端口需重启** |
| **设备组 `ratio`** | 之后新产生的流量立即按新倍率换算扣费（不重算历史流水） | **实时生效** |
| **设备组 `fallback_group`** | 立即重算并下发主/备出口安全授权与入口容灾目标 | **实时生效** |
| **设备组 `down_sec`** | 规则编排与探针状态即时读新值；已建立的 WS 控制连接 `SetReadDeadline` 等重连后生效 | **半即时（WS 需重连）** |
| **节点权重设为 `0`**（在探针页） | 主控将该节点视作禁用，立即触发备用切换或停转关联规则 | **实时生效** |
| **修改/新增“同机 IP”规则目标** | 新规则触发后端对出口重新计算 `--allow-targets`；**老节点需用新部署命令重跑才能更新启动白名单** | **需重跑部署命令** |
| **系统设置 `ui_style`（界面风格）** | 全站登录页、用户端与管理端控制台视觉风格（`obsidian` / `infra` / `emerald` / `swiss`；选 `swiss` 时未手动切换明暗的访客默认浅色） | **实时生效** |
| **系统设置 `allow_register` / `register_policy` / `captcha`** | 注册页面入口显示、表单字段与服务端注册拦截校验 | **实时生效** |
