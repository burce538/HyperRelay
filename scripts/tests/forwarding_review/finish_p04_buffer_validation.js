const fs=require('fs'),path=require('path'),{spawn}=require('child_process'),assert=require('assert/strict');
const {root,save}=require('./infra');
const {record}=require('./record');
const dir=path.join(root,'docs/benchmarks/2026-10-27/forwarding-review'),read=n=>JSON.parse(fs.readFileSync(path.join(dir,n+'.json')));
const delay=ms=>new Promise(r=>setTimeout(r,ms));let prefix='P04-soak-pilot';
const cancelled=()=>fs.existsSync(path.join(dir,'CANCEL_RELEASE_VALIDATION'));
function progress(stage,extra={}){save('P04-P06-chain-progress',{stage,time:new Date().toISOString(),...extra});console.log(JSON.stringify({stage,...extra}))}
function cancelCurrent(){try{const p=read(prefix+'-progress');const b=fs.realpathSync(p.base);assert(b.startsWith(fs.realpathSync(path.join(root,'docs/benchmarks'))+path.sep));fs.writeFileSync(path.join(b,'CANCEL'),'User cancelled release validation')}catch(e){console.error(e.message)}}
async function run(file,args=[]){if(cancelled())throw Error('Cancelled');progress(file+' '+args.join(' '));return new Promise((resolve,reject)=>{const p=spawn(process.execPath,[path.join(__dirname,file),...args],{cwd:root,windowsHide:true,stdio:'inherit'});const timer=setInterval(()=>{if(cancelled())cancelCurrent()},1000);p.on('error',e=>{clearInterval(timer);reject(e)});p.on('exit',code=>{clearInterval(timer);code===0?resolve(code):file==='render_p04_soak.js'&&code===2?resolve(code):reject(Error(file+' exited '+code))})})}
async function main(){
 const base=fs.realpathSync(process.argv[2]);assert(base.startsWith(fs.realpathSync(path.join(root,'docs/benchmarks'))+path.sep));progress('wait_buffer_pilot',{base});
 const until=Date.now()+15*60000;while(true){if(cancelled())cancelCurrent();const c=path.join(base,'cleanup.json');if(fs.existsSync(c)){assert(JSON.parse(fs.readFileSync(c)).cleaned);if(fs.existsSync(path.join(base,'failure.json')))throw Error(JSON.parse(fs.readFileSync(path.join(base,'failure.json'))).error);assert(JSON.parse(fs.readFileSync(path.join(base,'results.json'))).passed);break}if(Date.now()>until)throw Error('Pilot wait exceeded bound');await delay(1000)}
 await run('audit_p04_soak.js',['pilot']);await run('validate_p04_soak_artifacts.js',['pilot']);const p=read('P04-soak-pilot-results');assert.equal(p.base,base);assert.equal(p.config.target_udp_receive_buffer_bytes,4*1024**2);assert([53531,53534].every(port=>p.target.udp_sockets[String(port)].actual_receive_bytes>=4*1024**2));
 record('P04','执行中（目标缓冲预演通过，开始完整复测）','仅原VM3专用UDP回显socket请求4MiB且读取实际缓冲值，105秒预演、目标更新/重启恢复、原始记录和最终清理审计通过；正式同版本3660秒复测开始。首次完整长稳及90个目标socket接收缓冲丢弃的计数/报告/SHA归档保留，未修改转发代码、系统sysctl或旧P02夹具。');
 prefix='P04-soak';await run('verify_p04_soak.js',['full']);await run('audit_p04_soak.js',['full']);await run('validate_p04_soak_artifacts.js',['full']);await run('summarize_p04_soak.js');await run('render_p04_soak.js');await run('finalize_release_validation.js');progress('complete',{measurements_complete:true,acceptance_passed:read('P04-soak-report-validation').acceptance_passed});
}
main().catch(e=>{progress('stopped',{passed:false,error:e.message});console.error(e.stack);process.exitCode=1});
