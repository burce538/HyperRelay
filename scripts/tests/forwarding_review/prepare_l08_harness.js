// Freeze P07 and derive L08's independently named campaign. Reuse the lab tools.
const fs=require('fs'),path=require('path'),assert=require('assert/strict');
const here=__dirname;let s=fs.readFileSync(path.join(here,'verify_p07_faults.js'),'utf8').replaceAll('P07','L08');
function change(a,b){assert(s.includes(a),'Missing L08 derivation anchor: '+a.slice(0,70));s=s.replace(a,b)}
change("const mode=process.argv[2]||'pilot';assert(['pilot','full'].includes(mode));const duration=mode==='full'?1800:420,cycles=mode==='full'?3:1", "const mode=process.argv[2]||'capture';assert(['capture','pilot','full'].includes(mode));const duration=mode==='capture'?960:mode==='full'?1800:420,cycles=mode==='pilot'?1:3");
change("release=read('M03-release-package'),previous=read('M02-final-release-package')", "baselineRelease=read(mode==='capture'?'M03-release-package':'L08-release-package'),release=mode==='capture'?read('L08-diagnostic-build'):baselineRelease,previous=read('M02-final-release-package')");
change("previous=read('M02-final-release-package');assert(release.verification_complete&&previous.verification_complete)","previous=read(mode==='capture'?'M02-final-release-package':'M03-release-package');assert((mode==='capture'?release.verification_complete:release.build_checks_passed)&&previous.verification_complete)");
change("const prev=path.join(read('M03-before').backup,'node_linux')", "const prev=mode==='capture'?path.join(read('M03-before').backup,'node_linux'):path.join(read('L08-before').backup,'release/bin/node_linux')");
change("assert(before.actual_hashes.every(x=>x.sha256===(x.host===hosts.master?release.master_sha256:release.node_sha256)))", "assert(before.actual_hashes.every(x=>x.sha256===(x.host===hosts.master?baselineRelease.master_sha256:baselineRelease.node_sha256)))");
change("await upload(hosts[role],path.join(root,'release/bin/node_linux'),remote+'/node-current')", "await upload(hosts[role],mode==='capture'?release.binary:path.join(root,'release/bin/node_linux'),remote+'/node-current');await upload(hosts[role],path.join(root,'release/bin/node_linux'),remote+'/node-baseline')");
change("previous_sha256:previous.node_sha256};await checked", "previous_sha256:previous.node_sha256,baseline_sha256:baselineRelease.node_sha256};await checked");
change('await stageBinaries();', "await stageBinaries();\n  if(mode==='capture')await checked(hosts.ingress,'python3 -',\"import pathlib\\np=pathlib.Path('/opt/nyanpass/review-tests/L08/profiles');p.mkdir(parents=True,exist_ok=True);assert not p.is_symlink();p.chmod(0o700)\\n\");\n  await prepareSafety();if(mode==='capture'){await safety('ingress','swap-current');await fresh(10)}");
// The guard must exist before the diagnostic ingress is installed.
change('  await prepareSafety();\n  const winFile=', '  const winFile=');
change("await sleep(mode==='full'?10000:3000)", "await sleep(mode==='pilot'?3000:10000)");
s=s.replaceAll('M03/M02 Node compatibility only','current/baseline Node compatibility only');
s=s.replaceAll('p07_safety.py','l08_safety.py').replaceAll('p07_fixture.py','l08_fixture.py').replaceAll("'verify_p07_faults.js'","'verify_l08_faults.js'").replaceAll("'validate_p07_faults.js'","'validate_l08_faults.js'");
fs.writeFileSync(path.join(here,'verify_l08_faults.js'),s);
let py=fs.readFileSync(path.join(here,'p07_safety.py'),'utf8').replaceAll('P07','L08');
py=py.replace("assert version in ('current','previous')", "assert version in ('current','previous','baseline')");
py=py.replace("(c['current_sha256'],c['previous_sha256'])", "(c['current_sha256'],c['previous_sha256'],c['baseline_sha256'])");
py=py.replace("!=c['current_sha256']:swap('current')", "!=c['baseline_sha256']:swap('baseline')");
fs.writeFileSync(path.join(here,'l08_safety.py'),py);
fs.writeFileSync(path.join(here,'l08_fixture.py'),fs.readFileSync(path.join(here,'p07_fixture.py'),'utf8').replaceAll('P07','L08'));
let v=fs.readFileSync(path.join(here,'validate_p07_faults.js'),'utf8').replaceAll('P07','L08');
v=v.replace("['pilot','full'].includes(mode)","['capture','pilot','full'].includes(mode)");
v=v.replace("path.join(d,'M03-release-package.json')", "path.join(d,mode==='capture'?'L08-diagnostic-build.json':'L08-release-package.json')");
v=v.replace("path.join(d,'M02-final-release-package.json')", "path.join(d,mode==='capture'?'M02-final-release-package.json':'M03-release-package.json')");
v=v.replace("const target=JSON.parse", "if(mode!=='capture')for(const e of recovery.filter(x=>x.kind==='egress-crash'))assert(e.protocols.every(x=>Math.max(x.udp_all_new_after_command_seconds,x.tcp_all_new_after_command_seconds)<=5&&Math.max(x.udp_from_request_seconds,x.tcp_from_request_seconds)<=15),'L08 recovery-specific deadline failed');const target=JSON.parse");
fs.writeFileSync(path.join(here,'validate_l08_faults.js'),v);
console.log('L08 campaign and validator derived; P07 files unchanged.');
