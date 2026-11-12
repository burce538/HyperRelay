const fs = require('fs'), path = require('path'), assert = require('assert/strict');
const { root, save } = require('./infra');
const { number, cell } = require('./p01_report_format');
const d = path.join(root, 'docs/benchmarks/2026-10-27/forwarding-review');
const read = n => JSON.parse(fs.readFileSync(path.join(d, n + '.json')));
const result = read('P02-mtu-results'), cleanup = read('P02-mtu-cleanup'), final = read('P02-mtu-final-audit');
assert(result.passed && result.rows.length === 36 && cleanup.cleaned && result.base === cleanup.base);
assert(final.passed && final.base === result.base);
assert(fs.statSync(path.join(d, 'P02-mtu-final-audit.json')).mtimeMs >= fs.statSync(path.join(d, 'P02-mtu-cleanup.json')).mtimeMs);
const names = { tls_simple: 'TLS/TCP', http: 'HTTP（裸TCP+smux）', quic: 'QUIC', ws: 'WS' };
const conditions = { baseline1500: '1500基线', cold1280: '1280冷建连接', warm1280: '已建池1500→1280' };
const sizes = [64, 1000, 1150, 1180, 1200, 1250, 1400, 1472, 2000, 60000];
const deltas = (a, b) => Object.fromEntries(['datagram_sent', 'datagram_received', 'fallback_sent', 'fallback_received', 'fallback_size', 'fallback_other', 'fallback_errors', 'target_write_errors', 'receive_drops'].map(k => { assert(b[k] >= a[k]); return [k, b[k] - a[k]]; }));
const rows = result.rows.map(r => {
 assert(r.measured.count === 53 && r.measured.rows.length === 53 && (r.recovery.success === 53||r.post_reset_recovery?.success===53));
 assert.deepEqual(r.measured.client_cpu, [1]);
 assert.equal(r.before.diagnostics.boot_id, r.after.diagnostics.boot_id);
 assert.equal(r.fixture_before.diagnostics.boot_id, r.fixture_after.diagnostics.boot_id);
 if(r.proto==='quic'){
  assert(r.diagnostic_after_client_cuts);
  assert(r.after.diagnostics.sampled_at_ms>r.diagnostic_after_client_cuts.ingress);
  assert(r.fixture_after.diagnostics.sampled_at_ms>r.diagnostic_after_client_cuts.egress);
  const q=deltas(r.fixture_before.diagnostics.quic,r.fixture_after.diagnostics.quic);
  const success=r.measured.rows.filter(x=>x.kind==='udp'&&x.success).length;
  assert(q.datagram_sent+q.fallback_sent>=success&&q.datagram_sent+q.fallback_sent<=50);
  assert(q.datagram_received+q.fallback_received>=success&&q.datagram_received+q.fallback_received<=50);
 }
 for (const n of [...r.network_before, ...r.network_after]) {
  assert.equal(n.physical.mtu, 1500);
  assert.equal(n.table[0].metrics[0].mtu, r.condition === 'baseline1500' ? 1500 : 1280);
  if(r.proto==='quic'){assert(r.injection==='ipvlan-device');assert(n.virtual_link.length===1&&n.virtual_link[0].ifalias==='nyanpass-review-P02-mtu');assert.equal(n.virtual_link[0].mtu,r.condition==='baseline1500'?1500:1280);assert.equal(n.table[0].dev,'np_p02_mtu');const f=n.ingress_filters.filter(f=>f.options);assert(f.length===2&&f.every(f=>f.options.actions.every(a=>a.kind==='mirred'&&a.to_dev==='np_p02_mtu'&&a.direction==='ingress'&&a.mirred_action==='redirect')));}
  for (const [key, q] of Object.entries(n.queries)) {
   if (key.endsWith('_test')) assert.equal(Number(q[0].table), 29190);
   else assert(![29190, '29190'].includes(q[0].table));
  }
 }
 const p99 = kind => { const v = r.measured.rows.filter(x => x.kind === kind && x.success).map(x => x.rtt_ms).sort((a, b) => a - b); return v.length ? v[Math.floor((v.length - 1) * .99)] : null; };
 return { proto: r.proto, condition: r.condition, rep: r.rep, folder: r.folder,injection:r.injection||'known-route', fixture: r.fixture,
  udp_success: r.measured.rows.filter(x => x.kind === 'udp' && x.success).length,
  tcp_success: r.measured.rows.filter(x => x.kind === 'tcp' && x.success).length,
  unexpected_bodies: r.measured.rows.reduce((s, x) => s + (x.unexpected_bodies || 0), 0),
  udp_p99_ms: p99('udp'), tcp_p99_ms: p99('tcp'),
  sizes: sizes.map(size => ({ size, success: r.measured.rows.filter(x => x.kind === 'udp' && x.size === size && x.success).length, count: 5 })),
  ingress_quic: deltas(r.before.diagnostics.quic, r.after.diagnostics.quic),
  egress_quic: deltas(r.fixture_before.diagnostics.quic, r.fixture_after.diagnostics.quic),
  failures: r.measured.rows.filter(x => !x.success), sockets: r.sockets,reused_from:r.reused_from||null,diagnostic_after_client_cuts:r.diagnostic_after_client_cuts||null,
  automatic_recovery_passed:r.recovery.success===53,initial_recovery_success:r.recovery.success,recovery_reset:r.recovery_reset||null,
  tcp_socket_metrics: r.sockets.map(s => ({role:s.role,
   pmtu:[...new Set([...s.stdout.matchAll(/\bpmtu:(\d+)/g)].map(m=>Number(m[1])))],
   mss:[...new Set([...s.stdout.matchAll(/\bmss:(\d+)/g)].map(m=>Number(m[1])))]})) };
});
const groups = [];
for (const proto of Object.keys(names)) for (const condition of Object.keys(conditions)) { const rr = rows.filter(r => r.proto === proto && r.condition === condition); assert(rr.length === 3); assert.deepEqual(rr.map(x => x.rep).sort(), [1, 2, 3]); groups.push({ proto, condition, rows: rr }); }
const businessPassed=rows.every(r=>r.udp_success===50&&r.tcp_success===3&&r.automatic_recovery_passed&&!r.unexpected_bodies);
const lines = ['# P02-B.2 MTU与多包长内容验证', '',
 `状态：36轮测量及环境清理完成；业务及首轮自动恢复${businessPassed?'全部通过':'未全部通过，具体失败保留如下'}。用户已明确暂缓QUIC热降MTU适应/恢复问题，未验收部分保留，不阻塞后续流程。本报告验证本机已知的IPv4路由/发送设备MTU，尚未验证PMTU黑洞、IPv6或路径迁移；固定MTU的[P02-C长稳](P02_SOAK_RESULTS.md)已独立完成，不能替代本项失败的验收。`, '',
 '## 条件与边界', '',
 '- 使用原Master、VM1～VM4、VMXNET3和P02-A五秒版本，转发二进制未修改。原VM2上用同一Node二进制启动限时专用29190端口；每轮只重启该临时Node以区分物理连接的冷/热条件，原常驻Node保留。',
 '- 两端仅对本机发出（iif lo）、对端IPv4、TCP/UDP和专用29190端口设置policy rule，查独立29190表；原main路由、物理网卡MTU1500和root qdisc不变。TLS/HTTP/WS使用已知route MTU并以实际TCP ss pmtu核对；QUIC使用原VM内无额外IP的自有IPvlan L2接口，使真实发送设备MTU为1500或1280，沿原ens32/MAC发出。两种注入方式已明确区分，本表不能用作同路径性能排名。',
 '- 原先仅修改route MTU对quic-go的IP_PMTUDISC_PROBE不充分：实际预检在route MTU1280下，普通DO模式的1400B发送返回EMSGSIZE，但PROBE模式仍成功。专用IPvlan设备预检要求两端绑定/未绑定IP、DO/PROBE两模式均正确拒绝测试端口1400B，未匹配29191可发；64/1200B双向完整回显成功。仅将匹配专用对端/端口的接收流flower→mirred ingress导入该设备，使QUIC回包IP_PKTINFO也保留专用接口索引；recvmsg/sendmsg同款预检确认了索引。逐轮两端专用设备TX计数均实际递增。12秒真实自动回滚移除设备/路由/rule/filter/自有clsact，正式条件有180秒独立回滚；原物理root保留。路由查询同时覆盖显式/未指定本机源IP。',
 '- 四承载各三条件、每条件三次：1500下建池；1280生效后建池；1500下建池后降至1280。热切换后等待约2.3秒再探测，没有连续探针覆盖切换瞬间，不将本表解释成切换零中断。固定顺序、低速发送、客户端CPU1，未测吞吐/PPS容量。',
 '- 每轮同一UDP源依次发送64/1000/1150/1180/1200/1250/1400/1472/2000/60000B，每尺寸5个唯一完整内容，再做3次64KiB TCP新连接回显。UDP等待2秒；TCP连接/每次读取期限3秒，不是整个64KiB回显的总截止时间。完整内容逐包匹配，未收到及错误保留，旧回复不能冒充新回复。',
 '- 清除到1500后用新进程/随机内容再做53个探针；首次结果完整保留，非53/53即判该轮自动恢复未通过。随后仅为安全继续收齐重复实验而暂停规则并重建自有Node，另做53个新探针；主动重建后成功不计作自动恢复通过。大UDP在VM4→VM1、VM2→VM3的1500端点链路可能经历IPv4分片，内容正确不能证明没有IP分片。',
 '- 本机已知route MTU可直接影响分段/发送错误；这与中间路由器静默丢弃过大包且不返回ICMP不同。不能把“已知1280连通”写成“PMTU黑洞已恢复”，也不能由成功内容断言实际外层线速包尺寸。实际ss和路由快照保留在原始结果。', '',
 '## 连通及完整内容结果', '',
 '| 承载 | 条件 | MTU注入方式 | UDP成功/发送（三轮合计） | TCP成功/请求（三轮合计） | UDP收到者p99 ms，中位[范围] | TCP成功者p99 ms，中位[范围] | 非当前内容回复数 |',
 '| --- | --- | --- | ---: | ---: | ---: | ---: | ---: |'];
for (const g of groups) { const sum = k => g.rows.reduce((s, r) => s + r[k], 0); lines.push(`| ${names[g.proto]} | ${conditions[g.condition]} | ${[...new Set(g.rows.map(r=>r.injection==='ipvlan-device'?'专用IPvlan设备':'已知route MTU'))].join(', ')} | ${sum('udp_success')}/150 | ${sum('tcp_success')}/9 | ${cell(g.rows.map(r => r.udp_p99_ms).filter(Number.isFinite))} | ${cell(g.rows.map(r => r.tcp_p99_ms).filter(Number.isFinite))} | ${sum('unexpected_bodies')} |`); }
lines.push('', '每轮UDP p99混合该轮10种尺寸的成功样本；TCP每轮仅3个成功候选样本，排序向下取位。分位数只描述本轮低速探针，须与成功率一起读；低样本不代表生产尾延迟SLA。', '', '## 每个尺寸的完整内容成功数', '',
 '| 承载/条件 | 64B | 1000B | 1150B | 1180B | 1200B | 1250B | 1400B | 1472B | 2000B | 60000B |',
 '| --- | ---: | ---: | ---: | ---: | ---: | ---: | ---: | ---: | ---: | ---: |');
for (const g of groups) lines.push(`| ${names[g.proto]} / ${conditions[g.condition]} | ${sizes.map(size => g.rows.reduce((s, r) => s + r.sizes.find(x => x.size === size).success, 0) + '/15').join(' | ')} |`);
lines.push('', '## 外层TCP实际PMTU', '',
 '| 承载 | 条件 | 两端ss观测pmtu | 两端ss观测mss |', '| --- | --- | --- | --- |');
for(const g of groups.filter(g=>g.proto!=='quic')) {const values=k=>[...new Set(g.rows.flatMap(r=>r.tcp_socket_metrics.flatMap(s=>s[k])))].sort((a,b)=>a-b).join(', ')||'—';lines.push(`| ${names[g.proto]} | ${conditions[g.condition]} | ${values('pmtu')} | ${values('mss')} |`)}
lines.push('', 'ss为发送端内核连接状态，不是线上抓包。QUIC使用UDP，不从空TCP列表推断其实际包长；UDP路径以路由查询和原生/回退计数说明适用范围。', '', '## 故障清除后的首轮自动恢复', '',
 '| 承载 | 条件 | 首轮完整53/53轮次 | 首轮成功探针/总数 | 主动重建专用进程轮次 |', '| --- | --- | ---: | ---: | ---: |');
for(const g of groups)lines.push(`| ${names[g.proto]} | ${conditions[g.condition]} | ${g.rows.filter(r=>r.automatic_recovery_passed).length}/3 | ${g.rows.reduce((s,r)=>s+r.initial_recovery_success,0)}/159 | ${g.rows.filter(r=>r.recovery_reset).length}/3 |`);
lines.push('', '首轮每轮53个探针包含50个UDP和3个TCP，错误/超时详见recovery.json。主动重建只恢复测试前提，不改变本轮验收失败。', '', '## QUIC实际发送路径计数', '',
 '| 条件 | 入口原生发送 | 入口Stream回退发送 | 入口尺寸回退 | 出口原生发送 | 出口Stream回退发送 | 出口尺寸回退 | 回退错误（两端合计） |',
 '| --- | ---: | ---: | ---: | ---: | ---: | ---: | ---: |');
for (const g of groups.filter(x => x.proto === 'quic')) { const vals = (role, key) => cell(g.rows.map(r => r[role + '_quic'][key]), 0); lines.push(`| ${conditions[g.condition]} | ${vals('ingress', 'datagram_sent')} | ${vals('ingress', 'fallback_sent')} | ${vals('ingress', 'fallback_size')} | ${vals('egress', 'datagram_sent')} | ${vals('egress', 'fallback_sent')} | ${vals('egress', 'fallback_size')} | ${cell(g.rows.map(r => r.ingress_quic.fallback_errors + r.egress_quic.fallback_errors), 0)} |`); }
lines.push('', '计数为同一进程本轮前后快照差值，分位表为各次中位[最低～最高]；入口诊断是进程级，可能包含原规则活动，因此不能逐包认定某个尺寸一定使用某个路径。临时出口独立进程，原生+回退计数必须不少于客户端成功UDP数、不多于实际发送50个；全部50个收到时收发均必须精确50，实际丢失时不强行补成50。客户端完成后从各Node所在VM读取本机时钟，再等该Node的后续sampled_at超过该本机时间，不用跨主机时钟或仅比before新的快照证明计数完整。发送成功指交付QUIC/Stream层，不等于对端收到。', '', '## 证据与下一步', '',
 `- 原始批次：${result.base}。逐轮包含before/result、客户端与恢复输出、两端路由和ss、诊断及NIC检查；汇总见P02-mtu-summary.json。`,
 '- 初次批次因复用启动wrapper只允许weak-目录前缀而未启动临时Node，0轮正式数据；随后批次在15轮后因HTTP热条件的严格池就绪超时停止。另做独立UDP DF预检，确认原from本机IP选择器在未绑定源IP时可漏匹配；因此旧15轮不续用，不纳入本表。改为iif lo、补bound/unbound实际发送与自动回滚预检，再从完整36轮执行。就绪改用四个并发完整TCP回显覆盖槽位，守卫不放宽，readiness-latest保留原始快照；不把未定位的就绪等待超时写成已确诊转发问题。所有失败、清理和工具修正证据保留。',
 `- 第一批修正隔离后的36轮业务结果中，部分QUIC出口计数快照仍处于报文中途，且仅route MTU未约束PROBE模式，因此不能纳入实际MTU路径结论。正式结果续用其中${rows.filter(r=>r.reused_from).length}次TLS/HTTP/WS完整组：版本/NIC/实际iif lo规则/MTU/4槽就绪/实际TCP pmtu/完整回显及恢复/清理逐次核对。中间QUIC route复核在确认PROBE绕过后主动中止并清理。仅出站IPvlan的中间批次又因QUIC回包IP_PKTINFO保留ens32而实际只约束上行，其失败及清理也保留，不作为双向表格数据。正式QUIC补齐精确接收重定向并通过同款CMSG索引预检后，三条件各三次全部重新测量，后置快照用同VM时钟及成功/发送数量边界核对，不覆盖原始批次、不挑最好分位。首次设备pilot父接口JSON字段断言失败已修正并只清理自有设备，失败、修复和后续完整自动回滚证据保留。`,
 '- 最终数据库/常驻服务/运行哈希/五机NIC/VM4/路由审计通过，原13规则保留，自有身份、规则、临时Node/echo/客户端、policy rule/table/IPvlan及timer清理，私密token文件删除。',
 '- [QUIC热降MTU恢复修复路径](P02_QUIC_MTU_RECOVERY_PATH.md)按用户要求暂缓；固定MTU的[P02-C](P02_SOAK_RESULTS.md)已独立完成，现进入P03。恢复本项时仍需按路径定位并闭环失败；PMTU黑洞须另有精确隔离、可证实的大包静默丢弃/ICMP条件，不能根据现有结果补为通过。本次36个短轮次未累加到C的连续时长。',
 '- 路由策略依据[ip-rule端口选择器](https://man7.org/linux/man-pages/man8/ip-rule.8.html)与[ip-route mtu](https://man7.org/linux/man-pages/man8/ip-route.8.html)；PROBE行为见[ip套接字选项](https://man7.org/linux/man-pages/man7/ip.7.html)，设备语义见[Linux IPvlan文档](https://www.kernel.org/doc/Documentation/networking/ipvlan.txt)；QUIC承载最小1200字节UDP数据报要求及路径探测边界见[RFC9000第14节](https://www.rfc-editor.org/rfc/rfc9000.html#section-14)。', '');
save('P02-mtu-summary', { passed: true,scope:'MTU measurement complete; business and automatic-recovery verdict separate', base: result.base, rows, all_business_success:businessPassed });
fs.writeFileSync(path.join(root, 'docs/P02_MTU_RESULTS.md'), lines.join('\n'));
console.log(JSON.stringify({passed:true,rows:rows.length,udp_success:rows.reduce((s,r)=>s+r.udp_success,0),tcp_success:rows.reduce((s,r)=>s+r.tcp_success,0)}));
