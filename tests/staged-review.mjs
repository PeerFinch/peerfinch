// From a trusted source checkout run node tests/staged-review.mjs with Git
// and a cached Go build, or set PEERFINCH_BINARY to an existing client.
// The two hosts and the reviewer's explicit conclusion are scripted.
import assert from 'node:assert/strict';
import {execFileSync,spawnSync} from 'node:child_process';
import {createHash,randomUUID} from 'node:crypto';
import {mkdirSync,mkdtempSync,readdirSync,rmSync,writeFileSync} from 'node:fs';
import {homedir,tmpdir} from 'node:os';
import {join,resolve} from 'node:path';
import {setTimeout as pause} from 'node:timers/promises';

// Stage text rendered from these trusted functions. Never import, evaluate
// or execute anything from the index, worktree or another agent.
const byName=(_workspace,file)=>file;
const byPair=(workspace,file)=>JSON.stringify([workspace,file]);
function makeAutosave(keyFor){
  return (store,clock=globalThis)=>{
    const pending=new Map();
    return (workspace,file,text)=>{
      const key=keyFor(workspace,file);
      clock.clearTimeout(pending.get(key));
      pending.set(key,clock.setTimeout(()=>{
        pending.delete(key);
        store(workspace,file,text);
      },60));
    };
  };
}
function makeTabs(autosave){
  return (store,clock)=>{
    const save=autosave(store,clock);
    return (workspace,file)=>({edit:text=>save(workspace,file,text)});
  };
}
const source=key=>`${makeAutosave}\nexport const autosave = makeAutosave(${key});\n`;
const tabs=`import { autosave } from './autosave.mjs';\n${makeTabs}\nexport const open = makeTabs(autosave);\n`;
function simulate(key){
  const writes=[],timers=new Set();
  const clock={
    setTimeout(fn,ms){assert.equal(ms,60);timers.add(fn);return fn},
    clearTimeout(fn){timers.delete(fn)}
  };
  const open=makeTabs(makeAutosave(key))((...row)=>writes.push(row),clock);
  const a=open('A','draft.md'),b=open('B','draft.md');
  a.edit('A1');
  a.edit('A2');
  b.edit('B1');
  assert.deepEqual(writes,[]);
  for(const save of timers)save();
  return writes;
}

const root=mkdtempSync(join(tmpdir(),'pf-staged-'));
const home=join(root,'login'),empty=join(root,'empty');
const bin=process.env.PEERFINCH_BINARY?resolve(process.env.PEERFINCH_BINARY):
  join(root,process.platform==='win32'?'pf.exe':'pf');
const isolated={HOME:home,USERPROFILE:home,APPDATA:home,LOCALAPPDATA:home,XDG_CONFIG_HOME:home,
  TMPDIR:home,TEMP:home,TMP:home,SYSTEMROOT:process.env.SYSTEMROOT,WINDIR:process.env.WINDIR};
const gitEnv={...isolated,PATH:process.env.PATH,GIT_CONFIG_NOSYSTEM:'1',GIT_ATTR_NOSYSTEM:'1',
  GIT_CONFIG_GLOBAL:join(empty,'gitconfig'),GIT_CEILING_DIRECTORIES:root,GIT_TERMINAL_PROMPT:'0'};
const loopback='http://127.0.0.1:1';
const local={...isolated,PATH:home,PEERFINCH_CONNECT:loopback,PEERFINCH_SERVER:loopback,
  PEERFINCH_ACCOUNT_ORIGIN:loopback};
const author={name:'author',peer:'reviewer',repo:join(root,'a'),env:{...local,CODEX_THREAD_ID:randomUUID()}};
const reviewer={name:'reviewer',peer:'author',repo:join(root,'b'),env:{...local,CLAUDE_CODE_SESSION_ID:randomUUID()}};
const active=[],privateValues=new Set([JSON.stringify(root).slice(1,-1),
  'autosave.mjs','tabs.mjs','makeAutosave','makeTabs','OUT_OF_SCOPE']);
const selected=['autosave.mjs','tabs.mjs'];
function git(host,...args){
  return execFileSync('git',['--no-pager','--literal-pathspecs','-c','core.fsmonitor=false',...args],
    {cwd:host.repo,env:gitEnv,timeout:10000});
}
function write(host,file,text){writeFileSync(join(host.repo,file),text)}
function setup(host){
  mkdirSync(join(host.repo,'copy'),{recursive:true});
  git(host,'init','--quiet','--template='+empty);
  git(host,'config','core.hooksPath',empty);
  git(host,'config','core.autocrlf','false');
  write(host,selected[0],source(byName));
  write(host,selected[1],tabs);
  git(host,'add','--',...selected);
  const joined=cli(host,['join',host.name,'--here','--online']);
  active.push(host);
  assert.equal(joined.name,host.name);
  assert.equal(joined.endpoint_running,true);
}
// Only this host reads an approved patch. Hash stdout as bytes, without
// trimming or decoding it. Never derive path arguments from incoming mail.
function version(host){
  // Git can consult matching worktree files as an optimization, even for
  // --cached. Give it a private, empty working directory AND working tree.
  const cwd=mkdtempSync(join(root,'snapshot-'));
  const capture=spawnSync('git',['--git-dir='+join(host.repo,'.git'),'--work-tree='+cwd,
    '--no-pager','--literal-pathspecs','-c','core.fsmonitor=false','diff','--cached',
    '--no-ext-diff','--no-textconv','--no-color','--no-renames','--full-index','--',...selected],
    {cwd,env:gitEnv,timeout:10000,maxBuffer:128*1024});
  assert.ifError(capture.error);
  assert.equal(capture.status,0);
  assert.equal(capture.stderr.length,0);
  assert.deepEqual(readdirSync(cwd),[]);
  const patch=capture.stdout;
  assert(patch.length>0 && patch.length<=128*1024);
  for(const file of selected)assert(patch.includes(`diff --git a/${file} b/${file}\nnew file mode 100644\n`));
  assert(!patch.includes('OUT_OF_SCOPE'));
  const sha256=createHash('sha256').update(patch).digest('hex');
  privateValues.add(sha256);
  return sha256;
}
function cli(host,args,body,expected=0){
  const p=spawnSync(bin,args,{env:host.env,cwd:home,timeout:15000,encoding:'utf8',
    input:body?JSON.stringify(body):''});
  if(p.error)throw p.error;
  assert.equal(p.status,expected,'Unexpected PeerFinch exit for '+args[0]);
  if(expected===1)return assert.equal(p.stdout.trim(),'');
  if(args.includes('check')||args.includes('history')){
    for(const value of privateValues)assert(!p.stdout.includes(value),'Private fixture data in CLI output');
  }
  return JSON.parse(p.stdout);
}
function check(host,args,body,expected){
  return cli(host,['as',host.name,'check','@'+host.peer,...args],body,expected);
}
function history(host){return cli(host,['as',host.name,'history',host.peer]).messages}

try{
  mkdirSync(home);
  mkdirSync(empty);
  if(!process.env.PEERFINCH_BINARY){
    const env={...isolated,PATH:process.env.PATH,GOROOT:process.env.GOROOT,GOCACHE:process.env.GOCACHE,
      GOPATH:process.env.GOPATH||join(homedir(),'go'),GOMODCACHE:process.env.GOMODCACHE,
      GOENV:'off',GOWORK:'off',GOPROXY:'off',GOTOOLCHAIN:'local',CGO_ENABLED:'0'};
    execFileSync('go',['build','-mod=readonly','-buildvcs=false','-o',bin,'.'],{cwd:'client',env,stdio:'inherit'});
  }
  setup(author);
  setup(reviewer);
  const question='Will both workspaces save their latest edit when two documents have the same name?';
  const original=version(author);
  const {id}=check(author,['ask'],{text:question,sha256:original});
  check({...reviewer,env:author.env},['status'],undefined,1); // wrong chat
  const pending=check(reviewer,['status','--wait','8']).checks;
  assert.deepEqual(pending.map(q=>[q.id,q.text,q.role,q.state]),[[id,question,'reviewer','pending']]);
  const result=()=>check(author,['result',id],{sha256:version(author)});

  // Separate reviewer read permission is assumed here. A different index
  // cannot produce a verified verdict. Neither status nor match sends mail.
  write(reviewer,'tabs.mjs',tabs+'// reviewer revision\n');
  git(reviewer,'add','--','tabs.mjs');
  const other=version(reviewer);
  assert.notEqual(other,original);
  assert.equal(check(reviewer,['match',id],{sha256:other}).state,'changed');
  check(reviewer,['result',id],{sha256:other},1); // wrong role
  for(const verdict of ['pass','block'])
    check(reviewer,['reply',id],{verdict,text:'Wrong version',sha256:other},1);
  assert.equal(result().state,'waiting');
  assert.deepEqual(history(reviewer).map(m=>m.id),[id]);

  write(reviewer,'tabs.mjs',tabs);
  git(reviewer,'add','--','tabs.mjs');
  write(reviewer,'copy/autosave.mjs','// OUT_OF_SCOPE reviewer\n');
  git(reviewer,'add','--','copy/autosave.mjs');
  write(reviewer,'tabs.mjs','// OUT_OF_SCOPE unstaged\n');
  assert.equal(version(reviewer),original);
  assert.equal(check(reviewer,['match',id],{sha256:version(reviewer)}).state,'match');
  assert.equal(result().state,'waiting');
  assert.deepEqual(history(reviewer).map(m=>m.id),[id]);
  assert.deepEqual(simulate(byName),[['B','draft.md','B1']]);

  // Explicit, preapproved synthetic finding. No automated code review.
  const finding='The filename alone keys the timer. B cancels A. Key by workspace and filename, then test A1, A2, B1 in one interval.';
  const reply=check(reviewer,['reply',id],{verdict:'block',text:finding,sha256:version(reviewer)});
  assert.equal(reply.reply_to,id);
  let answer=result();
  for(let i=0;answer.state==='waiting'&&i<60;i++){await pause(150);answer=result()}
  assert.deepEqual([answer.state,answer.id,answer.reply_to,answer.text],['block',reply.id,id,finding]);

  write(author,'copy/autosave.mjs','// OUT_OF_SCOPE author\n');
  git(author,'add','--','copy/autosave.mjs');
  assert.deepEqual(result(),answer);
  write(author,'autosave.mjs',source(byPair));
  assert.deepEqual(result(),answer);
  git(author,'add','--','autosave.mjs');
  assert.notEqual(version(author),original);
  const stale=result();
  assert.deepEqual([stale.state,stale.id,stale.text],['changed',id,undefined]);
  assert.deepEqual(simulate(byPair),[['A','draft.md','A2'],['B','draft.md','B1']]);
  for(const host of [author,reviewer]){
    const messages=history(host);
    assert.equal(messages.length,2);
    assert.equal(messages.find(m=>m.id===id)?.text,question);
    assert.equal(messages.find(m=>m.id===reply.id&&m.reply_to===id)?.text,finding);
    assert(messages.every(m=>m.route==='local'&&!m.files?.length));
  }
}finally{
  const errors=[];
  for(const host of active)try{cli(host,['as',host.name,'stop'])}catch(error){errors.push(error)}
  rmSync(root,{recursive:true,force:true,maxRetries:4,retryDelay:250});
  if(errors.length)throw new AggregateError(errors,'Failed to stop test agents');
}
console.log('✓ Staged review · two paths, B1 before and A2 + B1 after, old finding withheld');
