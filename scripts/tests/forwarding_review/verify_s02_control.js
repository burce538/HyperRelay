const path=require('path'),fs=require('fs'),cp=require('child_process');
const {root,hosts,exec,upload,save}=require('./infra');
const {checked}=require('./deploy');
const {login,request}=require('./api');
async function main(){
 let token,group;
 try{
  token=await login();group=await request(token,'PUT','/admin/devicegroup',{name:'review_S02_control_'+Date.now(),type:'agent',config:'{}'});
  const binary=path.join(root,'release/bin/review/S02/s02-control-probe');fs.mkdirSync(path.dirname(binary),{recursive:true});cp.execFileSync('go',['build','-o',binary,path.join(__dirname,'s02_control_probe.go')],{cwd:root,env:{...process.env,GOOS:'linux',GOARCH:'amd64',CGO_ENABLED:'0'},stdio:'inherit'});
  await checked(hosts.client,'mkdir -p /opt/nyanpass/review-tests/S02');await upload(hosts.client,binary,'/opt/nyanpass/review-tests/S02/s02-control-probe');await checked(hosts.client,'chmod +x /opt/nyanpass/review-tests/S02/s02-control-probe');
  const r=await exec(hosts.client,'/opt/nyanpass/review-tests/S02/s02-control-probe',JSON.stringify({Master:'http://'+hosts.master+':18888',Admin:token,Token:group.token,Group:group.id}));
  save('S02-control-token-revocation',r);console.log(r.stdout);if(r.code!==0)throw new Error('Control credential reset did not revoke existing session');
 }finally{
  const errors=[];if(group)try{await request(token,'DELETE','/admin/devicegroup',{ids:[group.id]})}catch(e){errors.push(e.message)}
  if(token)try{await request(token,'POST','/auth/logout')}catch(e){errors.push(e.message)}
  save('S02-control-probe-cleanup',{removed:errors.length===0,errors,scope:'Temporary control-only principal on existing VM4; no tunnel server or persistent agent, existing three node tokens unchanged'});if(errors.length)throw new Error(errors.join('; '));
 }
}
main().catch(e=>{console.error(e.message);process.exitCode=1});
