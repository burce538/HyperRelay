// Summarize already completed runs and prove the UDP pool's actual slot count.
const fs=require('fs'),path=require('path'),assert=require('assert/strict'),zlib=require('zlib');
const {root,sha}=require('./support'),nic=require('../forwarding_review/nic_health');
const read=p=>JSON.parse(fs.readFileSync(path.join(root,p)));
function main(){
 const parentRun=read('docs/refactor/HP06/single-physical-latest.json').run,parent=read(parentRun+'/summary.json');
 assert(parent.passed&&parent.physical_pool_size===1&&parent.samples===20&&parent.original_pool_size_restored===4);
 for(const f of ['runtime-audit','ledger-after','guard-audit'])assert(read(parentRun+'/'+f+'.json').passed);
 assert(read(parentRun+'/cleanup.json').restored_original_pool4&&read(parentRun+'/pool-restored.json').original_config_verified);
 const current4=read(read('docs/refactor/HP06/ub-final-latest.json').run+'/summary.json').performance_run;
 const old4=read(read('docs/refactor/HP06/pre-refactor-once-latest.json').run+'/summary.json').performance_run;
 const runs=[{version:'current',size:1,run:parent.current_run},{version:'RF00',size:1,run:parent.old_run},{version:'current',size:4,run:current4},{version:'RF00',size:4,run:old4}];
 const measurements=[],sources=[];let commonTools;
 for(const r of runs){
  const summary=read(r.run+'/summary.json'),manifest=read(r.run+'/manifest.json'),progress=read(r.run+'/progress.json'),own=read(r.run+'/ownership.json');
  assert(summary.passed&&summary.samples===10&&summary.repetitions===1&&manifest.pool.size===r.size);
  assert.equal(summary.node_sha256,r.version==='current'?parent.current_sha256:parent.old_sha256);assert.equal(summary.master_sha256,parent.master_sha256);
  assert(read(r.run+'/cleanup.json').cleaned&&read(r.run+'/runtime-audit.json').passed);
  const tools=read(r.run+'/tools.json');if(!commonTools)commonTools=tools;else assert.deepEqual(tools,commonTools);
  assert.equal(nic.changes(read(parentRun+'/manifest.json').network,manifest.network).length,0);
  for(const row of progress.rows){
   assert.equal(sha(path.join(root,row.folder,'client.stdout.json')),row.raw_sha256);
   const raw=read(row.folder+'/client.stdout.json');assert.equal(raw.end.streams.length,row.spec.parallel);
   let pool=null,sessions=null,sessionsAfter=null,controlRaw=null,controlSHA=null;
   if(row.spec.route!=='direct'){
    const id=own.rules.find(x=>x.route===row.spec.route)?.id;assert(id);
    for(const node of [row.node_before.ingress,row.node_after.ingress]){
     const rule=node.diagnostics.rules.find(x=>x.rule_id===id&&x.udp);assert(rule);
     const p=node.diagnostics.pools.find(x=>x.id===rule.pool_id);assert(p&&p.slots.length===r.size&&p.slots.every(s=>s.connected)&&p.prewarm&&p.warmup_finished);
     pool={id:p.id,slots:p.slots.length,connected:p.slots.filter(x=>x.connected).length,udp_mode:p.udp_mode};sessionsAfter=rule.udp.sessions;
    }
    controlRaw=row.folder+'/control.json.gz';controlSHA=sha(path.join(root,controlRaw));const controls=JSON.parse(zlib.gunzipSync(fs.readFileSync(path.join(root,controlRaw))));
    sessions=Math.max(0,...controls.map(s=>s.ingress?.diagnostics?.rules.find(r=>r.rule_id===id&&r.udp)?.udp.sessions||0));
    assert.equal(sessions,row.spec.parallel,'Business UDP sessions observed during load differ from declared flows');
   }
   measurements.push({version:r.version,physical_pool_size:r.size,route:row.spec.route,udp_flows:row.spec.parallel,tx_mbps:row.stats.sender_mbps,rx_mbps:row.stats.receiver_mbps,loss_percent:row.stats.lost_percent,input:row.offered_input,observed_udp_pool:pool,observed_udp_sessions:sessions,udp_sessions_after:sessionsAfter,control_raw:controlRaw,control_sha256:controlSHA,resources:row.resources,evidence:r.run,raw:row.folder+'/client.stdout.json',raw_sha256:row.raw_sha256});
  }
  sources.push({...r,node_sha256:summary.node_sha256,manifest_sha256:sha(path.join(root,r.run,'manifest.json')),summary_sha256:sha(path.join(root,r.run,'summary.json'))});
 }
 const get=(version,size,route,flows)=>measurements.find(r=>r.version===version&&r.physical_pool_size===size&&r.route===route&&r.udp_flows===flows);
 const comparisons=[];for(const version of ['current','RF00'])for(const route of ['tls_simple','http','quic','ws'])for(const flows of [1,4]){const a=get(version,1,route,flows),b=get(version,4,route,flows);comparisons.push({version,route,udp_flows:flows,pool1:a,pool4:b,aggregate_actual_input_within_2pct:Math.abs(a.tx_mbps/b.tx_mbps-1)<=.02,target_inputs_both_valid:a.input.valid&&b.input.valid})}
 const summary={passed:true,parent_run:parentRun,new_samples:20,reused_pool4_samples:20,rounds_per_new_version:1,physical_sizes:[1,4],udp_flows:[1,4],actual_udp_pool_slots_verified:true,actual_udp_sessions_verified:true,original_pool4_restored:true,current_nodes_restored:true,master_fixed:true,formal_350m_1g_acceptance:false,performance_percentage_claim:false,long_soak_paused:true,sources};
 fs.writeFileSync(path.join(root,parentRun,'measurements.json'),JSON.stringify({summary,measurements,comparisons},null,2)+'\n');
 const n=x=>Number(x).toFixed(2),name=r=>({tls_simple:'TLS',http:'HTTP',quic:'QUIC',ws:'WS'}[r]);
 let tables='';
 for(const version of ['current','RF00']){
  tables+='### '+(version==='current'?'当前版本':'重构前RF00版本')+'\n\n| 协议 | 1物理/UDP单流：发送→接收 Mbps（丢包） | 4物理/UDP单流 | 1物理/UDP四流合计 | 4物理/UDP四流合计 |\n| --- | --- | --- | --- | --- |\n';
  for(const route of ['tls_simple','http','quic','ws']){const cell=r=>n(r.tx_mbps)+' → '+n(r.rx_mbps)+'（'+n(r.loss_percent)+'%）';tables+='| '+name(route)+' | '+cell(get(version,1,route,1))+' | '+cell(get(version,4,route,1))+' | '+cell(get(version,1,route,4))+' | '+cell(get(version,4,route,4))+' |\n'}tables+='\n';
 }
 let direct='| 版本/物理池档位 | 直连单流实际发送/接收 Mbps | 直连四流总实际发送/接收 Mbps |\n| --- | --- | --- |\n';
 for(const r of runs){const a=get(r.version,r.size,'direct',1),b=get(r.version,r.size,'direct',4);direct+='| '+r.version+'/'+r.size+' | '+n(a.tx_mbps)+' / '+n(a.rx_mbps)+' | '+n(b.tx_mbps)+' / '+n(b.rx_mbps)+' |\n'}
 const doc='# 单条物理隧道连接：当前版与重构前版UDP复测\n\n2026-11-04。按用户“试试单条物理连接”，在原Linux环境临时把入口Node进程的池大小设为1；当前版和RF00原始Node各跑一轮10条件，结束恢复当前三Node及原4连接配置。未改产品Go代码、NIC/MTU、内核或工具链，没有新建测试环境，长稳继续暂缓。\n\n## 测试口径与实证\n\n- 物理连接指被测入口到出口的业务隧道池。每个协议实际仅1条；TCP控制通道和UDP数据通道使用同一规则的池。主控控制连接及不相关原规则的池不算被测物理连接。\n- 不只修改配置：临时环境值/实际进程值均为1；每个非直连条件前后，按UDP规则的pool_id核对实际slots=1且connected=1，并从压力期间的快照及iperf两端报告验证1/4业务流；结束后部分会话已回收，不把结束时会话数当作压力期间流数。全部检查通过，证据见[测量与池核对]( '+parentRun.split('/').at(-1)+'/measurements.json)。\n- TLS/HTTP/QUIC/WS，1400B，单流目标350Mbps；四流每流250Mbps、总目标1Gbps。原iperf3 3.12、发压CPU1、3秒omit＋30秒稳态、预热开启、QUIC auto、诊断开启。每版本/条件仅一次。\n- 当前Node '+parent.current_sha256+'；旧Node '+parent.old_sha256+'，沿用RF00冻结原始二进制，未重构建；Master固定 '+parent.master_sha256+'。测的是两个转发面版本，未切换旧Master。\n- 4物理列引用前两轮已冻结的记录，本次不重跑4物理连接。所有发送量均列出，不将不同实际输入下的观测直接算成提升比例。\n\n## 实际结果\n\n'+tables+'## 直连输入校准\n\n'+direct+'\n单流350Mbps、四流总1Gbps输入必须在95%～105%，各流亦须满足。这里直连和多项实际输入仍不足，未取得目标负载正式容量验收；总输入接近也不等于每流/突发一致。本轮不测高负载RTT/P99，iperf jitter不能替代RTT。CPU/RSS、逐流实际输入、原始结果SHA、1/4物理输入接近程度均在测量JSON。\n\n## 恢复与清理\n\n入口池大小是进程级参数，临时影响入口全部隧道池，结束删除本轮独占drop-in；原服务文件/drop-in哈希及实际池值恢复4，并核对原活跃池实际四槽就绪。旧版阶段复用420内容包/8精确计费安全检查后发压，再自动恢复当前三Node。当前五份本地产物与Go源码保持，Master/PID及原8规则/组/schema/NIC保持；账本namespace/owner/stream/sidecar不变、sequence不退且已结清，没有回灌数据库或journal。所有测试用户、规则、服务和恢复timer清理，二进制备份保留。\n\n证据：[本次总汇]( '+parentRun.split('/').at(-1)+'/summary.json)、[当前版1物理]( '+parent.current_run.split('/').at(-1)+'/summary.json)、[旧版1物理]( '+parent.old_run.split('/').at(-1)+'/summary.json)、[原配置恢复]( '+parentRun.split('/').at(-1)+'/pool-restored.json)、[运行审计]( '+parentRun.split('/').at(-1)+'/runtime-audit.json)、[账本]( '+parentRun.split('/').at(-1)+'/ledger-after.json)、[timer]( '+parentRun.split('/').at(-1)+'/guard-audit.json)。\n';
 fs.writeFileSync(path.join(root,'docs/refactor/HP06/SINGLE_PHYSICAL_UDP_RESULTS.md'),doc.replaceAll(']( ',']('));
 fs.appendFileSync(path.join(root,'docs/refactor/EXECUTION_LOG.md'),'\n### 2026-11-04：单物理连接UDP复测\n\n按用户指令临时设置入口池大小1，当前版与RF00各10条件一次，所有非直连条件按UDP规则pool_id实证实际1物理、业务1/4流。4物理列复用历史冻结数据；结束恢复当前三Node与原4连接配置，原规则/产物/账本/NIC及恢复timer审计通过，未启动长稳。结果见[单物理UDP记录](HP06/SINGLE_PHYSICAL_UDP_RESULTS.md)，实际输入不足限制保留，不计算严格提升百分比。\n');
 console.log(JSON.stringify({passed:true,new_samples:20,reused_pool4_samples:20,pool_slots_and_udp_sessions_verified:true,restored_pool_size:4,report:'docs/refactor/HP06/SINGLE_PHYSICAL_UDP_RESULTS.md'}));
}
main();
