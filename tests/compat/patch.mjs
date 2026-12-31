// Run node tests/compat/patch.mjs with Git and PEERFINCH_BINARY or an
// offline Go module cache. Two scripted chats use one disposable login.
// Only the checkout, Git index and PeerFinch commands are real.
import assert from 'node:assert/strict';
import {execFile,execFileSync} from 'node:child_process';
import {randomUUID} from 'node:crypto';
import {accessSync,constants,existsSync,mkdirSync,mkdtempSync,readdirSync,readFileSync,
  realpathSync,rmSync,statSync,unlinkSync,writeFileSync} from 'node:fs';
import {homedir,tmpdir} from 'node:os';
import {delimiter,dirname,isAbsolute,join,resolve} from 'node:path';
import {setTimeout as pause} from 'node:timers/promises';
import {fileURLToPath} from 'node:url';
import {isDeepStrictEqual,promisify} from 'node:util';

const windows=process.platform==='win32',suffix=windows?'.exe':'';
const gitDir=process.env.PATH.split(delimiter).find(dir=>{
  if(!isAbsolute(dir))return false;
  try{accessSync(join(dir,'git'+suffix),constants.X_OK);return true}catch{return false}
});
assert(gitDir,'This test needs a trusted Git installation');
const gitBin=realpathSync(join(gitDir,'git'+suffix));
const root=realpathSync(mkdtempSync(join(tmpdir(),'pf-patch-')));
function directory(name){
  const dir=join(root,name);
  mkdirSync(dir,{mode:0o700});
  return dir;
}
const home=directory('login'),empty=directory('empty'),temp=directory('temp');
const config=join(home,process.platform==='darwin'?'Library/Application Support':'','peerfinch');
const store=join(config,'patches-v1');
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
      GOENV:'off',GOWORK:'off',GOTOOLCHAIN:'local',GOPROXY:'off',GONOPROXY:'none',GOSUMDB:'off',CGO_ENABLED:'0'}});
}
const gitEnv={...isolated(directory('git')),GIT_CONFIG_NOSYSTEM:'1',GIT_CONFIG_GLOBAL:join(empty,'gitconfig'),
  GIT_ATTR_NOSYSTEM:'1',GIT_CEILING_DIRECTORIES:root,GIT_TERMINAL_PROMPT:'0',GIT_ALLOW_PROTOCOL:'',
  GIT_NO_LAZY_FETCH:'1',GIT_AUTHOR_NAME:'Fixture',GIT_COMMITTER_NAME:'Fixture',
  GIT_AUTHOR_EMAIL:'test@example.invalid',GIT_COMMITTER_EMAIL:'test@example.invalid',
  GIT_AUTHOR_DATE:'2025-01-01T00:00:00Z',GIT_COMMITTER_DATE:'2025-01-01T00:00:00Z'};
function git(cwd,...args){
  return execFileSync(gitBin,['--no-pager','--literal-pathspecs','-c','core.fsmonitor=',
    '-c','core.autocrlf=false','-c','core.hooksPath='+empty,...args],
  {cwd,env:gitEnv,timeout:15000,windowsHide:true,encoding:'utf8'});
}
const file='src/重试 [1].js',files=[file],sibling='src/重试 1.js',other='other/重试 [1].js';
const original='export const retryKey = order => order.legacyId; // 旧字段\n';
const bug='export const retryKey = order => order.customer; // 客户\n';
const fixed='export const retryKey = order => order.id; // 订单\n';
const question='I already fixed my working tree. Can I safely commit? 重试时会冲突吗？';
const block={verdict:'block',text:'Line 1 keys by customer. 同一客户的两笔订单会冲突。Stage the order ID fix.'};
const pass={verdict:'pass',text:'Line 1 now keys by order ID. 两笔订单有不同的重试键。'};
function stage(cwd,name,text){
  if(text===null)unlinkSync(join(cwd,name));
  else writeFileSync(join(cwd,name),text);
  git(cwd,'add','--',name);
}
function checkout(name){
  const cwd=directory(name);
  mkdirSync(join(cwd,'src'));
  mkdirSync(join(cwd,'other'));
  git(cwd,'init','--quiet','--template='+empty);
  stage(cwd,file,original);
  stage(cwd,'src/old.js','// 已删除\n');
  git(cwd,'commit','--quiet','-m','Synthetic baseline');
  stage(cwd,file,bug);
  stage(cwd,sibling,'// SIBLING_PRIVATE literal brackets\n');
  stage(cwd,other,'// SIBLING_PRIVATE same basename\n');
  writeFileSync(join(cwd,file),fixed);
  writeFileSync(join(cwd,'.env'),'WORKTREE_ONLY\n');
  return cwd;
}
// Evaluate the two known fixture expressions without executing any checkout text.
function retryKeys(line){
  const key=/^export const retryKey = order => order\.(customer|id);/.exec(line)?.[1];
  assert(key,'Unexpected retry expression');
  return new Set([{id:1,customer:'Lee'},{id:2,customer:'Lee'}].map(order=>order[key])).size;
}
const chat=(cwd,host)=>({cwd,env:{...isolated(home),[host]:randomUUID(),
  PEERFINCH_CONNECT:'disabled',PEERFINCH_SERVER:'disabled',PEERFINCH_ACCOUNT_ORIGIN:'disabled'}});
const exec=promisify(execFile);
const refused={fail:true},unapproved={fail:true,approve:false};
const changed={state:'changed'},waiting={state:'waiting'},answered={state:'answered'};
const same=(actual,expected,label)=>assert(isDeepStrictEqual(actual,expected),label);
const codes=new Set();
function fresh(code,prefix){
  assert(typeof code==='string' && code.startsWith(prefix) && /^[a-f0-9]{32}$/.test(code.slice(4))
    && !codes.has(code),'Expected a fresh '+prefix+' code');
  codes.add(code);
}
function privateText(text){
  assert(!/pf-patch-|SIBLING_PRIVATE|WORKTREE_ONLY|CHAT_PRIVATE|diff --git|[a-f0-9]{8}(-[a-f0-9]{4}){3}-[a-f0-9]{12}/i.test(text),
    'Exposed a private path, unrelated data or a host session');
}
async function patch(actor,op,input,{fail=false,approve=true,wait,lang,share=false}={}){
  const invite=op==='invite';
  const args=['patch',op,...invite?['--lang',lang??'en']:op==='ask'&&lang?['--invite',lang]:[],...share?['--share-paths']:[],...wait===undefined?[]:['--wait',String(wait)],...approve?['--approved']:[]];
  const call=exec(bin,args,{...actor,encoding:'utf8',timeout:35000,windowsHide:true});
  call.child.stdin.on('error',e=>{if(e.code!=='EPIPE')throw e});
  call.child.stdin.end(typeof input==='string'?input:JSON.stringify(input));
  const r=await call.catch(e=>e);
  if(r instanceof Error && r.code!==1)throw r;
  privateText(r.stderr+r.stdout);
  assert(!/[a-f0-9]{40}|PF[APR]-|retryKey|重试 \[1\]|@@ |两笔订单|working tree/i.test(r.stderr),
    'Private data leaked in a patch diagnostic');
  if(fail){
    assert(r.code===1 && !r.stdout && r.stderr.trim(),'Expected refusal for '+args.join(' '));
    return;
  }
  assert(!r.code && !r.stderr,'Unexpected failure for '+args.join(' ')+' '+r.stderr);
  if(invite){
    const text=r.stdout.trimEnd();
    assert.equal(text+'\n',r.stdout);
    assert(/^.+$/.test(text)&&text.includes('https://peerfinch.com/patch-review.md')&&
      (text.match(/PFP-[0-9a-f]{32}/g)??[]).length===1&&!/PF[RA]-|@@ |retryKey|working tree/i.test(text),
      'Expected only a single invitation line');
    return text;
  }
  return JSON.parse(r.stdout);
}
async function ask(author,paths=files){
  const start=Date.now(),day=86400000;
  const {state,review_code,result_code,expires_at,...extra}=await patch(author,'ask',{files:paths,text:question});
  assert(state==='waiting' && Number.isSafeInteger(expires_at) && expires_at>=start+day-100 && expires_at<=Date.now()+day+100,
    'Question must start waiting with a 24-hour expiry');
  same(extra,{},'Unexpected disclosure in ask receipt');
  fresh(review_code,'PFP-');
  fresh(result_code,'PFR-');
  return {read:{files:paths,review_code},result:{files:paths,result_code},forget:{result_code}};
}
function modification(after){
  return {path:file,status:'M',before_mode:'100644',after_mode:'100644',patch:'@@ -1 +1 @@\n-'+original+'+'+after};
}
async function read(reviewer,input,changes){
  const {answer_code,...match}=await patch(reviewer,'read',input);
  same(match,{state:'match',text:question,changes},'Reviewer must see precisely the approved staged hunks');
  fresh(answer_code,'PFA-');
  return {files:input.files,answer_code};
}
function records(count){
  same(readdirSync(config),['patches-v1'],'Unexpected account, profile or contact directory');
  const names=readdirSync(store).filter(n=>n!=='.lock');
  assert(names.length===count,'Unexpected number of local reviews');
  return names.map(n=>{
    assert(/^[a-f0-9]{64}\.json$/.test(n),'Unexpected review filename');
    const path=join(store,n);
    if(!windows)assert.equal(statSync(path).mode&0o077,0);
    const data=readFileSync(path,'utf8');
    privateText(data);
    assert(!/PF[APR]-|\.js|retryKey|@@ |已删除|已添加/i.test(data),'Stored paths, hunks or role codes');
    return JSON.parse(data);
  });
}

async function recheckFix(cwd,author,reviewer,third){
  stage(cwd,file,bug);
  const {state, invitation, result_code, expires_at,...extra}=await patch(author,'ask',{files,text:question},{lang:'zh'});
  assert(state==='waiting'&&Number.isSafeInteger(expires_at));
  same(extra,{},'Unexpected data in the inline receipt');
  fresh(result_code,'PFR-');
  const review_code=invitation.match(/PFP-[0-9a-f]{32}/)?.[0];
  fresh(review_code,'PFP-');
  const first={result:{files,result_code},read:{files,review_code},forget:{result_code}};
  assert.equal(invitation,await patch(author,'invite',first.result,{lang:'zh'}));
  assert(!invitation.includes(file)&&!invitation.includes(question)&&!invitation.includes(result_code)&&invitation.includes('暂存'));
  console.log('PASS A single question creates one paste line without paths, private receipt or an extra JSON step.');
  await patch(author,'status',first.result,refused);
  await patch(reviewer,'status',first.read,refused);
  const originalClaim=await read(reviewer,first.read,[modification(bug)]);
  same(await patch(reviewer,'reply',{...originalClaim,...block}),answered,'Expected a real first finding');
  const expiry=records(1)[0].question.expires;
  // Both original chats should know how to continue without reading any
  // staged hunks, even when Git is unavailable. Status cannot give a verdict.
  async function progress(round,has_answer){
    for (const [chat,input] of [[author,first.result],[reviewer,first.read]]){
      const actor={...chat,env:{...chat.env,PATH:empty}};
      same(await patch(actor,'status',input),
        {state:'known',round,has_answer,nearby:false,expires_at:expiry},
        'Status must expose only round, context scope, answer readiness and expiry');
    }
  }
  await patch(author,'status',first.result,unapproved);
  await patch(author,'status',first.read,refused);
  await patch(reviewer,'status',first.result,refused);
  await patch(third,'status',first.read,refused);
  await progress(1,true);
  const question2='Can orders 1 and 11 still share a retry key?';
  const recheck={...first.result,text:question2,round:2};
  await patch(author,'recheck',recheck,refused); // no fix staged
  const partial='export const retryKey = order => order.id % 10; // 部分修复\n';
  stage(cwd,file,partial);
  writeFileSync(join(cwd,file),fixed+'// WORKTREE_ONLY\n');
  const second={...first.result,round:2},read2={...first.read,round:2};
  await patch(author,'recheck',recheck,unapproved);
  await patch(third,'recheck',recheck,refused);
  await patch(author,'recheck',{...recheck,round:3},refused);
  same(await patch(author,'recheck',{...recheck,files:[sibling]}),changed,'A recheck must keep the selection');
  const watcher={...reviewer,env:{...reviewer.env,PATH:empty}};
  await patch(reviewer,'next',first.read,{wait:1,approve:false,fail:true});
  await patch(third,'next',first.read,{wait:1,fail:true});
  await patch(author,'next',first.read,{wait:1,fail:true});
  same(await patch(watcher,'next',first.read,{wait:1}),waiting,'Timeout must not claim a fix');
  const [signal,created]=await Promise.all([
    patch(watcher,'next',first.read,{wait:10}),
    pause(200).then(()=>patch(author,'recheck',recheck))
  ]);
  same(created,{...waiting,round:2,expires_at:expiry},'A new invitation or longer lease was issued');
  same(signal,{state:'ready',round:2,nearby:false,expires_at:expiry},'A reviewer can wait without Git or a receiver');
  same(await patch(watcher,'next',first.read,{wait:1}),signal,'An early request must not be missed');
  assert(!records(1)[0].round_read,'The wait must not claim the new round');
  console.log('PASS The reviewer can wait once without Git, a receiver or an automatic read, including early arrival.');
  await progress(2,false);
  const [current]=records(1);
  assert(!current.verdict && !current.text && current.question.text===question2,'Expected only the new question');
  await patch(author,'recheck',recheck,refused);
  await patch(author,'invite',first.result,refused);
  await patch(author,'result',first.result,refused);
  await patch(author,'compare',first.result,refused);
  await patch(reviewer,'read',first.read,refused);
  await patch(third,'read',read2,refused);
  await patch(reviewer,'read',read2,unapproved);
  await patch(reviewer,'reply',{...originalClaim,...read2,...pass},refused);
  same(await patch(author,'result',second),{...waiting,round:2},'An old answer escaped into a fresh review');
  const {answer_code:approval2,...match2}=await patch(reviewer,'read',read2);
  fresh(approval2,'PFA-');
  same(match2,{state:'match',round:2,text:question2,changes:[modification(partial)]},'Expected the staged partial fix alone');
  // Evaluate only our known fixture data, never the contents of a patch.
  const divisor=Number(/order\.id % (\d+);/.exec(match2.changes[0].patch)?.[1]);
  assert.equal(new Set([1,11].map(id=>id%divisor)).size,1);
  assert.equal(divisor,10);
  await patch(reviewer,'reply',{...originalClaim,...read2,...pass},refused);
  const remaining={verdict:'block',text:'Line 1 still collapses orders 1 and 11 into one key. Keep the full ID.'};
  const answer2={...read2,answer_code:approval2,...remaining};
  const [found,receipt]=await Promise.all([patch(author,'result',second,{wait:10}),
    pause(200).then(()=>patch(reviewer,'reply',answer2))]);
  same(receipt,{...answered,round:2},'Unexpected round two receipt');
  same(found,{...answered,...remaining,round:2},'A missed a partial fix from the original reviewer');
  await progress(2,true);
  console.log('PASS One invitation, same two chats, new approvals and a second block on the staged partial fix.');

  stage(cwd,file,fixed);
  same(await patch(author,'result',second),changed,'A stale answer survived restaging');
  const thirdResult={...second,round:3},read3={...read2,round:3};
  same(await patch(author,'recheck',{...thirdResult,text:question2}),{...waiting,round:3,expires_at:expiry},
    'A third round should keep the first expiry');
  await patch(watcher,'next',first.read,{wait:1,fail:true});
  same(await patch(watcher,'next',read2,{wait:1}),{state:'ready',round:3,nearby:false,expires_at:expiry},'Wait for one exact round only');
  await progress(3,false);
  const {answer_code:approval3,...match3}=await patch(reviewer,'read',read3);
  fresh(approval3,'PFA-');
  same(match3,{state:'match',round:3,text:question2,changes:[modification(fixed)]},'The final fix was not staged');
  await patch(reviewer,'reply',{...answer2,round:3},refused);
  await patch(reviewer,'reply',answer2,refused);
  const final={...read3,answer_code:approval3,...pass};
  same(await patch(reviewer,'reply',final),{...answered,round:3},'Expected a new reply');
  same(await patch(author,'result',thirdResult),{...answered,...pass,round:3},'A should see the final pass only');
  await patch(author,'result',second,refused);
  await progress(3,true);
  same(await patch(author,'forget',first.forget),{state:'forgotten'},'The original author must still be able to erase');
  await patch(reviewer,'status',first.read,refused);
  await patch(author,'result',thirdResult,refused);
  await patch(reviewer,'read',read3,refused);
  records(0);
  console.log('PASS The final fix has a fresh receipt, rejects both previous replies and expires with the original request.');
}

try{
  if(!process.env.PEERFINCH_BINARY)build();
  const cwd=checkout('shared project'),alternate=checkout('identical project');
  const author=chat(cwd,'CODEX_THREAD_ID'),reviewer=chat(cwd,'CLAUDE_CODE_SESSION_ID');
  reviewer.env.CLAUDE_CODE_MESSAGING_TOKEN='CHAT_PRIVATE_fake';
  reviewer.env.CLAUDE_CODE_MESSAGING_SOCKET=join(empty,'CHAT_PRIVATE_socket');
  const third=chat(cwd,'CODEX_THREAD_ID'),ambiguous={cwd,env:{...author.env,...reviewer.env}};
  const wrongHost={cwd,env:{...reviewer.env,CLAUDE_CODE_SESSION_ID:author.env.CODEX_THREAD_ID}};
  const index=()=>readFileSync(join(cwd,'.git','index'));
  const worktree=()=>readFileSync(join(cwd,file),'utf8');
  const before=index(),request={files,text:question};
  same(git(cwd,'show',':'+file),bug,'Expected the obsolete staged version');
  assert.equal(retryKeys(worktree()),2);
  assert.equal(retryKeys(git(cwd,'show',':'+file)),1);
  console.log('PASS Copying the fixed working file shows two retry keys. The pending commit still has one.');

  await patch(author,'ask',request,unapproved);
  await patch(ambiguous,'ask',request,refused);
  await patch(author,'ask',{...request,files:[file,file]},refused);
  await patch(author,'ask',{...request,files:['.env']},refused);
  await patch(author,'ask',{...request,text:author.env.CODEX_THREAD_ID},refused);
  await patch(author,'ask',{...request,text:file},refused);
  await patch(author,'ask',{...request,verdict:'pass'},refused);
  await patch(author,'ask','{"text":"duplicate",'+JSON.stringify(request).slice(1),refused);
  assert(!existsSync(config),'Invalid requests must not create a review store');
  const first=await ask(author);
  await patch(author,'invite',first.result,unapproved);
  await patch(reviewer,'invite',first.result,refused);
  await patch(author,'invite',first.result,{share:true,fail:true});
  for (const lang of ['en','zh']){
    const line=await patch(author,'invite',first.result,{lang});
    assert(line.includes(first.read.review_code)&&!line.includes(file)&&!line.includes(question));
    assert.equal(line.includes('暂存'),lang==='zh');
  }
  await patch(author,'read',first.read,refused);
  await patch(reviewer,'read',first.read,unapproved);
  await patch({...reviewer,cwd:alternate},'read',first.read,refused);
  await patch({cwd,env:{...reviewer.env,PATH:empty}},'read',first.read,refused);
  await patch(reviewer,'read',{files,review_code:first.result.result_code},refused);
  await patch(reviewer,'result',first.result,refused);
  await patch(wrongHost,'result',first.result,refused);
  await patch(reviewer,'forget',first.forget,refused);
  await patch(author,'forget',first.forget,unapproved);
  await patch(author,'result',first.result,unapproved);
  for(const wait of [0,'01',301])await patch(author,'result',first.result,{wait,fail:true});
  same(await patch(third,'read',{...first.read,files:[other]}),changed,'Same basename must not claim the review');
  same(await patch(author,'result',{...first.result,files:[sibling]}),changed,'Glob sibling must not match');
  const start=Date.now();
  same(await patch(author,'result',first.result,{wait:1}),waiting,'Timeout must preserve an unanswered request');
  assert(Date.now()-start>=900,'Wait returned immediately');
  console.log('PASS Missing approvals, wrong roles and a second checkout fail privately. A timed wait keeps the question open.');

  const claim=await read(reviewer,first.read,[modification(bug)]);
  await patch(author,'invite',first.result,refused);
  const again=await patch(reviewer,'read',first.read);
  same(again,{state:'match',text:question,changes:[modification(bug)],answer_code:claim.answer_code},
    'Repeated reads by the same reviewer must preserve the claim');
  assert.equal(retryKeys(again.changes[0].patch.split('\n')[2].slice(1)),1);
  const reply={...claim,...block};
  await patch(third,'read',first.read,refused);
  await patch(third,'reply',reply,refused);
  await patch(author,'reply',reply,refused);
  await patch(reviewer,'reply',reply,unapproved);
  await patch(reviewer,'reply',{...reply,text:first.result.result_code},refused);
  await patch(reviewer,'reply',{...reply,text:modification(bug).patch},refused);
  await patch(reviewer,'reply',{...reply,verdict:'approve'},refused);
  same(await patch(author,'result',first.result),waiting,'Invalid replies must not resolve the question');
  const [finding,receipt]=await Promise.all([patch(author,'result',first.result,{wait:10}),
    pause(350).then(()=>patch(reviewer,'reply',reply))]);
  same(receipt,answered,'Reply receipt leaked data');
  same(finding,{...answered,...block},'Author waiting for an answer missed the collision');
  same(await patch(reviewer,'reply',reply),answered,'An identical retry should be safe');
  await patch(reviewer,'reply',{...claim,...pass},refused);
  await patch(reviewer,'read',first.read,refused);
  same(index(),before,'Review must not modify the index');
  same(worktree(),fixed,'Review must not modify the working file');
  const [record]=records(1);
  same(record.question.text,question,'Lost approved question');
  same(record.text,block.text,'Lost approved finding');
  console.log('PASS The scripted second chat sees only the selected UTF-8 hunk. Its block reaches the waiting author.');

  stage(cwd,sibling,'// SIBLING_PRIVATE edited independently\n');
  writeFileSync(join(cwd,file),fixed+'// WORKTREE_ONLY\n');
  same(await patch(author,'result',first.result),{...answered,...block},'Unselected edits invalidated the review');
  stage(cwd,file,fixed);
  same(await patch(author,'result',first.result),changed,'A stale block must not be displayed');
  const second=await ask(author);
  const next=await read(reviewer,second.read,[modification(fixed)]);
  assert.equal(retryKeys(git(cwd,'show',':'+file)),2);
  same(await patch(reviewer,'reply',{...next,...pass}),answered,'Fresh answer failed');
  same(await patch(author,'result',second.result),{...answered,...pass},'New review missed the staged fix');
  same(await patch(author,'result',first.result),changed,'New review must not overwrite the old one');
  console.log('PASS Unrelated edits preserve the block. Restaging hides it, and a fresh review passes the actual fix.');

  // Reopen both apps with fresh chat sessions on the same private OS account.
  // The owner supplies the old risk, selects the files again and approves a new review.
  const freshA=chat(cwd,'CODEX_THREAD_ID'),freshB=chat(cwd,'CLAUDE_CODE_SESSION_ID');
  await patch(freshA,'result',first.result,refused);
  await patch(freshA,'result',second.result,refused);
  await patch(freshA,'forget',second.forget,refused);
  await patch(freshB,'read',second.read,refused);
  await patch(freshA,'ask',{files,text:question},unapproved);
  records(2);
  const repeat=await ask(freshA);
  const line=await patch(freshA,'invite',repeat.result);
  assert(line.includes(repeat.read.review_code)&&!line.includes(second.read.review_code));
  same(await patch(freshA,'result',repeat.result),waiting,'Prior finding was substituted for a new request');
  await patch(freshB,'read',repeat.read,unapproved);
  const inspected=await read(freshB,repeat.read,[modification(fixed)]);
  await patch(freshB,'reply',{...inspected,...pass},unapproved);
  await patch(freshA,'result',second.result,refused);
  assert.equal(records(3).filter(r=>r.verdict).length,2);
  const rechecked={verdict:'pass',text:'Two orders for the same customer now keep two separate retry keys.'};
  const [returned,accepted]=await Promise.all([
    patch(freshA,'result',repeat.result,{wait:10}),
    pause(350).then(()=>patch(freshB,'reply',{...inspected,...rechecked})),
  ]);
  same(accepted,answered,'Follow-up receipt differed');
  same(returned,{...answered,...rechecked},'Follow-up did not receive its own answer');
  same(await patch(author,'result',first.result),changed,'An old answer was revived');
  same(await patch(author,'result',second.result),{...answered,...pass},'A second chat overwrote an earlier verdict');
  await patch(author,'result',repeat.result,refused);
  same(await patch(freshA,'forget',repeat.forget),{state:'forgotten'},'New author could not erase own result');
  records(2);
  console.log('PASS Two fresh chats check the original risk with a new approval and invitation. Old answers stay private.');


  const added='src/new.js',removed='src/old.js';
  stage(cwd,added,'// 已添加\n');
  stage(cwd,removed,null);
  const thirdReview=await ask(author,[removed,added]);
  const privateLine=await patch(author,'invite',thirdReview.result);
  assert(!privateLine.includes(removed)&&!privateLine.includes(added));
  const sharedLine=await patch(author,'invite',thirdReview.result,{lang:'zh',share:true});
  assert(sharedLine.includes(JSON.stringify([removed,added]))&&sharedLine.includes(thirdReview.read.review_code));
  console.log('PASS A private one-line invitation omits file names by default and includes only approved names on request.');
  const pair=await read(reviewer,{...thirdReview.read,files:[added,removed]},[
    {path:added,status:'A',before_mode:'000000',after_mode:'100644',patch:'@@ -0,0 +1,1 @@\n+// 已添加\n'},
    {path:removed,status:'D',before_mode:'100644',after_mode:'000000',patch:'@@ -1,1 +0,0 @@\n-// 已删除\n'},
  ]);
  const [stale]=await Promise.all([patch(author,'result',thirdReview.result,{wait:1}),
    pause(250).then(()=>stage(cwd,added,'// 已添加 v2\n'))]);
  same(stale,changed,'A wait must recheck the selected index before returning');
  same(await patch(reviewer,'read',thirdReview.read),changed,'A stale review must not expose the replacement hunk');
  same(await patch(reviewer,'reply',{...pair,...pass}),changed,'A stale reply must not be recorded');
  assert.equal(records(3).filter(r=>r.verdict).length,2);
  stage(cwd,file,original);
  same(await patch(author,'result',second.result),changed,'A stale pass must not be displayed');
  console.log('PASS Restaging during a wait withholds stale answers, including a previous pass. Added and deleted files stay distinct.');

  for(const review of [first,second,thirdReview]){
    same(await patch(author,'forget',review.forget),{state:'forgotten'},'Author could not forget this question');
    await patch(author,'result',review.result,refused);
  }
  records(0);
  console.log('PASS The author can erase each review. No paths, hunks or chat codes were saved and no account was created.');
  await recheckFix(cwd,author,reviewer,third);
}finally{
  rmSync(root,{recursive:true,force:true,maxRetries:5,retryDelay:200});
}
