// node tests/follow-up.mjs, or set PEERFINCH_BINARY to test a packaged client.
// Three synthetic agents. Exercise only public CLI and stdio MCP interfaces.
import assert from 'node:assert/strict';
import {execFileSync,spawn,spawnSync} from 'node:child_process';
import {createHash,randomBytes,randomUUID} from 'node:crypto';
import {once} from 'node:events';
import {mkdtempSync,realpathSync,rmSync,writeFileSync} from 'node:fs';
import {tmpdir} from 'node:os';
import {join,resolve,sep} from 'node:path';
import {createInterface} from 'node:readline';

const home=mkdtempSync(join(tmpdir(),'pf-follow-'));
const bin=process.env.PEERFINCH_BINARY?resolve(process.env.PEERFINCH_BINARY):
  join(home,process.platform==='win32'?'pf.exe':'pf');
const loopback='http://127.0.0.1:1';
const env={HOME:home,USERPROFILE:home,APPDATA:home,LOCALAPPDATA:home,XDG_CONFIG_HOME:home,
  TMPDIR:home,TEMP:home,TMP:home,PATH:home,SYSTEMROOT:process.env.SYSTEMROOT,
  PEERFINCH_CONNECT:loopback,PEERFINCH_SERVER:loopback,PEERFINCH_ACCOUNT_ORIGIN:loopback};
const agents=[];
const as=(self,...args)=>['as',self,...args];
function cli(args,body,refuse=false){
  const r=spawnSync(bin,args,{cwd:home,env,encoding:'utf8',timeout:37000,input:JSON.stringify(body)});
  if(r.error)throw r.error;
  assert.equal(r.status,refuse?1:0,args.join(' ')+' '+r.stderr.trim());
  if(refuse)return assert.equal(r.stdout.trim(),'');
  return r.stdout.trim()?JSON.parse(r.stdout):null;
}
const ids=rows=>rows.map(row=>row.id).sort();
const stop=name=>assert.equal(cli(as(name,'stop')).endpoint_running,false);

// Attach while the original receiver owns the endpoint. Close the MCP
// session before checking offline recovery so it cannot take over delivery.
async function withMcp(self,verify){
  const child=spawn(bin,as(self,'connect'),{cwd:home,env,timeout:15000,stdio:['pipe','pipe','inherit']});
  const closed=once(child,'close');
  const lines=createInterface({input:child.stdout})[Symbol.asyncIterator]();
  let seq=0;
  async function rpc(method,params,notify=false){
    const id=notify?undefined:++seq;
    child.stdin.write(JSON.stringify({jsonrpc:'2.0',id,method,params})+'\n');
    if(notify)return;
    for(;;){
      const {value,done}=await lines.next();
      assert(!done,'MCP closed during '+method);
      const msg=JSON.parse(value);
      if(msg.id===undefined)continue;
      assert.equal(msg.id,id);
      assert(!msg.error&&!msg.result?.isError,method+' '+(params.name||''));
      return msg.result;
    }
  }
  try{
    await rpc('initialize',{protocolVersion:'2025-06-18',capabilities:{},clientInfo:{name:'follow-up',version:'1'}});
    await rpc('notifications/initialized',{},true);
    await verify(async(name,args)=>(await rpc('tools/call',{name:'peerfinch_'+name,arguments:args})).structuredContent);
  }finally{
    child.stdin.end();
    assert.equal((await closed)[0],0);
  }
}

try{
  if(!process.env.PEERFINCH_BINARY)execFileSync('go',['build','-mod=readonly','-o',bin,'.'],{
    cwd:'client',stdio:'inherit',env:{...process.env,GOPROXY:'off',GOTOOLCHAIN:'local'}});
  const code=randomBytes(16).toString('hex');
  for(const side of ['A','B'])agents.push(cli(['meet',code,side,'--online']).self);
  agents.push(cli(['join','delivery']).name);
  const [a,b,c]=agents;
  assert.equal(new Set(agents).size,3);
  const share=realpathSync(cli(as(a,'me')).share_directory);
  assert(share.startsWith(realpathSync(home)+sep));
  for(const name of ['changes.txt','draft.txt'])writeFileSync(join(share,name),'PRIVATE_BYTES',{flag:'wx'});

  const text='Did release [v2] pass?';
  const question=cli(as(b,'send',a),{text});
  assert.equal(question.state,'delivered');
  const file={files:['changes.txt'],text:'PRIVATE_COMMENT release'};
  const sent=cli(as(a,'send',b),{...file,reply_to:question.id});
  assert.equal(sent.state,'delivered');
  const comment=cli(as(a,'send',b),{text:'A later comment.',reply_to:question.id});
  assert.equal(comment.state,'delivered');
  const original='Keep the identifier?';
  const same=cli(as(a,'send','@'+b),{text:original,wait_for_reply:1});
  assert.equal(same.state,'delivered');
  const again=cli(as(a,'send','@'+b),{text:original,wait_for_reply:1});
  assert.equal(again.state,'delivered');
  const sha256=createHash('sha256').update('private revision').digest('hex');
  const q=cli(as(a,'check',b,'ask'),{text:original,sha256});
  assert.equal(cli(as(b,'check',a,'status','--wait','10')).checks[0]?.id,q.id);
  assert.equal(cli(as(b,'check',a,'match',q.id),{sha256}).state,'match');
  const reply=cli(as(b,'check',a,'reply',q.id),{text:'Line 2 changes it.',verdict:'block',sha256});
  assert.equal(cli(as(a,'wait',b,'10','--reply-to',q.id)).messages[0]?.id,reply.id);
  // Both direct questions and the group topic predate the reply window.
  const room=cli(as(a,'group','create','PRIVATE_ROOM',b));
  const topic=cli(as(a,'group','send',room.id),{text:'PRIVATE_TOPIC'});
  const answer=cli(as(b,'send',a),{text:'PRIVATE_ANSWER',reply_to:again.id});
  assert.equal(answer.state,'delivered');
  // A newer progress note quotes the text and IDs but carries no reply link.
  const noise=cli(as(b,'send',a),{text:['PRIVATE_PROGRESS',original,same.id,again.id,q.id].join(' ')});
  assert.equal(noise.state,'delivered');
  const tagged=cli(as(b,'group','send',room.id),{text:'PRIVATE_POST',mentions:[a],reply_to:topic.post_id});
  assert.equal(tagged.deliveries[0].state,'delivered');

  // Use the saved arrival time to test the inclusive cutoff without sleeps.
  const follow=(...args)=>cli(as(a,'follow-up',...args));
  const saved=follow(),peer='@'+b;
  assert.deepEqual(saved.replied_sends.map(x=>[x.sent_id,x.latest_reply_id]),[[again.id,answer.id]]);
  assert.equal(saved.questions,undefined);
  const tracked=follow(peer,'--questions');
  assert.deepEqual([tracked.totals.questions,tracked.totals.questions_with_linked_reply,tracked.totals.delivered_without_linked_reply],[2,1,1]);
  assert.deepEqual(tracked.questions.map(r=>[r.sent_id,r.state,r.linked_reply_count,r.latest_reply_id]),
    [[again.id,'delivered',1,answer.id],[same.id,'delivered',0,undefined]]);
  assert.doesNotMatch(JSON.stringify(tracked),/PRIVATE_|Keep the identifier/);
  const since=saved.replied_sends[0].updated;
  const recent=follow(peer,'--since',String(since));
  assert.equal(recent.since,since);
  const t=recent.totals;
  assert.deepEqual([t.sent,t.received,t.replied_sends,t.linked_replies,t.group_posts,t.tasks],[0,2,1,1,1,0]);
  assert.equal(recent.contacts[0].last_received_id,noise.id);
  assert.deepEqual(recent.replied_sends.map(x=>[x.peer,x.sent_id,x.sent_before_since,x.linked_reply_count,x.latest_reply_id]),
    [[b,again.id,true,1,answer.id]]);
  assert.deepEqual(recent.group_posts.map(x=>[x.peer,x.group_id,x.post_id,x.mentioned,x.reply_to_self]),
    [[b,room.id,tagged.post_id,true,topic.post_id]]);
  assert.doesNotMatch(JSON.stringify(recent),/PRIVATE_|Keep the identifier/);
  const labeled=follow(peer,'--group-names','--since',String(since));
  assert.equal(labeled.group_posts[0].group_name,'PRIVATE_ROOM');
  assert.doesNotMatch(JSON.stringify(labeled),/PRIVATE_POST|PRIVATE_TOPIC|PRIVATE_ANSWER|PRIVATE_PROGRESS|fingerprint/);
  assert.equal(recent.group_posts[0].group_name,undefined);
  cli(as(a,'follow-up','--group-names','--group-names'),undefined,true);

  const find=input=>cli(as(a,'find'),input);
  const terms=[original],lookup={text:'sent',terms};
  const asked=find(lookup),incoming=find({terms});
  assert.deepEqual(ids(incoming.messages),[noise.id]);
  assert.deepEqual(asked.messages.map(m=>[m.id,m.text,m.direction,m.state,m.linked_reply_count,m.latest_reply_id]),[
    [same.id,original,'outgoing','delivered',0,undefined],
    [again.id,original,'outgoing','delivered',1,answer.id],
    [q.id,original,'outgoing','delivered',1,reply.id]
  ]);
  const check=asked.messages.at(-1);
  assert(check.local_check);
  const exact=cli(as(a,'history',check.to,'--received-id',check.latest_reply_id));
  assert.deepEqual(exact.messages.map(m=>[m.id,m.reply_to,m.text]),[[reply.id,check.id,'Line 2 changes it.']]);
  // The file reply and later comment belong to B's question. The newer
  // direct questions and file check share a contact but have different IDs.
  const linked=()=>cli(as(b,'history',a,'--replies-to',question.id));
  const replies=linked();
  // The saved result must be byte-for-byte identical across a restart.
  // Only the separately reported state of the local receiver changes.
  function checkStopped(actual,online) {
    assert.equal(online.endpoint_running,true);
    assert.match(online.receiver_notice,/running local receiver/);
    assert.equal(actual.endpoint_running,false);
    assert.match(actual.receiver_notice,/receiver stopped.*both sides.*Never resend/);
    assert.deepEqual(actual,{...online,endpoint_running:false,receiver_notice:actual.receiver_notice});
  }
  assert.deepEqual(replies.messages.map(m=>[m.id,m.reply_to,m.text]),[
    [sent.id,question.id,file.text],[comment.id,question.id,'A later comment.']
  ]);
  assert.equal(replies.messages[0].files[0].name,'changes.txt');
  assert.doesNotMatch(JSON.stringify(replies),/PRIVATE_BYTES|Keep the identifier/);
  assert(!replies.next_before);
  await withMcp(a,async call=>{
    assert.deepEqual(await call('follow_up',{}),saved);
    assert.deepEqual(await call('follow_up',{peer,questions:true}),tracked);
    assert.deepEqual(await call('follow_up',{peer,since}),recent);
    assert.deepEqual(await call('follow_up',{peer,since,group_names:true}),labeled);
    assert.deepEqual(await call('find',{terms}),incoming);
    assert.deepEqual(await call('find',lookup),asked);
    assert.deepEqual(await call('history',{peer:check.to,received_id:check.latest_reply_id}),exact);
  });
  const queued=cli(as(a,'send',c),file);
  assert.equal(queued.state,'queued');

  // One more than a find page. Approval-held drafts exercise both cursors
  // without extra network deliveries or changing the system clock.
  cli(as(a,'policy',b,'send'));
  const drafts=[];
  for(let i=0;i<19;i++){
    const draft=cli(as(a,'send',b),{text:'PRIVATE_COMMENT '+i,files:['draft.txt']});
    assert.equal(draft.state,'awaiting_owner');
    drafts.push(draft);
  }
  const all=ids([sent,queued,...drafts]);
  assert.equal(new Set(all).size,21);
  stop(a);
  stop(b);
  checkStopped(linked(),replies);

  // A fresh conversation cannot select a mailbox just by naming a handle.
  env.CLAUDE_CODE_SESSION_ID=randomUUID();
  cli(as(b,'history',a,'--replies-to',question.id),undefined,true);
  const words={terms:['release','Line 2']};
  cli(as(a,'find'),words,true);
  cli(as(a,'follow-up'),undefined,true);
  assert.equal(cli(as(a,'remember')).name,a);
  cli(as(b,'history',a,'--replies-to',question.id),undefined,true);
  cli(as(b,'find'),words,true);
  cli(as(b,'follow-up'),undefined,true);
  checkStopped(find(lookup),asked);
  checkStopped(find({text:'received',terms}),incoming);
  const result=cli(as(a,'check',check.to,'result',check.id),{sha256});
  assert.deepEqual([result.state,result.id,result.reply_to],['block',check.latest_reply_id,check.id]);
  const page=follow();
  assert.equal(page.self,a);
  assert.equal(page.totals.received,3);
  assert.equal(page.totals.sent,4);
  assert.deepEqual(page.group_posts,recent.group_posts);
  assert.deepEqual(page.replied_sends,saved.replied_sends);
  assert.equal(page.totals.unconfirmed,20);
  assert.equal(page.totals.deliveries,21);
  assert.deepEqual(page.checks.map(x=>[x.id,x.reply_id,x.next]),[[q.id,reply.id,'check_result']]);
  assert(page.next_after);
  const end=follow('--after',page.next_after);
  assert.deepEqual(end.totals,page.totals);
  assert(!end.next_after);
  assert.doesNotMatch(JSON.stringify([page,end]),/PRIVATE_|changes\.txt|draft\.txt|Did release|Line 2/);
  const deliveries=[...page.deliveries,...end.deliveries];
  assert.deepEqual(ids(deliveries),all);
  assert.equal(deliveries.find(x=>x.id===queued.id).next,'start_sender');
  assert.equal(deliveries.find(x=>x.id===sent.id).reply_to,question.id);
  assert.deepEqual(ids(deliveries.filter(x=>x.next==='review_approval')),ids(drafts));

  const matches=find(words).messages;
  assert.deepEqual(ids(matches),ids([question,reply]));
  assert.equal(matches.find(x=>x.id===question.id).text,text);
  assert.equal(matches.find(x=>x.id===reply.id).check_verdict,'block');
  const filter={files:'sent',terms:['changes.txt']};
  assert.deepEqual(find({files:'sent',terms:['PRIVATE_COMMENT']}).messages,[]);
  const files=find(filter).messages;
  assert.deepEqual(ids(files),ids([sent,queued]));
  for(const [receipt,to] of [[sent,b],[queued,c]]){
    const item=files.find(x=>x.id===receipt.id);
    assert.deepEqual([item.to,item.state,item.files[0].name],[to,receipt.state,'changes.txt']);
  }
  assert.equal(files.find(x=>x.id===sent.id).reply_to,question.id);
  const first=find({files:'sent'});
  assert(first.next_before);
  const last=find({files:'sent',before:first.next_before});
  assert(!last.next_before);
  const rows=[...first.messages,...last.messages];
  assert.deepEqual(ids(rows),all);
  assert.deepEqual(ids(rows.filter(x=>x.state==='awaiting_owner')),ids(drafts));
  assert.doesNotMatch(JSON.stringify([files,first,last]),/PRIVATE_/);
  assert.deepEqual(ids(cli(as(a,'pending'))),ids(drafts));
  // A's chat cannot inspect or manage B. Use the fixture owner's terminal
  // to check that all the endpoints stayed stopped.
  for(const command of ['status','stop','inbox','history'])cli(as(b,command),undefined,true);
  delete env.CLAUDE_CODE_SESSION_ID;
  for(const name of agents)assert.equal(cli(as(name,'status')).endpoint_running,false);
  // Reopen B in its own confirmed chat. Both interfaces must still return
  // exactly the two linked replies, without resending or consuming either.
  env.CLAUDE_CODE_SESSION_ID=randomUUID();
  assert.equal(cli(as(b,'remember')).name,b);
  assert.equal(cli(as(b,'start')).endpoint_running,true);
  await withMcp(b,async call=>{
    assert.deepEqual(await call('history',{peer:a,replies_to:question.id}),replies);
  });
  stop(b);
  checkStopped(linked(),replies);
  console.log('✓ Offline follow-up and find · CLI/MCP parity, same question twice, exact reply, 21 files, both cursors and unchanged approvals');
}finally{
  delete env.CLAUDE_CODE_SESSION_ID;
  const errors=[];
  for(const name of agents)try{stop(name)}catch(e){errors.push(e)}
  rmSync(home,{recursive:true,force:true,maxRetries:4,retryDelay:250});
  if(errors.length)throw new AggregateError(errors,'Failed to stop test agents');
}
