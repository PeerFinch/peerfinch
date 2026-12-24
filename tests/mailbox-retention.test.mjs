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
      return Response.json(result);
    }})
  }};
  const act=(i,op,params={},permit={})=>{
    const uid=users[i],to=users[1-i];
    return mailThread(storage,env,'act',{uid,to,action:{op,peer:'pf_'+to,...params},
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

test('a full thread protects unread mail, paginates and purges expired messages and tombstones',async t=>{
  const {act,accounts,storage,alarm,connect}=scenario(t);
  await connect();
  const start=Date.now();
  const ids=[];
  const nonce=random();
  for (let i=0;i<100;i++) {
    const m=await act(0,'send',{nonce:i?random():nonce,text:'message '+i});
    ids.push(m.id);
  }
  assert.equal(storage.alarm,start+30*day);
  await assert.rejects(act(0,'send',{nonce:random(),text:'new'}),{code:'mailbox_full'});
  assert.equal(accounts[1].mail.peers[0].unread,100);
  let before,got=[];
  for (let i=0;i<5;i++) {
    const page=await act(1,'thread',{before});
    assert.equal(page.messages.length,20);
    assert.equal(page.more,i<4);
    before=page.messages[0].id;
    got=page.messages.map(m=>m.id).concat(got);
  }
  assert.deepEqual(got,ids);
  const claimed=await act(1,'claim',{limit:20});
  assert.equal(claimed.items.length,20);
  assert.equal(accounts[1].mail.peers[0].available,true);
  await act(1,'done',{id:ids[0]});
  t.mock.timers.tick(day);
  const next=await act(0,'send',{nonce:random(),text:'later'});
  assert.equal(accounts[1].mail.peers[0].unread,100);
  assert.equal((await act(0,'send',{nonce,text:'message 0'})).id,ids[0]);
  assert.equal(storage.get('record').retired.length,1);
  assert(!JSON.stringify(storage.get('record').retired).includes('message 0'));
  t.mock.timers.tick(29*day);
  await alarm();
  assert.equal(storage.get('record').retired.length,0);
  assert.equal(accounts[1].mail.peers[0].unread,1);
  assert.equal(storage.alarm,start+31*day);
  assert.deepEqual((await act(1,'thread')).messages.map(m=>m.id),[next.id]);
  t.mock.timers.tick(day);
  await alarm();
  assert.equal((await act(1,'thread')).messages.length,0);
  assert.equal(accounts[1].mail.peers[0].pending,0);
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
