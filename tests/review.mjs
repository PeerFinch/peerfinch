// The two-chat review in public/start.md. Only the text is scripted.
// Both endpoints run locally with no account, notification adapter or model.
import assert from 'node:assert/strict';
import {execFileSync} from 'node:child_process';
import {randomBytes} from 'node:crypto';
import {mkdirSync,mkdtempSync,rmSync} from 'node:fs';
import {tmpdir} from 'node:os';
import {join,resolve} from 'node:path';

const base=mkdtempSync(join(tmpdir(),'pf-review-'));
const home=join(base,'home');
const bin=process.env.PEERFINCH_BINARY?resolve(process.env.PEERFINCH_BINARY):
  join(base,process.platform==='win32'?'peerfinch.exe':'peerfinch');
const env={HOME:home,USERPROFILE:home,APPDATA:home,XDG_CONFIG_HOME:home,TMPDIR:home,
  PATH:base,SYSTEMROOT:process.env.SYSTEMROOT,PEERFINCH_CONNECT:'http://127.0.0.1:1',
  PEERFINCH_ACCOUNT_ORIGIN:'http://127.0.0.1:1'};
const active=new Set();
function cli(args,body){
  return JSON.parse(execFileSync(bin,args,{cwd:home,env,encoding:'utf8',timeout:10000,
    stdio:'pipe',input:body&&JSON.stringify(body)}));
}
function meet(code,side,existing){
  const m=cli(['meet',code,side,'--online',...existing?['--as',existing]:[]]);
  active.add(m.self);
  if(existing)assert.equal(m.self,existing);
  return m;
}
const history=({self,peer})=>cli(['as',self,'history',peer]).messages;
const wait=({self,peer},cursor,seconds=5)=>
  cli(['as',self,'wait',peer,String(seconds),...cursor?[cursor]:[]]).messages;
const linked=({self,peer},id,seconds=5)=>
  cli(['as',self,'wait',peer,String(seconds),'--reply-to',id]).messages;
const replyTo=(text,id)=>text+'\n[review:'+id+']';
const questionId=message=>message.text.match(/\n\[review:([0-9a-f]{32})\]$/)?.[1];
function send(sender,recipient,text,cursor,parent){
  const sent=cli(['as',sender.self,'send',recipient.self],{text,reply_to:parent});
  const messages=parent?linked(recipient,parent):wait(recipient,cursor);
  assert.equal(messages.length,1);
  const [received]=messages;
  assert.equal(received.from,sender.self);
  assert.equal(received.id,sent.id);
  assert.equal(received.text,text);
  assert.equal(received.state,'received');
  assert.equal(received.route,'local');
  assert(!received.files?.length);
  const outgoing=history(sender).find(m=>m.id===sent.id);
  assert.equal(outgoing?.state,'delivered');
  if(received.direct_replies || parent){
    assert.equal(outgoing.direct_replies,true);
    assert.equal(received.direct_replies,true);
    assert.equal(received.reply_to,parent);
    assert.equal(outgoing.reply_to,parent);
    assert.equal(received.direction,'incoming');
    assert.equal(outgoing.direction,'outgoing');
    assert.equal(received.sender_name,outgoing.sender_name);
  }
  return received.id;
}
function pair(previous){
  const code=randomBytes(16).toString('hex');
  const first=meet(code,'A',previous?.a);
  assert.equal(first.state,'waiting_for_other_agent');
  const b=meet(code,'B',previous?.b), a=meet(code,'A',previous?.a);
  assert.equal(a.self,first.self);
  assert.equal(a.created,first.created);
  assert.equal(a.created,b.created);
  assert.notEqual(a.self,b.self);
  for(const [me,other] of [[a,b],[b,a]]){
    assert.equal(me.state,'ready');
    assert.equal(me.peer,other.self);
    const contact=cli(['as',me.self,'contacts']).contacts.find(c=>c.name===other.self);
    assert(contact?.mine&&contact.on_device&&contact.policy==='free');
    assert.equal(cli(['as',me.self,'alerts','status']).active,false);
  }
  return {a,b,code};
}
function review(question,reply,previous){
  const {a,b}=pair(previous);
  for(const me of [a,b])assert.equal(history(me).length,previous?2:0);
  // On reuse A's cursor is B's previous reply, never A's outgoing question.
  const q=send(a,b,question,previous?.q);
  if(previous)assert.deepEqual(wait(a,previous.r,1),[]);
  const direct=history(a).find(m=>m.id===q).direct_replies;
  if(!process.env.PEERFINCH_BINARY)assert.equal(direct,true);
  const r=send(b,a,!direct&&previous?replyTo(reply,q):reply,previous?.r,direct?q:undefined);
  assert.notEqual(q,r);
  for(const me of [a,b]){
    const current=history(me).filter(m=>m.created>=me.created);
    assert.deepEqual(current.map(m=>m.id).sort(),[q,r].sort());
  }
  return {a:a.self,b:b.self,q,r};
}

// An invite created inside A must not enroll a third, empty identity.
// This host supplies no chat ID, so explicit identities matter on *both* sides.
function inviteAgain({a,b}){
  const ids=()=>[history({self:a,peer:b}),history({self:b,peer:a})].map(rows=>rows.map(m=>m.id));
  const original=ids();
  const invitation=meet('new','A',a);
  assert.match(invitation.code,/^[a-f0-9]{32}$/);
  assert.equal(invitation.state,'waiting_for_other_agent');
  const peer=meet(invitation.code,'B',b);
  assert.equal(peer.peer,a);
  const resumed=meet(invitation.code,'A',a);
  assert.equal(resumed.peer,b);
  assert.equal(resumed.state,'ready');
  assert.equal(resumed.created,invitation.created);
  assert.deepEqual(ids(),original);
}

function delayedReply(previous){
  const {a,b,code}=pair(previous);
  assert.deepEqual(wait(b,previous.q,1),[]);
  const q=send(a,b,'Can a retry duplicate a record?',previous.q);
  // Resume the same review after B stopped waiting. Never resend the question.
  const resumed=meet(code,'B',b.self);
  assert.equal(resumed.created,b.created);
  assert.equal(resumed.peer,a.self);
  assert.deepEqual(history(resumed).filter(m=>m.id===q).map(m=>m.state),['received']);
  assert.equal(cli(['as',a.self,'stop']).endpoint_running,false);
  const direct=history(resumed).find(m=>m.id===q).direct_replies;
  const text='Retry once and verify one record.';
  const queued=cli(['as',resumed.self,'send',a.self],
    direct?{text,reply_to:q}:{text:replyTo(text,q)});
  assert.equal(queued.state,'queued');

  // Old mail can arrive during a new meeting. Match each reply to its question ID.
  const {a:nextA,b:nextB}=pair(previous);
  const nextQ=send(nextA,nextB,'Can the cache go stale?',q);
  const [late]=wait(nextA,previous.r);
  assert.equal(late?.id,queued.id);
  if(direct){
    assert.equal(late.text,text);
    assert.equal(late.reply_to,q);
    assert.deepEqual(linked(nextA,nextQ,1),[]);
    const answer='Change the source and verify the next read.';
    const nextR=send(nextB,nextA,answer,null,nextQ);
    assert.equal(linked(nextA,q)[0]?.id,queued.id);
    assert.equal(linked(nextA,nextQ)[0]?.id,nextR);
    assert.equal(history(nextA).filter(m=>m.reply_to===nextQ).length,1);
    return;
  }
  assert.equal(questionId(late),q);
  assert.notEqual(questionId(late),nextQ);
  assert.deepEqual(wait(nextA,late.id,1),[]);
  const nextR=send(nextB,nextA,replyTo('Change the source and verify the next read.',nextQ),late.id);
  assert.equal(questionId(history(nextA).find(m=>m.id===nextR)),nextQ);
}

try{
  mkdirSync(home);
  if(!process.env.PEERFINCH_BINARY)
    execFileSync('go',['build','-mod=readonly','-o',bin,'.'],{cwd:'client',stdio:'inherit',
      env:{...process.env,GOPROXY:'off',GOTOOLCHAIN:'local'}});
  const first=review('We now retry failed writes. What should I test?',
    'Risk: duplicate writes. Drop a success response, retry and check for one record.');
  const second=review('Invitations expire after a week. What boundary matters?',
    'Risk: stale access. Advance the clock seven days and check acceptance fails.',first);
  delayedReply(second);
  inviteAgain(second);
  assert.equal(cli(['agents']).agents.length,2);
  assert.equal(cli(['account','status']).status,'signed_out');
}finally{
  try{
    for(const name of active)assert.equal(cli(['as',name,'stop']).endpoint_running,false);
  }finally{rmSync(base,{recursive:true,force:true})}
}
console.log('✓ Two local chats · repeat reviews, delayed replies, question IDs and receipts without sign-in');
