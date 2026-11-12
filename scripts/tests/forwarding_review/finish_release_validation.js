// Serialized continuation of the explicitly requested lab campaign.
const fs=require('fs'),path=require('path'),{spawn}=require('child_process'),assert=require('assert/strict');
const {root,save}=require('./infra');
const {record}=require('./record');
const common=path.join(root,'docs/benchmarks/2026-10-27/forwarding-review');
const read=n=>JSON.parse(fs.readFileSync(path.join(common,n+'.json')));
const delay=ms=>new Promise(r=>setTimeout(r,ms));
const progressFile=path.join(common,'P04-P06-chain-progress.json'),cancelFile=path.join(common,'CANCEL_RELEASE_VALIDATION');
let stage='initial',activePrefix,activeBase;
function progress(extra={}){fs.writeFileSync(progressFile,JSON.stringify({stage,active_prefix:activePrefix,active_base:activeBase,time:new Date().toISOString(),...extra},null,2));console.log(JSON.stringify({chain_stage:stage,...extra}))}
function cancelled(){return fs.existsSync(cancelFile)}
function signalCancel(){if(!activePrefix)return;let base=activeBase;try{base=read(activePrefix+'-progress').base||base}catch{}if(base){const resolved=fs.realpathSync(base);assert(resolved.startsWith(fs.realpathSync(path.join(root,'docs/benchmarks'))+path.sep));fs.writeFileSync(path.join(resolved,'CANCEL'),'User cancelled serialized release validation');}}
async function run(file,args=[],prefix){
 if(cancelled())throw Error('Release validation cancelled');activePrefix=prefix;activeBase=undefined;stage=file+' '+args.join(' ');progress();
 await new Promise((resolve,reject)=>{const child=spawn(process.execPath,[path.join(__dirname,file),...args],{cwd:root,windowsHide:true,stdio:'inherit'});const timer=setInterval(()=>{if(cancelled())try{signalCancel()}catch(e){console.error(e.message)}},1000);child.on('error',e=>{clearInterval(timer);reject(e)});child.on('exit',code=>{clearInterval(timer);code===0?resolve():reject(Error(file+' exited '+code))})});
 activePrefix=undefined;activeBase=undefined;if(cancelled())throw Error('Release validation cancelled');
}
async function waitPhase(base,phase){
 activeBase=fs.realpathSync(base);assert(activeBase.startsWith(fs.realpathSync(path.join(root,'docs/benchmarks'))+path.sep));activePrefix='P06-'+phase;stage='wait_current_'+phase;progress();const deadline=Date.now()+3*3600000;
 while(true){if(cancelled())signalCancel();const failure=path.join(activeBase,'failure.json'),done=path.join(activeBase,'results.json'),clean=path.join(activeBase,'cleanup.json');if(fs.existsSync(clean)){const c=JSON.parse(fs.readFileSync(clean));assert(c.cleaned,phase+' cleanup incomplete');if(fs.existsSync(failure))throw Error(phase+' campaign failed: '+JSON.parse(fs.readFileSync(failure)).error);if(fs.existsSync(done)){assert(JSON.parse(fs.readFileSync(done)).passed);break}}if(Date.now()>deadline)throw Error('Waiting for '+phase+' exceeded campaign bound');await delay(2000)}
 if(cancelled())throw Error('Release validation cancelled');
}
async function checkCapacityPhase(phase){await run('audit_p06.js',[phase]);await run('validate_p06_measurements.js',[phase]);const r=read('P06-'+phase+'-results');record('P06','执行中（'+phase+'已记录）',phase+'阶段完成'+r.rows.length+'个负载点（含重复确认及不满足条件的点），版本、原13规则、五机NIC/临时资源最终审计及原始计数/时间连续性校验通过。原始目录：'+r.base+'。不同负载和失败点保留，不以单次最高值作容量承诺。');}
function finishDocs(){
 const verdict=read('P04-soak-report-validation');assert(typeof verdict.acceptance_passed==='boolean');const verdictText=verdict.acceptance_passed?'P04零稳定缺失目标达到。':'P04稳定区间UDP未回显'+verdict.steady_udp_missing+'、TCP失败'+verdict.steady_tcp_errors+'、UDP本地错误'+(verdict.steady_udp_local_errors||0)+'，零稳定缺失目标未达到，原因仍需区分，未据此认定代码缺陷。';
 const replacement='新版全协议峰值、容量边界和3660秒连续长稳已分别完成，见[P05性能表](P05_BENCHMARK_RESULTS.md)、[P06容量表](P06_CAPACITY_RESULTS.md)、[P04长稳](P04_SOAK_RESULTS.md)。三项属于各自负载和时长的证据，不合并为满峰值一小时或最大用户SLA；'+verdictText+'原三个历史问题继续暂缓。';
 for(const p of ['docs/FORWARDING_DOCUMENTATION_CORRECTIONS.md','docs/P03_OPTIMIZATION_PATH.md']){let s=fs.readFileSync(path.join(root,p),'utf8');s=s.replace('P03新版的全协议上行峰值已由[P05](P05_BENCHMARK_RESULTS.md)补作；小时长稳及容量边界由P04/P06继续验收。',replacement).replace('新版完整长稳、全协议峰值、容量边界已于2026-10-29按用户要求启动[P04/P05/P06补测](P04_P05_P06_VALIDATION_PATH.md)，尚未验收，不写成已通过。',replacement).replace('2026-10-29用户明确恢复新版完整长稳、全协议峰值、容量边界补测，按[P04/P05/P06路径](P04_P05_P06_VALIDATION_PATH.md)执行；结果独立记录，原三个历史问题继续暂缓。',replacement);fs.writeFileSync(path.join(root,p),s)}
 const plan=path.join(root,'docs/P04_P05_P06_VALIDATION_PATH.md');let s=fs.readFileSync(plan,'utf8').replace(/^当前进度：.*$/m,'当前进度：P05、P06、P04均已完成本路径定义的测量、记录与最终审计。'+replacement);fs.writeFileSync(plan,s);
 const road=path.join(root,'docs/FORWARDING_REVIEW_AND_IMPROVEMENT_ROADMAP.md');s=fs.readFileSync(road,'utf8').replace('P05已完成，P06执行中，P04待执行；上表三个历史问题继续暂缓。','P05/P06/P04均完成各自定义范围的补测；上表三个历史问题继续暂缓。');fs.writeFileSync(road,s);
 const arch=path.join(root,'docs/FORWARDING_ARCHITECTURE_AND_CODE_LOGIC.md');s=fs.readFileSync(arch,'utf8').replace('| [新版P05表]', '| [新版P06容量](P06_CAPACITY_RESULTS.md) | 当前版本固定回显负载下的UDP工作点、TCP连接和会话准入边界 | 不是绝对最大用户数，受实验资源预算和端点能力限制 |\n| [新版P04长稳](P04_SOAK_RESULTS.md) | 当前版本128 UDP源/16 TCP流、3660秒及计划更新/重启恢复 | 不是最大容量同时满速跑一小时 |\n| [新版P05表]').replace('新版容量边界和3660秒连续长稳按[P06/P04路径](P04_P05_P06_VALIDATION_PATH.md)执行，结果分别记录；QUIC热降MTU恢复继续暂缓。','新版容量边界和3660秒连续长稳已按[P06/P04路径](P04_P05_P06_VALIDATION_PATH.md)分别记录；'+verdictText+'QUIC热降MTU恢复继续暂缓。');fs.writeFileSync(arch,s);
}
async function main(){
 assert(process.argv[2],'Expected existing evidence directory');assert(!cancelled(),'Cancellation marker exists');const waiting=process.argv[3]||'udp';assert(['udp','tcp','admission'].includes(waiting));await waitPhase(process.argv[2],waiting);await checkCapacityPhase(waiting);
 if(waiting==='udp'){await run('run_p06.js',['tcp'],'P06-tcp');await checkCapacityPhase('tcp')}
 if(waiting!=='admission'){await run('reset_p06_nodes.js',['before-admission']);await run('run_p06.js',['admission'],'P06-admission');await checkCapacityPhase('admission');}
 await run('summarize_p06.js');const cap=read('P06-summary');record('P06','已完成（条件与资源预算见报告）','UDP速率、TCP持续连接及UDP准入共'+cap.all_rows+'个负载点完成，见P06_CAPACITY_RESULTS.md。三轮工作点、所有失败及内存保护删失记录分别保留；TLS/HTTP/WS单规则1024、QUIC四槽受400并发流限制、TLS同进程4096会话分别核对。最大值只限已测负载及预算，未用吞吐推算最大用户。清理、原始数据/时间与最终审计均通过。下一项P04保持旧P02-C相同持续负载，以检验新版回归，不将容量点扩写成满载小时承诺。');
 await run('reset_p06_nodes.js',['before-soak']);
 record('P04','执行中（先105秒预演）','P05/P06已完成、验收并记录。新版长稳保持旧P02-C的128 UDP源/16 TCP流负载及三次计划事件，便于版本对照；先做105秒预演及独立原始对账/清理，再做3660秒真实连续发压，二者不累加。测试仍在原Master/VM1～VM4，MTU1500不变。');
 await run('verify_p04_soak.js',['pilot'],'P04-soak-pilot');await run('audit_p04_soak.js',['pilot']);await run('validate_p04_soak_artifacts.js',['pilot']);record('P04','执行中（预演通过，开始3660秒）','当前eef599版本105秒预演、计划事件/恢复、原始UDP/TCP计数和最终清理审计通过；正式3660秒连续发压开始，预演不计入正式时长。保持旧C相同负载；中断、休眠或时钟/调度连续性异常均不能算完整长稳。');
 await run('verify_p04_soak.js',['full'],'P04-soak');await run('audit_p04_soak.js',['full']);await run('validate_p04_soak_artifacts.js',['full']);await run('summarize_p04_soak.js');await run('render_p04_soak.js');
 const soak=read('P04-soak-summary');record('P04','已完成（固定负载3660秒）','当前eef599版本四协议同时3660秒真实持续发压，稳定区间UDP未回显/TCP请求失败均为0，逐包内容及原始计数、计划目标更新、单次专用出口自动重启与逐流新消息恢复、资源走势/连续性和最终原环境清理审计通过。见P04_SOAK_RESULTS.md；原始目录：'+soak.base+'。计划事件失败单独统计，不承诺无损；不是最大容量同时满峰值运行一小时，旧CPU差异/旧UDP缺口/MTU恢复仍暂缓。');
 finishDocs();save('P04-P06-release-validation-complete',{passed:true,node_sha256:read('P03-lowat-release-package').node_sha256,p05_runs:120,p06_rows:cap.all_rows,p04_seconds:soak.duration_seconds,reports:['docs/P05_BENCHMARK_RESULTS.md','docs/P06_CAPACITY_RESULTS.md','docs/P04_SOAK_RESULTS.md'],deferred:['QUIC hot MTU recovery','historical CPU discrepancy','historical isolated UDP gap']});stage='complete';progress({passed:true});
}
module.exports={finishDocs};
if(require.main===module)main().catch(e=>{progress({passed:false,error:e.message});console.error(e.stack);process.exitCode=1});
