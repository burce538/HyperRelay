// Temporary Go overlay: forwarding logic is unchanged, trace fields are bounded
// numeric IDs, hashed self-test ports and monotonic timestamps. No wire payload.
const fs=require('fs'),path=require('path'),cp=require('child_process'),crypto=require('crypto'),assert=require('assert/strict');
const {root,save}=require('./infra');
const mode=process.argv[2]||'baseline';assert(['baseline','lowat','lowat256'].includes(mode));
const key=Date.now(),base=path.join(root,'docs/benchmarks/2026-10-29/P03/stage-build-'+mode+'-'+key),remote='/opt/nyanpass/review-tests/P03-stage-'+key;
fs.mkdirSync(base,{recursive:true});const sourceHashes={},replace={};
function edit(file,fn){const original=fs.readFileSync(path.join(root,file),'utf8').replace(/\r\n/g,'\n');sourceHashes[file]=crypto.createHash('sha256').update(original).digest('hex');const changed=fn(original),out=path.join(base,file.replaceAll('/','_'));assert.notEqual(changed,original,file+' unchanged');fs.writeFileSync(out,changed);replace[path.join(root,file)]=out;}
function once(text,from,to){assert.equal(text.split(from).length,2,'Ambiguous/missing overlay anchor '+from.slice(0,70));return text.replace(from,to);}
edit('pkg/diagnostics/diagnostics.go',s=>{
 s=once(s,'import (','import (\n "context"\n "crypto/sha256"\n "encoding/hex"\n "encoding/json"\n "net"\n "strconv"\n "sync"\n "golang.org/x/sys/unix"');
 return s+`
// Self-test overlay only; not part of release sources or public diagnostics.
type reviewContextKey struct{}
type reviewStageContext struct { key string; listen int; start time.Time; pool uint64; slot int; transport string }
var reviewStageMu sync.Mutex
var reviewStageCount int
var reviewStageFile = func() *os.File { f,e:=os.OpenFile("${remote}/events.ndjson",os.O_CREATE|os.O_APPEND|os.O_WRONLY,0600);if e!=nil {panic(e)};return f }()
func reviewPortKey(port int) string { h:=sha256.Sum256([]byte("P03-4:"+strconv.Itoa(port)));return hex.EncodeToString(h[:8]) }
func ReviewContext(ctx context.Context, addr net.Addr, listen int) context.Context {
 if listen!=19182 && listen!=19183 {return ctx}; a,ok:=addr.(*net.TCPAddr);if !ok{return ctx}
 return context.WithValue(ctx,reviewContextKey{},&reviewStageContext{key:reviewPortKey(a.Port),listen:listen,start:time.Now(),slot:-1})
}
func ReviewSelect(ctx context.Context,pool uint64,slot int,local net.Addr) context.Context {
 t,_:=ctx.Value(reviewContextKey{}).(*reviewStageContext);if t==nil{return ctx};v:=*t;v.pool=pool;v.slot=slot
 if a,ok:=local.(*net.TCPAddr);ok {v.transport=reviewPortKey(a.Port)};return context.WithValue(ctx,reviewContextKey{},&v)
}
func ReviewEvent(ctx context.Context,stage string,err error) {
 t,_:=ctx.Value(reviewContextKey{}).(*reviewStageContext);if t==nil{return};reviewStageMu.Lock();defer reviewStageMu.Unlock();if reviewStageCount>=2048{return};reviewStageCount++
 var clock unix.Timespec;if unix.ClockGettime(unix.CLOCK_MONOTONIC,&clock)!=nil{panic("trace clock unavailable")}
 b,e:=json.Marshal(map[string]any{"key":t.key,"listen":t.listen,"pool":t.pool,"slot":t.slot,"transport":t.transport,"stage":stage,"us":time.Since(t.start).Microseconds(),"monotonic_ns":clock.Nano(),"failed":err!=nil});if e!=nil{panic(e)}
 if _,e=reviewStageFile.Write(append(b,'\\n'));e!=nil{panic(e)}
}
`;
});
edit('pkg/forwarder/tcp.go',s=>{
 s=once(s,'"github.com/pires/go-proxyproto"','"nyanpass/pkg/diagnostics"\n "github.com/pires/go-proxyproto"');
 s=once(s,'ctx, cancel := context.WithTimeout(f.ctx, 10*time.Second)\n\tdefer cancel()','ctx, cancel := context.WithTimeout(f.ctx, 10*time.Second)\n\tdefer cancel()\n ctx = diagnostics.ReviewContext(ctx,clientConn.RemoteAddr(),f.listenPort)\n diagnostics.ReviewEvent(ctx,"accepted",nil)');
 return once(s,'\n\tif err != nil {\n\t\tlogrus.Debugf("[TCP] 规则 #%d 连接目标','\n diagnostics.ReviewEvent(ctx,"forwarder_dial_done",err)\n\tif err != nil {\n\t\tlogrus.Debugf("[TCP] 规则 #%d 连接目标');
});
edit('pkg/tunnel/pool.go',s=>{
 s=once(s,'sess Session, slot int) (net.Conn, error) {\n\tstream, err := openSessionStream(ctx, sess)','sess Session, slot int) (net.Conn, error) {\n var local net.Addr\n if physical,ok:=sess.(*SmuxSessionWrapper);ok && physical.transport!=nil {local=physical.transport.LocalAddr()}\n ctx=diagnostics.ReviewSelect(ctx,p.observationID,slot,local)\n diagnostics.ReviewEvent(ctx,"smux_open_start",nil)\n\tstream, err := openSessionStream(ctx, sess)\n diagnostics.ReviewEvent(ctx,"smux_open_done",err)');
 s=once(s,'\t\tack := make([]byte, 1)','\t\tdiagnostics.ReviewEvent(ctx,"dial_ack_read_start",nil)\n ack := make([]byte, 1)');
 return once(s,'\t\tif ack[0] != 0x00 {','\t\tdiagnostics.ReviewEvent(ctx,"dial_ack_read_done",nil)\n if ack[0] != 0x00 {');
});
edit('pkg/tunnel/security_exchange.go',s=>{
 s=once(s,'"io"','"io"\n "nyanpass/pkg/diagnostics"');
 s=once(s,'\tif e = writeFull(conn, initial); e != nil {','\tdiagnostics.ReviewEvent(ctx,"auth_initial_write_start",nil)\n if e = writeFull(conn, initial); e != nil {');
 s=once(s,'\treply := make([]byte, 32+ed25519.SignatureSize)','\tdiagnostics.ReviewEvent(ctx,"auth_initial_write_done",nil)\n diagnostics.ReviewEvent(ctx,"auth_challenge_read_start",nil)\n reply := make([]byte, 32+ed25519.SignatureSize)');
 s=once(s,'\tif !ed25519.Verify(peer, signedMessage("nyanpass-server-v2"','\tdiagnostics.ReviewEvent(ctx,"auth_challenge_read_done",nil)\n if !ed25519.Verify(peer, signedMessage("nyanpass-server-v2"');
 return once(s,'\treturn writeFull(conn, append(body, signature...))','\tdiagnostics.ReviewEvent(ctx,"auth_response_write_start",nil)\n e=writeFull(conn, append(body, signature...))\n diagnostics.ReviewEvent(ctx,"auth_response_write_done",e)\n return e');
});
if(mode!=='baseline')edit('pkg/tunnel/socket_control_unix.go',s=>once(s,'\treturn nil\n}', `\tif err := syscall.SetsockoptInt(int(fd),syscall.IPPROTO_TCP,25,${mode==='lowat256'?256:64}*1024); err!=nil { return fmt.Errorf("set TCP_NOTSENT_LOWAT: %w",err) }\n return nil\n}`));
const overlay=path.join(base,'overlay.json');fs.writeFileSync(overlay,JSON.stringify({Replace:replace},null,2));
cp.execFileSync('gofmt',['-w',...Object.values(replace)],{cwd:root,stdio:'inherit'});
const binary=path.join(root,'release/bin/review/P03-4/node-stage-'+mode+'-'+key);fs.mkdirSync(path.dirname(binary),{recursive:true});
cp.execFileSync('go',['build','-overlay='+overlay,'-ldflags=-s -w','-o',binary,'./cmd/node'],{cwd:root,env:{...process.env,GOOS:'linux',GOARCH:'amd64',CGO_ENABLED:'0'},stdio:'inherit'});
const manifest={mode,base,remote,event_file:remote+'/events.ndjson',binary,sha256:crypto.createHash('sha256').update(fs.readFileSync(binary)).digest('hex'),source_hashes:sourceHashes,overlay,
 scope:mode==='baseline'?'Temporary source-port-hashed stage instrumentation, no forwarding policy change':'Same instrumentation plus Linux TCP_NOTSENT_LOWAT candidate; not yet accepted for release'};
save('P03-stage-build-'+mode,manifest);fs.writeFileSync(path.join(base,'manifest.json'),JSON.stringify(manifest,null,2));console.log(JSON.stringify({mode,base,sha256:manifest.sha256}));
