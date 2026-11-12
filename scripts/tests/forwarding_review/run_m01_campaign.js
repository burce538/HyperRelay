const fs=require('fs'),path=require('path'),assert=require('assert/strict'),{spawn}=require('child_process');
const {root,save}=require('./infra'),{record}=require('./record');
const d=path.join(root,'docs/benchmarks/2026-10-27/forwarding-review'),read=n=>JSON.parse(fs.readFileSync(path.join(d,n+'.json')));
let currentPhase,stage;const cancelled=()=>fs.existsSync(path.join(d,'M01-CANCEL'));
function progress(extra={}){save('M01-chain-progress',{stage,current_phase:currentPhase,time:new Date().toISOString(),...extra});console.log(JSON.stringify({stage,current_phase:currentPhase,...extra}))}
async function run(file,args=[]){assert(!cancelled(),'M01 cancelled');stage=file+' '+args.join(' ');progress();await new Promise((resolve,reject)=>{const p=spawn(process.execPath,[path.join(__dirname,file),...args],{cwd:root,windowsHide:true,stdio:'inherit'}),timer=setInterval(()=>{if(cancelled()&&currentPhase)try{const x=read('M01-'+currentPhase+'-progress'),base=fs.realpathSync(x.base);assert(base.startsWith(fs.realpathSync(path.join(root,'docs/benchmarks'))+path.sep));fs.writeFileSync(path.join(base,'CANCEL'),'Cancelled M01 campaign')}catch(e){console.error(e.message)}},1000);p.on('error',e=>{clearInterval(timer);reject(e)});p.on('exit',code=>{clearInterval(timer);code===0?resolve():reject(Error(file+' exited '+code))})});assert(!cancelled(),'M01 cancelled')}
async function main(){
 assert(read('M01-pilot-validation').passed);record('M01','执行中（预演通过）','原环境TLS 64连接两循环预演通过：内容/连接保持、1秒内存采样、自然空闲与暂停后观察时长、同一PID/Node boot及最终清理独立审计通过。正式按M01_MEMORY_RECLAMATION_PATH.md逐协议三循环。仅测试工具与文档变化，生产代码及全局运行时/内核参数不改。');
 const completed=[];
 for(const phase of ['tls_simple','http','quic','ws']){
  currentPhase=undefined;await run('capture_p06_memory.js',['m01-before-'+phase.replace('_','-')]);await run('reset_p06_nodes.js',['m01-'+phase.replace('_','-')+'-baseline']);
  currentPhase=phase;await run('run_m01.js',[phase]);await run('validate_m01.js',[phase]);await run('summarize_m01.js');
  const r=read('M01-'+phase+'-results'),s=read('M01-summary').rows.filter(x=>x.phase===phase);completed.push({phase,base:r.base,cycles:r.rows.length,guarded:r.guarded,all_workloads_qualified:r.all_workloads_qualified});
  record('M01','执行中（'+phase+'已记录）',phase+'：同进程完成'+r.rows.length+'/'+r.config.cycles+'循环，业务条件'+(r.all_workloads_qualified?'全部满足':'有未满足或保护停止')+'，RSS保护'+(r.guarded?'触发':'未触发')+'。入口/出口暂停观察末段RSS中位（MiB）：'+['ingress','egress'].map(role=>role+' '+s.filter(x=>x.role===role).map(x=>x.paused_tail60_rss_median_mib.toFixed(2)).join('→')).join('；')+'。内容/计数、阶段时长、同进程与NIC、原13规则和临时资源清理独立检查通过。原始目录：'+r.base+'。按条件保留观察，不将RSS高直接认定泄漏；下一组从独立同版本新进程基线开始。');
 }
 const s=read('M01-summary');assert(s.measurements_complete);record('M01','测量完成（分析范围见报告）','四协议高并发内存循环及最终清理完成，见M01_MEMORY_RECLAMATION_RESULTS.md；每组均独立基线、组内不重启，各轮峰值/自然空闲/暂停回收、FD/活跃堆/协程/匿名大页分别保留。保护停止与完整三轮分列；不根据RSS或小堆单独判定泄漏，不外推长期无泄漏，后续修复须依据归因证据。原MTU恢复、历史CPU差异、旧UDP单包缺口继续暂缓。');
 save('M01-campaign-complete',{passed:true,measurements_complete:true,phases:completed,report:s.report,scope:'Observation validity and cleanup; not universal memory stability acceptance.'});stage='complete';currentPhase=undefined;progress({measurements_complete:true});
}
main().catch(e=>{stage='stopped';progress({passed:false,error:e.message});console.error(e.stack);process.exitCode=1});
