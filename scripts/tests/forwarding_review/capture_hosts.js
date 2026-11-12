const path=require('path');
const {hosts,exec,upload,save}=require('./infra');
async function capture(task,phase){
 if(!/^[A-Z][0-9]{2}$/.test(task)||!/^[a-z0-9_-]+$/.test(phase))throw Error('Invalid label');
 const results=await Promise.allSettled(Object.entries(hosts).map(async([role,host])=>{
  await upload(host,path.join(__dirname,'host_snapshot.py'),'/tmp/nyanpass-review-host-snapshot.py');
  const r=await exec(host,'python3 /tmp/nyanpass-review-host-snapshot.py');
  if(r.code!==0)throw Error(role+': '+r.stderr);
  return {role,host,...JSON.parse(r.stdout)};
 }));
 const rows=[];for(const r of results){if(r.status!=='fulfilled')throw r.reason;rows.push(r.value)}
 save(task+'-'+phase+'-hosts',rows);return rows;
}
module.exports={capture};
if(require.main===module)capture(process.argv[2],process.argv[3]).then(rows=>console.log(JSON.stringify({hosts:rows.length}))).catch(e=>{console.error(e.message);process.exitCode=1});
