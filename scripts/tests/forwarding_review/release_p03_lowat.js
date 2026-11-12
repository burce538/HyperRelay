const fs=require('fs'),path=require('path'),cp=require('child_process'),crypto=require('crypto'),assert=require('assert/strict');
const {root,hosts,exec,save}=require('./infra'),deploy=require('./deploy'),{audit}=require('./audit_review'),nic=require('./nic_health');
const d=path.join(root,'docs/benchmarks/2026-10-27/forwarding-review'),read=n=>JSON.parse(fs.readFileSync(path.join(d,n+'.json'))),sha=b=>crypto.createHash('sha256').update(b).digest('hex');
async function main(){
 const tests=read('P03-lowat-final-go-tests'),old=read('P03-window-release-package'),tools=read('P03-stage-tool-validation'),change=read('P03-lowat-change');
 assert(tests.results.length===4&&tests.results.every(x=>x.code===0)&&tools.passed);assert.equal(sha(fs.readFileSync(path.join(root,'release/bin/node_linux'))),old.node_sha256);
 const before=await Promise.allSettled([audit('P03'),nic.capture()]);for(const x of before)if(x.status!=='fulfilled')throw x.reason;const [a,n]=before.map(x=>x.value);
 assert(a.actual_hashes.every(x=>x.sha256===(x.host===hosts.master?old.master_sha256:old.node_sha256)));save('P03-lowat-preflight',{audit:a,nic:n});
 const win=cp.spawnSync('go',['test','./pkg/tunnel','-run','TestTLS','-count=1','-v'],{cwd:root,encoding:'utf8'});save('P03-lowat-windows-go-tests',{code:win.status,stdout:win.stdout,stderr:win.stderr});assert.equal(win.status,0,win.stderr);
 cp.execFileSync(process.execPath,['release/scripts/build_node.js'],{cwd:root,stdio:'inherit'});
 const tmp=path.resolve(root,'release/dist/tmp_pkg');assert(tmp.startsWith(path.resolve(root,'release/dist')+path.sep));if(fs.existsSync(tmp))assert.equal(fs.realpathSync(tmp),tmp,'Package directory redirected');
 cp.execFileSync(process.execPath,['release/scripts/package_offline.js'],{cwd:root,stdio:'inherit'});
 const node=sha(fs.readFileSync(path.join(root,'release/bin/node_linux'))),embedded=cp.execFileSync('tar',['-xOf','release/dist/deploy_pkg.tar.gz','./rel_nodeclient'],{cwd:root,maxBuffer:67108864});assert.equal(sha(embedded),node);
 const meta={master_sha256:old.master_sha256,node_sha256:node,windows_node_sha256:sha(fs.readFileSync(path.join(root,'release/bin/node.exe'))),package_sha256:sha(fs.readFileSync(path.join(root,'release/dist/deploy_pkg.tar.gz'))),package_embedded_node_sha256:sha(embedded),
  built_at:new Date().toISOString(),linux_regression_tests:tests.results.reduce((n,x)=>n+(x.stdout.match(/^--- PASS:/gm)||[]).length,0),linux_regression_packages:tests.results.map(x=>x.pkg),base_node_sha256:old.node_sha256,
  scope:'Linux TCP_NOTSENT_LOWAT=64KiB on dialed and accepted tunnel sockets; optional fallback, unchanged other OS, Master and global sysctl'};
 save('P03-lowat-release-package',meta);
 const installed=[];
 try{
  const x=await deploy.nodes('P03','lowat');installed.push(...x.installed.map(x=>({...x,service:'nyanpass-node'})));
  // Register before dispatch: deployment may succeed before result validation.
  installed.push({host:hosts.target,destination:'/usr/local/bin/nyanpass-node',backup:'/opt/nyanpass/review-backups/P03-lowat',service:'nyanpass-backup'});
  await deploy.backupNode('P03','lowat');
  const proof=await audit('P03');assert(proof.actual_hashes.every(x=>x.sha256===(x.host===hosts.master?old.master_sha256:node)));save('P03-lowat-post-deploy-audit',proof);
 }catch(e){
  const outcomes=await Promise.allSettled(installed.map(x=>deploy.checked(x.host,`systemctl stop ${x.service} && install -m 755 ${x.backup}/node ${x.destination} && systemctl start ${x.service}`)));
  save('P03-lowat-release-failure',{error:e.message,rollback:outcomes.map(x=>({status:x.status,error:x.status==='rejected'?x.reason.message:null}))});
  for(const f of ['node_linux','node.exe'])fs.copyFileSync(path.join(root,change.backup,f),path.join(root,'release/bin',f));fs.copyFileSync(path.join(root,change.backup,'deploy_pkg.tar.gz'),path.join(root,'release/dist/deploy_pkg.tar.gz'));throw e;
 }
 console.log(JSON.stringify({published:true,...meta}));
}
main().catch(e=>{console.error(e.message);process.exitCode=1});
