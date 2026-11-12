// Read-only guard: a completed iperf run is not sufficient if the NIC hung.
const {hosts,exec}=require('./infra');
const script=`import json,pathlib,subprocess,time,os
boot=pathlib.Path('/proc/sys/kernel/random/boot_id').read_text().strip()
pattern='(?i)Detected (Tx|Hardware) Unit Hang|NETDEV WATCHDOG|vmxnet3.*(tx hang|resetting|Hang detected)'
p=subprocess.run(['journalctl','-k','-b',boot.replace('-',''),'--no-pager','-g',pattern,'-o','json'],text=True,capture_output=True,timeout=15)
if p.returncode not in (0,1) or p.stderr.strip():raise RuntimeError('Kernel journal query failed or incomplete')
events=[]
for line in p.stdout.splitlines():
 j=json.loads(line)
 if j.get('_BOOT_ID')!=boot.replace('-',''):raise RuntimeError('Unexpected journal boot')
 events.append({'monotonic_us':int(j['__MONOTONIC_TIMESTAMP']),'cursor':j.get('__CURSOR'),'message':str(j.get('MESSAGE','')).split('\\n')[0]})
events.sort(key=lambda r:r['monotonic_us'])
interfaces=[]
for dev in pathlib.Path('/sys/class/net').iterdir():
 driver=dev/'device/driver'
 if not driver.exists():continue
 try:stats=subprocess.run(['ethtool','-S',dev.name],text=True,capture_output=True,timeout=5)
 except (OSError,subprocess.TimeoutExpired):stats=None
 counters={}
 if stats is not None and stats.returncode==0:
  for line in stats.stdout.splitlines():
   if ':' not in line:continue
   name,value=line.strip().split(':',1)
   if 'timeout' in name.lower() and value.strip().isdigit():counters[name]=int(value)
 interfaces.append({'name':dev.name,'driver':os.path.basename(os.path.realpath(driver)),'device':os.path.realpath(dev/'device'),'mac':(dev/'address').read_text().strip(),'mtu':int((dev/'mtu').read_text()),'tx_timeout_counters':counters,'ethtool_counters_available':stats is not None and stats.returncode==0})
print(json.dumps({'time_ms':int(time.time()*1000),'boot_id':boot,'kernel':subprocess.check_output(['uname','-r'],text=True).strip(),'event_count':len(events),'last_event_monotonic_us':events[-1]['monotonic_us'] if events else 0,'last_event_cursor':events[-1]['cursor'] if events else None,'recent_events':events[-3:],'interfaces':interfaces}))
`;
async function capture(){
 const rows=await Promise.allSettled(Object.entries(hosts).map(async([role,host])=>{
  const result=await exec(host,'python3 -',script);
  if(result.code!==0)throw Error('NIC health probe exited '+result.code);
  return {role,host,...JSON.parse(result.stdout)};
 }));
 return rows.map((result,index)=>result.status==='fulfilled'?result.value:{role:Object.keys(hosts)[index],unavailable:true,error:result.reason.message});
}
function profile(rows){return rows.map(r=>({role:r.role,kernel:r.kernel,interfaces:r.interfaces?.map(({name,driver,device,mac,mtu})=>({name,driver,device,mac,mtu})).sort((a,b)=>a.name.localeCompare(b.name))})).sort((a,b)=>a.role.localeCompare(b.role))}
function changes(before,after){
 const errors=[];
 for(const next of after){
  const prev=before.find(r=>r.role===next.role);
  if(!prev||prev.unavailable||next.unavailable){errors.push(next.role+': NIC health unavailable');continue}
  if(prev.boot_id!==next.boot_id)errors.push(next.role+': host rebooted');
  if(JSON.stringify(profile([prev]))!==JSON.stringify(profile([next])))errors.push(next.role+': NIC/kernel profile changed');
  if(next.event_count>prev.event_count||next.last_event_monotonic_us>prev.last_event_monotonic_us||next.last_event_cursor!==prev.last_event_cursor)errors.push(next.role+': new NIC hang/watchdog event or journal discontinuity');
  for(const dev of next.interfaces){const old=prev.interfaces.find(d=>d.name===dev.name);if(!old)continue;
   for(const [key,value]of Object.entries(dev.tx_timeout_counters))if(Number.isFinite(old.tx_timeout_counters[key])&&value>old.tx_timeout_counters[key])errors.push(next.role+': '+dev.name+' '+key+' increased');
  }
 }
 if(before.length!==after.length)errors.push('NIC health host count changed');
 return errors;
}
module.exports={capture,profile,changes};
