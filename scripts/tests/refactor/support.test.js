const test=require('node:test'),assert=require('node:assert/strict');
const {assessFixedRate}=require('./support');
test('receiver result cannot make insufficient offered input valid',()=>{
 const r=assessFixedRate([{version:'A',sender_mbps:820,receiver_mbps:815},{version:'B',sender_mbps:720,receiver_mbps:719}],1000);
 assert.equal(r.valid,false);assert(r.reasons.includes('offered-input-outside-declared-range'));
});
test('offered input must be comparable even when each point reaches 95 percent',()=>{
 const r=assessFixedRate([{version:'A',sender_mbps:960},{version:'B',sender_mbps:1000}],1000);
 assert.equal(r.valid,false);assert(r.reasons.includes('version-offered-input-differs'));
});
test('missing measurements remain invalid; matched bounded input is valid',()=>{
 assert.equal(assessFixedRate([],1000).valid,false);
 assert.equal(assessFixedRate([{version:'A',sender_mbps:999},{version:'B',sender_mbps:1000}],1000).valid,true);
});
