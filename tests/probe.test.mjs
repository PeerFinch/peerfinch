import test from 'node:test';
import assert from 'node:assert/strict';
import {CHUNK,SIZES,synthetic,digest,readHeader,receiver,verifyReceipt,selectedRoute,resultSummary,failureSummary} from '../public/lib/probe.mjs';
const size=SIZES[0],data=synthetic(size),head={type:'probe',size,digest:await digest(data)};
test('probe size is bounded before allocation',()=>{
 assert.deepEqual(readHeader(JSON.stringify(head)),head);
 for(const invalid of [{...head,size:17},{...head,digest:'bad'},{...head,filename:'hidden'},{...head,type:'chat'}]){
   assert.throws(()=>readHeader(JSON.stringify(invalid)));
 }
 assert.throws(()=>synthetic(1<<30));
 assert.throws(()=>readHeader('z'.repeat(300)));
});
test('a full payload and matching receipt are required',async()=>{
 const sink=receiver(head);
 assert.throws(()=>sink.append(data.slice(0,CHUNK)));
 assert.throws(()=>sink.append(new ArrayBuffer(CHUNK-1)));
 await assert.rejects(sink.finish(),/integrity/);
 for(let p=0;p<size;p+=CHUNK)sink.append(data.slice(p,p+CHUNK).buffer);
 assert.throws(()=>sink.append(new ArrayBuffer(CHUNK)));
 const ack=await sink.finish();
 assert(verifyReceipt(head,JSON.stringify(ack)));
 for(const bad of [null,'invalid','[]',JSON.stringify({...ack,size:0}),JSON.stringify(head)])assert(!verifyReceipt(head,bad));
});
test('changed bytes never produce a receipt',async()=>{
 const sink=receiver(head);
 const changed=data.slice();
 changed[0]^=1;
 for(let p=0;p<size;p+=CHUNK)sink.append(changed.slice(p,p+CHUNK).buffer);
 await assert.rejects(sink.finish(),/integrity/);
});
test('selected ICE path is measured, not inferred from requested mode',()=>{
 const stats=new Map([
  ['pair',{type:'candidate-pair',localCandidateId:'l',remoteCandidateId:'r',nominated:true,state:'succeeded'}],
  ['l',{candidateType:'host'}],['r',{candidateType:'srflx'}]
 ]);
 assert.equal(selectedRoute(stats),'direct');
 stats.get('r').candidateType='relay';
 stats.set('t',{type:'transport',selectedCandidatePairId:'pair'});
 assert.equal(selectedRoute(stats),'relay');
 stats.delete('r');assert.equal(selectedRoute(stats),'unknown');
 assert.equal(selectedRoute(new Map()),'unknown');
});
test('success and failure reports accept only bounded metrics and omit identifiers',()=>{
 const r={size,region:'global-cn',route:'relay',mode:'auto',verified:true,elapsedMs:1000,connectMs:308,
   ip:'private',invite:'private',digest:'private',filename:'private',credential:'private'};
 const out=resultSummary(r);
 assert.equal(out.mbps,1.05);
 assert.equal(Object.keys(out).length,9);
 const fail=failureSummary({...r,stage:'receipt'});
 assert(!JSON.stringify([out,fail]).includes('private'));
 assert(!fail.verified);
 assert.throws(()=>resultSummary({...r,region:'somewhere'}));
 assert.throws(()=>resultSummary({...r,elapsedMs:0}));
 assert.throws(()=>failureSummary({...r,stage:'my exact error'}));
});
