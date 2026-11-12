const test=require('node:test'),assert=require('assert/strict'),fs=require('fs'),os=require('os'),path=require('path'),zlib=require('zlib'),metrics=require('./hp06_load_metrics');
async function sample(dropStable=false,slow=false){
 const folder=fs.mkdtempSync(path.join(os.tmpdir(),'nyanpass-hp06-metrics-')),start=1e12,events=[{name:'restart',phase:'requested',monotonic_ns:start+20e9},{name:'restart',phase:'command_completed',monotonic_ns:start+22e9}],binary=[],tcp=[];
 const packet=(kind,seq,now,sent)=>{const b=Buffer.alloc(28);b[0]=kind;b.writeUInt32LE(seq,4);b.writeBigUInt64LE(BigInt(Math.round(now)),8);b.writeBigUInt64LE(BigInt(Math.round(sent)),16);b.writeUInt32LE(1200,24);binary.push(b)};
 for(let i=0;i<600;i++){const sent=start+i*1e8;packet(1,i,sent,sent);if(i>=200&&i<220||dropStable&&i===450)continue;packet(2,i,sent+(slow?200e6:2e6),sent)}
 for(let i=0;i<60;i++)tcp.push({proto:'tls_simple',flow:1,start_ns:start+i*1e9,end_ns:start+i*1e9+3e6,success:!(i>=20&&i<22)});
 fs.writeFileSync(path.join(folder,'udp-events.bin.gz'),zlib.gzipSync(Buffer.concat(binary)));fs.writeFileSync(path.join(folder,'tcp-events.jsonl.gz'),zlib.gzipSync(tcp.map(x=>JSON.stringify(x)).join('\n')));
 const client={start_monotonic_ns:start,planned_send_seconds:60,udp:{tls_simple:{sent:600,corrupt:0}},tcp:{tls_simple:{corrupt:0}},udp_flows:[{id:0,schedule_skips:0}],tcp_flows:[{id:1,schedule_skips:0}],execution_passed:true};
 try{return await metrics(folder,client,events)}finally{for(const n of ['udp-events.bin.gz','tcp-events.jsonl.gz'])fs.unlinkSync(path.join(folder,n));fs.rmdirSync(folder)}
}
test('fault losses remain recorded while stable traffic and all-flow recovery are verified',async()=>{const r=await sample();assert(r.quality_passed&&r.recovery_passed&&r.input_valid);assert.equal(r.protocols[0].udp_missing,0);assert.equal(r.protocols[0].tcp_failed,0);assert.equal(r.protocols[0].udp_p99_upper_ms,2);assert.equal(r.recoveries[0].flows_recovered,2)});
test('one unreplied stable packet fails the quality gate',async()=>{const r=await sample(true);assert(!r.quality_passed);assert.equal(r.protocols[0].udp_missing,1)});
test('over-100ms p99 is unavailable above threshold, never zero or a pass',async()=>{const r=await sample(false,true);assert(!r.quality_passed);assert.equal(r.protocols[0].udp_p99_upper_ms,null)});
