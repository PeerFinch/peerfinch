import {readFileSync} from 'node:fs';
import {randomBytes} from 'node:crypto';
import {buildSync} from 'esbuild';
import test from 'node:test';
import assert from 'node:assert/strict';
import {Miniflare,convertV4MiniflareOptions} from 'miniflare';
import worker from '../worker/index.mjs';
import {digest} from '../worker/paddle.mjs';
import {PACKS} from '../worker/pricing.mjs';
import {parseCommand} from '../scripts/operator.mjs';

const origin='https://review.invalid';
const random=()=>randomBytes(32).toString('hex');
test('public review has English and Chinese pages, no live gateway, and no public contact collection by default',async()=>{
  for(const slug of ['pricing','terms','privacy','refunds','checkout','support']){
    const url=origin+'/'+slug+'/';
    const en=await worker.fetch(new Request(url),{});
    assert.equal(en.status,200);
    assert.equal(en.headers.get('referrer-policy'),'no-referrer');
    assert.equal(en.headers.get('cache-control'),'no-store, no-transform');
    assert.match(en.headers.get('content-security-policy'),/frame-ancestors 'none'/);
    assert.doesNotMatch(en.headers.get('content-security-policy'),/paddle/);
    const body=await en.text();
    assert.doesNotMatch(body,/\p{Script=Han}/u);
    assert.doesNotMatch(body,/statement|month.end|paid later|billing command/i);
    assert.doesNotMatch(body,/paddle\.js|<form|<script|<iframe|type="email"/i);
    assert.match(body,/<a [^>]*href="\/privacy\/"/);
    if(slug==='pricing')assert.match(body,/\$114\.00/);
    const cn=await (await worker.fetch(new Request(url+'?lang=zh'),{})).text();
    assert.doesNotMatch(cn,/账单|月末|月结|后付费/);
    if(slug!=='checkout')assert.match(cn,/\p{Script=Han}/u);
    const redirect=await worker.fetch(new Request(url.slice(0,-1)),{});
    assert.equal(redirect.status,308);assert.equal(redirect.headers.get('location'),url);
  }
  const view=await worker.fetch(new Request(origin+'/api/store'),{});
  assert.deepEqual(await view.json(),{billing:false,model:'prepaid',packs:PACKS,prepaidRelay:false,rate:null,support:false});
  assert.equal((await worker.fetch(new Request(origin+'/api/support/request',{method:'POST'}),{})).status,503);
  const env={RELAY_BILLING:'review',PILOT_ACCESS:random(),TURN_API_TOKEN:random(),TURN_KEY_ID:'key'};
  const conf=await (await worker.fetch(new Request(origin+'/api/config'),env)).json();
  assert.equal(conf.available,false);
  assert.equal(conf.turn,false);
});

test('support handles contact requests without accepting chat, files or agent credentials',async()=>{
  const token=random(),pilot=random(),config=JSON.parse(readFileSync('wrangler.jsonc','utf8'));
  const mf=new Miniflare(convertV4MiniflareOptions({
    host:'127.0.0.1',cf:false,compatibilityDate:config.compatibility_date,
    bindings:{SUPPORT_ORIGIN:origin,SUPPORT_ADMIN:token,PILOT_ACCESS:pilot,RELAY_BILLING:'review'},
    durableObjects:{SUPPORT:{className:'ContactDesk',useSQLite:true}},
    modules:[{type:'ESModule',path:'index.mjs',contents:buildSync({entryPoints:['worker/index.mjs'],
      platform:'browser',format:'esm',bundle:true,write:false}).outputFiles[0].text}],
    outboundService:async()=>{throw Error('No providers in a review test')}
  }));
  const call=async(op,body,key,from=origin)=>{
    const res=await mf.dispatchFetch(origin+'/api/support/'+op,{method:'POST',body:JSON.stringify(body),
      headers:{Origin:from,'Content-Type':'application/json',...(key?{Authorization:'Bearer '+key}:{})}});
    return [res.status,await res.json()];
  };
  try{
    const info=await mf.dispatchFetch(origin+'/api/store');
    assert.deepEqual(await info.json(),{billing:false,model:'prepaid',packs:PACKS,prepaidRelay:false,rate:null,support:true});
    const doc=await (await mf.dispatchFetch(origin+'/support/')).text();
    assert.match(doc,/<form id="contact" method="post" action="\/api\/support\/request">/);
    assert(!doc.includes(token));
    const form={topic:'receipt',email:'test@example.invalid',invoice:'',consent:true};
    for(const extra of [{message:'test'},{file:'data'},{consent:false},{invoice:'confidential'},{email:'\nemail@example.invalid'},{topic:'bad'}])
      assert.equal((await call('request',{...form,...extra}))[0],400);
    assert.equal((await call('request',form,undefined,'https://other.invalid'))[0],403);
    const [code,result]=await call('request',form);
    assert.equal(code,201);assert.match(result.ticket,/^[a-f0-9]{32}$/);
    assert.equal((await call('list',{},pilot))[0],403);
    const records=(await call('list',{},token))[1].requests;
    assert.equal(records.length,1);
    assert.deepEqual(Object.keys(records[0]).sort(),['created','email','id','invoice','topic']);
    assert.equal((await call('resolve',{id:result.ticket},token))[0],200);
    assert.equal((await call('list',{},token))[1].requests.length,0);
    for(let i=0;i<4;i++)assert.equal((await call('request',form))[0],201);
    assert.equal((await call('request',form))[0],429);
  } finally {await mf.dispose()}
});

test('the public mail link belongs only to the approved host and never reveals a forwarding destination',async()=>{
  const site='https://peerfinch.com';
  const env={SUPPORT_ORIGIN:site,SUPPORT_ADMIN:random(),SUPPORT_EMAIL:'support@peerfinch.com'};
  for(const lang of ['en','zh']){
    const req=new Request(site+'/support/?lang='+lang);
    const html=await (await worker.fetch(req,env)).text();
    assert.equal((html.match(/mailto:support@peerfinch\.com/g)||[]).length,1);
    assert(!html.includes(env.SUPPORT_ADMIN));
    const other=await (await worker.fetch(new Request(origin+'/support/'),{...env,SUPPORT_ORIGIN:origin})).text();
    assert(!other.includes('mailto:'));
    const disabled=await (await worker.fetch(req,{...env,SUPPORT_EMAIL:'private@example.invalid'})).text();
    assert(!disabled.includes('mailto:')&&!disabled.includes('private@example.invalid'));
    const privacy=await (await worker.fetch(new Request(site+'/privacy/?lang='+lang),env)).text();
    assert.match(privacy,lang==='en'?/website form only/:/仅适用于网站表单/);
  }
});

test('the operator can inspect transactions but cannot mint credits or close a month',()=>{
  for(const cmd of [['close','2026-02','10','500','50','CLOSE 2026-02'],['verify','paid'],['settle'],
    ['mark-paid'],['enroll',random()],['include'],['summary','2026-13'],['reconcile',random(),'test']])
    assert.throws(()=>parseCommand(cmd));
  assert.equal(parseCommand(['summary','2026-12']).body.period,'2026-12');
  const id=random().slice(0,32),tx='txn_'+random().slice(0,26);
  assert.deepEqual(parseCommand(['reconcile',id,tx]).body,{id,tx});
  assert.deepEqual(parseCommand(['support']).body,{});
  assert.deepEqual(parseCommand(['resolve',id]).body,{id});
});
