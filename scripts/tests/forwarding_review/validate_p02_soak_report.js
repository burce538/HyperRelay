const fs=require('fs'),path=require('path'),assert=require('assert/strict');
const {root,save}=require('./infra');
const dir=path.join(root,'docs/benchmarks/2026-10-27/forwarding-review'),read=n=>JSON.parse(fs.readFileSync(path.join(dir,n+'.json')));
const s=read('P02-soak-summary'),r=read('P02-soak-results'),c=read('P02-soak-cleanup'),a=read('P02-soak-final-audit'),cpu=read('P02-soak-cpu-accounting-note');
assert(s.passed&&r.passed&&r.business_checks_passed&&c.cleaned&&a.passed&&cpu.evidence_validated);
assert([r,c,a,cpu].every(x=>x.base===s.base));assert(s.duration_seconds>=3600);
const sum=(xs,key)=>xs.reduce((n,x)=>n+x[key],0);
assert.equal(sum(s.udp,'sent'),4684800);assert.equal(sum(s.udp,'received'),4673599);
assert.equal(sum(s.tcp,'attempts'),58560);assert.equal(sum(s.tcp,'success'),58416);
for(const p of Object.values(s.phases)){assert.equal(p.steady.udp_not_echoed,0);assert.equal(p.steady.tcp_errors,0)}
assert.equal(a.audit.original_rules,13);assert.equal(r.fixture_boots.length,2);
assert(!cpu.accounting_consistent,'CPU limitation must remain explicit until explained');
const file=path.join(root,'docs/P02_SOAK_RESULTS.md'),text=fs.readFileSync(file,'utf8');assert(!/NaN|undefined|Infinity/.test(text));
let width=0,tableRows=0;for(const line of text.split(/\r?\n/)){if(!line.startsWith('|')){width=0;continue}const n=line.split('|').length;if(width)assert.equal(n,width);width=n;tableRows++}assert(tableRows>=30);
for(const name of ['P02_SOAK_PROTOCOL.md','P02_VALIDATION_PROTOCOL.md','FORWARDING_REVIEW_AND_IMPROVEMENT_ROADMAP.md','P02_MTU_RESULTS.md']){
 const doc=fs.readFileSync(path.join(root,'docs',name),'utf8');assert(doc.includes('P02_SOAK_RESULTS.md'),name+' missing results');
 for(const [,target]of doc.matchAll(/\]\(([^)]+\.md)\)/g)){if(!target.includes('://'))assert(fs.existsSync(path.resolve(root,'docs',target)),name+' dead link '+target)}
}
const proof={passed:true,base:s.base,checked_at:new Date().toISOString(),duration_seconds:s.duration_seconds,
 udp_sent:sum(s.udp,'sent'),udp_received:sum(s.udp,'received'),tcp_attempts:sum(s.tcp,'attempts'),tcp_success:sum(s.tcp,'success'),
 stable_failures:0,original_rules:13,fixture_boots:2,cpu_limitation_retained:true,table_rows:tableRows};
save('P02-soak-report-validation',proof);console.log(JSON.stringify(proof));
