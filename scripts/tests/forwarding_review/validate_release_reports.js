// Offline consistency checks for the completed P04/P05/P06 evidence and documents.
const fs=require('fs'),path=require('path'),crypto=require('crypto'),assert=require('assert/strict');
const {root,save}=require('./infra');
const docs=path.join(root,'docs'),dir=path.join(docs,'benchmarks/2026-10-27/forwarding-review');
const read=n=>JSON.parse(fs.readFileSync(path.join(dir,n+'.json')));
const sha=f=>crypto.createHash('sha256').update(fs.readFileSync(f)).digest('hex');
const final=read('P04-P06-release-validation-complete'),peak=read('P05-report-validation'),cap=read('P06-summary'),soak=read('P04-soak-summary'),verdict=read('P04-soak-report-validation');
assert(final.measurements_complete&&final.artifact_checks_passed&&peak.passed&&cap.passed&&soak.passed&&verdict.measurement_complete);
assert.equal(final.passed,verdict.acceptance_passed);assert.equal(peak.runs,120);
assert.equal(cap.selected_rows+cap.superseded_rows,cap.all_rows);assert.equal(final.p06_rows,cap.all_rows);
assert.equal(final.p04_seconds,soak.duration_seconds);assert(soak.duration_seconds>=3600);
const stable=Object.values(soak.phases).map(p=>p.steady);
const sum=k=>stable.reduce((n,p)=>n+p[k],0);
assert.equal(verdict.steady_udp_missing,sum('udp_not_echoed'));assert.equal(verdict.steady_tcp_errors,sum('tcp_errors'));
assert.equal(verdict.steady_udp_local_errors,sum('udp_send_errors')+sum('udp_recv_errors'));
assert.equal(verdict.acceptance_passed,verdict.steady_udp_missing+verdict.steady_tcp_errors+verdict.steady_udp_local_errors===0);
for(const p of ['P04-soak-final-audit','P04-soak-cleanup','P04-soak-artifact-validation']){const v=read(p);assert(v.passed||v.cleaned);assert.equal(v.base,soak.base)}
for(const phase of ['udp','tcp','admission'])for(const kind of ['final-audit','measurement-validation'])assert(read('P06-'+phase+'-'+kind).passed);
const incident=read('P04-first-soak-target-buffer-incident');
for(const [file,hash]of Object.entries(incident.files_sha256))assert.equal(sha(path.join(incident.archive,file)),hash);
const old=JSON.parse(fs.readFileSync(path.join(incident.archive,'P04-soak-report-validation.json')));
assert.equal(old.acceptance_passed,false);assert.equal(old.steady_udp_missing,90);
const files=['P04_SOAK_RESULTS.md','P05_BENCHMARK_RESULTS.md','P06_CAPACITY_RESULTS.md','P04_P05_P06_VALIDATION_PATH.md','FORWARDING_REVIEW_AND_IMPROVEMENT_ROADMAP.md','FORWARDING_REVIEW_EXECUTION_LOG.md','P03_OPTIMIZATION_PATH.md'];
let links=0,rows=0;
for(const file of files){const text=fs.readFileSync(path.join(docs,file),'utf8');assert(!/\ufffd/.test(text),file+' invalid encoding');if(!file.endsWith('EXECUTION_LOG.md'))assert(!/NaN|undefined|Infinity/.test(text),file+' invalid value');let width=0;
 for(const line of text.split(/\r?\n/)){if(!line.startsWith('|')){width=0;continue}const w=line.split('|').length;if(width)assert.equal(w,width,file+' inconsistent table');width=w;rows++}
 for(const [,raw]of text.matchAll(/\]\((<[^>]+>|[^)]+)\)/g)){const target=raw.replace(/^<|>$/g,'');if(/^[a-z]+:\/\//i.test(target)||target.startsWith('#'))continue;const resolved=path.resolve(docs,decodeURIComponent(target.split('#')[0]));assert(fs.existsSync(resolved),file+' missing link '+target);links++}
}
const proof={passed:true,checked_at:new Date().toISOString(),documents:files.length,links,table_rows:rows,archive_files:Object.keys(incident.files_sha256).length,measurements_complete:true,acceptance_passed:verdict.acceptance_passed,report_sha256:Object.fromEntries(files.map(f=>[f,sha(path.join(docs,f))]))};
save('P04-P06-document-validation',proof);console.log(JSON.stringify(proof));
