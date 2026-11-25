# HyperRelay P1 登录、注册与验证码加固

验收日期为 2026 年 11 月 18 日。修改部署到现有 Linux HTTPS 测试主控。Redis 故障和注册策略损坏通过同一 Linux 主机上的临时验证服务复现。

## 修改内容

- 登录按账号和来源限速。注册、验证码生成及校验分别限制每个来源的请求频率，并限制单进程总速率。默认使用直接连接地址，只有明确配置可信代理才读取转发头。账号限速初始允许 8 次，之后按每分钟 8 次补充额度。达到限制返回 HTTP 429 和 `Retry-After`。 [路由配置](D:/nyanpass/internal/master/router/router.go:24) [限速实现](D:/nyanpass/internal/master/middleware/auth_rate.go:26)
- 注册根据数据库中的有效策略执行。无有效策略或需要验证码而缓存不可用时，返回 HTTP 503。账号与初始会话在同一个事务内写入。 [注册与会话](D:/nyanpass/internal/master/service/user_service.go:165)
- 验证码图片只接受一次答题，验证凭据仅能用于一次注册。Redis 使用原子 `GETDEL`，内存缓存用互斥锁完成相同操作。错误响应和日志省略答案坐标。 [验证码 API](D:/nyanpass/internal/master/api/auth.go:216) [Redis GETDEL 文档](https://redis.io/docs/latest/commands/getdel/)
- 新管理员会话有效期为 12 小时。此前签发的会话沿用原到期时间。登录和注册返回的令牌使用 `Cache-Control: no-store`，Bearer 格式的退出请求会撤销对应数据库会话。 [登录与退出 API](D:/nyanpass/internal/master/api/auth.go:35) [会话有效期](D:/nyanpass/internal/master/service/user_service.go:152)

## Linux 验证

- 服务层 89 个、API 层 9 个 Go 测试通过。
- Redis 验收覆盖关闭注册、邀请码、错误答案、答题重放、并发注册和缓存故障。两次并发正确答题只产生一份验证凭据。两次并发注册只产生一个账号和一条会话。策略缺失、损坏、Redis 不可用时，拒绝的请求均未创建账号。
- 实际 HTTP 请求确认同一账号第 9 次快速尝试被限速。同一来源依次使用不同账号和伪造的转发头，仍触发来源限速。
- 原 HTTPS 实例通过 Chromium 登录、个人中心和退出复测。原有普通用户会话可用，真实注册、SQLite 会话写入、退出后撤销、再次登录均通过。
- 验收时重新启动了停用的 VM4 私有节点，并恢复了目标机的测试回显服务。预期节点上线后，已有转发规则的 TCP 和 UDP 回显均通过，匿名探针仍被拒绝。
- 部署前使用 SQLite 在线备份，完整性检查通过。回退文件位于 Linux 测试机的 `/opt/hyperrelay/security-p1/before`。
- 临时账号已清理，原实例仍有 6 个用户和 8 条转发规则，SQLite 终检通过。

## 部署说明

限速计数由进程维护，重启会从初始额度开始。反代部署应把实际反代地址填入 `trusted-proxies`。启用 Redis 验证码时要求 Redis 6.2 或以上。P1 报告中的会话摘要、管理员 MFA、富文本净化、节点凭据、支付和 Telegram 密钥仍待独立验收。 [可信代理示例](D:/nyanpass/config.example.yml) [P1 审查清单](D:/nyanpass/docs/SECURITY_HARDENING_REVIEW_2026-11-13.md:42)
