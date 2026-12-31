// node tests/compat/patch-compare.mjs with Git and PEERFINCH_BINARY or an offline Go cache.
// The two scripted chats share a fresh login and a disposable local checkout.
import assert from 'node:assert/strict';
import {execFileSync,spawnSync} from 'node:child_process';
import {randomUUID} from 'node:crypto';
import {accessSync,constants,linkSync,lstatSync,mkdirSync,mkdtempSync,readdirSync,readFileSync,realpathSync,
  rmdirSync,rmSync,unlinkSync,writeFileSync} from 'node:fs';
import {homedir,tmpdir} from 'node:os';
import {delimiter,dirname,isAbsolute,join,resolve} from 'node:path';
import {fileURLToPath} from 'node:url';
import {isDeepStrictEqual} from 'node:util';

const suffix=process.platform==='win32'?'.exe':'';
const gitDir=process.env.PATH.split(delimiter).find(dir=>{
  if(!isAbsolute(dir))return false;
  try{accessSync(join(dir,'git'+suffix),constants.X_OK);return true}catch{return false}
});
assert(gitDir,'This test needs a trusted Git installation');
const gitBin=realpathSync(join(gitDir,'git'+suffix));
const root=realpathSync(mkdtempSync(join(tmpdir(),'pf-patch-compare-')));
function directory(name){
  const dir=join(root,name);
  mkdirSync(dir,{mode:0o700});
  return dir;
}
const home=directory('login'),cwd=directory('sample project'),empty=directory('empty'),temp=directory('temp');
const bin=process.env.PEERFINCH_BINARY?resolve(process.env.PEERFINCH_BINARY):join(root,'client'+suffix);
const isolated=dir=>({HOME:dir,USERPROFILE:dir,APPDATA:dir,LOCALAPPDATA:dir,CODEX_HOME:dir,
  XDG_CONFIG_HOME:dir,XDG_DATA_HOME:dir,XDG_CACHE_HOME:dir,XDG_STATE_HOME:dir,TMPDIR:temp,TEMP:temp,TMP:temp,
  SYSTEMROOT:process.env.SYSTEMROOT,WINDIR:process.env.WINDIR,PATH:dirname(gitBin)});
function build(){
  const goPath=process.env.GOPATH?.split(delimiter)[0]||join(homedir(),'go');
  execFileSync('go',['build','-buildvcs=false','-mod=readonly','-o',bin,'.'],{
    cwd:fileURLToPath(new URL('../../client/',import.meta.url)),stdio:'inherit',windowsHide:true,
    env:{...isolated(directory('build')),PATH:process.env.PATH,GOROOT:process.env.GOROOT,
      GOCACHE:process.env.GOCACHE,GOMODCACHE:process.env.GOMODCACHE||join(goPath,'pkg','mod'),
      GOENV:'off',GOWORK:'off',GOTOOLCHAIN:'local',GOPROXY:'off',GONOPROXY:'none',GOSUMDB:'off',
      GOTELEMETRY:'off',CGO_ENABLED:'0'}});
}
const gitEnv={...isolated(directory('git')),GIT_CONFIG_NOSYSTEM:'1',GIT_CONFIG_GLOBAL:join(empty,'gitconfig'),
  GIT_ATTR_NOSYSTEM:'1',GIT_CEILING_DIRECTORIES:root,GIT_TERMINAL_PROMPT:'0',GIT_ALLOW_PROTOCOL:'',
  GIT_NO_LAZY_FETCH:'1',GIT_AUTHOR_NAME:'Fixture',GIT_COMMITTER_NAME:'Fixture',
  GIT_AUTHOR_EMAIL:'test@example.invalid',GIT_COMMITTER_EMAIL:'test@example.invalid'};
function git(...args){
  return execFileSync(gitBin,['--no-pager','--literal-pathspecs','-c','core.fsmonitor=',
    '-c','core.autocrlf=false','-c','core.hooksPath='+empty,...args],
  {cwd,env:gitEnv,timeout:15000,windowsHide:true,encoding:'utf8'});
}
const chat=host=>({...isolated(home),[host]:randomUUID(),PEERFINCH_CONNECT:'disabled',
  PEERFINCH_SERVER:'disabled',PEERFINCH_ACCOUNT_ORIGIN:'disabled'});
const author=chat('CODEX_THREAD_ID'),reviewer=chat('CLAUDE_CODE_SESSION_ID');
const rule='src/限额 [1].js',added='src/new.txt',removed='src/old.txt',other='src/限额 1.js';
const files=[rule,removed,added],bug='export const limit = 9;\n',fix='export const limit = 5;\n';
const example='每单五件\r\n',question='Is the order limit five items?';
const block={verdict:'block',text:'A customer could still buy nine items.'};
const pass={verdict:'pass',text:'The limit is now five items.'};
const write=(name,text)=>writeFileSync(join(cwd,name),text);
const remove=name=>unlinkSync(join(cwd,name));
const same=(actual,expected,label)=>assert(isDeepStrictEqual(actual,expected),label);

// Include Git's index and objects, local files and the login's review store.
function snapshot(dir){
  return readdirSync(dir).sort().map(name=>{
    const path=join(dir,name),stat=lstatSync(path,{bigint:true});
    assert(stat.isDirectory()||stat.isFile(),'Unexpected link or special file');
    return [name,stat.ino,stat.mode,stat.mtimeNs,stat.isDirectory()?snapshot(path):readFileSync(path)];
  });
}
const refused={fail:true};
function patch(env,op,input,{fail=false,approve=true,nearby=false}={}){
  const before=op==='compare'&&[snapshot(cwd),snapshot(home)];
  const args=['patch',op,...nearby?['--nearby']:[],...approve?['--approved']:[]];
  const r=spawnSync(bin,args,{cwd,env,windowsHide:true,timeout:35000,encoding:'utf8',input:JSON.stringify(input)});
  if(before)same([snapshot(cwd),snapshot(home)],before,'Comparison wrote to the checkout or login');
  assert(!r.error||r.status===1&&['EPIPE','ECONNRESET'].includes(r.error.code),'Could not run patch '+op);
  assert(!/pf-patch-compare-|UNSELECTED|[a-f0-9]{8}(-[a-f0-9]{4}){3}-[a-f0-9]{12}/i.test(r.stdout+r.stderr));
  const restricted=op==='compare'?r.stdout+r.stderr:r.stderr;
  assert(!/PF[APR]-|[a-f0-9]{32}|每单|const limit|@@ |diff --git/i.test(restricted)&&
    ![question,block.text,pass.text].some(t=>restricted.includes(t)),'Private review data exposed');
  assert(!/src[\\/]|限额|new\.txt|old\.txt/i.test(r.stderr),'Private path in diagnostic');
  if(fail){
    assert(r.status===1&&!r.stdout&&r.stderr.trim(),'Expected private refusal for patch '+op);
    return;
  }
  assert(r.status===0&&!r.stderr,'Unexpected failure for patch '+op);
  try{return JSON.parse(r.stdout)}catch{assert.fail('Invalid JSON from patch '+op)}
}
function review(staged,finding){
  const {state,review_code,result_code}=patch(author,'ask',{files,text:question});
  assert(state==='waiting'&&review_code&&result_code);
  const input={files,result_code};
  const read=patch(reviewer,'read',{files,review_code});
  assert(read.state==='match'&&read.changes.find(c=>c.path===rule).patch.includes('+'+staged));
  patch(reviewer,'compare',input,refused);
  same(patch(author,'compare',input),{state:'waiting'},'Unanswered review exposed a comparison');
  same(patch(reviewer,'reply',{files,answer_code:read.answer_code,...finding}),{state:'answered'},'Reply failed');
  same(patch(author,'result',input),{state:'answered',...finding},'Lost the staged finding');
  return input;
}
function compare(input,state,addition,deletion,modification){
  const expected={state,files:[{path:added,state:addition},{path:removed,state:deletion},{path:rule,state:modification}]};
  same(patch(author,'compare',input),expected,'Expected only the sorted file states for '+state);
}

try{
  if(!process.env.PEERFINCH_BINARY)build();
  git('init','--quiet','--template='+empty);
  mkdirSync(join(cwd,'src'));
  write(rule,'export const limit = 1;\n');
  write(removed,'Original example\n');
  git('add','--',rule,removed);
  git('commit','--quiet','-m','Synthetic baseline');
  write(rule,bug);
  remove(removed);
  write(added,example);
  write(other,'UNSELECTED staged\n');
  git('add','--',...files,other);
  write(other,'UNSELECTED local\n');
  assert.equal(git('show',':'+added),example);

  const first=review(bug,block);
  patch(author,'compare',first,{fail:true,approve:false});
  patch(reviewer,'compare',first,refused);
  patch(author,'compare',{...first,text:question},refused);
  patch(author,'compare',{...first,files:[rule,rule]},refused);
  same(patch(author,'compare',{...first,files:[rule]}),{state:'changed'},'A subset disclosed file states');
  compare(first,'same_files','same_bytes','both_absent','same_bytes');
  write(rule,fix);
  same(patch(author,'result',first),{state:'answered',...block},'Unstaged fix changed the staged verdict');
  compare(first,'different_files','same_bytes','both_absent','different_bytes');
  console.log('PASS The staged block still applies. Only the author can identify the unstaged fix.');

  write(rule,bug);
  write(added,example.replace('\r\n','\n'));
  compare(first,'different_files','different_bytes','both_absent','same_bytes');
  remove(added);
  compare(first,'different_files','missing_local','both_absent','same_bytes');
  write(removed,'Original example\n');
  compare(first,'different_files','missing_local','present_local','same_bytes');
  write(added,example);
  compare(first,'different_files','same_bytes','present_local','same_bytes');
  remove(rule);
  mkdirSync(join(cwd,rule));
  patch(author,'compare',first,refused); // No partial list even when only the last path fails.
  rmdirSync(join(cwd,rule));
  if(process.platform!=='win32'){
    linkSync(join(cwd,other),join(cwd,rule));
    patch(author,'compare',first,refused);
    remove(rule);
  }
  write(rule,fix);
  remove(removed);
  console.log('PASS CRLF, missing additions and recreated deletions are distinct. A directory yields no partial list.');

  git('add','--',rule);
  same(patch(author,'compare',first),{state:'changed'},'Restaging exposed a stale comparison');
  const second=review(fix,pass);
  assert(second.result_code!==first.result_code);
  compare(second,'same_files','same_bytes','both_absent','same_bytes');
  for(const input of [first,second]){
    same(patch(author,'forget',{result_code:input.result_code}),{state:'forgotten'},'Forget failed');
    patch(author,'compare',input,refused);
  }
  console.log('PASS Restaging requires a fresh review. Forgotten results cannot be compared.');

  // A new, wider review is a separate choice by each chat, not a retry.
  // A distant symbol must not travel in Git's optional hunk header.
  const lines = Array.from({length:105},(_,i)=>'    item '+(i+1));
  lines[0]='outside_window';
  lines[37]='    allow change only with a valid receipt';
  lines[53]='    reject duplicate';
  write(rule,lines.join('\n')+'\n');
  git('add','--',rule);
  git('commit','-qm','Independent review window');
  lines[53]='    flag duplicate';
  write(rule,lines.join('\n')+'\n');
  git('add','--',rule);
  const chosen=[rule];
  for(const nearby of [false,true]){
    const a=patch(author,'ask',{files:chosen,text:question},{nearby});
    assert.equal(a.nearby,nearby||undefined);
    const b={files:chosen,review_code:a.review_code};
    patch(reviewer,'read',b,{nearby:!nearby,fail:true});
    const accepted=patch(reviewer,'read',b,{nearby});
    assert.equal(accepted.nearby,nearby||undefined);
    const hunk=accepted.changes[0].patch;
    assert.equal(hunk.includes('valid receipt'),nearby);
    assert(!hunk.includes('outside_window') && hunk.includes('flag duplicate'));
    const finding=nearby?{verdict:'block',text:'Line 54 now only flags the duplicate. Retry with a valid receipt.'}:
      {verdict:'unverified',text:'The check for a valid receipt is missing from the excerpt.'};
    same(patch(reviewer,'reply',{files:chosen,answer_code:accepted.answer_code,...finding}),
      {state:'answered'},'Could not store the finding');
    const req={files:chosen,result_code:a.result_code};
    same(patch(author,'result',req),{state:'answered',...finding,...nearby?{nearby:true}:{}},'Unexpected scope or finding');
    same(patch(author,'compare',req),{state:'same_files',files:[{path:rule,state:'same_bytes'}]},'Changed the byte check');
    same(patch(author,'forget',{result_code:a.result_code}),{state:'forgotten'},'Could not close a scoped review');
  }
  console.log('PASS Two fresh approvals reveal the nearby check. A mismatched invitation cannot expand a review.');
}finally{
  rmSync(root,{recursive:true,force:true,maxRetries:5,retryDelay:200});
}
