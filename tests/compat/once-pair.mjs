// node tests/compat/once-pair.mjs (optional PEERFINCH_BINARY and PEERFINCH_OLD_BINARY).
// Every command is a new process. Only the synthetic chat IDs and private
// login survive. No installed hosts, workspace contents or accounts required.
import assert from 'node:assert/strict';
import {execFile,execFileSync} from 'node:child_process';
import {randomUUID} from 'node:crypto';
import {once} from 'node:events';
import {mkdirSync,mkdtempSync,readdirSync,readFileSync,realpathSync,rmSync,statSync} from 'node:fs';
import {createServer} from 'node:net';
import {homedir,tmpdir} from 'node:os';
import {delimiter,join,resolve} from 'node:path';
import {setTimeout as pause} from 'node:timers/promises';
import {fileURLToPath} from 'node:url';
import {isDeepStrictEqual,promisify} from 'node:util';

const root=realpathSync(mkdtempSync(join(tmpdir(),'pf-once-pair-')));
function directory(name){
  const dir=join(root,name);
  mkdirSync(dir,{mode:0o700});
  return dir;
}
const home=directory('private login'),other=directory('other login'),empty=directory('empty'),temp=directory('temp');
const config=join(home,process.platform==='darwin'?'Library/Application Support':'','peerfinch');
const bin=process.env.PEERFINCH_BINARY?resolve(process.env.PEERFINCH_BINARY):
  join(root,process.platform==='win32'?'client.exe':'client');
const legacy=process.env.PEERFINCH_OLD_BINARY?resolve(process.env.PEERFINCH_OLD_BINARY):bin;
const isolated=dir=>({HOME:dir,USERPROFILE:dir,APPDATA:dir,LOCALAPPDATA:dir,CODEX_HOME:dir,
  XDG_CONFIG_HOME:dir,XDG_DATA_HOME:dir,XDG_CACHE_HOME:dir,XDG_STATE_HOME:dir,TMPDIR:temp,TEMP:temp,TMP:temp,
  SYSTEMROOT:process.env.SYSTEMROOT,WINDIR:process.env.WINDIR,PATH:empty});
function build(){
  const goPath=process.env.GOPATH?.split(delimiter)[0]||join(homedir(),'go');
  const env={...isolated(directory('build')),PATH:process.env.PATH,GOROOT:process.env.GOROOT,
    GOCACHE:process.env.GOCACHE,GOMODCACHE:process.env.GOMODCACHE||join(goPath,'pkg','mod'),
    GOENV:'off',GOWORK:'off',GOTOOLCHAIN:'local',GOPROXY:'off',GONOPROXY:'none',GOSUMDB:'off',GOTELEMETRY:'off',CGO_ENABLED:'0'};
  try{
    execFileSync('go',['build','-buildvcs=false','-mod=readonly','-o',bin,'.'],{
      cwd:fileURLToPath(new URL('../../client/',import.meta.url)),env,stdio:'pipe',windowsHide:true});
  }catch{assert.fail('Offline build failed. Supply a prebuilt client with PEERFINCH_BINARY.')}
}

const codex='CODEX_THREAD_ID',claude='CLAUDE_CODE_SESSION_ID';
let calls=0;
const guard=createServer(socket=>{calls++;socket.destroy()});
const folders=[];
function chat(label,host){
  const local='http://127.0.0.1:'+guard.address().port,cwd=directory(label);
  folders.push(cwd);
  return {cwd,env:{...isolated(home),[host]:randomUUID(),PEERFINCH_CONNECT:local,PEERFINCH_SERVER:local,
    PEERFINCH_ACCOUNT_ORIGIN:local,HTTP_PROXY:local,HTTPS_PROXY:local}};
}
const exec=promisify(execFile);
const denied={fail:true},unapproved={fail:true,approve:false},second={follow:true};
const same=(actual,want,label)=>assert(isDeepStrictEqual(actual,want),label);
const privateData=/pf-once-pair-|[a-f0-9]{8}(-[a-f0-9]{4}){3}-[a-f0-9]{12}/i;
const privateText=/会议室|预约|接档|倒序|零时长/;
const roleCode=/PFO[A-Z0-9]-[0-9a-f]{32}/i;
const codes=new Set();
function fresh(code,prefix){
  const format=prefix==='PFOB-'?/^[0-9a-f]{32}-[0-9a-f]{32}$/:/^[0-9a-f]{32}$/;
  assert(typeof code==='string'&&code.startsWith(prefix)&&format.test(code.slice(prefix.length))
    &&!codes.has(code),'Expected a fresh '+prefix+' role code');
  codes.add(code);
}
async function cli(actor,op,input,{lang,follow=false,withQuestion=false,wait,approve=true,fail=false,race=false,binary=bin}={}){
  const args=['once',op,...lang?['--lang',lang]:[],...follow?['--follow-up']:[],
    ...withQuestion?['--with-question']:[],...wait===undefined?[]:['--wait',String(wait)],...approve?['--approved']:[]];
  const call=exec(binary,args,{...actor,encoding:'utf8',timeout:20000,windowsHide:true});
  let inputError;
  call.child.stdin.on('error',err=>{inputError=err});
  call.child.stdin.end(JSON.stringify(input));
  const result=await call.catch(err=>err);
  const {stdout,stderr}=result;
  assert(!inputError||(fail||race)&&['EPIPE','ECONNRESET'].includes(inputError.code),'Could not write '+op+' input');
  assert(!privateData.test(stdout+stderr)&&!privateText.test(stderr)&&!/[a-f0-9]{32}/i.test(stderr),
    'Private data in '+op+' output');
  if(fail||race&&result.code===1){
    assert(result.code===1&&!stdout&&stderr.trim(),'Expected a private refusal from '+op);
    return;
  }
  assert(!(result instanceof Error)&&!stderr,'Unexpected failure from '+op);
  try{return JSON.parse(stdout)}catch{assert.fail('Invalid JSON receipt from '+op)}
}

const question='会议室已订上午十点到十一点，十一点到十二点也显示冲突。边界怎么定？';
const answer='结束时刻不占用。十一点应能接档，十点五十九分开始的预约仍应被拒绝。';
const followUp='相邻预约已能接档，但系统允许起止都为十点半的零时长预约。查冲突前还要验证什么？';
const finding='先要求结束时间晚于开始。拒绝零时长和倒序预约，再验证空闲时段能订一分钟。';
const waiting={state:'waiting'},opened={state:'opened'},answered={state:'answered'},forgotten={state:'forgotten'};
const firstResult={...answered,text:answer},secondResult={round:2,...answered,text:finding};

async function invite(a,lang='zh',follow=true){
  const start=Date.now(),day=86400000;
  const {invitation,result_code,expires_at,...receipt}=await cli(a,'ask',{text:question},
    {lang,follow,binary:follow?bin:legacy});
  same(receipt,waiting,'Unexpected fields in the private receipt');
  assert(Number.isSafeInteger(expires_at)&&expires_at>=start+day-100&&expires_at<=Date.now()+day+100,
    'Expected the original 24-hour deadline');
  fresh(result_code,'PFOR-');
  const [review_code,...extra]=invitation.match(/PFO[Q2]-[0-9a-f]{32}/g)||[];
  const guide=follow?'once-pair':'once-review';
  assert(/^.+$/.test(invitation)&&invitation.includes('https://peerfinch.com/'+guide+'.md')&&
    !extra.length&&!privateText.test(invitation)&&!/[a-f0-9]{32}/i.test(invitation.replace(review_code,'')),
    'Only the local review code may leave the asking chat');
  if(follow)assert(invitation.includes('60')&&(lang==='zh'?/追问/:/follow-up/i).test(invitation),
    'Missing localized follow-up scope or wait limit');
  fresh(review_code,follow?'PFO2-':'PFOQ-');
  return {paired:follow,review:{review_code},result:{result_code},follow:{result_code,text:followUp},expires_at};
}
function claim(page,pair,next=false){
  const {answer_code,...body}=page;
  same(body,{state:'question',text:next?followUp:question,expires_at:pair.expires_at},
    'The reviewer saw the wrong question, additional data or a longer lease');
  fresh(answer_code,next?'PFOB-':'PFOA-');
  return {answer_code,text:next?finding:answer};
}
function records(count){
  same(readdirSync(config),['once-v1'],'Unexpected account, identity or background state');
  const store=join(config,'once-v1'),files=readdirSync(store).filter(n=>n!=='.lock');
  assert(files.length===count,'Unexpected number of local records');
  for(const file of files){
    assert(/^[a-f0-9]{64}\.json$/.test(file),'Unexpected record name');
    const path=join(store,file),raw=readFileSync(path,'utf8');
    if(process.platform!=='win32')assert(!(statSync(path).mode&0o077),'Shared private record');
    const exposed=[...codes].some(code=>code.slice(5).split('-').some(part=>raw.includes(part)));
    assert(!exposed&&!roleCode.test(raw)&&!privateData.test(raw),'A record stored a raw code, path or session ID');
  }
}
async function during(wait,action){
  const start=performance.now();
  let done=false;
  const [value]=await Promise.all([wait.finally(()=>{done=true}),pause(250).then(()=>{
    assert(!done,'Foreground wait returned before its trigger');
    return action();
  })]);
  assert(performance.now()-start<7000,'Foreground wait did not wake before its eight-second deadline');
  return value;
}
async function firstRound(a,b,pair){
  const receipt=await cli(b,'read',pair.review);
  const reply=claim(receipt,pair);
  same(await cli(b,'read',pair.review),receipt,'A restarted reviewer lost its claim');
  same(await cli(a,'result',pair.result),pair.paired?{round:1,...opened}:opened,'Missing first claim');
  same(await cli(b,'reply',reply),answered,'First answer receipt disclosed data');
  same(await cli(a,'result',pair.result),pair.paired?{round:1,...firstResult}:firstResult,'First answer missing');
  return reply;
}
async function follow(a,pair){
  same(await cli(a,'follow',pair.follow),{...waiting,expires_at:pair.expires_at},
    'Follow-up issued another invitation or extended the deadline');
}
async function forget(a,pair){
  same(await cli(a,'forget',pair.result),forgotten,'Could not remove both rounds');
}

async function run(){
  const a=chat('planner',codex),b=chat('reviewer',claude),c=chat('other reviewer',claude);
  const unbound={...b,env:{...b.env,[claude]:''}},ambiguous={...a,env:{...a.env,...b.env}};
  const wrongLogin={...b,env:{...b.env,...isolated(other)}};
  const options={lang:'zh',follow:true};
  await cli(a,'ask',{text:question},{...options,...unapproved});
  for(const actor of [unbound,ambiguous])await cli(actor,'ask',{text:question},{...options,...denied});
  await cli(a,'ask',{text:question,files:[]},{...options,...denied});
  same(readdirSync(home),[],'Refused questions created state');

  // One invitation crosses the host boundary. Neither a result code nor
  // the first answer code can claim a second question.
  const pair=await invite(a);
  const downgraded={review_code:pair.review.review_code.replace('PFO2-','PFOQ-')};
  await cli(b,'read',downgraded,denied);
  if(legacy!==bin){
    for(const input of [pair.review,downgraded])await cli(b,'read',input,{...denied,binary:legacy});
  }
  for(const actor of [a,unbound,wrongLogin])await cli(actor,'read',pair.review,denied);
  await cli(b,'read',pair.review,unapproved);
  await cli(a,'follow',pair.follow,denied);
  await cli(b,'next',pair.review,denied);
  same(await cli(a,'result',pair.result),{round:1,...waiting},'Refused reads claimed the invitation');
  const old=await firstRound(a,b,pair);
  await cli(b,'next',downgraded,denied);
  same(await cli(b,'next',pair.review),waiting,'A manual check must not consume the wait');
  await cli(a,'result',pair.result,{...second,...denied});
  await cli(a,'follow',pair.follow,unapproved);
  await cli(b,'next',pair.review,{wait:1,...unapproved});
  for(const actor of [b,c,unbound])await cli(actor,'follow',pair.follow,denied);
  const wrongHost={...a,env:{...a.env,[codex]:b.env[claude]}};
  for(const actor of [a,c,unbound,wrongLogin,wrongHost])await cli(actor,'next',pair.review,denied);
  await cli(a,'follow',{...pair.follow,files:[]},denied);
  await cli(a,'follow',{...pair.follow,text:old.answer_code},denied);
  await cli(b,'next',{review_code:pair.result.result_code},denied);
  for(const wait of [0,61])await cli(b,'next',pair.review,{wait,...denied});
  const next=await during(cli(b,'next',pair.review,{wait:8}),()=>follow(a,pair));
  const reply=claim(next,pair,true);
  records(1);

  // Both original sessions restart in different empty folders. A stale
  // first-round reply and a third session cannot answer the follow-up.
  const author={...a,cwd:b.cwd},reviewer={...b,cwd:a.cwd};
  same(await cli(reviewer,'next',pair.review),next,'Restart changed the second claim');
  await cli(reviewer,'next',pair.review,{wait:1,...denied});
  same(await cli(author,'result',pair.result),{round:1,follow_up_state:'opened',...firstResult},'First answer was overwritten');
  same(await cli(author,'result',pair.result,second),{round:2,...opened},'Follow-up reused the first answer');
  await cli(author,'result',pair.result,{...second,...unapproved});
  await cli(author,'follow',pair.follow,denied);
  await cli(reviewer,'reply',old,denied);
  await cli(reviewer,'reply',reply,unapproved);
  for(const actor of [author,c,unbound])await cli(actor,'reply',reply,denied);
  for(const actor of [reviewer,c,unbound])await cli(actor,'result',pair.result,{...second,...denied});
  const got=await during(cli(author,'result',pair.result,{...second,wait:8}),async()=>{
    // Replay the same authorized answer concurrently from two fresh processes.
    const submit=()=>cli(reviewer,'reply',reply,{race:true});
    const attempts=await Promise.all([submit(),submit()]);
    same(attempts.filter(v=>v!==undefined),[answered],'Exactly one reply must commit');
  });
  same(got,secondResult,'Foreground wait missed the follow-up answer');
  await cli(b,'reply',reply,denied);
  await cli(b,'reply',{...reply,text:answer},denied);
  await cli(b,'next',pair.review,denied);
  await cli(a,'follow',{...pair.follow,text:question},denied);
  await cli(b,'forget',pair.result,denied);
  same(await cli(a,'result',pair.result),{round:1,follow_up_state:'answered',...firstResult},'Lost first result after follow-up');
  same(await cli(a,'result',pair.result,second),secondResult,'A replay changed the second answer');
  // In two rounds the same private receipt must retrieve the selected question.
  const both={withQuestion:true};
  same(await cli(a,'result',pair.result,both),{round:1,follow_up_state:'answered',question,...firstResult},
    'Could not match the first question to its answer');
  same(await cli(a,'result',pair.result,{...both,...second}),{...secondResult,question:followUp},
    'Could not match the follow-up to its answer');
  for(const actor of [b,c,unbound,wrongHost,wrongLogin]) {
    await cli(actor,'result',pair.result,{...both,...denied});
    await cli(actor,'result',pair.result,{...both,...second,...denied});
  }
  await cli(a,'result',pair.result,{...both,...unapproved});
  await forget(a,pair);
  await cli(a,'result',pair.result,{...both,...denied});
  for(const opt of [denied,{...denied,...second}])await cli(a,'result',pair.result,opt);
  await cli(b,'next',pair.review,denied);
  records(0);

  // Two independent sessions in the same host can resume after a timeout.
  // A single wait never grants a second wait or consumes a future question.
  const resumed=await invite(b,'en');
  await firstRound(b,c,resumed);
  const start=performance.now();
  same(await cli(c,'next',resumed.review,{wait:1}),waiting,'Timeout disclosed unrelated data');
  assert(performance.now()-start>=900,'The wait did not honor its timeout');
  await cli(c,'next',resumed.review,{wait:1,...denied});
  await follow(b,resumed);
  same(await cli(b,'result',resumed.result),{round:1,follow_up_state:'waiting',...firstResult},'Original result hid a pending second question');
  same(await cli(b,'result',resumed.result,second),{round:2,...waiting},'Early follow-up already opened');
  const again=claim(await cli(c,'next',resumed.review),resumed,true);
  same(await cli(c,'reply',again),answered,'Manual pickup failed after timeout');
  same(await cli(b,'result',resumed.result,second),secondResult,'Same-host follow-up missing');
  await forget(b,resumed);

  const plain=await invite(a,'en',false);
  const upgraded={review_code:plain.review.review_code.replace('PFOQ-','PFO2-')};
  await cli(b,'read',upgraded,denied);
  await firstRound(a,b,plain);
  await cli(a,'follow',plain.follow,denied);
  await cli(b,'next',plain.review,denied);
  await cli(b,'next',upgraded,denied);
  await cli(a,'result',plain.result,{...second,...denied});
  same(await cli(a,'result',plain.result),firstResult,'Legacy invitation changed');
  same(await cli(a,'result',plain.result,both),{...firstResult,question},'Original one-question receipt lost');
  await forget(a,plain);

  // Revoke while B waits for a question, and while A waits for its answer.
  const left=await invite(a),right=await invite(b);
  await firstRound(a,b,left);
  await firstRound(b,a,right);
  await follow(b,right);
  records(2);
  await Promise.all([
    during(cli(b,'next',left.review,{wait:8,...denied}),()=>forget(a,left)),
    during(cli(b,'result',right.result,{...second,wait:8,...denied}),()=>forget(b,right)),
  ]);
  await cli(a,'next',right.review,denied);
  await cli(a,'follow',left.follow,denied);
  records(0);
  for(const dir of [...folders,other,empty])same(readdirSync(dir),[],'Created unrelated chat or project state');
}

try{
  if(!process.env.PEERFINCH_BINARY)build();
  guard.listen(0,'127.0.0.1');
  await once(guard,'listening');
  await run();
  assert.equal(calls,0,'Unexpected call to a service or proxy');
}catch(err){
  // A child error, parser or assertion diff could otherwise include role codes.
  console.error(err instanceof assert.AssertionError?err.message:'Isolated once-pair check failed.');
  process.exitCode=1;
}finally{
  if(guard.listening)await new Promise(resolve=>guard.close(resolve));
  rmSync(root,{recursive:true,force:true,maxRetries:5,retryDelay:200});
}
if(!process.exitCode)console.log('PASS One invitation, two approved questions, original chats, replay protection and revocation.');
