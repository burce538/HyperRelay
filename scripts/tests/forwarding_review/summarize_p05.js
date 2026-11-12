// New-release matrix only. Original P01 evidence/report is never rewritten.
const fs=require('fs'),path=require('path');
const {root,save}=require('./infra');
const {derivePhase}=require('./normalize_p01_results');
const {summarizeRow}=require('./summarize_p01_resources');
const {routeNames,metric}=require('./p01_report_format');
const dir=path.join(root,'docs/benchmarks/2026-10-27/forwarding-review');
const read=n=>JSON.parse(fs.readFileSync(path.join(dir,n+'.json')));
function main(){
 const raw=read('P05-core-results'),clean=read('P05-core-cleanup'),audit=read('P05-final-audit');
 if(!raw.passed||!clean.cleaned||clean.batch!==raw.batch||!audit.passed)throw Error('Matrix/cleanup/audit incomplete');
 if(fs.statSync(path.join(dir,'P05-final-audit.json')).mtimeMs<fs.statSync(path.join(dir,'P05-core-cleanup.json')).mtimeMs)throw Error('Final audit predates cleanup');
 const manifest=JSON.parse(fs.readFileSync(path.join(raw.base,'manifest.json')));
 const release=read('P03-lowat-release-package');
 if(manifest.binaries.node_linux!==release.node_sha256||manifest.binaries.master_linux!==release.master_sha256)throw Error('Wrong release');
 const {result,derivation}=derivePhase(raw);
 if(result.summary.length!==24||derivation.rows.length!==120||result.summary.some(r=>r.repetitions!==5||r.all.length!==5))throw Error('Incomplete core matrix');
 const resources=derivation.rows.map(r=>summarizeRow(JSON.parse(fs.readFileSync(path.join(r.folder,'result.json')))));
 save('P05-resources',{passed:true,rows:resources,scope:'Whole sampler windows including omit/drain. Shared original Node traffic may be included. CPU is new paired data, not resolution of historical discrepancy.'});
 save('P05-result-derivation',{passed:true,raw_files_unchanged:true,...derivation});
 save('P05-summary',{passed:true,...result,binaries:manifest.binaries,report:'docs/P05_BENCHMARK_RESULTS.md'});
 const routes=['direct','single','tls_simple','http','quic','ws'],by=new Map(result.summary.map(r=>[r.spec.key,r]));
 const g=k=>{if(!by.has(k))throw Error('Missing '+k);return by.get(k)};
 const lines=['# P05 新版本全协议性能表','','状态：120轮固定条件测量、逐次有效性检查和最终清理审计完成。完成指测量有效，不表示全部条件达到某个性能SLA。',
  '',`Node SHA256：\`${release.node_sha256}\`。原Master未变；旧P01报告保留，不把不同版本结果混在一起。`,
  '', '原VM1～VM4，4vCPU/4GiB、VMXNET3、MTU1500；双端4个物理槽、auto、预热。iperf3 3.12客户端固定CPU1，单端和四种隧道均在原VM1/VM2，原VM3:5201接收。每条件5次，每次省略3秒后测量30秒。每格为中位数 [最低～最高]，Mbps为十进制；四流列为合计。各列独立统计，中位数不保证来自同一次；不以两列中位数之比推算丢失，逐次配对与接收端包计数见JSON。',
  '', '## TCP上行有效吞吐','','| 路径 | 单流 Mbps | 四流 Mbps | 单流重传 | 四流重传 |','| --- | ---: | ---: | ---: | ---: |'];
 for(const route of routes){const a=g(route+'-tcp1'),b=g(route+'-tcp4');lines.push(`| ${routeNames[route]} | ${metric(a,'receiver_mbps')} | ${metric(b,'receiver_mbps')} | ${metric(a,'retransmits',0)} | ${metric(b,'retransmits',0)} |`)}
 lines.push('','## UDP 1400B','','单流不限速；四流每流目标250Mbps，合计目标1Gbps。实际发送与目标不同；接收吞吐和丢失率须一起读。','','| 路径 | 单流发送 Mbps | 单流接收 Mbps | 四流发送 Mbps | 四流接收 Mbps |','| --- | ---: | ---: | ---: | ---: |');
 for(const route of routes){const a=g(route+'-udp1-unlimited'),b=g(route+'-udp4-1G');lines.push(`| ${routeNames[route]} | ${metric(a,'sender_mbps')} | ${metric(a,'receiver_mbps')} | ${metric(b,'sender_mbps')} | ${metric(b,'receiver_mbps')} |`)}
 lines.push('','| 路径 | 单流丢失 % | 四流丢失 % | 单流jitter ms | 四流加权jitter ms |','| --- | ---: | ---: | ---: | ---: |');
 for(const route of routes){const a=g(route+'-udp1-unlimited'),b=g(route+'-udp4-1G');lines.push(`| ${routeNames[route]} | ${metric(a,'lost_percent',4)} | ${metric(b,'lost_percent',4)} | ${metric(a,'weighted_flow_jitter_ms',4)} | ${metric(b,'weighted_flow_jitter_ms',4)} |`)}
 lines.push('','UDP丢失由服务端最终receiver整数计数重算，吞吐保留接收端JSON精确字节/时间；jitter按各流成功接收包数加权，原文本精度0.001ms。详见[P01口径](P01_IPERF3_UDP_REPORTING.md)。发送不足不计作网络丢失，jitter不是RTT。',
  '', '## 范围与原始证据','',`- 本轮原始目录：\`${result.base}\`，保留每轮命令、原JSON、服务端输出、主机资源、控制诊断、NIC前后状态和manifest。`,
  '- 逐次配对数值、规范化证明、资源和审计位于`benchmarks/2026-10-27/forwarding-review/P05-*.json`。',
  '- 按路径串行运行，未随机交叉；未严格隔离Windows宿主其他活动。iperf3 3.12为单线程，四流不等于四个发压线程，不能把此矩阵直接称作最大用户数或全机最大PPS。',
  '- 本批创建的其他自有测试规则初始为启用但无发压，轮到它们测量后才显式暂停；创建API不使用请求中的paused字段。没有同时启动其他发压任务，但空闲规则/池可能贡献资源基线，因此不是仅保留被测规则的完全隔离实验。后续容量工具已改为创建后显式暂停。',
  '- 本表仅上行TCP/UDP与固定1400B；没有补填反向、双向、其他包长、弱网或热降MTU成绩。容量边界与3660秒连续长稳分别由P06/P04验收。',
  '- TCP重传列来自iperf业务端连接，不是隧道物理连接的重传计数。UDP不限速单流出现明显丢失，属于过载条件，不能只凭收到者jitter较小评价体验；四流实发随宿主/发压能力波动，直连也未稳定达到目标1Gbps。',
  '- QUIC热降MTU恢复、历史CPU差异和旧UDP单包缺口继续暂缓。新结果不代表这些旧问题已解释。',
  '', '[补测路径](P04_P05_P06_VALIDATION_PATH.md)','');
 fs.writeFileSync(path.join(root,'docs/P05_BENCHMARK_RESULTS.md'),lines.join('\n'));
 console.log(JSON.stringify({passed:true,runs:120,conditions:24,report:'docs/P05_BENCHMARK_RESULTS.md'}));
}
if(require.main===module)main();
