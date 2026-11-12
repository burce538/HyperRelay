"""Read a consistent test-owned accounting view, never alter the database."""
import decimal,json,pathlib,sqlite3,sys
p=pathlib.Path(sys.argv[1]);c=json.loads(p.read_text());mode=sys.argv[2] if len(sys.argv)>2 else 'snapshot'
ids=set(c['rule_ids']);assert ids and all(isinstance(i,int) and i>0 for i in ids)
db=sqlite3.connect('file:/opt/nyanpass/data/data.db?mode=ro',uri=True,timeout=10);db.execute('begin')
if mode=='cursor':print(json.dumps({'cutoff':db.execute('select coalesce(max(created_at),\'\') from traffic_inboxes where device_group_id=10').fetchone()[0]}));sys.exit(0)
rows=db.execute('select id,uid,traffic_used from forward_rules where uid=?',(c['user_id'],)).fetchall();assert {r[0] for r in rows}==ids
rule_bytes={str(i):n for i,uid,n in rows};assert all(uid==c['user_id'] for _,uid,_ in rows)
user_bytes=db.execute('select traffic_used from users where id=?',(c['user_id'],)).fetchone()[0]
ratios=dict(db.execute('select id,ratio from device_groups where id in (?,?)',(10,c['group_id'])))
rate=sum(decimal.Decimal(str(ratios[i] or 1)) for i in (10,c['group_id']))
applied={str(i):0 for i in ids};expected_user=0;pending=0;rejected=0;receipts=[]
for stream,seq,entries,is_applied,rej,digest in db.execute('select stream,sequence,entries,applied,rejected,digest from traffic_inboxes where device_group_id=10 and created_at>=?',(c['cutoff'],)):
 selected=[e for e in json.loads(entries) if e['RuleID'] in ids]
 if not selected:continue
 rejected+=sum(i in ids for i in json.loads(rej or '[]'))
 if is_applied:
  for e in selected:applied[str(e['RuleID'])]+=e['Bytes'];expected_user+=int(decimal.Decimal(e['Bytes'])*rate)
 else:pending+=1
 if mode=='full' or mode=='receipt' and stream==sys.argv[3] and seq==int(sys.argv[4]):receipts.append({'stream':stream,'sequence':seq,'applied':bool(is_applied),'entries':[{'rule_id':e['RuleID'],'bytes':e['Bytes']} for e in selected],'digest':digest})
watermarks={stream:through for stream,through in db.execute('select stream,through from traffic_streams where device_group_id=10')}
expected_from_rules=sum(int(decimal.Decimal(n)*rate) for n in rule_bytes.values())
print(json.dumps({'watermarks':watermarks,'expected_user_from_rules':expected_from_rules,'inbox_compaction':True,'rule_bytes':rule_bytes,'user_bytes':user_bytes,'applied_totals':applied,'expected_user_from_receipts':expected_user,'pending_batches':pending,'rejected':rejected,'receipts':receipts,'rate':str(rate)}))
