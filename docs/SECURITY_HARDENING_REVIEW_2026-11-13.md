# HyperRelay 上线前安全加固报告

审查日期为 2026 年 11 月 13 日。范围包括面板、Master API、普通用户与管理员权限、节点控制与转发、流量计费、ePay、Telegram、Docker 和节点安装包。源码以 `D:\nyanpass` 的 `094a693` 及当前工作区为准，交叉核对了 GitHub 私有仓库导出工作区 `D:\HyperRelay` 的 `4033f61` 和相关本地文件。运行态检查在 Linux 测试 Master `192.168.0.194:18888` 和 VM4 进行。

**当前配置适合受控内网测试。对公网开放注册或收款前，建议先修复会话令牌外送、匿名节点信息、普通用户出站边界，升级 Go 及受影响依赖，并收紧生产入口和发布方式。** 这些调整集中在安全边界，现有模块划分可以继续沿用。

## P0 公网开放前完成

### 1. 面板可把已登录会话令牌发送到链接指定的站点

**已核实代码和线上测试包。** 前端读取 URL 查询参数 `api` 作为 API 前缀，公共请求函数会把 `localStorage` 中的 `Authorization` 附在请求头中。Linux 测试实例实际下发的包包含这一逻辑，HTML 也未固定 `window.config`。已登录用户打开指向可控 API 地址的面板链接时，如果目标站允许相应的跨域预检，浏览器可把当前会话令牌发送过去。管理员会话同样受影响。源码中还接受 `#/token_login/...` 将链接内的令牌写入浏览器会话。未使用真实会话做外送测试。 [前端请求入口](D:/nyanpass/public/assets/index-DkqF5UhK.js:36)

**修复及验收。** 默认强制同源。确有分离部署时，由可信部署配置指定固定来源，浏览器校验实际请求 URL 的 origin，再决定是否附带令牌。删除链接覆盖 API 地址的入口。仍需链接登录时，使用服务端签发、短时、一次性且绑定用途的兑换码。用普通与管理员的测试会话验证任意第三方地址均收不到授权头，正常登录、退出、刷新和 Telegram 绑定均可用。

### 2. 匿名接口公开节点和运营数据

**Linux 已复现。** 无会话访问 `/api/v1/system/node/status` 返回 8 个设备组，响应字段包括设备名称、IP、系统和节点版本、运行时间、负载和累计流量。`/api/v1/system/info/queue` 同样匿名返回队列及流量字段。两个探针 WebSocket 从测试用异源 Origin 均获得 HTTP 101。已有 `hide_status` 可隐藏指定节点，完整探针的访问范围仍由匿名路由决定。 [匿名路由](D:/nyanpass/internal/master/router/router.go:52) [探针字段](D:/nyanpass/internal/master/service/node_manager.go:590)

**修复及验收。** 详情 API 与 WebSocket 统一鉴权。普通用户若需要设备状态，只返回有权设备的最少字段，完整监控留给管理员。公开状态页如需保留，只显示服务级可用性。限制 WebSocket 消息大小、空闲时间、连接数和刷新速率。分别以访客、两个不同权限的普通用户及管理员访问 GET 和 WebSocket，确认数据范围一致，异常 Origin 和超限连接被拒绝。

### 3. 普通用户出站目标与网络拨测缺少隔离

**代码确认，未向受保护地址发起探测。** 普通用户可为有权使用的设备提交转发规则，目标校验主要检查主机和端口格式。节点出站拨号路径未见按租户或设备组限制最终目标网段的逻辑。节点若能访问管理网、云元数据或本机服务，租户流量也可能借节点触达这些地址。Looking Glass 接口在站点配置读取失败时继续处理，可按节点标识解析节点，拨测失败还可能回落到 Master 执行。现有单用户频控与超时限制了探测频率，目标和执行节点仍需授权。 [规则入口](D:/nyanpass/internal/master/router/router.go:112) [目标格式校验](D:/nyanpass/internal/master/service/forward_rule_service.go:29) [节点出站拨号](D:/nyanpass/internal/node/agent/outbound_policy.go:120) [拨测流程](D:/nyanpass/internal/master/service/telemetry_service.go:83)

**修复及验收。** 按设备组定义明确的目标网段和端口策略。公网租户默认阻断 Master 管理面、链路本地与元数据地址，私网转发按业务显式授权。节点检查实际拨号 IP，覆盖 IPv4、IPv6、域名解析变化以及代理出站，并由主机防火墙守住管理网。拨测配置异常时拒绝请求，检查执行节点与目标权限，取消普通用户请求向 Master 回落。用 Linux 上自建的 TCP、UDP 和 DNS 测试目标验证允许与拒绝路径。 [OWASP 服务端请求防护](https://cheatsheetseries.owasp.org/cheatsheets/Server_Side_Request_Forgery_Prevention_Cheat_Sheet.html)

### 4. 生产传输、初始管理员和依赖版本需要收紧

**传输及初始化。** Linux 测试 Master 将 HTTP 18888 映射到 IPv4 和 IPv6 的所有地址。此结论来自容器端口配置，外网可达性未验证。应用使用 `engine.Run`，未接入配置结构中的 TLS 和允许来源字段，响应使用通配 CORS。安装脚本和离线打包默认加入 `-trust-private-network`。TLS、QUIC 已有节点公钥校验，HTTP、WS 的私网选项依赖网络本身可信。原工作区包含旧的初始管理员默认值，GitHub 导出版本已移除默认密码。导出版本首次缺少管理员凭据时仍会记录错误并继续启动。测试数据库抽查 6 个账户，未发现非 bcrypt 格式的非空密码。 [Master 入口](D:/nyanpass/cmd/master/main.go:57) [部署模板](D:/HyperRelay/release/docker/docker-compose.yml) [GitHub 导出初始化](D:/HyperRelay/internal/master/model/bootstrap.go:19) [节点安装脚本](D:/nyanpass/public/download/hyperrelay-install.sh:134) [隧道公钥校验](D:/nyanpass/pkg/tunnel/identity.go:74)

**依赖。** 使用 `govulncheck v1.9.0` 按 Linux amd64 分析 `./cmd/...`、`./internal/...`、`./pkg/...`，报告 6 条符号级命中，另有 4 条导入包和 18 条依赖模块级命中。符号级结果用于定位潜在调用路径，实际可触发性还取决于启用的功能和输入。Linux Master 容器中的 Master 二进制和随包节点二进制均确认由 Go 1.26.9 构建。

| 组件 | 检测版本 | 对应修复起点及公告 |
| --- | --- | --- |
| Go 标准库 `net/http`、`crypto/x509` | 1.26.9 | 本批问题统一升级至 1.26.11 或更新的兼容补丁版。[Go 安全版本记录](https://go.dev/doc/devel/release#go1.26.minor) [X.509 公告](https://pkg.go.dev/vuln/GO-2026-6809) |
| `andybalholm/brotli` | 1.2.1 | 1.2.7。[GO-2026-6888](https://pkg.go.dev/vuln/GO-2026-6888) |
| `klauspost/compress` | 1.18.6 | 1.20.2。[GO-2026-6865](https://pkg.go.dev/vuln/GO-2026-6865) |
| `google.golang.org/grpc` | 1.57.0 | 两条合并以 1.83.1 为修复起点。先核对出站代理的依赖链和实际调用场景，再升级并回归。[GO-2026-6348](https://pkg.go.dev/vuln/GO-2026-6348) [GO-2026-6061](https://pkg.go.dev/vuln/GO-2026-6061) |

**修复及验收。** 用 HTTPS/WSS 作为生产入口，Master 后端端口仅对反代或管理网开放，管理入口按部署条件限制来源。节点明文选项改为显式选择。首次启动要求配置独立管理员凭据，缺失时启动失败或保持未就绪。将实际构建工具链、依赖和 Linux 产物纳入发布检查。更新后重扫并重测节点上线与重连、出站代理、四种协议的 TCP/UDP 转发和流量入账。Go 扫描未覆盖基础镜像系统包、前端依赖和本地维护的 QUIC/smux 补丁的完整审计。 [Go 漏洞检测方法](https://go.dev/doc/security/vuln/)

## P1 首版同步加固

| 范围 | 发现与处理 |
| --- | --- |
| 登录、会话与浏览器 | 登录后签发七天令牌，数据库保存原值，通用鉴权接受 `?token=`，前端存储在 `localStorage`。本次未在应用入口找到登录限速或管理员二次验证。增加按账户与来源的限速和管理员 MFA，缩短管理员会话，去掉查询参数兼容，数据库存令牌摘要。浏览器会话可迁移到 `Secure`、`HttpOnly` Cookie，同时补 CSRF 防护。删除历史明文密码兼容前先迁移旧库或要求重置。 [鉴权](D:/nyanpass/internal/master/middleware/auth.go:28) [登录](D:/nyanpass/internal/master/service/user_service.go:126) |
| 注册和验证码 | 读取或解析站点注册策略出错时，注册流程会继续执行后续步骤。验证码通过标记先读取再删除，并发请求可能重复消费，失败日志还会记录正确坐标。策略不可用时拒绝注册，使用原子操作消费验证结果，限制生成与校验次数，日志只记结果和必要上下文。验收覆盖关闭注册、邀请码、缓存异常和并发重放。 [注册策略](D:/nyanpass/internal/master/service/user_service.go:155) [验证码校验](D:/nyanpass/internal/master/api/auth.go:223) |
| 公告、支付说明与浏览器防护 | 前端对形似 HTML 的公告和支付方式说明使用 `dangerouslySetInnerHTML`，所查渲染路径未见净化。写入路径由后台管理，这项风险取决于内容来源和写权限。优先使用纯文本或受控富文本，再配置 CSP、`frame-ancestors`、`nosniff` 和 Referrer-Policy。Linux 测试页面未返回这些安全响应头。 [公告](D:/nyanpass/public/assets/index-DkqF5UhK.js:97) [支付说明](D:/nyanpass/public/assets/index-DkqF5UhK.js:443) [配置写入](D:/nyanpass/internal/master/service/config_service.go:181) |
| 节点凭据和配置接口 | 节点控制支持首帧令牌，同时兼容 URL 令牌。调试接口按查询参数接受同一个设备组令牌，返回组配置、关联转发规则和在线节点信息。收窄为管理员权限下的诊断视图，节点控制仅通过受保护的握手发送凭据，并按设备轮换。已有重置令牌和断开设备组能力，验收时确认旧令牌无法重连、诊断数据无法越权读取。 [控制鉴权](D:/nyanpass/internal/master/service/node_manager.go:88) [调试接口](D:/nyanpass/internal/master/api/client.go:11) [令牌轮换](D:/nyanpass/internal/master/service/device_group_service.go:367) |
| 流量计费信任边界 | 当前上报校验设备组和序列，按规则所属入口筛选并去重。Master 仍信任已认证入口提供的字节数，控制凭据失窃或节点被控制后，可能虚报该入口规则的流量或停止上报。建议按规则和节点建立合理速率及跳变阈值，对异常批次告警、留存并按运营策略复核，避免直接消耗用户额度。可用出口或独立网络计数抽样对账，并测试续费、换套餐和旧批次迟到时的归属。 [接收及去重](D:/nyanpass/internal/master/service/traffic_inbox.go:26) [规则归属校验](D:/nyanpass/internal/master/service/traffic_inbox.go:113) |
| 支付与后台操作 | ePay 回调已核对商户、状态、金额和签名，入账有事务和幂等控制。现有 MD5 兼容方式依赖网关协议，生产应强制 HTTPS 并优先采用支持更强签名的网关。管理员手动补单直接进入结算，应要求二次验证、记录操作者和原因，保留可独立核对的账务流水。验证重复回调、错误金额、手工补单和并发入账。按此前约定，本轮未实测真实第三方收单。 [ePay 配置和校验](D:/nyanpass/internal/master/service/payment_service.go:121) [支付回调](D:/nyanpass/internal/master/service/payment_service.go:233) [手动补单](D:/nyanpass/internal/master/service/order_service.go:129) |
| Telegram 与密钥 | Webhook 已校验秘密请求头，绑定使用一次性凭据。管理员通用 KV 接口可读回 Bot Token 和支付密钥，测试用的 `api_base_url` 可以设为任意 HTTP/HTTPS 主机，Bot Token 会随该请求路径发送。生产固定为官方 HTTPS 接口或明确批准的地址。页面仅显示配置状态、掩码并支持替换，密钥从运行时挂载或密钥存储读取。匿名读取敏感配置的测试返回拒绝。 [Webhook 验证](D:/nyanpass/internal/master/api/telegram.go:59) [Telegram 发送](D:/nyanpass/internal/master/service/telegram_delivery.go:101) [管理员 KV](D:/nyanpass/internal/master/api/kv.go:28) |
| Docker 与节点安装 | Linux 测试 Master 容器以 root 运行、根文件系统可写、容器未启用 privileged，Redis 端口未向宿主机发布。VM4 抽查的 Node systemd 单元也未配置非 root 用户或基本隔离。Dockerfile 把本地运行配置复制进镜像，安装脚本直接下载并覆盖节点二进制，未见下载验签。建议使用专用用户，只开放必要写目录和低端口能力。发布按版本和摘要固定镜像，配置与密钥运行时注入，节点下载到临时文件并验签后原子替换，健康检查失败可回滚。发布到 Docker Hub 前验证镜像层不含密钥。 [Dockerfile](D:/nyanpass/release/docker/Dockerfile) [节点下载安装](D:/nyanpass/public/download/hyperrelay-install.sh:52) [Docker 构建规范](https://docs.docker.com/build/building/best-practices/) |
| 限流、日志与恢复 | 请求体有 2 MiB 大小限制，Master 启动未显式配置 HTTP 读头和空闲超时。增加反代及应用层的连接、握手、读头、登录和公共接口限额。现有应用访问日志已避免记录查询、请求头和正文，反代也应对凭据脱敏。将封禁、补单、改套餐及额度、节点凭据轮换纳入审计。备份数据库、节点控制凭据和支付配置时保护备份权限，定期从备份恢复并核对余额、订单与流量水位。生产审计留存和恢复策略本次未验证。 [请求体限制](D:/nyanpass/internal/master/middleware/config_body.go:13) [访问日志](D:/nyanpass/internal/master/middleware/safe_logging.go:11) [HTTP 启动](D:/nyanpass/cmd/master/main.go:73) |

## 上线验收

1. 在 Linux 部署实际准备发布的镜像和 Node 包。使用两名普通用户及一名管理员，验证跨域令牌、匿名探针、逐资源授权、敏感配置访问与管理员操作审计。
2. 验证节点控制使用 WSS，默认禁用明文。分别覆盖受保护目标、批准的私网目标、DNS 地址变化、节点凭据吊销及签名不符的安装包。核对合法的 TCP、UDP 规则仍可转发。
3. 用可计量的真实收发核对节点、规则、用户和套餐额度。验证超量批次、重复上报、节点重启、额度耗尽、续费、套餐切换、退款或补单前后的数据。使用受控 ePay 回调和已绑定的测试 Telegram 接收端验证端到端行为。
4. 验证部署后面板和 WebSocket 可访问，Master 和 Node 以预期权限启动，配置密钥未进入镜像，备份可恢复。依赖扫描以待发布产物为准，补齐前端依赖、容器系统包及本地 fork 的检查。
5. 核对节点维护界面。当前远程终端的后端返回 501，未创建本地 shell。节点更新接口源码仅返回成功文案，未下发更新任务。发布时按真实能力显示，生产升级以经过校验的安装包为准。 [终端处理](D:/nyanpass/pkg/terminal/session.go:134) [节点更新接口](D:/nyanpass/internal/master/api/probe.go:92)

本次进行了源码和发布配置审查、Linux 只读核对及 Go 依赖分析。未修改业务代码、服务器配置或数据，未模拟真实会话窃取、恶意流量上报、内网探测或拒绝服务，未执行完整公网渗透测试。技术核对按相关 Web 安全控制选取，未做 ASVS 全项认证。 [OWASP ASVS](https://asvs.owasp.org/)
