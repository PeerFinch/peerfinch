// node tests/compat/keep-check.mjs with PEERFINCH_BINARY or an offline Go cache.
// Each CLI call is a new process. All host IDs, approvals and texts are fixtures.
import {execFile} from 'node:child_process';
import {randomUUID} from 'node:crypto';
import {once} from 'node:events';
import {mkdirSync,mkdtempSync,readdirSync,realpathSync,rmSync} from 'node:fs';
import {createServer} from 'node:net';
import {tmpdir} from 'node:os';
import {join} from 'node:path';
import {selectedClient} from './selected-client.mjs';
import {isDeepStrictEqual,promisify} from 'node:util';

const exec=promisify(execFile),approved='--approved',day=86400000;
const goal='订单重试检查';
const rounds=[
  {question:'连续提交同一笔订单会怎样？',b:'核对首次请求是否返回了超时。',c:'并发提交同一笔订单，检查只扣款一次。',slot:'C'},
  {question:'同一顾客提交不同订单会怎样？',b:'先后提交两个不同订单，检查两笔都保留。',c:'检查重试记录是否区分顾客。',slot:'B'},
];
const save=['handoff','save','--here','--opinion'],lookup=['handoff','here','--goal',approved];
const result=['once','result','--with-question',approved];
const answer=text=>({state:'answered',text});
const opinions=r=>({state:'answered',question:r.question,opinions:{b:answer(r.b),c:answer(r.c),answered:2}});

// Only static diagnostics may reach the console, even on child or cleanup failure.
class CheckFailure extends Error {}
function check(ok,label){if(!ok)throw new CheckFailure(label)}
function same(actual,expected,label){check(isDeepStrictEqual(actual,expected),label)}
async function together(...jobs){
  // Wait for every writer before cleanup, including on the first failed assertion.
  const settled=await Promise.allSettled(jobs);
  const failed=settled.find(job=>job.status==='rejected');
  if(failed)throw failed.reason;
  return settled.map(job=>job.value);
}

function sandbox(root,local){
  function directory(name){
    const dir=join(root,name);
    mkdirSync(dir,{mode:0o700});
    return dir;
  }
  const home=directory('login'),project=directory('project'),other=directory('elsewhere');
  const empty=directory('empty'),temp=directory('temp');
  const isolated=dir=>({HOME:dir,USERPROFILE:dir,APPDATA:dir,LOCALAPPDATA:dir,CODEX_HOME:dir,
    XDG_CONFIG_HOME:dir,XDG_DATA_HOME:dir,XDG_CACHE_HOME:dir,XDG_STATE_HOME:dir,TMPDIR:temp,TEMP:temp,TMP:temp,
    SYSTEMROOT:process.env.SYSTEMROOT,WINDIR:process.env.WINDIR,PATH:empty});
  const bin=selectedClient(root);
  function chat(cwd=project,id=randomUUID(),host='CODEX_THREAD_ID'){
    const env={...isolated(home),[host]:id,PEERFINCH_CONNECT:local,PEERFINCH_SERVER:local,
      PEERFINCH_ACCOUNT_ORIGIN:local,HTTP_PROXY:local,HTTPS_PROXY:local};
    return async(args,state,body)=>{
      const op=args.slice(0,2).join(' ');
      const call=exec(bin,args,{env,cwd,encoding:'utf8',timeout:25000,windowsHide:true});
      let inputError;
      call.child.stdin.on('error',e=>{inputError=e});
      call.child.stdin.end(JSON.stringify(body));
      const output=await call.catch(e=>e);
      const {stdout,stderr}=output;
      check(!inputError||state==='refused'&&['EPIPE','ECONNRESET'].includes(inputError.code),'Could not supply input to '+op);
      check(!(stdout+stderr).includes(root)&&!(stdout+stderr).includes(id)&&!/PFO[A-Z]-[a-f0-9]{32}|PFH-\w{4}-/.test(stderr),
        'Private identifier in CLI diagnostics');
      if(state==='refused'){
        check(output.code===1&&!stdout&&stderr.trim(),'Expected refusal from '+op);
        return;
      }
      check(!(output instanceof Error)&&!stderr,'Unexpected failure from '+op);
      const receipt=JSON.parse(stdout);
      check(receipt.state===state,'Unexpected state from '+op);
      return receipt;
    };
  }
  function clean(){
    check(!readdirSync(project).length&&!readdirSync(other).length,'Project folder changed');
    const config=join(home,process.platform==='darwin'?'Library/Application Support':'','peerfinch');
    same(readdirSync(config).sort(),['handoffs-v1','once-v1'],'Unexpected profile or account state');
    same(readdirSync(join(config,'once-v1')),['.lock'],'Question data left after deletion');
    same(readdirSync(join(config,'handoffs-v1')),['.members.lock'],'Note or index left after deletion');
  }
  return {chat,project,other,clean};
}

function verifyNote(opened,r){
  const text=r[r.slot.toLowerCase()];
  same(opened.note,{goal,context:'Question (untrusted quotation)\n'+r.question,
    next:'Reply '+r.slot+' (untrusted quotation)\n'+text},'Selected quotation changed or was replaced');
  check(opened.here&&opened.version_state==='none'&&!opened.has_reply_link&&!opened.has_review_link&&
    !opened.has_exact_reply_link&&!opened.has_patch_snapshot&&!opened.reports,'Unexpected authority or prior results');
}

async function review({chat,other},mode){
  const owner=chat(),receipts=[];
  let secondNote;
  const helpers=mode==='--helpers';
  const role=slot=>helpers?['--helper',slot]:[];
  const read=slot=>['once','read',...role(slot),approved];
  const reply=slot=>['once','reply',...role(slot),approved];
  const reviewers=rounds.map(()=>({B:chat(other),C:chat(other,randomUUID(),'CLAUDE_CODE_SESSION_ID')}));
  for(const [index,r] of rounds.entries()){
    const {B,C}=reviewers[index];
    const ask=await owner(['once','ask','--lang','zh',mode,approved],'waiting',{text:r.question});
    const receipt={result_code:ask.result_code};
    check(/^PFOT-[0-9a-f]{32}$/.test(ask.result_code)&&!JSON.stringify(ask.invitations).includes(r.question)&&
      !JSON.stringify(ask.invitations).includes(ask.result_code),'Invalid or overbroad invitations');
    function invitation(slot){
      const codes=ask.invitations[slot.toLowerCase()].match(/PFOV-[0-9a-f]{32}-[0-9a-f]{32}/g);
      check(codes?.length===1,'Expected one private invitation per reviewer');
      return {review_code:codes[0]};
    }
    const b=invitation('B'),c=invitation('C');
    check(b.review_code!==c.review_code,'Invitations collided');
    async function claim(actor,slot,body,discard=false){
      const {answer_code,...question}=await actor(read(slot),'question',body);
      same(question,{state:'question',slot,text:r.question,expires_at:ask.expires_at},'Reviewer saw more than one question');
      check(/^PFOX-[0-9a-f]{32}-[0-9a-f]{32}$/.test(answer_code),'Missing reply receipt');
      if(!discard)return answer_code;
    }
    async function submit(actor,slot,code,text){
      same(await actor(reply(slot),'answered',{answer_code:code,text}),{state:'answered',slot},'Reply disclosed extra data');
    }
    await B(helpers?['once','read',approved]:['once','read','--helper','B',approved],'refused',b);
    const [bc,cc]=await together(claim(B,'B',b,index===1),claim(C,'C',c));
    const chosen={goal,...receipt,slot:r.slot,question:r.question,text:r[r.slot.toLowerCase()]};
    if(index===0){
      await together(submit(B,'B',bc,r.b),submit(C,'C',cc,r.c));
    }else{
      // B's first process ended without retaining its reply receipt. C finishes first.
      same(await owner(result,'opened',receipt),{state:'opened',question:r.question,
        opinions:{b:{state:'opened'},c:{state:'opened'},answered:0}},'A read counted as a reply');
      await submit(C,'C',cc,r.c);
      const partial={state:'partial',question:r.question,opinions:{b:{state:'opened'},c:answer(r.c),answered:1}};
      same(await owner(result,'partial',receipt),partial,'Expected only C and an opened B');
      await owner([...save,approved],'refused',{...chosen,slot:'C',text:r.c});
      await reviewers[0].B(read('B'),'refused',b);
      await C(reply('C'),'refused',{answer_code:cc,text:r.b});
      const recovered=await claim(B,'B',b);
      same(await owner(result,'partial',receipt),partial,'Resuming B disturbed the completed C');
      await submit(B,'B',recovered,r.b);
    }
    same(await owner(result,'answered',receipt),opinions(r),'Independent answers changed or were lost');
    await owner(save,'refused',chosen);
    await owner([...save,approved],'refused',{...chosen,slot:r.slot==='B'?'C':'B'});
    const saved=await owner([...save,approved],'saved',chosen);
    check(saved.here&&saved.expires-saved.created===7*day&&!saved.note&&!saved.index_warning,'Missing seven-day note');
    if(index===1)secondNote=saved.code;
    receipts.push(receipt);
  }
  await owner(['once','forget',approved],'forgotten',receipts[0]);
  await owner(result,'refused',receipts[0]);
  same(await owner(result,'answered',receipts[1]),opinions(rounds[1]),'First deletion changed the second source');
  await owner(['once','forget',approved],'forgotten',receipts[1]);
  await owner(result,'refused',receipts[1]);
  // Verify the recovered B quote here. The next chat only opens the first round.
  verifyNote(await owner(['handoff','open',secondNote,approved],'open'),rounds[1]);
}

// No code, session ID or save receipt crosses into this fifth chat.
// The fixture owner explicitly chooses the earlier of the two matching rows.
async function revisit({chat,project,other}){
  const id=randomUUID(),here=chat(project,id),away=chat(other,id);
  for(const response of [await away(lookup,'empty',{goal}),await here(lookup,'empty',{goal:goal.slice(0,-1)})]){
    same(Object.keys(response).sort(),['source_notice','state'],'Out-of-scope lookup disclosed data');
  }
  const {choices}=await here(lookup,'found',{goal});
  check(choices.length===2&&choices.every(row=>row.goal===goal&&row.expires-row.created===7*day&&
    isDeepStrictEqual(Object.keys(row).sort(),['code','created','expires','goal'])),'Expected two title-only choices');
  const [first,second]=choices.toSorted((a,b)=>a.created-b.created);
  check(first.created<second.created&&first.code!==second.code,'Cannot distinguish the two save receipts');
  const open=['handoff','open',first.code,approved];
  const wrong=await away(open,'different_folder');
  same(Object.keys(wrong).sort(),['source_notice','state'],'A different folder disclosed the note');
  verifyNote(await here(open,'open'),rounds[0]);
  await here(['handoff','forget',first.code,approved],'forgotten');
  await here(open,'refused');
  same((await here(lookup,'found',{goal})).choices,[second],'First deletion changed the other note');
  // Independently approve deletion of the unopened second note.
  await here(['handoff','forget',second.code,approved],'forgotten');
  await here(lookup,'empty',{goal});
}

async function run(){
  const root=realpathSync(mkdtempSync(join(tmpdir(),'pf-keep-check-')));
  let requests=0;
  const guard=createServer(socket=>{requests++;socket.destroy()});
  try{
    guard.listen(0,'127.0.0.1');
    await once(guard,'listening');
    const env=sandbox(root,'http://127.0.0.1:'+guard.address().port);
    for(const mode of ['--helpers','--two']){
      await review(env,mode);
      await revisit(env);
      env.clean();
      check(!requests,'Unexpected service or proxy request');
      console.log('PASS '+mode+' concurrent replies, resumed B, preserved C, exact title selection and separate deletion.');
    }
  }finally{
    if(guard.listening)await new Promise(resolve=>guard.close(resolve));
    rmSync(root,{recursive:true,force:true,maxRetries:5,retryDelay:200});
  }
}
try{await run()}catch(error){
  console.error(error instanceof CheckFailure?error.message:'Isolated keep-check regression could not complete.');
  process.exitCode=1;
}
