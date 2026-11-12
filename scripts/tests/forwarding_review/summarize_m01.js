const fs=require('fs'),path=require('path'),zlib=require('zlib'),assert=require('assert/strict');
const {root,save}=require('./infra'),{number:n}=require('./p01_report_format');
const d=path.join(root,'docs/benchmarks/2026-10-27/forwarding-review'),phases=['tls_simple','http','quic','ws'],names={tls_simple:'TLS/TCP',http:'HTTP+smux',quic:'QUIC',ws:'WS'};
const med=a=>{const b=a.filter(Number.isFinite).sort((a,b)=>a-b);return b.length?b[Math.floor(b.length/2)]:null};
const read=f=>JSON.parse(fs.readFileSync(f));
const lines=f=>zlib.gunzipSync(fs.readFileSync(f)).toString().trim().split('\n').filter(Boolean).map(JSON.parse);
const summary=[],rawMemory=[];
for(const phase of phases){const file=path.join(d,'M01-'+phase+'-validation.json');if(!fs.existsSync(file))continue;const v=read(file),r=read(path.join(d,'M01-'+phase+'-results.json'));assert(v.passed&&v.base===r.base);const ctrl=lines(path.join(r.base,'control.ndjson.gz'));
 for(const role of ['ingress','egress']){const raw=lines(path.join(r.base,'memory-'+role+'.ndjson.gz')),base=ctrl.filter(x=>x.stage==='baseline_paused'),baseline={rss_mib:med(base.map(x=>x.memory[role].status_kib.VmRSS/1024)),fd:med(base.map(x=>x.memory[role].fd_count)),heap_mib:med(base.map(x=>x[role].diagnostics.process.heap_bytes/1024**2)),goroutines:med(base.map(x=>x[role].diagnostics.process.goroutines)),gc_count:base.at(-1)[role].diagnostics.process.gc_count};
  rawMemory.push({phase,role,samples:raw.length,peak_rss_mib:Math.max(...raw.map(x=>x.status_kib.VmRSS))/1024,max_swap_mib:Math.max(...raw.map(x=>x.status_kib.VmSwap))/1024,min_host_available_mib:Math.min(...raw.map(x=>x.host_memory_kib.MemAvailable))/1024});
  for(const row of r.rows){const c=ctrl.filter(x=>x.cycle===row.cycle),load=c.filter(x=>x.stage==='load'),idle=c.filter(x=>x.stage==='natural_idle'),recovery=c.filter(x=>x.stage==='paused_recovery'),tail=recovery.filter(x=>x.memory[role].monotonic>=recovery.at(-1).memory[role].monotonic-60),last=recovery.at(-1),lastSmaps=raw.filter(x=>x.monotonic<=last.memory[role].monotonic&&x.smaps_kib).at(-1);
   const max=(a,f)=>a.length?Math.max(...a.map(f)):null;
   summary.push({phase,role,cycle:row.cycle,flows:r.config.flows,base:r.base,baseline,qualified:row.qualified,measurement_complete:row.measurement_complete,guarded:Boolean(row.stopped_by_guard||row.observation_guard),whole_cycle_peak_rss_mib:max(c,x=>x.memory[role].status_kib.VmRSS/1024),load_peak_rss_mib:max(load,x=>x.memory[role].status_kib.VmRSS/1024),load_peak_fd:max(load,x=>x.memory[role].fd_count),natural_idle_last_rss_mib:idle.at(-1).memory[role].status_kib.VmRSS/1024,paused_end_rss_mib:last.memory[role].status_kib.VmRSS/1024,paused_tail60_rss_median_mib:med(tail.map(x=>x.memory[role].status_kib.VmRSS/1024)),paused_tail60_heap_median_mib:med(tail.map(x=>x[role].diagnostics.process.heap_bytes/1024**2)),paused_tail60_fd_median:med(tail.map(x=>x.memory[role].fd_count)),paused_tail60_goroutines_median:med(tail.map(x=>x[role].diagnostics.process.goroutines)),paused_end_gc_count:last[role].diagnostics.process.gc_count,paused_end_anon_huge_mib:lastSmaps?.smaps_kib.AnonHugePages/1024,paused_end_lazyfree_mib:lastSmaps?.smaps_kib.LazyFree/1024,below_next_start_margin:row.below_next_start_margin});
  }
 }
}
const completed=[...new Set(summary.map(x=>x.phase))],all=completed.length===4;
const out=['# M01 高并发内存循环回收结果','',`状态：${all?'四协议测量、对账和清理完成':'分组执行中；已记录'+completed.map(x=>names[x]).join('、')}。有效测量不等于已证明无泄漏。`,
 '', '原Master及VM1～VM4、VMXNET3、MTU1500；沿用P03-4生产Node及P06 Go回显工具。每组独立重启同版本入口/出口以建立基线，组内循环不重启、不强制GC，不改GODEBUG/THP/sysctl。每连接每秒64B回显，200连接/秒建连、保持60秒，停止发压后自然空闲60秒，再暂停测试规则观察240秒。TLS/HTTP/WS4096连接，QUIC400连接。保护停止的组保留部分观测，不补成完成三轮。',
 '', '## 每轮RSS与FD','', 'RSS来自1秒/proc采样与控制快照，峰值可能遗漏尖峰；自然空闲与暂停后的资源释放是不同阶段。末60秒指暂停后观察期的最后60秒。',
 '', '| 协议 | 节点 | 轮 | 负载验收 | 基线RSS MiB | 负载RSS采样峰 MiB | 自然空闲末RSS MiB | 暂停观察末RSS MiB | 末60秒RSS中位 MiB | FD基线/负载峰/末中位 |',
 '| --- | --- | ---: | --- | ---: | ---: | ---: | ---: | ---: | --- |'];
for(const x of summary)out.push(`| ${names[x.phase]} | ${x.role==='ingress'?'入口':'出口'} | ${x.cycle} | ${x.guarded?'保护停止':x.qualified?'通过':'业务条件未满足'} | ${n(x.baseline.rss_mib)} | ${n(x.load_peak_rss_mib)} | ${n(x.natural_idle_last_rss_mib)} | ${n(x.paused_end_rss_mib)} | ${n(x.paused_tail60_rss_median_mib)} | ${x.baseline.fd}/${x.load_peak_fd}/${x.paused_tail60_fd_median} |`);
out.push('','## 活跃资源及驻留页','', '| 协议 | 节点 | 轮 | 已分配堆（HeapAlloc）基线/末60秒中位 MiB | goroutine基线/末中位 | GC基线/末次数 | 最后匿名大页 MiB | 最后LazyFree MiB | 低于900MiB继续阈值 |','| --- | --- | ---: | --- | --- | ---: | ---: | ---: | --- |');
for(const x of summary)out.push(`| ${names[x.phase]} | ${x.role==='ingress'?'入口':'出口'} | ${x.cycle} | ${n(x.baseline.heap_mib)}/${n(x.paused_tail60_heap_median_mib)} | ${x.baseline.goroutines}/${x.paused_tail60_goroutines_median} | ${x.baseline.gc_count}/${x.paused_end_gc_count} | ${n(x.paused_end_anon_huge_mib)} | ${n(x.paused_end_lazyfree_mib)} | ${x.below_next_start_margin?'是':'否'} |`);
out.push('','## 各组末端RSS趋势','', '下列差值为同一进程各轮暂停观察尾段的中位数比较；三轮不是统计显著性或长期泄漏证明。启动后缓存形成、池及运行时驻留均可能使RSS高于冷基线。');
for(const phase of completed)for(const role of ['ingress','egress']){const rows=summary.filter(x=>x.phase===phase&&x.role===role);out.push('',`${names[phase]} ${role==='ingress'?'入口':'出口'}：${rows.map(x=>'第'+x.cycle+'轮 '+n(x.paused_tail60_rss_median_mib)+'MiB').join(' → ')}；最后轮相对首轮${n(rows.at(-1).paused_tail60_rss_median_mib-rows[0].paused_tail60_rss_median_mib)}MiB。`)}
out.push('','## 1秒原始内存复核','','原始峰值覆盖组内全部阶段，可能高于控制快照表中单独负载阶段的峰值；swap与主机可用内存按同一PID的完整采样窗口记录。','','| 协议 | 节点 | 原始RSS峰 MiB | 最大VmSwap MiB | 主机最低MemAvailable MiB |','| --- | --- | ---: | ---: | ---: |');
for(const x of rawMemory)out.push(`| ${names[x.phase]} | ${x.role==='ingress'?'入口':'出口'} | ${n(x.peak_rss_mib)} | ${n(x.max_swap_mib)} | ${n(x.min_host_available_mib)} |`);
out.push('','## 已确认的缓冲成本与待验证优化','','[双向TCP转发](../pkg/relay/relay.go)的两个复制方向各申请一块[66KiB通用缓冲](../pkg/pool/pool.go)，并在复制结束后归还sync.Pool。4096条连接仅这部分申请容量为4096×2×66KiB=528MiB，实际Go分配还可能取整；此值不是RSS预测，也不包括smux/QUIC、TLS、goroutine和内核socket。缓冲归还池、GC清理对象与物理驻留页归还并非同一时刻。','','可考虑将TCP复制缓冲与UDP最大报文缓冲分开，或避免优化复制路径中无用的提前申请；当前未改生产代码，也未验证减小缓冲对吞吐、CPU、半关闭和计费的影响。此候选不等于已解释P06高负载后的全部RSS现象。');
out.push('','## 证据与限制','', '- 每组循环内PID/Node boot_id、二进制及NIC保持；原始计数、阶段观察时长与最终临时资源清理由独立校验检查。', '- 现有生产诊断仅提供已分配堆（HeapAlloc）等已有字段，HeapAlloc不等于精确存活对象大小；没有HeapIdle/HeapReleased或堆对象归因；不根据smaps单项推断THP、scavenger或内存池为根因。', '- 原13规则及后台控制/诊断活动保留，FD、协程和堆存在基线波动，不用某次计数不等于启动值直接判断泄漏。', '- 主机sockstat、cgroup、整机可用内存/CPU和Windows宿主采样保留在原始文件中，不把主机socket页计数写成单进程专属用量。', '- RSS保护为采样守卫，有超调可能；本测试不搜索OOM极限，不覆盖所有业务混合负载或多日长稳。', '- QUIC热降MTU恢复、历史CPU差异和旧UDP单包缺口继续暂缓。','',...completed.map(p=>`- ${names[p]}：\`${summary.find(x=>x.phase===p).base}\``),'', '[路径与判定条件](M01_MEMORY_RECLAMATION_PATH.md) · [原容量报告](P06_CAPACITY_RESULTS.md)','');
const release=read(path.join(d,'P03-lowat-release-package.json'));
out.splice(4,0,`Node SHA256：\`${release.node_sha256}\`；Master与测试前一致。各组实际运行二进制及工具哈希保存在manifest和独立审计中。`,'');
if(all){
 const total=summary.length/2,qualified=summary.every(x=>x.qualified),guard=summary.some(x=>x.guarded),trends=[];
 for(const phase of completed)for(const role of ['ingress','egress']){const rows=summary.filter(x=>x.phase===phase&&x.role===role);trends.push({phase,role,first:rows[0].paused_tail60_rss_median_mib,last:rows.at(-1).paused_tail60_rss_median_mib})}
 out.splice(4,0,'## 本轮结论','',`四协议共${total}个正式循环，负载条件${qualified?'全部满足':'有未满足项，见表'}，RSS保护${guard?'有触发，部分观测单独保留':'均未触发'}。各组最后一轮相对第一轮的暂停观察尾段RSS中位数${trends.every(x=>x.last<=x.first)?'均未升高':'有升高项，须结合下表与原始时序解释'}。本轮没有据此认定内存泄漏，也不将未触发保护等同于长期无泄漏。`,'',
  '本次使用TLS/HTTP/WS4096、QUIC400连接及64B低频回显；没有重打P06触发保护的更高连接档。此前约1.2GiB驻留现象仍保留，未用本轮结果倒推其原因已解释或已修复。测试中的1GiB采样守卫也不是生产TCP的全局内存准入机制，正式容量仍需连接限额和资源余量。','');
}
const fdFile=path.join(d,'M01-pidfd-probe.json');
if(fs.existsSync(fdFile)){
 const p=read(fdFile);assert(p.passed&&p.cleaned);const x=p.result;
 out.push('','## 诊断pidfd隔离复现','',
  `原VM4短命工具使用相同固定依赖与Go版本，执行${x.calls}次采样：逐次新建进程对象累计新增${x.per_sample_new_process.pidfd-x.before.pidfd}个pidfd；复用单个进程对象仅新增${x.single_process_object.pidfd-x.after_gc.pidfd}个；工具自身GC后pidfd为${x.final.pidfd}（初始${x.before.pidfd}）。`,
  '', '为暴露句柄生命周期，仅该工具关闭自动GC并主动GC；生产Node未关闭或强制GC，也未改GODEBUG。现场匿名句柄类型、GC相关回落、诊断唯一NewProcess调用点与固定依赖的FindProcess未显式Release路径相符，确认开启诊断时重复创建进程对象会产生可由GC回收的pidfd暂存。这不是业务socket持续遗留，也不能用来解释数百MiB的转发缓冲。',
  '', '后续可通过复用自身进程观测对象等方式减少该开销，修复尚未发布。原始与清理证明见`benchmarks/2026-10-27/forwarding-review/M01-pidfd-probe.json`。','');
}
const report=path.join(root,'docs/M01_MEMORY_RECLAMATION_RESULTS.md'),text=out.join('\n');assert(!/NaN|undefined|Infinity/.test(text));fs.writeFileSync(report,text);save('M01-summary',{passed:true,measurements_complete:all,completed_phases:completed,report,rows:summary,raw_memory:rawMemory});console.log(JSON.stringify({passed:true,measurements_complete:all,completed_phases:completed,rows:summary.length,report}));
