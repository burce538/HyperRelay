const fs=require('fs'),path=require('path'),crypto=require('crypto'),cp=require('child_process'),net=require('net');
const {root,hosts,exec,save}=require('./infra');
const {checked}=require('./deploy');
const vmrun='C:\\Program Files (x86)\\VMware\\VMware Workstation\\vmrun.exe';
const vmRoot='D:\\Virtual Machines';
const delay=ms=>new Promise(r=>setTimeout(r,ms));
const sha=data=>crypto.createHash('sha256').update(data).digest('hex');
function control(args){return cp.execFileSync(vmrun,['-T','ws',...args],{encoding:'utf8',timeout:60000,windowsHide:true}).trim()}
function running(vmx){return control(['list']).split(/\r?\n/).slice(1).some(p=>path.resolve(p)===vmx)}
async function reachable(host){return new Promise(resolve=>{const s=net.connect(22,host);s.setTimeout(1500);s.once('connect',()=>{s.destroy();resolve(true)});s.once('timeout',()=>{s.destroy();resolve(false)});s.once('error',()=>resolve(false))})}
async function main(){
 const role=process.argv[2];if(!['client','ingress','egress','target'].includes(role))throw Error('Expected an original lab role');
 const host=hosts[role],stamp=String(Date.now()),record={role,host,started_at:new Date().toISOString(),stages:[],passed:false};
 const stage=(name,details={})=>{record.stages.push({name,time:new Date().toISOString(),...details});save('P01-nic-migration-'+role,record);console.log(JSON.stringify({role,stage:name,...details}))};
 let vmx,backupFile,changed=false,wasStopped=false;
 try{
  const pre=await checked(host,'python3 -',`import pathlib,subprocess,json,os\np=pathlib.Path('/sys/class/net/ens32');driver=os.path.basename(os.path.realpath(p/'device/driver'))\nassert driver=='e1000',driver\nsubprocess.run(['modinfo','vmxnet3'],check=True,stdout=subprocess.DEVNULL)\nassert subprocess.check_output(['systemctl','is-active','open-vm-tools'],text=True).strip()=='active'\nprocs=[]\nfor q in pathlib.Path('/proc').iterdir():\n if q.name.isdigit():\n  try:\n   if (q/'comm').read_text().strip()=='iperf3':procs.append({'pid':int(q.name),'args':(q/'cmdline').read_bytes().decode().strip('\\0').split('\\0'),'exe':os.readlink(q/'exe')})\n  except (OSError,UnicodeError):pass\nprint(json.dumps({'boot_id':pathlib.Path('/proc/sys/kernel/random/boot_id').read_text().strip(),'mac':(p/'address').read_text().strip(),'mtu':int((p/'mtu').read_text()),'driver':driver,'iperf':procs}))\n`);
  const before=JSON.parse(pre.stdout);record.before={...before,iperf:before.iperf.map(p=>({pid:p.pid,exe:p.exe,args_sha256:sha(JSON.stringify(p.args))}))};
  if(role==='target'&&before.iperf.length&&(before.iperf.length!==1||JSON.stringify(before.iperf[0].args)!==JSON.stringify(['iperf3','-s','-D'])||before.iperf[0].exe!=='/usr/bin/iperf3'))throw Error('Original target iperf startup differs; inspect before shutting down');
  const list=control(['list']).split(/\r?\n/).slice(1).map(p=>path.resolve(p));
  const candidates=list.filter(p=>p.startsWith(path.resolve(vmRoot)+path.sep)).filter(p=>{const text=fs.readFileSync(p,'utf8');return text.match(/^ethernet0\.address\s*=\s*"([^"\r\n]+)"/m)?.[1].toLowerCase()===before.mac});
  if(candidates.length!==1)throw Error('MAC did not uniquely identify one running original VM');vmx=fs.realpathSync(candidates[0]);
  if(!vmx.startsWith(fs.realpathSync(vmRoot)+path.sep))throw Error('VM path outside original lab root');record.vmx=vmx;
  if(control(['checkToolsState',vmx])!=='running')throw Error('VMware Tools control unavailable');
  const backup=path.join(path.dirname(vmx),'review-backups','P01-vmxnet3-'+stamp);fs.mkdirSync(backup,{recursive:true});record.host_backup_dir=backup;fs.copyFileSync(vmx,path.join(backup,'before-shutdown.vmx'));
  const guestBackup='/opt/nyanpass/review-backups/P01-vmxnet3/'+stamp;record.guest_backup_dir=guestBackup;
  await checked(host,'python3 -',`import pathlib,json,os,hashlib\nb=pathlib.Path('${guestBackup}');b.mkdir(parents=True,exist_ok=False);os.chmod(b,0o700)\np=pathlib.Path('/etc/systemd/network/10-review-p01-labnic.link');old=p.read_text() if p.exists() else None\nif old is not None and not old.startswith('# nyanpass-review-P01-vmxnet3:'):raise RuntimeError('Unrelated link configuration')\nf=b/'network-before.json';f.write_text(json.dumps({'link_path':str(p),'link_content':old,'interfaces':pathlib.Path('/etc/network/interfaces').read_text()}));os.chmod(f,0o600)\np.parent.mkdir(parents=True,exist_ok=True);p.write_text('# nyanpass-review-P01-vmxnet3: preserve original lab name\\n[Match]\\nMACAddress=${before.mac}\\n\\n[Link]\\nNamePolicy=\\nName=ens32\\n');os.chmod(p,0o644)\n`);
  stage('backed-up-and-name-pinned',{vmx,backup});
  // Only shut down this MAC-identified original VM, through its existing Tools.
  control(['stop',vmx,'soft']);wasStopped=true;
  if(running(vmx))throw Error('VM remained running after soft shutdown');await delay(1000);
  const original=fs.readFileSync(vmx);backupFile=path.join(backup,'stopped-original.vmx');fs.writeFileSync(backupFile,original);
  const text=original.toString('utf8');const matches=text.match(/^ethernet0\.virtualDev\s*=\s*"e1000"\s*$/gm)||[];if(matches.length!==1)throw Error('Expected exactly one e1000 ethernet0 device');
  const next=text.replace(/^(ethernet0\.virtualDev\s*=\s*)"e1000"/m,'$1"vmxnet3"');if(next.replace(/^(ethernet0\.virtualDev\s*=\s*)"vmxnet3"/m,'$1"e1000"')!==text)throw Error('Unexpected VMX edit');
  record.original_vmx_sha256=sha(original);record.modified_vmx_sha256=sha(Buffer.from(next));fs.writeFileSync(vmx,next,'utf8');changed=true;
  stage('powered-off-and-adapter-updated');control(['start',vmx,'nogui']);wasStopped=false;stage('original-vm-started');
  const end=Date.now()+150000;let after,lastError;
  while(Date.now()<end){if(await reachable(host)){try{const r=await checked(host,'python3 -',`import pathlib,os,json,subprocess\np=pathlib.Path('/sys/class/net/ens32')\nprint(json.dumps({'boot_id':pathlib.Path('/proc/sys/kernel/random/boot_id').read_text().strip(),'driver':os.path.basename(os.path.realpath(p/'device/driver')),'mac':(p/'address').read_text().strip(),'mtu':int((p/'mtu').read_text()),'addresses':json.loads(subprocess.check_output(['ip','-j','address','show','ens32'],text=True)),'kernel':subprocess.check_output(['uname','-r'],text=True).strip()}))\n`);after=JSON.parse(r.stdout);break}catch(e){lastError=e.message}}await delay(2000)}
  if(!after)throw Error('Original IP did not return: '+(lastError||'SSH unavailable'));
  if(after.driver!=='vmxnet3'||after.mac!==before.mac||after.mtu!==before.mtu||after.boot_id===before.boot_id||!after.addresses.some(a=>a.addr_info.some(i=>i.local===host)))throw Error('Post-migration identity/driver check failed');
  record.after=after;
  if(role==='target'&&before.iperf.length){
   if(before.iperf.length!==1||JSON.stringify(before.iperf[0].args)!==JSON.stringify(['iperf3','-s','-D'])||before.iperf[0].exe!=='/usr/bin/iperf3')throw Error('Original target iperf startup differs; inspect before restoring');
   const r=await checked(host,'python3 -',`import pathlib,subprocess,json\nps=[p for p in pathlib.Path('/proc').iterdir() if p.name.isdigit() and (p/'comm').exists() and (p/'comm').read_text().strip()=='iperf3']\nrestored=False\nif not ps:\n subprocess.run(['/usr/bin/iperf3','-s','-D'],check=True);restored=True\nprint(json.dumps({'original_iperf_restored':restored}))\n`);record.iperf=JSON.parse(r.stdout);
  }
  record.passed=true;stage('verified-original-identity-and-new-driver');
 }catch(e){record.error=e.message;stage('failed',{error:e.message});
  if(changed&&backupFile){try{if(running(vmx)){control(['stop',vmx,'soft']);wasStopped=true}if(running(vmx))throw Error('Cannot roll back a running VM');fs.copyFileSync(backupFile,vmx);control(['start',vmx,'nogui']);wasStopped=false;record.rollback={vmx_restored:true,original_vm_started:true};stage('rolled-back-vmx')}catch(rollback){record.rollback={error:rollback.message};stage('rollback-needs-attention',{error:rollback.message})}}
  else if(wasStopped&&vmx){try{control(['start',vmx,'nogui']);wasStopped=false;stage('original-vm-restarted-without-vmx-change')}catch(start){record.restart_error=start.message}}
  throw e;
 }finally{record.finished_at=new Date().toISOString();save('P01-nic-migration-'+role,record)}
}
main().catch(e=>{console.error(e.message);process.exitCode=1});
