// node --test tests/compat/private-receipt.mjs (optional PEERFINCH_BINARY).
// Go builds the existing queue fixture. No installed host, model or account.
import assert from 'node:assert/strict';
import {execFile} from 'node:child_process';
import {createHash,randomUUID} from 'node:crypto';
import {once} from 'node:events';
import {mkdirSync,mkdtempSync,realpathSync,rmSync,writeFileSync} from 'node:fs';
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

test('Private task receipts follow one assignment across an offline editorial handover',async t=>{
  const root=mkdtempSync(join(tmpdir(),'pf-private-receipt-'));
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
  writeFileSync(join(root,'cues.jsonl'),'',{flag:'wx',mode:0o600});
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
      if(args.includes('--receipt'))noMail(stdout);
      return JSON.parse(stdout.trim()||'null');
    };
  }
  async function joinChat(name,alias){
    const cli=chat(randomUUID());
    const current=await cli('current');
    assert(current.can_bind_here && current.in_chat_alerts && !current.name);
    const joined=await cli('join',name,'--online','--here');
    const run=(...args)=>cli('as',name,...args);
    agents.push(run);
    assert(joined.name===name && joined.endpoint_running);
    assert(realpathSync(joined.share_directory).startsWith(realpathSync(home)+sep));
    await run('alias','self',alias);
    return {name,alias,cli,run,share:joined.share_directory,handle:'@'+name};
  }
  const a=await joinChat('shanghai','PRIVATE_上海晚班'),b=await joinChat('london','PRIVATE_伦敦早班');
  const enable=async agent=>{
    const s=await agent.run('alerts','on','--names','on','--preview','text','--lang','zh');
    assert(s.dispatch && s.active && s.this_chat && s.show_aliases && s.preview==='text');
  };
  const brief='PRIVATE_核对标题和正文的出版日期，交回校样。';
  const assign=text=>a.run('task',b.handle,{op:'assign',text});
  const work=(task_id,op,fields={})=>b.run('task',a.handle,{op,task_id,...fields});
  const status=task_id=>a.run('task',b.handle,{op:'status',task_id});
  const query=(id,...flags)=>a.run('task',b.handle,'--receipt',id,...flags);

  // The public receipt has an exact allowlist. Even a valid file, evidence,
  // contact name or reason belongs only to a separate, explicit detail read.
  async function check(task_id,state,next_action,{until,outcome='snapshot',change,seconds=30,receiver_running=true}={}){
    const flags=until?['--until',until,'--wait',String(seconds)]:[];
    const start=performance.now();
    const timed=query(task_id,...flags).then(r=>({r,elapsed:performance.now()-start}));
    const [{r,elapsed},changed]=await Promise.all([timed,change?.()]);
    if(outcome==='timeout')assert(elapsed>=seconds*1000-100,'A wait returned prematurely');
    if(outcome==='attention'||outcome==='terminal')assert(elapsed<seconds*500,'No early exit for a decision');
    const s=await status(task_id);
    assert.equal(s.state,state);
    assert(Number.isSafeInteger(s.updated_at) && s.updated_at>0);
    const delivered=s.assignee_delivery==='delivered';
    const result=['completed','verified'].includes(state);
    const started=state==='in_progress'||result;
    assert.deepEqual(r,{
      task_id,peer:b.name,state,receiver_running,assignee_delivery:delivered?'delivered':'queued',
      ...(state==='verified'?{decision_delivery:'delivered'}:{}),
      brief_delivered:delivered,accepted:state==='accepted'||started,started,
      result_received:result,updated_at:s.updated_at,next_action,outcome,...(until?{until}:{})
    });
    return changed;
  }

  await until('local link',async()=>(await a.cli('ready')).local_agent?.connection==='local');
  assert.equal((await b.run('stop')).endpoint_running,false);
  const sent=await assign(brief),id=sent.task_id;
  assert.equal(sent.deliveries[0].state,'queued');
  await check(id,'waiting_confirmation','check_delivery');
  await check(id,'waiting_confirmation','check_delivery',{until:'delivered',seconds:1,outcome:'timeout'});
  assert.equal((await b.cli('current')).endpoint_running,false);

  // Start only the other receiver. The original brief must make it through
  // without a second assignment, an acceptance or any work.
  const online=await check(id,'waiting_confirmation','wait_for_confirmation',{
    until:'delivered',outcome:'met',change:()=>b.run('start')
  });
  assert(online.endpoint_running);
  const [saved]=(await status(id)).deliveries;
  assert.deepEqual([saved.id,saved.route],[sent.deliveries[0].id,'local']);
  assert.equal((await work(id,'status')).text,brief);
  await enable(b);
  await enable(a);

  const args=['task',b.handle,'--receipt',id];
  await assert.rejects(chat(randomUUID())('as',a.name,...args),Refused);
  await assert.rejects(b.cli('as',a.name,...args),Refused);
  await assert.rejects(b.run('task',a.handle,'--receipt',id),Refused);
  assert.equal((await a.run('alias','resolve',b.alias)).name,b.name);
  await assert.rejects(a.run('task',b.alias,'--receipt',id),Refused);
  assert.deepEqual(await a.run('task',b.name,'--receipt',id),await query(id));
  await assert.rejects(query(saved.id),Refused);
  for(const flags of [['--until','started'],['--wait','1'],['--until','accepted','--wait','1'],
      ...['0','181','1.5'].map(n=>['--until','delivered','--wait',n])]){
    await assert.rejects(query(id,...flags),Refused);
  }

  // Keep a wait on the first job open while two others change. Even an
  // identical brief with the same peer cannot end the original wait.
  async function startFirstJob(){
    const question='PRIVATE_按上海还是伦敦的日期？';
    const second=(await assign(brief)).task_id;
    assert.notEqual(second,id);
    await check(second,'clarifying','review_clarification',{
      until:'result',outcome:'attention',change:()=>work(second,'clarify',{text:question})
    });
    await until('unread clarification',async()=>(await a.run('alerts','status')).preview_status==='pending');
    await check(second,'clarifying','review_clarification');
    const {messages}=await a.cli('alerts','read');
    assert(messages.some(m=>m.private_task?.task_id===second && m.text===question),'Receipt consumed a preview');
    const third=(await assign('PRIVATE_再校对一篇书评。')).task_id;
    await check(third,'declined','review_reason',{
      until:'started',outcome:'terminal',change:()=>work(third,'decline',{text:'PRIVATE_本班没有余量。'})
    });
    await check(id,'waiting_confirmation','wait_for_confirmation');

    const accepted=await work(id,'accept',{here:true});
    assert.equal(accepted.launch,'here');
    assert.deepEqual(accepted.private_executions,[{peer:a.name,task_id:id,next:'claim'}]);
    assert((await work(id,'claim')).claimed);
    await check(id,'accepted','wait_for_start',{until:'started',seconds:1,outcome:'timeout'});
    await work(id,'begin',{text:'PRIVATE_正在比对两个日期。'});
    return {second,third};
  }
  const {second,third}=await check(id,'in_progress','wait_for_result',{
    until:'started',outcome:'met',change:startFirstJob
  });
  const filename='PRIVATE_proof.md',body='PRIVATE_标题 1 月 2 日\n正文 1 月 2 日。\n';
  writeFileSync(join(b.share,filename),body,{flag:'wx',mode:0o600});
  const {delivery}=await work(id,'deliver',{
    files:[filename],approved:true,request_id:randomUUID().replaceAll('-','')
  });
  assert.equal(delivery.state,'delivered');
  await check(id,'in_progress','wait_for_result',{until:'result',seconds:1,outcome:'timeout'});
  const text='PRIVATE_校样已交回。',evidence='PRIVATE_标题与正文的日期均为 1 月 2 日。';
  const complete=await check(id,'completed','review_result',{
    until:'result',outcome:'met',change:()=>work(id,'complete',{text,evidence,delivery_id:delivery.id})
  });
  for(const ref of [delivery.id,complete.post_id])await assert.rejects(query(ref),Refused);
  const {task}=await a.run('history',b.handle,'--task',id);
  assert(task.result===text && task.evidence===evidence && task.result_delivery==='received');
  assert(task.delivery.id===delivery.id && task.delivery.state==='received');
  assert.deepEqual(task.delivery.files,[{name:filename,size:Buffer.byteLength(body),
    sha256:createHash('sha256').update(body).digest('hex')}]);
  await a.run('task',b.handle,{op:'verify',task_id:id,text:'PRIVATE_已核对校样和日期。'});
  await until('verification sent',async()=>(await query(id)).decision_delivery==='delivered');
  await check(id,'verified','none');
  await check(id,'verified','none',{until:'result',seconds:180,outcome:'met'});
  await check(second,'clarifying','review_clarification',{until:'result',outcome:'attention'});
  await check(third,'declined','review_reason',{until:'delivered',outcome:'met'});

  // Clock out after the start report. Both ends can stop during the gap.
  // Only a result already queued by the editor should arrive on reconnect.
  const fourth=(await assign('PRIVATE_按定稿改一条通知。')).task_id;
  await check(fourth,'waiting_confirmation','wait_for_confirmation',{until:'delivered',outcome:'met'});
  assert.equal((await work(fourth,'accept',{here:true})).launch,'here');
  assert((await work(fourth,'claim')).claimed);
  await check(fourth,'in_progress','wait_for_result',{
    until:'started',outcome:'met',change:()=>work(fourth,'begin',{text:'PRIVATE_开始核对定稿。'})
  });
  await a.run('alerts','off');
  assert.equal((await a.run('stop')).endpoint_running,false);
  const draft='PRIVATE_周五 15 点，南门见。遇雨顺延一天。',checks='PRIVATE_定稿为周五，旧稿的时间未沿用。';
  const queued=await work(fourth,'complete',{text:draft,evidence:checks});
  assert.equal(queued.deliveries[0].state,'queued');
  const checkEditor=async(result,action)=>{
    const r=await work(fourth,'status');
    assert.deepEqual([r.state,r.result_delivery,r.next_action],['completed',result,action]);
  };
  await checkEditor('queued','check_result_delivery');
  await b.run('alerts','off');
  assert.equal((await b.run('stop')).endpoint_running,false);
  await check(fourth,'in_progress','check_local_receiver',{receiver_running:false});
  await check(fourth,'in_progress','check_local_receiver',{receiver_running:false,until:'result',seconds:1,outcome:'timeout'});
  assert((await a.run('start')).endpoint_running);
  await check(fourth,'in_progress','wait_for_result',{until:'result',seconds:1,outcome:'timeout'});
  assert.equal((await b.cli('current')).endpoint_running,false);
  await check(fourth,'completed','review_result',{until:'result',outcome:'met',change:()=>b.run('start')});
  await until('queued report delivered',async()=>(await work(fourth,'status')).result_delivery==='delivered');
  await checkEditor('delivered','wait_for_verification');
  const returned=(await a.run('history',b.handle,'--task',fourth)).task;
  assert(returned.result===draft&&returned.evidence===checks&&returned.result_delivery==='received');
  assert.equal(returned.delivery,undefined);
  for(const agent of [a,b]){
    await agent.run('alerts','off');
    assert.equal((await agent.run('stop')).endpoint_running,false);
  }
  await check(id,'verified','none',{receiver_running:false});
  for(const [self,other] of [[a,b],[b,a]]){
    const h=await self.run('history',other.handle,'--tasks');
    assert.equal(h.endpoint_running,false);
    assert.deepEqual(h.tasks.map(t=>t.task_id).sort(),[id,second,third,fourth].sort());
  }
  assert.equal((await a.run('history',b.handle,'--outgoing')).messages.length,0);
  console.log('PASS Private task receipts: offline timeout, reconnect, accept, start, file, result and verification stayed distinct');
  console.log('PASS Queued short draft stayed pending while both receivers were stopped and returned with its own checks on reconnect.');
  console.log('PASS Clarification and decline ended the wait, other tasks and unbound chats stayed isolated, no mail or file details leaked');
});
