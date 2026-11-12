const fs=require('fs'),path=require('path'),assert=require('assert/strict');
const {root,save}=require('./infra'),{record}=require('./record');
const d=path.join(root,'docs/benchmarks/2026-10-27/forwarding-review'),read=n=>JSON.parse(fs.readFileSync(path.join(d,n+'.json'))),f=n=>n.toFixed(3);
const release=read('L08-release-package'),validation=read('L08-full-validation'),full=read('L08-full-results'),cleanup=read('L08-full-cleanup'),current=read('L08-multicore-final-audit'),own=read('L08-multicore-ownership');
assert(validation.passed&&validation.business_checks_passed&&full.passed&&cleanup.cleaned&&cleanup.measurement_complete&&current.passed&&read('L08-multicore-cleanup').cleaned);
assert.equal(release.verification_complete,false);assert.equal(current.original_rules,8);assert(own.rows.length===2&&own.rows[0].label==='A1'&&own.rows[1].label==='B1');
for(const row of own.rows){assert(read('L08-multicore-'+row.label+'-cleanup').cleaned);assert.equal(row.sha256,row.version==='A'?release.baseline_node_sha256:release.node_sha256);assert(row.rows.every(r=>!r.equal_input));}
const initial=read('L08-performance-comparison'),paired=read('L08-paired-performance-results');assert(!initial.passed&&paired.complete&&!paired.passed);
assert(read('L08-root-cause-evidence').confirmed&&read('L08-dependency-change-review').passed&&read('L08-functional-complete').passed);
const tests=read('L08-final-go-tests'),queue=read('L08-quic-context-linux-tests');assert(tests.results.every(x=>x.code===0)&&queue.code===0&&read('L08-windows-tests').code===0);
const crashes=validation.recovery.filter(x=>x.kind==='egress-crash'),max=(e,k)=>Math.max(...e.protocols.map(p=>p[k]));assert.equal(crashes.length,3);
const after=Math.max(...crashes.map(x=>Math.max(max(x,'udp_all_new_after_command_seconds'),max(x,'tcp_all_new_after_command_seconds')))),request=Math.max(...crashes.map(x=>Math.max(max(x,'udp_from_request_seconds'),max(x,'tcp_from_request_seconds'))));assert(after<=5&&request<=15);
const names={'data-blackout':'定向短断','egress-crash':'出口SIGKILL','rule-update':'八规则目标更新','control-ledger-restart':'控制/主控/入口组合故障','egress-rollback':'出口回滚M03','egress-upgrade':'出口升级L08','ingress-rollback':'入口回滚M03','ingress-upgrade':'入口升级L08'};
const partial={passed:false,complete:false,reason:'Actual offered traffic below predeclared >=950Mbps in direct and QUIC; stop after A1/B1 instead of spending remaining four batches on failed prerequisite',planned_order:own.order,completed_order:own.rows.map(x=>x.label),rows:own.rows,cleanup:read('L08-multicore-cleanup'),current_audit:current};save('L08-multicore-performance-results',partial);
const report=[
 '# L08 QUIC 关闭阻塞与故障恢复：修复验收及待核验项','',
 '更新：2026-11-02。**修复、发布、功能回归和三轮组合故障验收已通过；正常 UDP 四流峰值回退调查尚未结案，L08 不标记全部完成。**','',
 '## 已确认的原因','',
 '原环境私有诊断构建取得13份经哈希核对的阻塞栈：最多24个发送者卡在 `QuicDatagramConn.Write → quic.Conn.SendDatagram → datagramQueue.Add`。规则关闭等待这些发送者退出，`PortManager.SyncRules`又持写锁等待关闭，导致后续其他协议规则应用与诊断读锁一起等待。旧版逻辑通道关闭没有唤醒共享物理连接上已满的 Datagram 发送队列；不能通过强制杀死共享连接来缩短这个等待。诊断构建与正式版本分开，原始栈保存在受保护的本地归档中。','',
 '## 修改与回归','',
 '- quic-go v0.64.1 本地依赖增加 `SendDatagramContext` 与队列可取消入队，旧接口保留；成功入队的帧不撤回，取消只终止等待入队。取消等待者会转交通知，避免其他健康通道有空位却继续睡眠。','- 逻辑 UDP 通道关闭、动态写期限及出口回程生命周期接入取消；不关闭其他规则的共享物理连接，不新增发送后台协程、调试监听器或故障期 Stream 回退，不改变拥塞、GSO、MTU策略。','- 保留196份上游生产源/许可/模块文件及逐文件哈希，上游生产代码仅改 `connection.go` 和 `datagram_queue.go`；应用涉及 `pkg/tunnel/quic_datagram.go`、`pkg/tunnel/quic.go` 和 `go.mod`。','- 真实认证 QUIC、持续满队列条件下，旧版逻辑关闭和写期限反例失败；新版 Linux 106 项相关包检查、依赖队列20次检查、针对性重复回归及 Windows 相关完整包通过。另420个UDP内容、12项TCP半关闭、8项双向计费场景通过。无 race detector 结果。','- 早期认证/饱和前置条件失败、Windows通配地址测试夹具失败均保留；只有最终明确满队列前提下的旧版失败用作反例。','',
 '## 原环境发布与版本边界','',
 `M03 Node：\`${release.baseline_node_sha256}\`。L08 Node：\`${release.node_sha256}\`。Windows Node：\`${release.windows_node_sha256}\`。`,
 `按原打包流程构建并逐台发布VM2→VM1→原VM3备用Node，包内Node及实际运行哈希已核对；原Node备份为各机 \`/opt/nyanpass/review-backups/L08-release/node\`，没有回滚业务数据库。正式故障批次Master为 \`${release.master_sha256}\`。`,
 `2026-11-02继续工作时，原环境规则已由13条变为8条，Master已更新为 \`${current.actual_hashes.find(x=>x.host==='192.168.0.194').sha256}\`。未恢复已删除规则，未更换当前Master；本轮性能对照固定这个Master及现有规则快照，仅切换M03/L08 Node。当前三台Node均已恢复L08，现有8规则定义/暂停状态/配置前后一致。两个环境阶段分别记录，不能当成完全相同条件。`,'',
 '## 三轮组合故障验收（2026-10-30）','',
 `MTU1500，四协议同时128个UDP源（各10PPS、1200B）和16条TCP流（各64KiB/秒），1800秒连续发送另12秒收包宽限，三轮24事件通过。三次出口异常重启全部流新回复最慢为命令完成后 **${f(after)}秒**、故障请求起 **${f(request)}秒**，达到预先声明5秒/15秒门限；请求起时间包含8秒systemd自动重启。门限不是任意网络/负载下的SLA。`,
 'P07旧版第三次出口异常退出为22.333/31.111秒；旧轮回滚M02、新轮回滚M03，前史不同，历史单点差值不作为统计显著性结论。修复后三次出口重启自身的结果如下，其他事件也完整保留。','',
 '| 轮 | 事件 | 全部UDP命令后 s | 全部TCP命令后 s | 请求起最慢 s |','| ---: | --- | ---: | ---: | ---: |',
 ...validation.recovery.map(e=>`| ${e.cycle} | ${names[e.kind]} | ${f(max(e,'udp_all_new_after_command_seconds'))} | ${f(max(e,'tcp_all_new_after_command_seconds'))} | ${f(Math.max(max(e,'udp_from_request_seconds'),max(e,'tcp_from_request_seconds')))} |`),'',
 '## 正确性、计费与回收','',
 '稳定区间合计1,481,888个UDP请求、18,539个TCP请求，没有缺失/本地错误/迟到或TCP失败。计划故障期间仍存在未回显、迟到及TCP失败，未掩去；稳定区间排除启动及事件邻近窗口，不代表故障无感。','',
 `已知字节探针合计${Object.values(full.ledger.probe_expected).reduce((a,b)=>a+b,0)}B精确对账；三轮已落盘批次跨入口异常退出保留并由主控确认。用户扣减${full.ledger.user_bytes}B与实际费率加权规则合计${full.ledger.expected_user_from_rules}B一致。未落盘的崩溃尾部仍可能丢计，健康约3秒检查点不是硬上界。`,
 `自然空闲60秒后暂停观察240秒，自有TCP/UDP会话、UDP缓冲、计费待发送归零，四个自有协议池释放，未强制GC；诊断pidfd峰≤1。按末次PID分段，FD末值${validation.resource.map(x=>x.segments.at(-1).fd_last).join('/')}，RSS末值${validation.resource.map(x=>f(x.segments.at(-1).rss_last_mib)).join('/')}MiB，不用进程重启后的下降证明无泄漏。`,
 `第三次出口重启窗口入口诊断最大滞后${f(read('L08-c3-control-observation').max_diagnostic_lag_ms/1000)}秒，P07同类观察约29.448秒。业务恢复以客户端原始回显判断，不依赖缓存快照。`,'',
 '## 正常 UDP 性能：仍未结案','',
 '原10%接收中位吞吐调查门限保持不变。以下两组四流结果都未通过，保留原始 passed:false，不能先宣称性能完全无回退，也不能在实际输入不同的情况下直接归因代码。','',
 '| 方法 / 条件 | M03接收中位 Mbps | L08接收中位 Mbps | 变化 | 解释 |','| --- | ---: | ---: | ---: | --- |',
 ...initial.rows.map(x=>`| 顺序、VM4 CPU1、${x.key} | ${f(x.before.receiver_mbps.median)} | ${f(x.after.receiver_mbps.median)} | ${x.change_percent.toFixed(2)}% | ${x.passed?'通过原门限':'未通过；实际输入下降'} |`),
 ...paired.comparisons.map(x=>`| 固定六批交错、CPU1、${x.key} | ${f(x.baseline_median_mbps)} | ${f(x.candidate_median_mbps)} | ${x.change_percent.toFixed(2)}% | 实际发送与接收同步变化 |`),'',
 '单CPU交错顺序预先固定A1-B1-B2-A2-A3-B3，各批直连与QUIC各1次30秒另3秒omit；每版本3次。QUIC实际发送中位约815.574/719.560Mbps，直连也同步下降约10.868%，源端近满单核。这支持输入/环境影响需要排除，尚不能确定唯一瓶颈或认定代码无回退。','',
 '### 四独立进程尝试（2026-11-02，前置条件未满足）','',
 '改为四个独立iperf3进程分别绑定CPU0～3，各250Mbps、1400B、独立规则/目标端口，共享同一个四槽auto预热QUIC池，仍30秒另3秒omit。预先要求每点实际输入≥950Mbps，再作固定六批比较；由于首轮直连和QUIC均不达标，在完成A1/B1后停止剩余四批。下表是单点，不计算三次中位数，也不冒充通过。四条规则/目标端口与旧单规则四流不同，结果不得直接拼接。','',
 '| 批次/Node | 直连发送/接收 Mbps | QUIC发送/接收 Mbps | 输入前提 |','| --- | --- | --- | --- |',
 ...own.rows.map(x=>{const a=x.rows.find(y=>y.route==='direct'),b=x.rows.find(y=>y.route==='quic');return `| ${x.label}/${x.version==='A'?'M03':'L08'} | ${f(a.sender_mbps)}/${f(a.receiver_mbps)} | ${f(b.sender_mbps)}/${f(b.receiver_mbps)} | 未达到950Mbps |`;}),'',
 '四个发压进程大部分接近满核，VM4 vmstat记录接近0%空闲；多进程本身未解除当前瓶颈。高负载还出现明显丢包，不能把这些过载数据作为正常负载丢包率。这里观察到L08单点接收高于M03，也不足以推翻前两轮未通过或证明无回退。首次准备遇到入口服务重启后未重连的404，修正夹具重试后重新起批；失败目录及摘要均保留。','',
 '## 下一步顺序与完成条件','',
 '1. **先校准原环境发压能力**：固定当前Master/规则/二进制与宿主状态，定位VM4及直连路径在目标输入下的限制。没有达到原定输入前，不继续反复切换版本堆样本，不改生产转发代码来迎合工具数值。','2. **再做可比性能对照**：若原环境能稳定提供≥950Mbps，按事前固定交错顺序补足每版本3点，保留发送/接收/丢失/CPU/网卡/池状态。若仍不能提供，单独说明可验证的目标负载范围；不能自动下调门限、降低输入后把1Gbps项标通过。','3. **最后结案**：等输入条件下仍超过10%下降，再定位新上下文入队路径开销并修复；通过后再完成相应发布、原环境验证和记录。现阶段发布包 `verification_complete:false`，路线保持“修复验收通过、四流性能待核验”。','',
 'QUIC运行中MTU降低后的恢复、历史CPU差异、旧UDP单包缺口保持原暂缓。未追加多日长稳、最大容量或全协议峰值矩阵。','',
 '## 证据入口','',
 `正式故障原始目录：\`${full.base}\`。后续四进程原始目录分别为 \`${own.rows[0].base}\`、\`${own.rows[1].base}\`。`,
 '公共摘要位于 `docs/benchmarks/2026-10-27/forwarding-review/`：`L08-root-cause-evidence`、`L08-final-go-tests`、`L08-quic-context-linux-tests`、`L08-windows-tests`、`L08-full-results/validation/cleanup`、`L08-performance-comparison`、`L08-paired-performance-results`、`L08-multicore-performance-results/cleanup/final-audit/environment-baseline`（均为JSON）。完整记录保留；当前规则快照不包含登录凭据。','',
 '[推进路径](P07_RECOVERY_FOLLOWUP_PATH.md) · [P07历史结果](P07_REPEATED_FAULT_RESULTS.md) · [执行日志](FORWARDING_REVIEW_EXECUTION_LOG.md)',''
 ];
const cal=read('L08-burst-direct-calibration'),calRaw=JSON.parse(cal.stdout);assert.equal(cal.code,0);assert(!calRaw.error);
const pos=report.indexOf('## 下一步顺序与完成条件');report.splice(pos,0,'### 追加直连发压校准','','同一原VM4→VM3:5201路径，以CPU1、单进程四流、每流250Mbps/32包突发（iperf3工具参数）、1400B、10秒另3秒omit尝试减少发压循环开销；实发'+f(calRaw.end.sum_sent.bits_per_second/1e6)+'Mbps，接收'+f(calRaw.end.sum_received.bits_per_second/1e6)+'Mbps，源进程CPU近100%，仍未达到950Mbps，因此不继续用这一方式起正式对照。此为短校准，不纳入原30秒三次中位数，不改变网络/内核/应用配置。','');
const paths=read('L08-path-calibration-results');assert(paths.complete&&paths.passed&&read('L08-path-calibration-cleanup').cleaned&&read('L08-path-calibration-final-audit').passed);report.splice(report.indexOf('## 下一步顺序与完成条件'),0,'### 回环与双向直连校准','','同一原环境、标准非突发发压、CPU1、单进程四流各250Mbps/1400B，10秒另3秒omit；VM4临时目标进程固定CPU2，VM3使用原5201服务。以下为单点工具/路径校准，不是隧道峰值或三次中位数。','','| 路径 | 发送 Mbps | 接收 Mbps | 源进程CPU % | 原始丢失 % |','| --- | ---: | ---: | ---: | ---: |',...paths.rows.map(x=>`| ${x.label==='loopback'?'VM4本机回环':x.label==='forward'?'VM4→VM3':'VM3→VM4'} | ${f(x.sender_mbps)} | ${f(x.receiver_mbps)} | ${f(x.cpu.host_total)} | ${f(x.lost_percent)} |`),'','回环绕过虚拟网卡仍未达到950Mbps，且两方向跨VM发压都接近满单核、实际输入不足；问题不限于QUIC路径或VM4单向发送。跨VM同时包含工具、系统调用、调度及虚拟网络开销，这些单点还不能确定哪个因素主导，不能自动归因某个驱动、网卡或电源方案。宿主空闲时平衡电源方案与CPU观察单独保留，未更改电源方案；空闲快照不能证明负载时原因。所有临时服务均已清理，最后8规则与三Node L08哈希审计通过。','');
fs.writeFileSync(path.join(root,'docs/L08_QUIC_CLOSE_RECOVERY_RESULTS.md'),report.join('\n'));
save('L08-progress-summary',{recovery_fix_accepted:true,overall_complete:false,normal_udp4_performance_accepted:false,report:'docs/L08_QUIC_CLOSE_RECOVERY_RESULTS.md',recovery_max_after_command_seconds:after,recovery_max_from_request_seconds:request,current_audit:current});
if(!process.argv.includes('--no-record'))record('L08','修复及故障验收通过；四流性能待核验','关闭阻塞栈已确认，取消入队修复/原三Node发布、Linux/Windows与功能/计费回归、1800秒三轮24组合事件及回收通过；出口重启全部流最慢命令后1.610秒/请求起10.336秒。顺序四流-12.695%、单CPU交错-11.805%两次门限未通过均保留，输入同步下降；新增四CPU四进程在原环境也未达到>=950Mbps输入，A1/B1后停止后四批，不能结论无回退。已清理恢复L08，当前Master已更新及现有8规则快照前后一致，不恢复已删规则。完整记录与下一步见L08_QUIC_CLOSE_RECOVERY_RESULTS.md；发布验收标记仍false。');
console.log(JSON.stringify({recovery_fix_accepted:true,overall_complete:false,report:'docs/L08_QUIC_CLOSE_RECOVERY_RESULTS.md'}));
