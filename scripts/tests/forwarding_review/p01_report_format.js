const routeNames={direct:'直连 VM4→VM3',single:'单端转发',tls_simple:'TLS/TCP',http:'HTTP（裸TCP+smux）',quic:'QUIC',ws:'WebSocket'};
const number=(value,digits=2)=>Number.isFinite(value)?value.toFixed(digits):'—';
function values(group,key){return group.all.map(r=>r[key]).filter(Number.isFinite)}
function median(xs){if(!xs.length)return null;const ordered=[...xs].sort((a,b)=>a-b);return ordered[Math.floor(ordered.length/2)]}
function cell(xs,digits=2){return xs.length?`${number(median(xs),digits)} [${number(Math.min(...xs),digits)}～${number(Math.max(...xs),digits)}]`:'—'}
function metric(group,key,digits=2){const xs=values(group,key);return cell(xs,digits)+(xs.length&&xs.length!==group.all.length?` (n=${xs.length}/${group.all.length})`:'')}
function target(spec){return spec.kind==='udp'?(spec.rate?number(spec.rate*spec.parallel/1e6):'不限速 -b 0'):'未指定速率上限'}
function condition(spec){
 const parts=[routeNames[spec.route]||spec.route,spec.kind.toUpperCase(),spec.parallel+'流'];
 if(spec.direction)parts.push(spec.direction==='reverse'?'反向':'双向');
 if(spec.length)parts.push(spec.length+' B');
 if(!['direct','single'].includes(spec.route))parts.push('池'+(spec.options?.size||4));
 if(spec.options?.mode==='stream'&&spec.route==='quic')parts.push('强制Stream');
 return parts.join(' / ');
}
module.exports={routeNames,number,values,median,cell,metric,target,condition};
