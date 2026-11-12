const fs=require('fs'),path=require('path'),cp=require('child_process'),crypto=require('crypto'),assert=require('assert/strict');
const {root,save}=require('./infra'),{record}=require('./record');
const sha=f=>crypto.createHash('sha256').update(fs.readFileSync(f)).digest('hex');
const common=path.join(root,'docs/benchmarks/2026-10-27/forwarding-review');
const old=JSON.parse(fs.readFileSync(path.join(common,'M03-release-package.json')));
const dir=path.join(root,'release/bin/review/L08/before-'+Date.now());fs.mkdirSync(dir,{recursive:true});
const files=['pkg/tunnel/quic_datagram.go','pkg/tunnel/quic.go','internal/node/agent/port_manager.go','go.mod','go.sum','release/bin/node_linux','release/bin/node.exe','release/dist/deploy_pkg.tar.gz'];
const hashes={};for(const f of files){const dst=path.join(dir,f);fs.mkdirSync(path.dirname(dst),{recursive:true});fs.copyFileSync(path.join(root,f),dst);hashes[f]=sha(dst)}
assert.equal(hashes['release/bin/node_linux'],old.node_sha256);
save('L08-before',{backup:dir,files_sha256:hashes,base_release:old});
const env={...process.env,CGO_ENABLED:'0',GOOS:'linux',GOARCH:'amd64'};
cp.execFileSync('go',['build','-ldflags','-s -w','-o',path.join(dir,'baseline-rebuilt'),'./cmd/node'],{cwd:root,env,stdio:'inherit'});
assert.equal(sha(path.join(dir,'baseline-rebuilt')),old.node_sha256,'Current source does not reproduce deployed baseline');
let source=fs.readFileSync(path.join(root,'internal/node/agent/port_manager.go'),'utf8');
source=source.replace('import (','import (\n "runtime/pprof"\n "os"\n "path/filepath"\n "time"');
assert(source.includes('func (r *RunningRule) close() {'));
source=source.replace('func (r *RunningRule) close() {','func (r *RunningRule) close() {\n stopL08Trace := l08TraceClose(r.item.ID); defer stopL08Trace()');
source+=`
// Only present in this private overlay build. No listener, signal or API.
var l08ProfileCount atomic.Uint32
func l08TraceClose(id uint) func() {
 done := make(chan struct{})
 go func() {
  timer := time.NewTimer(500*time.Millisecond); defer timer.Stop()
  select { case <-done:return; case <-timer.C: }
  for {
   if l08ProfileCount.Add(1)>256 { return }
   dir := "/opt/nyanpass/review-tests/L08/profiles"
   info,err:=os.Stat(dir)
   if err!=nil || !info.IsDir() || info.Mode().Perm()&0077!=0 {return}
   name:=filepath.Join(dir,fmt.Sprintf("pid-%d-rule-%d-%d.stack",os.Getpid(),id,time.Now().UnixNano()))
   f,err:=os.OpenFile(name,os.O_CREATE|os.O_EXCL|os.O_WRONLY,0600)
   if err==nil { _=pprof.Lookup("goroutine").WriteTo(f,2); _=f.Close() }
   timer.Reset(2*time.Second)
   select { case <-done:return; case <-timer.C: }
  }
 }()
 return func(){close(done)}
}
`;
const overlaySource=path.join(dir,'port_manager_overlay.go');fs.writeFileSync(overlaySource,source);
const overlay=path.join(dir,'overlay.json');fs.writeFileSync(overlay,JSON.stringify({Replace:{[path.join(root,'internal/node/agent/port_manager.go')]:overlaySource}}));
const binary=path.join(dir,'node-diagnostic');
cp.execFileSync('go',['build','-overlay',overlay,'-ldflags','-s -w','-o',binary,'./cmd/node'],{cwd:root,env,stdio:'inherit'});
const meta={task:'L08',node_sha256:sha(binary),master_sha256:old.master_sha256,baseline_node_sha256:old.node_sha256,binary,overlay,overlay_source_sha256:sha(overlaySource),verification_complete:true,diagnostic_only:true,scope:'Identical rebuilt M03 forwarding source plus close>500ms private stack capture; release binaries unchanged'};
save('L08-diagnostic-build',meta);record('L08','进行中（原环境关闭栈取证）','当前源重新构建哈希与M03运行包一致；诊断构建仅由Go overlay注入关闭超过500ms的本机私有栈采集，无监听器，正式release二进制和包保持原样。开始同前史三轮故障取证，现有13规则/三项暂缓保留。');
console.log(JSON.stringify({diagnostic_binary:binary,sha256:meta.node_sha256,baseline_reproduced:true}));
