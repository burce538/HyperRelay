"""Only the eight independent P07 known-byte rules."""
import json,socket,sys
c=json.load(sys.stdin);rows=[]
for item in c['rules']:
 payload=bytes([item['port']%251])*(65536 if item['kind']=='tcp' else 1200)
 with socket.socket(socket.AF_INET,socket.SOCK_STREAM if item['kind']=='tcp' else socket.SOCK_DGRAM) as s:
  s.settimeout(8);s.connect((c['host'],item['port']))
  for _ in range(1 if item['kind']=='tcp' else 5):
   s.sendall(payload);got=bytearray()
   while len(got)<len(payload):
    b=s.recv(len(payload)-len(got));assert b;got.extend(b)
   assert bytes(got)==payload
 rows.append({'rule_id':item['id'],'forwarded_bytes':len(payload)*2*(1 if item['kind']=='tcp' else 5)})
print(json.dumps({'passed':True,'rows':rows}))
