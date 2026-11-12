# 当前版本 UDP 350 Mbps 与热点诊断

2026-11-04。诊断完成，350 Mbps正式输入门限未通过；完整长稳继续按用户要求暂缓，HP06未结案。当前原三Node已恢复HP05 `08dd01f74c6d59dc9a35d13500cdfb21e6ec24ddaf8fbf9ca7694d114f8d5dcf`，Master保持HP04b。生产Go源码、依赖和正式发布产物未改。见[机器可读汇总](UDP350_DIAGNOSIS.json)。

## 结论与边界

已定位当前主要CPU热点：入口时间读取及系统调用/调度，出口系统调用/调度。单纯把吞吐问题归给RF05预算锁或HP03 arena，当前样本不支持。裸RDTSC开销与VMware日志共同指向当前虚拟化时钟路径，应优先核对；没有重构前的同条件CPU/时钟样本，不能把历史跌幅全部归给它，也没有证明代码完全无成本。

最初“不限速高丢包时接收151～250Mbps”不等于无损带宽上限，本次同样不能用实际未发足的350M目标作350M验收。

## 原二进制实测

原VM、VMXNET3/MTU1500、四物理连接池、iperf3 3.12、VM4 CPU1、1400B、单流；省略3秒后30秒。只测当前版，不回装旧版。

| 路径 | 目标 Mbps | 实际发送 Mbps | 实际接收 Mbps | 最终丢失 % | 实际输入有效 |
| --- | ---: | ---: | ---: | ---: | --- |
| [direct](2026-11-04T09-04-41-030Z-e9950a/summary.json) | 350 | 233.87 | 231.55 | 0.9823 | 否 |
| [tls_simple](2026-11-04T09-07-45-901Z-7dc085/summary.json) | 350 | 241.92 | 207.52 | 14.2267 | 否 |

直连已经发不满350M，发压进程约99.9%一核；因此停止把正式350M能力判为通过/失败，未改变CPU亲和、内核、网卡、队列或目标速率来凑输入。TLS仍发生入口队列丢失，说明有可定位的转发路径开销；输入受限与节点开销分别成立。

## 20秒CPU与锁采样

原Node没有pprof入口，Linux没有perf/go/gdb/dlv。使用Windows原Go工具链构建临时overlay，原服务逐台备份、带15分钟自动恢复保护后切换，采样在原Linux执行；只加私有0600文件触发和0700目录，无网络监听器。临时构建未替换正式包；没有回灌数据库/journal。

先对TLS/HTTP/QUIC/WS两端各取20秒CPU＋互斥锁＋阻塞采样，发现cputicks明显受联合采样影响，因此CPU归因另取TLS/QUIC两端各20秒仅CPU样本。联合采样吞吐受到明显干扰，任何采样构建吞吐均不是正式发布成绩。mutex/block是累计profile，已经扣除每窗before；等待时间可跨并发工作者相加，不能当CPU占比。

仅CPU结果：

| 协议/节点 | time.Now底层 CPU % | 单调时间 CPU % | 系统调用 CPU % | arena.Borrow累计 CPU % |
| --- | ---: | ---: | ---: | ---: |
| tls_simple / ingress | 20.99 | 25.71 | 37.69 | 0.32 |
| tls_simple / egress | 0.07 | 10.89 | 69.57 | 0.00 |
| quic / ingress | 20.85 | 22.09 | 40.91 | 0.25 |
| quic / egress | 0.00 | 26.37 | 55.15 | 0.00 |

表中前三列是互不重叠的flat CPU样本；arena列是含被调用函数的累计值，不能与前三列相加。nativebudget的AcquireCached/Release等单函数累计值也很小，例如TLS入口AcquireCached约0.13%，并非已确认主因；低占比不是无开销证明。

调用链细化：TLS入口time.Now采样约65.75%来自handleManagedPacket、33.03%来自waitUDPPacketObserved；QUIC入口对应约48.89%/49.32%。runtime.nanotime还来自Go调度/定时器检查，QUIC另有monotime.Now。系统调用包含收发、读写和epoll；syscall平面热点不能进一步独断为某个网卡驱动或某次VM-exit。

联合采样20秒窗口的mutex累计等待：TLS入口35.20ms、出口7.50ms；HTTP入口51.80ms、出口15.52ms；QUIC入口366.44ms、出口290.27ms；WS入口52.42ms、出口9.63ms。未见预算/arena锁的大块阻塞证据，保留采样偏差与未采中事件的限制。阻塞profile中的channel/网络等待包含正常流水线等待，不等于死锁或CPU消耗。

[CPU分析索引](2026-11-04T09-18-31-278Z-f0caee/profile-analysis-index.json)、[联合分析索引](2026-11-04T09-11-11-928Z-7eb8b3/profile-analysis-index.json)记录原始文件SHA与top/cum/调用者输出。

## 不开网络、不采样时的时钟核对

原Node恢复后，在入口/出口/发压VM各运行独立纯计算夹具；CPU1，单工作线程，20000次×3组，没有改变Node的CPU设置。

| 操作 | 三台VM观测范围 |
| --- | ---: |
| time.Now | 7.09～7.43 µs/次 |
| time.Since（单调时钟） | 3.57～3.68 µs/次 |
| 裸RDTSC＋函数返回 | 3.51～3.85 µs/次 |
| 原子加法 | 4.81～4.84 ns/次 |

裸指令同样昂贵，说明问题不只在Go时间封装或项目策略锁。350Mbps/1400B约31250PPS，按7.3µs粗算，每包仅两个time.Now就约0.46CPU秒/秒，尚不含调度时钟和网络调用；这是当前成本估算，不是历史跌幅分解。两次时间读取保障到达/五秒有效期，且重构前已存在，不能称为本次重构新加的全部开销。

[时钟实测](2026-11-04T09-18-31-278Z-f0caee/clock-cost.json)、[裸指令实测](2026-11-04T09-18-31-278Z-f0caee/rdtsc-cost.json)。

## 虚拟化只读证据

四台VM的当前vmware.log均有 `Monitor Mode: ULM`，并在2026-11-02启动后记录 `Disabling TSC offsetting since TSC rates differ`，guest约3494401615、host约3494398658。主机HypervisorPresent=true，VBS状态字段为2；三台测量VM的Linux当前clocksource均为tsc。

[只读日志与VMX摘要](2026-11-04T09-18-31-278Z-f0caee/hypervisor-readonly.json)、[主机状态](2026-11-04T09-18-31-278Z-f0caee/host-virtualization.json)。[VMware官方说明](https://blogs.vmware.com/cloud-foundation/2020/05/28/vmware-workstation-now-supports-hyper-v-mode/)解释ULM通过Windows Hypervisor Platform运行，以兼容Hyper-V/VBS。ULM＋TSC offset关闭与裸RDTSC高成本一致，是优先核对方向；尚未用设置变更后的数据证实哪个开关能恢复，也没有更改Hyper-V/VBS、VMX、clocksource或电源设置。

## 下一步建议

先处理/验证当前虚拟化时钟执行路径，再重做同一350M输入校准，输入有效后才验收转发成绩。涉及主机重启及Windows功能影响时需单独确定方案，本次未执行。若继续保留现有宿主模式，代码应优先研究减少逐包时钟读取、协程/网络往返以及有界批处理；不是继续细化预算，也不是扩队列掩盖过载。不能删除授权、真实资源上限、计费或五秒时效来换成绩。

## 完整性与恢复

临时构建与当前源逐文件校验。第一次整文件复现因Go自动VCS版本戳变化不相同；ELF验证证明.text、gopclntab、数据等相同，rodata/buildinfo差异仅版本/提交时间/构建ID，详见两构建的baseline-code-identity.json，未伪称整文件同SHA。已归档运行时helper版本并核对原manifest SHA。

新增ELF校验器3项及既有性能数据解析6项纯数据检查通过；没有运行Windows网络测试exe，没有全包/race/历史版A/B或新增完整长稳。原8规则、组/schema、NIC、正式产物、账本owner/stream/序号/ACK与排空保持，采样和纯时钟单位均停止，原三Node哈希恢复，见[最终审计](2026-11-04T09-18-31-278Z-f0caee/final-audit.json)。
