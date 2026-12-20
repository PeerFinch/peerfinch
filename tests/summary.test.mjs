import test from 'node:test';
import assert from 'node:assert/strict';
import {summarize} from '../scripts/summary.mjs';
import {resultSummary,failureSummary} from '../public/lib/probe.mjs';
const base={region:'cn-global',mode:'auto',route:'direct',size:1048576,connectMs:320,elapsedMs:3021,verified:true};
test('failed attempts count in the denominator and directions remain distinct',()=>{
 const rows=summarize([resultSummary(base),resultSummary({...base,elapsedMs:2465,route:'relay',connectMs:801}),
   failureSummary({...base,stage:'transfer'}),failureSummary({...base,region:'global-cn',stage:'invite'})]);
 assert.equal(rows.length,2);assert.equal(rows[0].successPct,66.7);
 assert.equal(rows[0].direct,1);assert.equal(rows[0].relay,1);assert.equal(rows[0].p95ConnectMs,801);
 assert.equal(rows[1].medianMbps,null);assert.equal(rows[1].failures.invite,1);
});
test('unrecognized fields and inconsistent reports stop aggregation',()=>{
 const r=resultSummary(base);
 for(const item of [{...r,ip:'unexpected'},{...r,mode:'relay'},{...r,mbps:1e9},{...r,format:'other'},{}]){
  assert.throws(()=>summarize([item]));
 }
});
test('single-tab results cannot be counted as Internet or relay performance',()=>{
 const tab={...base,region:'browser',mode:'direct'};
 assert.equal(summarize([resultSummary(base),resultSummary(tab)]).length,2);
 for(const mode of ['auto','relay'])assert.throws(()=>resultSummary({...tab,mode}));
 assert.throws(()=>resultSummary({...tab,route:'relay'}));
});
