const fs=require('fs'),path=require('path'),crypto=require('crypto'),assert=require('assert/strict');const {root,save}=require('./infra');
const dir=path.join(root,'docs'),meta=JSON.parse(fs.readFileSync(path.join(dir,'benchmarks/2026-10-27/forwarding-review/D01-docs-before.json')));
function table(text){const lines=text.split(/\r?\n/),at=lines.findIndex(x=>x.startsWith('|'));assert(at>=0);const out=[];for(let i=at;i<lines.length&&lines[i].startsWith('|');i++)out.push(lines[i].split('|').slice(1,-1).map(x=>x.trim()).slice(0,6));return out;}
const files=['udp_vs_tcp_tunnel_performance_analysis.md','udp_quic_datagram_and_async_performance_analysis.md'];const evidence=[];
for(const [index,file]of files.entries()){
 const raw=fs.readFileSync(path.join(root,meta.base,file)),sha=crypto.createHash('sha256').update(raw).digest('hex');assert.equal(sha,meta.before[file]);
 const original=raw.toString('utf8'),oldTable=table(original),historical='benchmarks/2026-10-29/D01/'+path.basename(meta.base)+'/'+file;
 const lines=[index?'# UDP异步队列与QUIC Datagram：历史分析校正':'# TCP与UDP隧道：历史测量与当前解释','',
 '校正日期：2026-10-29。本页保留原报告的历史测量值，校正已失效的实现描述与推断。原报告未绑定可独立核对的二进制哈希、网卡/采样和完整重复轮次，不能反推其精确源码阶段，不能当作当前版本性能上限。',
 `历史完整原文（含当时分析和推算）见[原始存档](${historical})，SHA256为${sha}。当前实现以[架构](FORWARDING_ARCHITECTURE_AND_CODE_LOGIC.md)、[路线](FORWARDING_REVIEW_AND_IMPROVEMENT_ROADMAP.md)与对应版本验收报告为准。`,'',
 '## 历史测量原值','',
 '下表沿用原始标注和数值，只去掉未经证明的机制/评级说明列。“物理/裸机”等名称属于原报告标注，虚拟机直连不能据此视为硬件物理上限。包长、发送/接收口径和PPS对应关系未按当前流程复核，保留原值，不与新版本合并排名。','',
 ...oldTable.map(row=>'| '+row.join(' | ')+' |'),'',
 '原文中的“完美支持”“支持上万/数万用户”等业务容量推算保存在存档，未作为验收结果。单路带宽相除不包含会话、PPS、包长、目标、尾延迟、配额及资源限制；当前只有实际测试工作点，见[P02-C](P02_SOAK_RESULTS.md)。','',
 '## 当前代码路径与旧结论的边界','',
 '- QUIC UDP当前实际调用SendDatagram/ReceiveDatagram，按逻辑UDP会话建立ChannelID；协商支持且大小允许时走原生Datagram，必要时可靠流回退。旧“只有EnableDatagrams、没有调用API”的代码摘录不代表当前源码。见[当前实现](../pkg/tunnel/quic_datagram.go)。',
 '- 原生Datagram丢失不重传该帧，仍加密、拥塞控制并可能等待发送队列；逻辑通道建立仍有认证和控制交换。回退改变保序/重传/排队特性，不保证所有MTU/网络都连通。不能从1400/1472B统一推导必然IP分片；热降MTU恢复的真实失败仍[暂缓](P02_QUIC_MTU_RECOVERY_PATH.md)。',
 '- 公用buffer为66KiB，借出/归还恢复完整可写长度；forwarder当前会话队列128包、每规则32MiB/进程128MiB预算和5秒开始写前资格期限。旧4096/8192队列和32KB描述属于历史，不能混为当前默认；Datagram接收另有独立预算。',
 '- 异步队列把主读取与写入等待分开，有满队列/预算/过期丢弃代价；不保证读取永不阻塞、任意负载线速、消灭死锁或零GC。实际丢弃/回收与资源边界见[P02资源](P02_RESOURCE_RESULTS.md)、[五秒策略](P02_PACKET_AGE_RESULTS.md)。',
 '- HTTP路径为裸TCP+smux，WS才有HTTP Upgrade。物理池预热减少物理建连冷启动，逻辑开流和认证仍有成本；四槽分摊逻辑流，单业务不会自动拆成四条。','',
 '## 算术、offload与测量校正','',
 '- 正确换算：125000 PPS × 1400B × 8 = 1400000000 bit/s，即1.4Gbps，不是350Mbps。300Mbps有效载荷、每包1400B约2.68万PPS；统计层、包长不同需另算。',
 '- 入口和出口在不同VM/核，不能把两机读写调用相加后都扣到同一核；每次调用固定2微秒、每包固定4次syscall等假设不能替代真实CPU/调用采样，更不能由此确认“300Mbps物理墙”。',
 '- UDP消息边界不禁止批处理。Linux支持批量收发及UDP_SEGMENT/UDP_GRO，使用与收益依内核、驱动、socket和代码；GSO可在软件执行，不能将GRO/TSO一概描述成网卡芯片聚合。标准1500 MTU下无额外头的IPv4 UDP有效载荷1472B、IPv6为1452B；1448B通常涉及TCP时间戳等头部，不能直接作为所有UDP包长。',
 '- io.CopyBuffer是否走splice取决于实际接口和包装；当前计量/策略包装存在，旧“直转一定零拷贝”的归因没有本轮运行证据。',
 '- iperf jitter反映已收到报文的特定到达变化，不是应用RTT/尾延迟，也不覆盖未收到者。低jitter不能证明隧道无排队，更不能单独定位丢包在内核。应同时保留发送/接收、失败、队列、内核错误与同机时间序列。','',
 '## 当前已验证内容与下一步条件','',
 '全协议、单流/四流等对应原版本条件见[P01实测](P01_BENCHMARK_RESULTS.md)；弱网见[P02-B.1](P02_WEAK_NETWORK_RESULTS.md)，固定负载小时验证见[P02-C](P02_SOAK_RESULTS.md)。',
 'P03先用真实socket确认接收窗口受限，再修复握手前设置时机；随后直接关联同槽积压并验证64KiB未发送阈值。最新TLS本轮无故障约2.24Gbps、约80ms RTT约120Mbps，小请求40/40、成功者p99约345ms。详见[窗口](P03_TCP_WINDOW_FIX_RESULTS.md)和[同槽验收](P03_SMALL_REQUEST_RESULTS.md)；不补成全协议新峰值/新版小时或最大用户数。',
 '批量IO、socket分片和微聚合继续作为有触发证据才考虑的候选；延迟、包边界、跨平台、资源与协议兼容须同条件验证，不能承诺直接消除瓶颈。历史CPU总账差异和旧UDP单包缺口仍保留，未测项目不写成通过。','',
 '参考：[Linux UDP](https://man7.org/linux/man-pages/man7/udp.7.html)、[内核卸载文档](https://docs.kernel.org/6.5/networking/segmentation-offloads.html)、[quic-go Datagram](https://quic-go.net/docs/quic/datagrams/)。外部说明用于机制边界，具体版本行为以锁定依赖源码和本项目实测为准。',''];
 fs.writeFileSync(path.join(dir,file),lines.join('\n'));assert.deepEqual(table(lines.join('\n')),oldTable,'Historical numeric table changed');
 evidence.push({file,archive:historical,archive_sha256:sha,preserved_table_rows:oldTable.length-2,preserved_columns:6});
}
save('D01-history-table-validation',{passed:true,evidence});console.log(JSON.stringify({passed:true,documents:evidence.length,preserved_rows:evidence.map(x=>x.preserved_table_rows)}));
