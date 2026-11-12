# Realm、GOST与本项目：原环境双节点原生TCP/UDP转发

2026-11-04，已完成16个条件，各一次。原VM4客户端 → VM1入口 → VM2出口 → VM3目标，相同两级用户态转发链路；直连校准绕过两个中继，因此不是相同转发跳数，不能将其直接当作90%效率门槛分母。原Node/Master始终保持当前版本，没有替换它们，测试结束原配置和8规则恢复。

## 实测数据

| 路径 | TCP单流 Gbps | TCP四流合计 Gbps | UDP单流实际发送→接收 Mbps（丢包率） | UDP四流总实际发送→接收 Mbps（丢包率） |
| --- | --- | --- | --- | --- |
| 直连校准 | 7.71 | 7.66 | 232.36 → 232.36（0.00%） | 406.87 → 406.87（0.00%） |
| Realm 2.9.6 | 2.09 | 2.56 | 246.93 → 243.74（1.29%） | 354.82 → 354.81（0.0011%） |
| GOST 3.3.3 | 2.66 | 2.92 | 249.80 → 249.62（0.07%） | 424.41 → 421.48（0.69%） |
| 本项目原生双节点 | 2.43 | 2.83 | 248.60 → 248.41（0.08%） | 422.50 → 412.97（2.29%） |

TCP为接收端有效吞吐；UDP保留实际发送和接收量，丢包按原server最终计数归一化，不用发送量冒充接收能力。单流目标350Mbps，四流每流250Mbps/总1Gbps；全部UDP条件实际输入仍未达到95%～105%门槛，不能宣称350M/1G无损能力通过，亦未用二分搜索测定最大零丢失容量。

## 相同的参数，以及没有假装相同的部分

- 原四台Linux VM、VMXNET3、MTU1500和原内核/sysctl/网卡设置；原iperf3 3.12，客户端固定CPU1。TCP单流/四流，UDP 1400B单流/四流，3秒omit＋30秒稳态，每条件一次。产品默认使用VM可用处理资源，未调整affinity或内核参数。
- Realm与GOST均在入口/出口运行原生TCP和原生UDP端口转发，两者各对应同一组端口/目标。UDP会话保活/idle配置60秒，GOST keepAlive=true、readQueueSize=128、readBufferSize=1500；Realm官方batch接收槽1500B，本轮1400B载荷适配。
- 本项目用两个device_group_out=0的直接转发规则串联，数据路径与两工具一致。管理、诊断、资源上限和计费保持运行；Realm/GOST不具备完全相同的这些功能，不能据裸转发结果直接决定完整产品替换。
- 三者的socket缓冲申请和内部算法保留产品实现，并非逐项内部参数完全一致。Realm/GOST原生模式没有本项目TLS/HTTP/WS/QUIC共享物理隧道池；本轮也不是这四类隧道的性能排名，尤其不能把原生UDP与UDP-over-TCP当成同一承载。
- 两个第三方产品及本项目均先通过TCP内容和35个1400B UDP内容短检查；未作高负载逐包hash、RTT/P99或长稳。CPU/RSS由实际候选进程PID采集，直连时只记录原Node后台参考；主机UDP错误计数含后台及omit窗口，不能逐个等同该产品或稳态丢失数。

## 资源和丢弃线索

| 产品/条件 | 入口/出口进程CPU，100%=一核 | 入口/出口峰值RSS MiB | 两台主机UDP RcvbufErrors增量 |
| --- | --- | --- | --- |
| Realm 2.9.6/tcp1 | 114.18% / 127.44% | 4.81 / 5.71 | 0 / 0 |
| Realm 2.9.6/tcp4 | 141.23% / 191.17% | 4.81 / 5.71 | 0 / 0 |
| Realm 2.9.6/udp1 | 87.06% / 77.73% | 4.94 / 5.95 | 0 / 49 |
| Realm 2.9.6/udp4 | 92.18% / 81.76% | 5.71 / 6.72 | 10 / 0 |
| GOST 3.3.3/tcp1 | 149.41% / 173.85% | 42.98 / 40.13 | 0 / 0 |
| GOST 3.3.3/tcp4 | 164.79% / 214.73% | 42.98 / 44.19 | 0 / 0 |
| GOST 3.3.3/udp1 | 190.47% / 186.32% | 54.07 / 54.64 | 0 / 247 |
| GOST 3.3.3/udp4 | 255.12% / 252.85% | 56.28 / 55.20 | 1238 / 6083 |
| 本项目原生双节点/tcp1 | 150.20% / 159.41% | 28.21 / 27.88 | 0 / 0 |
| 本项目原生双节点/tcp4 | 167.15% / 217.59% | 30.21 / 27.88 | 0 / 0 |
| 本项目原生双节点/udp1 | 194.12% / 158.32% | 32.21 / 37.88 | 0 / 0 |
| 本项目原生双节点/udp4 | 256.97% / 233.73% | 38.21 / 55.88 | 0 / 0 |

完整逐流输入、TCP重传、CPU/RSS、主机UDP错误及原始文件SHA见[测量JSON](2026-11-04T14-09-00-027Z-5e96ae/measurements.json)。本轮不是多轮交错统计；输入不同的条件不计算严格提升百分比。

## 官方产物与启动记录

- [realm v2.9.6](https://github.com/zhboner/realm/releases/download/v2.9.6/realm-x86_64-unknown-linux-gnu-glibc2.28.tar.gz)：realm-x86_64-unknown-linux-gnu-glibc2.28.tar.gz；发布包SHA256 a85652b940fa23bf08fd29582e33e87ea9c940a71bcc7d21df9c0bd03f351149，Linux二进制SHA256 74fd5f9ecd6ece01d20ced0d5b8e0ed42e7e5afc142616b674c74d24940199c3。
- [gost v3.3.3](https://github.com/go-gost/gost/releases/download/v3.3.3/gost_3.3.3_linux_amd64.tar.gz)：gost_3.3.3_linux_amd64.tar.gz；发布包SHA256 f4c1255dc892a7014c0ad6e5f1c3573108f7bea4403f04f21873406ab58aa666，Linux二进制SHA256 a60f87707d679d154fad93d05313284baf3dea71fdb9ec18afecaac35db946dd。

Realm默认GNU发布包要求GLIBC_2.38，原VM不支持；在发压前改用同版本官方glibc2.28包，未升级系统。首轮GOST启动曾错误使用小写-c，改为-C后35包内容检查通过；此前8个直连/Realm有效样本按原PID/boot、工具/产物/NIC/原始SHA核对后复用，仅补剩余8个条件，未重复已完成的性能样本。首轮失败和清理记录保留在[首轮](2026-11-04T13-58-16-825Z-148eca/failure.json)，续测核对见[resume](2026-11-04T14-09-00-027Z-5e96ae/resume.json)。

配置依据：[Realm项目](https://github.com/zhboner/realm)、[GOST原生转发](https://gost.run/en/tutorials/port-forwarding/)、[GOST UDP监听参数](https://gost.run/en/reference/listeners/udp/)。

## 恢复和范围

第三方程序只置于本轮私有测试目录，通过瞬时systemd服务运行；结束后服务、采样器、客户端发压和echo fixture全部停止。仅本项目原生对照阶段临时允许组10/20直接转发并创建4条规则，已恢复原config原值并删除测试规则/用户；没有回灌数据库或journal。Node/Master PID和SHA、五份本地产物、Go源码、原8规则/组/schema/NIC保持；账本owner/namespace/stream/sidecar保持、sequence不退、确认水位已结清，恢复timer清理。完整长稳仍暂缓。

证据：[本轮汇总](2026-11-04T14-09-00-027Z-5e96ae/summary.json)、[运行审计](2026-11-04T14-09-00-027Z-5e96ae/runtime-audit.json)、[账本](2026-11-04T14-09-00-027Z-5e96ae/final-ledger.json)、[API配置恢复](2026-11-04T14-09-00-027Z-5e96ae/api-cleanup.json)、[timer](2026-11-04T14-09-00-027Z-5e96ae/guard-audit.json)。

## 本轮可得出的结论

本项目原生TCP单流/四流约2.43/2.83Gbps，和GOST约2.66/2.92Gbps接近，本轮高于Realm约2.09/2.56Gbps，不能笼统认定自研TCP存在数量级性能差距。

UDP单流实际输入约247～250Mbps接近，Realm的入口/出口CPU约0.87/0.78核，低于GOST约1.90/1.86核及本项目约1.94/1.58核，RSS也更低；这是值得借鉴的效率差异，但产品功能和内部缓冲并非等价。

UDP四流GOST与本项目实际输入约424/423Mbps接近，丢包约0.69%/2.29%，本项目丢包仍需改进。Realm此时只实际输入约355Mbps，不能把其接收355Mbps当成最高能力或与另两者直接计算提升比例。主机UDP RcvbufErrors不足以解释本项目全部丢失，不能仅凭此表给出唯一原因。

本轮支持继续针对UDP处理效率和丢失定位，尚不支持“全部换Rust或换Realm就会整体更快”的结论；350M/1G有效输入和零丢失容量仍未验收。
