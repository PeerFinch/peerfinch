// node tests/compat/next-day.mjs with Git and PEERFINCH_BINARY or an offline Go cache.
// Four scripted host sessions share a disposable login. Each call starts a new
// process. No receiver, account, live model or actual overnight wait is involved.
import assert from 'node:assert/strict';
import {execFileSync,spawnSync} from 'node:child_process';
import {randomUUID} from 'node:crypto';
import {accessSync,constants,mkdirSync,mkdtempSync,readdirSync,readFileSync,realpathSync,
  rmSync,statSync,writeFileSync} from 'node:fs';
import {homedir,tmpdir} from 'node:os';
import {delimiter,dirname,isAbsolute,join,resolve} from 'node:path';
import {fileURLToPath} from 'node:url';
import {isDeepStrictEqual} from 'node:util';

const windows=process.platform==='win32',suffix=windows?'.exe':'';
const gitDir=process.env.PATH.split(delimiter).find(dir=>{
  if(!isAbsolute(dir))return false;
  try{accessSync(join(dir,'git'+suffix),constants.X_OK);return true}catch{return false}
});
assert(gitDir,'This test needs a trusted Git installation');
const gitBin=realpathSync(join(gitDir,'git'+suffix));
const root=realpathSync(mkdtempSync(join(tmpdir(),'pf-next-day-')));
function directory(name){
  const path=join(root,name);
  mkdirSync(path,{mode:0o700});
  return path;
}
const home=directory('login'),empty=directory('empty'),temp=directory('temp');
const config=join(home,process.platform==='darwin'?'Library/Application Support':'','peerfinch');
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
function git(cwd,...args){
  return execFileSync(gitBin,['--no-pager','--literal-pathspecs','-c','core.fsmonitor=',
    '-c','core.autocrlf=false','-c','core.hooksPath='+empty,...args],
  {cwd,env:gitEnv,timeout:15000,windowsHide:true,encoding:'utf8'});
}
const file='src/pack.js',helper='src/stock.js',files=[file];
const original='export const canPack = (stock, lines) => false;\n';
const bug='export const canPack = (stock, lines) => lines.every(qty => qty <= stock);\n';
const fixed='export const canPack = (stock, lines) => lines.reduce((n, qty) => n + qty, 0) <= stock;\n';
const delegated="import {hasStock} from './stock.js'; export const canPack = (stock, lines) => hasStock(stock, lines);\r\n";
const question='Can two lines of the same item reserve more than the available stock?';
const block={verdict:'block',text:'Line one compares each item with the full stock. Two lines of three can take six from five.'};
const pass={verdict:'pass',text:'The combined quantity now exceeds the available five, so the order is rejected.'};
const unknown={verdict:'unverified',text:'The selected hunk calls a helper whose definition is missing. Check how it totals each item.'};
const brief={goal:'Recheck split order lines',context:'库存只有五件。Two lines of three must be rejected.',
  next:'With five units left, can a customer order six by asking for three twice?'};
const lf=text=>text.replaceAll('\r\n','\n');
function checkout(name){
  const cwd=directory(name);
  mkdirSync(join(cwd,'src'));
  git(cwd,'init','--quiet','--template='+empty);
  writeFileSync(join(cwd,file),original);
  git(cwd,'add','--',file);
  git(cwd,'commit','--quiet','-m','Synthetic baseline');
  writeFileSync(join(cwd,file),bug);
  git(cwd,'add','--',file);
  writeFileSync(join(cwd,file),fixed);
  return cwd;
}
// Evaluate only the two known fixture expressions. Never execute checkout code.
function acceptsSix(source){
  const lines=[3,3],stock=5;
  if(lf(source)===lf(bug))return lines.every(qty=>qty<=stock);
  assert(lf(source)===lf(fixed),'Unknown packing rule');
  return lines.reduce((n,qty)=>n+qty,0)<=stock;
}
const chat=(cwd,host)=>({cwd,env:{...isolated(home),[host]:randomUUID(),
  PEERFINCH_CONNECT:'disabled',PEERFINCH_SERVER:'disabled',PEERFINCH_ACCOUNT_ORIGIN:'disabled'}});
const same=(actual,expected,label)=>assert(isDeepStrictEqual(actual,expected),label);
const refused={fail:true},unapproved={fail:true,approve:false};
const save=['handoff','save','--here','--patch'],here=['handoff','here'];
const check=code=>['handoff','check',code,'--patch'];
const privateData=/pf-next-day-|UNSELECTED_CONTENT|[a-f0-9]{8}(-[a-f0-9]{4}){3}-[a-f0-9]{12}/i;
// Each four-character block in a legitimate note code can end in
// PFA, PFP or PFR. Exclude only intact note codes from the prefix check.
// Diagnostics, all content checks and actual review fields are still checked.
const noteCode=/\bPFH-[23456789ABCDEFGHJKLMNPQRSTUVWXYZ]{4}(?:-[23456789ABCDEFGHJKLMNPQRSTUVWXYZ]{4}){2}\b/g;
const reviewOnly=/PF[APR]-|@@ |canPack|"verdict"|"answer_code"|"result_code"|"review_code"/i;
function noReview(text){
  assert(!privateData.test(text)&&!reviewOnly.test(text.replace(noteCode,' '))&&
    ![question,block.text,pass.text,unknown.text].some(value=>text.includes(value)),
  'A project note exposed private review data');
}

for(const role of ['PFA','PFP','PFR']){
  for(const note of ['PFH-2'+role+'-ABCD-WXYZ','PFH-ABCD-2'+role+'-WXYZ']){
    const ok=JSON.stringify({code:note,goal:brief.goal});
    noReview(ok);
    for(const forbidden of [role+'-',role+'-'+'a'.repeat(32),'"result_code"',block.text,question]){
      assert.throws(()=>noReview(ok+' '+forbidden),/exposed private review data/);
    }
  }
}
function run(actor,args,input,{fail=false,approve=true}={}){
  const label=args.slice(0,2).join(' ');
  const r=spawnSync(bin,approve?[...args,'--approved']:args,{...actor,windowsHide:true,timeout:35000,
    encoding:'utf8',input:JSON.stringify(input)});
  assert(!r.error||r.status===1&&['EPIPE','ECONNRESET'].includes(r.error.code),'Could not run '+label);
  assert(!privateData.test(r.stdout+r.stderr),'Exposed the login, session or unselected helper');
  assert(!/PF[HAPR]-|[a-f0-9]{40}|src\/|canPack|库存|@@ /i.test(r.stderr),'Private data in diagnostic');
  if(fail){
    assert(r.status===1&&!r.stdout&&r.stderr.trim(),'Expected a private refusal for '+label);
    return;
  }
  assert(r.status===0&&!r.stderr,'Unexpected failure for '+label);
  if(args[0]==='handoff')noReview(r.stdout);
  if(label==='patch invite')return r.stdout.trimEnd();
  try{return JSON.parse(r.stdout)}catch{assert.fail('Invalid JSON from '+label)}
}
function ask(author,selection,text){
  const start=run(author,['patch','ask'],{files:selection,text});
  assert(start.state==='waiting'&&/^PFR-[0-9a-f]{32}$/.test(start.result_code));
  const result={files:selection,result_code:start.result_code};
  const invitation=run(author,['patch','invite','--lang','en'],result);
  const codes=invitation.match(/PFP-[0-9a-f]{32}/g);
  assert(codes?.length===1&&codes[0]===start.review_code&&!/PF[AR]-|src\/|[\r\n]/.test(invitation));
  return {result,read:{files:selection,review_code:codes[0]},forget:{result_code:start.result_code}};
}
function inspect(reviewer,review,text,expected){
  const {state,answer_code,changes,text:actual}=run(reviewer,['patch','read'],review.read);
  assert(state==='match'&&actual===text&&/^PFA-[0-9a-f]{32}$/.test(answer_code));
  same(changes.map(c=>c.path).sort(),[...review.read.files].sort(),'Review broadened or narrowed the selection');
  const hunk=lf(changes.find(c=>c.path===file).patch);
  same(hunk,lf('@@ -1 +1 @@\n-'+original+'+'+expected),'Unexpected staged packing rule');
  return {files:review.read.files,answer_code};
}
function answer(author,reviewer,review,claim,finding){
  same(run(reviewer,['patch','reply'],{...claim,...finding}),{state:'answered'},'Missing answer receipt');
  same(run(author,['patch','result'],review.result),{state:'answered',...finding},'Unexpected result');
}
function savePatch(author,review,note){
  const r=run(author,save,{...note,...review.result});
  assert(r.state==='saved'&&r.has_patch_snapshot===true&&r.here===true&&/^PFH-/.test(r.code));
  assert(r.expires-r.created===7*86400000,'Expected seven days from saving the note');
  return r.code;
}
function compare(actor,code,selection,expected){
  const r=run(actor,check(code),{files:selection});
  assert(r.state===expected,'Expected '+expected+' from the staged comparison');
  assert(!/([0-9a-f]{64}|"text"|"note"|库存)/i.test(JSON.stringify(r)),'Comparison revealed extra data');
}
function forgetReview(actor,review){
  same(run(actor,['patch','forget'],review.forget),{state:'forgotten'},'Review deletion failed');
  run(actor,['patch','result'],review.result,refused);
}

try{
  if(!process.env.PEERFINCH_BINARY)build();
  const cwd=checkout('shared project'),other=checkout('another checkout');
  const A=chat(cwd,'CODEX_THREAD_ID'),B=chat(cwd,'CLAUDE_CODE_SESSION_ID');
  const C=chat(cwd,'CODEX_THREAD_ID'),D=chat(cwd,'CLAUDE_CODE_SESSION_ID');
  const index=()=>readFileSync(join(cwd,'.git','index'));
  const before=index();
  assert(acceptsSix(git(cwd,'show',':'+file))&&!acceptsSix(readFileSync(join(cwd,file),'utf8')));
  const first=ask(A,files,question),input={...brief,...first.result};
  run(A,save,input,refused); // Still waiting.
  const claim=inspect(B,first,question,bug);
  answer(A,B,first,claim,block);
  run(A,save,input,unapproved);
  run(B,save,input,refused);
  run(C,save,input,refused);
  run({...A,cwd:other},save,input,refused);
  run(A,save,{...input,files:[file,file]},refused);
  run(A,save,{...input,files:[helper]},refused);
  run(A,save,{...input,context:first.result.result_code},refused);
  run(A,save,{...input,next:first.read.review_code},refused);
  run(A,save,{...input,goal:claim.answer_code},refused);
  assert(run(C,here).state==='empty','Invalid saves left a discoverable note');
  const saved=savePatch(A,first,brief);
  const working=run(A,['handoff','save','--here','--files'],{...brief,goal:'Compare working file',files});
  assert(working.state==='saved'&&!working.has_patch_snapshot);
  run(C,['patch','result'],first.result,refused);
  forgetReview(A,first);
  same(index(),before,'Saving a staged note changed the index');
  console.log('PASS The staged order oversells while the working file is fixed. A saved the risk and erased the review.');

  // C only receives the project folder. Resolve both notes without a pasted code or Git.
  const offline={...C,env:{...C.env,PATH:empty}};
  const {choices}=run(offline,here);
  assert(choices.length===2&&!JSON.stringify(choices).includes(file),'Folder lookup must show only previews');
  const staged=choices.find(c=>c.has_patch_snapshot),plain=choices.find(c=>!c.has_patch_snapshot);
  assert(staged.code===saved&&staged.goal===brief.goal&&plain.code===working.code);
  const byPatch=[...here,'--patch'];
  run(offline,byPatch,{files},unapproved);
  same(run(offline,byPatch,{files}).choices,[staged],'Wrong staged note for this file');
  same(run(offline,[...here,'--files'],{files}).choices,[plain],'Working search crossed into staged notes');
  for(const paths of [[helper],['pack.js'],[file,helper]])assert(run(offline,byPatch,{files:paths}).state==='empty');
  const opened=run(offline,['handoff','open',staged.code]);
  assert(opened.state==='open'&&opened.has_patch_snapshot===true&&!opened.has_review_link);
  same(opened.note,brief,'Lost the approved scenario or mixed working versions into the note');
  same(opened.patch_files,files,'The selected staged names did not survive');
  const selection=opened.patch_files;
  run(C,check(plain.code),{files},refused);
  run(C,['handoff','check',staged.code],{files},refused);
  run(C,['handoff','open',staged.code,'--review'],undefined,refused);
  run(C,check(staged.code),{files},unapproved);
  run(C,check(staged.code),{files:[]},refused);
  run(C,check(staged.code),{files:[file,helper]},refused);
  run({...C,cwd:other},check(staged.code),{files},refused);
  const checkWorking=()=>assert(run(C,['handoff','check',plain.code],{files}).version_state==='unchanged');
  checkWorking();
  compare(C,staged.code,selection,'same_staged_changes');
  const disk=[...check(staged.code),'--working'];
  run(C,disk,{files},unapproved);
  run(C,disk,{files:[helper]},refused);
  run({...C,cwd:other},disk,{files},refused);
  const localDiff=run(C,disk,{files});
  assert(localDiff.state==='same_staged_changes'&&localDiff.working_state==='different_files');
  same(localDiff.working_files,[{path:file,state:'different_bytes'}],'A saved fix never reached staging');
  assert(!/([0-9a-f]{64}|"text"|"note"|库存)/i.test(JSON.stringify(localDiff)));
  same(index(),before,'Resuming a project changed the index');
  git(cwd,'add','--',file);
  assert(!acceptsSix(git(cwd,'show',':'+file)));
  checkWorking();
  compare(C,staged.code,selection,'changed');
  const invalid=run(C,disk,{files});
  assert(invalid.state==='changed'&&!('working_state' in invalid)&&!('working_files' in invalid));
  console.log('PASS New chat identified the unstaged fix by path. After staging, no stale comparison.');
  console.log('PASS A new chat found both notes. Staging the fix changed only the staged comparison.');

  // Script a new, separately approved review using the recovered scenario.
  const second=ask(C,selection,opened.note.next);
  assert(second.read.review_code!==first.read.review_code&&second.result.result_code!==first.result.result_code);
  same(run(C,['patch','result'],second.result),{state:'waiting'},'An old finding was reused');
  const fresh=inspect(D,second,brief.next,fixed);
  answer(C,D,second,fresh,pass);
  compare(C,staged.code,selection,'changed');
  console.log('PASS C and D reviewed the recovered test case from scratch and verified the newly staged fix.');

  // Four approved files include examples, but the helper itself is out of scope.
  const examples=['one.txt','two.txt','three.txt'];
  for(const [i,name] of examples.entries())writeFileSync(join(cwd,name),'Quantity '+(i+1)+'\r\n');
  writeFileSync(join(cwd,file),delegated);
  writeFileSync(join(cwd,helper),'// UNSELECTED_CONTENT\nexport const hasStock = () => true;\n');
  git(cwd,'add','--',file,helper,...examples);
  run(C,save,{...brief,...second.result},refused); // The old pass covers a different patch.
  forgetReview(C,second);
  const third=ask(A,[file,...examples],question);
  const limited=inspect(B,third,question,delegated);
  answer(A,B,third,limited,unknown);
  run(B,['patch','read'],third.read,refused);
  run(B,['patch','reply'],{...limited,...pass},refused);
  same(run(A,['patch','result'],third.result),{state:'answered',...unknown},'Unverified finding was replaced');
  const uncertain=savePatch(A,third,{...brief,goal:'Check the missing helper'});
  forgetReview(A,third);
  writeFileSync(join(cwd,helper),'// UNSELECTED_CONTENT\nexport const hasStock = () => false;\n');
  git(cwd,'add','--',helper);
  compare(C,uncertain,[...examples,file],'same_staged_changes');
  const byExample=run(offline,byPatch,{files:examples.slice(0,2)});
  assert(byExample.choices.length===1&&byExample.choices[0].code===uncertain);
  assert(!JSON.stringify(byExample).includes(file));
  const fullCheck=[...check(uncertain),'--working'];
  run(C,fullCheck,{files:examples},refused);
  const current=run(C,fullCheck,{files:[...examples,file]});
  assert(current.state==='same_staged_changes'&&current.working_state==='same_files');
  same(current.working_files,[...examples,file].sort().map(path=>({path,state:'same_bytes'})),
    'A different path influenced the comparison');
  run(C,check(uncertain),{files:[file,...examples,helper]},refused);
  run(C,check(uncertain),{files:[file]},refused);
  same(readdirSync(config).sort(),['handoffs-v1','patches-v1'],'Unexpected account or agent data');
  for(const name of readdirSync(config,{recursive:true})){
    const path=join(config,name);
    if(statSync(path).isFile())noReview(readFileSync(path,'utf8'));
  }
  for(const code of [staged.code,plain.code,uncertain])
    same(run(C,['handoff','forget',code]),{state:'forgotten'},'Note deletion failed');
  assert(run(C,here).state==='empty');
  console.log('PASS A missing helper yielded one unverified answer. The review closed and the note retained only the approved scope.');
}finally{
  rmSync(root,{recursive:true,force:true,maxRetries:5,retryDelay:200});
}
