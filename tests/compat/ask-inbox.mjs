// node --test tests/compat/ask-inbox.mjs (PEERFINCH_BINARY or an offline Go cache).
// Two real local agents. Only B's host notification socket is simulated.
import assert from 'node:assert/strict';
import {execFile} from 'node:child_process';
import {randomUUID} from 'node:crypto';
import {once} from 'node:events';
import {mkdirSync,mkdtempSync,realpathSync,rmSync} from 'node:fs';
import {createServer} from 'node:net';
import {tmpdir} from 'node:os';
import {join,sep} from 'node:path';
import test from 'node:test';
import {setTimeout as pause} from 'node:timers/promises';
import {isDeepStrictEqual,promisify} from 'node:util';
import {selectedClient} from './selected-client.mjs';

const exec=promisify(execFile);
class Refused extends Error {}
async function until(label,check){
  const end=Date.now()+20000;
  do{
    if(await check())return;
    await pause(100);
  }while(Date.now()<end);
  assert.fail('Timed out waiting for '+label);
}

test('An approved local inbox question can be answered later without enabling text previews',async t=>{
  // macOS limits a Unix socket path to 103 bytes.
  const windows=process.platform==='win32',base=realpathSync(tmpdir());
  const root=mkdtempSync(join(!windows&&Buffer.byteLength(base)>82?'/tmp':base,'pf-inbox-'));
  const home=join(root,'home'),agents=[],cues=[];
  const socketPath=windows?'\\\\.\\pipe\\pf-inbox-'+randomUUID():join(root,'b');
  const host=createServer(socket=>{
    let data='';
    socket.setEncoding('utf8').on('data',chunk=>{data+=chunk}).on('end',()=>cues.push(data));
  });
  let calls=0;
  const guard=createServer(socket=>{calls++;socket.destroy()});
  t.after(async()=>{
    try{
      const stops=await Promise.allSettled(agents.map(async agent=>{
        try{await agent.run('alerts','off')}finally{
          assert.equal((await agent.run('stop')).endpoint_running,false);
        }
      }));
      assert(stops.every(r=>r.status==='fulfilled'),'Failed to stop a test listener or receiver');
    }finally{
      for(const s of [host,guard])if(s.listening)await new Promise(done=>s.close(done));
      rmSync(root,{recursive:true,force:true,maxRetries:6,retryDelay:250});
    }
    assert.equal(calls,0,'Unexpected call to a service or proxy');
  });
  mkdirSync(home,{mode:0o700});
  const bin=selectedClient(root);
  guard.listen(0,'127.0.0.1');
  await once(guard,'listening');
  host.listen(socketPath);
  await once(host,'listening');
  const local='http://127.0.0.1:'+guard.address().port;
  const isolated={HOME:home,USERPROFILE:home,APPDATA:home,LOCALAPPDATA:home,CODEX_HOME:home,
    XDG_CONFIG_HOME:home,XDG_DATA_HOME:home,XDG_CACHE_HOME:home,XDG_STATE_HOME:home,XDG_RUNTIME_DIR:home,
    TMPDIR:home,TEMP:home,TMP:home,PATH:home,WINDIR:process.env.WINDIR,SYSTEMROOT:process.env.SYSTEMROOT,
    PEERFINCH_CONNECT:local,PEERFINCH_SERVER:local,PEERFINCH_ACCOUNT_ORIGIN:local,HTTP_PROXY:local,HTTPS_PROXY:local};
  const sessions=[randomUUID(),randomUUID()],token=randomUUID();
  function cli(session,listener=false){
    const env={...isolated,CLAUDE_CODE_SESSION_ID:session};
    if(listener)Object.assign(env,{CLAUDE_CODE_MESSAGING_SOCKET:socketPath,CLAUDE_CODE_MESSAGING_TOKEN:token});
    return async(...args)=>{
      const op=args[0]==='as'?args[2]:args[0];
      const input=typeof args.at(-1)==='object'?JSON.stringify(args.pop()):undefined;
      const call=exec(bin,args,{cwd:home,env,timeout:45000,windowsHide:true});
      let pipeError;
      call.child.stdin.on('error',e=>{pipeError=e});
      call.child.stdin.end(input);
      const r=await call.catch(e=>e);
      assert(!pipeError||r.code===1&&['EPIPE','ECONNRESET'].includes(pipeError.code),'Failed to pipe '+op);
      if(r instanceof Error){
        assert(r.code===1&&!r.stdout&&r.stderr.trim()&&!/PRIVATE_|[0-9a-f]{32}/.test(r.stderr),
          'Unexpected failure or private diagnostic for '+op);
        throw new Refused(op+' refused');
      }
      assert(!r.stderr,'Unexpected diagnostic for '+op);
      try{return JSON.parse(r.stdout.trim()||'null')}catch{assert.fail('Invalid receipt from '+op)}
    };
  }
  async function joinChat(index,alias){
    const call=cli(sessions[index],index===1);
    const before=await call('current');
    assert(before.can_bind_here&&!before.name);
    const joined=await call('join','--online','--brief','--here');
    const name=joined.name,run=(...args)=>call('as',name,...args);
    const agent={name,handle:'@'+name,cli:call,run};
    agents.push(agent);
    assert(joined.this_chat&&joined.endpoint_running&&joined.background_verified&&!joined.alerts_active);
    assert(realpathSync((await run('me')).share_directory).startsWith(realpathSync(home)+sep));
    await run('alias','self',alias);
    assert.equal((await call('ready')).account_status,'signed_out');
    return agent;
  }
  const a=await joinChat(0,'草稿作者'),b=await joinChat(1,'复核');
  const connect=()=>until('local link',async()=>(await a.cli('ready')).local_agent?.connection==='local');
  const ordinary=()=>a.cli('ready','--for',b.handle);
  async function checkInbox(state){
    const view=await a.cli('ready','--inbox-for',b.handle);
    assert(view.self===a.name&&view.peer===b.name&&view.to===b.handle);
    assert.equal(view.state,state);
    assert(!['pair','self_pin','peer_pin'].some(k=>k in view));
    const raw=JSON.stringify(view);
    assert(![...sessions,token,'PRIVATE_'].some(value=>raw.includes(value)),'Private readiness output');
    if(state==='inbox'){
      assert.equal(view.reason,'manual_pickup');
      assert.equal(view.next_action,'confirm_inbox_question');
      assert(/^[0-9a-f]{32}$/.test(view.inbox_pair));
      return view.inbox_pair;
    }
    assert.equal(view.next_action,'stop');
    assert(!('inbox_pair' in view));
  }
  const ask=body=>a.run('ask',b.handle,'--inbox','--approved',body);
  const replies=id=>a.run('history',b.handle,'--replies-to',id);
  const sent=[],answers=[];
  async function checkMail(){
    for(const [from,to,expected] of [[a,b,sent],[b,a,answers]]){
      for(const [agent,peer,filter] of [[from,to,'--outgoing'],[to,from,'--received']]){
        const page=await agent.run('history',peer.handle,filter);
        assert(!page.next_before&&isDeepStrictEqual(page.messages.map(m=>m.id).sort(),[...expected].sort()),
          'Missing, duplicate or unexpected mail');
      }
    }
  }
  async function checkQuiet(){
    for(const agent of agents){
      const c=await agent.cli('current');
      assert(c.name===agent.name&&c.endpoint_running&&c.alerts_active===false&&!c.preview);
    }
    assert.equal(cues.length,0);
  }
  async function sendManual(inbox_pair,text){
    const q=await ask({inbox_pair,text,wait_for_reply:1});
    assert(q.id&&q.to===b.name&&q.direct_replies&&q.route==='local'&&q.state==='delivered');
    assert.equal(q.reply_wait.state,'timeout');
    const pickup=q.reply_wait.pickup;
    assert(pickup.from===a.name&&pickup.to===b.name&&pickup.code);
    assert(!JSON.stringify(q).includes('PRIVATE_'),'Receipt exposed the question');
    sent.push(q.id);
    return q;
  }
  async function checkAnswer(question,answer,text){
    const page=await replies(question.id),[m]=page.messages;
    assert(page.parent_delivery.id===question.id&&page.parent_delivery.state==='delivered');
    assert(!page.pickup&&!page.next_before&&page.messages.length===1);
    assert(m.id===answer.id&&m.from===b.name&&m.reply_to===question.id&&m.text===text);
  }
  async function answerManual(q,topic,text){
    const found=await b.run('find',{peer:a.handle,terms:[topic]});
    assert(found.messages.length===1&&found.messages[0].id===q.id);
    const read=()=>b.run('history',a.handle,'--question-id',found.messages[0].id);
    const {question,messages}=await read();
    assert(question.state==='open'&&question.answer_ref&&question.answer_ref!==q.id);
    assert(messages.length===1&&messages[0].from===a.name&&messages[0].id===q.id&&messages[0].text===text);
    const body={text:'PRIVATE_核对重试只保存一份。',reply_to:question.answer_ref};
    const answer=await b.run('send',a.handle,body);
    assert(answer.state==='delivered'&&answer.reply_to===q.id);
    answers.push(answer.id);
    const closed=await read();
    assert(closed.question.state==='answered'&&!closed.question.answer_ref&&!closed.messages.length);
    await assert.rejects(b.run('send',a.handle,body),Refused);
    await checkAnswer(q,answer,body.text);
    return ()=>checkAnswer(q,answer,body.text);
  }

  await connect();
  await a.run('alias','set',b.handle,'--friend','老周','--agent','审稿');
  const peer=await a.run('alias','resolve','老周/审稿');
  assert(peer.name===b.name&&peer.on_device&&peer.mine&&peer.can_message&&peer.policy==='free');
  const manual=await ordinary();
  assert(manual.state==='manual'&&manual.reason==='manual_pickup'&&!manual.pair&&!manual.inbox_pair);
  await assert.rejects(a.cli('ready','--inbox-for',b.name),Refused);
  await assert.rejects(a.cli('ready','--inbox-for',a.handle),Refused);
  const inbox_pair=await checkInbox('inbox');
  const probe={inbox_pair,text:'PRIVATE_不得投递',wait_for_reply:1};
  const reverse=await b.cli('ready','--inbox-for',a.handle);
  assert(reverse.inbox_pair&&reverse.inbox_pair!==inbox_pair);
  await assert.rejects(a.run('ask',b.handle,'--inbox',probe),Refused);
  await assert.rejects(a.run('ask',b.handle,'--approved',probe),Refused);
  await assert.rejects(a.run('ask',b.handle,'--approved',{pair:inbox_pair,text:probe.text,wait_for_reply:1}),Refused);
  await assert.rejects(ask({...probe,inbox_pair:reverse.inbox_pair}),Refused);
  await assert.rejects(cli(randomUUID())('as',a.name,'ask',b.handle,'--inbox','--approved',probe),Refused);
  for(const extra of [{pair:inbox_pair},{follow_up_to:inbox_pair},{files:['draft']},{wait_for_reply:2}]){
    await assert.rejects(ask({...probe,...extra}),Refused);
  }
  await checkMail();
  await checkQuiet();
  assert(await checkInbox('inbox')===inbox_pair,'Read-only checks changed the selection');
  const firstText='PRIVATE_断线重连后应该检查什么？';
  const first=await sendManual(inbox_pair,firstText);
  assert.equal((await replies(first.id)).messages.length,0);
  await checkQuiet();
  await checkMail();
  console.log('PASS inbox explicit approval delivers one local question with alerts off');

  // The original question survives both shutdowns. No second send is needed.
  assert.equal((await b.run('stop')).endpoint_running,false);
  await checkInbox('restore');
  await assert.rejects(ask(probe),Refused);
  assert.equal((await b.cli('current')).endpoint_running,false);
  assert.equal((await a.run('stop')).endpoint_running,false);
  for(const agent of agents)assert.equal((await agent.run('start')).endpoint_running,true);
  await connect();
  await checkQuiet();
  const reread=await answerManual(first,'断线重连',firstText);
  assert.equal((await a.run('stop')).endpoint_running,false);
  await reread();
  assert.equal((await a.cli('current')).endpoint_running,false);
  assert.equal((await a.run('start')).endpoint_running,true);
  await connect();
  await reread();
  await checkQuiet();
  await checkMail();
  console.log('PASS inbox linked answer survives restarts and repeated reads without resending');

  // The owner authorizes notices from A only. Neither question body nor
  // reply is allowed into the host notification.
  const scope=(s,preview)=>assert(s.active&&s.this_chat&&s.from===a.name&&s.show_aliases&&
    s.language==='zh'&&s.preview===preview,'Listener scope or preview setting changed');
  const status=()=>b.run('alerts','status');
  scope(await b.run('alerts','on','--from',a.handle,'--lang','zh','--names','on','--preview','off'),'off');
  assert.equal((await ordinary()).state,'manual');
  const noticePair=await checkInbox('inbox');
  assert(noticePair!==inbox_pair,'Notice-only subscription reused a selection made without alerts');
  await assert.rejects(ask(probe),Refused);
  const secondText='PRIVATE_附件上传超时怎么验证？';
  const second=await sendManual(noticePair,secondText);
  await until('notice',async()=>cues.length&&(await status()).notices===1);
  assert(cues[0].includes(token)&&cues[0].includes('PeerFinch')&&!cues[0].includes('自动预览'));
  assert(!cues[0].includes('PRIVATE_'),'Notice exposed mail');
  await answerManual(second,'附件上传',secondText);
  await reread();
  scope(await status(),'off');
  assert(await checkInbox('inbox')===noticePair,'Reading an answer changed the notice-only selection');
  assert.equal(cues.length,1);
  await checkMail();
  console.log('PASS inbox notices only preserve the sender filter and keep message text out of the cue');

  // A change to access or to automatic previews invalidates approval.
  const stale={...probe,inbox_pair:noticePair};
  await b.run('policy',a.name,'send');
  await checkInbox('blocked');
  await assert.rejects(ask(stale),Refused);
  await b.run('policy',a.name,'free');
  scope(await b.run('alerts','refresh','--preview','text'),'text');
  await checkInbox('ready');
  await assert.rejects(ask(stale),Refused);
  const auto=await ordinary();
  assert(auto.state==='ready'&&auto.pair&&auto.pair!==noticePair&&!auto.inbox_pair);
  await assert.rejects(ask({...probe,inbox_pair:auto.pair}),Refused);
  await checkMail();
  const text='PRIVATE_自动保存要测什么？',answer='PRIVATE_测试乱序写入。';
  async function answerPreview(){
    await until('text preview',async()=>cues.length===2&&(await status()).preview_status==='pending');
    assert(cues[1].includes(token)&&!cues[1].includes('PRIVATE_'));
    const page=await b.cli('alerts','read'),[m]=page.messages;
    assert(!page.more&&page.messages.length===1&&m.from===a.name&&m.text===text&&m.can_reply_once&&m.reply_ref);
    return b.run('send',a.handle,{text:answer,reply_once:true,reply_to:m.reply_ref});
  }
  const results=await Promise.allSettled([
    a.run('ask',b.handle,'--approved',{pair:auto.pair,text,wait_for_reply:30}),answerPreview()
  ]);
  for(const r of results)if(r.status==='rejected')throw r.reason;
  const [q,r]=results.map(result=>result.value);
  assert(q.state==='delivered'&&q.route==='local'&&q.reply_wait.state==='received');
  assert(r.state==='delivered'&&r.reply_to===q.id&&q.reply_wait.reply.id===r.id);
  sent.push(q.id);
  answers.push(r.id);
  await checkAnswer(q,r,answer);
  await checkMail();
  scope(await status(),'text');
  assert.equal(cues.length,2);
  assert.equal((await a.cli('current')).alerts_active,false);
  const hidden=await b.run('alerts','refresh','--names','off','--preview','off');
  assert(hidden.active&&hidden.this_chat&&!hidden.show_aliases&&hidden.preview==='off');
  await checkInbox('manual');
  await assert.rejects(ask(stale),Refused);
  await checkMail();
  console.log('PASS inbox automatic route still answers by preview and rejects stale inbox approval');
});
