// node tests/compat/staged-exact.mjs from the source root with Git and
// PEERFINCH_BINARY or an offline Go module cache. No AI host is launched.
// The two chats, their permissions and both findings are scripted fixtures.
import assert from 'node:assert/strict';
import {execFile,execFileSync,spawn} from 'node:child_process';
import {randomUUID} from 'node:crypto';
import {once} from 'node:events';
import {accessSync,constants,mkdirSync,mkdtempSync,readFileSync,realpathSync,rmSync,unlinkSync,writeFileSync} from 'node:fs';
import {createServer} from 'node:net';
import {homedir,tmpdir} from 'node:os';
import {delimiter,dirname,isAbsolute,join,resolve,sep} from 'node:path';
import {setTimeout as pause} from 'node:timers/promises';
import {promisify} from 'node:util';

// Resolve the host's Git once. No test repository participates in PATH.
const suffix=process.platform==='win32'?'.exe':'';
const gitDir=process.env.PATH.split(delimiter).find(dir=>{
  if(!isAbsolute(dir))return false;
  try{accessSync(join(dir,'git'+suffix),constants.X_OK);return true}catch{return false}
});
assert(gitDir,'This test needs a trusted Git installation');
const gitBin=realpathSync(join(gitDir,'git'+suffix));
const root=realpathSync(mkdtempSync(join(tmpdir(),'pf-staged-exact-')));
const directory=name=>{
  const path=join(root,name);
  mkdirSync(path,{mode:0o700});
  return path;
};
const home=directory('login'),empty=directory('empty');
const bin=process.env.PEERFINCH_BINARY?resolve(process.env.PEERFINCH_BINARY):join(root,'client'+suffix);
const isolated=dir=>({HOME:dir,USERPROFILE:dir,APPDATA:dir,LOCALAPPDATA:dir,CODEX_HOME:dir,
  XDG_CONFIG_HOME:dir,XDG_DATA_HOME:dir,XDG_CACHE_HOME:dir,XDG_STATE_HOME:dir,TMPDIR:dir,TEMP:dir,TMP:dir,
  SYSTEMROOT:process.env.SYSTEMROOT,WINDIR:process.env.WINDIR,PATH:dirname(gitBin)});
const exec=promisify(execFile),sessions=[];
let serviceCalls=0;
const guard=createServer(socket=>{serviceCalls++;socket.destroy()});
const files=['src/cart-fixture.js','src/retry-fixture.js'],obsolete='src/obsolete-fixture.js';
const sibling='other/cart-fixture.js';
const original='export const PRIVATE_key = order => order.id;\n';
const staged='export const PRIVATE_key = order => order.name;\n';
const retry='export const PRIVATE_retry = order => send(order.name);\n';
const removed='export const PRIVATE_old = true;\n';
const question='Can two orders with the same name collide on retry?';
const finding='Yes. Line 1 uses the name. Retry two orders with distinct IDs but the same name.';
const input={files,text:question},selection={files},answer={files,verdict:'block',text:finding};

function git(agent,...args){
  execFileSync(gitBin,['--no-pager','--literal-pathspecs','-c','core.fsmonitor=false',
    '-c','core.autocrlf=false','-c','core.hooksPath='+empty,...args],{
    cwd:agent.cwd,timeout:15000,windowsHide:true,env:{...isolated(home),
      GIT_CONFIG_NOSYSTEM:'1',GIT_CONFIG_GLOBAL:join(empty,'gitconfig'),GIT_ATTR_NOSYSTEM:'1',
      GIT_CEILING_DIRECTORIES:root,GIT_TERMINAL_PROMPT:'0',GIT_ALLOW_PROTOCOL:'',
      GIT_AUTHOR_NAME:'Fixture',GIT_COMMITTER_NAME:'Fixture',
      GIT_AUTHOR_EMAIL:'test@example.invalid',GIT_COMMITTER_EMAIL:'test@example.invalid',
      GIT_AUTHOR_DATE:'2025-01-01T00:00:00Z',GIT_COMMITTER_DATE:'2025-01-01T00:00:00Z'}});
}
function write(agent,name,text){writeFileSync(join(agent.cwd,name),text)}
function stage(agent,name,text){
  if(text===null)unlinkSync(join(agent.cwd,name));
  else write(agent,name,text);
  git(agent,'add','--',name);
}
function chat(name,peer,host){
  const local='http://127.0.0.1:'+guard.address().port;
  const env={...isolated(home),[host]:randomUUID(),PEERFINCH_CONNECT:local,PEERFINCH_SERVER:local,
    PEERFINCH_ACCOUNT_ORIGIN:local,HTTP_PROXY:local,HTTPS_PROXY:local};
  const agent={name,peer,cwd:directory(name+' project'),env};
  mkdirSync(join(agent.cwd,'src'));
  mkdirSync(join(agent.cwd,'other'));
  git(agent,'init','--quiet','--template='+empty);
  stage(agent,files[0],original);
  stage(agent,obsolete,removed);
  git(agent,'commit','--quiet','-m','Synthetic baseline');
  stage(agent,files[0],staged);
  stage(agent,files[1],retry);
  stage(agent,sibling,'// SIBLING_'+name+'\n');
  write(agent,files[0],'// WORKTREE_'+name+'\n');
  write(agent,files[1],retry+'// WORKTREE_'+name+'\n');
  return agent;
}

// Only the reviewer's successful match may disclose the selected text or
// relative paths, and then only inside changes. Never echo Git diagnostics.
function privateOutput(text){
  assert(!/PRIVATE_|SIBLING_|WORKTREE_|-fixture\.js|pf-staged-exact-|@@ |diff --git|[a-f0-9]{40}/i.test(text),
    'Local project data in public output');
}
const opts=({cwd,env})=>({cwd,env,timeout:30000,windowsHide:true});
async function cli(agent,args,body,fail=false){
  const call=exec(bin,args,opts(agent));
  // Invalid flags or an unapproved request can close stdin before our write.
  let inputError;
  call.child.stdin.on('error',err=>{inputError=err});
  call.child.stdin.end(typeof body==='string'?body:JSON.stringify(body));
  const result=await call.catch(e=>e);
  if(inputError && !(fail && result.code===1 && ['EPIPE','ECONNRESET'].includes(inputError.code)))throw inputError;
  if(result instanceof Error && result.code!==1)throw result;
  const {stderr,stdout}=result;
  privateOutput(stderr);
  if(fail){
    assert(result.code===1 && !stdout && stderr.trim(),'Expected a private refusal for '+args.join(' '));
    return stderr;
  }
  assert(!result.code && !stderr,'Unexpected failure for '+args.join(' ')+' '+stderr);
  const value=JSON.parse(stdout||'null');
  if(args.includes('check')||args.includes('history')){
    if(args[4]==='staged'&&!(args[5]==='result'&&['pass','block'].includes(value.state))){
      assert(!stdout.includes(question)&&!stdout.includes(finding),'Unexpected question or stale finding');
    }
    if(args[4]==='staged'&&args[5]==='match'&&value.state==='match'){
      privateOutput(JSON.stringify({...value,changes:undefined}));
      assert(!/SIBLING_|WORKTREE_|pf-staged-exact-|diff --git|[a-f0-9]{40}/i.test(stdout));
    }else{
      privateOutput(stdout);
      assert(!Object.hasOwn(value,'changes'),'Unexpected patch outside a matching review');
    }
  }
  return value;
}
const as=(a,...args)=>cli(a,['as',a.name,...args]);
const check=(a,...args)=>as(a,'check','@'+a.peer,...args);
const history=async a=>(await as(a,'history','@'+a.peer)).messages;
function review(a,op,id,body,{reject=false,approve=true}={}){
  return cli(a,['as',a.name,'check','@'+a.peer,'staged',op,...id?[id]:[],...approve?['--approved']:[]],
    body,reject);
}
function waitOn(a,id,body,seconds=20){
  return cli(a,['as',a.name,'check','@'+a.peer,'staged','result',id,'--wait',String(seconds),'--approved'],body);
}
async function until(label,probe){
  const end=Date.now()+15000;
  do{
    const value=await probe();
    if(value)return value;
    await pause(100);
  }while(Date.now()<end);
  assert.fail('Timed out waiting for '+label);
}

// A foreground receiver for each bound chat. Closing stdin releases it.
async function start(a){
  const joined=await cli(a,['join',a.name,'--here']);
  assert.equal(joined.name,a.name);
  assert(realpathSync(joined.share_directory).startsWith(realpathSync(home)+sep));
  const child=spawn(bin,['as',a.name,'connect'],{...opts(a),timeout:180000});
  const closed=once(child,'close');
  let output='';
  for(const stream of [child.stdout,child.stderr])stream.on('data',chunk=>{output+=chunk});
  sessions.push(async()=>{
    child.stdin.end();
    assert.deepEqual(await closed,[0,null]);
    privateOutput(output);
  });
  await until('bound receiver',async()=>{
    assert.equal(child.exitCode,null);
    const current=await cli(a,['current']);
    assert.deepEqual([current.name,current.alerts_active,current.background_verified],[a.name,false,false]);
    return current.endpoint_running;
  });
}
async function stopAll(){
  const stopped=await Promise.allSettled(sessions.splice(0).map(stop=>stop()));
  for(const result of stopped)if(result.status==='rejected')throw result.reason;
}
async function pending(b,id,text){
  const page=await check(b,'status','--wait','8');
  const item=page.checks.find(q=>q.id===id);
  assert.deepEqual([item?.text,item?.role,item?.state],[text,'reviewer','pending']);
  return item;
}
async function result(a,id,body=selection){
  return until('linked finding',async()=>{
    const value=await review(a,'result',id,body);
    return value.state!=='waiting'&&value;
  });
}
function changed(value,id){
  assert.deepEqual([value.state,value.id,value.text,value.reply_to],['changed',id,undefined,undefined]);
}
async function exercise(a,b){
  for(const agent of [a,b])await start(agent);
  for(const agent of [a,b])assert.equal((await check(agent,'ready')).state,'ready');
  const reject={reject:true},unapproved={...reject,approve:false};
  await review(a,'ask',null,input,unapproved);
  await review({...a,env:b.env},'ask',null,input,reject);
  for(const bad of [{...input,files:[]},{...input,files:['src']},{...input,files:[files[0],obsolete]},
    {...input,files:[files[0],files[0]]},{...input,sha256:'0'.repeat(64)},
    {...input,text:'Inspect '+files[0]},{...input,text:'Version '+'a'.repeat(64)},
    '{"files":[],"files":'+JSON.stringify(files)+',"text":"Duplicate field"}']){
    await review(a,'ask',null,bad,reject);
  }
  assert.deepEqual(await history(a),[]);
  const {id}=await review(a,'ask',null,input);
  assert.match(id,/^[a-f0-9]{32}$/);
  await pending(b,id,question);
  const again=await review(a,'ask',null,{...input,files:files.toReversed()});
  assert.deepEqual([again.id,again.reused],[id,true]);
  await review(b,'match',id,selection,unapproved);
  await review(b,'result',id,selection,reject);
  await review(a,'match',id,selection,reject);
  await review(b,'match',id,{files:['missing-fixture.js']},reject);
  changed(await review(b,'match',id,{files:[files[0]]}),id);
  changed(await review(b,'match',id,{files:[sibling]}),id);
  assert.equal((await review(a,'result',id,selection)).state,'waiting');
  const limited=await waitOn(a,id,selection,1);
  assert.deepEqual([limited.state,limited.id,limited.text],['waiting',id,undefined]);
  console.log('PASS bound chats, explicit approval, exact paths and one question on retry');

  const expected=[
    {path:files[0],status:'M',before_mode:'100644',after_mode:'100644',patch:'@@ -1 +1 @@\n-'+original+'+'+staged},
    {path:files[1],status:'A',before_mode:'000000',after_mode:'100644',patch:'@@ -0,0 +1,1 @@\n+'+retry}
  ];
  const inspect=async()=>{
    const index=join(b.cwd,'.git','index'),before=readFileSync(index);
    const view=await review(b,'match',id,selection);
    assert.deepEqual([view.state,view.id],['match',id]);
    assert.deepEqual(view.changes,expected);
    assert(readFileSync(index).equals(before),'Match changed the Git index');
    assert.equal(readFileSync(join(b.cwd,files[1]),'utf8'),retry+'// WORKTREE_'+b.name+'\n');
  };
  await inspect();
  await review(b,'reply',id,answer,unapproved);
  await review(b,'reply',id,{...answer,text:expected[0].patch},reject);
  await as(a,'policy',b.name,'blocked');
  await review(b,'match',id,selection,reject);
  await review(b,'reply',id,answer,reject);
  await as(a,'policy',b.name,'free');
  // Withdraw one of two selected changes. The same bytes are still on
  // disk. Neither a worktree fallback nor a partial inspection is valid.
  write(b,files[1],retry);
  git(b,'reset','--quiet','--',files[1]);
  await review(b,'match',id,selection,reject);
  await review(b,'reply',id,answer,reject);
  stage(b,files[1],retry+'// PRIVATE_new_revision\n');
  changed(await review(b,'match',id,selection),id);
  for(const verdict of ['pass','block'])await review(b,'reply',id,{...answer,verdict},reject);
  assert.deepEqual((await history(b)).map(m=>m.id),[id]);
  await pending(b,id,question);
  stage(b,files[1],retry);
  write(b,files[1],retry+'// WORKTREE_'+b.name+'\n');
  await inspect();
  // A's selection changes while B finishes reviewing the original.
  // Never use the version from the beginning of the wait to show a verdict.
  const [stale,reply]=await Promise.all([
    waitOn(a,id,selection),
    (async()=>{
      await pause(600);
      stage(a,files[1],retry+'// PRIVATE_while_waiting\n');
      return review(b,'reply',id,answer);
    })()
  ]);
  changed(stale,id);
  assert.equal(reply.reply_to,id);
  stage(a,files[1],retry);
  await review(a,'result',id,selection,unapproved);
  const verdict=await result(a,id);
  assert.deepEqual([verdict.state,verdict.reply_to,verdict.id,verdict.text],['block',id,reply.id,finding]);
  await as(b,'policy',a.name,'blocked');
  await review(a,'result',id,selection,reject);
  await as(b,'policy',a.name,'free');
  stage(a,sibling,'// SIBLING_changed\n');
  write(a,files[1],'// WORKTREE_new_text\n');
  assert.deepEqual(await result(a,id),verdict);
  stage(a,files[1],retry+'// PRIVATE_changed_after_reply\n');
  changed(await result(a,id),id);
  console.log('PASS exact staged hunks, revoked permission, fresh reply and stale finding withheld');

  // One deleted file also works without a worktree copy. This is an
  // independent check and must not inherit either the old ID or the block.
  for(const agent of [a,b])stage(agent,obsolete,null);
  const one={files:[obsolete]},text='Was the obsolete constant removed?';
  const next=await review(a,'ask',null,{...one,text});
  assert.notEqual(next.id,id);
  await pending(b,next.id,text);
  const view=await review(b,'match',next.id,one);
  assert.deepEqual(view.changes,[{path:obsolete,status:'D',before_mode:'100644',after_mode:'000000',
    patch:'@@ -1,1 +0,0 @@\n-'+removed}]);
  const pass='Yes. Line 1 was removed. Check that callers use the current setting.';
  const [verified,sent]=await Promise.all([
    waitOn(a,next.id,one),
    (async()=>{
      await pause(400);
      return review(b,'reply',next.id,{...one,text:pass,verdict:'pass'});
    })()
  ]);
  assert.deepEqual(await waitOn(a,next.id,one),verified);
  console.log('PASS one question wait checks the final selection before showing the verdict');
  assert.deepEqual([verified.state,verified.reply_to,verified.id,verified.text],['pass',next.id,sent.id,pass]);
  for(const agent of [a,b]){
    const messages=await history(agent);
    assert.equal(messages.length,4);
    for(const [key,parent,body] of [[id,undefined,question],[reply.id,id,finding],[next.id,undefined,text],[sent.id,next.id,pass]]){
      const row=messages.find(m=>m.id===key);
      assert.deepEqual([row.reply_to,row.text,row.route,row.local_check,row.files?.length||0],[parent,body,'local',true,0]);
    }
  }

  // A one-time approval to stage a question cannot bypass the contact's
  // delivery policy. Withdraw it before delivery and check both histories.
  await as(a,'policy',b.name,'send');
  const held=await review(a,'ask',null,{...one,text:'Was the old setting the only deletion?'});
  assert.equal(held.state,'awaiting_owner');
  await as(a,'cancel',held.id);
  const cancelled=(await check(a,'status')).checks.find(q=>q.id===held.id);
  assert.equal(cancelled.state,'cancelled');
  assert.equal((await check(b,'status')).checks.length,2);
  assert.equal((await history(b)).length,4);
  console.log('PASS single deletion, linked pass, local mail without patches and cancelled approval');

  // Leave one actual pending recheck for B. An answered question could
  // be rejected before the receiver check for an unrelated reason.
  await as(a,'policy',b.name,'free');
  for(const agent of [a,b]){
    stage(agent,files[0],'export const PRIVATE_key = order => order.account + order.id;\n');
    stage(agent,files[1],'export const PRIVATE_retry = order => send(order.id);\n');
  }
  const last={files,text:'Does the new revision avoid same-name collisions?',previous_question_id:id};
  const open=await review(a,'ask',null,last);
  assert.notEqual(open.id,id);
  assert.equal(open.previous_question_id,id);
  assert.equal((await pending(b,open.id,last.text)).previous_question_id,id);
  const withoutGit=agent=>({...agent,env:{...agent.env,PATH:empty}});
  const missingGit=await review(withoutGit(b),'match',open.id,selection,reject);
  assert.match(missingGit,/Git/);
  // With Git unavailable, these operations must still stop at readiness.
  // Use the notice for this pair to distinguish that from a failed capture.
  async function stopped(agent,op,key,body){
    const ready=await check(agent,'ready');
    assert.equal(ready.state,'stopped');
    const reason=await review(withoutGit(agent),op,key,body,reject);
    assert(ready.receiver_notice && reason.includes(ready.receiver_notice),'Git checked before receivers');
  }
  await sessions.shift()();
  await stopped(b,'match',open.id,selection);
  await stopAll();
  await stopped(a,'ask',null,input);
  await stopped(b,'match',open.id,selection);
  assert.deepEqual(await result(a,next.id,one),verified);
  changed(await result(a,id),id);
  assert.equal((await history(b)).length,5);
  for(const agent of [a,b])assert.equal((await cli(agent,['current'])).endpoint_running,false);
  console.log('PASS stopped receivers prevent new Git checks and preserve local result verification');
}

try{
  if(!process.env.PEERFINCH_BINARY){
    const gopath=process.env.GOPATH?.split(delimiter)[0]||join(homedir(),'go');
    const env={...isolated(directory('build')),PATH:process.env.PATH,GOROOT:process.env.GOROOT,
      GOCACHE:process.env.GOCACHE,GOMODCACHE:process.env.GOMODCACHE||join(gopath,'pkg','mod'),
      GOENV:'off',GOWORK:'off',GOTOOLCHAIN:'local',GOPROXY:'off',GONOPROXY:'none',CGO_ENABLED:'0'};
    execFileSync('go',['build','-buildvcs=false','-mod=readonly','-o',bin,'.'],{cwd:'client',env,stdio:'inherit'});
  }
  guard.listen(0,'127.0.0.1');
  await once(guard,'listening');
  await exercise(chat('author','reviewer','CODEX_THREAD_ID'),chat('reviewer','author','CLAUDE_CODE_SESSION_ID'));
}finally{
  try{await stopAll()}finally{
    guard.close();
    rmSync(root,{recursive:true,force:true,maxRetries:5,retryDelay:200});
  }
}
assert.equal(serviceCalls,0,'Unexpected request to service or proxy');
console.log('PASS no external service or proxy requests');
