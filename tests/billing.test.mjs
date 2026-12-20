// Unit and integration checks never contact a payment network. There is no
// path from the fixture clock or the SQLite tests into a deployment.
import test from 'node:test';
import assert from 'node:assert/strict';
import {readFileSync} from 'node:fs';
import {createHmac,randomBytes} from 'node:crypto';
import {Miniflare,convertV4MiniflareOptions} from 'miniflare';
import {admits,ceiling,GB,settle} from '../worker/pricing.mjs';
import {digest,orderPayload,paymentLink,readyForPayments,validateTransaction,verifyPaddle} from '../worker/paddle.mjs';
import worker from '../worker/index.mjs';
const random=()=>randomBytes(32).toString('hex');

test('owner ceilings are exact integers across chunk, file and month boundaries',()=>{
  assert.equal(ceiling(3*GB,38),114);
  assert.equal(ceiling(300*GB,38),11400);
  assert.equal(ceiling(GB-1,38),37);
  assert(admits(3*GB,38,114));
  assert(!admits(3*GB+1,38,114));
  assert(!admits(1,38,0));
  for(const value of [-1,0.1,NaN,Infinity,Number.MAX_SAFE_INTEGER+1]) {
    assert.throws(()=>ceiling(value,38));
    assert(!admits(value,38,1000));
  }
  const usage=[{account:'a',bytes:3*GB,rate:38},{account:'b',bytes:300*GB,rate:38},
    {account:'c',bytes:GB,rate:38}];
  const loss=settle(usage,20000,500,50);
  assert.deepEqual(loss.rows.map(r=>r.amount),[114,11400,0]);
  assert(loss.netAfterCosts<0);
  const saving=settle(usage,3760,500,50);
  assert(saving.gross>=saving.floor-115);
  assert(saving.gross<=saving.floor+303);
  assert(saving.rows.every(r=>r.amount<=r.cap && (r.amount===0||r.amount>=70)));
  assert.throws(()=>settle([usage[0],usage[0]],1,1,1));
  assert.equal(settle([],900,500,50).netAfterCosts,-900);
  assert.equal(settle([{account:'a',bytes:10,rate:38}],0,0,0).gross,0);
});

test('no fallback to unmetered credentials or a public checkout with partial configuration',async()=>{
  const base='https://peerfinch.invalid';
  for(const key of ['PADDLE_CLIENT_TOKEN','PADDLE_API_KEY','BILLING_ADMIN','PADDLE_PRODUCT_ID',
    'PADDLE_WEBHOOK_SECRET','RELAY_CENTS_PER_GB','BILLING_ORIGIN','RELAY_BILLING']){
    const env={PILOT_ACCESS:random(),TURN_API_TOKEN:random(),TURN_KEY_ID:'id',[key]:'incomplete'};
    assert(!readyForPayments(env));
    const res=await worker.fetch(new Request(base+'/api/config'),env);
    assert.equal((await res.json()).turn,false);
    const rooms=await worker.fetch(new Request('http://127.0.0.1/api/rooms',{method:'POST',headers:{
      'X-Route':'relay',Origin:'http://127.0.0.1'}}),{...env,PILOT_ACCESS:undefined});
    assert.equal(rooms.status,409);
    for(const op of ['owner/pay','device/reserve','checkout','webhook','admin/close']){
      const r=await worker.fetch(new Request(base+'/api/billing/'+op,{method:'POST'}),env);
      assert.equal(r.status,503);
    }
  }
  for(const op of ['mark-paid','lease','demo','success','fake-payment','owner/reset']) {
    const rejected=await worker.fetch(new Request(base+'/api/billing/'+op,{method:'POST'}),{});
    assert.equal(rejected.status,404);
  }
});

test('webhook verification binds exact bytes, time and key before reading JSON',async()=>{
  const key=random(),ts=Math.floor(Date.now()/1000),body=Buffer.from('{"event_type":"unit_check"}');
  const mac=createHmac('sha256',key).update(ts+':').update(body).digest('hex');
  const header='ts='+ts+';h1='+mac;
  assert.equal((await verifyPaddle(body,header,key,ts*1000)).event_type,'unit_check');
  for(const [data,sig,token,time] of [
    [body,header,key,ts+6],[body,header,key,ts-6],[Buffer.from(body.toString()+' '),header,key,ts],
    [body,header,random(),ts],[body,header+';ts='+ts,key,ts],[body,'',key,ts]
  ]) await assert.rejects(verifyPaddle(data,sig,token,time*1000),/invalid_signature/);
});

test('provider schema binds the exact one-time amount, product, currency, invoice and receipt',()=>{
  const env={BILLING_ORIGIN:'https://peerfinch.invalid',PADDLE_PRODUCT_ID:'pro_'+'a'.repeat(26)};
  const row={id:random().slice(0,32),period:'2026-01',amount:125,tx:'txn_'+'b'.repeat(26)};
  const payload=orderPayload(row,env);
  assert.deepEqual(Object.keys(payload.custom_data),['peerfinch_invoice']);
  assert.equal(paymentLink(env,row.tx),env.BILLING_ORIGIN+'/checkout/?_ptxn='+row.tx);
  assert.throws(()=>paymentLink(env,'../other'));
  assert.throws(()=>orderPayload({...row,amount:69},env));
  const shape={...payload,id:row.tx,status:'completed',
    details:{totals:{total:'125',grand_total:'125',currency_code:'USD',discount:'0'}},
    payments:[{amount:'125',captured_at:'2026-03-20T11:00:00Z',status:'captured'}]};
  assert.equal(validateTransaction(shape,row,env),row.tx);
  for(const change of [
    s=>s.custom_data.peerfinch_invoice=random(),s=>s.details.totals.grand_total='126',
    s=>s.items[0].price.product_id='pro_'+'b'.repeat(26),s=>s.items[0].quantity++,
    s=>s.items[0].price.billing_cycle={},s=>s.payments[0].amount='124',s=>s.payments=[],
    s=>s.currency_code='EUR',s=>s.payments[0].status='authorized',s=>s.items[0].price.tax_mode='external',
    s=>s.subscription_id='sub_id',s=>s.discount_id='dsc_id',s=>s.id='txn_'+'c'.repeat(26)
  ]){
    const value=structuredClone(shape);change(value);
    assert.throws(()=>validateTransaction(value,row,env),/mismatch/);
  }
});

async function withLedger(run){
  // Workerd and the same SQLite class as deployment. The local fixture can
  // advance time and deliver internal coordinator messages only. It has no
  // provider secrets and all external requests fail.
  const config=JSON.parse(readFileSync('wrangler.jsonc','utf8'));
  const external=[];
  const mf=new Miniflare(convertV4MiniflareOptions({
    host:'127.0.0.1',cf:false,compatibilityDate:config.compatibility_date,
    bindings:{RELAY_CENTS_PER_GB:'38'},
    durableObjects:{LEDGER:{className:'TestLedger',useSQLite:true}},
    modules:[{type:'ESModule',path:'unit-ledger.mjs',contents:`
      import {PilotLedger,pilot,failure,reply} from './ledger.mjs';
      export class TestLedger extends PilotLedger {
        async fetch(req){
          const {now,body,auth}=await req.clone().json();
          const op=new URL(req.url).pathname.slice(1);
          if(!now || op==='owner/pay' || op==='checkout')return super.fetch(req);
          try{
            return reply(this.tx(()=>{
              this.expire(now);
              if(op==='lease')return this.lease(body,now);
              const [kind,cmd]=op.split('/');
              if(kind==='admin')return this.admin(cmd,body,now);
              const user=this.customer(auth,kind==='owner');
              return kind==='owner'?this.owner(cmd,user,body,now):this.device(cmd,user,body,now);
            }));
          }catch(e){return failure(e)}
        }
      }
      export default {fetch(req,env){return pilot(env).fetch(req)}};
    `},...['ledger','pricing','paddle'].map(name=>({type:'ESModule',path:name+'.mjs',
      contents:readFileSync('worker/'+name+'.mjs','utf8')}))],
    outboundService:async request=>{external.push(request.url);throw Error('Outbound blocked');}
  }));
  let clock=Date.parse('2026-01-31T23:00:00.000Z');
  const advance=sec=>{clock+=1000*sec};
  const post=async(op,body,auth=null,status=200)=>{
    const res=await mf.dispatchFetch('https://unit.invalid/'+op,{method:'POST',body:JSON.stringify({auth,body,now:clock})});
    const result=await res.json();assert.equal(res.status,status,op+' '+JSON.stringify(result));
    return result;
  };
  const enroll=async()=>{
    const user={id:random(),owner:await digest(random()),device:await digest(random())};
    await post('admin/enroll',{id:user.id,owner:user.owner});
    await post('owner/connect',{id:user.id,device:user.device},user.owner);
    return user;
  };
  try{
    const a=await enroll(),b=await enroll();
    const pair={left:{auth:a.device,peer:b.id},right:{auth:b.device,peer:a.id}};
    const allow=(budget=114,perSend=114)=>post('owner/grant',{recipient:b.id,budget,perSend,rate:38},a.owner);
    await run({a,b,pair,post,allow,advance});
    assert.deepEqual(external,[]);
  } finally {await mf.dispose()}
}

test('SQLite serializes concurrent holds, protects owner authority and counts receiver confirmation once',async()=>{
  await withLedger(async({a,b,pair,post,allow,advance})=>{
    await post('lease',pair,null,403);
    await post('owner/grant',{recipient:b.id,budget:114,perSend:114,rate:38},a.device,403);
    await post('owner/grant',{recipient:b.id,budget:114,perSend:114,rate:37},a.owner,409);
    await allow();
    await post('lease',{...pair,right:{...pair.right,peer:random()}},null,403);
    const {lease}=await post('lease',pair);
    const item={lease,ref:random(),bytes:3*GB};
    await post('device/reserve',{...item,filename:'never stored'},a.device,400);
    await post('device/reserve',{...item,bytes:3*GB+1},a.device,403);
    await post('device/reserve',item,b.device,403);
    await Promise.all([post('device/reserve',item,a.device),post('device/reserve',item,a.device)]);
    await post('device/reserve',{...item,ref:random()},a.device,403);
    assert.equal((await post('owner/status',{},a.owner)).heldBytes,3*GB);
    await post('device/received',item,a.device,409);
    await post('device/received',{...item,bytes:item.bytes-1},b.device,409);
    advance(901);
    await post('device/reserve',item,a.device,409);
    const retry={...item,lease:(await post('lease',pair)).lease};
    await post('device/reserve',retry,a.device);
    await Promise.all([post('device/received',item,b.device),post('device/received',retry,b.device)]);
    const lostAck={...item,lease:(await post('lease',pair)).lease};
    await post('device/received',lostAck,b.device);
    assert.equal((await post('device/release',lostAck,a.device)).state,'confirmed');
    const state=await post('owner/status',{},a.owner);
    assert.equal(state.heldBytes,0);assert.equal(state.confirmedBytes,item.bytes);
    assert.equal(state.ceilingCents,114);
    assert.equal((await post('owner/status',{},b.owner)).confirmedBytes,0);
    await post('owner/pause',{},a.owner);
    await post('lease',pair,null,403);
    await post('device/reserve',{...lostAck,ref:random()},a.device,403);
  });
});

test('UTC close excludes expired reservations, locks ambiguous payments, blocks duplicate bills',async()=>{
  await withLedger(async({a,b,pair,post,allow,advance})=>{
    const period='2026-01',close={period,cost:80,feeBps:500,fixed:50,confirm:'CLOSE '+period};
    await allow(1000);
    const {lease}=await post('lease',pair);
    const item={lease,ref:random(),bytes:3*GB};
    const held={...item,ref:random()};
    await post('device/reserve',item,a.device);
    await post('device/received',item,b.device);
    await post('device/reserve',held,a.device);
    const declined={...held,ref:random()};
    await post('device/reserve',declined,a.device);
    await post('device/release',declined,a.device);
    await post('device/received',declined,b.device,409);
    await post('admin/close',close,null,409);
    advance(7200);
    await post('admin/close',close,null,409);
    const reconnect=await post('lease',pair);
    await post('device/reserve',{...declined,ref:random(),lease:reconnect.lease},a.device,403);
    advance(48*3600);
    await post('lease',pair,null,403);
    const summary=await post('admin/summary',{period});
    assert.equal(summary.pending,0);
    assert.equal(summary.bytes,item.bytes);
    await post('admin/close',{...close,confirm:'typo'},null,409);
    const closed=await post('admin/close',close);
    assert.equal(closed.gross,114);
    assert.equal(closed.invoices,1);
    await post('admin/close',close,null,409);
    const [invoice]=(await post('owner/status',{},a.owner)).invoices;
    assert.equal(invoice.state,'due');
    const invoiceId={id:invoice.id};
    await post('owner/pay',invoiceId,b.owner,404);
    await post('owner/pay',invoiceId,a.owner,502);
    await post('owner/pay',invoiceId,a.owner,409);
    const after=await post('owner/status',{},a.owner);
    assert.equal(after.invoices.length,1);
    assert.equal(after.invoices[0].state,'review');
    await post('checkout',{tx:'txn_'+'x'.repeat(26)},null,404);
  });
});

test('a small confirmed balance is waived permanently and cannot be billed again',async()=>{
  await withLedger(async({a,b,pair,post,allow,advance})=>{
    await allow(500);
    const {lease}=await post('lease',pair);
    const item={ref:random(),bytes:GB,lease};
    await post('device/reserve',item,a.device);
    await post('device/received',item,b.device);
    advance(3*3600);
    await post('admin/close',{period:'2026-01',confirm:'CLOSE 2026-01',cost:40,feeBps:500,fixed:50});
    const [entry]=(await post('owner/status',{},a.owner)).invoices;
    assert.equal(entry.amount,0);assert.equal(entry.state,'waived');
    await post('owner/pay',{id:entry.id},a.owner,409);
    advance(121*86400);
    const lease2=await post('lease',pair);
    await post('device/reserve',{...item,lease:lease2.lease},a.device,409);
    await post('owner/connect',{id:a.id,device:random()},a.owner);
    await post('lease',pair,null,403);
    assert.deepEqual((await post('owner/status',{},a.owner)).grants,[]);
  });
});
