const {hosts,exec}=require('./infra');
const {checked}=require('./deploy');
const delay=ms=>new Promise(r=>setTimeout(r,ms));
async function settleTraffic(ids){
 if(!ids.length)return;if(ids.some(id=>!Number.isSafeInteger(id)||id<1))throw new Error('Invalid traffic settlement IDs');
 await delay(4000);const until=Date.now()+25000;
 while(true){
  const rows=await Promise.all([
   checked(hosts.ingress,'python3 -',`import pathlib,json\nids=set(${JSON.stringify(ids)});pending=0\nfor path in pathlib.Path('/var/lib/nyanpass/state').glob('*/traffic.json'):\n value=json.loads(path.read_text());p=value.get('pending');pending+=sum(e['bytes'] for e in p['stats'] if e['rule_id'] in ids) if p else 0;pending+=sum(n for key,n in value.get('backlog',{}).items() if int(key) in ids)\nprint(pending)\n`),
   checked(hosts.master,'python3 -',`import sqlite3,json\nids=set(${JSON.stringify(ids)});c=sqlite3.connect('/opt/nyanpass/data/data.db',timeout=10)\nprint(sum(e['Bytes'] for row in c.execute('select entries from traffic_inboxes where applied=0') for e in json.loads(row[0]) if e['RuleID'] in ids))\n`)
  ]);
  if(rows.every(r=>Number(r.stdout.trim())===0))return;
  if(Date.now()>until)throw new Error('Traffic did not settle before temporary rule cleanup');await delay(500);
 }
}
module.exports={settleTraffic};
