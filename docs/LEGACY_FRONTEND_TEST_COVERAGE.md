# HyperRelay 旧前端功能与全量用例逐项对照

以[旧前端功能与业务关联说明](LEGACY_FRONTEND_FUNCTIONAL_SPEC.md)为依据。每行列出要验证的操作及数据结果，右栏指向现有或补充的可执行用例。`stationN` 是 Linux 站点集。用例引用代表静态对照，实际执行状态以本次运行留下的 JSON 为准。

## 逐项对照

| 编号 | 功能与核对点 | 可执行用例 |
| --- | --- | --- |
| 01-01 | 欢迎、公告、今日/昨日/累计原始流量、配额、套餐余额与用户接口核对 | `station3` `coverage_live.py#dashboards` |
| 01-02 | 展开站点信息、后端信息，核对版本、管理员授权与文档、普通角色管理入口限制 | `station18` `list_parity_live.py#dashboards_and_profile` |
| 01-03 | 公告编辑、富文本预览及首页生效 | `list_parity_live.py#dashboards_and_profile` `admin_live.py#settings` |
| 01-04 | 经典/透明背景条件、横竖屏分图实际下载、桌面导航与移动抽屉跳转 | `coverage_live.py#system_ui` `client_live.py#probes` |
| 01-05 | 账号退出及按站点配置显示注册、单端和拨测入口 | `client_live.py#registration` `client_live.py#change_password_logout` `admin_live.py#settings` |
| 02-01 | 刷新、名称及入口出口、精确监听端口、模糊目标组合、清除过滤、列表状态和排序 | `parity_fixes_live.py#forwarding` `list_parity_live.py#rules_and_navigation` |
| 02-02 | 规则分页和每页条数刷新记忆、套餐有效期及流量、规则上限摘要、今日和昨日原始转发量 | `spec_repairs_live.py#route_and_probe` `coverage_live.py#dashboards` `client_live.py#rules` |
| 02-03 | 文件夹新增、改名、勾选移动、移出、删除后归还未分组 | `client_live.py#rules` `station6` |
| 02-04 | 新建、指定/自动端口、编辑、复制到新端口、删除，以及同步至 Node 和实际转发 | `client_live.py#rules` `coverage_live.py#rule_editor_and_export` `parity_fixes_live.py#forwarding` |
| 02-05 | 协议与换行目标、入口范围及占用、多个目标 / IPv6 表单输入、直连切换 | `coverage_live.py#rule_input_variants` `coverage_live.py#rule_editor_and_export` `audit_fixes_live.py#single_rule` `station19` |
| 02-06 | 负载策略、收发 Proxy Protocol 各模式、限速、IP 与连接数限制、JSON 和历史 TLS 拒绝 | `coverage_live.py#rule_input_variants` `parity_fixes_live.py#forwarding` `station6` |
| 02-07 | 单条暂停/恢复、手动暂停与额度暂停、续费后的节点状态 | `client_live.py#rules` `client_live.py#traffic_quota` |
| 02-08 | 批量导入、多选导出并重导、按入口/监听端口匹配更新 | `coverage_live.py#rule_editor_and_export` `pending_live.py#batch_rules` |
| 02-09 | 批量切换入/出口、部分高级字段、暂停/恢复、清空各规则流量及删除 | `client_live.py#batch_rules` `parity_fixes_live.py#forwarding` |
| 02-10 | 直出政策、入口/出口配对和用户组准入；前端过滤及后端拒绝 | `audit_fixes_live.py#single_rule` `coverage_live.py#chain_and_fallback` `station15` |
| 02-11 | 真实诊断分区、IP 隐藏、正常/离线及下发反馈 | `spec_repairs_live.py#route_and_probe` `coverage_live.py#system_ui` `admin_live.py#devices` |
| 03-01 | 单端列表、站点开关、用户所有权、名称备注、协议、下线时间及故障转移读回 | `client_live.py#devices` `list_parity_live.py#devices_and_probe` `station5` |
| 03-02 | 排序、刷新、单个及多选清零、用户非本设备隔离 | `client_live.py#devices` `spec_repairs_live.py#account_devices` `station5` |
| 03-03 | 节点调试配置、重置 Token、拒绝旧 Token、用新 token 取配置及接入、删除 | `client_live.py#devices` `station5` |
| 03-04 | 自动与海外线路安装命令、架构包、复制离线命令、实际 Linux 安装后上线 | `client_live.py#devices` `coverage_live.py#device_setup` |
| 04-01 | 详细/紧凑、卡片/表格、按组过滤并核对在线总数及分组流量 | `station18` `spec_repairs_live.py#route_and_probe` `coverage_live.py#probe_order_and_reset` |
| 04-02 | 地区、IP、CPU、内存、Swap、硬盘、上下行、负载、进程、启动/最近在线/规则同步和版本 | `parity_fixes_live.py#probe` `probe_metrics_live.py#browser_checks` `spec_repairs_live.py#route_and_probe` |
| 04-03 | TCP/UDP 实测计数、IPv4/IPv6 套接字增减、缺测与真实零、普通权限裁剪 | `probe_metrics_live.py#api_checks` `probe_metrics_live.py#browser_checks` `probe_metrics_live.py#main` |
| 04-04 | 管理/用户视角限制，组名、主机名、IPv4/IPv6 和启动时间升降序，手动上下移和刷新保持，备注优先及恢复默认 | `spec_repairs_live.py#route_and_probe` `coverage_live.py#probe_order_and_reset` `probe_metrics_live.py#compare_boot_times` |
| 04-05 | 推送和拉取 WebSocket，断线缓存与重连，设置前后台刷新并测量真实拉取间隔 | `coverage_live.py#probe_reconnect` `coverage_live.py#probe_pull_cadence` `spec_repairs_live.py#route_and_probe` |
| 04-06 | 出口权重读回与零权重实流量、取消与实际断开、清理单个或全部离线会话 | `admin_live.py#node_probe_controls` `coverage_live.py#probe_reconnect` `coverage_live.py#weight_zero_routing` `pending_live.py#offline_cleanup` |
| 04-07 | 在线终端与能力/权限约束，单个/批量勾选/全量更新，验签失败与回连 | `maintenance_live.py#test_terminal` `maintenance_live.py#test_update` `maintenance_live.py#test_multiple_updates` |
| 05-01 | 分组展开折叠、下属节点、类型与在线数量、刷新后的在线集合 | `audit_fixes_live.py#notifications_and_probe` `list_parity_live.py#devices_and_probe` |
| 05-02 | 从行内及总入口真实 Ping，超时、恢复重试、离线不能拨测 | `client_live.py#probes` `coverage_live.py#looking_glass_timeout` |
| 06-01 | 主动刷新钱包和目录、套餐显示、隐藏及删除后目录变化 | `audit_fixes_live.py#redeem` `parity_fixes_live.py#subscriptions` `admin_live.py#remaining_list_controls` |
| 06-02 | 最低充值金额、可用支付通道及费率、结算回跳、订单和到账金额 | `client_live.py#shop` `coverage_live.py#orders_and_checkout` `parity_fixes_live.py#settings` |
| 06-03 | 四类套餐、覆盖/叠加规则、余额与权益和完成订单，余额不足与取消 | `client_live.py#shop` `coverage_live.py#subscriptions` `station4` |
| 06-04 | 卡密查询、折扣/免费及确认、修改报价后的拒绝与再次确认、次数和扣款 | `audit_fixes_live.py#redeem` `coverage_live.py#redeem_cases` `station14` |
| 07-01 | 订单号、时间、说明、金额、类型和状态；搜索、排序、多选过滤、翻页及每页数量 | `list_parity_live.py#ledger_and_paging` `spec_repairs_live.py#ledger_and_signup` `coverage_live.py#orders_and_checkout` |
| 07-02 | 详情和复制、继续支付、取消、关闭后拒绝支付、订单归属 | `client_live.py#order_details_and_payment` `coverage_live.py#orders_and_checkout` `station4` |
| 08-01 | 从个人中心跳转、佣金三类明细、排序过滤分页及仅限本人 | `client_live.py#automatic_renewal_and_affiliate_page` `list_parity_live.py#ledger_and_paging` `spec_repairs_live.py#ledger_and_signup` |
| 08-02 | 购买/续费返佣、首购与循环、手工记账、佣金划转与两个余额 | `client_live.py#invitation` `coverage_live.py#affiliate_cases` `coverage_live.py#force_bound_affiliate` `station16` |
| 09-01 | 个人账户角色、用户组、限额、流量、到期、套餐余额、充值跳转和续费说明 | `client_live.py#profile` `parity_fixes_live.py#notification` `spec_repairs_live.py#account_devices` |
| 09-02 | 手工续费与自动续费、到期/耗尽、资金不足、流量重置及手工暂停保留 | `coverage_live.py#traffic_lifecycle` `client_live.py#automatic_renewal_and_affiliate_page` `station17` |
| 09-03 | 修改密码、旧密码拒绝、显隐与确认、自动生成、其他会话释放 | `client_live.py#change_password_logout` `parity_fixes_live.py#profile_password` `station17` |
| 09-04 | 关联命令剪贴板成功/失败和手动复制、受控 Bot 完成绑定，解除关联 | `client_live.py#verify_binding_clipboard` `coverage_live.py#profile_notifications` `pending_live.py#personal_notices` |
| 09-05 | 收款开关、按事件的白/黑/不接收，名称/ID 搜索勾选、普通用户设备范围 | `admin_live.py#push_settings` `spec_repairs_live.py#notification` `coverage_live.py#push_preferences` |
| 09-06 | 邀请开关、链接、创建/重置邀请码、查看佣金与划转，拒绝超额或非法金额 | `client_live.py#invitation` `list_parity_live.py#dashboards_and_profile` `coverage_live.py#affiliate_cases` |
| 10-01 | 计费流量与汇总口径、收入窗口、用户和节点总数、刷新并核对数据库 | `station7` `coverage_live.py#dashboards` `audit_fixes_live.py#admin_displays` |
| 10-02 | 今日/昨日用户计费与节点实测排行逐行对账，任务队列和跳转探针 | `coverage_live.py#dashboards` `admin_live.py#dashboard` `station18` |
| 11-01 | 搜索、过滤、列选择、分页/排序、权限、用户与限额字段读回 | `list_parity_live.py#user_and_catalog` `admin_live.py#remaining_list_controls` `station10` |
| 11-02 | 创建、编辑、封禁/解禁、密码重置、批量删除与用户登录、规则影响 | `admin_live.py#users` `station10` |
| 11-03 | 编辑用户套餐，按勾选同步额度/到期/组/限额及流量重置 | `parity_fixes_live.py#subscriptions` `admin_live.py#plans` |
| 11-04 | 个人邀请跟随/覆盖、比例与循环、强制绑定开关及账户生效 | `audit_fixes_live.py#invitations` `coverage_live.py#force_bound_affiliate` |
| 11-05 | 单账号规则代管，跨用户规则搜索、清除、批量操作、授权失败整批回滚 | `admin_live.py#users` `coverage_live.py#search_and_group_scope` `audit_fixes_live.py#cross_user` |
| 11-06 | 非空无效用户预览、取消、清理后核对账号、会话、规则和私有设备 | `coverage_live.py#cleanup_candidates` |
| 11-07 | 产生孤立规则，预览及取消后保留，执行清理且合法直连保留 | `coverage_live.py#cleanup_candidates` `station10` |
| 12-01 | 名称、ID、排序与人数，新增自动/手填 ID、重复拒绝、改名和排序读回 | `admin_live.py#groups` `coverage_live.py#search_and_group_scope` `station11` |
| 12-02 | 删除/取消/批量删除，默认组保护和原用户迁移，设备授权随用户所属组验证 | `admin_live.py#groups` `station11` `coverage_live.py#search_and_group_scope` |
| 13-01 | 列表、排序、倍率、端口、入出口、权限、备注、清零及文件夹增改删和批量移动 | `admin_live.py#devices` `list_parity_live.py#devices_and_probe` `station15` |
| 13-02 | 不同类型新建/编辑/删除，入口地址、端口、直出策略、禁止单端 | `audit_fixes_live.py#device_fields` `admin_live.py#devices` `station15` `station19` |
| 13-03 | 出口协议、故障转移和下线阈值，允许入口/出口、用户组及探针可见性 | `coverage_live.py#chain_and_fallback` `audit_fixes_live.py#device_fields` `station15` `station19` |
| 13-04 | 链式跳数、节点次序与 Mux，保存后读取派生数据和真实 TCP | `audit_fixes_live.py#device_fields` `coverage_live.py#chain_and_fallback` `station19` |
| 13-05 | 节点部署凭据、安装配置、重置、删除、下发状态、UDP 源进源出 | `admin_live.py#devices` `coverage_live.py#device_setup` `spec_repairs_live.py#route_and_probe` `station15` |
| 14-01 | 列表排序、名称、类型、分组、额度/限制/价格/说明、隐藏与周期倍率条件 | `coverage_live.py#subscriptions` `audit_fixes_live.py#admin_displays` `station13` |
| 14-02 | 创建、编辑、删除和排序后商城同步；已购套餐的隐藏/删除后续费行为 | `admin_live.py#plans` `admin_live.py#remaining_list_controls` `station13` `station17` |
| 14-03 | 订阅权益按不同勾选同步，核对未选项、流量口径及无额外扣款 | `coverage_live.py#subscriptions` `station13` |
| 15-01 | 列表字段、UID/订单号/说明/金额筛选、类型/状态、支付/创建时间、分页和刷新 | `list_parity_live.py#ledger_and_paging` `spec_repairs_live.py#ledger_and_signup` `admin_live.py#remaining_list_controls` |
| 15-02 | 带符号金额记账、确认前预览、资金不足拒绝、个人钱包和订单对账 | `list_parity_live.py#accounting` `coverage_live.py#admin_orders` `station12` |
| 15-03 | 仅待支付充值单可补单，重复不入账，支付时间与用户订单、余额相符 | `audit_fixes_live.py#admin_displays` `admin_live.py#orders` `station12` |
| 15-04 | 删除单条和批量订单，用户侧流水移除且既有余额不冲销 | `admin_live.py#orders` `coverage_live.py#admin_orders` `station12` |
| 16-01 | 管理列表 UID、时间、说明、金额、类型、状态，筛选、分页排序和刷新 | `list_parity_live.py#ledger_and_paging` `spec_repairs_live.py#ledger_and_signup` `station16` |
| 16-02 | 手工佣金正负调账、前后预览和不足拒绝，用户流水及佣金一致、钱包不变 | `list_parity_live.py#accounting` `coverage_live.py#affiliate_cases` `station16` |
| 16-03 | 行级及批量删除后客户端流水消失、佣金不冲销 | `admin_live.py#affiliates` `station16` |
| 17-01 | 代码、套餐名/ID、折扣/次数、查找/筛选排序、分页与末页回退 | `list_parity_live.py#user_and_catalog` `admin_live.py#remaining_list_controls` `station14` |
| 17-02 | 批量导入忽略空行、重复更新、折扣边界及至少一次、删除及核销耗尽 | `pending_live.py#import_codes` `coverage_live.py#redeem_cases` `station14` |
| 18-01 | 基本设置保存，开放/关闭注册、邀请码模式、验证码、单端/拨测、IP 隐藏、背景/主题 | `admin_live.py#settings` `coverage_live.py#system_ui` `station8` `station19` |
| 18-02 | 发布公告与富文本预览，概览读回，JSON/表单切换 | `admin_live.py#settings` `list_parity_live.py#dashboards_and_profile` `station8` |
| 18-03 | 最低充值额、支付通道增删改、顺序、启停、商户签名、回调 URL、费率和商城生效 | `parity_fixes_live.py#settings` `client_live.py#order_details_and_payment` `station12` |
| 18-04 | 全站邀请启用、10%/0%、非法比例、循环、绑定条件、个人覆盖和触发返佣 | `spec_repairs_live.py#finance` `audit_fixes_live.py#invitations` `coverage_live.py#force_bound_affiliate` |
| 19-01 | Bot 开关、Token、Webhook 自动填充保存、校验与投递；空 URL 真实轮询、回复、绑定与避免重复投递 | `parity_fixes_live.py#settings` `coverage_live.py#telegram_polling` `admin_live.py#push_settings` `station9` |
| 19-02 | 全局宽限/保留的启用、顺序校验，组级覆盖与继承/删除、重新加载一致 | `spec_repairs_live.py#notification` `parity_fixes_live.py#settings` `station9` |
| 19-03 | 真实 Node 离线/恢复到受控 Bot，以及白/黑/空/禁用、解绑停止、收款通知 | `admin_live.py#push_settings` `pending_live.py#personal_notices` `coverage_live.py#push_preferences` |
| A-01 | 登录必填、密码显隐、点击或回车、失败后重试、退出与会话失效 | `client_live.py#registration` `client_live.py#change_password_logout` `station1` |
| A-02 | 注册密码确认、邀请预填/手输、验证码刷新/重选/完成及真实邀请关系 | `spec_repairs_live.py#ledger_and_signup` `admin_live.py#captcha_registration` `station1` |
| A-03 | 管理员的单用户规则子视图与普通用户的归属边界 | `admin_live.py#users` `audit_fixes_live.py#cross_user` |
| A-04 | 终端输入、Linux PTY 尺寸、输出、断开及会话失效 | `maintenance_live.py#test_terminal` |
| X-01 | 用户组/套餐/设备组 → 规则准入 → 实际转发 | `coverage_live.py#search_and_group_scope` `coverage_live.py#chain_and_fallback` `client_live.py#rules` |
| X-02 | Node 流量 → 原始/计费 → 清零口径、流量耗尽、续费扣款订单及换套餐恢复 | `client_live.py#rules` `client_live.py#batch_rules` `coverage_live.py#traffic_lifecycle` |
| X-03 | 支付通道 → 充值/回调/手工补单 → 用户钱包、订单与仪表盘、收款推送 | `station12` `coverage_live.py#orders_and_checkout` `admin_live.py#orders` `admin_live.py#push_settings` |
| X-04 | 套餐/卡密 → 用户钱包与权益 → 完成订单、剩余次数及价格一致性 | `coverage_live.py#subscriptions` `coverage_live.py#redeem_cases` `audit_fixes_live.py#redeem` |
| X-05 | 邀请注册 → 余额购买及续费 → 佣金流水 → 转钱包 | `client_live.py#invitation` `client_live.py#automatic_renewal_and_affiliate_page` `coverage_live.py#force_bound_affiliate` |
| X-06 | 节点接入 → 探针/拨测 → 离线恢复与收件范围 | `station18` `coverage_live.py#looking_glass_timeout` `coverage_live.py#profile_notifications` `admin_live.py#push_settings` |

## 现行约束和覆盖边界

- 排序以现行控件验证，包括排序值、上移下移；支付走 ePay 的跳转形态。任意 HTML、历史 TLS 入站、离线代测、扫码供给及空回调 Host 以现行约束验收，原版对应行为见功能说明末尾。旧文档末尾 `0%` 回退条目按最新资金回归 `spec_repairs_live.py#finance` 验证，当前启用且明确填 `0%` 时实际佣金为零。
- 真实 ePay 商户收单与真实 Telegram 投递沿用已约定的第三方豁免。受控服务仍要求 Master 真实签名、回调、写库、通知和浏览器访问路径。
- 探针权重用例对照旧说明中的零权重规则，先核对 Master 遥测，再主动发起新的 TCP 连接验证调度。非零权重之间的相对分配比例需要独立测试。拉取间隔用测试浏览器切换可见性状态，记录真实 WebSocket 发包时间。
- 页面加载结果只证明菜单和路由可用。用例分组多个按钮时逐一执行断言，任一前置失败均应在报告中保留，后续依赖功能不计为已通过。

## Linux 复跑

```bash
python3 frontend/tests/legacy_suite.py audit
node scripts/tests/full_system_suite/run_all_stations.js --legacy \
  --fixtures /path/to/linux-test-fixtures.json --output /path/to/new-results
```

`audit` 检查说明中的 19 个菜单小节、关联入口、业务链路以及每行脚本引用。`--legacy` 启动基础站点、浏览器回归、验证码和补充测试，并写每套用例的日志、结果与总表 `summary.json`。可以用 `--only stations browser captcha` 等选择复跑。检测到失败、显式跳过或结果缺失会返回非零。基础站点含 SQLite 完整性检查和逐项结果；用 `CONSOLE_TEST_BUILD_DIR` 可复用已构建的 Linux `master`、`node` 和 `public/console/`。验证码可由 Go 测试启动；无 Go 编译环境的浏览器主机可通过 `CONSOLE_TEST_API_TEST` 指向同版 Linux API 测试二进制。

其余测试读取准备好的 Linux 测试数据。将各名称映射到该测试目录，该目录下的 `config.json` 需含 `root`、`prefix`、`isolated: true` 和对应测试配置。使用独立 Master 和 SQLite。历史专用脚本内保留了原运行入口；新总入口会拒绝共享 `18888` 端口。Master 和 Node 可以在不同 Linux 主机，Chromium 与需要读取本机文件或套接字计数的 Node 同机运行。

| 测试配置名称 | 就绪条件 |
| --- | --- |
| `client-admin` | 入口/出口和回显服务在线，预置套餐、邀请关系、测试网关及证书。普通用户脚本创建账号后管理端脚本继续使用它。 |
| `coverage` | 以 `coverage-admin` 启动，干净 SQLite，测试前缀 `covered-`，独立 Bot 和历史数据服务 `coverage_fixture.py`。准备 Node 二进制、目标回显、前后台背景图片和签名版线上/离线安装包。部署与主机名测试需要 Linux 挂载与 UTS 名称空间权限。测试海外线路时将分发文件中的海外地址配置为另一条受控 HTTPS 地址。 |
| `pending` | 测试 Bot 接收端、受控支付通道、测试 Node 和回显服务已准备。 |
| `list-parity` | 有权限的在线、离线设备组，初始非零设备流量，待拨测目标。 |
| `parity` | 测试签名包、当前和待升级的节点，以及受控支付通道。 |
| `probe` | 同机有当前 Node 和缺少 TCP/UDP 指标的旧版本 Node，另准备启动时间不同的 Linux 节点 `boot_peer`。预置两组 IPv4/IPv6 地区样本和普通账号。 |
| `audit-fixes` | `parity-` 前缀，管理员和普通用户测试密码。规则、账户、卡密及权限由脚本创建。 |
| `spec-repairs` | `specrepair-` 前缀，同目录含 Node。脚本写 `seed-groups.json` 后，对应测试库只为该账号的两个私有设备写入非零流量，再创建 `seed-ready`。UDP 回显地址可通过 `HYPERRELAY_SPEC_ECHO` 设置。 |
| `acceptance-edits` | 隔离测试库与账号夹具，用于执行 `acceptance_edits_live.py` 的全页面编辑/修改专项（`M01`–`M19`）。 |
| `maintenance` | 每个阶段指向各自已准备的目录。`terminal` 预置目标标记文件，`bad`/`good` 准备签名错误/正确的发行包。`batch`/`all` 各准备至少两台仍需升级的 Node、真实更新能力、二进制路径和发行包 SHA-256。 |

每个测试配置以对应脚本读取的字段为准。保留测试的角色、目标地址和初始化条件，便于按日志重现。

## 2026-11-26 Linux 复跑结果

对照清单共 88 组，包含 19 个菜单的 78 组、4 个关联入口和 6 条跨页链路。复跑使用前端 `index-CKShZT57.js`，Master 在 `192.168.0.194` 的独立测试实例，Chromium 和主要 Node 在 `192.168.0.247`。目标回显与探针的跨主机启动时间测试使用 `192.168.0.107`。

| Linux 执行范围 | 结果 |
| --- | --- |
| 基础站点 | 18 个站点合计 189 条通过。修正了两个概览页与探针更新后的旧标签、折叠区和列定位，失败站点复跑通过。 |
| 浏览器集成及验证码 | 20 组通过，包含逐个点击 19 个菜单并检查标题和选中状态。验证码测试用 Chromium 点选图片并填写必填邀请码，成功注册落库。 |
| 旧功能差异回归 | 审计用例 7 组通过及 19 路由加载通过。最新修复专项 6 组通过，包含真实 UDP 双地址回包、批量清除私有设备流量、订单多选和 0% 返佣。 |
| 扩展业务 | 干净库完成 58 项断言，另有新版单条规则输入、Proxy Protocol 和 JSON 的 2 组通过。覆盖真实 TCP/UDP 额度耗尽、续费与换套餐、双跳转发、备用恢复、受控收单和受控 Telegram。 |
| 节点部署 | 海外线路复制、签名在线安装、保留原计量账本续接新令牌、签名离线安装 4 项通过。核对了老令牌失效、原连接断开和同一设备重新上线。 |
| 探针与维护 | 地区、旧版本兼容、IPv4/IPv6 套接字和跨主机启动时间排序 6 组通过，终端及签名更新 7 项通过。前台、后台和恢复 WebSocket 拉取实测分别约 2.2、4.3、2.2 秒。 |
| 出口零权重调度 | **业务用例失败。** 界面保存成功、Master 遥测返回 `weight: 0` 后，连续 24 秒内仍有新的 TCP 连接经过该出口并得到真实回包。已保留失败断言。 |

出口零权重回归对应 `04-06`。Master 当前把权重记入 `NodeManager` 内存并通过探针返回。该字段在计划编译路径中没有消费者。旧说明中的零权重停止分配行为仍待实现与验证。 [权重写入与读回](../internal/master/service/node_manager.go) · [节点计划编译](../internal/master/service/plan_compile.go)

SQLite 直接核对了流量账号最终权益 `5 GiB`、余额 `14.00` 元和 4 笔完成订单，受控轮询绑定已落库，已清理的测试账户、私有设备及孤立规则均已移除。所有本轮临时 Master 的 `quick_check` 均通过。

已停止临时 Master、Node、回显与 Bot 夹具，清理临时库及凭据。共享控制台再次检查返回 HTTP 200。

本轮验证按独立测试库和阶段分批执行。原有 `client-admin`、`pending`、`list-parity` 和 `parity` 配置保留在总入口，未逐套重跑，因此对照表中的这些引用仅说明脚本存在。单独复跑记录位于 `192.168.0.247` 的 `/opt/hyperrelay/legacy-coverage-stations-20261126`、`/opt/hyperrelay/hyperrelay-coverage-20261126`、`/opt/hyperrelay/legacy-expanded-parity-20261126`、`/opt/hyperrelay/legacy-expanded-spec-20261126`、`/opt/hyperrelay/legacy-coverage-probe-20261126` 和 `/opt/hyperrelay/hyperrelay-maintenance-coverage-20261126`。

## 2026-11-27 复验基线与 2026-12-06 手册对账补齐（P0-P2）

- **2026-11-27 全量复验**：见 [2026-11-27-release-reaccept.txt](acceptance/2026-11-27-release-reaccept.txt)，去重有效 PASS **572 项**、未解决 FAIL = **0**，其中 `04-06`（`weight_zero_routing` 出口权重为 0 停止分配）已修复并通过。
- **2026-12-06 手册对账补齐（P0–P2）**：
  - **节点出口外部代理与负载均衡真实链路（P0）**：[outbound_protocols_test.go](../pkg/forwarder/outbound_protocols_test.go) 对 `socks5://`/`socks://`、`ss://`/`shadowsocks://`、`trojan://`/`trojan-go://`、`tuic://` 验证 TCP + UDP 真实收发，并覆盖 `random`/`least_load`/`round`/`ip_hash` 调度策略；编写过程中定位并修复 [outbound.go](../pkg/forwarder/outbound.go) L163 缺失 `TlsImplementation: "tls"` 的初始化缺陷。
  - **Node CLI 参数/环境变量解析（P0/P1）**：[cli_flags_test.go](../cmd/node/cli_flags_test.go) 覆盖 `-t`、`-u`、`-o`、`-ws-port`、`--allow-targets`/`--block-targets`、`--trust-private-network`、`--pool-size`、`--tls-smux-v2`、`--quic-udp-mode`、`--rust-quic-binary`、`--no-prewarm`、资源准入上限及 `HYPERRELAY_REMOTE_TERMINAL` / `HYPERRELAY_REMOTE_UPDATE` / `HYPERRELAY_RELEASE_PUBLIC_KEY`。
  - **远程终端与签名 OTA 维护生命周期（P0）**：[remote_ops_test.go](../internal/node/agent/remote_ops_test.go) 与 [maintenance_ops_test.go](../internal/master/service/maintenance_ops_test.go)。
  - **鉴权、中间件限流、核心服务与 API 缺口（P1）**：[auth_test.go](../internal/master/middleware/auth_test.go)、[manual_gaps_service_test.go](../internal/master/service/manual_gaps_service_test.go)、[manual_gaps_api_test.go](../internal/master/api/manual_gaps_api_test.go)。
  - **跨平台浏览器 E2E 与 Linux 集成套（P0/P1/P2）**：[manual_parity_e2e.mjs](../frontend/tests/manual_parity_e2e.mjs)（涵盖 `/docs/` 帮助站点、`PasswordCredential`、安全改密与 16 位邀请码、主题策略与公告 XSS 防护、`fallback_group` 自动清零、`--allow-targets` 自动附加、规则复制/SSRF/批量导入与更新、叠加流量包、临时 Node 在线探针脱敏与 `weight=0`、封禁实时踢出及 429 限流）；[coverage_live.py](../frontend/tests/coverage_live.py#L1968-L1990) 补充规则关联 `--allow-targets` 校验；[station19_outbound_proxy_and_docs_flow.js](../scripts/tests/full_system_suite/station19_outbound_proxy_and_docs_flow.js) 与 [legacy_suite.py](../frontend/tests/legacy_suite.py) 接入 `acceptance-edits`、`manual-parity` 及 `station19`。

## 2026-12-15 上下游联动与真实数据面全量覆盖补齐

- **修复存量 GB 单位测试断链**：同步修正 [coverage_live.py](../frontend/tests/coverage_live.py#L1435-L1446)（`create_plan` 按 GB 填入表单并核对精确字节）与 [acceptance_edits_live.py](../frontend/tests/acceptance_edits_live.py#L1925-L1930)（第二轮归零循环按 GB 校验回填），以及 [TESTING_DOCUMENTATION_GUIDE.md](TESTING_DOCUMENTATION_GUIDE.md) 夹具示例补充 `acceptance-edits`。
- **Go 上下游联动专项单测**：新增 [linkage_gaps_test.go](../internal/master/service/linkage_gaps_test.go)，覆盖 `BatchCreateRules` 触顶 `max_rules` 限额截断与拦截、`UpdatePlan` 改前隔离与 `PushPlanToHolders` 选定同步、流量耗尽与封禁同时撤销入口与出口隧道授权、`ConnectHost` 修改重编译隧道地址以及删除用户组迁移成员并撤销受限设备组规则。
- **浏览器 UI 全缺口闭环（[manual_parity_e2e.mjs](../frontend/tests/manual_parity_e2e.mjs)）**：补齐 4 套 UI 风格（`obsidian`/`infra`/`emerald`/`swiss` 无刷新切换、`swiss` 默认浅色修复 [theme.tsx](../frontend/src/theme.tsx)、`obsidian` 省略键）、`theme_policy=3` 默认透明与切经典、套餐与用户 `流量额度（GB）`（标签/小数/负数/回填/非整 GB 历史字节零漂移）、`telegram-bot-config.bot_username` 格式校验与归一化、管理端新建 `Inbound`/`OutboundBySite`/`OutboundByUser` 弹窗以及封禁实时踢出已登录浏览器标签页。
- **单机自包含 10 条上下游真实数据面联动套件（[linkage_dataplane_e2e.py](../scripts/tests/full_system_suite/linkage_dataplane_e2e.py)）**：已接入 [legacy_suite.py](../frontend/tests/legacy_suite.py)（`--only linkage-dataplane`），实机覆盖 `max_rules`（单条+批量+Push 升降）、TCP/UDP 限速与归零恢复、`ip_limit` 3 源 IP 跨规则与槽位释放恢复、`connection_limit` 跨规则 TCP/UDP 释放恢复、流量耗尽停转 + `quota_blocked` + 全部 6 种自动恢复（手动续费/15s 自动续费/购新套餐/叠加包/卡密/管理员调额）、封禁实时停转与解封恢复、删用户组停转、设备组 `port_range`/`allowed_out`/`allowed_in`/`connect_host`/`weight=0` 容灾与停转、`batch_change` 真实切目标以及个人 `balance` 调账 Telegram 实投。
- **发布安装与证书运维回归（[release_installer_e2e.py](../scripts/tests/release_installer_e2e.py)）**：覆盖 6 个安装/证书/容器脚本语法、`install.sh` 带 IP SAN 自签安装、`hyperrelay` 快捷 CLI、`hyperrelay cert` 状态与模式互切、节点 `hyperrelay-install.sh --ca-cert` 全程无 `-k` 严格 TLS 鉴权上线及原地升级保留数据与 RSA 私钥（并顺带修复 [install.sh](../install.sh) 与 [cert.sh](../scripts/release/cert.sh) 的 systemd `StartLimitIntervalSec=0` 连续重启保护）。
