const fs=require('fs'),path=require('path'),cp=require('child_process'),assert=require('assert/strict'),crypto=require('crypto');const {root,save}=require('./infra'),{record}=require('./record');const d=path.join(root,'docs/benchmarks/2026-10-27/forwarding-review'),read=n=>JSON.parse(fs.readFileSync(path.join(d,n+'.json'))),sleep=ms=>new Promise(r=>setTimeout(r,ms)),hash=p=>crypto.createHash('sha256').update(fs.readFileSync(path.join(root,p))).digest('hex');
async function main(){const expected=read('M02-final-release-package').node_sha256,deadline=Date.now()+3600000;console.log(JSON.stringify({stage:'waiting_for_completed_baseline',node_sha256:expected}));for(;;){assert(!fs.existsSync(path.join(root,'release/bin/review/M03/CANCEL')),'Controlled M03 stop');let state,base;try{state=read('M02-M03-progress');base=read('M03-baseline-complete')}catch{}if(base?.passed&&base.node_sha256===expected&&((state?.stage==='baseline_complete'&&state.passed)||state?.stage?.trim()==='apply_m03_after_baseline.js'))break;assert(Date.now()<deadline,'Baseline did not finish within owned wait');await sleep(3000)}
 const before=read('M03-before');for(const p of ['pkg/relay/relay.go','pkg/forwarder/counter.go','pkg/pool/pool.go','pkg/diagnostics/diagnostics.go'])assert.equal(hash(p),before.files_sha256[p],'Production source changed before candidate edit: '+p);assert.equal(hash('release/bin/node_linux'),expected);
 const file=path.join(root,'pkg/relay/relay.go');let s=fs.readFileSync(file,'utf8').replaceAll('\r\n','\n');assert(s.includes('buf := pool.GetBuffer()'));s=s.replace('\n\t"nyanpass/pkg/pool"\n','\n');const helper=`const streamBufferSize = 32 * 1024

var streamBuffers = sync.Pool{New: func() any { return new([streamBufferSize]byte) }}

// io.CopyBuffer ignores supplied storage on these optimized paths. Select them
// before borrowing storage, while preserving io.Copy's interface priority and
// the methods exposed by accounting and policy wrappers.
func copyStream(dst io.Writer, src io.Reader) (int64, error) {
 if _, ok := src.(io.WriterTo); ok { return io.Copy(dst, src) }
 if _, ok := dst.(io.ReaderFrom); ok { return io.Copy(dst, src) }
 buf := streamBuffers.Get().(*[streamBufferSize]byte)
 defer streamBuffers.Put(buf)
 return io.CopyBuffer(dst, src, buf[:])
}

`;s=s.replace('func CloseWrite(',helper+'func CloseWrite(');s=s.replace('\t\tbuf := pool.GetBuffer()\n\t\t_, err := io.CopyBuffer(dst, src, *buf)\n\t\tpool.PutBuffer(buf)','\t\t_, err := copyStream(dst, src)');assert(!s.includes('pool.GetBuffer()'));fs.writeFileSync(file,s);
 const counter=path.join(root,'pkg/forwarder/counter.go');s=fs.readFileSync(counter,'utf8').replace('// RelayStreams 双向高速流拷贝 (采用对象池零内存分配)','// RelayStreams 复用 TCP 复制缓冲，并保留包装器计费、限速与半关闭语义。');fs.writeFileSync(counter,s);
 const pool=path.join(root,'pkg/pool/pool.go');s=fs.readFileSync(pool,'utf8').replace(/^\/\/ BufferSize.*$/m,'// BufferSize covers maximum UDP payloads and tunnel framing. TCP byte streams\n// use a separate copy buffer in package relay.');fs.writeFileSync(pool,s);cp.execFileSync('gofmt',['-w','pkg/relay/relay.go','pkg/forwarder/counter.go','pkg/pool/pool.go'],{cwd:root,stdio:'inherit'});save('M03-candidate-edit',{buffer_bytes:32768,time:new Date().toISOString(),sources:Object.fromEntries(['pkg/relay/relay.go','pkg/forwarder/counter.go','pkg/pool/pool.go'].map(p=>[p,hash(p)]))});record('M03','执行中（TCP候选已修改）','最终M02版本TCP24轮及TLS三循环基线完成后，才修改TCP为独立32KiB池，并避免io.WriterTo/io.ReaderFrom分支无用预借。UDP66KiB池不改大小，计费/限速包装器不展开；开始构建与原环境验证。');
 await new Promise((resolve,reject)=>{const p=cp.spawn(process.execPath,[path.join(__dirname,'run_m03_candidate_campaign.js')],{cwd:root,windowsHide:true,stdio:'inherit'});p.on('error',reject);p.on('exit',code=>code===0?resolve():reject(Error('Candidate campaign exited '+code)))});
}
main().catch(e=>{save('M03-apply-gate-failure',{error:e.message,time:new Date().toISOString()});console.error(e.stack);process.exitCode=1});
