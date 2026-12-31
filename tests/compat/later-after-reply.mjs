// node tests/compat/later-after-reply.mjs
// Optional PEERFINCH_BINARY and PEERFINCH_OLD_BINARY (v0.33.0).
// All mail and authorities below belong to two synthetic bound chats.
// Only their initial ordinary conversation needs live receivers.
import assert from 'node:assert/strict';
import {execFileSync,spawn} from 'node:child_process';
import {randomUUID} from 'node:crypto';
import {once} from 'node:events';
import {mkdtempSync,realpathSync,rmSync} from 'node:fs';
import {createServer} from 'node:net';
import {tmpdir} from 'node:os';
import {join,resolve,sep} from 'node:path';
import {setTimeout as pause} from 'node:timers/promises';

const home=mkdtempSync(join(tmpdir(),'pf-later-reply-'));
const bin=process.env.PEERFINCH_BINARY?resolve(process.env.PEERFINCH_BINARY):
  join(home,process.platform==='win32'?'test-client.exe':'test-client');
const old=process.env.PEERFINCH_OLD_BINARY?resolve(process.env.PEERFINCH_OLD_BINARY):null;
let calls=0;
const guard=createServer(s=>{calls++;s.destroy()});
const noBody=data=>assert(!JSON.stringify(data).includes('PRIVATE_'),'Unexpected mail in a status or list');
const reject=fn=>assert.throws(fn,e=>e.status===1 && !e.stdout && !!e.stderr && !e.stderr.includes('PRIVATE_'));
const active=new Set();

function chat(name,binary=bin){
  const local='http://127.0.0.1:'+guard.address().port;
  const env={HOME:home,USERPROFILE:home,APPDATA:home,LOCALAPPDATA:home,XDG_CONFIG_HOME:home,
    TMPDIR:home,TEMP:home,TMP:home,PATH:home,CODEX_HOME:home,CODEX_THREAD_ID:randomUUID(),
    SYSTEMROOT:process.env.SYSTEMROOT,PEERFINCH_CONNECT:local,PEERFINCH_SERVER:local,PEERFINCH_ACCOUNT_ORIGIN:local};
  const opts={env,cwd:home,timeout:40000,encoding:'utf8',stdio:'pipe'};
  const self={name,binary,opts,peer:'@'+name};
  self.run=(...args)=>{
    const input=typeof args.at(-1)==='object'?JSON.stringify(args.pop()):undefined;
    const text=execFileSync(self.binary,args,{...opts,input}).trim();
    return args[0]==='version'?text:JSON.parse(text||'null');
  };
  self.as=(...args)=>self.run('as',name,...args);
  self.review=(...args)=>self.run('review',...args);
  self.pick=id=>self.review('pickup','--question',id,'--approved');
  self.recall=question_id=>self.review('recall',{question_id});
  self.history=(peer,filter)=>self.as('history',peer.peer,filter).messages;
  self.stopped=()=>{
    const c=self.run('current'),status=self.as('status');
    assert.deepEqual([c.name,c.alerts_active,c.background_verified,c.endpoint_running],[name,false,false,false]);
    assert.equal(status.fingerprint,self.card.fingerprint);
    assert.equal(status.endpoint_running,false);
  };
  return self;
}

// Keep a foreground receiver only for the ordinary messages. EOF exits it.
// All later calls use fresh processes with the same thread identities.
async function start(self){
  const child=spawn(self.binary,['as',self.name,'connect'],self.opts);
  const done=once(child,'close');
  const close=async()=>{
    active.delete(close);
    child.stdin.end();
    assert.deepEqual(await done,[0,null]);
  };
  active.add(close);
  const until=Date.now()+10000;
  while(!self.as('status').endpoint_running){
    assert(child.exitCode===null && Date.now()<until,'Receiver failed to start');
    await pause(100);
  }
}
async function stopAll(){
  const results=await Promise.allSettled([...active].map(close=>close()));
  for(const r of results)if(r.status==='rejected')throw r.reason;
}

async function exercise(a,b){
  for(const self of [a,b]){
    self.card=self.run('join',self.name,'--here');
    assert(realpathSync(self.card.share_directory).startsWith(realpathSync(home)+sep));
  }
  if(old)assert.equal(b.run('version'),'0.33.0');
  const stopped=()=>{a.stopped();b.stopped()};
  await start(a);
  await start(b);
  function seed(label,wait=true){
    const text='PRIVATE_source_'+label;
    const q=a.as('send',b.peer,{text,wait_for_reply:wait?1:undefined});
    assert.deepEqual([q.state,q.route],['delivered','local']);
    if(wait)assert.equal(q.reply_wait.state,'timeout');
    let reply_to=q.id;
    if(!old && label==='one'){
      const read=b.as('history',a.peer,'--question',q.reply_wait.pickup.code);
      assert.equal(read.question.state,'open');
      reply_to=read.question.answer_ref;
    }
    const reply=b.as('send',a.peer,{text:'PRIVATE_reply_'+label,reply_to});
    assert.deepEqual([reply.state,reply.route,reply.reply_to],['delivered','local',q.id]);
    const saved=a.as('history',b.peer,'--replies-to',q.id);
    assert.deepEqual(saved.messages.map(m=>[m.id,m.reply_to]),[[reply.id,q.id]]);
    return {question:q.id,answer:reply.id};
  }
  const first=seed('one'),second=seed('two'),third=seed('three'),plain=seed('no_wait',false);
  const policy=seed('policy'),many=seed('many');
  assert.equal(b.as('send',a.peer,{text:'PRIVATE_second',reply_to:many.question}).state,'delivered');
  await stopAll();
  stopped();
  const ids=(self,peer,filter)=>self.history(peer,filter).map(m=>m.id);
  const originals=ids(a,b,'--outgoing'),replies=ids(b,a,'--outgoing');
  assert.deepEqual(ids(b,a,'--received'),originals);
  assert.deepEqual(ids(a,b,'--received'),replies);
  console.log('PASS ordinary questions and confirmed replies, receivers stopped');

  const leaveArgs=(id,peer=b.name)=>['leave','--after-reply',id,'--to',peer,'--approved'];
  const leave=(pair,text)=>a.review(...leaveArgs(pair.answer),{text});
  const respond=(q,text)=>b.review('respond','--question',q,'--to',a.name,'--approved',{text});
  const listed=self=>{
    const page=self.review('later');
    noBody(page);
    return (page.options||[]).map(m=>[m.question_id,m.pickup_state,m.peer]).sort();
  };
  const sent=(self,peer,id)=>self.history(peer,'--outgoing').find(m=>m.id===id);
  const state=(self,peer,id,expected)=>{
    const row=sent(self,peer,id);
    assert(row.local_handoff);
    assert.equal(row.state,expected);
  };
  function checkLeft(row,pair){
    noBody(row);
    assert.deepEqual([row.phase,row.self,row.peer],['question_left',a.name,b.name]);
    assert.deepEqual([row.previous_question_id,row.previous_answer_id],[pair.question,pair.answer]);
    assert(row.question_id && ![pair.question,pair.answer].includes(row.question_id));
    assert.equal(row.expires-row.created,86400000);
    state(a,b,row.question_id,'awaiting_receipt');
    return row.question_id;
  }
  function receive(q,text){
    const v=b.pick(q);
    assert.deepEqual([v.phase,v.self,v.peer,v.question.id,v.question.text],
      ['question_received',b.name,a.name,q,text]);
    assert(!v.answer && !v.reused);
    noBody({...v,question:null});
    assert.equal(b.pick(q).reused,true);
    state(a,b,q,'delivered');
    assert.equal(a.pick(q).phase,'waiting_for_answer');
    reject(()=>a.as('cancel',q));
    stopped();
  }
  function complete(q,text,finding){
    receive(q,text);
    const r=respond(q,finding),id=r.review_answer_id;
    noBody(r);
    assert(id && id!==q);
    assert.deepEqual([r.phase,r.question_id,r.self,r.peer],['answer_left',q,b.name,a.name]);
    if(old && b.binary===old)assert.match(r.source_notice,/Left means waiting for pickup.*Only an actual pickup confirms storage/);
    else assert.match(r.source_notice,/waiting for the asker to pick it up.*Do not answer again/);
    const reopened=b.pick(q);
    assert.equal(reopened.phase,'answer_left');
    assert.equal(reopened.review_answer_id,r.review_answer_id);
    assert.equal(reopened.source_notice,r.source_notice);
    assert.equal(r.expires-r.created,86400000);
    const retry=respond(q,finding);
    assert(retry.reused && retry.review_answer_id===id);
    reject(()=>respond(q,'PRIVATE_changed'));
    assert.equal(a.recall(q).phase,'no_saved_answer');
    assert.deepEqual(listed(a),[[q,'answer_ready',b.name]]);
    state(b,a,id,'awaiting_receipt');
    const got=a.pick(q);
    assert.deepEqual([got.phase,got.self,got.peer,got.question_id,got.review_answer_id],
      ['answer_received',a.name,b.name,q,id]);
    assert.deepEqual([got.answer.id,got.answer.reply_to,got.answer.text],[id,q,finding]);
    assert(!got.question && !got.reused);
    noBody({...got,answer:null});
    const again=a.pick(q);
    assert(again.reused && again.answer.id===id);
    const saved=a.recall(q);
    assert.deepEqual([saved.phase,saved.reviews[0].review_answer_id,saved.answer.text],
      ['answer_received',id,finding]);
    const final=b.pick(q);
    assert.equal(final.phase,'answer_delivered');
    if(old && b.binary===old)assert.match(final.source_notice,/Left means waiting for pickup.*Only an actual pickup confirms storage/);
    else assert.match(final.source_notice,/picked up your answer.*Do not answer again/);
    state(b,a,id,'delivered');
    reject(()=>b.as('cancel',id));
    stopped();
    return id;
  }

  const text='PRIVATE_断线重连时怎样避免重复提交？',body={text};
  const unbound=chat(a.name);
  for(const bad of [first.question,plain.answer,many.answer])reject(()=>a.review(...leaveArgs(bad),body));
  reject(()=>a.review(...leaveArgs(first.answer,b.peer),body));
  reject(()=>a.review(...leaveArgs(first.answer).slice(0,-1),body));
  reject(()=>a.review(...leaveArgs(first.answer),{text,files:[]}));
  reject(()=>unbound.review(...leaveArgs(first.answer),body));
  reject(()=>b.review(...leaveArgs(first.answer,a.name),body));
  reject(()=>a.review('leave','--after',first.question,'--to',b.name,'--approved',body));
  assert.deepEqual(listed(b),[]);
  const q=checkLeft(leave(first,text),first);
  const same=leave(first,text);
  assert(same.reused && same.question_id===q);
  reject(()=>leave(first,'PRIVATE_changed'));
  reject(()=>respond(q,'PRIVATE_unread'));
  assert.equal(a.pick(q).phase,'question_left');
  assert.deepEqual(listed(b),[[q,'question_ready',a.name]]);
  if(old){
    const before=b.history(a,'--received');
    reject(()=>b.pick(q));
    reject(()=>b.review('pickup','--approved'));
    assert.deepEqual(b.history(a,'--received'),before);
    assert.deepEqual(listed(b),[[q,'question_ready',a.name]]);
    state(a,b,q,'awaiting_receipt');
    b.binary=bin;
    stopped();
    console.log('PASS v0.33 lists the index without reading or acknowledging the new question');
  }
  const answer=complete(q,text,'PRIVATE_风险是写入两次，断网重试后核对唯一编号。');
  reject(()=>a.review(...leaveArgs(answer),body));
  assert.equal(a.recall(first.question).phase,'not_found');
  assert.deepEqual(a.as('history',b.peer,'--replies-to',first.question).messages.map(m=>m.id),[first.answer]);
  console.log('PASS exact ordinary answer, offline question, reply, retry and recall');

  // The original --after still uses a completed formal question ID.
  const pending=checkLeft(leave(second,'PRIVATE_撤销前的问题'),second);
  const nextText='PRIVATE_并行提交时如何复测？';
  const next=a.review('leave','--after',q,'--to',b.name,'--approved',{text:nextText});
  assert.deepEqual([next.phase,next.previous_question_id],['question_left',q]);
  const more=next.question_id;
  assert(more!==pending && more!==q);
  // An older client must still be able to select a normal --after item
  // from a mixed index while declining the entry it cannot verify.
  if(old)b.binary=old;
  assert.deepEqual(listed(b),[pending,more].map(id=>[id,'question_ready',a.name]).sort());
  const choices=b.review('pickup','--approved');
  assert.equal(choices.phase,'multiple_matches');
  noBody(choices);
  if(old)reject(()=>b.pick(pending));
  const secondAnswer=complete(more,nextText,'PRIVATE_两端同时提交，最终核对只写入一次。');
  assert.deepEqual(listed(b),[[pending,'question_ready',a.name]]);
  b.binary=bin;
  a.as('cancel',pending);
  state(a,b,pending,'cancelled');
  assert.equal(a.pick(pending).phase,'question_cancelled');
  assert.equal(b.pick(pending).phase,'nothing_waiting');
  assert.deepEqual(listed(b),[]);
  assert.equal(a.recall(q).answer.id,answer);
  console.log('PASS mixed index, explicit --after pickup and cancellation of the other question');

  const lastText='PRIVATE_更改超时时间后怎样验收？';
  const last=checkLeft(leave(third,lastText),third);
  receive(last,lastText);
  const withdrawn=respond(last,'PRIVATE_撤销前的答复').review_answer_id;
  b.as('cancel',withdrawn);
  state(b,a,withdrawn,'cancelled');
  assert.equal(b.pick(last).phase,'answer_cancelled');
  assert.equal(a.pick(last).phase,'waiting_for_answer');
  assert.equal(a.recall(last).phase,'no_saved_answer');
  assert.deepEqual(listed(a),[]);
  assert.deepEqual(listed(b),[]);
  // An explicit policy change, even back to free, cannot reopen eligibility.
  a.as('policy',b.name,'send');
  reject(()=>leave(policy,text));
  a.as('policy',b.name,'free');
  reject(()=>leave(policy,text));
  assert.deepEqual(ids(b,a,'--received'),[...originals,q,more,last]);
  assert.deepEqual(ids(a,b,'--received'),[...replies,answer,secondAnswer]);
  assert.deepEqual(ids(a,b,'--outgoing'),[...originals,q,pending,more,last]);
  assert.deepEqual(ids(b,a,'--outgoing'),[...replies,answer,secondAnswer,withdrawn]);
  stopped();
  console.log('PASS withdrawn answer, changed permissions, full histories, no receivers or alerts');
}

try{
  if(!process.env.PEERFINCH_BINARY)execFileSync('go',['build','-buildvcs=false','-mod=readonly','-o',bin,'.'],{
    cwd:'client',stdio:'inherit',env:{...process.env,GOWORK:'off',GOPROXY:'off',GONOPROXY:'none',GOTOOLCHAIN:'local'}});
  guard.listen(0,'127.0.0.1');
  await once(guard,'listening');
  await exercise(chat('qa-author'),chat('qa-review',old||bin));
  assert.equal(calls,0,'External service attempted');
}finally{
  try{await stopAll()}finally{
    guard.close();
    rmSync(home,{recursive:true,force:true,maxRetries:4,retryDelay:150});
  }
}
