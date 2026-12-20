// Unit and integration checks never contact a payment network. There is no
// path from the fixture clock or the SQLite tests into a deployment.
import test from 'node:test';
import assert from 'node:assert/strict';
import {readFileSync} from 'node:fs';
import {createHmac,randomBytes,generateKeyPairSync,sign} from 'node:crypto';
import {Miniflare,convertV4MiniflareOptions} from 'miniflare';
import {PACKS,findPack,GB,balance,retainedBytes,validBytes} from '../worker/pricing.mjs';
import {digest,orderPayload,paymentLink,readyForPayments,validateTransaction,verifyPaddle} from '../worker/paddle.mjs';
import worker from '../worker/index.mjs';
const random=()=>randomBytes(32).toString('hex');

test('pack prices and prorated refunds use integer bytes',()=>{
  assert.deepEqual(PACKS.map(p=>[p.gb,p.bytes,p.amount]),[[3,3*GB,114],[10,10*GB,380],[100,100*GB,3800],[300,300*GB,11400]]);
  for(const p of PACKS){
    assert.equal(findPack(p.sku),p);
    assert.equal(retainedBytes(p.bytes,p.amount,0),p.bytes);
    assert.equal(retainedBytes(p.bytes,p.amount,p.amount),0);
    assert.equal(retainedBytes(p.bytes,p.amount,p.amount/2),p.bytes/2);
    assert.equal(retainedBytes(p.bytes,p.amount,1),p.bytes-Math.floor(p.bytes/p.amount));
    assert.throws(()=>retainedBytes(p.bytes,p.amount,p.amount+1));
  }
  for(const x of [-1,0,0.1,NaN,Infinity,Number.MAX_SAFE_INTEGER+1,300*GB+1])assert(!validBytes(x));
  assert(validBytes(1)&&validBytes(300*GB));
  assert.equal(findPack('custom'),undefined);
  assert.equal(balance(400,500,2).available,0);
});

test('no fallback to unmetered credentials or a public checkout with partial configuration',async()=>{
  const base='https://peerfinch.invalid';
  for(const key of ['PADDLE_CLIENT_TOKEN','PADDLE_API_KEY','BILLING_ADMIN','PADDLE_PRODUCT_ID',
    'PADDLE_WEBHOOK_SECRET','RELAY_CENTS_PER_GB','PACK_SERVICE','PACK_PRICE_VERSION','BILLING_ORIGIN','RELAY_BILLING']){
    const env={PILOT_ACCESS:random(),TURN_API_TOKEN:random(),TURN_KEY_ID:'id',[key]:'incomplete'};
    assert(!readyForPayments(env));
    const res=await worker.fetch(new Request(base+'/api/config'),env);
    assert.equal((await res.json()).turn,false);
    const rooms=await worker.fetch(new Request('http://127.0.0.1/api/rooms',{method:'POST',headers:{
      'X-Route':'relay',Origin:'http://127.0.0.1'}}),{...env,PILOT_ACCESS:undefined});
    assert.equal(rooms.status,409);
    for(const op of ['owner/pay','device/reserve','checkout','webhook','admin/close']){
      const r=await worker.fetch(new Request(base+'/api/billing/'+op,{method:'POST'}),env);
      assert.equal(r.status,op==='webhook'?503:404);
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

test('provider schema binds the exact one-time amount, product, currency, order and receipt',()=>{
  const env={BILLING_ORIGIN:'https://peerfinch.invalid',PADDLE_PRODUCT_ID:'pro_'+'a'.repeat(26)};
  const row={...PACKS[0],id:random().slice(0,32),tx:'txn_'+'b'.repeat(26)};
  const payload=orderPayload(row,env);
  assert.deepEqual(Object.keys(payload.custom_data),['peerfinch_order','pack','version']);
  assert.equal(paymentLink(env,row.tx),env.BILLING_ORIGIN+'/checkout/?_ptxn='+row.tx);
  assert.throws(()=>paymentLink(env,'../other'));
  assert.throws(()=>orderPayload({...row,amount:69},env));
  const shape={...payload,id:row.tx,status:'completed',
    details:{totals:{total:'114',grand_total:'114',currency_code:'USD',discount:'0'}},
    payments:[{amount:'114',captured_at:'2026-03-20T11:00:00Z',status:'captured'}]};
  assert.equal(validateTransaction(shape,row,env),row.tx);
  for(const change of [
    s=>s.custom_data.peerfinch_order=random(),s=>s.custom_data.pack='relay-10',s=>s.custom_data.version='old',s=>s.details.totals.grand_total='126',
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
  // Real workerd SQLite without outbound connectivity or payment keys.
  // Only this test module can exercise the lazy expiry path with a future clock.
  const config=JSON.parse(readFileSync('wrangler.jsonc','utf8'));
  const external=[];
  const code=random();
  const mf=new Miniflare(convertV4MiniflareOptions({
    host:'127.0.0.1',cf:false,compatibilityDate:config.compatibility_date,
    bindings:{PACK_INVITATION_HASH:await digest(code),PACK_SERVICE:'enabled',ROOMS:'test-binding'},
    durableObjects:{LEDGER:{className:'TestLedger',useSQLite:true}},
    modules:[{type:'ESModule',path:'unit-ledger.mjs',contents:`
      import {PilotLedger,reply} from './ledger.mjs';
      import {expire} from './capacity.mjs';
      export class TestLedger extends PilotLedger {
        async fetch(req){
          if(new URL(req.url).pathname==='/advance'){
            const {body}=await req.json();
            this.tx(()=>expire(this,Date.now()+body.ms));
            return reply({ok:true});
          }
          return super.fetch(req);
        }
      }
      export default {fetch(req,env){return env.LEDGER.get(env.LEDGER.idFromName('isolated')).fetch(req)}};
    `},...['ledger','pricing','paddle','capacity'].map(name=>({type:'ESModule',path:name+'.mjs',
      contents:readFileSync('worker/'+name+'.mjs','utf8')}))],
    outboundService:async request=>{external.push(request.url);throw Error('Outbound blocked');}
  }));
  const uid=random().slice(0,32);
  const post=async(op,body={},account=uid,expected=200)=>{
    const res=await mf.dispatchFetch('https://unit.invalid/'+op,{method:'POST',body:JSON.stringify({uid:account,body})});
    const data=await res.json();
    if(expected)assert.equal(res.status,expected,op+' '+(data.error||'unexpected success'));
    return data;
  };
  const pair=generateKeyPairSync('ed25519');
  const recipient=pair.publicKey.export({type:'spki',format:'der'}).subarray(-32).toString('base64');
  const entry={ref:random(),bytes:630000000,limit:GB,once:false,permit:random().slice(0,32),recipient};
  const open=async(ticket,role,expected=200)=>post('open',{id:ticket.id,role,hash:await digest(ticket[role])},null,expected);
  const receipt=(id,{ref,bytes},key=pair.privateKey)=>({id,ref,bytes,signature:
    sign(null,Buffer.from(['PeerFinch prepaid receipt v1',id,ref,bytes].join('\n')),key).toString('base64')});
  try{await run({code,uid,post,entry,open,receipt});assert.deepEqual(external,[])}
  finally{await mf.dispose()}
}

test('a gift can be claimed once across different accounts and never becomes a sale',async()=>{
  await withLedger(async({code,post,uid,entry})=>{
    const other=random().slice(0,32);
    assert.equal((await post('include',{code:random()},uid,403)).error,'invalid_invite');
    assert.equal((await post('reserve',entry,uid,409)).error,'insufficient_data');
    await post('include',{code});
    await post('include',{code});
    await post('include',{code},other,409);
    await post('include',{code,bytes:3*GB},uid,404);
    const overview=await post('view');
    assert.deepEqual([overview.issued,overview.available,overview.held,overview.spent],[GB,GB,0,0]);
    assert.equal((await post('view',{},other)).issued,0);
    assert.equal(overview.purchases.length,1);
    const gift=overview.purchases[0];
    assert.equal(gift.paid,null);
    assert.equal(gift.amount,0);
    const report=await post('admin/summary',{period:new Date().toISOString().slice(0,7)},null);
    assert.deepEqual(report.orders,[]);
    assert(!JSON.stringify(overview).includes(code));
    const {sku,version,amount}=PACKS[1];
    assert.equal((await post('buy',{sku,amount,version,request:random().slice(0,32)},uid,503)).error,'sales_closed');
    assert.equal((await post('view')).purchases.length,1);
    await post('checkout',{tx:'txn_'+random().slice(0,26)},uid,404);
    await post('admin/close',{},null,404);
  });
});

test('concurrent reservations cannot overdraw and another account cannot release a hold',async()=>{
  await withLedger(async({code,post,uid,entry})=>{
    await post('include',{code});
    const requests=[entry,{...entry,ref:random(),permit:random().slice(0,32)}];
    const results=await Promise.all(requests.map(r=>post('reserve',r,uid,0)));
    const index=results.findIndex(r=>r.id);
    assert(index>=0);
    const active=requests[index],id=results[index].id;
    assert.equal(results[1-index].error,'insufficient_data');
    const release={id,ref:active.ref};
    await post('release',release,random().slice(0,32));
    await post('delete',{},uid,409);
    assert.equal((await post('reserve',active,uid,409)).error,'already_reserved');
    const overview=await post('view');
    assert.equal(overview.available,GB-active.bytes);
    assert.equal(overview.held,active.bytes);
    for(const v of [entry.recipient,active.ref,results[index].send,results[index].receive])assert(!JSON.stringify(overview).includes(v));
    for(let i=0;i<2;i++)await post('release',release);
    assert.equal((await post('view')).available,GB);
    const repeat=await post('reserve',active);
    assert.notEqual(repeat.id,id);
    await post('release',release);
    assert.equal((await post('view')).held,active.bytes);
    await post('advance',{ms:91000});
    assert.equal((await post('view')).available,GB);
    await post('delete');
  });
});

test('both pipes must join and only the intended recipient can confirm, once',async()=>{
  await withLedger(async({code,post,uid,entry,open,receipt})=>{
    await post('include',{code});
    const ticket=await post('reserve',entry);
    const proof=receipt(ticket.id,entry);
    await post('open',{id:ticket.id,role:'receive',hash:await digest(ticket.send)},null,403);
    await open(ticket,'send');
    await open(ticket,'send',403);
    await post('saved',proof,null,409);
    await open(ticket,'receive');
    await post('saved',receipt(ticket.id,entry,generateKeyPairSync('ed25519').privateKey),null,403);
    await post('saved',{...proof,bytes:1},null,404);
    await post('saved',{...proof,ref:random()},null,404);
    await post('saved',{...proof,filename:'private.zip'},null,400);
    assert.equal((await post('view')).spent,0);
    const results=await Promise.all([post('saved',proof,null),post('saved',proof,null)]);
    assert(results.every(r=>r.state==='used'));
    await post('release',{id:ticket.id,ref:entry.ref});
    assert.equal((await post('reserve',entry,uid,409)).error,'already_delivered');
    const overview=await post('view');
    assert.deepEqual([overview.available,overview.held,overview.spent],[GB-entry.bytes,0,entry.bytes]);
    await post('advance',{ms:121*86400000});
    const archived=await post('view');
    assert.equal(archived.activity.length,0);
    assert.equal(archived.spent,entry.bytes);
    assert.equal((await post('reserve',entry,uid,409)).error,'already_delivered');
    assert.equal((await post('reserve',{...entry,ref:random()},uid,403)).error,'permission_limit');
  });
});

test('one-shot grants, expired reservations, tiny files and retry ceilings',async()=>{
  await withLedger(async({code,post,uid,entry,open,receipt})=>{
    await post('include',{code});
    const file={...entry,bytes:1,once:true};
    const first=await post('reserve',file);
    assert.equal((await post('reserve',{...file,ref:random()},uid,409)).error,'already_reserved');
    await open(first,'receive');await open(first,'send');
    await post('advance',{ms:49*3600000});
    assert.equal((await post('saved',receipt(first.id,file),null)).state,'expired');
    assert.equal((await post('view')).available,GB);
    const next=await post('reserve',file);
    await open(next,'receive');await open(next,'send');
    await post('saved',receipt(next.id,file),null);
    assert.equal((await post('view')).available,GB-1);
    assert.equal((await post('reserve',{...file,ref:random()},uid,409)).error,'one_shot_used');
    const repeated={...entry,bytes:GB-1,permit:random().slice(0,32),ref:random()};
    for(let i=0;i<3;i++){
      const {id}=await post('reserve',repeated);
      await post('release',{id,ref:repeated.ref});
    }
    assert.equal((await post('reserve',repeated,uid,429)).error,'relay_retry_limit');
    assert.equal((await post('view')).available,GB-1);
  });
});
