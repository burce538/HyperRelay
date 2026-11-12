const path=require('path');
const crypto=require('crypto');
const {hosts,exec,upload,save}=require('./infra');
const {checked}=require('./deploy');
const {login,request}=require('./api');
const delay=ms=>new Promise(resolve=>setTimeout(resolve,ms));
const base='/opt/nyanpass/review-tests/F02';
const task=process.argv[2]||'F02';
async function main(){
 let token, originals={},changed=new Set(),rules=[],results=[];
 const credentials='review:'+crypto.randomBytes(18).toString('hex');
 const proxy=`http://${credentials}@${hosts.target}:53540`;
 async function configure(id,config){changed.add(id);await request(token,'POST','/admin/devicegroup/'+id,{config:typeof config==='string'?config:JSON.stringify(config)});}
 async function waitRules(ids,state){
  const until=Date.now()+20000;
  while(Date.now()<until){
   const status=await request(token,'GET','/admin/devicegroup/10/rule_status');
   if(!status.pending&&ids.every(id=>status.results?.some(r=>r.rule_id===id&&r.state===state&&(state!=='failed'||(!r.active_port&&!r.rolled_back)))))return status;
   await delay(200);
  }
  throw new Error('Rule state did not converge to '+state);
 }
 async function create(protocol,port,tunnel='tls_simple',out=20){
  const rule=await request(token,'POST','/user/forward',{name:'review_'+task+'_routing_'+port,device_group_in:10,device_group_out:out,listen_port:port,target_host:hosts.target,target_port:53533,protocol,tunnel_type:tunnel});rules.push(rule.id);return rule;
 }
 async function probe(name,ports,expected,host=hosts.ingress){
  const remote=await checked(hosts.client,'python3 -',`import socket,json\nresults=[]\nfor port in ${JSON.stringify(ports)}:\n ok=False\n try:\n  with socket.create_connection(('${host}',port),timeout=3) as c:\n   c.settimeout(3); c.sendall(b'F02-route-proof'); ok=c.recv(64)==b'F02-route-proof'\n except OSError: pass\n results.append({'port':port,'echo':ok})\nprint(json.dumps(results))\n`);
  const cases=JSON.parse(remote.stdout);results.push({name,cases});
  if(cases.some(c=>c.echo!==expected))throw new Error(name+' unexpected forwarding outcome');
 }
 async function startProxy(suffix){await checked(hosts.target,`systemd-run --quiet --collect --unit=nyanpass-review-f02-proxy-${suffix} --property=RuntimeMaxSec=300 /usr/bin/python3 ${base}/http_proxy_fixture.py ${base}/proxy-private.json`);await delay(250);}
 try{
  token=await login(); const groups=await request(token,'GET','/admin/devicegroup');
  for(const id of [10,20])originals[id]=groups.find(g=>g.id===id).config;
  await checked(hosts.target,'mkdir -p '+base);
  for(const file of ['http_proxy_fixture.py','tcp_echo_server.py'])await upload(hosts.target,path.join(__dirname,file),base+'/'+file);
  await checked(hosts.target,`python3 -c 'import json,os,sys; p="${base}/proxy-private.json"; f=os.fdopen(os.open(p,os.O_WRONLY|os.O_CREAT|os.O_TRUNC,0o600),"w"); json.dump(json.load(sys.stdin),f); f.close()'`,JSON.stringify({credentials,targets:[hosts.target+':53533',hosts.target+':8081'],events:base+'/proxy-events.jsonl'}));
  await checked(hosts.target,`python3 -c 'open("${base}/proxy-events.jsonl","w").close()'`);
  await checked(hosts.target,`systemd-run --quiet --collect --unit=nyanpass-review-f02-echo --property=RuntimeMaxSec=300 /usr/bin/python3 ${base}/tcp_echo_server.py`);
  await startProxy('a');
  await configure(20,{...JSON.parse(originals[20]||'{}'),outbound_type:'http',outbound_config:proxy});
  const ports=[19181,19182,19183,19184];
  for(const [index,tunnel] of ['tls_simple','http','quic','ws'].entries())await create('tcp',ports[index],tunnel);
  await waitRules(rules,'running');await probe('four_tunnels_use_exit_proxy',ports,true);
  let events=JSON.parse((await checked(hosts.target,`python3 -c 'import json;print(json.dumps([json.loads(x) for x in open("${base}/proxy-events.jsonl")]))'`)).stdout);
  if(events.filter(e=>e.allowed&&e.peer===hosts.egress).length<4)throw new Error('Proxy did not observe VM2 for every tunnel');
  results.push({name:'proxy_observed_actual_exit_node',events});
  const chain=await checked(hosts.client,"python3 -",`import socket,json\nwith socket.create_connection(('${hosts.ingress}',19030),timeout=5) as c:\n c.settimeout(5);c.sendall(b'GET / HTTP/1.0\\r\\nHost: test\\r\\n\\r\\n'); data=c.recv(1024);print(json.dumps({'http_response':data.startswith(b'HTTP/')}))\n`);
  results.push({name:'existing_chain_relay',...JSON.parse(chain.stdout)});if(!JSON.parse(chain.stdout).http_response)throw new Error('Existing chain relay failed');
  const udp=await create('udp',19185,'quic');await waitRules([udp.id],'failed');
  results.push({name:'http_proxy_udp_explicitly_rejected',passed:true});await request(token,'DELETE','/user/forward/'+udp.id);rules=rules.filter(id=>id!==udp.id);
  await checked(hosts.target,'systemctl stop nyanpass-review-f02-proxy-a');
  await probe('target_alive_while_proxy_down',[53533],true,hosts.target);
  await probe('proxy_down_never_falls_back_direct',ports,false);
  await startProxy('b');
  await configure(20,{...JSON.parse(originals[20]||'{}'),outbound_type:'http',outbound_config:'invalid'});
  await waitRules(rules,'failed');await probe('invalid_exit_config_closes_old_listeners',ports,false);
  results.push({name:'invalid_exit_runtime',status:await request(token,'GET','/admin/devicegroup/20/rule_status')});
  await configure(20,originals[20]);await waitRules(rules,'running');await probe('restore_original_exit',ports,true);
  await configure(10,{...JSON.parse(originals[10]||'{}'),direct_policy:1,outbound_type:'http',outbound_config:proxy});
  const direct=await create('tcp',19185,'direct',0);await waitRules([direct.id],'running');await probe('direct_ingress_proxy',[19185],true);
  events=JSON.parse((await checked(hosts.target,`python3 -c 'import json;print(json.dumps([json.loads(x) for x in open("${base}/proxy-events.jsonl")]))'`)).stdout);
  if(!events.some(e=>e.allowed&&e.peer===hosts.ingress))throw new Error('Direct rule proxy did not observe ingress');
  results.push({name:'proxy_observed_ingress',events:events.filter(e=>e.peer===hosts.ingress)});
  await configure(10,{direct_policy:1,outbound_type:'http',outbound_config:'invalid'});await waitRules([direct.id],'failed');await probe('invalid_ingress_proxy_never_restores_direct',[19185],false);
  save(task+'-after-routing',{passed:true,results});console.log(JSON.stringify({passed:true,checks:results.length}));
 }catch(error){save(task+'-after-routing',{passed:false,error:error.message,results});throw error;}
 finally{
  const errors=[];
  if(token&&rules.length)try{const runtime=await request(token,'GET','/admin/devicegroup/10/rule_status');if(runtime.traffic_version>=1)await require('./settle_traffic').settleTraffic(rules)}catch(error){errors.push(error.message)}
  for(const id of rules)try{await request(token,'DELETE','/user/forward/'+id)}catch(error){errors.push(error.message)}
  for(const id of changed)try{await configure(id,originals[id])}catch(error){errors.push(error.message)}
  if(token){try{const groups=await request(token,'GET','/admin/devicegroup');for(const id of changed)if(groups.find(g=>g.id===id).config!==originals[id])errors.push('Config not restored: '+id)}catch(error){errors.push(error.message)};await request(token,'POST','/auth/logout');}
  for(const unit of ['nyanpass-review-f02-proxy-a','nyanpass-review-f02-proxy-b','nyanpass-review-f02-echo'])await exec(hosts.target,'systemctl stop '+unit);
  await exec(hosts.target,`python3 -c 'import os; p="${base}/proxy-private.json"; os.unlink(p) if os.path.exists(p) else None'`);
  save(task+'-after-cleanup',{restored:errors.length===0,errors});if(errors.length)throw new Error(errors.join('; '));
 }
}
main().catch(error=>{console.error(error.message);process.exitCode=1});
