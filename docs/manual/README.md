# HyperRelay 转发面板使用与运维说明书

欢迎查阅 **HyperRelay 控制台完整说明书**。本手册严格对照当前系统源码与控制台界面编写，按使用角色拆分为两套独立手册，并配有实机界面截图、字段字典、生效时机说明以及上下游联动关系。

- **开源仓库**：[GitHub - burce538/HyperRelay](https://github.com/burce538/HyperRelay)
- **Telegram 交流群**：[https://t.me/ourhyperrelay](https://t.me/ourhyperrelay)

---

## 请选择你的身份手册

### 1. [普通用户使用手册](user/README.md)
面向购买套餐、配置转发规则、使用单端隧道或管理余额与返佣的终端用户。
- [第 1 章：登录注册、概览与个人资料](user/01-account-and-overview.md)
- [第 2 章：转发规则全指南（创建、调优、批量、诊断与状态）](user/02-forward-rules.md)
- [第 3 章：单端隧道、节点探针与网络拨测](user/03-single-tunnel-and-tools.md)
- [第 4 章：套餐商城、订单充值与邀请返佣](user/04-shop-orders-affiliate.md)

### 2. [管理员运维手册](admin/README.md)
面向站长与基础设施运维人员，覆盖后台管理、节点安装部署、路由策略与全局系统配置。
- [第 1 章：管理概览、用户管理与用户组](admin/01-dashboard-users-groups.md)
- [第 2 章：设备组管理、路由策略与高级配置 JSON](admin/02-device-groups-and-json.md)
- [第 3 章：节点安装部署、探针运维与远程终端升级](admin/03-node-deployment-and-ops.md)
- [第 4 章：套餐、订单、返佣与卡密兑换管理](admin/04-commerce-plans-redeem.md)
- [第 5 章：系统设置、Telegram 推送与全站联动速查表](admin/05-settings-push-and-linkage.md)

---

## 全局六大核心联动架构

HyperRelay 不是孤立菜单的集合，而是由 **控制面（Master）**、**数据面（Node）** 与 **商业账务** 组成的一体化闭环：

```mermaid
flowchart LR
    SYS["系统设置<br/>(site_info / payment / invite)"] --> REG["用户注册与权限<br/>(用户组 GroupID / 套餐 Plan)"]
    REG --> RULE["转发规则<br/>(入口 + 出口/直连 + 端口/目标)"]
    DG["设备组管理<br/>(入口/出口/单端/链式/仅监控)"] --> NODE["节点程序部署<br/>(--allow-targets / 签名公钥)"]
    DG --> RULE
    RULE -->|配置编译与校验| NODE
    NODE -->|实时心跳与状态| PROBE["节点探针 / 拨测 / 诊断"]
    NODE -->|流量上报| BILL["流量计费引擎<br/>(raw × (入口倍率 + 出口倍率))"]
    BILL -->|超额 / 到期停用| RULE
    BILL -->|触发自动续费| ORDER["订单 / 余额 / 返佣"]
    PROBE -->|掉线 / 恢复事件| TG["Telegram 推送通知"]
    ORDER -->|到账 / 扣款事件| TG
```

---

## 核心概念速览（先理解这 6 个词）

| 概念 | 一句话解释 | 决定谁的行为 |
|---|---|---|
| **站点入口 (`Inbound`)** | 面向终端客户开放监听端口、接收流量的机器组 | 提供 `监听端口` 与 `允许端口范围`，可配置直出策略或转发给出口 |
| **站点出口 (`OutboundBySite`)** | 管理员提供的共享落地出口机器组 | 接收入口隧道连接并拨号访问规则目标地址，支持备用切换与前置代理 |
| **单端隧道 (`OutboundByUser`)** | 普通用户在自己服务器上部署的私有出口节点 | 仅创建者本人与管理员可见可用，站点仅提供入口与隧道中转 |
| **链式出口 (`ChainOutbound`)** | 将多个物理出口串成 2~16 跳的中继虚拟组 | 流量经入口依次通过每一跳隧道，由最后一跳拨号目标 |
| **仅监控 (`AgentOnly`)** | 只上报 CPU/内存/网卡/连接数指标的探针机器组 | 不可选作任何转发规则的入口或出口 |
| **计费倍率 (`ratio`)** | 设备组流量换算系数 | 规则产生 1 GiB 原始流量时，用户额度按 `1 × (入口倍率 + 出口倍率)` 扣除；直连规则出口倍率为 `0` |
