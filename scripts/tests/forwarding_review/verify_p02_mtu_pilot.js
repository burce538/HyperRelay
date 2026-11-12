const fs=require('fs'),path=require('path'),assert=require('assert/strict');
const {root,hosts,exec,upload,save}=require('./infra');
const {checked}=require('./deploy');
const wait=ms=>new Promise(r=>setTimeout(r,ms));
async function main(){
 const stamp=Date.now(),remote='/opt/nyanpass/review-tests/P02/mtu-pilot-'+stamp,rows=[],guards=[],uploaded=[];
 try{
  for(const role of ['ingress','egress']){
   const host=hosts[role];await checked(host,'mkdir -p '+remote);await upload(host,path.join(__dirname,'p02_mtu.py'),remote+'/p02_mtu.py');uploaded.push(role);
   const run=async action=>JSON.parse((await checked(host,`python3 ${remote}/p02_mtu.py ${action}`)).stdout);
   const before=await run('snapshot '+role),unit='nyanpass-review-p02-mp-'+stamp+'-'+role;guards.push({host,unit});
   await checked(host,`systemd-run --quiet --collect --unit=${unit} --on-active=12s --timer-property=AccuracySec=100ms --property=RuntimeMaxSec=30 /usr/bin/python3 ${remote}/p02_mtu.py cleanup`);
   await run('setup '+role+' device');const configured=await run('profile 1280');
   const local=hosts[role],peer=hosts[role==='ingress'?'egress':'ingress'];
   const p=await checked(host,'python3 -',`import socket,json\na=[]\nfor bound in [False,True]:\n for matched in [False,True]:\n  for discover in [2,3]:\n   with socket.socket(socket.AF_INET,socket.SOCK_DGRAM) as s:\n    s.setsockopt(socket.IPPROTO_IP,10,discover)\n    port=(29190 if matched else 29191) if '${role}'=='egress' else 0\n    s.bind(('${local}' if bound else '0.0.0.0',port))\n    dst=29190 if matched else 29191\n    if '${role}'=='egress':dst=21000\n    try:n=s.sendto(b'X'*1400,('${peer}',dst));a.append({'bound':bound,'matched':matched,'discover':discover,'sent':n})\n    except OSError as e:a.append({'bound':bound,'matched':matched,'discover':discover,'errno':e.errno})\nprint(json.dumps(a))\n`);
   const sends=JSON.parse(p.stdout);for(const s of sends)assert(s.matched?s.errno===90:s.sent===1400,'Port-scoped actual UDP MTU isolation failed');rows.push({role,before,configured,sends});
  }
  const echoUnit='nyanpass-review-p02-mpe-'+stamp;guards.push({host:hosts.egress,unit:echoUnit,serviceOnly:true});
  const echo="import socket,time,struct,json,pathlib\ns=socket.socket(socket.AF_INET,socket.SOCK_DGRAM);s.setsockopt(socket.IPPROTO_IP,10,3);s.setsockopt(socket.IPPROTO_IP,8,1);s.bind(('0.0.0.0',29190));s.settimeout(.3);end=time.monotonic()+24;rows=[]\nwhile time.monotonic()<end:\n try:\n  p,anc,flags,a=s.recvmsg(65535,256);out=[]\n  for level,kind,data in anc:\n   if level==socket.IPPROTO_IP and kind==8:\n    idx,spec,dst=struct.unpack('=I4s4s',data);out.append((level,kind,struct.pack('=I4s4s',idx,dst,b'\\0'*4)));rows.append({'ifindex':idx,'size':len(p)})\n  s.sendmsg([p],out,0,a);pathlib.Path(__file__).with_name('small-echo-observations.json').write_text(json.dumps(rows))\n except socket.timeout:pass\n";
  await checked(hosts.egress,'python3 -',`import pathlib\npathlib.Path('${remote}/small_echo.py').write_text(${JSON.stringify(echo)})\n`);
  await checked(hosts.egress,`systemd-run --quiet --collect --unit=${echoUnit} --property=RuntimeMaxSec=25 /usr/bin/python3 ${remote}/small_echo.py`);
  const e=await checked(hosts.ingress,'python3 -',`import socket,json,os,time\na=[]\nwith socket.socket(socket.AF_INET,socket.SOCK_DGRAM) as s:\n s.setsockopt(socket.IPPROTO_IP,10,3);s.settimeout(1)\n for size in [64,1200,64,1200]:\n  p=os.urandom(size);t=time.monotonic();s.sendto(p,('192.168.0.206',29190));r,_=s.recvfrom(65535);assert r==p;a.append({'size':size,'rtt_ms':(time.monotonic()-t)*1000})\nprint(json.dumps({'passed':True,'rows':a}))\n`);
  const smallEcho=JSON.parse(e.stdout);assert(smallEcho.passed);const obs=JSON.parse((await checked(hosts.egress,'cat '+remote+'/small-echo-observations.json')).stdout);const egressRow=rows.find(x=>x.role==='egress');assert(obs.length===4&&obs.every(x=>x.ifindex===egressRow.configured.virtual_link[0].ifindex),'IP_PKTINFO did not retain test device');smallEcho.packet_info_observations=obs;
  await wait(13000);
  for(const row of rows){const r=await checked(hosts[row.role],`python3 ${remote}/p02_mtu.py snapshot ${row.role}`);const after=JSON.parse(r.stdout);assert(!after.virtual_link.length);assert.deepEqual(after.rules,row.before.rules);assert.deepEqual(after.table,row.before.table);assert.deepEqual(after.physical,row.before.physical);row.after=after;}
  save('P02-mtu-pilot-results',{passed:true,remote,selector:'iif lo + peer + protocol + dedicated port; IPvlan L2 actual device MTU; bound/unbound UDP DO and PROBE verified',smallEcho,rows});
  console.log(JSON.stringify({passed:true,actual_udp_isolation:true,automatic_rollback:true}));
 }catch(e){save('P02-mtu-pilot-results',{passed:false,remote,rows,error:e.message});throw e}
 finally{const errors=[];for(const role of uploaded){const r=await exec(hosts[role],`python3 ${remote}/p02_mtu.py cleanup`);if(r.code)errors.push(r.stderr)}for(const g of guards){for(const suffix of g.serviceOnly?['.service']:['.timer','.service']){const r=await exec(g.host,'systemctl stop '+g.unit+suffix);if(r.code){const x=await checked(g.host,'systemctl show '+g.unit+suffix+' -p LoadState -p ActiveState');if(!x.stdout.includes('LoadState=not-found')||!x.stdout.includes('ActiveState=inactive'))errors.push(r.stderr)}}}save('P02-mtu-pilot-cleanup',{cleaned:!errors.length,remote,errors});if(errors.length)throw Error(errors.join('; '))}
}
main().catch(e=>{console.error(e.message);process.exitCode=1});
