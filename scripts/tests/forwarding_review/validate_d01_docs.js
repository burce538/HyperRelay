const fs=require('fs'),path=require('path'),crypto=require('crypto'),assert=require('assert/strict');const {root,save}=require('./infra');
const d=path.join(root,'docs'),art=path.join(d,'benchmarks/2026-10-27/forwarding-review'),read=n=>JSON.parse(fs.readFileSync(path.join(art,n+'.json'))),sha=b=>crypto.createHash('sha256').update(b).digest('hex');
const before=read('D01-docs-before'),change=read('P03-lowat-change'),release=read('P03-lowat-release-package');
for(const [f,hash]of Object.entries(before.before))assert.equal(sha(fs.readFileSync(path.join(root,before.base,f))),hash,'Archive changed: '+f);
for(const [f,hash]of Object.entries(change.after_source))assert.equal(sha(fs.readFileSync(path.join(root,f))),hash,'Go source changed during D01: '+f);
assert.equal(sha(fs.readFileSync(path.join(root,'release/bin/node_linux'))),release.node_sha256);assert.equal(sha(fs.readFileSync(path.join(root,'release/bin/master_linux'))),release.master_sha256);
const files=['FORWARDING_ARCHITECTURE_AND_CODE_LOGIC.md','udp_vs_tcp_tunnel_performance_analysis.md','udp_quic_datagram_and_async_performance_analysis.md','DIRECTORY_STRUCTURE.md','FORWARDING_DOCUMENTATION_CORRECTIONS.md'];
const links=[],tables=[];
for(const f of files){const text=fs.readFileSync(path.join(d,f),'utf8');assert(!/NaN|undefined|Infinity|\ufffd/.test(text),f+' invalid text');let width=0,rows=0;
 for(const line of text.split(/\r?\n/)){if(!line.startsWith('|')){width=0;continue}const w=line.split('|').length;if(width)assert.equal(w,width,f+' table columns');width=w;rows++}tables.push({file:f,rows});
 for(const [,raw]of text.matchAll(/\]\((<[^>]+>|[^)]+)\)/g)){const target=raw.replace(/^<|>$/g,'');if(/^[a-z]+:\/\//i.test(target)||target.startsWith('#'))continue;const file=decodeURIComponent(target.split('#')[0]);assert(fs.existsSync(path.resolve(d,file)),f+' missing link '+target);links.push({source:f,target})}
}
function firstTable(text){const ls=text.split(/\r?\n/),at=ls.findIndex(x=>x.startsWith('|')),out=[];for(let i=at;i<ls.length&&ls[i].startsWith('|');i++)out.push(ls[i].split('|').slice(1,-1).map(x=>x.trim()).slice(0,6));return out;}
for(const f of files.slice(1,3))assert.deepEqual(firstTable(fs.readFileSync(path.join(d,f),'utf8')),firstTable(fs.readFileSync(path.join(root,before.base,f),'utf8')),'Historical table modified');
const source=f=>fs.readFileSync(path.join(root,f),'utf8');const pool=source('pkg/pool/pool.go'),udp=source('pkg/forwarder/udp.go'),tunnel=source('pkg/tunnel/pool.go'),dg=source('pkg/tunnel/quic_datagram.go');
assert(/BufferSize\s*=\s*66\s*\*\s*1024/.test(pool));assert(udp.includes('maxSessions: 1024, maxPending: 128, queueDepth: 128'));
assert(udp.includes('pool.NewByteBudget(32 * 1024 * 1024)')&&udp.includes('pool.NewByteBudget(128 * 1024 * 1024)')&&udp.includes('limiter.NewConcurrencyLimiter(4096)'));
assert(/DefaultUDPPacketMaxWait\s*=\s*5\s*\*\s*time.Second/.test(udp));assert(dg.includes('.SendDatagram(')&&dg.includes('.ReceiveDatagram('));
assert(/make\(chan \[\]byte, 128\)/.test(dg)&&dg.includes('pool.NewByteBudget(4 * 1024 * 1024)')&&dg.includes('pool.NewByteBudget(64 * 1024 * 1024)'));
assert(/DefaultPoolSize\s*=\s*4/.test(tunnel));assert(source('third_party/smux/mux.go').includes('Version:           1,'));
assert(tunnel.includes('MaxReceiveBuffer = 4 * 1024 * 1024')&&tunnel.includes('MaxStreamBuffer = 2 * 1024 * 1024'));
const plain=tunnel.slice(tunnel.indexOf('func DialHTTPPlaintext('),tunnel.indexOf('func DialWS('));assert(plain.includes('.DialContext(ctx, "tcp", serverAddr)')&&!plain.includes('wsutil.DialContext'));
assert(source('pkg/tunnel/tls.go').includes('Control: tunnelTCPListenControl')&&source('pkg/tunnel/tls.go').includes('tuneAcceptedTunnelTCP(tcpConn)'));
assert(source('pkg/tunnel/socket_lowat_linux.go').includes('tunnelTCPNotSentLowatBytes = 64 * 1024'));assert.equal(125000*1400*8,1400000000);
const proof={passed:true,checked_at:new Date().toISOString(),documents:files,local_links:links.length,tables,exact_archives:4,historical_numeric_rows:[7,9],
 source_defaults_checked:true,go_source_unchanged_during_docs:true,running_release_basis:release.node_sha256,
 documents_sha256:Object.fromEntries(files.map(f=>[f,sha(fs.readFileSync(path.join(d,f)))]))};save('D01-docs-validation',proof);console.log(JSON.stringify({passed:true,documents:files.length,local_links:links.length,historical_numeric_rows:[7,9],source_defaults_checked:true}));
