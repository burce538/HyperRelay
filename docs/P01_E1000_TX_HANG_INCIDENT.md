# P01 测试虚拟网卡发送停滞记录

日期：2026-10-28。状态：用户批准后原四台VM已逐台切换VMXNET3并通过短验收；P01完整基准与P02长稳尚未完成。未修改项目生产二进制。

## 已取得的证据

- 固定CPU1批次`core-1793145294167`在VM4→VM3直连UDP第5次期间中断，前14次结果保留。该数据路径不经过Nyanpass转发节点。
- VM4前一启动周期实际内核日志：2026-10-28 08:04:05.606～08:12:51.291（Asia/Shanghai），262条`e1000 ... ens32: Detected Tx Unit Hang`。消息数不是262次独立硬件故障，可能是同一次停滞重复报告。
- 用户明确说明手动重启VM4。恢复后boot_id为`30801cef-9976-43d5-86ff-d955664cb21c`，驱动仍为e1000；首次采集当前启动周期无同类日志，无iperf3进程，无review单元。旧客户端及采样单元均为not-found/inactive/dead。
- VM1当前启动周期亦有102条同类消息，最后一次为2026-10-27 22:41:30；VM2有125条，最后一次为2026-10-25 17:42:51。首次核查VM3无同类消息。历史事件不能直接判定某个后来的测量窗口失效，须对齐实际窗口和boot_id。
- 用户截图没有主机标识，不能仅凭图确定是哪台机器；以各主机实际日志为准。日志中旧墙钟存在跳变，归档同时保留`__MONOTONIC_TIMESTAMP`与`_BOOT_ID`，不只靠显示顺序判断先后。
- 原VM1～VM4均为本机VMware Workstation已有虚拟机，ens32使用e1000；Master为virtio_net。原VM4具备内核自带vmxnet3 1.7.0.0-k模块，尚未切换。

原始证据位于`benchmarks/2026-10-27/forwarding-review/P01-nic-recovery-*.json`、`P01-nic-hang-history-*.json`、`P01-client-post-reboot-unit-check.json`。首次恢复采集仅取有限条日志；完整同类事件时间和数量来自后续JSON日志查询，不将tail条数当作总数。

## 可以与不可以得出的结论

Linux 6.1的[e1000发送完成回收代码](https://raw.githubusercontent.com/torvalds/linux/v6.1/drivers/net/ethernet/intel/e1000/e1000_main.c)在未完成发送描述符超过驱动阈值、且并非TXOFF状态时报告该消息并停止发送队列。这属于客户机驱动观察到的发送完成停滞；日志本身不能进一步区分虚拟设备实现、宿主调度、驱动或特定卸载路径的根因。

本次VM4直接发压时发生上述日志与失联，有证据将它作为基准环境故障排查，不应修改隧道代码来迎合该现象。它不证明全部旧数据错误，也不能据此解释截图中所有协议差异。Red Hat亦记录过[高网络负载下e1000停滞与连接超时](https://access.redhat.com/solutions/119653)，该条目列出的是旧RHEL环境，不能宣称本Debian实例已经匹配其完整根因或修复方案。

## 续测前的控制措施

1. 重启后的进程/旧unit已核查退出；保留原中断结果和当时未能清理VM4的记录，另追加恢复核查，不改写历史。
2. 每次测试记录各主机boot_id、驱动、当前内核事件计数和TX超时计数，结束检查新增`Tx Unit Hang`/`NETDEV WATCHDOG`。发生新增或进程/主机重启则保留输出、停止该批排查，不能只凭iperf成功就验收。
3. VM4当前恢复并不意味着高负载问题已消失。恢复完整不限速矩阵前，需确定保留e1000继续定向诊断，还是在原虚拟机内切换虚拟网卡后建立新基线。

## 原四台VM切换VMXNET3的实施前方案

[VMware适配器说明](https://knowledge.broadcom.com/external/article/321259/choosing-a-network-adapter-for-your-virt.html)区分E1000仿真设备与面向性能的VMXNET3半虚拟设备。切换属于环境控制措施候选，不承诺单凭换型号就消除所有TX hang。

- 只操作原四台VM，按MAC匹配`.vmx`与现有IP，不新建VM，不改变CPU/内存/磁盘/桥接网络/MAC、项目二进制和工具版本。
- 先核查每台vmxnet3模块、VMware Tools、网络配置及原iperf3启动方式。完整备份各`.vmx`与必要客户机网络配置，保存校验值，敏感备份不入仓库。
- 若需要固定网卡名，通过仅匹配该MAC的`.link`保留ens32，避免原DHCP配置因设备名变化失效；保留原文件以便回滚。
- 从VM4试点：正常关机，确认虚拟机停止后仅把`ethernet0.virtualDev`从e1000改为vmxnet3，原MAC/连接网络/槽位不动；启动原VM并检查原IP、MAC、MTU、SSH与实际驱动。失败即正常关机回滚备份，不带着失联继续下一台。
- 试点可达后按同样步骤逐台处理其余三台；VM3原iperf3若未开机自启，应按记录恢复原版本与原参数的同一服务。检查三个Node配置回执、计量journal/收件箱、授权与资源回收。
- 网卡型号发生变化即建立新的环境档案与完整性能矩阵；不静默复用E1000的14次结果或CPU放置校准。旧数据仍作历史证据。
- 先做直连固定速率与不限速验证并检查驱动事件，再恢复P01；小时级稳定性属于后续P02，短测通过不能替代长稳。

以上为实施前方案。用户已明确批准采用；执行结果如下，不将短验证等同于永久修复或P01整体验收。

## 执行与验收

顺序为VM4→VM2→VM1→VM3，按MAC从VMware Workstation现有列表定位原`.vmx`。每台正常关机，只手工更改`ethernet0.virtualDev`，核对原MAC、原IP、ens32和MTU；自有按MAC匹配的`.link`固定名称。原CPU/内存/磁盘/连接网络未手工修改，没有新增VM。四台当前实际驱动均为vmxnet3，原内核与项目版本保持。VM3原`/usr/bin/iperf3 -s -D`在重启后按原参数恢复。

运行态复核修正：本机VMware Workstation为17.6.4 build-24832109，启动VMXNET3后自动将四台网卡PCI槽位32重分配为160，不能声称实际槽位未变。首次严格不变检查因此未通过；差异审查和按实际字段验收分别保留在`P01-vmxnet3-hardware-profile-review.json`及`P01-vmxnet3-hardware-profile.json`。原4vCPU、4096MiB、virtualHW20、MAC与连接网络核对保持；`.link`确保原ens32配置继续生效。迁移记录中的modified_vmx_sha256是启动前手工写入值，启动后的VMX校验值另存运行态档案。

| 原角色 | 原VM目录 | 备份子目录（位于该VM的review-backups内） | 验收 |
| --- | --- | --- | --- |
| VM4发压 | Debian 12.1 | P01-vmxnet3-1793146892148 | TCP及100M/1G/不限速UDP短探测，无新增NIC事件 |
| VM2出口 | Debian 12.2 | P01-vmxnet3-1793147037330 | 四协议共420报文内容一致，原环境审计通过 |
| VM1入口 | Debian 12.3 | P01-vmxnet3-1793147117199 | 四协议共420报文内容一致，原环境审计通过 |
| VM3目标/备用出口 | Debian 12.4 | P01-vmxnet3-1793147191022 | 完整路径420报文及12项TCP半关闭回归通过 |

宿主备份根为`D:\Virtual Machines`，每个备份含关机前与停止后的原VMX文件及SHA256记录；客户机网络原文件在`/opt/nyanpass/review-backups/P01-vmxnet3/<同一时间戳>/network-before.json`，权限0600/目录0700。回滚需先正常关机、恢复该VM的`stopped-original.vmx`再启动，并按网络备份恢复自有`.link`；不能编辑运行中VMX，也不回滚业务数据库。本次没有另行演练整机回滚。

原VM1～VM4 rmem_max/wmem_max均仍67108864，UDP min4096，Master为16777216/4096，重启前后核对相同。最终原13规则、组配置、计量/授权/资源与运行哈希审计通过。汇总证据`P01-vmxnet3-migration-validation.json`；每台阶段与恢复信息见`P01-nic-migration-<角色>.json`，回归见`P01-nic-<角色>-acceptance.json`。所有验收期间无新增NIC hang；这不承诺以后不复发。

P01新增逐次NIC健康保护，旧无守卫或E1000批次不自动复用。正式矩阵必须在同一VMXNET3档案下重建，CPU对照亦重测；E1000旧结果完整归档。首次健康守卫因Master缺少可选ethtool而未通过，记录保留；现将其标记不可用，内核日志仍必须成功读取，后续核查通过。
