const fs=require('fs'),path=require('path'),zlib=require('zlib'),assert=require('assert/strict');
const {root,save}=require('./infra');
const {read:hostSummary}=require('./analyze_p01_hosts');
const dir=path.join(root,'docs/benchmarks/2026-10-27/forwarding-review');
const read=n=>JSON.parse(fs.readFileSync(path.join(dir,n+'.json')));
const old=read('P02-resource-results'),current=read('P02-resource-age-after-results'),cleanup=read('P02-resource-age-after-cleanup');
assert(old.passed&&current.passed&&current.waiting_deadline_accepted&&cleanup.cleaned&&cleanup.base===current.base);
assert.equal(current.runs.length,5);
for(const n of ['P02-age-final-audit','P02-age-final-nic-health','P02-age-final-client-audit']){assert(read(n).passed);assert(fs.statSync(path.join(dir,n+'.json')).mtimeMs>=fs.statSync(path.join(dir,'P02-resource-age-after-cleanup.json')).mtimeMs)}
const unit=read('P02-age-final-go-tests'),repeat=read('P02-age-repeated-go-tests');
assert(unit.results.length===5&&unit.results.every(r=>r.code===0));assert(repeat.results.every(r=>r.code===0));
for(const kind of ['payload','halfclose']){const run=read('P02-after-'+kind),clean=read('P02-after-'+kind+'-cleanup');assert(run.code===0&&JSON.parse(run.stdout).passed&&clean.cleaned)}
assert(read('P02-after-billing').passed&&read('P02-after-cleanup').removed);
const owner=JSON.parse(fs.readFileSync(path.join(current.base,'ownership.json'))).rule_id;
const rows=current.runs.map(r=>{
 const s=r.after.diagnostics.rules.find(x=>x.rule_id===owner)?.udp;assert(s);
 assert.equal(s.packet_max_wait_ms,5000);assert(s.forward_wait_max_ns<=5e9&&s.return_wait_max_ns<=5e9);
 assert.equal(s.queued_buffer_bytes,0);assert.equal(s.read_errors+s.write_errors+s.dial_errors,0);
 assert.equal(s.received_packets,s.forwarded_packets+s.resource_drops+s.queue_drops+s.expired_drops);
 assert.equal(s.forwarded_packets,s.return_packets+s.return_expired_drops);
 const control=JSON.parse(zlib.gunzipSync(fs.readFileSync(path.join(r.folder,'control.json.gz'))));
 assert(control.every(c=>c.diagnostics.boot_id===r.before.diagnostics.boot_id&&c.diagnostics.rules.find(x=>x.rule_id===owner)?.instance===r.before.diagnostics.rules.find(x=>x.rule_id===owner).instance));
 const reclaimed=JSON.parse(fs.readFileSync(path.join(current.base,'reclaimed-'+r.rep+'.json'))).diagnostics;assert(reclaimed.udp_buffer_bytes===0&&reclaimed.udp_sessions===0);
 if(r.mode==='sessions')assert(s.expired_drops+s.return_expired_drops===0&&r.measured.received===1024&&s.resource_drops===76);
 else assert(s.expired_drops+s.return_expired_drops>0);
 return {...r,stats:s,ingress:hostSummary(r.folder,'ingress')};
});
const benchmark=name=>{const r=read(name);assert(r.code===0);return Object.fromEntries(['off','on'].map(mode=>[mode,r.stdout.split('\n').filter(l=>l.startsWith('BenchmarkDiagnosticsUDPQueue/'+mode+'-')).map(line=>{const m=line.match(/\s([\d.]+) ns\/op\s.*\s(\d+) B\/op\s+(\d+) allocs\/op/);assert(m);return {ns_per_op:Number(m[1]),bytes_per_op:Number(m[2]),allocs_per_op:Number(m[3])}})]))};
const benchmarks={before:benchmark('P02-age-before-queue-benchmark'),after:benchmark('P02-age-after-queue-benchmark')};
for(const phase of Object.values(benchmarks))for(const samples of Object.values(phase))assert(samples.length===5&&samples.every(s=>s.allocs_per_op===0));
const baseline=old.runs.find(r=>r.mode==='sustained'),sustained=rows.find(r=>r.mode==='sustained'),release=read('P02-age-release-package');
const f=(v,d=2)=>Number.isFinite(v)?v.toFixed(d):'—';
const lines=['# P02-A：UDP五秒等待策略与验收','','状态：已完成本子项的修改、打包发布、原环境验证和记录。P02-B弱网与P02-C连续长稳仍待执行；没有将本次短测算作小时级长稳。',
 '', '## 策略的准确含义','', '- 用户于2026-10-28选择默认最多等待5秒、过期丢弃，优先时效性。上行从本节点处理入口数据报开始计时，建连时排队、应用队列、共享用户及规则的令牌等待使用同一截止时刻；不能出队后重新获得完整5秒。',
 '- 回程从本节点读取到完整目标数据报起独立计时。年龄使用Go单调时钟；无须跨主机时钟同步。已经过期，或限速器预计不能在剩余期限内提供令牌时，允许立即丢弃。',
 '- 过期上行归还自有buffer，回程跳过当前报文继续读；不销毁健康会话、不标记目标故障、不触发故障切换、不为未完整成功写出的业务字节计费。正常关闭/取消仍与过期区分。',
 '- 在开始新Write前检查年龄，已开始的Write、协议缓存/重传、网络及后续节点不在此期限内。堵在拨号或先前Write后的过期buffer在出队处理时释放；这是发送资格期限，不是物理内存必须在第5秒释放的硬实时保证。不会在已开始写入的UDP长度帧中途丢弃余部。',
 '- 两方向、各节点分别计时；不能承诺端到端RTT≤5秒。未修改包数/内存/会话预算或TCP处理语义。',
 '', '## 复测条件与结果','', '沿用旧版同一TLS路径、1200B、客户端CPU1，三轮1秒突发、四源30秒持续限速、1100源准入；限速条件为双向共享1000B/s、初始令牌桶64KiB，属于刻意过载，不是正常业务延迟或峰值吞吐测试。旧版与新版原始结果分开保留。',
 '', '| 条件 | 实发/回显 | 上行过期 | 回程过期 | 上行开始写前最大等待 ms | 回程开始写前最大等待 ms | 已收到回显RTT p99 ms |',
 '| --- | ---: | ---: | ---: | ---: | ---: | ---: |'];
for(const r of rows)lines.push(`| ${r.mode}/${r.rep} | ${r.measured.sent}/${r.measured.received} | ${r.stats.expired_drops} | ${r.stats.return_expired_drops} | ${f(r.stats.forward_wait_max_ns/1e6,4)} | ${f(r.stats.return_wait_max_ns/1e6,4)} | ${f(r.measured.rtt_ms.p99)} |`);
lines.push('', `持续条件旧版已收到回显RTT p99=${f(baseline.measured.rtt_ms.p99)}ms，新版=${f(sustained.measured.rtt_ms.p99)}ms；回显包数${baseline.measured.received}→${sustained.measured.received}。这是时效优先、有意放弃旧包的策略代价，不是吞吐提升，且分位数仅覆盖收到的样本（${baseline.measured.received}/${sustained.measured.received}份），不代表全部报文时延。`,
 '', '新版持续条件计数精确对账：',
 `- 入口${sustained.stats.received_packets}包 = 成功目标Write ${sustained.stats.forwarded_packets} + queue_drops ${sustained.stats.queue_drops} + resource_drops ${sustained.stats.resource_drops} + expired_drops ${sustained.stats.expired_drops}。`,
 `- 目标Write ${sustained.stats.forwarded_packets}包 = 成功回写客户端 ${sustained.stats.return_packets} + return_expired_drops ${sustained.stats.return_expired_drops}。成功Write仍不代表客户端确认。`,
 '- 五组无拨号/读/写错误、内容错误或重复；同一组内进程与规则实例不变。每组暂停后会话和逻辑buffer归零；1100源测试仍接纳1024个、拒绝76个，正常准入条件没有过期丢弃。',
 '', '## 回归与成本','', '- 旧版本两个真实Linux黑盒反例均失败：耗尽令牌后5.5秒仍持有buffer；建连5.1秒后发送旧包。修改后转发器33、限速器1、Agent16、隧道44、Master服务22项全部通过，共116项；四个时效测试再各重复3次通过。',
 '- 测试覆盖默认5秒、建连排队后丢旧包/继续新包、共享父子限速期限、回程超时、取消与过期区分、过期不扣费和健康目标不受影响。旧取消用例原先依赖100秒等待，现在改用可在5秒内完成的100ms等待来验证取消；没有削弱原取消断言。',
 '- 发布后四协议UDP共420包、TCP半关闭12项和8个已知字节计费场景全部通过，包含链式转发及失败写入不扣费。过期包不计费由新增单元反例验证，未把本次整个过载实验冒充逐包数据库对账。',
 '- 队列微基准各5次：前/后均0 allocs/op。该微基准只包含入队/归还，不覆盖限速路径新增的期限context或真实网络。新增单调时间读取有CPU成本，未据此声称新版本全部吞吐与P01相同；P01仍是旧哈希的历史基线。',
 '', '| 诊断开关 | 修改前 ns/op范围 | 修改后 ns/op范围 |',
 '| --- | ---: | ---: |');
for(const mode of ['off','on']){const a=benchmarks.before[mode].map(r=>r.ns_per_op),b=benchmarks.after[mode].map(r=>r.ns_per_op);lines.push(`| ${mode} | ${f(Math.min(...a),1)}～${f(Math.max(...a),1)} | ${f(Math.min(...b),1)}～${f(Math.max(...b),1)} |`)}
lines.push('', '上述微基准串行前后各一批、未随机化交叉；后批期间Windows宿主有构建活动，不能把全部时间差定量归给该代码。没有将ns/op换算为生产PPS，也没有运行等价的完整新P01矩阵。本轮未运行race，现有Linux测试机仍使用交叉编译测试二进制。',
 '', '## 发布、回滚与证据','', `- Master SHA256：${release.master_sha256}`,`- VM1/VM2及原VM3备用Node SHA256：${release.node_sha256}`,`- 离线包SHA256：${release.archive_sha256}；已从归档解包核对内含Node与发布二进制相同。`,
 '- Master同步发布是为了保留新增诊断字段；旧版反序列化结构会忽略这些字段。默认池4/auto/预热、S02可信内网和O01诊断设置保留。',
 '- 旧二进制及Master一致性DB快照保存在各原机/opt/nyanpass/review-backups/P02；正常回滚只替换二进制并重启，不回滚业务数据库。旧离线包另存release/dist/review-backups/P02-*/。',
 `- 新版原始批次：${current.base}`,
 '- forwarding-review目录保留P02-age-before-go-tests、age-final-go-tests、age-repeated-go-tests、两批微基准、release-package、各组件deployment、resource-age-after-results/cleanup、payload/halfclose/billing结果及最终审计。',
 '- 最终P02-age-final-audit、final-nic-health、final-client-audit在全部测试清理后通过：原13规则、授权/配置/计量收敛，五机NIC健康，VM4无残余发压或测试单元。',
 '- [旧版资源检查点](P02_RESOURCE_RESULTS.md) · [验证路径](P02_VALIDATION_PROTOCOL.md) · [观测字段口径](FORWARDING_OBSERVABILITY.md) · [执行记录](FORWARDING_REVIEW_EXECUTION_LOG.md)','');
save('P02-packet-age-summary',{passed:true,scope:'P02-A only',old_base:old.base,base:current.base,release,runs:rows.map(r=>({mode:r.mode,rep:r.rep,folder:r.folder,stats:r.stats,measured:r.measured,ingress:r.ingress})),benchmarks});
fs.writeFileSync(path.join(root,'docs/P02_PACKET_AGE_RESULTS.md'),lines.join('\n'));
console.log(JSON.stringify({passed:true,runs:rows.length,report:'docs/P02_PACKET_AGE_RESULTS.md'}));
