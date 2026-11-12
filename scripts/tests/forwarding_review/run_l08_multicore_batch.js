const fs=require('fs'),path=require('path'),assert=require('assert/strict'),crypto=require('crypto');
const {root,hosts,exec,upload,save}=require('./infra'),{checked}=require('./deploy'),{login,request}=require('./api');
const {configure,restore}=require('./configure_l08_perf'),{settleTraffic}=require('./settle_traffic'),{audit}=require('./audit_l08_multicore'),nic=require('./nic_health');
const label=process.argv[2];assert(['A1','B1','B2','A2','A3','B3'].includes(label));
const delay=ms=>new Promise(r=>setTimeout(r,ms));
async function main(){
 const stamp=Date.now(),base=path.join(root,'docs/benchmarks/2026-11-02/L08/multicore-'+label+'-'+stamp),remote='/opt/nyanpass/review-tests/L08',units=[],rules=[],rows=[];
 fs.mkdirSync(base,{recursive:true});const write=(n,v)=>fs.writeFileSync(path.join(base,n+'.json'),JSON.stringify(v,null,2)+'\n');
 let token,user,originalConfig,configured=false,complete=false;const call=(m,p,b)=>request(token,m,p,b);
 async function ready(active=false){const until=Date.now()+60000;while(Date.now()<until){let s;try{s=await call('GET','/admin/devicegroup/10/rule_status')}catch(e){if(e.message.includes('404')&&e.message.includes('/rule_status')){await delay(500);continue}throw e}if(s.diagnostics?.enabled&&!s.pending&&s.desired_version===s.applied_version&&(!active||rules.every(r=>s.results.some(x=>x.rule_id===r.id&&x.state==='running')))){if(!active)return s;const rr=rules.map(r=>s.diagnostics.rules.find(x=>x.rule_id===r.id)),ids=new Set(rr.map(x=>x?.pool_id));const p=s.diagnostics.pools.find(p=>p.id===rr[0]?.pool_id);if(ids.size===1&&p?.slots.length===4&&p.prewarm&&p.udp_mode==='auto'&&p.warmup_finished&&p.slots.every(x=>x.connected))return s;}await delay(500)}throw Error('Rules/shared four-slot pool did not converge')}
 try{
  const pre=await audit('L08'),health=await nic.capture();assert.equal(nic.changes(health,health).length,0);write('preflight',{pre,health});
  write('manifest',{label,steady_seconds:30,omit_seconds:3,processes:4,cpus:[0,1,2,3],requested_total_bps:1e9,minimum_offered_bps:950e6,udp_length:1400,slots:4,mode:'auto',prewarm:true,source_sha256:crypto.createHash('sha256').update(fs.readFileSync(path.join(__dirname,'l08_multicore_client.py'))).digest('hex')});
  token=await login();user=await call('PUT','/admin/user',{username:'review_L08_multicore_'+stamp});write('ownership',{user_id:user.id,units,rules});await call('POST','/admin/user/'+user.id,{traffic_enable:0,speed_limit:0,connection_limit:0,ip_limit:0});
  originalConfig=(await call('GET','/admin/devicegroup')).find(x=>x.id===10).config;assert.deepEqual(JSON.parse(originalConfig||'{}'),{});await call('POST','/admin/devicegroup/10',{config:JSON.stringify({direct_policy:1})});
  for(let i=0;i<4;i++){
   const port=5211+i,unit='nyanpass-review-l08-multi-'+stamp+'-'+i;await checked(hosts.target,'python3 -',`import socket\ns=socket.socket();s.bind(('0.0.0.0',${port}));s.close()\n`);
   units.push({host:hosts.target,unit});write('ownership',{user_id:user.id,units,rules});await checked(hosts.target,`systemd-run --quiet --collect --unit=${unit} --property=RuntimeMaxSec=240 /usr/bin/iperf3 -s -p ${port}`);
   const r=await call('POST','/admin/user/'+user.id+'/forward',{name:'review_L08_multi_'+i,device_group_in:10,device_group_out:20,listen_port:19311+i,protocol:'all',target_host:hosts.target,target_port:port,tunnel_type:'quic',paused:true});rules.push({id:r.id,port:19311+i});write('ownership',{user_id:user.id,units,rules});
  }
  await checked(hosts.client,'mkdir -p '+remote);await upload(hosts.client,path.join(__dirname,'l08_multicore_client.py'),remote+'/multicore_client.py');configured=true;await configure(4,'auto',true);await ready();
  for(const route of ['direct','quic']){
   if(route==='quic'){for(const r of rules)await call('POST','/user/forward/'+r.id,{paused:false});await checked(hosts.client,`iperf3 -c ${hosts.ingress} -p ${rules[0].port} -t 1 -P 4 -J --connect-timeout 5000`);await ready(true)}
   const before=await ready(route==='quic'),outBefore=await call('GET','/admin/devicegroup/20/rule_status'),nicBefore=await nic.capture();assert.equal(nic.changes(health,nicBefore).length,0);
   const unit='nyanpass-review-l08-multic-'+stamp+'-'+route;units.push({host:hosts.client,unit});write('ownership',{user_id:user.id,units,rules});
   const result=await exec(hosts.client,`systemd-run --quiet --wait --pipe --collect --unit=${unit} --property=RuntimeMaxSec=48 /usr/bin/python3 ${remote}/multicore_client.py ${route==='direct'?hosts.target:hosts.ingress} ${route==='direct'?5211:19311}`);
   write(route+'-raw',result);assert.equal(result.code,0);const raw=JSON.parse(result.stdout);assert.equal(raw.processes.length,4);
   const flows=raw.processes.map(p=>{assert.equal(p.code,0);const j=JSON.parse(p.stdout);assert(!j.error);const tx=j.end.sum_sent,rx=j.end.sum_received;assert(tx.seconds>=29&&rx.seconds>=29);return {cpu:p.cpu,receiver_mbps:rx.bits_per_second/1e6,sender_mbps:tx.bits_per_second/1e6,packets:rx.packets,lost_packets:rx.lost_packets,lost_percent:rx.lost_percent,cpu_utilization:j.end.cpu_utilization_percent}});
   const after=await ready(route==='quic'),outAfter=await call('GET','/admin/devicegroup/20/rule_status'),nicAfter=await nic.capture();assert.equal(nic.changes(nicBefore,nicAfter).length,0);assert.equal(before.diagnostics.boot_id,after.diagnostics.boot_id);assert.equal(outBefore.diagnostics.boot_id,outAfter.diagnostics.boot_id);
   if(route==='quic')for(const r of rules){const a=before.diagnostics.rules.find(x=>x.rule_id===r.id),b=after.diagnostics.rules.find(x=>x.rule_id===r.id);assert.equal(a.instance,b.instance);assert.equal(a.pool_id,b.pool_id)}
   const stats={receiver_mbps:flows.reduce((a,x)=>a+x.receiver_mbps,0),sender_mbps:flows.reduce((a,x)=>a+x.sender_mbps,0),flows};stats.equal_input=stats.sender_mbps>=950;rows.push({route,key:route+'-udp4-1G',...stats});write(route+'-result',{stats,before,after,outBefore,outAfter,nicBefore,nicAfter});console.log(JSON.stringify({multicore:label,route,...stats}));
  }
  complete=true;save('L08-multicore-'+label+'-results',{passed:true,complete,base,rows});
 }catch(e){write('failure',{error:e.stack});save('L08-multicore-'+label+'-results',{passed:false,base,error:e.message});throw e}
 finally{
  const errors=[];for(const {host,unit}of units)try{await exec(host,'systemctl stop '+unit)}catch(e){errors.push(e.message)}
  if(token){try{for(const r of rules)await call('POST','/user/forward/'+r.id,{paused:true});await ready();await settleTraffic(rules.map(x=>x.id))}catch(e){errors.push(e.message)}for(const r of rules)try{await call('DELETE','/user/forward/'+r.id)}catch(e){errors.push(e.message)}if(user)try{await call('DELETE','/admin/user',{ids:[user.id]})}catch(e){errors.push(e.message)}if(originalConfig!==undefined)try{await call('POST','/admin/devicegroup/10',{config:originalConfig})}catch(e){errors.push(e.message)}}
  if(configured)try{await restore()}catch(e){errors.push(e.message)}if(token)try{await ready();await call('POST','/auth/logout')}catch(e){errors.push(e.message)}
  save('L08-multicore-'+label+'-cleanup',{cleaned:!errors.length,complete,errors});assert(!errors.length,JSON.stringify(errors));
 }
}
main().catch(e=>{console.error(e.stack);process.exitCode=1});
