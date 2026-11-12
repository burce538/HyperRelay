const fs=require('fs'),path=require('path'),cp=require('child_process'),crypto=require('crypto'),assert=require('assert/strict');
const {root,hosts,save}=require('./infra'),deploy=require('./deploy'),{audit}=require('./audit_review');
const d=path.join(root,'docs/benchmarks/2026-10-27/forwarding-review'),read=n=>JSON.parse(fs.readFileSync(path.join(d,n+'.json'))),sha=f=>crypto.createHash('sha256').update(fs.readFileSync(f)).digest('hex');
async function main(){
 const task=process.argv[2];assert(['M02','M03'].includes(task));const phase=process.argv[3]||'';assert(!phase||phase==='init');const label=task+(phase?'-'+phase:'');const before=read(label+'-before'),tests=read(label+'-after-go-tests');assert(tests.results.every(x=>x.code===0));
 const baseNode=before.files_sha256['release/bin/node_linux'],baseMaster=sha(path.join(root,'release/bin/master_linux'));
 const a=await audit(task);assert(a.actual_hashes.every(x=>x.sha256===(x.host===hosts.master?baseMaster:baseNode)));save(label+'-release-preflight',a);
 const win=cp.spawnSync('go',['test','./pkg/diagnostics','./pkg/relay','-count=1'],{cwd:root,encoding:'utf8'});save(label+'-windows-tests',{code:win.status,stdout:win.stdout,stderr:win.stderr});assert.equal(win.status,0,win.stderr);
 cp.execFileSync(process.execPath,['release/scripts/build_node.js'],{cwd:root,stdio:'inherit'});
 const tmp=path.resolve(root,'release/dist/tmp_pkg');assert(tmp.startsWith(path.resolve(root,'release/dist')+path.sep));if(fs.existsSync(tmp))assert.equal(fs.realpathSync(tmp),tmp,'Package directory redirected');
 cp.execFileSync(process.execPath,['release/scripts/package_offline.js'],{cwd:root,stdio:'inherit'});
 const embedded=cp.execFileSync('tar',['-xOf','release/dist/deploy_pkg.tar.gz','./rel_nodeclient'],{cwd:root,maxBuffer:67108864}),node=sha(path.join(root,'release/bin/node_linux'));assert.equal(crypto.createHash('sha256').update(embedded).digest('hex'),node);
 const meta={task,built_at:new Date().toISOString(),base_node_sha256:baseNode,node_sha256:node,master_sha256:baseMaster,windows_node_sha256:sha(path.join(root,'release/bin/node.exe')),package_sha256:sha(path.join(root,'release/dist/deploy_pkg.tar.gz')),package_embedded_node_sha256:node,verification_complete:false};save(label+'-release-package',meta);
 const installed=[{host:hosts.egress,service:'nyanpass-node',destination:'/usr/local/bin/nyanpass-node'},{host:hosts.ingress,service:'nyanpass-node',destination:'/opt/nyanpass/node'},{host:hosts.target,service:'nyanpass-backup',destination:'/usr/local/bin/nyanpass-node'}].map(x=>({...x,backup:'/opt/nyanpass/review-backups/'+label}));
 // Register and verify all rollback files before the first service mutation.
 for(const x of installed){await deploy.checked(x.host,`mkdir -p ${x.backup} && if [ ! -f ${x.backup}/node ]; then cp ${x.destination} ${x.backup}/node; fi`);assert.equal((await deploy.checked(x.host,'sha256sum '+x.backup+'/node')).stdout.split(/\s+/)[0],baseNode)}save(label+'-rollback-ownership',{installed,base_node_sha256:baseNode});
 try{await deploy.nodes(task,phase);await deploy.backupNode(task,phase);const after=await audit(task);assert(after.actual_hashes.every(x=>x.sha256===(x.host===hosts.master?baseMaster:node)));save(label+'-post-deploy-audit',after);console.log(JSON.stringify({published:true,...meta}))}
 catch(e){const outcomes=await Promise.allSettled(installed.map(x=>deploy.checked(x.host,`systemctl stop ${x.service} && install -m 755 ${x.backup}/node ${x.destination} && systemctl start ${x.service}`)));for(const f of ['node_linux','node.exe'])fs.copyFileSync(path.join(before.backup,f),path.join(root,'release/bin',f));fs.copyFileSync(path.join(before.backup,'deploy_pkg.tar.gz'),path.join(root,'release/dist/deploy_pkg.tar.gz'));save(label+'-release-failure',{error:e.message,rollback:outcomes.map(x=>({status:x.status,error:x.status==='rejected'?x.reason.message:null}))});throw e}
}
main().catch(e=>{console.error(e.stack);process.exitCode=1});
