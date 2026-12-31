// node tests/compat/one-answer.mjs (optional PEERFINCH_BINARY)
// Two synthetic chats with alerts off. The fixture owners authorize the
// questions and answers below. Only the CLI and its stdio MCP children run.
import assert from 'node:assert/strict';
import {execFile,execFileSync,spawn} from 'node:child_process';
import {randomUUID} from 'node:crypto';
import {once} from 'node:events';
import {mkdtempSync,realpathSync,rmSync} from 'node:fs';
import {createServer} from 'node:net';
import {tmpdir} from 'node:os';
import {join,resolve,sep} from 'node:path';
import {createInterface} from 'node:readline';
import {setTimeout as pause} from 'node:timers/promises';
import {promisify} from 'node:util';

const home=mkdtempSync(join(tmpdir(),'pf-one-answer-'));
const bin=process.env.PEERFINCH_BINARY?resolve(process.env.PEERFINCH_BINARY):
  join(home,process.platform==='win32'?'test-client.exe':'test-client');
const exec=promisify(execFile),sessions=new Set();
let serviceCalls=0;
const guard=createServer(socket=>{serviceCalls++;socket.destroy()});
const noBody=data=>assert(!JSON.stringify(data).includes('PRIVATE_'),'Unexpected message body');
const refused=err=>err?.code===1 && !err.stdout && !!err.stderr && !err.stderr.includes('PRIVATE_');
const brief=m=>[m.id,m.reply_to,m.text];

async function until(label,probe){
  const end=Date.now()+15000;
  do{
    const value=await probe();
    if(value)return value;
    await pause(100);
  }while(Date.now()<end);
  assert.fail('Timed out waiting for '+label);
}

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
  const status=async running=>{
    const current=await run('current');
    assert.equal(current.name,name);
    assert.equal(current.alerts_active,false);
    assert.equal(current.background_verified,false);
    assert.equal((await cli('status')).endpoint_running,running);
  };
  return {name,peer:'@'+name,opts,run,cli,status};
}

// The MCP children own the receivers. Closing stdin stops each receiver.
async function connect(agent){
  const child=spawn(bin,['as',agent.name,'connect'],{...agent.opts,timeout:120000});
  const closed=once(child,'close');
  const lines=createInterface({input:child.stdout})[Symbol.asyncIterator]();
  let seq=0,errors='';
  child.stderr.on('data',chunk=>{errors+=chunk});
  const close=async()=>{
    sessions.delete(close);
    delete agent.tool;
    child.stdin.end();
    assert.deepEqual(await closed,[0,null]);
    noBody(errors);
  };
  sessions.add(close);
  async function rpc(method,params,notify=false){
    const id=notify?undefined:++seq;
    child.stdin.write(JSON.stringify({jsonrpc:'2.0',id,method,params})+'\n');
    if(notify)return;
    for(;;){
      const {value,done}=await lines.next();
      assert(!done,'MCP exited during '+method+' '+errors);
      const msg=JSON.parse(value);
      if(msg.id===undefined)continue;
      assert.equal(msg.id,id);
      return msg;
    }
  }
  const init=await rpc('initialize',{protocolVersion:'2025-06-18',capabilities:{},clientInfo:{name:'one-answer',version:'1'}});
  assert(init.result?.serverInfo);
  await rpc('notifications/initialized',{},true);
  agent.close=close;
  agent.tool=async(name,args,reject=false)=>{
    const msg=await rpc('tools/call',{name:'peerfinch_'+name,arguments:args});
    if(reject){
      assert((msg.error || msg.result?.isError) && !msg.result?.structuredContent);
      return noBody(msg);
    }
    assert(!msg.error && !msg.result?.isError,'MCP failed '+name);
    const data=msg.result.structuredContent;
    for(const part of msg.result.content||[])if(part.type==='text')assert.deepEqual(JSON.parse(part.text),data);
    return data;
  };
}

async function exercise(asker,answerer){
  const A=asker.peer,B=answerer.peer;
  const linked=q=>asker.cli('history',B,'--replies-to',q.id);
  const outgoing=async()=> (await answerer.cli('history',A,'--outgoing')).messages.map(brief);
  async function ask(text,mcp=false){
    const input={text,wait_for_reply:1};
    const sent=mcp?await asker.tool('send',{to:B,...input}):await asker.cli('send',B,input);
    assert.deepEqual([sent.state,sent.route,sent.reply_wait.state],['delivered','local','timeout']);
    const page=await linked(sent);
    assert.deepEqual(page.messages,[]);
    assert.deepEqual(page.parent_delivery,{id:sent.id,to:answerer.name,state:'delivered'});
    noBody([sent,page]);
    const code=sent.reply_wait.pickup?.code;
    assert.match(code||'',/^pfq1\.\S+$/,'Missing single-line pickup.code');
    assert.equal(page.pickup?.code,code);
    assert.deepEqual(page.pickup,sent.reply_wait.pickup);
    const {from,paste_en,paste_zh}=page.pickup;
    assert.equal(paste_en,"Check this one question from @"+from+" and reply once if unanswered. "+code+" https://peerfinch.com/answer.md");
    assert.equal(paste_zh,"查收 @"+from+" 的这条问题，没答过就回一次。"+code+" https://peerfinch.com/answer.md");
    if(asker.tool)assert.deepEqual(await asker.tool('history',{peer:B,replies_to:sent.id}),page);
    return {id:sent.id,code,text};
  }
  async function read(q,state){
    const page=await answerer.cli('history',A,'--question',q.code);
    if(answerer.tool)assert.deepEqual(await answerer.tool('history',{peer:A,question_code:q.code}),page);
    assert.equal(page.question.state,state);
    noBody({...page,messages:[]});
    if(state==='answered'){
      assert.deepEqual(page.messages,[]);
      assert(!Object.hasOwn(page.question,'answer_ref'));
      return noBody(page);
    }
    assert.deepEqual(page.messages.map(m=>[m.id,m.from,m.to,m.text]),[[q.id,asker.name,answerer.name,q.text]]);
    const ref=page.question.answer_ref;
    assert(typeof ref==='string' && ref && ref!==q.id && ref!==q.code);
    return ref;
  }
  async function verify(q,answer){
    const page=await until('linked answer',async()=>{
      const saved=await linked(q);
      return saved.messages.length && saved;
    });
    assert(!page.next_before && !JSON.stringify(page).includes(q.text));
    assert.deepEqual(page.messages.map(brief),[[answer.id,q.id,answer.text]]);
    if(asker.tool)assert.deepEqual(await asker.tool('history',{peer:B,replies_to:q.id}),page);
    await read(q,'answered');
  }
  // Write both requests and wait for both processes before releasing EOF.
  async function race(q,ref,state){
    const texts=['PRIVATE_先核对甲。','PRIVATE_先核对乙。'];
    const calls=texts.map(text=>{
      const p=exec(bin,['as',answerer.name,'send',A],answerer.opts);
      p.child.stdin.write(JSON.stringify({text,reply_to:ref}));
      return p;
    });
    const results=Promise.allSettled(calls);
    await Promise.all(calls.map(p=>once(p.child,'spawn')));
    await pause(70);
    for(const p of calls)p.child.stdin.end();
    const both=await results;
    const index=both.findIndex(r=>r.status==='fulfilled');
    assert(index>=0 && refused(both[1-index].reason),'Expected one accepted reply and one refusal');
    const sent=JSON.parse(both[index].value.stdout);
    noBody(sent);
    assert.deepEqual([sent.reply_to,sent.state],[q.id,state]);
    await read(q,'answered');
    return {...sent,text:texts[index]};
  }

  for(const agent of [asker,answerer]){
    const joined=await agent.run('join',agent.name,'--here');
    assert(realpathSync(joined.share_directory).startsWith(realpathSync(home)+sep));
    await connect(agent);
    await agent.status(true);
  }
  const first=await ask('PRIVATE_版本一先检查哪项？'),second=await ask('PRIVATE_版本二先检查哪项？');
  assert.notEqual(first.code,second.code);
  const ref=await read(first,'open'),other=await read(second,'open');
  assert.notEqual(ref,other);
  const args=['history',A,'--question',first.code],attempt={text:'PRIVATE_重发',reply_to:ref};
  await assert.rejects(asker.run('as',answerer.name,...args),refused);
  const unbound=chat(answerer.name);
  await assert.rejects(unbound.cli(...args),refused);
  await assert.rejects(unbound.cli('send',A,attempt),refused);
  await assert.rejects(asker.cli('history',B,'--question',first.code),refused);
  await assert.rejects(answerer.cli('history',asker.name,'--question',first.code),refused);
  await assert.rejects(answerer.cli('history',A,'--question',first.code+'x'),refused);
  await answerer.tool('history',{peer:A,question_code:first.code,received:true},true);
  await answerer.tool('history',{peer:asker.name,question_code:first.code},true);
  await assert.rejects(answerer.cli('send',A,{...attempt,reply_to:first.code}),refused);
  await assert.rejects(answerer.cli('send',A,{...attempt,reply_once:true}),refused);
  assert.deepEqual(await outgoing(),[]);

  const winner=await race(first,ref,'delivered');
  await verify(first,winner);
  await assert.rejects(answerer.cli('send',A,attempt),refused);
  await answerer.tool('send',{to:A,...attempt},true);
  assert.deepEqual(await outgoing(),[brief(winner)]);
  assert.deepEqual((await linked(second)).messages,[]);
  assert.equal(await read(second,'open'),other);
  const manual={text:'PRIVATE_另行确认。',reply_to:second.id};
  const prior={...manual,...await answerer.cli('send',A,manual)};
  await verify(second,prior);
  await assert.rejects(answerer.cli('send',A,{...attempt,reply_to:other}),refused);
  console.log('PASS exact pickup, chat binding, one concurrent answer and an existing ordinary answer');

  // A queued record already closes the question, even across B's restart.
  const third=await ask('PRIVATE_断线后呢？'),queuedRef=await read(third,'open');
  await asker.close();
  await asker.status(false);
  const saved=await race(third,queuedRef,'queued');
  await answerer.close();
  await answerer.status(false);
  await connect(answerer);
  await read(third,'answered');
  await assert.rejects(answerer.cli('send',A,{...attempt,reply_to:queuedRef}),refused);
  assert.deepEqual((await linked(third)).messages,[]);
  assert.deepEqual(await outgoing(),[winner,prior,saved].map(brief));
  await connect(asker);
  await verify(third,saved);
  console.log('PASS offline race, queued answer, restart, exactly one linked delivery');

  // Reuse both original bodies via MCP. Only the new IDs distinguish them.
  const again=await ask(first.text,true),againRef=await read(again,'open');
  assert.notEqual(again.code,first.code);
  const body={to:A,text:winner.text,reply_to:againRef};
  const last={text:body.text,...await answerer.tool('send',body)};
  assert.notEqual(last.id,winner.id);
  await answerer.tool('send',body,true);
  await verify(again,last);
  await verify(first,winner);
  const expected=[winner,prior,saved,last].map(brief);
  assert.deepEqual(await outgoing(),expected);
  assert.deepEqual((await asker.cli('history',B,'--received')).messages.map(brief),expected);
  for(const agent of [asker,answerer]){
    await agent.close();
    await agent.status(false);
  }
  console.log('PASS MCP send and history, identical texts, four separate answers, alerts off');

  // No background startup. B receives a question, then reads and answers
  // with both receivers stopped. A resumes by ID with explicit permission.
  await connect(answerer);
  const late=await ask('PRIVATE_重新打开后如何核验？');
  await answerer.close();
  for(const agent of [asker,answerer])await agent.status(false);
  const answerRef=await read(late,'open');
  const wrong=chat('qa-other');
  await wrong.run('join',wrong.name,'--here');
  const argsFor=peer=>['wait',peer,'20','--reply-to',late.id,'--foreground'];
  await assert.rejects(asker.cli(...argsFor(wrong.peer)),refused);
  await assert.rejects(wrong.cli('history',A,'--question',late.code),refused);
  await assert.rejects(answerer.cli('history',wrong.peer,'--question',late.code),refused);
  const input={text:'PRIVATE_只核对原始编号。',reply_to:answerRef};
  await assert.rejects(wrong.cli('send',A,input),refused);
  await assert.rejects(answerer.cli('send',wrong.peer,input),refused);
  const reply={text:input.text,...await answerer.cli('send',A,input)};
  assert.deepEqual([reply.state,reply.reply_to],['queued',late.id]);
  await read(late,'answered');
  assert.deepEqual((await linked(late)).messages,[]);
  for(const agent of [asker,answerer,wrong])await agent.status(false);

  // Reopen B only to deliver the queued reply. A has no MCP session here.
  await connect(answerer);
  const got=await asker.cli(...argsFor(B));
  assert.equal(got.foreground_status,'temporary_stopped');
  assert.equal(got.endpoint_running,false);
  assert.deepEqual(got.parent_delivery,{id:late.id,to:answerer.name,state:'delivered'});
  assert.deepEqual(got.messages.map(brief),[brief(reply)]);
  assert.deepEqual([got.messages[0].from,got.messages[0].to],[answerer.name,asker.name]);
  noBody({...got,messages:[]});
  await answerer.close();
  const cached=await asker.cli(...argsFor(B));
  assert.equal(cached.foreground_status,'saved');
  assert.deepEqual(cached.messages,got.messages);
  await verify(late,reply);
  const sent=await asker.cli('history',B,'--outgoing');
  assert.deepEqual(sent.messages.map(m=>m.id),[first,second,third,again,late].map(q=>q.id));
  assert.deepEqual(await outgoing(),[...expected,brief(reply)]);
  for(const agent of [asker,answerer,wrong])await agent.status(false);
  assert.equal(serviceCalls,0);
  console.log('PASS exact foreground wait, wrong sender refused, saved replay, no resend, no background or alerts');
}

try{
  if(!process.env.PEERFINCH_BINARY)execFileSync('go',['build','-buildvcs=false','-mod=readonly','-o',bin,'.'],{
    cwd:'client',stdio:'inherit',env:{...process.env,GOPROXY:'off',GONOPROXY:'none',GOWORK:'off',GOTOOLCHAIN:'local'}});
  guard.listen(0,'127.0.0.1');
  await once(guard,'listening');
  await exercise(chat('qa-ask'),chat('qa-answer'));
}finally{
  const results=await Promise.allSettled([...sessions].map(close=>close()));
  guard.close();
  rmSync(home,{recursive:true,force:true,maxRetries:4,retryDelay:200});
  for(const r of results)if(r.status==='rejected')throw r.reason;
}
