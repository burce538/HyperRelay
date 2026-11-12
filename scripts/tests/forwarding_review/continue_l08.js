const fs=require('fs'),path=require('path'),{spawn}=require('child_process'),assert=require('assert/strict');const {root,save}=require('./infra'),{audit}=require('./audit_review'),{record}=require('./record');
const common=path.join(root,'docs/benchmarks/2026-10-27/forwarding-review'),read=n=>JSON.parse(fs.readFileSync(path.join(common,n+'.json')));let stage='wait_capture';
async function run(file,args=[]){stage=file+' '+args.join(' ');save('L08-chain-progress',{stage,time:new Date().toISOString()});console.log(JSON.stringify({stage}));await new Promise((resolve,reject)=>{const p=spawn(process.execPath,[path.join(__dirname,file),...args],{cwd:root,windowsHide:true,stdio:'inherit'});p.on('error',reject);p.on('exit',c=>c===0?resolve():reject(Error(stage+' failed '+c)))})}
async function main(){
 const end=Date.now()+900000;for(;;){let c,r;try{c=read('L08-capture-cleanup');r=read('L08-capture-results')}catch{}if(c&&r&&c.base===r.base){assert(c.cleaned&&r.passed,'Capture failed; retain evidence and stop');break}assert(Date.now()<end,'Capture wait exceeded owned bound');await new Promise(r=>setTimeout(r,2000))}
 await run('validate_l08_faults.js',['capture']);await run('inspect_l08_traces.js');await run('collect_l08_traces.js');save('L08-capture-baseline-audit',await audit('L08'));record('L08','进行中（根因栈及诊断批次已验收）','同前史三轮24事件诊断批次完成，逐包业务/计费/回收及原M03恢复审计通过。栈证据确认满队列发送不响应逻辑关闭，原始私有栈已校验下载；旧版两反例失败，新候选取消/写期限/共享隔离回归通过。继续M03正常QUIC基线，不将诊断版吞吐当作正式版本成绩。');
 await run('run_l08_perf.js',['before']);save('L08-perf-before-audit',await audit('L08'));
 await run('release_l08.js');
 await run('verify_udp_payload.js',['after','L08']);await run('verify_udp_payload.js',['after','L08','halfclose']);await run('verify_b01.js',['after','L08']);save('L08-functional-complete',{passed:true,audit:await audit('L08')});
 record('L08','进行中（功能通过，正式组合验证）','候选420 UDP内容、12 TCP半关闭及8个已知字节双向计费场景通过，开始1800秒/三轮24事件；每次当前候选出口异常重启后，全部流新回复需在命令完成后5秒内，原P07的45秒门限不作为L08修复验收门限。');
 await run('verify_l08_faults.js',['full']);await run('validate_l08_faults.js',['full']);
 await run('run_l08_perf.js',['after']);save('L08-final-runtime-audit',await audit('L08'));await run('finalize_l08.js');
 stage='complete';save('L08-chain-progress',{stage,passed:true,time:new Date().toISOString()});
}
main().catch(e=>{save('L08-chain-failure',{stage,error:e.message,time:new Date().toISOString()});record('L08','待验收（当前阶段未通过）',stage+' 未通过，后续已停止；保留原始数据并核查：'+e.message);console.error(e.stack);process.exitCode=1});
