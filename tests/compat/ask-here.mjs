// node --test tests/compat/ask-here.mjs (optional PEERFINCH_BINARY).
// Go builds the existing queue fixture. No installed host, model or account.
import assert from 'node:assert/strict';
import {execFile} from 'node:child_process';
import {randomUUID} from 'node:crypto';
import {once} from 'node:events';
import {mkdirSync,mkdtempSync,readFileSync,realpathSync,rmSync,writeFileSync} from 'node:fs';
import {createServer} from 'node:net';
import {tmpdir} from 'node:os';
import {join,resolve,sep} from 'node:path';
import test from 'node:test';
import {setTimeout as pause} from 'node:timers/promises';
import {promisify} from 'node:util';

const exec=promisify(execFile);
class Refused extends Error {}
async function until(label,check){
  const end=Date.now()+20000;
  do{
    const value=await check();
    if(value)return value;
    await pause(100);
  }while(Date.now()<end);
  assert.fail('Timed out waiting for '+label);
}

test('Ask and follow up in the original chat with one answer per preview and no copy step',async t=>{
  const root=mkdtempSync(join(tmpdir(),'pf-ask-here-'));
  const home=join(root,'home');
  const suffix=process.platform==='win32'?'.exe':'';
  const bin=process.env.PEERFINCH_BINARY?resolve(process.env.PEERFINCH_BINARY):join(root,'pf-client'+suffix);
  const agents=[];
  let calls=0;
  const guard=createServer(socket=>{calls++;socket.destroy()});
  t.after(async()=>{
    try{
      const results=await Promise.allSettled(agents.map(async run=>{
        try{await run('alerts','off')}finally{await run('stop')}
      }));
      for(const r of results)assert.equal(r.status,'fulfilled','Failed to stop a test listener or receiver');
      assert.equal(calls,0,'Unexpected call to a configured service');
    }finally{
      guard.close();
      rmSync(root,{recursive:true,force:true,maxRetries:5,retryDelay:300});
    }
  });
  const build=(target,source)=>exec('go',['build','-buildvcs=false','-mod=readonly','-o',target,source],{
    cwd:'client',env:{...process.env,GOWORK:'off',GOTOOLCHAIN:'local',GOPROXY:'off',GONOPROXY:'none',GOTELEMETRY:'off'}});
  mkdirSync(home,{mode:0o700});
  await build(join(root,'codex'+suffix),resolve('tests/compat/first-handoff.go'));
  if(!process.env.PEERFINCH_BINARY)await build(bin,'.');
  const log=join(root,'cues.jsonl');
  writeFileSync(log,'',{flag:'wx',mode:0o600});
  // Ignore the last line until the queue has finished writing it.
  const cues=()=>readFileSync(log,'utf8').split('\n').slice(0,-1).map(line=>JSON.parse(line));
  guard.listen(0,'127.0.0.1');
  await once(guard,'listening');
  const local='http://127.0.0.1:'+guard.address().port;
  const env={HOME:home,USERPROFILE:home,APPDATA:home,LOCALAPPDATA:home,XDG_CONFIG_HOME:home,
    XDG_DATA_HOME:home,XDG_STATE_HOME:home,XDG_CACHE_HOME:home,TMPDIR:home,TEMP:home,TMP:home,
    CODEX_HOME:home,PATH:root,SYSTEMROOT:process.env.SYSTEMROOT,
    PEERFINCH_CONNECT:local,PEERFINCH_SERVER:local,PEERFINCH_ACCOUNT_ORIGIN:local};
  const noMail=value=>assert(!JSON.stringify(value).includes('PRIVATE_'),'Mail appeared outside the conversation');
  function chat(thread){
    const options={cwd:home,env:{...env,CODEX_THREAD_ID:thread},timeout:40000};
    return async(...args)=>{
      const input=typeof args.at(-1)==='object'?JSON.stringify(args.pop()):undefined;
      const call=exec(bin,args,options);
      // A refused request can exit before the JSON pipe closes.
      call.child.stdin.on('error',err=>{if(err.code!=='EPIPE')throw err});
      call.child.stdin.end(input);
      // Keep host transcripts, request bodies and raw CLI logs out of test reports.
      const {stdout,stderr}=await call.catch(err=>{
        const op=args[0]==='as'?args[2]:args[0];
        assert.equal(err.code,1,op+' exited unexpectedly');
        assert(!err.stdout && !!err.stderr,op+' returned an invalid refusal');
        noMail(err.stderr);
        throw new Refused(op+' refused');
      });
      noMail(stderr);
      return JSON.parse(stdout.trim()||'null');
    };
  }
  async function joinChat(name,alias){
    const thread=randomUUID(),cli=chat(thread);
    const current=await cli('current');
    assert(current.can_bind_here && current.in_chat_alerts && !current.name);
    const joined=await cli('join',name,'--online','--here');
    const run=(...args)=>cli('as',name,...args);
    agents.push(run);
    assert(joined.name===name && joined.endpoint_running);
    assert(realpathSync(joined.share_directory).startsWith(realpathSync(home)+sep));
    await run('alias','self',alias);
    return {name,alias,thread,cli,run,handle:'@'+name};
  }
  const a=await joinChat('builder','开发'),b=await joinChat('reviewer','验收');
  const enable=async agent=>{
    const s=await agent.run('alerts','on','--names','on','--preview','text','--lang','zh');
    assert(s.active && s.this_chat && s.show_aliases && s.preview==='text');
  };
  async function check(state,run=a.cli){
    const view=await run('ready','--for',b.handle);
    noMail(view);
    if(state==='manual')assert.match(view.notice,/Nothing sent\..*paste privately.*settings unchanged/);
    assert.deepEqual([view.self,view.peer,view.state],[a.name,b.name,state]);
    if(state==='ready')assert(/^[0-9a-f]{32}$/.test(view.pair),'Missing ordered pair');
    else assert(!Object.hasOwn(view,'pair'),'Unexpected pair for an unavailable chat');
    return view.pair;
  }
  const ask=body=>a.run('ask',b.handle,'--approved',body);
  await until('local link',async()=>(await a.cli('ready')).local_agent?.connection==='local');
  await check('manual');
  assert.equal((await b.cli('current')).alerts_active,false);
  await enable(b);
  // A's subscription is optional. Enable it to detect duplicate answers.
  const pair=await check('ready');
  await enable(a);
  const reverse=await b.cli('ready','--for',a.handle);
  assert(reverse.state==='ready' && reverse.pair && reverse.pair!==pair);
  const probe={pair,text:'PRIVATE_不得发送',wait_for_reply:1};
  await assert.rejects(a.run('ask',b.handle,probe),Refused);
  await assert.rejects(ask({...probe,pair:reverse.pair}),Refused);
  await assert.rejects(chat(randomUUID())('as',a.name,'ask',b.handle,'--approved',probe),Refused);
  await assert.rejects(b.cli('as',a.name,'ask',b.handle,'--approved',probe),Refused);
  for(const wait_for_reply of [undefined,0,61,1.5])await assert.rejects(ask({...probe,wait_for_reply}),Refused);
  assert.equal((await a.run('history',b.handle,'--outgoing')).messages.length,0);

  // Only the queue wakes B. Its bound preview supplies both the question
  // and the opaque reply reference. A stays in the original ask command.
  async function round(index,text,answer,follow_up_to){
    const pair=await check('ready',a.run);
    async function answerOnce(){
      const [thread,cue]=await until('question preview',async()=>{
        const row=cues()[index];
        return row && (await b.run('alerts','status')).notices===index+1 && row;
      });
      assert(thread===b.thread && cue.includes('（自动预览）'));
      noMail(cue);
      await check('ready'); // A read-only check cannot consume B's pending preview.
      const {messages,more}=await b.cli('alerts','read');
      assert.equal(messages.length,1);
      const [item]=messages;
      assert(!more && item.from===a.name && item.display_name===a.alias && item.text===text);
      assert(item.can_reply_once && item.reply_policy==='free' && item.reply_ref && !item.follow_up_to);
      const body={text:answer,reply_once:true,reply_to:item.reply_ref};
      const reply=await b.run('send',a.handle,body);
      await assert.rejects(b.run('send',a.handle,body),Refused);
      return reply;
    }
    const [sent,reply]=await Promise.all([ask({pair,text,wait_for_reply:30,follow_up_to}),answerOnce()]);
    assert.deepEqual([sent.state,sent.route,sent.to,sent.reply_wait.state],['delivered','local',b.name,'received']);
    assert(sent.direct_replies && sent.display_name===b.alias);
    assert.equal(sent.follow_up_to,follow_up_to);
    assert(reply.state==='delivered' && reply.reply_to===sent.id && !sent.reply_wait.pickup);
    const got=sent.reply_wait.reply;
    assert(got.source_notice && got.reply_ref && got.text===answer && got.from===b.name);
    assert(got.id===reply.id && got.reply_to===sent.id);
    assert.equal((await a.cli('ready')).preview_status,'read');
    for(const agent of [a,b])assert.equal((await agent.cli('alerts','read')).messages.length,0);
    assert.equal(cues().length,index+1);
    return sent;
  }
  const first=await round(0,'PRIVATE_发布前先测什么？','PRIVATE_先测试断线重连。');
  await assert.rejects(ask({...probe,follow_up_to:first.id}),Refused);

  // Reopen A in its original thread. Recover the exact answer by ID with
  // the receiver stopped, then resume with the fixture owner's approval.
  assert.equal((await a.run('alerts','off')).active,false);
  assert.equal((await a.run('stop')).endpoint_running,false);
  const saved=await a.run('history',b.handle,'--replies-to',first.id);
  assert.deepEqual(saved.messages.map(m=>m.id),[first.reply_wait.reply.id]);
  assert.equal(saved.endpoint_running,false);
  assert.equal((await a.run('start')).endpoint_running,true);
  await enable(a);
  await until('restored local link',async()=>(await a.cli('ready')).local_agent?.connection==='local');
  assert((await check('ready'))===pair);
  const next=await round(1,'PRIVATE_断线重连后怎么验收？','PRIVATE_核对消息没有重复。',first.reply_wait.reply.id);

  // Reusing the original recipient for a new topic must leave both
  // histories separate. Only a genuine follow-up links to a previous answer.
  const fresh=await round(2,'PRIVATE_库存五件，逐行检查会漏掉什么？','PRIVATE_同一件商品分两行各买三件，订单应失败。');
  const separate=await a.run('history',b.handle,'--thread',fresh.id);
  assert.equal(separate.thread_root,fresh.id);
  assert.deepEqual(separate.messages.map(m=>m.id),[fresh.id,fresh.reply_wait.reply.id]);

  // A previous ready result cannot authorize sending after B changes settings.
  await b.run('policy',a.name,'send');
  await check('blocked');
  await assert.rejects(ask(probe),Refused);
  await b.run('policy',a.name,'free');
  await check('ready');
  assert.equal((await b.run('alerts','off')).active,false);
  await check('manual');
  await assert.rejects(ask(probe),Refused);
  assert.equal((await b.run('stop')).endpoint_running,false);
  await check('restore');
  await assert.rejects(ask(probe),Refused);
  assert.equal((await b.cli('current')).endpoint_running,false);
  const questions=[first.id,next.id],answers=[first.reply_wait.reply.id,next.reply_wait.reply.id];
  const ids=async(agent,peer,filter)=>(await agent.run('history',peer.handle,filter)).messages.map(m=>m.id);
  assert.deepEqual(await ids(a,b,'--outgoing'),[...questions,fresh.id]);
  assert.deepEqual(await ids(b,a,'--received'),[...questions,fresh.id]);
  assert.deepEqual(await ids(b,a,'--outgoing'),[...answers,fresh.reply_wait.reply.id]);
  assert.deepEqual(await ids(a,b,'--received'),[...answers,fresh.reply_wait.reply.id]);
  const thread=await a.run('history',b.handle,'--thread',first.id);
  assert.equal(thread.thread_root,first.id);
  assert.deepEqual(thread.messages.map(m=>m.id).sort(),[...questions,...answers].sort());
  assert.equal(thread.messages.find(m=>m.id===next.id).follow_up_to,answers[0]);
  assert.equal(cues().length,3);
  console.log("PASS Follow-ups stayed linked, a new topic stayed separate, stale pair and unavailable readers refused");
});
