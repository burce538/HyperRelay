const path=require('path');
const crypto=require('crypto');
const {hosts,exec,upload,save}=require('./infra');
const {checked}=require('./deploy');
const {login,request}=require('./api');
const delay=ms=>new Promise(resolve=>setTimeout(resolve,ms));

async function main(){
  let token,original,rule,changed=false;
  try{
    token=await login();
    const groups=await request(token,'GET','/admin/devicegroup');
    const group=groups.find(g=>g.id===20);
    original=group.config;
    const config=JSON.parse(original||'{}');
    const backup='/opt/nyanpass/review-backups/F02/outbound-config-before.json';
    await checked(hosts.master,'mkdir -p /opt/nyanpass/review-backups/F02');
    await checked(hosts.master,`python3 -c 'import os,json,sys; p="${backup}"; value=json.load(sys.stdin); fd=os.open(p,os.O_WRONLY|os.O_CREAT|os.O_EXCL,0o600) if not os.path.exists(p) else None; f=os.fdopen(fd,"w") if fd is not None else None; json.dump(value,f) if f else None; f.close() if f else None'`,JSON.stringify({group_id:20,config:original}));
    await upload(hosts.target,path.join(__dirname,'tcp_echo_server.py'),'/opt/nyanpass/review-tests/tcp_echo_server.py');
    await checked(hosts.target,'systemd-run --quiet --collect --unit=nyanpass-review-tcp-echo --property=RuntimeMaxSec=180 /usr/bin/python3 /opt/nyanpass/review-tests/tcp_echo_server.py');
    config.outbound_type='http';config.outbound_config='http://127.0.0.1:9';
    await request(token,'POST','/admin/devicegroup/20',{config:JSON.stringify(config)});changed=true;
    rule=await request(token,'POST','/user/forward',{name:'review_F02_before_route',device_group_in:10,device_group_out:20,listen_port:19181,target_host:hosts.target,target_port:53533,protocol:'tcp',tunnel_type:'tls_simple'});
    await delay(1000);
    const result=await exec(hosts.client,'python3 -',`import socket,json
with socket.create_connection(('192.168.0.235',19181),timeout=3) as c:
 c.sendall(b'proxy-probe')
 received=c.recv(64)
 print(json.dumps({'dead_proxy_configured':True,'unexpected_direct_echo':received==b'proxy-probe'}))
`);
    save('F02-before-bypass',result);
    console.log(result.stdout);
  }finally{
    const errors=[];
    if(changed)try{await request(token,'POST','/admin/devicegroup/20',{config:original})}catch(error){errors.push(error.message)}
    if(rule)try{await request(token,'DELETE','/user/forward/'+rule.id)}catch(error){errors.push(error.message)}
    if(token){
      try{const group=(await request(token,'GET','/admin/devicegroup')).find(g=>g.id===20);if(group.config!==original)errors.push('Original egress config was not restored')}catch(error){errors.push(error.message)}
      await request(token,'POST','/auth/logout');
    }
    await exec(hosts.target,'systemctl stop nyanpass-review-tcp-echo');
    save('F02-before-cleanup',{restored:errors.length===0,originalConfigSHA256:original&&crypto.createHash('sha256').update(original).digest('hex'),errors});
    if(errors.length)throw new Error(errors.join('; '));
  }
}
main().catch(error=>{console.error(error.message);process.exitCode=1});
