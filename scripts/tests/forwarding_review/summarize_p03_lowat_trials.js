const fs=require('fs'),path=require('path'),assert=require('assert/strict');const {root,save}=require('./infra');
const d=path.join(root,'docs/benchmarks/2026-10-27/forwarding-review'),read=n=>JSON.parse(fs.readFileSync(path.join(d,n+'.json')));
assert(read('P03-stage-tool-validation').passed);
const order=['trace-stages','trace-stages-lowat','trace-stages-lowat256','trace-stages-repeat','trace-stages-lowat-repeat'];
const rows=order.map(mode=>{const x=read('P03-tcp-'+mode+'-stage-summary'),r=read('P03-tcp-'+mode+'-results'),own=x.slots.find(s=>s.same_bulk_transport);assert(x.passed&&r.passed&&r.base===x.base&&x.requests.every(q=>q.pool===x.bulk_pool));
 const bad=x.requests.filter(q=>!q.client_passed);assert(bad.every(q=>q.same_bulk_transport),'Failure not on the bulk transport');
 return{mode,base:x.base,threshold:mode.includes('lowat256')?262144:mode.includes('lowat')?65536:0,receiver_mbps:x.receiver_mbps,
  load:x.load,all_requests:x.requests.length,all_request_failures:bad.length,bulk_slot:x.bulk_slot,
  same_slot_response_ms:own.client_response_ms,same_slot_node_ready_ms:own.node_ready_ms,same_slot_challenge_read_ms:own.challenge_read_ms,same_slot_ack_read_ms:own.dial_ack_read_ms,
  max_notsent:own.max_notsent,max_send_q:own.max_send_q,failed_requests:bad};});
const range=a=>{const v=[...a].sort((a,b)=>a-b),k=Math.floor(v.length/2);return{min:v[0],max:v.at(-1),median:v.length%2?v[k]:(v[k-1]+v[k])/2}};
const groups=[0,65536,262144].map(threshold=>{const xs=rows.filter(x=>x.threshold===threshold);return{threshold,runs:xs.length,receiver_mbps:range(xs.map(x=>x.receiver_mbps)),load_success:xs.reduce((n,x)=>n+x.load.tcp_successes,0),load_attempts:xs.reduce((n,x)=>n+x.load.tcp_requests,0),
 p99_of_each_run_ms:range(xs.map(x=>x.load.tcp_response_ms.p99)),peak_sampled_notsent:Math.max(...xs.map(x=>x.max_notsent))}});
assert.equal(groups[0].load_attempts,80);assert.equal(groups[1].load_attempts,80);assert.equal(groups[1].load_success,80);assert(groups[1].p99_of_each_run_ms.max<groups[0].p99_of_each_run_ms.min);
const proof={passed:true,rows,groups,selected_threshold:65536,scope:'Five sequential diagnostic runs, no randomization; 2 baseline, 2 at 64KiB, one rejected 256KiB. Run p99 values are not pooled packet quantiles. Descriptive centers are not significance tests.',
 selection:'64KiB repeatedly reduced same-slot wait and avoided sampled request timeouts; throughput falls within the observed baseline range. No claim of zero cost or universal SLA.'};
save('P03-lowat-trials-summary',proof);console.log(JSON.stringify({passed:true,groups,selected_threshold:65536}));
