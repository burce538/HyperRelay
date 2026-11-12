"""Read-only lab snapshot: never emit configuration contents or process arguments."""
import hashlib,json,pathlib,sqlite3,subprocess,sys

role=sys.argv[1]
assert role in ('master','ingress','egress','target','client')
def command(args):
    return subprocess.check_output(args,text=True,timeout=15).strip()
def digest(value):
    return hashlib.sha256(json.dumps(value,sort_keys=True,separators=(',',':')).encode()).hexdigest()
def file_sha(p):
    h=hashlib.sha256()
    with open(p,'rb') as f:
        for data in iter(lambda:f.read(1024*1024),b''):h.update(data)
    return h.hexdigest()
result={'role':role,'kernel':command(['uname','-r']),'boot_id':pathlib.Path('/proc/sys/kernel/random/boot_id').read_text().strip()}
if role!='client':
    if role=='master':
        pid=command(['docker','inspect','--format','{{.State.Pid}}','nyanpass-master'])
        result['active']=command(['docker','inspect','--format','{{.State.Running}}','nyanpass-master'])=='true'
    else:
        service='nyanpass-backup' if role=='target' else 'nyanpass-node'
        pid=command(['systemctl','show',service,'-p','MainPID','--value'])
        result['active']=command(['systemctl','is-active',service])=='active'
    assert int(pid)>1
    result.update(pid=int(pid),sha256=file_sha('/proc/'+pid+'/exe'))
result['running_review_units']=command(['systemctl','list-units','--all','--state=running','--no-legend','--no-pager','nyanpass-review-*']).splitlines()
result['review_firewall_tables']=[s for s in command(['nft','list','tables']).splitlines() if 'review' in s.lower()]
result['journal_watermarks']=[]
for p in pathlib.Path('/var/lib/nyanpass/state').glob('*/traffic.json'):
    j=json.loads(p.read_text());pending=j.get('pending') or {}
    result['journal_watermarks'].append({'namespace_hash':hashlib.sha256(p.parent.name.encode()).hexdigest(),'sequence':j.get('sequence'),'pending_bytes':sum(x['bytes'] for x in pending.get('stats',[])),'backlog_bytes':sum(j.get('backlog',{}).values())})
if role=='master':
    c=sqlite3.connect('file:/opt/nyanpass/data/data.db?mode=ro',uri=True,timeout=10)
    c.execute('pragma query_only=on')
    rules=c.execute('select id,name,uid,paused,listen_port,device_group_in,device_group_out,config from forward_rules order by id').fetchall()
    groups=c.execute('select id,name,config from device_groups order by id').fetchall()
    result['database']={'rules_hash':digest(rules),'groups_hash':digest(groups),'rules':[{'id':r[0],'paused':bool(r[3]),'listen_port':r[4],'ingress_group':r[5],'egress_group':r[6],'definition_hash':digest(r)} for r in rules],'groups':[{'id':r[0],'definition_hash':digest(r)} for r in groups],'review_users':c.execute("select count(*) from users where username like 'review_%'").fetchone()[0],'review_rules':c.execute("select count(*) from forward_rules where name like 'review_%'").fetchone()[0],'pending_inbox':c.execute('select count(*) from traffic_inboxes where applied=0').fetchone()[0],'schema_hash':digest(c.execute("select type,name,sql from sqlite_master where name not like 'sqlite_%' order by type,name").fetchall())}
    c.close()
print(json.dumps(result))
