// node tests/compat/decision.mjs with PEERFINCH_BINARY or an offline Go cache.
// Scripted chats and approvals, synthetic daily cohorts, real CLI processes.
// No clock changes. The fixture computes the rates and supplies all prose.
import assert from 'node:assert/strict';
import {execFile,execFileSync} from 'node:child_process';
import {randomUUID} from 'node:crypto';
import {once} from 'node:events';
import {mkdirSync,mkdtempSync,readdirSync,realpathSync,rmSync} from 'node:fs';
import {createServer} from 'node:net';
import {homedir,tmpdir} from 'node:os';
import {delimiter,join,resolve} from 'node:path';
import {fileURLToPath} from 'node:url';
import {isDeepStrictEqual,promisify} from 'node:util';

const root=realpathSync(mkdtempSync(join(tmpdir(),'pf-decision-')));
function directory(name){
  const dir=join(root,name);
  mkdirSync(dir,{mode:0o700});
  return dir;
}
const home=directory('login'),project=directory('private project'),other=directory('review');
const empty=directory('empty'),temp=directory('temp');
const isolated=dir=>({HOME:dir,USERPROFILE:dir,APPDATA:dir,LOCALAPPDATA:dir,CODEX_HOME:dir,
  XDG_CONFIG_HOME:dir,XDG_DATA_HOME:dir,XDG_CACHE_HOME:dir,XDG_STATE_HOME:dir,TMPDIR:temp,TEMP:temp,TMP:temp,
  SYSTEMROOT:process.env.SYSTEMROOT,WINDIR:process.env.WINDIR,PATH:empty});
const bin=process.env.PEERFINCH_BINARY?resolve(process.env.PEERFINCH_BINARY):
  join(root,process.platform==='win32'?'client.exe':'client');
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
const exec=promisify(execFile),approved='--approved';
function chat(cwd,host='CODEX_THREAD_ID',id=randomUUID()){
  const local='http://127.0.0.1:'+guard.address().port;
  const env={...isolated(home),[host]:id,PEERFINCH_CONNECT:local,PEERFINCH_SERVER:local,
    PEERFINCH_ACCOUNT_ORIGIN:local,HTTP_PROXY:local,HTTPS_PROXY:local};
  return async (args,state,body)=>{
    const op=args.slice(0,2).join(' ');
    const call=exec(bin,args,{env,cwd,encoding:'utf8',timeout:25000,windowsHide:true});
    let inputError;
    call.child.stdin.on('error',e=>{inputError=e});
    call.child.stdin.end(JSON.stringify(body));
    const result=await call.catch(e=>e);
    const {stdout,stderr}=result;
    if(state==='refused'){
      assert(!inputError||['EPIPE','ECONNRESET'].includes(inputError.code),'Unexpected stdin failure for '+op);
      assert(result.code===1&&!stdout&&stderr.trim(),'Expected refusal from '+op);
      return;
    }
    assert(!inputError&&!(result instanceof Error)&&!stderr,'Unexpected failure from '+op);
    const receipt=JSON.parse(stdout);
    assert(receipt.state===state,'Expected '+state+' from '+op);
    return receipt;
  };
}

// Rows are version A then B. Each device pair is [buyers, visitors].
const goal='Should we drop checkout B?';
const counts=rows=>['desktop','mobile'].map(k=>k+' A '+rows[0][k].join('/')+' and B '+rows[1][k].join('/')).join(', ');
function mobileShare(rows){
  const visitors=device=>rows.reduce((n,row)=>n+row[device][1],0);
  return 100*visitors('mobile')/(visitors('mobile')+visitors('desktop'));
}
function rates(rows,weight){
  const percent=n=>n.toFixed(2)+'%';
  const raw=[],adjusted=[];
  for(const {desktop:[dBuy,dVisits],mobile:[mBuy,mVisits]} of rows){
    raw.push(percent(100*(dBuy+mBuy)/(dVisits+mVisits)));
    adjusted.push(percent(weight*mBuy/mVisits+(100-weight)*dBuy/dVisits));
  }
  return {raw,adjusted};
}

async function review(){
  const a=chat(project),b=chat(other,'CLAUDE_CODE_SESSION_ID');
  const first=[{desktop:[90,100],mobile:[9,100]},{desktop:[19,20],mobile:[20,180]}];
  const weight=mobileShare(first),comparison=rates(first,weight);
  assert.equal(weight,70);
  assert.deepEqual(comparison,{raw:['49.50%','19.50%'],adjusted:['33.30%','36.28%']});
  const sample='Day 1 buyers per visitor, '+counts(first)+'.';
  const text=sample+' Overall A and B converted at '+comparison.raw.join(' and ')+'. '+goal;
  const ask=await a(['once','ask','--lang','en',approved],'waiting',{text});
  const review_code=ask.invitation.match(/PFOQ-[0-9a-f]{32}/)?.[0];
  const question=await b(['once','read',approved],'question',{review_code});
  assert(question.text===text,'The reviewer received a different question');
  const answer='B leads within each device group. Mobile accounts for 90% of B and 50% of A. Check the traffic split.';
  await b(['once','reply',approved],'answered',{answer_code:question.answer_code,text:answer});
  const result={result_code:ask.result_code};
  assert((await a(['once','result',approved],'answered',result)).text===answer,'The review did not reach A');

  const note={goal,context:'Defer the decision. '+sample+' Compare at '+weight+'% mobile and '+(100-weight)+'% desktop.',
    next:'Check whether B still leads within both device groups using fresh daily counts.'};
  await a(['handoff','save','--here'],'refused',note);
  await a(['handoff','here',approved],'empty');
  const saved=await a(['handoff','save','--here',approved],'saved',note);
  assert(saved.here&&!saved.index_warning,'The approved decision was not indexed');
  await a(['once','forget',approved],'forgotten',result);
  await a(['once','result',approved],'refused',result);
  const kept=await a(['handoff','open',saved.code,approved],'open');
  assert(isDeepStrictEqual(kept.note,note),'Deleting the review changed the approved summary');
  console.log('PASS A received the traffic warning, kept the decision and removed the one-off review.');
}

// No result, invitation, note code or chat ID passes from review() to this session.
async function revisit(){
  const id=randomUUID(),c=chat(project,'CODEX_THREAD_ID',id),elsewhere=chat(other,'CODEX_THREAD_ID',id);
  const here=['handoff','here',approved];
  assert(isDeepStrictEqual(await elsewhere(here,'empty'),{state:'empty'}),'Another folder disclosed a title');
  const {choices}=await c(here,'found');
  const matches=choices.filter(row=>row.goal===goal);
  assert(matches.length===1&&matches[0].expires>Date.now(),'Expected one active decision with the selected title');
  const {code,expires}=matches[0],open=['handoff','open',code,approved];
  assert(!(await elsewhere(open,'different_folder')).note,'The other folder disclosed the note');
  const original=await c(open,'open');
  assert(original.here&&original.note.goal===goal&&original.expires===expires,'Wrong project decision');
  const mix=/(\d+)% mobile and (\d+)% desktop/.exec(original.note.context);
  assert(mix&&mix[1]==='70'&&mix[2]==='30','Lost the original device weights');
  const weight=Number(mix[1]);
  const second=[{desktop:[90,100],mobile:[9,100]},{desktop:[94,100],mobile:[6,100]}];
  assert.equal(mobileShare(second),50);
  const {raw,adjusted}=rates(second,weight);
  assert.deepEqual({raw,adjusted},{raw:['49.50%','50.00%'],adjusted:['33.30%','32.40%']});
  console.log('PASS Fresh chat matched folder and title. Day 2 fixture A/B '+raw.join(' / ')+
    ' overall, '+adjusted.join(' / ')+' at '+weight+'% mobile.');

  const summary={done:'B still leads on desktop. It now trails A on mobile and at the original device mix.',
    evidence:'Day 2 buyers per visitor, '+counts(second)+'. Raw A and B '+raw.join(' and ')+
      '. At '+weight+'% mobile, '+adjusted.join(' and ')+'.',
    remaining:'These observations cannot establish a winner.',next:'Randomize within each device group and collect more data.'};
  const body={after:original.revision??0,...summary},report=['handoff','report',code];
  assert(body.after===0&&!original.reports,'Unexpected prior decision history');
  await elsewhere([...report,approved],'refused',body);
  await c(report,'refused',body);
  assert(isDeepStrictEqual(await c(open,'open'),original),'An unapproved report changed the decision');
  const receipt=await c([...report,approved],'reported',body);
  const retry=await c([...report,approved],'already_reported',body);
  assert([receipt,retry].every(r=>r.revision===1&&r.expires===expires&&r.reported_at===receipt.reported_at),
    'A repeated report changed its receipt');
  const final=await c(open,'open');
  assert(final.revision===1&&isDeepStrictEqual(final.reports,[{...summary,revision:1,reported_at:receipt.reported_at}]),
    'Expected exactly one confirmed result');
  await c(['handoff','forget',code,approved],'forgotten');
  await c(here,'empty');
  await c(open,'refused');
  console.log('PASS Unapproved writes blocked. One report after retry from revision 0. Decision removed.');
}

try{
  if(!process.env.PEERFINCH_BINARY)build();
  guard.listen(0,'127.0.0.1');
  await once(guard,'listening');
  await review();
  await revisit();
  assert([project,other].every(dir=>!readdirSync(dir).length),'The CLI wrote to a project folder');
  const config=join(home,process.platform==='darwin'?'Library/Application Support':'','peerfinch');
  assert(isDeepStrictEqual(readdirSync(config).sort(),['handoffs-v1','once-v1']),'Unexpected account or profile state');
  for(const dir of readdirSync(config)){
    assert(readdirSync(join(config,dir)).every(name=>name==='.members.lock'||name==='.lock'),'Local data left after forget');
  }
}catch(error){
  // Child errors and raw JSON may contain private paths or codes.
  console.error(error instanceof assert.AssertionError?error.message:'Could not run the isolated decision checks.');
  process.exitCode=1;
}finally{
  if(guard.listening)await new Promise(resolve=>guard.close(resolve));
  rmSync(root,{recursive:true,force:true,maxRetries:5,retryDelay:200});
}
assert.equal(calls,0,'Unexpected request to a service or proxy');
if(!process.exitCode)console.log('PASS Clean local stores, untouched project folders and no service or proxy requests.');
