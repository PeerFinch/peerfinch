import assert from 'node:assert/strict';
import test from 'node:test';
import {randomBytes} from 'node:crypto';
import {ownerMail} from '../worker/mailbox.mjs';
import {mailThread} from '../worker/mail-thread.mjs';

const day=86400000;
const random=()=>randomBytes(16).toString('hex');
// Exercise the same serializer, alarm and owner projections used by workerd,
// advancing a fake clock instead of waiting for a real expiry.
function scenario(t) {
  t.mock.timers.enable({apis:['Date'],now:Date.UTC(2026,3,1)});
  const users=[random(),random()];
  const accounts=users.map((uid,i)=>({mail:{epoch:random(),peers:[],created:[]},
    agents:[{key:random(),enabled:true,name:'person'+i}],friends:[],grants:[]}));
  const db=new Map();
  const storage={
    get:key=>structuredClone(db.get(key)),
    put:(k,v)=>db.set(k,structuredClone(v)),
    delete:k=>db.delete(k),
    deleteAll(){db.clear();this.alarm=undefined},
    setAlarm(time){this.alarm=time},
    deleteAlarm(){this.alarm=undefined},
    transaction(run){return run(this)}
  };
  const env={ACCOUNTS:{
    idFromName:id=>id,
    get:id=>({async fetch(url,init){
      const i=users.indexOf(id.split(':')[1]);
      const op=new URL(url).pathname.slice('/owner/'.length);
      const input=JSON.parse(init.body);
      const a=structuredClone(accounts[i]);
      if (env.reject?.(i,op)) return Response.json({error:'unavailable'},{status:503});
      const {result,changed}=ownerMail(a,op,input);
      if (changed) accounts[i]=a;
      return Response.json({...result,contacts_v2:true});
    }})
  }};
  const act=(i,op,params={},permit={})=>{
    const uid=users[i],to=users[1-i];
    return mailThread(storage,env,'contacts',{uid,to,action:{op,peer:'pf_'+to,...params},
      permit:{id:accounts[i].mail.peers[0]?.id,epoch:accounts[i].mail.epoch,...permit}});
  };
  const alarm=()=>mailThread(storage,env,'refresh',{});
  const connect=async()=>{
    const {id}=await act(0,'request');
    await act(1,'accept',{id});
    return id;
  };
  return {act,accounts,storage,alarm,connect,env};
}

test('the pair serializer refuses retired operations and extra note fields before touching state',async t=>{
  const {act,storage,connect}=scenario(t);
  const id=await connect();
  const before=storage.get('record');
  for (const op of ['enable','disable','send','read','done','delete']) {
    await assert.rejects(act(0,op,{id,text:'not a note'}),{code:'account_mail_retired'});
  }
  for (const op of ['request','share','apply','confirm','thread','claim']) {
    await assert.rejects(act(0,op,{text:'not a note'}),{code:'invalid_request'});
  }
  assert.deepEqual(storage.get('record'),before);
  assert(!('messages' in before) && !('retired' in before));
});

test('repair interrupted during legacy cleanup keeps the last committed links and blocks text',async t=>{
  const {act,accounts,storage,alarm,connect,env}=scenario(t);
  await connect();
  const {id}=await act(0,'share',{},{card:accounts[0].agents[0]});
  await act(1,'apply',{id},{card:accounts[1].agents[0]});
  await act(0,'confirm',{id});
  const row=storage.get('record');
  delete row.contacts_v2;
  row.messages=[{id:random(),at:Date.now(),text:'retired body'}];
  row.retired=[{nonce:random(),at:Date.now()}];
  storage.put('record',row);
  const grants=accounts.map(a=>structuredClone(a.grants));
  env.reject=(i,op)=>op==='mail/project' && i===1;
  await assert.rejects(alarm(),{code:'unavailable'});
  assert(storage.get('repair'));
  assert(!JSON.stringify(storage.get('repair')).includes('retired body'));
  assert(!JSON.stringify(storage.get('record')).includes('retired body'));
  const hidden={messages:row.messages,retired:row.retired};
  assert.deepEqual(storage.get('legacyMail'),hidden);
  const deadline=Date.now()+30*day;
  assert.equal(storage.alarm,Date.now()+30000);
  t.mock.timers.tick(30000);
  delete env.reject;
  await alarm();
  assert.deepEqual(accounts.map(a=>a.grants),grants);
  assert.equal(storage.get('repair'),undefined);
  assert.equal(storage.alarm,deadline);
  assert.deepEqual(storage.get('legacyMail'),hidden);
  assert(!('messages' in storage.get('record')) && !('retired' in storage.get('record')));
  assert.deepEqual((await act(0,'thread')).messages,[]);
  assert.equal((await act(1,'thread')).cards[0].id,id);
  t.mock.timers.tick(deadline-Date.now());
  await alarm();
  assert.equal(storage.get('legacyMail'),undefined);
  assert.equal(storage.get('legacyDue'),undefined);
  assert.equal(storage.alarm,undefined);
  assert.deepEqual(accounts.map(a=>a.grants),grants);
});

test('V1 bodies and withdrawn nonces expire individually from original send times alongside card deadlines',async t=>{
  const {act,accounts,storage,alarm,connect}=scenario(t);
  await connect();
  const now=Date.now();
  const entry=age=>({id:random(),nonce:random(),at:now-age});
  const older={...entry(29*day),text:'one day left'};
  const newer={...entry(10*day),text:'twenty days left'};
  const retired=entry(28*day);
  const row=storage.get('record');
  delete row.contacts_v2;
  row.messages=[{...entry(31*day),text:'already expired'},older,newer];
  row.retired=[entry(30*day),retired];
  storage.put('record',row);
  const hidden=(messages,retired,wake)=>{
    assert.deepEqual(storage.get('legacyMail'),messages.length||retired.length?{messages,retired}:undefined);
    assert.equal(storage.get('legacyDue'),wake);
  };
  assert.deepEqual((await act(0,'thread')).messages,[]);
  hidden([older,newer],[retired],now+day);
  assert.equal(storage.alarm,now+day);
  await act(1,'share',{},{card:accounts[1].agents[0]});
  assert.equal(storage.alarm,now+day);
  t.mock.timers.tick(day-1);
  assert.deepEqual((await act(1,'thread')).messages,[]);
  hidden([older,newer],[retired],now+day);
  t.mock.timers.tick(1);
  await alarm();
  hidden([newer],[retired],now+2*day);
  assert.equal(storage.alarm,now+2*day);
  t.mock.timers.tick(day);
  await alarm();
  hidden([newer],[],now+20*day);
  assert.equal(storage.alarm,now+7*day);
  t.mock.timers.tick(5*day);
  await alarm();
  assert.deepEqual((await act(0,'thread')).cards,[]);
  hidden([newer],[],now+20*day);
  assert.equal(storage.alarm,now+20*day);
  t.mock.timers.tick(13*day);
  await alarm();
  hidden([],[],undefined);
  assert.equal(storage.alarm,undefined);
  assert.equal(storage.get('record').state,'friend');
});

test('a failed owner lookup or a retry cannot defer an earlier legacy deadline',async t=>{
  const {storage,alarm,connect,env}=scenario(t);
  await connect();
  const row=storage.get('record');
  delete row.contacts_v2;
  row.messages=[{id:random(),at:Date.now()-30*day+5000,text:'expires before repair'}];
  row.retired=[{nonce:random(),at:Date.now()-30*day+60000}];
  storage.put('record',row);
  env.reject=(_,op)=>op==='mail/status';
  await assert.rejects(alarm(),{code:'unavailable'});
  assert.deepEqual(storage.get('legacyMail'),{messages:row.messages,retired:row.retired});
  assert.equal(storage.alarm,Date.now()+5000);
  assert(storage.get('repair'));
  t.mock.timers.tick(5000);
  await assert.rejects(alarm(),{code:'unavailable'});
  assert.deepEqual(storage.get('legacyMail'),{messages:[],retired:row.retired});
  assert.equal(storage.alarm,Date.now()+30000);
  t.mock.timers.tick(30000);
  await assert.rejects(alarm(),{code:'unavailable'});
  assert.equal(storage.alarm,Date.now()+25000);
  t.mock.timers.tick(25000);
  await assert.rejects(alarm(),{code:'unavailable'});
  assert.equal(storage.get('legacyMail'),undefined);
  assert.equal(storage.get('legacyDue'),undefined);
  delete env.reject;
  await alarm();
  assert.equal(storage.get('repair'),undefined);
  assert.equal(storage.alarm,undefined);
});

test('repair of a failed new request leaves the removed relationship’s original deadline alone',async t=>{
  const {act,storage,alarm,connect,env}=scenario(t);
  const id=await connect();
  const row=storage.get('record');
  delete row.contacts_v2;
  row.messages=[{id:random(),at:Date.now()-29*day,text:'retained for one more day'}];
  row.retired=[];
  storage.put('record',row);
  const deadline=Date.now()+day;
  await act(0,'remove',{id});
  env.reject=(i,op)=>op==='mail/project' && i===1;
  await assert.rejects(act(0,'request'),{code:'unavailable'});
  assert(storage.get('repair'));
  assert.equal(storage.get('record'),undefined);
  assert.equal(storage.alarm,Date.now()+30000);
  t.mock.timers.tick(30000);
  delete env.reject;
  await alarm();
  assert.equal(storage.get('repair'),undefined);
  assert.deepEqual(storage.get('legacyMail').messages,row.messages);
  assert.equal(storage.alarm,deadline);
  t.mock.timers.tick(deadline-Date.now());
  await alarm();
  assert.equal(storage.get('legacyMail'),undefined);
  assert.equal(storage.alarm,undefined);
});

test('pending requests and unanswered cards expire after seven days, linked cards can be revoked',async t=>{
  const {act,accounts,storage,alarm,connect}=scenario(t);
  const {id}=await act(0,'request');
  t.mock.timers.tick(7*day);
  await alarm();
  assert.equal(storage.get('record'),undefined);
  assert(accounts.every(a=>a.mail.peers.length===0));
  await assert.rejects(act(1,'accept',{id}),{code:'not_found'});
  await connect();
  const share=async()=>{
    const {id}=await act(0,'share',{},{card:accounts[0].agents[0]});
    await act(1,'apply',{id},{card:accounts[1].agents[0]});
    return id;
  };
  const expired=await share();
  t.mock.timers.tick(7*day);
  await assert.rejects(act(0,'confirm',{id:expired}),{code:'not_found'});
  assert.equal(accounts[0].mail.peers[0].pending,0);
  const link=await share();
  await act(0,'confirm',{id:link});
  t.mock.timers.tick(30*day);
  assert.equal((await act(1,'thread')).cards[0].state,'linked');
  await act(1,'revoke',{id:link});
  assert(accounts.every(a=>!a.grants.length && !a.friends.length));
});

test('a crash between directory writes recovers from a metadata-only journal',async t=>{
  const {act,accounts,storage,alarm,connect,env}=scenario(t);
  await connect();
  const {id}=await act(0,'share',{},{card:accounts[0].agents[0]});
  await act(1,'apply',{id},{card:accounts[1].agents[0]});
  let crashed=false;
  env.reject=(i,op)=>op==='mail/project' && (crashed||i===1 && (crashed=true));
  await assert.rejects(act(0,'confirm',{id}),{code:'unavailable'});
  assert(storage.get('repair'));
  assert.equal(storage.get('record').cards[0].state,'requested');
  assert(!JSON.stringify(storage.get('repair')).includes(accounts[0].agents[0].key));
  delete env.reject;
  t.mock.timers.tick(30000);
  await alarm();
  assert.equal(storage.get('repair'),undefined);
  assert(accounts.every(a=>!a.grants.length && !a.friends.length));
  // The failed attempt has not consumed the original confirmation.
  await act(0,'confirm',{id});
  assert(accounts.every(a=>a.grants.length===1 && a.grants[0].policy==='both'));
});
