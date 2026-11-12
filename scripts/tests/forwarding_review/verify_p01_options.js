const path=require('path');
const {hosts,exec,upload,save}=require('./infra');
const {checked}=require('./deploy');
const {login,request}=require('./api');
const {configure,restore}=require('./configure_p01');
const {settleTraffic}=require('./settle_traffic');
const delay=ms=>new Promise(r=>setTimeout(r,ms));
async function main(){
 let token,user,touched=false;const rules=[],reports=[];
 const call=(method,route,body)=>request(token,method,route,body);
 const status=id=>call('GET','/admin/devicegroup/'+id+'/rule_status');
 async function until(fn,label){const end=Date.now()+45000;while(true){try{const r=await fn();if(r)return r}catch(e){if(!e.message.includes('404 节点未连接'))throw e}if(Date.now()>end)throw Error(label);await delay(250)}}
 try{
  token=await login();user=await call('PUT','/admin/user',{username:'review_P01_options_'+Date.now()});
  for(const [i,kind]of ['tcp','udp'].entries()){
   const r=await call('POST','/admin/user/'+user.id+'/forward',{name:'review_P01_options_'+kind,device_group_in:10,device_group_out:20,listen_port:19181+i,target_host:hosts.target,target_port:kind==='tcp'?53533:53531,protocol:kind,tunnel_type:'quic'});rules.push({id:r.id,kind});
  }
  await checked(hosts.target,'mkdir -p /opt/nyanpass/review-tests/P01');
  await upload(hosts.target,path.join(__dirname,'billing_fixture.py'),'/opt/nyanpass/review-tests/P01/billing_fixture.py');
  await checked(hosts.target,'systemd-run --quiet --collect --unit=nyanpass-review-p01-options-target --property=RuntimeMaxSec=240 /usr/bin/python3 /opt/nyanpass/review-tests/P01/billing_fixture.py');
  for(const options of [{size:1,mode:'auto',prewarm:true},{size:2,mode:'auto',prewarm:true},{size:8,mode:'auto',prewarm:true},{size:4,mode:'stream',prewarm:true},{size:4,mode:'auto',prewarm:false}]){
   await settleTraffic(rules.map(r=>r.id));touched=true;await configure(options.size,options.mode,options.prewarm);
   const before=await until(async()=>{
    const s=await status(10),out=await status(20);const r=(s.diagnostics?.rules||[]).find(r=>r.rule_id===rules[1].id),p=(s.diagnostics?.pools||[]).find(p=>p.id===r?.pool_id);
    return !s.pending&&s.desired_version>0&&s.desired_version===s.applied_version&&out.desired_version===out.applied_version&&out.tunnel_status.ready&&(s.results||[]).filter(r=>rules.some(x=>x.id===r.rule_id)&&r.state==='running').length===2&&p&&p.slots.length===options.size&&p.prewarm===options.prewarm&&p.udp_mode===options.mode&&(!options.prewarm||p.warmup_finished&&p.slots.every(s=>s.connected))&&s;
   },'Experimental configuration did not converge');
   const pool=before.diagnostics.pools.find(p=>p.id===before.diagnostics.rules.find(r=>r.rule_id===rules[1].id).pool_id);
   if(!options.prewarm&&pool.slots.some(s=>s.dials!==0||s.connected))throw Error('Cold pool already dialed');
   const result=await checked(hosts.client,'python3 -',`import socket,json
with socket.create_connection(('${hosts.ingress}',19181),timeout=4) as c:
 c.settimeout(4);c.sendall(b'x'*64);data=b''
 while len(data)<64:data+=c.recv(64-len(data))
 assert data==b'x'*64
for i in range(4):
 with socket.socket(socket.AF_INET,socket.SOCK_DGRAM) as c:
  c.connect(('${hosts.ingress}',19182));c.settimeout(5)
  for size in [0,1400,65507]:
   data=bytes([i])*size;c.send(data);assert c.recv(65535)==data
print(json.dumps({'tcp_bytes_each_way':64,'udp_packets':12,'udp_bytes_each_way':267628}))
`);
   await settleTraffic(rules.map(r=>r.id));
   const after=await until(async()=>{const s=await status(10),u=s.diagnostics?.rules.find(r=>r.rule_id===rules[1].id)?.udp;return u?.received_packets===12&&u.forwarded_packets===12&&u.return_packets===12&&s},'Observed packet counts did not settle');
   if(options.mode==='stream'&&(after.diagnostics.quic.datagram_sent!==0||after.diagnostics.quic.fallback_sent!==0||after.diagnostics.quic.stream_only_channels!==4))throw Error('Forced Stream still used Datagram');
   reports.push({options,before,after,payload:JSON.parse(result.stdout)});
  }
  save('P01-after-client-options',{passed:true,reports});console.log(JSON.stringify({passed:true,configurations:reports.length}));
 }catch(e){save('P01-after-client-options',{passed:false,error:e.message,reports});throw e}
 finally{
  const errors=[];
  if(rules.length)try{await settleTraffic(rules.map(r=>r.id))}catch(e){errors.push(e.message)}
  for(const r of rules)try{await call('DELETE','/user/forward/'+r.id)}catch(e){errors.push(e.message)}
  if(user)try{await call('DELETE','/admin/user',{ids:[user.id]})}catch(e){errors.push(e.message)}
  if(touched)try{await restore()}catch(e){errors.push(e.message)}
  if(token)try{await call('POST','/auth/logout')}catch(e){errors.push(e.message)}
  await exec(hosts.target,'systemctl stop nyanpass-review-p01-options-target');
  save('P01-client-options-cleanup',{cleaned:errors.length===0,errors});if(errors.length)throw Error(errors.join('; '));
 }
}
main().catch(e=>{console.error(e.message);process.exitCode=1});
