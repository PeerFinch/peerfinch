// node tests/compat/answer-by-id.mjs (optional PEERFINCH_BINARY)
// The fixture owner authorizes two chats for the same recipient to answer
// one saved question. Neither chat has ever enabled alerts or previews.
import assert from 'node:assert/strict';
import {execFile,execFileSync,spawn} from 'node:child_process';
import {randomUUID} from 'node:crypto';
import {once} from 'node:events';
import {mkdtempSync,realpathSync,rmSync} from 'node:fs';
import {createServer} from 'node:net';
import {tmpdir} from 'node:os';
import {join,resolve,sep} from 'node:path';
import {setTimeout as pause} from 'node:timers/promises';
import {promisify} from 'node:util';

const home=mkdtempSync(join(tmpdir(),'pf-answer-id-'));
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
  const opts={cwd:home,env,timeout:37000};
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
}

try{
  if(!process.env.PEERFINCH_BINARY)execFileSync('go',['build','-buildvcs=false','-mod=readonly','-o',bin,'.'],{
    cwd:'client',stdio:'inherit',env:{...process.env,GOPROXY:'off',GONOPROXY:'none',GOWORK:'off',GOTOOLCHAIN:'local'}});
  guard.listen(0,'127.0.0.1');
  await once(guard,'listening');
  await exercise(chat('qa-ask'),chat('qa-answer'),chat('qa-answer'));
}finally{
  const results=await Promise.allSettled(sessions.map(close=>close()));
  guard.close();
  rmSync(home,{recursive:true,force:true,maxRetries:4,retryDelay:200});
  for(const r of results)if(r.status==='rejected')throw r.reason;
}
assert.equal(serviceCalls,0);
console.log('PASS question ID with alerts off, one concurrent answer, safe retries, independent identical questions');
