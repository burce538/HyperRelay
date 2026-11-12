// Physical VM1->VM2 TCP control after the tunnel matrix has been fully cleaned.
const fs=require('fs'),path=require('path'),zlib=require('zlib');
const {root,hosts,exec,upload,save}=require('./infra');
const {checked}=require('./deploy');
const {audit}=require('./audit_review');
const nic=require('./nic_health');
const delay=ms=>new Promise(r=>setTimeout(r,ms));
async function main(){
 const source=JSON.parse(fs.readFileSync(path.join(root,'docs/benchmarks/2026-10-27/forwarding-review/P02-weak-matrix-results.json'))),clean=JSON.parse(fs.readFileSync(path.join(root,'docs/benchmarks/2026-10-27/forwarding-review/P02-weak-matrix-cleanup.json')));
 if(!source.passed||source.rows.length!==30||!clean.cleaned||clean.base!==source.base)throw Error('Tunnel matrix must be complete and clean before direct TCP control');
 const batch='weak-tcp-control-'+Date.now(),date=new Intl.DateTimeFormat('en-CA',{timeZone:'Asia/Shanghai',year:'numeric',month:'2-digit',day:'2-digit'}).format(new Date()),base=path.join(root,'docs/benchmarks',date,'P02',batch),remote='/opt/nyanpass/review-tests/P02/'+batch;
 fs.mkdirSync(base,{recursive:true});const write=(name,value)=>fs.writeFileSync(path.join(base,name+'.json'),JSON.stringify(value,null,2));
 const rows=[],guards=[],networkRoles=new Set(),units=new Map();let stop=false;
 process.on('SIGINT',()=>{stop=true});process.on('SIGTERM',()=>{stop=true});
 const own=()=>write('ownership',{remote,guards,network_roles:[...networkRoles],units:[...units.values()]});
 async function stopUnit(host,unit){const r=await exec(host,'systemctl stop '+unit);if(r.code!==0){const s=await checked(host,'systemctl show '+unit+' -p LoadState -p ActiveState');if(!s.stdout.includes('LoadState=not-found')||!s.stdout.includes('ActiveState=inactive'))throw Error('Cannot stop '+unit)}units.delete(host+'|'+unit)}
 const network=(role,args)=>checked(hosts[role],'python3 '+remote+'/p02_netem.py '+args).then(r=>JSON.parse(r.stdout));
 try{
  write('before-audit',await audit('P02'));const baseline=await nic.capture();write('nic-before',baseline);if(nic.changes(baseline,baseline).length)throw Error('NIC unavailable');
  write('manifest',{scope:'Direct VM1->VM2 same-port TCP only; original VM3 iperf unchanged',source_matrix:source.base,client_cpu:1,socket_request_bytes:4194304,profiles:['baseline','delay'],repetitions:3});
  for(const role of ['ingress','egress']){await checked(hosts[role],'mkdir -p '+remote);await upload(hosts[role],path.join(__dirname,'p02_netem.py'),remote+'/p02_netem.py');
   const unit='nyanpass-review-p02-cal-guard-'+batch.split('-').pop()+'-'+role;guards.push({host:hosts[role],unit});own();
   await checked(hosts[role],`systemd-run --quiet --collect --unit=${unit} --on-active=120s --timer-property=AccuracySec=100ms --property=RuntimeMaxSec=30 /usr/bin/python3 ${remote}/p02_netem.py cleanup`);
   networkRoles.add(role);own();write('setup-'+role,await network(role,'setup '+role));
   const settings=await checked(hosts[role],'python3 -',`import pathlib,json\nnames=['tcp_rmem','tcp_wmem','tcp_congestion_control','tcp_mtu_probing','tcp_window_scaling','tcp_timestamps']\nprint(json.dumps({n:(pathlib.Path('/proc/sys/net/ipv4')/n).read_text().strip() for n in names}))\n`);write('tcp-settings-'+role,JSON.parse(settings.stdout));
  }
  await checked(hosts.egress,'python3 -',"import socket\nfor t in [socket.SOCK_STREAM,socket.SOCK_DGRAM]:\n s=socket.socket(socket.AF_INET,t);s.bind(('0.0.0.0',29190));s.close()\n");
  const server='nyanpass-review-p02-cal-server-'+batch.split('-').pop();units.set(hosts.egress+'|'+server,{host:hosts.egress,unit:server});own();await checked(hosts.egress,`systemd-run --quiet --collect --unit=${server} --property=RuntimeMaxSec=650 /usr/bin/iperf3 -s -p 29190`);
  await delay(500);
  for(const profile of ['baseline','delay'])for(let rep=1;rep<=3;rep++){
   if(stop||fs.existsSync(path.join(base,'CANCEL')))throw Error('Direct TCP control cancelled');
   for(const g of guards)await checked(g.host,'systemctl restart '+g.unit+'.timer');
   const before=[];for(const role of ['ingress','egress'])before.push({role,...await network(role,'profile '+profile)});
   const folder=path.join(base,profile+'-r'+rep);fs.mkdirSync(folder,{recursive:true});
   const unit='nyanpass-review-p02-cal-client-'+Date.now();units.set(hosts.ingress+'|'+unit,{host:hosts.ingress,unit});own();let done=false,result;
   const running=exec(hosts.ingress,`systemd-run --quiet --wait --pipe --collect --unit=${unit} --property=RuntimeMaxSec=40 /usr/bin/iperf3 -c ${hosts.egress} -p 29190 -t 20 -O 3 -P 1 -A 1 -w 4M -J --get-server-output`).then(r=>{result=r;done=true},e=>{result={code:null,stdout:'',stderr:e.message};done=true});
   const samples=[];
   while(!done){const captured=await Promise.allSettled(['ingress','egress'].map(async role=>{const [n,s]=await Promise.all([network(role,'snapshot'),checked(hosts[role],"ss -tinm '( sport = :29190 or dport = :29190 )'")]);return {role,network:n,tcp_sockets:s.stdout}}));for(const r of captured)if(r.status!=='fulfilled')throw r.reason;samples.push({at:Date.now(),hosts:captured.map(r=>r.value)});if(stop||fs.existsSync(path.join(base,'CANCEL')))await stopUnit(hosts.ingress,unit);await delay(2000)}
   await running;await stopUnit(hosts.ingress,unit);fs.writeFileSync(path.join(folder,'client.stdout.json'),result.stdout);fs.writeFileSync(path.join(folder,'client.stderr.txt'),result.stderr||'');fs.writeFileSync(path.join(folder,'network-tcp.json.gz'),zlib.gzipSync(JSON.stringify(samples)));
   if(result.code!==0)throw Error('Direct iperf failed: '+result.stderr);const measured=JSON.parse(result.stdout);if(measured.error||!Number.isFinite(measured.end?.sum_received?.bits_per_second))throw Error(measured.error||'Missing direct TCP receive statistic');
   const after=[];for(const role of ['ingress','egress'])after.push({role,...await network(role,'snapshot')});
   const health=await nic.capture(),issues=nic.changes(baseline,health);fs.writeFileSync(path.join(folder,'nic-after.json'),JSON.stringify(health,null,2));if(issues.length)throw Error(issues.join('; '));
   const row={profile,rep,folder,before,after,receiver_mbps:measured.end.sum_received.bits_per_second/1e6,sender_mbps:measured.end.sum_sent.bits_per_second/1e6,retransmits:measured.end.sum_sent.retransmits,measured};fs.writeFileSync(path.join(folder,'result.json'),JSON.stringify(row,null,2));rows.push(row);save('P02-weak-tcp-control-progress',{base,rows});console.log(JSON.stringify({profile,rep,receiver_mbps:row.receiver_mbps,retransmits:row.retransmits}));
  }
  save('P02-weak-tcp-control-results',{passed:true,base,source_matrix:source.base,rows});
 }catch(e){write('failure',{error:e.message});save('P02-weak-tcp-control-results',{passed:false,base,error:e.message,rows});throw e}
 finally{
  const errors=[];for(const role of [...networkRoles])try{await network(role,'cleanup');networkRoles.delete(role)}catch(e){errors.push(e.message)}
  for(const {host,unit}of [...units.values()])try{await stopUnit(host,unit)}catch(e){errors.push(e.message)}
  for(const g of guards)try{await stopUnit(g.host,g.unit+'.timer');await stopUnit(g.host,g.unit+'.service')}catch(e){errors.push(e.message)}
  const cleanup={cleaned:!errors.length,base,errors};write('cleanup',cleanup);save('P02-weak-tcp-control-cleanup',cleanup);if(errors.length)throw Error(errors.join('; '));
 }
}
main().catch(e=>{console.error(e.message);process.exitCode=1});
