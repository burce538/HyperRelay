// Finalize measured results without converting a missed business target into a pass.
const fs=require('fs'),path=require('path'),assert=require('assert/strict');
const {root,save}=require('./infra');
const {record}=require('./record');
const {finishDocs}=require('./finish_release_validation');
const dir=path.join(root,'docs/benchmarks/2026-10-27/forwarding-review');
const read=n=>JSON.parse(fs.readFileSync(path.join(dir,n+'.json')));
const peak=read('P05-report-validation'),cap=read('P06-summary'),soak=read('P04-soak-summary'),v=read('P04-soak-report-validation');
const a=read('P04-soak-final-audit'),c=read('P04-soak-cleanup'),counts=read('P04-soak-artifact-validation');
assert(peak.passed&&cap.passed&&soak.passed&&v.passed&&v.measurement_complete&&a.passed&&c.cleaned&&counts.passed);
assert([v,a,c,counts].every(x=>x.base===soak.base));assert(soak.duration_seconds>=3600&&typeof v.acceptance_passed==='boolean');
const udpSent=Object.values(soak.phases).reduce((n,p)=>n+p.steady.udp_sent,0),tcpAttempts=Object.values(soak.phases).reduce((n,p)=>n+p.steady.tcp_attempts,0);
const note=`新版四协议连续${soak.duration_seconds}秒测量、内容/逐包计数、目标更新、计划出口重启与逐流新消息恢复、资源/时间连续性及最终原环境清理均完成核对。稳定区间UDP未回显${v.steady_udp_missing}/${udpSent}、TCP失败${v.steady_tcp_errors}/${tcpAttempts}、UDP本地错误${v.steady_udp_local_errors||0}；零稳定缺失目标${v.acceptance_passed?'达到':'未达到，保留未定位现象，不将其自动归入故障窗口或据此认定代码缺陷'}。见P04_SOAK_RESULTS.md，两端计数差及各事件窗口分别列出。此固定负载小时测试不覆盖最大容量同时满速运行或P06的高并发RSS回收现象，原MTU/CPU/旧单包缺口三项继续暂缓。`;
record('P04',v.acceptance_passed?'已完成（固定负载3660秒）':'测量完成（零稳定缺失目标未达）',note);
if(!fs.readFileSync(path.join(root,'docs/FORWARDING_ARCHITECTURE_AND_CODE_LOGIC.md'),'utf8').includes('| [新版P04长稳]'))finishDocs();
const proof={passed:v.acceptance_passed,measurements_complete:true,artifact_checks_passed:true,node_sha256:read('P03-lowat-release-package').node_sha256,p05_runs:120,p06_rows:cap.all_rows,p04_seconds:soak.duration_seconds,p04_zero_stable_failures_target_met:v.acceptance_passed,stable_udp_missing:v.steady_udp_missing,stable_udp_sent:udpSent,stable_tcp_errors:v.steady_tcp_errors,stable_udp_local_errors:v.steady_udp_local_errors||0,stable_tcp_attempts:tcpAttempts,reports:['docs/P05_BENCHMARK_RESULTS.md','docs/P06_CAPACITY_RESULTS.md','docs/P04_SOAK_RESULTS.md'],deferred:['QUIC hot MTU recovery','historical CPU discrepancy','historical isolated UDP gap'],scope:'Measurements and evidence complete; passed reflects the original zero-stable-failures target, not artifact validity.'};
save('P04-P06-release-validation-complete',proof);save('P04-P06-chain-progress',{stage:'complete',time:new Date().toISOString(),measurements_complete:true,acceptance_passed:v.acceptance_passed,stable_udp_missing:v.steady_udp_missing,stable_tcp_errors:v.steady_tcp_errors});
console.log(JSON.stringify(proof));
