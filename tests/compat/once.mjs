// Run node tests/compat/once.mjs with PEERFINCH_BINARY or an offline Go
// module cache. The chats are scripted. Every CLI call is a new process.
import assert from 'node:assert/strict';
import {execFile,execFileSync} from 'node:child_process';
import {randomUUID} from 'node:crypto';
import {once} from 'node:events';
import {mkdirSync,mkdtempSync,readdirSync,readFileSync,realpathSync,rmSync} from 'node:fs';
import {createServer} from 'node:net';
import {homedir,tmpdir} from 'node:os';
import {delimiter,join,resolve} from 'node:path';
import {setTimeout as pause} from 'node:timers/promises';
import {fileURLToPath} from 'node:url';
import {isDeepStrictEqual,promisify} from 'node:util';

const root=realpathSync(mkdtempSync(join(tmpdir(),'pf-once-')));
function directory(name){
  const dir=join(root,name);
  mkdirSync(dir,{mode:0o700});
  return dir;
}
const home=directory('login'),empty=directory('empty'),temp=directory('temp');
const config=join(home,process.platform==='darwin'?'Library/Application Support':'','peerfinch');
const bin=process.env.PEERFINCH_BINARY?resolve(process.env.PEERFINCH_BINARY):
  join(root,process.platform==='win32'?'client.exe':'client');
const isolated=dir=>({HOME:dir,USERPROFILE:dir,APPDATA:dir,LOCALAPPDATA:dir,CODEX_HOME:dir,
  XDG_CONFIG_HOME:dir,XDG_DATA_HOME:dir,XDG_CACHE_HOME:dir,XDG_STATE_HOME:dir,TMPDIR:temp,TEMP:temp,TMP:temp,
  SYSTEMROOT:process.env.SYSTEMROOT,WINDIR:process.env.WINDIR,PATH:empty});
function build(){
  const gopath=process.env.GOPATH?.split(delimiter)[0]||join(homedir(),'go');
  const env={...isolated(directory('build')),PATH:process.env.PATH,GOROOT:process.env.GOROOT,
    GOCACHE:process.env.GOCACHE,GOMODCACHE:process.env.GOMODCACHE||join(gopath,'pkg','mod'),
    GOENV:'off',GOWORK:'off',GOTOOLCHAIN:'local',GOPROXY:'off',GONOPROXY:'none',GOSUMDB:'off',CGO_ENABLED:'0'};
  try{
    execFileSync('go',['build','-buildvcs=false','-mod=readonly','-o',bin,'.'],{
      cwd:fileURLToPath(new URL('../../client/',import.meta.url)),env,stdio:'pipe',windowsHide:true});
  }catch{assert.fail('Offline build failed. Supply a prebuilt client with PEERFINCH_BINARY.')}
}

let calls=0;
const guard=createServer(socket=>{calls++;socket.destroy()});
function chat(name,host){
  const local='http://127.0.0.1:'+guard.address().port;
  return {cwd:directory(name),env:{...isolated(home),[host]:randomUUID(),PEERFINCH_CONNECT:local,
    PEERFINCH_SERVER:local,PEERFINCH_ACCOUNT_ORIGIN:local,HTTP_PROXY:local,HTTPS_PROXY:local}};
}
const exec=promisify(execFile);
const refused={fail:true},unapproved={fail:true,approve:false};
const same=(actual,expected,label)=>assert(isDeepStrictEqual(actual,expected),label);
const privateData=/pf-once-|[a-f0-9]{8}(-[a-f0-9]{4}){3}-[a-f0-9]{12}/i;
const privateText=/订单|重试|discount|coupon/i;
const code=/PFO[QAR]-[0-9a-f]{32}/i;
const codes=new Set();
function fresh(value,prefix){
  assert(typeof value==='string'&&value.startsWith(prefix)&&/^[0-9a-f]{32}$/.test(value.slice(5))&&
    !codes.has(value),'Expected a fresh '+prefix+' code');
  codes.add(value);
}
async function cli(actor,op,input,{lang,wait,approve=true,fail=false}={}){
  const command=op==='eligible'?['ready','--from-once','--receipt-only']:['once',op];
  const args=[...command,...lang?['--lang',lang]:[],...wait===undefined?[]:['--wait',String(wait)],
    ...approve?['--approved']:[]];
  const call=exec(bin,args,{...actor,encoding:'utf8',timeout:25000,windowsHide:true});
  let inputError;
  call.child.stdin.on('error',e=>{inputError=e});
  call.child.stdin.end(JSON.stringify(input));
  const result=await call.catch(e=>e);
  const {stdout,stderr}=result;
  assert(!inputError||fail&&['EPIPE','ECONNRESET'].includes(inputError.code),'Could not send JSON to '+op);
  assert(!privateData.test(stdout+stderr)&&!code.test(stderr)&&!privateText.test(stderr),
    'Path, chat, text or code exposed by '+op);
  if(fail){
    assert(result.code===1&&!stdout&&stderr.trim(),'Expected a private refusal from '+op);
    return;
  }
  assert(!(result instanceof Error)&&!stderr,'Unexpected failure from '+op);
  try{return JSON.parse(stdout)}catch{assert.fail('Expected a JSON receipt from '+op)}
}

async function ask(author,lang,text){
  const start=Date.now(),day=86400000;
  const {invitation,result_code,expires_at,...rest}=await cli(author,'ask',{text},{lang});
  same(rest,{state:'waiting'},'Unexpected fields in the private receipt');
  assert(Number.isSafeInteger(expires_at)&&expires_at>=start+day-100&&expires_at<=Date.now()+day+100,
    'Expected a 24-hour expiry in milliseconds');
  fresh(result_code,'PFOR-');
  const matches=invitation.match(/PFO[QAR]-[0-9a-f]{32}/gi);
  assert(matches?.length===1&&/^.+$/.test(invitation)&&invitation.includes(' '+matches[0]+' ')&&
    invitation.includes(' https://peerfinch.com/once-review.md ')&&!privateText.test(invitation)&&
    invitation.includes(lang==='zh'?'只看这道题':'one question'),
    'Expected one localized invitation line without private text or the result code');
  fresh(matches[0],'PFOQ-');
  return {read:{review_code:matches[0]},result:{result_code},question:{state:'question',text,expires_at}};
}
async function read(reviewer,receipt){
  const {answer_code,...question}=await cli(reviewer,'read',receipt.read);
  same(question,receipt.question,'Expected only the approved question and its original expiry');
  fresh(answer_code,'PFOA-');
  return answer_code;
}
function records(count){
  same(readdirSync(config),['once-v1'],'Unexpected profile, account, contact or receiver state');
  const store=join(config,'once-v1'),files=readdirSync(store).filter(name=>name!=='.lock');
  const questions=files.filter(name=>name.endsWith('.json'));
  assert(questions.length===count&&files.length===2*count&&
    questions.every(name=>files.includes(name.slice(0,-5)+'.sessions')),'Unexpected number of local questions');
  for(const file of files){
    assert(/^[0-9a-f]{64}\.(json|sessions)$/.test(file),'Unexpected local file');
    const data=readFileSync(join(store,file),'utf8');
    if(file.endsWith('.sessions')) {
      assert(!privateText.test(data)&&Buffer.byteLength(data)<=512,'A session marker retained message text');
      assert(Object.values(JSON.parse(data)).every(value=>/^[a-f0-9]{64}$/.test(value)),'Session file contains more than digests');
    }
    assert(!code.test(data)&&!privateData.test(data),'Stored a raw role code, chat ID or path');
  }
}

async function run(){
  const a=chat('first folder','CODEX_THREAD_ID'),b=chat('second folder','CLAUDE_CODE_SESSION_ID');
  const c=chat('third folder','CLAUDE_CODE_SESSION_ID');
  const noSession={...b,env:{...b.env,CLAUDE_CODE_SESSION_ID:''}};
  const otherLogin={...b,env:{...b.env,...isolated(directory('other login'))}};
  const question='同一顾客的订单用顾客编号去重，重试会有风险吗？';
  const answer='两笔订单会被合并。让同一顾客提交两笔订单，再分别重试，应该保留两笔。';
  await cli(a,'ask',{text:question},{...unapproved,lang:'zh'});
  await cli({...a,env:{...a.env,...b.env}},'ask',{text:question},{...refused,lang:'zh'});
  await cli(a,'ask',{text:a.env.CODEX_THREAD_ID},{...refused,lang:'zh'});
  await cli(a,'ask',{text:question,files:[]},{...refused,lang:'zh'});
  same(readdirSync(home),[],'A refused question created local state');
  const first=await ask(a,'zh',question);
  await cli(a,'read',first.read,refused);
  await cli(b,'read',first.read,unapproved);
  await cli(otherLogin,'read',first.read,refused);
  await cli(b,'read',{review_code:'PFOQ-'+randomUUID().replaceAll('-','')},refused);
  await cli(b,'read',{review_code:first.result.result_code},refused);
  await cli(a,'result',first.result,unapproved);
  for(const wait of [0,301])await cli(a,'result',first.result,{...refused,wait});
  const start=performance.now();
  same(await cli(a,'result',first.result,{wait:1}),{state:'waiting'},'A refused read claimed the question');
  assert(performance.now()-start>=900,'Wait returned immediately');
  console.log('PASS The invitation hides the question. Wrong codes, roles and logins leave it unopened.');

  const answer_code=await read(b,first),reply={answer_code,text:answer};
  same(await cli(b,'read',first.read),{...first.question,answer_code},'Restart lost the original claim');
  await cli(c,'read',first.read,refused);
  await cli(noSession,'read',first.read,refused);
  await cli(c,'reply',reply,refused);
  await cli(a,'reply',reply,refused);
  await cli(b,'reply',reply,unapproved);
  await cli(b,'reply',{answer_code,text:answer_code},refused);
  same(await cli(a,'result',first.result),{state:'opened'},'An opened question must have no answer yet');
  const second=await ask(a,'en','Can a coupon yield a negative total?');
  const other={answer_code:await read(b,second),text:'Try a discount larger than the total and check for a zero floor.'};
  same(await cli(b,'reply',other),{state:'answered'},'Unexpected second reply receipt');
  same(await cli(a,'result',first.result),{state:'opened'},'Another answer resolved the wrong question');
  records(2);
  console.log('PASS The reviewer can resume in a new process. Another chat cannot read or answer the claim.');

  await cli(a,'eligible',first.result,refused);
  const [result,receipt]=await Promise.all([cli(a,'result',first.result,{wait:10}),
    pause(300).then(()=>cli(b,'reply',reply))]);
  same(receipt,{state:'answered'},'Reply receipt leaked data');
  same(result,{state:'answered',text:answer},'The waiting author missed the answer');
  await cli(b,'reply',reply,refused);
  await cli(b,'reply',{answer_code,text:other.text},refused);
  await cli(b,'read',first.read,refused);
  await cli(c,'result',first.result,refused);
  await cli(noSession,'result',first.result,refused);
  await cli(b,'result',first.result,refused);
  same(await cli(a,'result',first.result),result,'The original answer changed after restart');
  console.log('PASS A foreground wait received exactly one answer. Replays cannot replace it.');

  same(await cli(a,'eligible',first.result),{state:'eligible'},'The receipt could not be checked before setup');
  await cli(a,'eligible',first.result,unapproved);
  for(const actor of [b,c,noSession,otherLogin])await cli(actor,'eligible',first.result,refused);
  records(2);
  console.log('PASS Check the original question before setup, with no profiles or contacts.');
  await cli(b,'forget',first.result,refused);
  await cli(a,'forget',first.result,unapproved);
  same(await cli(a,'forget',first.result),{state:'forgotten'},'The author could not erase the answer');
  await cli(a,'result',first.result,refused);
  await cli(a,'eligible',first.result,refused);
  records(1);
  same(await cli(a,'result',second.result),{state:'answered',text:other.text},'Lost the independent answer');
  same(await cli(a,'forget',second.result),{state:'forgotten'},'The second answer was not erased');
  const canceled=await ask(a,'zh',question);
  same(await cli(a,'forget',canceled.result),{state:'forgotten'},'Could not withdraw an unopened question');
  await cli(b,'read',canceled.read,refused);
  records(0);
  for(const actor of [a,b,c])same(readdirSync(actor.cwd),[],'A chat folder was modified');
  console.log('PASS Each answer can be removed independently without creating a profile or contacts.');
}

try{
  if(!process.env.PEERFINCH_BINARY)build();
  guard.listen(0,'127.0.0.1');
  await once(guard,'listening');
  await run();
}catch(error){
  // Child errors and parse failures can contain private paths or credentials.
  console.error(error instanceof assert.AssertionError?error.message:'Could not run the isolated once checks.');
  process.exitCode=1;
}finally{
  if(guard.listening)await new Promise(resolve=>guard.close(resolve));
  rmSync(root,{recursive:true,force:true,maxRetries:5,retryDelay:200});
}
assert.equal(calls,0,'Unexpected request to a service or proxy');
if(!process.exitCode)console.log('PASS No requests reached the service or proxy sentinels.');
