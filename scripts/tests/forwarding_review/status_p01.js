const fs=require('fs'),path=require('path');
const dir=path.join(__dirname,'../../../docs/benchmarks/2026-10-27/forwarding-review');
const read=name=>{const p=path.join(dir,name+'.json');return fs.existsSync(p)?{data:JSON.parse(fs.readFileSync(p)),mtime:fs.statSync(p).mtimeMs}:null};
let phase='core',progress;
for(const name of ['core','modes','mixed','cold']){const p=read('P01-'+name+'-progress'),r=read('P01-'+name+'-results');const stamp=Math.max(p?.mtime||0,r?.mtime||0);if(stamp>(progress?.selection_mtime||0)){phase=name;progress={...(p||r),selection_mtime:stamp}}}
if(!progress){console.log('P01 no progress');process.exit(0)}
const p=progress.data,r=read('P01-'+phase+'-results'),c=read('P01-'+phase+'-cleanup');
const currentResult=r&&r.mtime>=progress.mtime?r.data:null;
const currentCleanup=c&&c.mtime>=progress.mtime?c.data:null;
const total=p.total||(phase==='mixed'?5:40),done=p.completed??p.runs?.length??0;
const last=p.last||(p.runs?.at(-1)?.protocol||'');
const flags=[currentResult?.passed===true?'measured':null,currentResult?.passed===false?'FAILED '+currentResult.error:null,currentCleanup?('cleanup='+currentCleanup.cleaned):null,Date.now()-progress.mtime>120000?'STALE':null].filter(Boolean);
console.log(`${phase} ${done}/${total} ${last} r${p.rep??p.runs?.at(-1)?.rep??''} ${flags.join(' ')} age=${Math.floor((Date.now()-progress.mtime)/1000)}s`);
