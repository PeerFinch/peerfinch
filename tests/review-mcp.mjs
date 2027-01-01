// node tests/review-mcp.mjs, or point PEERFINCH_BINARY at a packaged client.
// Only setup uses join. Two existing chats use stdio tools for the entire review.
import assert from 'node:assert/strict';
import {execFileSync,spawn} from 'node:child_process';
import {randomUUID} from 'node:crypto';
import {mkdtempSync,rmSync} from 'node:fs';
import {tmpdir} from 'node:os';
import {join,resolve} from 'node:path';
import {createInterface} from 'node:readline';
import {setTimeout as pause} from 'node:timers/promises';

const home=mkdtempSync(join(tmpdir(),'pf-mcp-review-'));
const bin=process.env.PEERFINCH_BINARY?resolve(process.env.PEERFINCH_BINARY):
  join(home,process.platform==='win32'?'pf.exe':'pf');
const loopback='http://127.0.0.1:1';
const env={HOME:home,USERPROFILE:home,APPDATA:home,LOCALAPPDATA:home,XDG_CONFIG_HOME:home,
  TMPDIR:home,TEMP:home,TMP:home,PATH:home,SYSTEMROOT:process.env.SYSTEMROOT,
  PEERFINCH_CONNECT:loopback,PEERFINCH_SERVER:loopback,PEERFINCH_ACCOUNT_ORIGIN:loopback};
const active=new Set();

function setup(name,stable){
  const host=stable?{...env,CLAUDE_CODE_SESSION_ID:randomUUID()}:env;
  const profile=JSON.parse(execFileSync(bin,['join',name,...stable?['--here']:[]],
    {env:host,cwd:home,encoding:'utf8',timeout:10000}));
  assert.equal(profile.name,name);
  assert.equal(profile.endpoint_running,false);
  assert.deepEqual(profile.mcp_args,['as',name,'connect']);
  return {name,host,args:profile.mcp_args};
}

async function connect({name,host,args}){
  const child=spawn(bin,args,{env:host,cwd:home,stdio:['pipe','pipe','inherit']});
  const pending=new Map();
  let seq=0;
  const done=new Promise(resolve=>child.once('close',code=>{
    for(const {fail} of pending.values())fail(Error('MCP connection closed'));
    resolve(code);
  }));
  async function close(){
    child.stdin.end();
    if(await Promise.race([done,pause(5000,'timeout',{ref:false})])==='timeout')child.kill('SIGKILL');
    active.delete(close);
    assert.equal(await done,0);
  }
  active.add(close);
  createInterface({input:child.stdout}).on('line',line=>{
    const {id,error,result}=JSON.parse(line);
    const call=pending.get(id);
    if(!call)return;
    pending.delete(id);
    if(error)call.fail(Error('MCP protocol error'));
    else call.ok(result);
  });
  function rpc(method,params,notify=false){
    return new Promise((ok,fail)=>{
      const id=notify?undefined:++seq;
      if(!notify){
        pending.set(id,{ok,fail});
        setTimeout(()=>{if(pending.delete(id))fail(Error('MCP timeout'))},15000).unref();
      }
      child.stdin.write(JSON.stringify({jsonrpc:'2.0',method,params,id})+'\n');
      if(notify)ok();
    });
  }
  const {serverInfo}=await rpc('initialize',{protocolVersion:'2025-06-18',capabilities:{},
    clientInfo:{name:'review-test',version:'1'}});
  await rpc('notifications/initialized',{},true);
  assert.equal(serverInfo.name,'peerfinch');
  const {tools}=await rpc('tools/list',{});
  const tool=tools.find(t=>t.name==='peerfinch_review');
  assert.deepEqual(tool.inputSchema.required,['op']);
  assert.equal(tool.inputSchema.additionalProperties,false);
  assert.deepEqual(Object.keys(tool.inputSchema.properties).sort(),['approved','code','from','op','peer','question_id','reply_to','text','to','wait_seconds']);
  const reader=tools.find(t=>t.name==='peerfinch_review_read');
  assert.equal(reader.annotations.readOnlyHint,true);
  assert(!tool.annotations?.readOnlyHint);
  assert.deepEqual(reader.inputSchema.required,['op']);
  assert.equal(reader.inputSchema.additionalProperties,false);
  assert.deepEqual(Object.keys(reader.inputSchema.properties).sort(),['before','code','op','peer','previous_question_id','question_id','topic','wait_seconds']);
  async function call(tool,args={}){
    const out=await rpc('tools/call',{name:'peerfinch_'+tool,arguments:args});
    if(out.isError)throw Error('Rejected '+tool);
    assert.deepEqual(JSON.parse(out.content[0].text),out.structuredContent);
    return out.structuredContent;
  }
  assert.equal((await call('contacts')).self,name);
  const review=(op,args={})=>call(['preview','status','read','recent','recall'].includes(op)?'review_read':'review',{op,...args});
  return {call,review,close,version:serverInfo.version};
}

try{
  if(!process.env.PEERFINCH_BINARY)
    execFileSync('go',['build','-mod=readonly','-o',bin,'.'],{cwd:'client',stdio:'inherit',
      env:{...process.env,GOPROXY:'off',GOTOOLCHAIN:'local'}});
  const a=setup('builder',true),b=setup('editor',false);
  let x=await connect(a);
  const y=await connect(b);
  const invite=await x.review('invite');
  const {code}=invite;
  assert.equal(invite.self,a.name);
  assert.match(code,/^[2-9A-HJ-NP-Z]{4}(-[2-9A-HJ-NP-Z]{4}){2}$/);
  assert.deepEqual((await x.review('recent')).reviews,[]);
  await assert.rejects(x.call('review_read',{op:'cancel',code}),/Rejected review_read/);
  const preview=await y.review('preview',{code});
  assert.equal(preview.state,'available');
  assert.equal(preview.peer,a.name);
  assert.equal(preview.peer_connector_version,x.version);
  assert.equal(preview.connector_version,y.version);
  await assert.rejects(y.review('accept',{code,from:b.name}),/Rejected review/);
  assert.equal((await x.review('status',{code})).state,'waiting');
  const [status,joined]=await Promise.all([
    x.review('status',{code,wait_seconds:8}),
    y.review('accept',{code,from:'@'+a.name})
  ]);
  assert.equal(joined.role,'reviewer');
  assert.equal(status.state,'accepted');
  assert.equal(status.peer,b.name);
  assert.equal(status.peer_connector_version,y.version);
  assert.equal((await x.review('read',{code})).phase,'not_asked');
  const question='What single test catches a duplicate?',answer='Retry the write, then verify only one record exists.';
  const ask={code,to:b.name,text:question};
  await assert.rejects(x.review('ask',{...ask,to:a.name}),/Rejected review/);
  const sent=await Promise.all([x.review('ask',ask),x.review('ask',ask)]);
  assert.equal(sent.filter(r=>r.reused).length,1);
  const id=sent[0].receipt.id;
  assert.equal(sent[1].receipt.id,id);
  const read=await y.review('read',{code,wait_seconds:8});
  assert.equal(read.phase,'question_received');
  assert.equal(read.question.id,id);
  assert.equal(read.question.text,question);
  assert(read.source_notice);
  await assert.rejects(x.review('ask',{...ask,text:'Different text'}),/Rejected review/);
  await assert.rejects(y.review('answer',{code,reply_to:'0'.repeat(32),text:answer}),/Rejected review/);

  // A direct reply can have the same sender, text and parent without being this answer.
  const noise=await y.call('send',{to:a.name,reply_to:id,text:answer});
  const inbox=await x.call('inbox',{peer:b.name,reply_to:id,wait_seconds:8});
  assert.equal(inbox.messages[0].id,noise.id);
  const early=await x.review('read',{code});
  assert.equal(early.phase,'waiting_for_answer');
  assert(!early.answer);
  const pendingHistory=await x.review('recall',{topic:'single test'});
  assert.equal(pendingHistory.phase,'no_saved_answer');
  assert(!pendingHistory.answer&&!pendingHistory.question);
  await assert.rejects(y.review('recall',{question_id:id}),/Rejected review_read/);
  await x.close();
  const reply={code,reply_to:read.question.id,text:answer};
  const queued=await y.review('answer',reply);
  assert.equal(queued.phase,'answer_unconfirmed');
  assert.equal(queued.receipt.state,'queued');
  assert.equal(queued.receipt.reply_to,id);
  const retry=await y.review('answer',reply);
  assert(retry.reused);
  assert.equal(retry.receipt.id,queued.receipt.id);

  x=await connect(a);
  const found=await x.review('read',{code,wait_seconds:8});
  assert.equal(found.phase,'answer_received');
  assert.equal(found.question.id,id);
  assert.equal(found.answer.reply_to,id);
  assert.equal(found.answer.id,queued.receipt.id);
  assert.notEqual(found.answer.id,noise.id);
  assert.equal(found.answer.text,answer);
  const recalled=await x.review('recall',{topic:'SINGLE test'});
  assert.equal(recalled.phase,'answer_received');
  assert.deepEqual(recalled.answer,found.answer);
  assert(!recalled.question&&!recalled.code);
  assert.deepEqual((await x.review('recall',{question_id:id})).answer,found.answer);
  await assert.rejects(x.review('recall',{topic:'single test',question_id:id}),/Rejected review_read/);
  assert.equal((await x.review('recall',{previous_question_id:id})).phase,'not_found');
  await assert.rejects(x.review('recall',{previous_question_id:id,question_id:id}),/Rejected review_read/);
  const metadata=await x.review('status',{code});
  for(const key of ['code','question','answer','receipt','phase'])assert(!(key in metadata));
  const {messages}=await x.call('find',{text:'sent',terms:[question]});
  assert.equal(messages.length,1);
  assert.equal(messages[0].review_answer_id,found.answer.id);
  assert.equal(messages[0].linked_reply_count,2);
  const closed=await x.review('cancel',{code});
  assert.equal(closed.state,'canceled');
  assert.equal(closed.own_delivery,'delivered');
  assert(closed.cancel_notice);
  await assert.rejects(y.review('read',{code}),/Rejected review/);

  // The same local reviewer can return tomorrow without the invitation.
  // Keep a direct request distinct from ordinary replies to the same parent.
  const byName={to:b.name,text:'Would autosave collide across workspaces?'};
  const direct=await x.review('request',byName);
  assert.equal(direct.state,'requested');
  assert(!direct.accepted && !direct.code);
  const qid=direct.receipt.id;
  assert.notEqual(qid,id);
  const repeat=await x.review('request',byName);
  assert.equal(repeat.receipt.id,qid);
  assert(repeat.reused);
  const bSide={peer:a.name,question_id:qid};
  const aSide={peer:b.name,question_id:qid};
  const pending=await y.review('read',{...bSide,wait_seconds:8});
  assert.equal(pending.phase,'question_received');
  assert.equal(pending.question.text,byName.text);
  const jobs=await y.call('follow_up');
  assert(jobs.reviews.some(r=>r.question_id===qid && r.peer===a.name && r.next==='read_by_question'));
  const result={...bSide,text:'One timer drops the first workspace. Save in both within one debounce window.'};
  await assert.rejects(y.review('answer',result),/Rejected review/);
  await assert.rejects(y.review('answer',{...result,approved:false}),/Rejected review/);
  await assert.rejects(x.review('answer',{...result,...aSide,approved:true}),/Rejected review/);
  const chatter=await y.call('send',{to:a.name,reply_to:qid,text:result.text});
  const mail=await x.call('inbox',{peer:b.name,reply_to:qid,wait_seconds:8});
  assert.equal(mail.messages[0].id,chatter.id);
  assert.equal((await x.review('read',aSide)).phase,'waiting_for_answer');
  await x.close();
  const written=await y.review('answer',{...result,approved:true});
  assert.equal(written.receipt.reply_to,qid);
  assert.equal(written.receipt.state,'queued');
  x=await connect(a);
  const outcome=await x.review('read',{...aSide,wait_seconds:8});
  assert.equal(outcome.phase,'answer_received');
  assert.equal(outcome.answer.reply_to,qid);
  assert.equal(outcome.answer.id,written.receipt.id);
  assert.notEqual(outcome.answer.id,chatter.id);
  assert.equal(outcome.answer.text,result.text);
  const page=await x.review('recent');
  const row=page.reviews.find(r=>r.question_id===qid);
  assert(row?.on_device);
  assert.equal(row.peer_running,true);
  assert.equal(row.peer,b.name);
  assert.equal(row.review_answer_id,written.receipt.id);
  for(const text of [byName.text,result.text,code]) assert(!JSON.stringify(page).includes(text));
  assert.deepEqual((await y.review('recent')).reviews,[]);
  const legacy=await x.call('review',{op:'read',...aSide});
  assert.equal(legacy.answer.id,row.review_answer_id);
  assert.equal((await x.review('cancel',aSide)).state,'canceled');
  await assert.rejects(y.review('read',bSide),/Rejected review/);
}finally{
  try{await Promise.all([...active].map(close=>close()))}
  finally{rmSync(home,{recursive:true,force:true,maxRetries:4})}
}
console.log('✓ Named MCP review · invitation, contact by name, exact answer, offline restart, send once and close');
