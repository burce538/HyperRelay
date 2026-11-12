"""Restore only this benchmark's API objects; never restore database/journal."""
import json,pathlib,re,sys,time,urllib.request
p=pathlib.Path(sys.argv[1]).resolve()
assert p.parent.parent.parent==pathlib.Path('/opt/nyanpass/review-tests') and p.parent.parent.name=='HP06'
assert re.fullmatch(r'[0-9TZ-]+-[0-9a-f]{6}',p.parent.name) and p.stat().st_mode&0o077==0
c=json.loads(p.read_text());assert c['purpose']=='external-relays-benchmark'
def api(method,path,body=None):
    req=urllib.request.Request('http://127.0.0.1:18888/api/v1'+path,data=None if body is None else json.dumps(body).encode(),method=method,headers={'Authorization':'Bearer '+c['token'],'Content-Type':'application/json'})
    with urllib.request.urlopen(req,timeout=15) as r:value=json.load(r)
    if value['code']!=0:raise RuntimeError('Owned benchmark API cleanup failed: '+path)
    return value.get('data')
errors=[]
for rule in c['rules']:
    try:api('POST','/user/forward/'+str(rule),{'paused':True})
    except Exception:pass
if c['rules']:time.sleep(5)
for rule in c['rules']:
    try:api('DELETE','/user/forward/'+str(rule))
    except Exception:errors.append('rule '+str(rule)+' cleanup failed')
groups=api('GET','/admin/devicegroup')
for item in c['groups']:
    current=next(g for g in groups if g['id']==item['id']).get('config') or ''
    if current not in (item['original'],item['candidate']):errors.append('group config changed externally');continue
    try:api('POST','/admin/devicegroup/'+str(item['id']),{'config':item['original']})
    except Exception:errors.append('group restore failed')
if c.get('user_id'):
    try:api('DELETE','/admin/user',{'ids':[c['user_id']]})
    except Exception:errors.append('user cleanup failed')
if not errors:api('POST','/auth/logout')
assert not errors,'; '.join(errors)
print(json.dumps({'cleaned':True,'groups_restored':len(c['groups']),'rules_deleted':len(c['rules']),'database_restored':False,'journal_restored':False}))
