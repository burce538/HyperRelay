const fs=require('fs'),path=require('path'),crypto=require('crypto'),cp=require('child_process'),assert=require('assert/strict');
const {root,hosts,save}=require('./infra'),deploy=require('./deploy'),{audit}=require('./audit_review'),{record}=require('./record');
const d=path.join(root,'docs/benchmarks/2026-10-27/forwarding-review'),read=n=>JSON.parse(fs.readFileSync(path.join(d,n+'.json'))),sha=f=>crypto.createHash('sha256').update(fs.readFileSync(f)).digest('hex');
async function main(){
 const before=read('L08-before'),old=before.base_release;
 assert(read('L08-capture-validation').passed&&read('L08-capture-validation').business_checks_passed);
 assert(read('L08-perf-before-results').passed&&read('L08-perf-before-cleanup').cleaned);
 assert(read('L08-final-go-tests').results.every(x=>x.code===0)&&read('L08-windows-tests').code===0&&read('L08-quic-context-linux-tests').code===0);
 assert.equal(sha(path.join(root,'release/bin/node_linux')),old.node_sha256);
 const pre=await audit('L08');save('L08-release-preflight',pre);
 // The application changes are confined to cancellation; control/rule code is unchanged.
 assert.equal(sha(path.join(root,'internal/node/agent/port_manager.go')),before.files_sha256['internal/node/agent/port_manager.go']);
 cp.execFileSync(process.execPath,['release/scripts/build_node.js'],{cwd:root,stdio:'inherit'});

	const temporaryPackage=path.resolve(root,'release/dist/tmp_pkg');assert(temporaryPackage.startsWith(path.resolve(root,'release/dist')+path.sep));if(fs.existsSync(temporaryPackage))assert.equal(fs.realpathSync(temporaryPackage),temporaryPackage,'Package workspace redirected');
 cp.execFileSync(process.execPath,['release/scripts/package_offline.js'],{cwd:root,stdio:'inherit'});
 const node=sha(path.join(root,'release/bin/node_linux'));
 const embedded=cp.execFileSync('tar',['-xOf','release/dist/deploy_pkg.tar.gz','./rel_nodeclient'],{cwd:root,maxBuffer:67108864});assert.equal(crypto.createHash('sha256').update(embedded).digest('hex'),node);
 const meta={task:'L08',node_sha256:node,master_sha256:sha(path.join(root,'release/bin/master_linux')),baseline_node_sha256:old.node_sha256,windows_node_sha256:sha(path.join(root,'release/bin/node.exe')),package_sha256:sha(path.join(root,'release/dist/deploy_pkg.tar.gz')),package_embedded_node_sha256:node,build_checks_passed:true,verification_complete:false,built_at:new Date().toISOString()};
 assert.equal(meta.master_sha256,old.master_sha256);save('L08-release-package',meta);
 const installed=[{host:hosts.egress,service:'nyanpass-node',destination:'/usr/local/bin/nyanpass-node'},{host:hosts.ingress,service:'nyanpass-node',destination:'/opt/nyanpass/node'},{host:hosts.target,service:'nyanpass-backup',destination:'/usr/local/bin/nyanpass-node'}].map(x=>({...x,backup:'/opt/nyanpass/review-backups/L08-release'}));
 for(const x of installed){await deploy.checked(x.host,`mkdir -p ${x.backup} && if [ ! -f ${x.backup}/node ]; then cp ${x.destination} ${x.backup}/node; fi`);assert.equal((await deploy.checked(x.host,'sha256sum '+x.backup+'/node')).stdout.split(/\s+/)[0],old.node_sha256)}
 save('L08-rollback-ownership',{installed,baseline_node_sha256:old.node_sha256});
 try{await deploy.nodes('L08','release');await deploy.backupNode('L08','release');save('L08-release-runtime-audit',await audit('L08'))}
 catch(e){for(const x of installed)await deploy.checked(x.host,`systemctl stop ${x.service} && install -m 755 ${x.backup}/node ${x.destination} && systemctl start ${x.service}`);throw e}
 record('L08','进行中（候选已发布，待组合验收）','根因栈及旧版持续满队列反例已确认；兼容Datagram上下文入队及逻辑关闭/动态写期限修复已按原构建、离线打包流程发布VM2→VM1→原VM3备用Node，运行/包内哈希一致，Master未改，旧二进制保留可回退。Linux/Windows相关回归及修改前QUIC六轮基线完成，继续功能/计费、三轮组合故障及修改后正常UDP性能对照。');
 console.log(JSON.stringify({released:'L08-candidate',node_sha256:node,verification_complete:false}));
}
main().catch(e=>{console.error(e.stack);process.exitCode=1});
