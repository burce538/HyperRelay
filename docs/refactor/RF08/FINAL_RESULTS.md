# RF08 最终结果

2026-11-03：RF08a/b/c已完成修改、原Linux验证、原环境发布和记录。[最终汇总](2026-11-03T14-18-39-583Z-4f2680/summary.json)为whole_task_complete=true，仅指RF08阶段；下一项RF09。

| 子项 | 交付 | 证据 |
| --- | --- | --- |
| a 独立快照 | 单工作器，心跳只读已完成frame；忙锁跳过、陈旧/缺失/截断，不叠加采样 | [a结果](SAMPLING_RESULTS.md) |
| b 资源与阶段 | 预算/拒绝/真实持有/退役与索引分开；固定阶段计时；Master后台SQL采样及缓存读取；1MiB详情保护和有限标签 | [b结果](BUDGET_AND_STAGE_RESULTS.md) |
| c 成本与验收 | 去除报文诊断重复时钟读取；固定版本开关对照、权限/字段/输入/句柄/计费、最终审计 | [完整成本与失败记录](COST_AND_FINAL_ACCEPTANCE.md) |

[最终322项Linux](2026-11-03T13-51-43-642Z-8db486/summary.json)：Agent67、forwarder80、tunnel88、diagnostics5、protocol3、Master service45、API1、middleware4、resource20、pool8、limiter1。11包重新构建，6包二进制SHA完全相同后复用原Linux结果，5变化包重新执行；不是322项最终一次全新执行。Windows只构建/静态/SSH/API编排，没有Windows网络测试exe、race detector、新装工具链或新VM。

最终三Node为`924831a38ee55e8e72599fd9f4d196ad491ed8a53cee8cbd6124b84ec7f1b170`；Master为`e6800f4fed768664ca365908d3ddce142b779345d5be4a20d4e65abe49ad113d`。两次最终发布各420个四协议UDP完整报文、12个TCP半关闭和8组双向计费通过，实际/预期各1,084,172B，离线包内嵌Node匹配。

最终成本只覆盖TLS UDP单业务源、四物理连接池、5000 PPS/1200B、每轮24秒、开关各3轮的原环境工作点。六轮共720000包全部收齐、内容/重复错误0，FD无增长。CPU中位数391.40→399.23微秒/请求（约+2.00%），p99 RTT中位数2.16→3.69ms；满足预先保持的CPU新增≤10微秒及p99≤关闭×2+2ms护栏。先前8秒窗口未过CPU门限，原记录保留，不能外推所有短窗口或其他协议成本；不作吞吐提升结论。

起初逐包建线程的回显夹具自身发生接收缓冲丢包，直连标定后改用原项目selector工具；没有改速率、内核或产品来消掉该丢包。此后成本未过门限的样本、时钟复用修正、24秒/双CPU口径复核的原因与结果均见c报告，失败没有合并为通过。最终高精度cgroup仅包含该Node进程，/proc计数同时记录并核对。

原8条规则、组定义、schema、十项额度、VMXNET3/MTU1500/boot保持；所有本步和历史RF08已登记恢复timer/临时服务/用户/规则清理，最后配置逐字节恢复，进程稳定，pending/backlog清零。原归属/stream保持，无数据库/journal回灌。最终成本规则/用户计费分别1,728,000,048B和3,456,000,096B，与双向载荷及原费率精确一致。

RF08-OBS在声明范围内闭合。可取消/合作式采样预算不是不可取消系统调用的硬截止；数据缺失/陈旧须按available/query_ok/missing/partial读取；不同主机墙钟不能直接相减；配额层、原生存储与heap/RSS不能相加成统一物理内存。RF09将依据这些可验证数据优化单个瓶颈；RF10仍需固定最终版本峰值/最大容量/正式长稳。原QUIC运行中MTU恢复、历史CPU口径差异、旧UDP单包缺口及L08正常四流峰值未决保持。
