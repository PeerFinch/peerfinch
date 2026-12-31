// node tests/compat/project-review.mjs from the repository root.
// Optional PEERFINCH_BINARY and PEERFINCH_OLD_BINARY (v0.37 or v0.38).
// The default build uses Go with locally cached client modules.
// A and B use the real invitation flow. C has no identity, invitation,
// question ID or answer ID. No installed host, account or model is needed.
import assert from 'node:assert/strict';
import {execFile,execFileSync,spawn} from 'node:child_process';
import {createHash,randomUUID} from 'node:crypto';
import {once} from 'node:events';
import {mkdirSync,mkdtempSync,readdirSync,readFileSync,rmSync} from 'node:fs';
import {createServer} from 'node:net';
import {homedir,tmpdir} from 'node:os';
import {delimiter,join,resolve} from 'node:path';
import {setTimeout as pause} from 'node:timers/promises';
import {promisify} from 'node:util';

const root=mkdtempSync(join(tmpdir(),'pf-project-review-'));
const directory=name=>{
  const path=join(root,name);
  mkdirSync(path,{mode:0o700});
  return path;
};
const home=directory('login'),project=directory('upload project');
const bin=process.env.PEERFINCH_BINARY?resolve(process.env.PEERFINCH_BINARY):
  join(root,process.platform==='win32'?'test-client.exe':'test-client');
const old=process.env.PEERFINCH_OLD_BINARY?resolve(process.env.PEERFINCH_OLD_BINARY):null;
const exec=promisify(execFile),sessions=[];
const isolated=dir=>({HOME:dir,USERPROFILE:dir,APPDATA:dir,LOCALAPPDATA:dir,XDG_CONFIG_HOME:dir,
  XDG_CACHE_HOME:dir,XDG_DATA_HOME:dir,XDG_STATE_HOME:dir,TMPDIR:dir,TEMP:dir,TMP:dir});
let calls=0;
const guard=createServer(socket=>{calls++;socket.destroy()});
const refused=e=>e.code===1 && !e.stdout && !!e.stderr && !/PRIVATE_|PFH-|[a-f0-9]{32}/.test(e.stderr);
const note={goal:'核对上传重试',context:'已完成一次复核。',next:'确认复核人的测试建议。'};
const question='PRIVATE_断线重连后自动重试文件上传，怎么验证它不会覆盖同名文件？';
const answer='PRIVATE_断网前上传 A，断网后选择同名文件 B。\n重连时核对两个摘要，确认重试仍指向 A，且 B 未被覆盖。';
const save=['handoff','save','--here','--review','--approved'];
const here=['handoff','here','--approved'];
const open=code=>['handoff','open',code,'--review','--approved'];

function chat({dir=home,cwd=project,host='codex',binary=bin}={}){
  const local='http://127.0.0.1:'+guard.address().port;
  const env={...isolated(dir),PATH:dir,CODEX_HOME:dir,SYSTEMROOT:process.env.SYSTEMROOT,WINDIR:process.env.WINDIR,
    PEERFINCH_CONNECT:local,PEERFINCH_SERVER:local,PEERFINCH_ACCOUNT_ORIGIN:local,HTTP_PROXY:local,HTTPS_PROXY:local};
  if(host==='codex')env.CODEX_THREAD_ID=randomUUID();
  if(host==='claude')env.CLAUDE_CODE_SESSION_ID=randomUUID();
  const opts={cwd,env,timeout:40000,windowsHide:true};
  const invoke=async(binary,args)=>{
    const input=typeof args.at(-1)==='object'?JSON.stringify(args.pop()):undefined;
    const call=exec(binary,args,opts);
    call.child.stdin.end(input);
    const {stdout,stderr}=await call;
    assert.equal(stderr,'');
    return args[0]==='version'?stdout.trim():JSON.parse(stdout);
  };
  const run=(...args)=>invoke(self.binary,args);
  const self={run,opts,binary,legacy:(...args)=>invoke(old,args)};
  self.as=(...args)=>run('as',self.name,...args);
  self.running=async()=>{
    const c=await run('current');
    assert.deepEqual([c.name,c.alerts_active,c.background_verified],[self.name,false,false]);
    return c.endpoint_running;
  };
  return self;
}

// One temporary review. The two waits overlap. Each command runs in its own process.
async function review(a,b){
  const version=await a.run('version');
  const create=['--require-version',version,'--create-if-missing'],wait=['--foreground','25'];
  const invite=await a.run('review','invite',...create);
  assert(invite.created_identity && invite.role==='asker' && invite.code);
  const {code}=invite;
  a.name=invite.self;
  async function ask(){
    const ready=await a.as('review','status',code,...wait);
    assert.deepEqual([ready.state,ready.role,ready.policy],['accepted','asker','free']);
    assert(['peer_foreground','accepted'].includes(ready.foreground_status));
    const got=await a.as('review','ask',code,'--to',ready.peer,...wait,{text:question});
    assert.deepEqual([got.phase,got.peer,got.receipt.route,got.receipt.state],
      ['answer_received',ready.peer,'local','delivered']);
    return got;
  }
  async function respond(){
    const incoming=await b.run('review','accept',code,'--from',a.name,...create,...wait);
    assert.deepEqual([incoming.created_identity,incoming.role,incoming.peer,incoming.phase,incoming.policy,
      incoming.question.text,incoming.answer],[true,'reviewer',a.name,'question_received','free',question,undefined]);
    b.name=incoming.self;
    return b.as('review','answer',code,'--reply-to',incoming.question.id,...wait,{text:answer});
  }
  const results=await Promise.allSettled([ask(),respond()]);
  for(const result of results)if(result.status==='rejected')throw result.reason;
  const [got,sent]=results.map(r=>r.value);
  const q=got.receipt.id,r=sent.receipt.id;
  assert(q && r && q!==r && a.name!==b.name);
  assert.deepEqual([sent.phase,sent.receipt.route,sent.receipt.state,sent.receipt.reply_to],
    ['answer_delivered','local','delivered',q]);
  assert.deepEqual([got.peer,got.question.id,got.answer.id,got.answer.reply_to,got.answer.text],
    [b.name,q,r,q,answer]);
  assert.deepEqual(await Promise.all([a.running(),b.running()]),[false,false]);
  console.log('PASS v'+version+' · two new chats · one local review invitation · exact answer delivered · receivers off');
  return {code,q,r};
}

// Only the unrelated ordinary messages need receivers. Closing stdin stops both.
async function start(agent){
  const child=spawn(bin,['as',agent.name,'connect'],{...agent.opts,timeout:120000});
  const done=once(child,'close');
  sessions.push(async()=>{
    child.stdin.end();
    assert.deepEqual(await done,[0,null]);
  });
  const deadline=Date.now()+15000;
  while(!await agent.running()){
    assert(child.exitCode===null && Date.now()<deadline,'Receiver failed to start');
    await pause(75);
  }
}
async function ordinary(a,b,q){
  try{
    await start(a);
    await start(b);
    const other=await a.as('send','@'+b.name,{text:question});
    const reply=await b.as('send','@'+a.name,{text:'PRIVATE_other',reply_to:other.id});
    const later=await b.as('send','@'+a.name,{text:'PRIVATE_later',reply_to:q});
    for(const sent of [other,reply,later])assert.deepEqual([sent.route,sent.state],['local','delivered']);
    assert.deepEqual([reply.reply_to,later.reply_to],[other.id,q]);
    return {other:other.id,reply:reply.id,later:later.id};
  }finally{
    const results=await Promise.allSettled(sessions.splice(0).map(stop=>stop()));
    for(const result of results)if(result.status==='rejected')throw result.reason;
  }
}

// Compare this disposable login before and after reads, independent of storage layout.
function snapshot(dir=home){
  return readdirSync(dir,{withFileTypes:true}).sort((a,b)=>a.name.localeCompare(b.name)).map(entry=>{
    const path=join(dir,entry.name);
    if(entry.isDirectory())return [entry.name,snapshot(path)];
    assert(entry.isFile());
    return [entry.name,createHash('sha256').update(readFileSync(path)).digest('hex')];
  });
}

async function exercise(a,b){
  const {code:invite,q,r}=await review(a,b);
  const input={...note,self:a.name,peer:'@'+b.name,question_id:q,review_answer_id:r};
  const hidden=[invite,a.name,b.name,q,r,'PRIVATE_'];
  const noMail=value=>{
    const raw=JSON.stringify(value);
    for(const secret of hidden)assert(!raw.includes(secret),'Unexpected review or mail details');
  };
  const noPrivateNames=value=>assert.doesNotMatch(JSON.stringify(value),/PRIVATE_OWNER|PRIVATE_LOCAL/,
    'A fresh chat received private address book notes');
  async function unavailable(request,field){
    try{
      const result=await request;
      assert.deepEqual(result[field],{state:'unavailable'});
      noMail(result);
    }catch(e){
      if(!refused(e))throw e;
    }
  }
  const stopped=async()=>assert.deepEqual(await Promise.all([a.running(),b.running()]),[false,false]);
  const unbound=async c=>{
    const v=await c.run('current');
    assert.deepEqual([v.host_session,v.can_bind_here,v.name],['single',true,undefined]);
  };

  // The owner approves one exact pair. No project files or transcripts are copied.
  const saved=await a.run(...save,input);
  const {code,created,expires}=saved;
  assert.deepEqual([saved.state,saved.here,saved.has_review_link,saved.has_reply_link],
    ['saved',true,true,undefined]);
  assert.match(code,/^PFH-/);
  assert.equal(expires-created,7*86400000);
  assert(!saved.note && !saved.review && !saved.reply);
  noMail(saved);
  const before=snapshot();
  const c=chat({host:'claude'});

  // First two calls in C. Its only selector comes from this folder's listing.
  const page=await c.run(...here);
  assert.equal(page.state,'found');
  assert.deepEqual(page.choices,[{code,created,expires,goal:note.goal,has_review_link:true}]);
  noMail(page);
  const selected=page.choices[0].code;
  async function exact(){
    const result=await c.run(...open(selected));
    assert.deepEqual([result.state,result.has_review_link,result.note,result.reply],['open',true,note,undefined]);
    const v=result.review;
    assert.deepEqual([v.state,v.question_id,v.review_answer_id,v.from,v.text],['answer_received',q,r,b.name,answer]);
    noPrivateNames(result);
    noMail({...result,review:undefined});
    noMail({...v,question_id:undefined,review_answer_id:undefined,from:undefined,text:undefined});
    return v;
  }
  await exact();
  const plain=await c.run('handoff','open',selected,'--approved');
  assert.deepEqual([plain.state,plain.has_review_link,plain.note,plain.review,plain.reply],
    ['open',true,note,undefined,undefined]);
  noMail(plain);
  await unbound(c);
  await stopped();
  assert.deepEqual(snapshot(),before);
  console.log('PASS fresh chat · find here and read in two calls · ordinary open shows only the note');

  // A later direct reply has the very same parent. It is never a formal answer.
  const {other,reply,later}=await ordinary(a,b,q);
  hidden.push(other,reply,later);
  await stopped();
  const linked=async()=> (await a.as('history','@'+b.name,'--replies-to',q)).messages.map(m=>m.id).sort();
  assert.deepEqual(await linked(),[r,later].sort());
  const unchanged=snapshot();
  if(old){
    await assert.rejects(c.legacy(...open(code)),refused);
    await assert.rejects(a.legacy(...save,input),refused);
    const legacy=await c.legacy('handoff','open',code,'--approved');
    assert.deepEqual(legacy.note,note);
    noMail(legacy);
    // Older builds may see a reference, but the direct reply sent after
    // the original review must never be returned in its place.
    await unavailable(c.legacy('handoff','open',code,'--reply','--approved'),'reply');
    assert.deepEqual(snapshot(),unchanged);
    console.log('PASS older client declines review flags and cannot substitute the later direct reply');
  }
  for(const bad of [{question_id:other},{review_answer_id:later},{review_answer_id:reply},
    {question_id:other,review_answer_id:reply},{self:b.name},{peer:'@'+a.name},{review_answer_id:undefined}]){
    await assert.rejects(a.run(...save,{...input,...bad}),refused);
  }
  for(const agent of [b,c])await assert.rejects(agent.run(...save,input),refused);
  await assert.rejects(a.run(...save.slice(0,-1),input),refused);
  await assert.rejects(a.run('handoff','save','--review','--approved',input),refused);
  await assert.rejects(a.run('handoff','save','--here','--reply','--approved',
    {...note,self:a.name,peer:'@'+b.name,sent_id:q}),refused);
  await assert.rejects(c.run('handoff','open',code,'--reply','--approved'),refused);
  await assert.rejects(c.run('handoff','open',code,'--review'),refused);
  await exact();
  assert.deepEqual(snapshot(),unchanged);
  console.log('PASS same question and newer ordinary reply · wrong IDs, wrong sender and missing consent refused');

  for(const agent of [b,chat({host:'none'})])await unavailable(agent.run(...open(code)),'review');
  const elsewhere=chat({cwd:directory('other folder')});
  assert.equal((await elsewhere.run(...here)).state,'empty');
  const wrong=await elsewhere.run(...open(code));
  assert.deepEqual([wrong.state,wrong.note,wrong.review],['different_folder',undefined,undefined]);
  noMail(wrong);
  await assert.rejects(elsewhere.run('handoff','open',code,'--moved','--review','--approved'),refused);
  await assert.rejects(chat({dir:directory('other login')}).run(...open(code)),refused);
  await unbound(c);
  await stopped();
  assert.deepEqual(snapshot(),unchanged);
  console.log('PASS another login, folder, missing host or conflicting identity cannot read the review');

  // A's private names change after the review was saved. Only the reviewer's
  // own shared name may accompany its verified handle in the new chat.
  const shared='文件验收';
  await b.as('alias','self',shared);
  const labels=await a.as('alias','set','@'+b.name,'--friend','PRIVATE_OWNER','--agent','PRIVATE_LOCAL');
  assert.deepEqual([labels.friend_alias,labels.agent_alias],['PRIVATE_OWNER','PRIVATE_LOCAL']);
  assert.equal((await exact()).display_name,shared);

  // Removing the selected review must also leave independent links usable.
  const writer=old?a.legacy:a.run;
  const direct=await writer('handoff','save','--here','--reply','--approved',
    {...note,self:a.name,peer:'@'+b.name,sent_id:other});
  assert(direct.has_reply_link && !direct.has_review_link && direct.code!==code);
  await assert.rejects(c.run(...open(direct.code)),refused);
  assert.equal((await c.run('handoff','forget',code,'--approved')).state,'forgotten');
  const retained=await c.run(...here);
  assert.deepEqual(retained.choices.map(row=>row.code),[direct.code]);
  noMail(retained);
  await assert.rejects(c.run(...open(code)),refused);
  const ordinaryCopy=await c.run('handoff','open',direct.code,'--reply','--approved');
  noPrivateNames(ordinaryCopy);
  assert.deepEqual([ordinaryCopy.reply.id,ordinaryCopy.reply.text,ordinaryCopy.reply.from,
    ordinaryCopy.reply.display_name,ordinaryCopy.review],[reply,'PRIVATE_other',b.name,shared,undefined]);
  console.log('PASS fresh chat sees no private contact notes in either a review or a direct reply');
  assert.equal((await c.run('handoff','forget',direct.code,'--approved')).state,'forgotten');
  assert.equal((await c.run(...here)).state,'empty');
  const original=await a.run('review','recall',{question_id:q});
  assert.deepEqual([original.phase,original.answer.id,original.answer.reply_to,original.answer.text],
    ['answer_received',r,q,answer]);
  assert.deepEqual(await linked(),[r,later].sort());
  await unbound(c);
  await stopped();
  assert.deepEqual(readdirSync(project),[]);
  console.log('PASS forget removes access · original review and direct replies preserved · no binding or restart');
}

// The owner upgrades after yesterday's review. Keep A's original host
// session, home and exact IDs. Never rejoin or ask B to answer again.
async function upgrade(){
  const dir=directory('existing login');
  const a=chat({dir,binary:old}),b=chat({dir,binary:old});
  const {q,r}=await review(a,b);
  a.binary=bin;
  const saved=await a.run(...save,{...note,self:a.name,peer:'@'+b.name,question_id:q,review_answer_id:r});
  assert(saved.has_review_link && !saved.review);
  const c=chat({dir,host:'claude'});
  const page=await c.run(...here);
  assert.equal(page.choices.length,1);
  const {review:v}=await c.run(...open(page.choices[0].code));
  assert.deepEqual([v.state,v.question_id,v.review_answer_id,v.from,v.text],['answer_received',q,r,b.name,answer]);
  assert.equal((await c.run('current')).name,undefined);
  assert.deepEqual(await Promise.all([a.running(),b.running()]),[false,false]);
  console.log('PASS upgraded asker · previous client’s completed review · no new question or identity');
}

try{
  if(!process.env.PEERFINCH_BINARY){
    const gopath=process.env.GOPATH?.split(delimiter)[0]||join(homedir(),'go');
    const env={...process.env,...isolated(directory('build')),GOENV:'off',GOWORK:'off',
      GOMODCACHE:process.env.GOMODCACHE||join(gopath,'pkg','mod'),GOTOOLCHAIN:'local',GOPROXY:'off',GONOPROXY:'none'};
    execFileSync('go',['build','-buildvcs=false','-mod=readonly','-o',bin,'.'],{cwd:'client',env,stdio:'inherit'});
  }
  guard.listen(0,'127.0.0.1');
  await once(guard,'listening');
  await exercise(chat(),chat());
  if(old)await upgrade();
  assert.equal(calls,0,'Unexpected access to a network service');
  console.log('PASS zero requests to service and proxy sentinels');
}finally{
  guard.close();
  rmSync(root,{recursive:true,force:true,maxRetries:5,retryDelay:200});
}
