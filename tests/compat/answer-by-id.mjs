// node tests/compat/answer-by-id.mjs (optional PEERFINCH_BINARY)
// The fixture owner authorizes two chats for the same recipient to answer
// one saved question. Neither chat has ever enabled alerts or previews.
import assert from 'node:assert/strict';
import {execFile,execFileSync,spawn} from 'node:child_process';
import {createHash,randomUUID} from 'node:crypto';
import {once} from 'node:events';
import {mkdtempSync,realpathSync,rmSync,writeFileSync} from 'node:fs';
import {createServer} from 'node:net';
import {tmpdir} from 'node:os';
import {join,resolve,sep} from 'node:path';
import {setTimeout as pause} from 'node:timers/promises';
import {promisify} from 'node:util';

const home=mkdtempSync(join(tmpdir(),'pf-answer-id-'));
const project=mkdtempSync(join(home,'project-'));
const bin=process.env.PEERFINCH_BINARY?resolve(process.env.PEERFINCH_BINARY):
  join(home,process.platform==='win32'?'test-client.exe':'test-client');
const exec=promisify(execFile),sessions=[];
let serviceCalls=0;
const guard=createServer(socket=>{serviceCalls++;socket.destroy()});
const noBody=data=>assert(!JSON.stringify(data).includes('PRIVATE_'),'Unexpected message body');
const refused=e=>e?.code===1 && !e.stdout && !!e.stderr && !e.stderr.includes('PRIVATE_');
const duplicate=e=>refused(e) && e.stderr.includes('already on record');
const brief=m=>[m.id,m.reply_to,m.text];

function chat(name){
  const local='http://127.0.0.1:'+guard.address().port;
  const env={HOME:home,USERPROFILE:home,APPDATA:home,LOCALAPPDATA:home,XDG_CONFIG_HOME:home,
    TMPDIR:home,TEMP:home,TMP:home,PATH:home,CODEX_HOME:home,CODEX_THREAD_ID:randomUUID(),
    SYSTEMROOT:process.env.SYSTEMROOT,PEERFINCH_CONNECT:local,PEERFINCH_SERVER:local,PEERFINCH_ACCOUNT_ORIGIN:local};
  const opts={cwd:project,env,timeout:37000};
  const run=async(...args)=>{
    const input=typeof args.at(-1)==='object'?JSON.stringify(args.pop()):undefined;
    const call=exec(bin,args,opts);
    call.child.stdin.end(input);
    const {stdout,stderr}=await call;
    noBody(stderr);
    return JSON.parse(stdout);
  };
  const cli=(...args)=>run('as',name,...args);
  const check=async()=>{
    const c=await run('current');
    assert.deepEqual([c.name,c.alerts_active,c.preview,c.background_verified],[name,false,undefined,false]);
    return c.endpoint_running;
  };
  return {name,peer:'@'+name,opts,run,cli,check};
}

// Both receivers are foreground children. Closing stdin stops them.
async function start(agent){
  const joined=await agent.run('join',agent.name,'--here');
  assert(realpathSync(joined.share_directory).startsWith(realpathSync(home)+sep));
  return restart(agent);
}

async function restart(agent){
  const child=spawn(bin,['as',agent.name,'connect'],{...agent.opts,timeout:120000});
  const closed=once(child,'close');
  sessions.push(async()=>{
    child.stdin.end();
    assert.deepEqual(await closed,[0,null]);
  });
  const deadline=Date.now()+15000;
  while(!await agent.check()){
    assert(child.exitCode===null && Date.now()<deadline,'Receiver failed to start');
    await pause(50);
  }
}

const note={goal:'核对重试',context:'等待指定问题的答复。',next:'记录验证方法。'};
const files=['retry.txt','cases.txt'];
const contents=file=>'PRIVATE_FILE_'+file;

async function saveQuestion(asker,peer,sent_id){
  for(const file of files)writeFileSync(join(project,file),contents(file),{flag:'wx'});
  const saved=await asker.run('handoff','save','--here','--reply','--files','--approved',
    {...note,files,self:asker.name,peer,sent_id});
  assert.deepEqual([saved.state,saved.here,saved.has_reply_link,saved.file_count],
    ['saved',true,true,files.length]);
  noBody(saved);
  return saved;
}

async function exercise(asker,left,right){
  const A=asker.peer,B=left.peer,text='PRIVATE_断线重试时该验证什么？';
  const linked=async id=>{
    const page=await asker.cli('history',B,'--replies-to',id);
    assert(!page.pickup && !page.next_before);
    return page.messages.map(brief);
  };
  async function ask(){
    const sent=await asker.cli('send',B,{text});
    assert.deepEqual([sent.state,sent.route,sent.reply_wait],['delivered','local',undefined]);
    assert.deepEqual(await linked(sent.id),[]);
    return sent.id;
  }
  async function read(agent,id,state='open'){
    const page=await agent.cli('history',A,'--question-id',id);
    assert.equal(page.question.state,state);
    assert(!page.pickup && !page.next_before);
    noBody({...page,messages:[]});
    if(state==='answered'){
      assert.deepEqual(page.messages,[]);
      assert(!Object.hasOwn(page.question,'answer_ref'));
      return;
    }
    assert.deepEqual(page.messages.map(m=>[m.id,m.from,m.to,m.text,m.reply_ref]),
      [[id,asker.name,agent.name,text,undefined]]);
    const ref=page.question.answer_ref;
    assert(typeof ref==='string' && ref && ref!==id);
    return ref;
  }
  await start(asker);
  await start(left);
  const ids=[await ask(),await ask()];
  assert.notEqual(ids[0],ids[1]);
  // Recover the IDs on the receiving side, without a pickup code or a wait.
  const found=await left.cli('find',{peer:A,text:'received',terms:['断线重试']});
  const matches=found.messages.map(m=>m.id);
  assert.deepEqual(matches.toSorted(),ids.toSorted());
  const [first,other]=matches;
  // Select this question before either answer exists.
  const saved=await saveQuestion(asker,B,first);
  await assert.rejects(right.cli('history',A,'--question-id',first),refused);
  assert.equal((await right.cli('remember')).remembered,true);
  assert.equal(await right.check(),true);
  const chats=[left,right];
  const refs=await Promise.all(chats.map(agent=>read(agent,first)));
  assert.equal(refs[0],refs[1]);
  const second=await read(right,other);
  assert.notEqual(second,refs[0]);

  // send reads to EOF. Flush both requests before either process sees EOF.
  const inputs=refs.map((reply_to,i)=>({reply_to,text:'PRIVATE_核对保存编号 '+i}));
  const calls=chats.map(agent=>exec(bin,['as',agent.name,'send',A],agent.opts));
  const results=Promise.allSettled(calls);
  let both;
  try{
    await Promise.all(calls.map(({child},i)=>new Promise((done,fail)=>{
      child.stdin.write(JSON.stringify(inputs[i]),err=>err?fail(err):done());
    })));
  }finally{
    for(const {child} of calls)child.stdin.end();
    both=await results;
  }
  const winner=both.findIndex(r=>r.status==='fulfilled');
  assert(winner>=0 && duplicate(both[1-winner].reason),'Expected one answer and one duplicate refusal');
  const {stdout,stderr}=both[winner].value;
  noBody([stdout,stderr]);
  const sent=JSON.parse(stdout);
  assert.deepEqual([sent.route,sent.state,sent.reply_to],['local','delivered',first]);
  const answer=[sent.id,first,inputs[winner].text];
  for(const [i,agent] of chats.entries()){
    await read(agent,first,'answered');
    await assert.rejects(agent.cli('send',A,inputs[i]),duplicate);
  }
  const receipt=await asker.cli('history',B,first);
  assert.match(receipt.source_notice,/delivery only.*history PEER --replies-to SENT_ID/);
  assert.deepEqual(receipt.messages.map(m=>[m.id,m.state]),[[first,'delivered']]);
  assert(!JSON.stringify(receipt).includes(answer[2]));
  assert.deepEqual(await linked(first),[answer]);
  assert.deepEqual(await linked(other),[]);
  assert.equal(await read(left,other),second);

  // The other ID may receive even the same answer text independently.
  const again=await right.cli('send',A,{reply_to:second,text:answer[2]});
  assert.notEqual(again.id,sent.id);
  assert.deepEqual([again.route,again.state,again.reply_to],['local','delivered',other]);
  const extra=[again.id,other,answer[2]];
  await read(left,other,'answered');
  assert.deepEqual(await linked(first),[answer]);
  assert.deepEqual(await linked(other),[extra]);
  const expected=[answer,extra].sort();
  assert.deepEqual((await left.cli('history',A,'--outgoing')).messages.map(brief).sort(),expected);
  assert.deepEqual((await asker.cli('history',B,'--received')).messages.map(brief).sort(),expected);
  for(const agent of [asker,...chats])assert.equal(await agent.check(),true);
  return {asker,left,right,saved,answer,extra};
}

// Both foreground receivers have exited. The two answers have identical text.
async function resume({asker,left,right,saved,answer,extra}){
  const next=chat('qa-next'),{code,created,expires}=saved;
  const before=await next.run('current');
  assert.deepEqual([before.host_session,before.can_bind_here,before.name],['single',true,undefined]);
  const offline=async()=>{
    for(const agent of [asker,left,right])assert.equal(await agent.check(),false);
    assert.deepEqual(await next.run('current'),before);
  };
  await offline();
  const listing=await next.run('handoff','here','--approved');
  assert.equal(listing.state,'found');
  assert.deepEqual(listing.choices,[{code,created,expires,goal:note.goal,has_reply_link:true}]);
  const plain=await next.run('handoff','open',code,'--approved');
  assert.deepEqual([plain.state,plain.has_reply_link,plain.reply,plain.version_state],
    ['open',true,undefined,'unchecked']);
  const versions=files.map(label=>({label,sha256:createHash('sha256').update(contents(label)).digest('hex')}));
  assert.deepEqual(plain.note,{...note,versions});
  noBody([listing,plain]);
  const hidden=JSON.stringify([saved,listing,plain]);
  for(const value of [asker.name,left.name,answer[0],answer[1],extra[0],extra[1]])
    assert(!hidden.includes(value),'Unexpected mail reference');
  const opened=await next.run('handoff','open',code,'--reply','--approved');
  assert.deepEqual(opened.note,plain.note);
  const {reply}=opened;
  assert.deepEqual([reply.state,reply.id,reply.sent_id,reply.text],['received',...answer]);
  assert.equal(reply.from,left.name);
  assert(Number.isSafeInteger(reply.received_at) && reply.received_at>0);
  for(const id of extra.slice(0,2))assert(!JSON.stringify(opened).includes(id),'Unexpected second question');
  noBody({...opened,reply:undefined});
  await offline();

  const report={done:'已核对重试建议。',evidence:'核对了两条消息的编号。',remaining:'尚未运行测试。',next:'补充断线用例。'};
  const result=await next.run('handoff','report',code,'--approved',{after:0,...report});
  assert.equal(result.state,'reported');
  const original=await asker.run('handoff','open',code,'--reply','--approved');
  assert.deepEqual(original.reports,[{...report,revision:1,reported_at:result.reported_at}]);
  assert.deepEqual(original.reply,reply);
  assert.equal((await asker.run('handoff','forget',code,'--approved')).state,'forgotten');
  assert.equal((await next.run('handoff','here','--approved')).state,'empty');
  assert.deepEqual((await asker.cli('history',left.peer,'--received')).messages.map(brief).sort(),
    [answer,extra].sort());
  await offline();
}

async function stopAll(){
  const results=await Promise.allSettled(sessions.splice(0).map(close=>close()));
  for(const r of results)if(r.status==='rejected')throw r.reason;
}

// An answer written after one computer has stopped cannot be seen by a
// different chat until the original receiver comes back and stores it.
async function lateAnswer({asker,left}){
  const next=chat('qa-late');
  await restart(asker);
  await restart(left);
  const ask=()=>asker.cli('send',left.peer,{text:'PRIVATE_等回复的问题 🗂️'});
  const original=await ask(),other=await ask();
  for(const sent of [original,other])assert.deepEqual([sent.state,sent.route],['delivered','local']);
  const saved=await asker.run('handoff','save','--here','--reply','--approved',
    {...note,self:asker.name,peer:left.peer,sent_id:original.id});
  assert.equal(saved.has_reply_link,true);
  assert.equal(saved.file_count,undefined);
  const read=async()=>{
    const data=await next.run('handoff','open',saved.code,'--reply','--approved');
    assert.equal(data.state,'open');
    assert.equal((await next.run('current')).name,undefined);
    noBody({...data,reply:undefined});
    return data.reply;
  };
  await left.cli('alias','self','项目验收-2');
  await sessions.shift()();
  assert.equal(await asker.check(),false);
  const text='PRIVATE_离线 1 条，延迟到账 📫\r\n\t核对保存 ID。';
  const first=await left.cli('send',asker.peer,{reply_to:original.id,text});
  assert.equal(first.state,'queued');
  const pending={state:'no_saved_reply',sent_id:original.id};
  assert.deepEqual(await read(),pending);
  assert.equal(await asker.check(),false);
  await restart(asker);
  const deadline=Date.now()+20000;
  for(;;){
    const got=await read();
    if(got.id===first.id){
      assert.deepEqual([got.state,got.text,got.display_name],['received',text,'项目验收-2']);
      break;
    }
    assert.deepEqual(got,pending);
    assert(Date.now()<deadline,'The queued answer did not arrive after restart');
    await pause(150);
  }
  await asker.cli('alias','set',left.peer,'--friend','Jose\u0301','--agent','测试验收');
  const afterNote=await read();
  assert.equal(afterNote.display_name,'项目验收-2');
  assert.doesNotMatch(JSON.stringify(afterNote),/José|测试验收/);
  const correction='PRIVATE_修正版 👨‍👧‍👧 \n第二行 <>& ,"files":[{';
  const corrected=await left.cli('send',asker.peer,{reply_to:original.id,text:correction});
  const unrelated=await left.cli('send',asker.peer,{reply_to:other.id,text:'PRIVATE_OTHER_TOPIC'});
  const direct=await left.cli('send',asker.peer,{text:'PRIVATE_UNLINKED'});
  for(const sent of [corrected,unrelated,direct])assert.equal(sent.state,'delivered');
  await stopAll();
  const final=await read();
  assert.deepEqual([final.id,final.sent_id,final.text,final.display_name],
    [corrected.id,original.id,correction,'项目验收-2']);
  assert.doesNotMatch(JSON.stringify(final),/José|测试验收/);
  assert(!JSON.stringify(final).includes(first.id));
  for(const mode of ['send','both','blocked','free']){
    const {stdout,stderr}=await exec(bin,['as',asker.name,'policy',left.name,mode],asker.opts);
    assert(!stdout && !stderr);
    if(mode==='free')assert.deepEqual(await read(),final);
    else assert.deepEqual(await read(),{state:'unavailable'});
  }
  for(const agent of [asker,left])assert.equal(await agent.check(),false);
  assert.equal((await asker.run('handoff','forget',saved.code,'--approved')).state,'forgotten');
}

try{
  if(!process.env.PEERFINCH_BINARY)execFileSync('go',['build','-buildvcs=false','-mod=readonly','-o',bin,'.'],{
    cwd:'client',stdio:'inherit',env:{...process.env,GOPROXY:'off',GONOPROXY:'none',GOWORK:'off',GOTOOLCHAIN:'local'}});
  guard.listen(0,'127.0.0.1');
  await once(guard,'listening');
  let exchange;
  try{
    exchange=await exercise(chat('qa-ask'),chat('qa-answer'),chat('qa-answer'));
  }finally{
    await stopAll();
  }
  await resume(exchange);
  try{
    await lateAnswer(exchange);
  }finally{
    await stopAll();
  }
}finally{
  guard.close();
  rmSync(home,{recursive:true,force:true,maxRetries:4,retryDelay:200});
}
assert.equal(serviceCalls,0);
console.log('PASS question ID with alerts off, one concurrent answer, safe retries, independent identical questions');
console.log('PASS offline handoff with two files, the selected reply and a report from an unbound chat');
console.log('PASS delayed answer after receiver restart, aliases, corrections and revoked access');
