const fs=require('fs'),path=require('path'),assert=require('assert/strict');
const {root,hosts,exec,save}=require('./infra'),{checked}=require('./deploy'),{audit}=require('./audit_l08_multicore'),nic=require('./nic_health');
async function main(){
 const stamp=Date.now(),server='nyanpass-review-l08-cal-server-'+stamp,units=[],rows=[],base=path.join(root,'docs/benchmarks/2026-11-02/L08/calibration-'+stamp);fs.mkdirSync(base,{recursive:true});let complete=false;
 const preflight=await audit('L08'),before=await nic.capture();assert.equal(nic.changes(before,before).length,0);
 save('L08-path-calibration-ownership',{server,base});
 try{
  await checked(hosts.client,'python3 -',"import socket\ns=socket.socket();s.bind(('0.0.0.0',5216));s.close()\n");units.push({host:hosts.client,unit:server});
  await checked(hosts.client,`systemd-run --quiet --collect --unit=${server} --property=RuntimeMaxSec=120 /usr/bin/taskset -c 2 /usr/bin/iperf3 -s -p 5216`);
  for(const [label,host,destination,port]of [['loopback',hosts.client,'127.0.0.1',5216],['forward',hosts.client,hosts.target,5201],['reverse',hosts.target,hosts.client,5216]]){
   const unit='nyanpass-review-l08-cal-'+stamp+'-'+label;units.push({host,unit});
   const args=`/usr/bin/taskset -c 1 /usr/bin/iperf3 -c ${destination} -p ${port} -u -P 4 -b 250000000 -l 1400 -t 10 -O 3 -J --get-server-output --connect-timeout 5000`;
   const r=await exec(host,`systemd-run --quiet --wait --pipe --collect --unit=${unit} --property=RuntimeMaxSec=25 ${args}`);fs.writeFileSync(path.join(base,label+'.json'),JSON.stringify({host,destination,args,...r},null,2));assert.equal(r.code,0);const j=JSON.parse(r.stdout);assert(!j.error&&j.end.sum_sent.seconds>=9&&j.end.sum_received.seconds>=9);const row={label,source:host,destination,sender_mbps:j.end.sum_sent.bits_per_second/1e6,receiver_mbps:j.end.sum_received.bits_per_second/1e6,lost_percent:j.end.sum_received.lost_percent,cpu:j.end.cpu_utilization_percent};rows.push(row);console.log(JSON.stringify(row));
  }
  const after=await nic.capture();assert.equal(nic.changes(before,after).length,0);save('L08-path-calibration-results',{passed:true,complete:true,base,preflight,before,after,rows,steady_seconds:10,omit_seconds:3,rate_per_flow:250000000,length:1400,client_cpu:1,temporary_receiver_cpu:2,source_only_calibration:true,application_performance_accepted:false});complete=true;
 }finally{
  const errors=[];for(const {host,unit}of units)try{await exec(host,'systemctl stop '+unit)}catch(e){errors.push(e.message)}
  save('L08-path-calibration-cleanup',{cleaned:!errors.length,complete,errors});assert(!errors.length);save('L08-path-calibration-final-audit',await audit('L08'));
 }
}
main().catch(e=>{console.error(e.stack);process.exitCode=1});
