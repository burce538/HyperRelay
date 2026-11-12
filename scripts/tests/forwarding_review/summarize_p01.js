const fs=require('fs'),path=require('path');
const {root,save}=require('./infra');
const {routeNames,number,median,cell,metric,target,condition}=require('./p01_report_format');
const {derivePhase}=require('./normalize_p01_results');
const dir=path.join(root,'docs/benchmarks/2026-10-27/forwarding-review');
const read=name=>JSON.parse(fs.readFileSync(path.join(dir,name+'.json')));
const routes=['direct','single','tls_simple','http','quic','ws'];
function buildReport(core,modes,mixed,cold,resources){
 const byKey=new Map([...core.summary,...modes.summary].map(r=>[r.spec.key,r]));
 const group=key=>{const r=byKey.get(key);if(!r)throw Error('Missing condition '+key);return r};
 const resource=key=>{const r=resources.conditions.find(r=>r.key===key);if(!r)throw Error('Missing resources '+key);return r};
 const pathCell=(key,field)=>{const r=resource(key)[field];return r?`${number(r.median,0)} [${number(r.min,0)}～${number(r.max,0)}]`:'—'};
 const lines=['# P01 传输性能实测表','','状态：固定条件矩阵及补充测试已完成。本文展示该环境下的观测值；原始配对数据、命令、主机采样与NIC健康记录均保留。P02弱网和小时级长稳另行验收，本文不据此作公网评级。','','## 测试条件与读表口径','',
  '- 原VM1～VM4：4 vCPU、4 GiB、VMXNET3、MTU1500，iperf3 3.12；VMware Workstation 17.6.4。二进制SHA256见各批次manifest及最终审计。',
  '- 路径依次为直连、单端，以及VM4→VM1→协议隧道→VM2→VM3。双端默认4个物理连接槽位，测前全部预热并核对connected；空闲会话可回收，实际开流与字节见资源记录。单条业务流不自动拆成4条。',
  '- 吞吐每条件5次，3秒省略后约30秒稳态；客户端固定CPU1，转发节点使用原全部vCPU。单位Mbps为十进制，1000Mbps=1Gbps。',
  '- “中位 [最低～最高]”来自全部5次。各列单独统计，不代表同一次同时取得所有中位或最优值；逐次配对结果见附带JSON。',
  '- “完成/通过”表示测量及状态校验完成，不表示达到某个吞吐或丢包SLA。缺失指标不用0补齐；有部分有效指标时标注n。',
  '- UDP四流每流目标250Mbps，合计1000Mbps；新环境CPU校准未稳定发满，实际发送必须一起读。不限速也受单线程iperf3及主机能力限制，不能把这些值等同于系统总容量。',
  '- 各阶段使用同一NIC/内核档案并检查新增hang/watchdog、TX超时及主机重启；旧E1000、中断及无健康守卫批次不混入。',
  '- Node诊断显式开启，主机约每秒采样、管理员阶段指标约每3秒刷新；各协议一致。生产默认关闭诊断，本文没有假设其关闭时性能完全相同。',
  '', '## TCP：单流与四流','','以下为上行接收有效吞吐。四流列为4条业务流合计，不是每流吞吐。',
  '', '| 路径/隧道 | TCP单流 Mbps | TCP四流合计 Mbps | 单流重传次数 | 四流重传次数 |','| --- | ---: | ---: | ---: | ---: |'];
 for(const route of routes){const a=group(route+'-tcp1'),b=group(route+'-tcp4');lines.push(`| ${routeNames[route]} | ${metric(a,'receiver_mbps')} | ${metric(b,'receiver_mbps')} | ${metric(a,'retransmits',0)} | ${metric(b,'retransmits',0)} |`)}
 lines.push('','## UDP：单流不限速与四流目标1Gbps','','包长1400B。接收吞吐为主要性能值；发送不足部分不能直接当作链路丢失。低于目标的样本不称为“满1Gbps冲击”。',
  '', '| 路径/隧道 | 单流实际发送 Mbps | 单流接收 Mbps | 四流实际发送 Mbps | 四流接收合计 Mbps |','| --- | ---: | ---: | ---: | ---: |');
 for(const route of routes){const a=group(route+'-udp1-unlimited'),b=group(route+'-udp4-1G');lines.push(`| ${routeNames[route]} | ${metric(a,'sender_mbps')} | ${metric(a,'receiver_mbps')} | ${metric(b,'sender_mbps')} | ${metric(b,'receiver_mbps')} |`)}
 lines.push('','### UDP丢失与jitter','','丢失采用服务端最终receiver行的精确整数lost/total重新计算；iperf3 3.12客户端JSON在-O区间的远端错误累计与本地省略计数存在差异，原JSON值单独保留。jitter用同一服务端最终各流值按成功收到包数加权，再统计5次；服务端文本jitter精度0.001ms，显示更多小数不代表更高测量精度。它不是RTT或跨流延迟p99。来源与逐次校正见P01-result-derivation.json及[口径说明](P01_IPERF3_UDP_REPORTING.md)。',
  '', '| 路径/隧道 | 单流丢失 % | 四流丢失 % | 单流jitter ms | 四流加权jitter ms |','| --- | ---: | ---: | ---: | ---: |');
 for(const route of routes){const a=group(route+'-udp1-unlimited'),b=group(route+'-udp4-1G');lines.push(`| ${routeNames[route]} | ${metric(a,'lost_percent',4)} | ${metric(b,'lost_percent',4)} | ${metric(a,'weighted_flow_jitter_ms',4)} | ${metric(b,'weighted_flow_jitter_ms',4)} |`)}
 function udpTable(title,groups){lines.push('',title,'','| 条件 | 目标合计 Mbps | 实际发送 Mbps | 接收 Mbps | 丢失 % | 加权jitter ms |','| --- | ---: | ---: | ---: | ---: | ---: |');for(const r of groups)lines.push(`| ${condition(r.spec)} | ${target(r.spec)} | ${metric(r,'sender_mbps')} | ${metric(r,'receiver_mbps')} | ${metric(r,'lost_percent',4)} | ${metric(r,'weighted_flow_jitter_ms',4)} |`)}
 udpTable('## QUIC物理池大小：1/2/4/8',[group('quic-pool1-udp4'),group('quic-pool2-udp4'),group('quic-udp4-1G'),group('quic-pool8-udp4')]);
 lines.push('','池4复用上方同一核心条件的5次结果。池大小增加不等于单业务流自动条带化；实际每槽开流/字节/错误见[P01资源记录](P01_RESOURCE_AND_PATH_RESULTS.md)。');
 const transport=[group('quic-udp1-unlimited'),group('quic-stream-udp1'),group('quic-udp4-1G'),group('quic-stream-udp4')];udpTable('## QUIC UDP自动模式与强制Stream',transport);
 lines.push('','| 条件 | 入口Datagram提交包数 | 入口伴随Stream回退包数 |','| --- | ---: | ---: |');for(const r of transport)lines.push(`| ${condition(r.spec)} | ${pathCell(r.spec.key,'ingress_quic_datagrams_sent')} | ${pathCell(r.spec.key,'ingress_quic_fallbacks_sent')} |`);
 lines.push('','提交/回退是节点诊断窗口内计数，可能包含共享原规则活动，不等于远端送达；强制传统Stream通道不计入伴随回退包数，该列0不代表没有Stream业务。');
 lines.push('','## TCP方向：上行、反向与双向','','定向测试仅选TLS和QUIC；双向为每方向各1条数据流。上行是VM4→VM3，反向是VM3→VM4；双向两方向分别列出，不相加伪装成单方向吞吐。',
  '', '| 协议 | 方向 | 主方向实际发送 Mbps | 主方向接收 Mbps | 双向测试反方向接收 Mbps |','| --- | --- | ---: | ---: | ---: |');
 for(const route of ['tls_simple','quic'])for(const direction of ['upload','reverse','bidir']){const r=group(direction==='upload'?route+'-tcp1':route+'-tcp-'+direction);lines.push(`| ${routeNames[route]} | ${{upload:'上行',reverse:'反向',bidir:'双向'}[direction]} | ${metric(r,'sender_mbps')} | ${metric(r,'receiver_mbps')} | ${direction==='bidir'?metric(r,'reverse_receiver_mbps'):'—'} |`)}
 udpTable('## UDP单流速率：100/300Mbps与不限速',['tls_simple','quic'].flatMap(route=>[group(route+'-udp1-100000000'),group(route+'-udp1-300000000'),group(route+'-udp1-unlimited')]));
 const packets=[64,1200,1400,1472,2000,60000].map(n=>group(n===1400?'quic-udp1-100000000':'quic-packet'+n));udpTable('## QUIC包长：64～60000B（目标100Mbps）',packets);
 lines.push('','| 包长 B | 按接收有效吞吐折算PPS | 入口Datagram提交包数 | 入口Stream回退包数 |','| ---: | ---: | ---: | ---: |');for(const r of packets)lines.push(`| ${r.spec.length} | ${cell(r.all.map(x=>x.receiver_mbps*1e6/(r.spec.length*8)),0)} | ${pathCell(r.spec.key,'ingress_quic_datagrams_sent')} | ${pathCell(r.spec.key,'ingress_quic_fallbacks_sent')} |`);
 lines.push('','PPS按固定包长的有效负载吞吐÷(包长×8)折算，不是含封装/分片的网卡线速PPS。1400B复用QUIC单流100Mbps条件；计数窗口还包含iperf的4B UDP握手等小控制报文，少量Datagram提交不代表大包原生发送，需与包长桶一同核对。');
 lines.push('','## 实际混合包长与回退','','此项为100Mbps目标、64/1200/1400/60000B交替的双向回显，和单向iperf分开。统计3～33秒发送的报文在35秒前回显的cohort，按30秒计算吞吐，含2秒接收宽限；不是严格只计30秒内完成接收。',
  '', '| 次数 | 实际发送 Mbps | 回显接收 Mbps | 稳态发送/收到包数 | 稳态未回显 % | 内容错误/重复/乱序（全程） |','| --- | ---: | ---: | --- | ---: | --- |');
 for(const r of mixed.runs){const m=r.measured;lines.push(`| ${r.rep} | ${number(m.steady_sender_mbps)} | ${number(m.steady_receiver_mbps)} | ${m.steady_sent}/${m.steady_received} | ${number(m.steady_sent?(m.steady_sent-m.steady_received)*100/m.steady_sent:NaN,4)} | ${m.corrupt}/${m.duplicates}/${m.out_of_order} |`)}
 lines.push('','### 混合回显RTT分位数','','| 次数 | 包长 B | 样本数 | p50 ms | p95 ms | p99 ms |','| --- | ---: | ---: | ---: | ---: | ---: |');
 for(const r of mixed.runs)for(const [size,q]of Object.entries(r.measured.rtt_ms_by_size))lines.push(`| ${r.rep} | ${size} | ${q.samples} | ${number(q.p50,4)} | ${number(q.p95,4)} | ${number(q.p99,4)} |`);
 lines.push('','分位数仅覆盖收到且被抽样的回显；丢失报文没有RTT，不能用收到者p99推断全部报文尾延迟。');
 lines.push('','## 冷启动与物理预热：首响应','','使用原VM3:8081 HTTP服务。冷样本每次重启原Node且请求前实际池dials=0；暖样本先确认4个物理槽位connected。首响应从客户端开始连接计时，含应用/传输成本，不是单向网络时延或iperf jitter。',
  '', '| 协议 | 物理预热 | 连接建立 ms | 首响应 ms | 完整响应 ms | 全部5次首响应 ms |','| --- | --- | ---: | ---: | ---: | --- |');
 for(const r of cold.summary){const runs=cold.runs.filter(x=>x.protocol===r.protocol&&x.prewarm===r.prewarm);lines.push(`| ${routeNames[r.protocol]} | ${r.prewarm?'已预热':'冷启动'} | ${cell(runs.map(x=>x.measured.connect_ms),4)} | ${cell(r.first_byte_ms,4)} | ${cell(runs.map(x=>x.measured.total_ms),4)} | ${r.first_byte_ms.map(v=>number(v,4)).join(', ')} |`)}
 lines.push('','## 本轮实测的理解与后续验证','','本轮正式测量共255次：核心120、定向90、混合5、冷暖40；先导、CPU校准、预热及失败批次不计入。下面区分观测与解释，尚不据此修改生产默认值。',
  '', '- TCP四流在四种隧道中均高于各自单流，说明多业务流可以利用更多并行资源；它不能证明单流已经用满所有vCPU。直连和单端基线显著更高，双端封装/协议路径有额外成本，但尚无调用栈证据把成本归给某一个函数。',
  '- UDP不限速会把发压、排队和转发能力一起推到过载。单端单流5次的入口规则queue_drops增加660864～1991546包，QUIC单流增加551671～2736025包，同窗口入口内核RcvbufErrors均为0；入口应用队列是已观测到的丢弃位置。资源窗口含省略/收尾，不能把这些计数与30秒receiver丢失率直接逐包相减，也不能据此认定只需扩大队列。',
  '- QUIC的100Mbps、1400B单流五次均无服务端稳态丢失；300Mbps出现少量丢失，不限速单流丢失明显增大。64B测试实际发送仅33.13～52.73Mbps，同时入口队列丢弃明显；应按PPS、实际输入和队列预算分析，不能套用一个固定Mbps上限。',
  '- QUIC池1的四流接收为340.57～385.90Mbps；池2/4/8结果没有构成严格单调关系，且实际发送不同、未随机化交叉。当前证据支持保留池大小对并发的影响，尚不足以把默认池4直接改为8。自动与强制Stream也存在输入差异，不能只按各自中位吞吐判定胜负。',
  '- QUIC双向TCP上行为165.37～542.80Mbps、反向873.54～1060.29Mbps，明显不对称；TLS双向两方向较接近。这是需要后续复现并结合方向、调度和拥塞采样核查的现象，目前没有确认是实现缺陷。',
  '- 1472/2000/60000B实际走伴随Stream回退；混合长度五次内容错误和重复均为0，稳态cohort全部回显，同时保留全程乱序2～18次。冷暖首响应只反映本轮局域网HTTP请求：TLS、QUIC中位约从4.71/4.50ms降到2.93/3.07ms，不能外推公网或全部请求的尾延迟。',
  '', '后续P02先验证弱网、双向竞争、慢消费者和持续过载的队列/内存/等待期限，再完成至少小时级连续长稳；P03按这些证据选择优化。此次跨批次及休眠恢复后的累计运行不计作连续长稳。');
 lines.push('','## 全部稳态条件明细','','下表重复展示前文条件，便于核对参数，不代表新增独立运行。接收统计时长是端点实际值，控制/数据结束到达时间可能略有不同，不强行改为30秒。','','| 条件 | 目标合计 Mbps | 实际发送 Mbps | 接收 Mbps | 双向反方向接收 Mbps | 接收统计秒 |','| --- | ---: | ---: | ---: | ---: | ---: |');for(const r of [...core.summary,...modes.summary])lines.push(`| ${condition(r.spec)} | ${target(r.spec)} | ${metric(r,'sender_mbps')} | ${metric(r,'receiver_mbps')} | ${metric(r,'reverse_receiver_mbps')} | ${metric(r,'receiver_seconds',4)} |`);
 lines.push('','## 原始证据与适用范围','',`- 核心批次：${core.base}`,`- 定向批次：${modes.base}`,`- 混合批次：${mixed.base}`,
  '- 冷暖逐次结果：benchmarks/2026-10-27/forwarding-review/P01-cold-results.json。',
  '- 本报告逐次配对数值与条件：benchmarks/2026-10-27/forwarding-review/P01-summary.json；主机/队列/池/GC计数另见P01-resources.json。',
  '- 最终环境审计：P01-final-audit.json、P01-final-nic-health.json、P01-final-client-audit.json（同一forwarding-review目录）。原13条规则保留，临时规则/用户/实验参数已清理，默认池4/auto/预热恢复；五台主机NIC健康检查通过，发压机无残余iperf3进程。',
  '- 缺少调用栈采样时，不把syscall、softirq、GC、拥塞或卸载写成已定位的唯一瓶颈。节点进程/共享池指标可能包含原规则活动，采样峰值可能漏掉短尖峰。',
  '- 每秒资源采样覆盖五台Linux主机；Windows虚拟化宿主只有配置/版本核对，没有全程CPU调度采样，未排除其其他负载对波动的影响。',
  '- 按协议顺序串行测量，未做随机化交叉；宿主机曾由用户手动休眠，恢复后只复用完整5次且版本/参数/NIC档案一致的组。分批来源见manifest，不能把结果当作宿主负载完全隔离的因果实验。',
  '- 现有iperf3 3.12是单线程版本，四流不是四个发压线程，见[ESnet说明](https://software.es.net/iperf/faq.html)。本轮不外推全部vCPU容量、公网弱网表现或旧截图协议评级。',
  '- 已测选定组合，不是全部参数笛卡尔积；未测的HTTP/WS反向/双向、UDP反向/双向等不补填推测值。',
  '- [完整方案](P01_BENCHMARK_PROTOCOL.md) · [CPU放置校准](P01_PRODUCER_CPU_PLACEMENT.md) · [网卡事件与环境变更](P01_E1000_TX_HANG_INCIDENT.md)','');return lines.join('\n');
}
function main(){
 let core=read('P01-core-results'),modes=read('P01-modes-results');const mixed=read('P01-mixed-results'),cold=read('P01-cold-results'),resources=read('P01-resources');
 for(const [name,r]of Object.entries({core,modes,mixed,cold,resources}))if(!r.passed)throw Error(name+' is not accepted');
 for(const name of ['core','modes','mixed','cold'])if(!read('P01-'+name+'-cleanup').cleaned)throw Error(name+' cleanup incomplete');
 for(const [name,r]of Object.entries({core,modes,mixed,cold})){
  const cleanup=read('P01-'+name+'-cleanup');
  if(r.batch&&cleanup.batch!==r.batch)throw Error(name+' cleanup belongs to another batch');
  if(fs.statSync(path.join(dir,'P01-'+name+'-cleanup.json')).mtimeMs<fs.statSync(path.join(dir,'P01-'+name+'-results.json')).mtimeMs)throw Error(name+' cleanup predates results');
 }
 if(core.summary.length!==24||modes.summary.length!==18||mixed.runs.length!==5||cold.runs.length!==40||resources.conditions.length!==42)throw Error('Benchmark matrix incomplete');
 for(const r of [...core.summary,...modes.summary])if(r.repetitions!==5||r.all.length!==5||r.spec.clientCPU!==1)throw Error('Incomplete/different condition '+r.spec.key);
 const manifests=[core,modes].map(r=>JSON.parse(fs.readFileSync(path.join(r.base,'manifest.json'))));const profiles=[...manifests,mixed,cold];
 if(profiles.some(r=>r.nic_health_guard!==1)||profiles.some(r=>JSON.stringify(r.nic_health_profile)!==JSON.stringify(profiles[0].nic_health_profile)))throw Error('NIC health guard/profile differs');
 if(JSON.stringify(manifests[0].binaries)!==JSON.stringify(manifests[1].binaries))throw Error('Binaries differ');for(const r of cold.summary)if(r.repetitions!==5)throw Error('Incomplete cold/warm condition');
 const expected=[core,modes].flatMap(r=>JSON.parse(fs.readFileSync(path.join(r.base,'progress.json'))).rows.map(x=>x.folder)).sort();
 const actual=resources.rows.map(x=>x.folder).sort();if(JSON.stringify(expected)!==JSON.stringify(actual))throw Error('Resource report belongs to different runs');
 const finalAudit=read('P01-final-audit');if(!finalAudit.passed||fs.statSync(path.join(dir,'P01-final-audit.json')).mtimeMs<Math.max(...['core','modes','mixed','cold'].map(name=>fs.statSync(path.join(dir,'P01-'+name+'-cleanup.json')).mtimeMs)))throw Error('Final environment audit missing or stale');
 for(const name of ['P01-final-nic-health','P01-final-client-audit']){const audit=read(name);if(!audit.passed||fs.statSync(path.join(dir,name+'.json')).mtimeMs<Math.max(...['core','modes','mixed','cold'].map(phase=>fs.statSync(path.join(dir,'P01-'+phase+'-cleanup.json')).mtimeMs)))throw Error(name+' missing or stale');}
 const normalized=[core,modes].map(derivePhase);core=normalized[0].result;modes=normalized[1].result;
 save('P01-result-derivation',{passed:true,raw_files_unchanged:true,source:'iperf3 3.12 final receiver text for UDP count/loss and text-precision weighted jitter; exact JSON receiver byte/time for throughput',phases:normalized.map(r=>r.derivation)});
 const report=path.join(root,'docs/P01_BENCHMARK_RESULTS.md');fs.writeFileSync(report,buildReport(core,modes,mixed,cold,resources));
 save('P01-summary',{passed:true,core_conditions:24,modes_conditions:18,mixed_runs:5,cold_runs:40,report,core_base:core.base,modes_base:modes.base,mixed_base:mixed.base,binaries:manifests[0].binaries,nic_health_profile:profiles[0].nic_health_profile,conditions:[...core.summary,...modes.summary],cold_summary:cold.summary});console.log(JSON.stringify({report,core_conditions:24,modes_conditions:18}));
}
if(require.main===module)main();
module.exports={buildReport};
