// node --test tests/compat/ask-restart.mjs (optional PEERFINCH_BINARY). No host or account required.
import assert from 'node:assert/strict';
import {execFile} from 'node:child_process';
import {randomUUID} from 'node:crypto';
import {once} from 'node:events';
import {mkdtempSync,realpathSync,rmSync} from 'node:fs';
import {createServer} from 'node:net';
import {tmpdir} from 'node:os';
import {join,resolve,sep} from 'node:path';
import test from 'node:test';
import {setTimeout as pause} from 'node:timers/promises';
import {promisify} from 'node:util';

const exec=promisify(execFile);
async function until(label,check){
  const end=Date.now()+20000;
  do{
    const value=await check();
    if(value)return value;
    await pause(100);
  }while(Date.now()<end);
  assert.fail('Timed out waiting for '+label);
}

test('A queued follow-up survives shutdown and a rename, then receives one answer by ID',async t=>{
  const home=mkdtempSync(join(tmpdir(),'pf-ask-'));
  const bin=process.env.PEERFINCH_BINARY ? resolve(process.env.PEERFINCH_BINARY) :
    join(home, process.platform==='win32' ? 'pf-client.exe' : 'pf-client');
  const agents=[];
  let calls=0;
  const guard=createServer(socket=>{calls++;socket.destroy()});
  t.after(async()=>{
    try{
      const results=await Promise.allSettled(agents.map(run=>run('stop')));
      for(const r of results)assert.equal(r.status,'fulfilled','Failed to stop test receiver');
      assert.equal(calls,0,'Unexpected call to a configured service');
    }finally{
      guard.close();
      rmSync(home,{recursive:true,force:true,maxRetries:5});
    }
  });
  if(!process.env.PEERFINCH_BINARY){
    await exec('go',['build','-buildvcs=false','-mod=readonly','-o',bin,'.'],
      {cwd:'client',env:{...process.env,GOWORK:'off',GOPROXY:'off',GOTELEMETRY:'off'}});
  }
  guard.listen(0,'127.0.0.1');
  await once(guard,'listening');
  const local='http://127.0.0.1:'+guard.address().port;
  const env={HOME:home,USERPROFILE:home,APPDATA:home,LOCALAPPDATA:home,XDG_CONFIG_HOME:home,
    XDG_DATA_HOME:home,XDG_STATE_HOME:home,XDG_CACHE_HOME:home,TMPDIR:home,TEMP:home,TMP:home,
    CODEX_HOME:home,PATH:home,SYSTEMROOT:process.env.SYSTEMROOT,
    PEERFINCH_CONNECT:local,PEERFINCH_SERVER:local,PEERFINCH_ACCOUNT_ORIGIN:local};
  async function joinChat(alias){
    const options={cwd:home,env:{...env,CLAUDE_CODE_SESSION_ID:randomUUID()},timeout:40000};
    const cli=async(...args)=>{
      const data=typeof args.at(-1)==='object'?JSON.stringify(args.pop()):undefined;
      const call=exec(bin,args,options);
      // A deliberate duplicate can be refused before the JSON pipe closes.
      call.child.stdin.on('error',err=>{if(err.code!=='EPIPE')throw err});
      call.child.stdin.end(data);
      return JSON.parse((await call).stdout.trim()||'null');
    };
    const initial=await cli('current');
    assert(initial.can_bind_here && !initial.name);
    const {name}=await cli('join','--online','--brief','--here');
    const run=(...args)=>cli('as',name,...args);
    agents.push(run);
    assert(realpathSync((await run('me')).share_directory).startsWith(realpathSync(home)+sep));
    await run('alias','self',alias);
    const ready=await cli('ready');
    assert(ready.this_chat && ready.self===name && ready.endpoint_running && !ready.alerts_active);
    assert.equal(ready.account_status,'signed_out');
    return {cli,run,name,handle:'@'+name};
  }
  const a=await joinChat('Builder'),b=await joinChat('Reviewer');
  const replies=id=>a.run('history',b.handle,'--replies-to',id);
  const pickup=code=>b.run('history',a.handle,'--question',code);
  const stopBoth=async()=>{
    for(const chat of [a,b])assert.equal((await chat.run('stop')).endpoint_running,false);
  };
  await until('initial local connection',async()=>(await a.cli('ready')).local_agent?.connection==='local');
  const q=await a.run('send',b.handle,{text:'Can autosave lose a change?',wait_for_reply:1});
  assert.equal(q.state,'delivered');
  assert.equal(q.reply_wait.state,'timeout');
  const first=await pickup(q.reply_wait.pickup.code);
  assert.equal(first.messages[0].id,q.id);
  const r=await b.run('send',a.handle,{text:'Check out-of-order writes.',reply_to:first.question.answer_ref});
  assert.equal(r.state,'delivered');
  assert.equal(r.reply_to,q.id);

  // The original handle still identifies B. Permission survives the shutdown.
  await stopBoth();
  await b.run('alias','self','Renamed reviewer');
  const ready=await a.cli('ready');
  assert(ready.this_chat && ready.self===a.name && !ready.endpoint_running);
  const [peer]=(await a.run('contacts')).contacts;
  assert(peer.mine && peer.on_device && peer.can_message && peer.policy==='free');
  assert.equal(peer.name,b.name);
  assert.equal(peer.display_name,'Renamed reviewer');
  const original=await replies(q.id);
  assert.equal(original.parent_delivery.state,'delivered');
  assert.deepEqual(original.messages.map(m=>[m.from,m.id,m.reply_to]),[[b.name,r.id,q.id]]);

  // The 60-second reply window begins only after delivery. Never resend on a miss.
  const text='Saves are serialized. Which risk remains?';
  const next=await a.run('send',b.handle,{text,follow_up_to:r.id,wait_for_reply:60});
  assert.equal(next.follow_up_to,r.id);
  assert.equal(next.to,b.name);
  assert.equal(next.state,'queued');
  assert.equal(next.reply_wait.state,'delivery_unconfirmed');
  assert.equal(next.reply_wait.pickup,undefined);
  assert.equal(next.pending_delivery.next_action,'start_sender');
  async function stillQueued(){
    const view=await replies(next.id);
    assert.equal(view.endpoint_running,false);
    assert.equal(view.parent_delivery.id,next.id);
    assert.equal(view.parent_delivery.state,'queued');
    assert.equal(view.parent_delivery.pending_delivery.next_action,'start_sender');
    assert.equal(view.pickup,undefined);
    assert.deepEqual(view.messages,[]);
    assert.deepEqual((await b.run('history',a.handle,'--received')).messages.map(m=>m.id),[q.id]);
  }
  await stillQueued();
  assert.equal((await b.run('start')).endpoint_running,true);
  await stillQueued();
  assert.equal((await a.run('start')).endpoint_running,true);
  const saved=await until('delivery of the original queued ID',async()=>{
    const view=await replies(next.id);
    return view.parent_delivery?.state==='delivered' && view.pickup && view;
  });
  assert.equal(saved.parent_delivery.id,next.id);
  assert.deepEqual(saved.messages,[]);
  const code=saved.pickup.code;
  const opened=await pickup(code);
  assert.equal(opened.question.state,'open');
  assert.deepEqual(opened.messages.map(m=>[m.id,m.from,m.text,m.follow_up_to]),[[next.id,a.name,text,undefined]]);
  const body={text:'Try a reload during a save.',reply_to:opened.question.answer_ref};
  const answer=await b.run('send',a.handle,body);
  assert.equal(answer.state,'delivered');
  assert.equal(answer.reply_to,next.id);
  assert.equal((await pickup(code)).question.state,'answered');
  await assert.rejects(b.run('send',a.handle,body),e=>e.code===1 && !e.stdout && /already on record/.test(e.stderr));

  // Offline reads must still distinguish both rounds and expose no new pickup.
  await stopBoth();
  const page=await replies(next.id);
  assert.equal(page.endpoint_running,false);
  assert.equal(page.pickup,undefined);
  assert.deepEqual(page.messages.map(m=>[m.id,m.from,m.reply_to,m.text]),[[answer.id,b.name,next.id,body.text]]);
  const thread=await a.run('history',b.handle,'--thread',q.id);
  assert.equal(thread.thread_root,q.id);
  assert.deepEqual(thread.messages.map(m=>m.id).sort(),[q.id,r.id,next.id,answer.id].sort());
  assert.equal(thread.messages.find(m=>m.id===next.id).follow_up_to,r.id);
  assert.deepEqual((await a.run('history',b.handle,'--outgoing')).messages.map(m=>m.id).sort(),[q.id,next.id].sort());
  assert.deepEqual((await b.run('history',a.handle,'--outgoing')).messages.map(m=>m.id).sort(),[r.id,answer.id].sort());
});
