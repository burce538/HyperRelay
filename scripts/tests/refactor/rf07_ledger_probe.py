"""Read-only ownership/sequence audit. Never export tokens, argv or journal data."""
import hashlib,json,pathlib,sqlite3,sys
digest=lambda b:hashlib.sha256(b).hexdigest()
if sys.argv[1]=='master':
    c=sqlite3.connect('file:/opt/nyanpass/data/data.db?mode=ro',uri=True,timeout=10)
    owner=c.execute('select value from kvs where key=?',('traffic-owner-v1',)).fetchone()
    assert owner and len(owner[0])==32
    rows=[{'group':g,'stream_hash':digest(s.encode()),'through':n} for g,s,n in c.execute('select device_group_id,stream,through from traffic_streams where device_group_id in (10,20,30) order by device_group_id,stream')]
    c.close()
    print(json.dumps({'owner_hash':digest(owner[0].encode()),'streams':rows}))
else:
    entries=[]
    for p in pathlib.Path('/var/lib/nyanpass/state').glob('*/traffic.json'):
        state=json.loads(p.read_text()); side=p.with_name('traffic.owner.json');owner=json.loads(side.read_text())
        assert owner['version']==1 and owner['node'] in (10,20,30)
        entries.append({'group':owner['node'],'namespace_hash':digest(p.parent.name.encode()),'stream_hash':digest(state['stream'].encode()),'owner_hash':digest(owner['master'].encode()),'sidecar_sha256':digest(side.read_bytes()),'sequence':state['sequence'],'pending':bool(state.get('pending')),'backlog':bool(state.get('backlog'))})
    assert entries
    print(json.dumps({'entries':entries}))
