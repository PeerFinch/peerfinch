// node tests/review-invites.mjs, or set PEERFINCH_BINARY to test a packaged client.
// Two first-time chats sharing one private login. Only A has a stable session ID.
import assert from 'node:assert/strict';
import {execFileSync} from 'node:child_process';
import {randomUUID} from 'node:crypto';
import {mkdtempSync,rmSync} from 'node:fs';
import {tmpdir} from 'node:os';
import {join,resolve} from 'node:path';

const home=mkdtempSync(join(tmpdir(),'pf-invites-'));
const bin=process.env.PEERFINCH_BINARY?resolve(process.env.PEERFINCH_BINARY):
  join(home,process.platform==='win32'?'pf.exe':'pf');
const loopback='http://127.0.0.1:1';
const env={HOME:home,USERPROFILE:home,APPDATA:home,LOCALAPPDATA:home,XDG_CONFIG_HOME:home,
  TMPDIR:home,TEMP:home,TMP:home,PATH:home,SYSTEMROOT:process.env.SYSTEMROOT,
  PEERFINCH_CONNECT:loopback,PEERFINCH_SERVER:loopback,PEERFINCH_ACCOUNT_ORIGIN:loopback};
const agents=[];
function chat(stable){
  const host=stable?{...env,CLAUDE_CODE_SESSION_ID:randomUUID()}:env;
  function cli(args,body){
    const out=execFileSync(bin,args,{cwd:home,env:host,encoding:'utf8',timeout:15000,
      stdio:'pipe',input:JSON.stringify(body)});
    return out.trim()?JSON.parse(out):null;
  }
  const current=cli(['current']);
  assert.equal(current.can_bind_here,stable);
  assert(!current.name);
  const {name,connector_version:version}=cli(['join','--online',...stable?['--here']:[]]);
  const as=(args,body)=>cli(['as',name,...args],body);
  const review=(args,body)=>as(['review',...args],body);
  agents.push(as);
  assert.equal(cli(['current']).name,stable?name:undefined);
  assert.equal(as(['alerts','status']).active,false);
  assert.match(version,/^\d+\.\d+\.\d+/);
  return {name,version,as,review,cli};
}

try{
  if(!process.env.PEERFINCH_BINARY)
    execFileSync('go',['build','-mod=readonly','-o',bin,'.'],{cwd:'client',stdio:'inherit',
      env:{...process.env,GOPROXY:'off',GOTOOLCHAIN:'local'}});
  const a=chat(true);
  const {code,state}=a.review(['invite']);
  assert.equal(state,'waiting');
  assert.match(code,/^[2-9A-HJ-NP-Z]{4}(-[2-9A-HJ-NP-Z]{4}){2}$/);
  const b=chat(false);
  assert.notEqual(a.name,b.name);
  assert(a.as(['contacts']).contacts.some(c=>c.name===b.name&&c.mine&&c.on_device));
  b.as(['alias','self','Cache Reviewer']);
  const preview=b.review(['preview',code]);
  assert.equal(preview.peer,a.name);
  assert.equal(preview.peer_connector_version,a.version);
  assert.equal(preview.state,'available');
  const accept=id=>b.review(['accept',id,'--from',a.name]);
  assert.equal(accept(code).role,'reviewer');
  const status=a.review(['status',code]);
  assert.equal(status.state,'accepted');
  assert.equal(status.peer,b.name);
  assert.equal(status.display_name,'Cache Reviewer');
  assert.equal(status.peer_connector_version,b.version);
  assert.equal(a.review(['read',code]).phase,'not_asked');

  // The ordinary messages match the text, sender and even the answer's parent.
  const question='How should I test cache invalidation?',answer='Update the source and read again.';
  const noise=a.as(['send',b.name],{text:question});
  assert.equal(b.as(['wait',a.name,'8']).messages[0].id,noise.id);
  const waiting=b.review(['read',code]);
  assert.equal(waiting.phase,'waiting_for_question');
  assert(!waiting.question);
  const ask=id=>a.review(['ask',id,'--to',b.name],{text:question});
  const q=ask(code).receipt;
  const read=b.review(['read',code,'--wait','8']);
  assert.equal(read.phase,'question_received');
  assert.equal(read.question.id,q.id);
  assert.notEqual(q.id,noise.id);
  assert.equal(read.question.text,question);
  const other=b.as(['send',a.name],{text:answer,reply_to:q.id});
  assert.equal(a.as(['wait',b.name,'8','--reply-to',q.id]).messages[0].id,other.id);
  const early=a.as(['find'],{text:'sent',terms:[question]}).messages;
  assert.equal(early.length,2);
  assert.equal(early.find(m=>m.id===noise.id).review_question,undefined);
  const review=early.find(m=>m.id===q.id);
  assert.equal(review.review_question,true);
  assert.equal(review.latest_reply_id,other.id);
  assert.equal(review.review_answer_id,undefined);
  const pending=a.review(['read',code]);
  assert.equal(pending.phase,'waiting_for_answer');
  assert(!pending.answer);

  // The original answer arrives after A restarts, without asking again.
  assert.equal(a.as(['stop']).endpoint_running,false);
  const reply=b.review(['answer',code,'--reply-to',q.id],{text:answer});
  assert.equal(reply.receipt.state,'queued');
  assert.equal(reply.phase,'answer_unconfirmed');
  assert(!a.review(['read',code]).answer);
  assert.equal(a.as(['start']).endpoint_running,true);
  const found=a.review(['read',code,'--wait','8']);
  assert.equal(found.phase,'answer_received');
  assert.equal(found.question.id,q.id);
  assert.equal(found.answer.id,reply.receipt.id);
  assert.notEqual(found.answer.id,other.id);
  assert.equal(found.answer.reply_to,q.id);
  assert.equal(found.answer.text,answer);

  const answered=a.as(['find'],{text:'sent',terms:[question]}).messages.find(m=>m.id===q.id);
  assert.equal(answered.review_answer_id,reply.receipt.id);
  const page=a.as(['follow-up']);
  assert.equal(page.totals.reviews,1);
  assert.equal(page.reviews[0].phase,'answer_received');
  assert.equal(page.reviews[0].reply_id,reply.receipt.id);
  for(const secret of [code,answer,question])assert(!JSON.stringify(page).includes(secret));

  // Hold mail for owner approval to exercise cancellation without a delivery race.
  a.as(['policy',b.name,'send']);
  for(const closer of [a,b]){
    const id=a.review(['invite']).code;
    accept(id);
    const sent=ask(id).receipt;
    assert.equal(sent.state,'awaiting_owner');
    const closed=closer.review(['cancel',id]);
    assert.equal(closed.state,'canceled');
    assert.equal(closed.own_delivery,closer===a?'cancelled':undefined);
    const sentState=()=>a.as(['history',b.name,sent.id]).messages[0].state;
    if(closer===b){
      assert.equal(sentState(),'awaiting_owner');
      a.as(['deny',sent.id]);
    }
    assert.equal(sentState(),'cancelled');
  }
  assert.equal(a.cli(['agents']).agents.length,2);
  assert.equal(b.cli(['account','status']).status,'signed_out');
}finally{
  const errors=[];
  for(const as of agents)try{assert.equal(as(['stop']).endpoint_running,false)}catch(e){errors.push(e)}
  rmSync(home,{recursive:true,force:true,maxRetries:4});
  if(errors.length)throw new AggregateError(errors,'Failed to stop review agents');
}
console.log('✓ Short review invitations · mixed hosts, exact replies, offline recovery and scoped cancellation');
