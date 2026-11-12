const fs=require('fs'),path=require('path'),zlib=require('zlib'),readline=require('readline'),assert=require('assert/strict');
const {root,save}=require('./infra');
async function main(){
 const mode=process.argv[2]||'pilot';assert(['pilot','full'].includes(mode));
 const prefix='P04-soak'+(mode==='pilot'?'-pilot':''),dir=path.join(root,'docs/benchmarks/2026-10-27/forwarding-review');
 const read=n=>JSON.parse(fs.readFileSync(path.join(dir,prefix+'-'+n+'.json')));
 const r=read('results'),c=read('cleanup'),a=read('final-audit');assert(r.passed&&r.business_checks_passed&&c.cleaned&&a.passed&&c.base===r.base&&a.base===r.base);
 const client=JSON.parse(fs.readFileSync(path.join(r.base,'result.json')));assert.deepEqual(client,r.client);
 const counts=r.config.protocols.map(()=>({sent:0,received:0,send_errors:0,recv_errors:0,corrupt:0,duplicate:0}));
 const keys=['','sent','received','send_errors','recv_errors','corrupt','duplicate'];let records=0,carry=Buffer.alloc(0);
 for await(const part of fs.createReadStream(path.join(r.base,'udp-events.bin.gz')).pipe(zlib.createGunzip())){
  const data=Buffer.concat([carry,part]),limit=data.length-data.length%28;
  for(let i=0;i<limit;i+=28){const type=data[i],proto=data[i+1],flow=data.readUInt16LE(i+2);assert(type>=1&&type<=6&&proto<counts.length&&flow<r.config.udp_total_sources&&Math.floor(flow/r.config.udp_sources_per_protocol)===proto);counts[proto][keys[type]]++;records++}
  carry=data.subarray(limit);
 }
 assert(!carry.length);
 for(const [i,p]of r.config.protocols.entries())for(const [k,v]of Object.entries(counts[i]))assert.equal(v,client.udp[p.name][k],p.name+' '+k);
 const tcp=Object.fromEntries(r.config.protocols.map(p=>[p.name,{attempts:0,success:0,errors:0,bytes_written:0,bytes_received:0}]));
 let tcpRecords=0;const lines=readline.createInterface({input:fs.createReadStream(path.join(r.base,'tcp-events.jsonl.gz')).pipe(zlib.createGunzip()),crlfDelay:Infinity});
 for await(const line of lines){const x=JSON.parse(line),s=tcp[x.proto];assert(s&&x.end_ns>=x.start_ns);s.attempts++;s[x.success?'success':'errors']++;s.bytes_written+=x.bytes_written;s.bytes_received+=x.bytes_received;tcpRecords++}
 for(const [name,counts]of Object.entries(tcp))for(const [k,v]of Object.entries(counts))assert.equal(v,client.tcp[name][k],name+' '+k);
 assert(!client.clock_discontinuities.length&&client.execution_passed&&!client.cancelled&&client.elapsed_seconds>=r.duration_seconds);
 const proof={passed:true,base:r.base,mode,udp_records:records,tcp_records:tcpRecords,raw_totals_match:true};save(prefix+'-artifact-validation',proof);console.log(JSON.stringify(proof));
}
main().catch(e=>{console.error(e.message);process.exitCode=1});
