import {readFileSync,lstatSync,readdirSync} from 'node:fs';
import {join} from 'node:path';
import {pathToFileURL} from 'node:url';
import {resultSummary,failureSummary} from '../public/lib/probe.mjs';

const quantile=(a,p)=>a.length?[...a].sort((x,y)=>x-y)[Math.ceil(a.length*p)-1]:null;
function validate(value){
  if(typeof value?.verified!=='boolean')throw Error('unknown result');
  const expected=value.verified?resultSummary(value):failureSummary(value);
  if(Object.keys(value).sort().join()!==Object.keys(expected).sort().join())throw Error('unexpected fields');
  for(const k of Object.keys(expected)){
    if(k==='mbps' && typeof value[k]==='number' && Number.isFinite(value[k]) && value[k]>=0 &&
       Math.abs(expected[k]-value[k])<=Math.max(.02,expected[k]*.06))continue;
    if(value[k]!==expected[k])throw Error('invalid report');
  }
  if(value.verified&&((value.mode==='relay'&&value.route==='direct')||(value.mode==='direct'&&value.route==='relay')))throw Error('path mismatch');
  return value;
}
export function summarize(reports){
  const groups=new Map();
  for(const input of reports){
    const value=validate(input);
    const {region,mode,size}=value;
    const k=[region,mode,size].join('|');
    if(!groups.has(k))groups.set(k,[]);
    groups.get(k).push(value);
  }
  return [...groups.keys()].sort().map(k=>{
    const a=groups.get(k),{region,mode,size}=a[0];
    const ok=a.filter(r=>r.verified);
    const n=field=>ok.map(r=>r[field]);
    const counts=name=>ok.filter(r=>r.route===name).length;
    return {region,mode,size,attempts:a.length,verified:ok.length,
      successPct:Number((100*ok.length/a.length).toFixed(1)),
      direct:counts('direct'),relay:counts('relay'),unknown:counts('unknown'),
      medianMbps:quantile(n('mbps'),.5),p95ConnectMs:quantile(n('connectMs'),.95),
      failures:Object.fromEntries(['invite','connect','transfer','receipt'].map(s=>[s,a.filter(r=>r.stage===s).length]))};
  });
}
if(process.argv[1]&&import.meta.url===pathToFileURL(process.argv[1]).href){
  try{
    const folder=process.argv[2];
    if(!folder)throw Error('folder required');
    const reports=[];
    for(const name of readdirSync(folder)){
      if(!name.endsWith('.json'))continue;
      const path=join(folder,name),stat=lstatSync(path);
      if(!stat.isFile()||stat.size>2048)throw Error('not a report');
      reports.push(JSON.parse(readFileSync(path,'utf8')));
    }
    if(!reports.length)throw Error('no reports');
    console.log(JSON.stringify(summarize(reports),null,2));
  }catch{
    console.error('Use npm run summary -- <folder> with only unmodified PeerFinch probe JSON reports.');
    process.exitCode=1;
  }
}
