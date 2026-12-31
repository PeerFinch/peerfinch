// node tests/compat/exact-answer.mjs with root npm dependencies and
// PEERFINCH_BINARY or cached Go modules. All approvals here are scripted
// decisions for synthetic mail between two disposable, signed-out logins.
import assert from 'node:assert/strict';
import {execFile,execFileSync,spawn} from 'node:child_process';
import {randomUUID} from 'node:crypto';
import {once} from 'node:events';
import {mkdirSync,mkdtempSync,readdirSync,realpathSync,rmSync} from 'node:fs';
import {homedir,tmpdir} from 'node:os';
import {delimiter,join,resolve} from 'node:path';
import {setTimeout as pause} from 'node:timers/promises';
import {promisify} from 'node:util';

const root=realpathSync(mkdtempSync(join(tmpdir(),'pf-exact-answer-')));
function directory(name){
  const path=join(root,name);
  mkdirSync(path,{mode:0o700});
  return path;
}
const project=directory('original project'),empty=directory('empty');
const bin=process.env.PEERFINCH_BINARY?resolve(process.env.PEERFINCH_BINARY):
  join(root,process.platform==='win32'?'client.exe':'client');
const isolated=home=>({HOME:home,USERPROFILE:home,APPDATA:home,LOCALAPPDATA:home,CODEX_HOME:home,
  XDG_CONFIG_HOME:home,XDG_CACHE_HOME:home,XDG_DATA_HOME:home,XDG_STATE_HOME:home,TMPDIR:home,TEMP:home,TMP:home});
const system={SYSTEMROOT:process.env.SYSTEMROOT,WINDIR:process.env.WINDIR};
const exec=promisify(execFile),receivers=[];
const question='PRIVATE_重试上传时，如何避免重复订单？';
const first='PRIVATE_按订单号去重。\n用同名但不同编号的两笔订单验证。';
const later='PRIVATE_还可以检查断网后重新连接的情况。';
const note={goal:'核对重试逻辑',context:'已收到测试建议。',next:'复述选择的答复，先别执行。'};
const save=['handoff','save','--here','--exact-reply','--approved'];
const refused=e=>e.code===1 && !e.stdout && !!e.stderr && !/PRIVATE_|PFH-|[a-f0-9]{32}/.test(e.stderr);
let service;

function chat(home,cwd,host,url){
  const local='http://127.0.0.1:1';
  const env={...system,...isolated(home),PATH:empty,[host]:randomUUID(),PEERFINCH_CONNECT:url,
    PEERFINCH_ROUTE:'relay',PEERFINCH_SERVER:local,PEERFINCH_ACCOUNT_ORIGIN:local,HTTP_PROXY:local,HTTPS_PROXY:local};
  return {cwd,env};
}
async function cli(a,...args){
  const input=typeof args.at(-1)==='object'?JSON.stringify(args.pop()):undefined;
  const call=exec(bin,args,{cwd:a.cwd,env:a.env,timeout:30000,windowsHide:true});
  call.child.stdin.end(input);
  const {stdout,stderr}=await call;
  assert.equal(stderr,'');
  return JSON.parse(stdout||'null');
}
const as=(a,...args)=>cli(a,'as',a.name,...args);
const history=async a=>(await as(a,'history','@'+a.peer)).messages;
async function until(label,probe){
  const deadline=Date.now()+30000;
  do{
    const result=await probe();
    if(result)return result;
    await pause(120);
  }while(Date.now()<deadline);
  assert.fail('Timed out waiting for '+label);
}

async function connect(a,b){
  for(const agent of [a,b]){
    agent.card=await cli(agent,'exchange','show','--create-if-missing','--approved');
    agent.name=agent.card.self;
    assert.equal((await cli(agent,'account','status')).status,'signed_out');
  }
  for(const [owner,other] of [[a,b],[b,a]]){
    const {self:peer,own_link:link,own_fingerprint:fingerprint}=other.card;
    owner.peer=peer;
    assert.deepEqual(await as(owner,'exchange','check',{link}),{self:owner.name,state:'confirm',peer,fingerprint});
    const saved=await as(owner,'exchange','add','--approved',{link,peer,fingerprint,policy:'send'});
    assert.deepEqual(saved,{...owner.card,state:'saved',peer,fingerprint,policy:'send'});
    assert.equal((await cli(owner,'current')).endpoint_running,false);
  }
  for(const agent of [a,b]){
    const child=spawn(bin,['as',agent.name,'connect'],{cwd:agent.cwd,env:agent.env,windowsHide:true,timeout:150000});
    const done=once(child,'close');
    child.stdout.resume();
    child.stderr.resume();
    receivers.push(async()=>{child.stdin.end();assert.deepEqual(await done,[0,null])});
  }
  for(const agent of [a,b]){
    await until('loopback relay',async()=>{
      const {contacts}=await as(agent,'contacts');
      assert.equal(contacts.length,1);
      const [peer]=contacts;
      assert(peer.name===agent.peer && peer.policy==='send' && !peer.mine && !peer.on_device);
      return peer.connection==='relay';
    });
  }
}
async function stop(){
  const results=await Promise.allSettled(receivers.splice(0).map(close=>close()));
  const relay=service;
  service=undefined;
  await relay?.close();
  for(const result of results)if(result.status==='rejected')throw result.reason;
}

// A decision applies only to this exact pending item. Neither a successful
// queue operation nor an approval is evidence of delivery.
async function deliver(sender,recipient,text,reply_to,holdIncoming=false){
  const draft=await as(sender,'send','@'+recipient.name,{text,reply_to});
  const {id}=draft;
  assert.match(id,/^[a-f0-9]{32}$/);
  assert.deepEqual([draft.state,draft.to,draft.reply_to],['awaiting_owner',recipient.name,reply_to]);
  const pending=await as(sender,'pending');
  assert.equal(pending.length,1);
  const item=await as(sender,'pending',id);
  assert.deepEqual(item,pending[0]);
  assert.deepEqual([item.id,item.peer,item.direction],[id,recipient.name,'out']);
  assert(!item.expired && !item.closed);
  function verify(row,state){
    assert.deepEqual([row.id,row.from,row.to,row.text,row.reply_to,row.files,row.state],
      [id,sender.name,recipient.name,text,reply_to,undefined,state]);
  }
  verify(item.review,'awaiting_owner');
  assert(!(await history(recipient)).some(m=>m.id===id));
  await assert.rejects(as(recipient,'approve',id),refused);
  await as(sender,'approve',id);
  assert.deepEqual(await as(sender,'pending'),[]);
  await assert.rejects(as(sender,'pending',id),refused);
  if(holdIncoming){
    const offer=await until('incoming offer',async()=>(await as(recipient,'pending')).find(row=>row.id===id));
    assert.deepEqual(await as(recipient,'pending',id),offer);
    assert.deepEqual([offer.peer,offer.direction,offer.review,offer.text],[sender.name,'in',undefined,undefined]);
    assert(!JSON.stringify(offer).includes(text));
    await assert.rejects(as(recipient,'history','@'+sender.name,'--received-id',id),refused);
    await as(recipient,'approve',id);
    await assert.rejects(as(recipient,'pending',id),refused);
  }
  const sent=await until('delivery receipt',async()=>(await history(sender)).find(m=>m.id===id&&m.state==='delivered'));
  verify(sent,'delivered');
  const received=(await as(recipient,'history','@'+sender.name,'--received-id',id)).messages[0];
  verify(received,'received');
  for(const row of [sent,received])assert(row.route==='relay' && row.direct_replies);
  return received;
}

async function exercise(a,b){
  await connect(a,b);
  const names=await as(a,'alias','set','@'+b.name,'--friend','PRIVATE_owner','--agent','PRIVATE_contact');
  assert.equal(names.agent_alias,'PRIVATE_contact');
  const q=await deliver(a,b,question);
  const answer=await deliver(b,a,first,q.id);
  assert.equal(answer.agent_alias,'PRIVATE_contact');
  console.log('PASS separate signed-out owners, two exact approvals and one linked answer over the loopback relay');

  const input={...note,self:a.name,peer:'@'+b.name,sent_id:q.id,reply_id:answer.id};
  const privateFields=['PRIVATE_',a.name,b.name,q.id,answer.id];
  function noMail(value){
    const raw=JSON.stringify(value);
    assert(privateFields.every(field=>!raw.includes(field)),'Unexpected mail or private contact details');
  }
  await assert.rejects(cli(a,...save.slice(0,-1),input),refused);
  await assert.rejects(cli(a,...save,{...input,reply_id:q.id}),refused);
  const saved=await cli(a,...save,input);
  const {created,expires}=saved;
  assert.deepEqual([saved.state,saved.here,saved.has_exact_reply_link],['saved',true,true]);
  assert(!saved.has_reply_link && !saved.has_review_link && !saved.exact_reply && !saved.note);
  assert.equal(expires-created,7*86400000);
  noMail(saved);

  const newer=await deliver(b,a,later,q.id);
  privateFields.push(newer.id);
  const sent=(await as(a,'history','@'+b.name,'--outgoing')).messages;
  assert.equal(sent.length,1);
  assert.deepEqual([sent[0].id,sent[0].linked_reply_count,sent[0].latest_reply_id],[q.id,2,newer.id]);
  // The recipient can require their own decision before receiving a
  // later question. It must not become a replacement for the saved pair.
  await as(b,'policy',a.name,'both');
  const extra=await deliver(a,b,'PRIVATE_extra_question',undefined,true);
  privateFields.push(extra.id);
  console.log('PASS one pending item, metadata-only incoming offer and exact received lookup after approval');
  await stop();
  for(const agent of [a,b]){
    const c=await cli(agent,'current');
    assert.deepEqual([c.name,c.endpoint_running,c.alerts_active,c.background_verified],[agent.name,false,false,false]);
    assert.deepEqual((await history(agent)).map(m=>m.id).sort(),[q.id,answer.id,newer.id,extra.id].sort());
  }
  console.log('PASS second answer confirmed as latest on the same question, both receivers and relay stopped');

  // The new chat learns the selector only from this folder's listing.
  const fresh=chat(a.env.HOME,project,'CLAUDE_CODE_SESSION_ID','http://127.0.0.1:1');
  const page=await cli(fresh,'handoff','here','--approved');
  assert.equal(page.state,'found');
  assert.deepEqual(page.choices,[{code:saved.code,goal:note.goal,created,expires,has_exact_reply_link:true}]);
  noMail(page);
  const {code}=page.choices[0],open=['handoff','open',code];
  const plain=await cli(fresh,...open,'--approved');
  assert.deepEqual([plain.state,plain.note,plain.has_exact_reply_link],['open',note,true]);
  assert(!plain.has_reply_link && !plain.has_review_link && !plain.exact_reply && !plain.reply && !plain.review);
  noMail(plain);
  await assert.rejects(cli(fresh,...open,'--exact-reply'),refused);
  await assert.rejects(cli(fresh,...open,'--reply','--approved'),refused);
  await assert.rejects(cli(fresh,...save,input),refused);
  await assert.rejects(cli({...b,cwd:project},...open,'--exact-reply','--approved'),refused);
  const wrong=await cli({...fresh,cwd:b.cwd},...open,'--exact-reply','--approved');
  assert.deepEqual([wrong.state,wrong.note,wrong.exact_reply],['different_folder',undefined,undefined]);
  noMail(wrong);
  async function exact(expected){
    const {exact_reply,...view}=await cli(fresh,...open,'--exact-reply','--approved');
    assert.deepEqual([view.state,view.note,view.has_exact_reply_link],['open',note,true]);
    noMail(view);
    assert.deepEqual(exact_reply,expected);
    const state=await cli(fresh,'current');
    assert.deepEqual([state.host_session,state.can_bind_here,state.name],['single',true,undefined]);
    assert.equal((await cli(a,'current')).endpoint_running,false);
  }
  await exact({state:'received',sent_id:q.id,id:answer.id,from:b.name,text:first,received_at:answer.created});
  console.log('PASS fresh unbound chat opens only the selected answer, with no later answer or private aliases');

  for(const policy of ['free','both','blocked']){
    await as(a,'policy',b.name,policy);
    await exact({state:'unavailable'});
  }
  assert.deepEqual(readdirSync(project),[]);
  console.log('PASS changed permission and block withhold the answer, preserve the note and leave the chat unbound');
}

try{
  if(!process.env.PEERFINCH_BINARY){
    const gopath=process.env.GOPATH?.split(delimiter)[0]||join(homedir(),'go');
    const env={...system,...isolated(directory('build')),PATH:process.env.PATH,GOROOT:process.env.GOROOT,
      GOCACHE:process.env.GOCACHE,GOMODCACHE:process.env.GOMODCACHE||join(gopath,'pkg','mod'),
      GOENV:'off',GOWORK:'off',GOTOOLCHAIN:'local',GOPROXY:'off',GONOPROXY:'none',GOSUMDB:'off',CGO_ENABLED:'0'};
    execFileSync('go',['build','-buildvcs=false','-mod=readonly','-o',bin,'.'],{cwd:'client',env,stdio:'inherit'});
  }
  // The local Worker has a separate disposable home and no host session,
  // deployment credentials, metrics or asynchronous log files.
  for(const key of Object.keys(process.env)){
    if(/^(CLOUDFLARE|CF|WRANGLER|CODEX|CLAUDE_CODE|PEERFINCH)_/i.test(key))delete process.env[key];
  }
  Object.assign(process.env,isolated(directory('worker')),{WRANGLER_SEND_METRICS:'false',WRANGLER_WRITE_LOGS:'false',CI:'1'});
  const {friendService}=await import('../fixture.mjs');
  service=await friendService();
  assert.match(service.url,/^http:\/\/127\.0\.0\.1:\d+$/);
  await exercise(chat(directory('asker'),project,'CODEX_THREAD_ID',service.url),
    chat(directory('friend'),directory('other project'),'CLAUDE_CODE_SESSION_ID',service.url));
}finally{
  try{await stop()}finally{rmSync(root,{recursive:true,force:true,maxRetries:5,retryDelay:200})}
}
