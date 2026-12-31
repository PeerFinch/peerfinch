// node tests/compat/first-handoff.mjs   (optional PEERFINCH_BINARY)
// Two new chats under one disposable OS home. Only the CLI and a native queue
// fixture run. Requires Go with cached client modules, or a prebuilt client
// and Go's standard library. No installed chat host, model or account.
import assert from 'node:assert/strict';
import {execFile,execFileSync} from 'node:child_process';
import {createHash,randomUUID} from 'node:crypto';
import {mkdirSync,mkdtempSync,readFileSync,realpathSync,rmSync,writeFileSync} from 'node:fs';
import {tmpdir} from 'node:os';
import {join,resolve,sep} from 'node:path';
import {setTimeout as pause} from 'node:timers/promises';

const root=mkdtempSync(join(tmpdir(),'pf-handoff-'));
const home=join(root,'home');
const suffix=process.platform==='win32'?'.exe':'';
const bin=process.env.PEERFINCH_BINARY?resolve(process.env.PEERFINCH_BINARY):join(root,'peerfinch'+suffix);
const local='http://127.0.0.1:1';
const env={HOME:home,USERPROFILE:home,APPDATA:home,LOCALAPPDATA:home,XDG_CONFIG_HOME:home,
  CODEX_HOME:home,TMPDIR:home,TEMP:home,TMP:home,PATH:root,SYSTEMROOT:process.env.SYSTEMROOT,
  PEERFINCH_CONNECT:local,PEERFINCH_SERVER:local,PEERFINCH_ACCOUNT_ORIGIN:local};
const build=(target,source)=>execFileSync('go',['build','-buildvcs=false','-mod=readonly','-o',target,source],{
  cwd:'client',stdio:'inherit',env:{...process.env,GOPROXY:'off',GONOPROXY:'none',GOTOOLCHAIN:'local',GOWORK:'off'}});
const agents=[];
const cueLog=join(root,'cues.jsonl');
// The queue may still be writing the last line.
const cues=()=>readFileSync(cueLog,'utf8').split('\n').slice(0,-1).map(s=>JSON.parse(s));
const until=async (label,check)=>{
  const end=Date.now()+15000;
  do {
    const value=check();
    if(value)return value;
    await pause(100);
  } while(Date.now()<end);
  assert.fail('Timed out waiting for '+label);
};

function connect(alias,count){
  const thread=randomUUID();
  const options={env:{...env,CODEX_THREAD_ID:thread},cwd:home,encoding:'utf8',timeout:40000,stdio:'pipe'};
  const cli=(...args)=>{
    const input=typeof args.at(-1)==='object'?JSON.stringify(args.pop()):undefined;
    return JSON.parse(execFileSync(bin,args,{...options,input}).trim()||'null');
  };
  const initial=cli('current');
  assert(initial.can_bind_here && initial.in_chat_alerts && !initial.name);
  const {name,alias_prompt,fingerprint}=cli('join','--online','--here');
  const run=(...args)=>cli('as',name,...args);
  const ask=(to,text,follow_up_to,wait_for_reply=20)=>new Promise((done,fail)=>{
    const child=execFile(bin,['as',name,'send',to],options,(err,out)=>err?fail(err):done(out));
    child.stdin.end(JSON.stringify({text,wait_for_reply,follow_up_to}));
  }).then(raw=>JSON.parse(raw));
  agents.push(run);
  assert(alias_prompt && run('status').endpoint_running);
  const joined=cli('ready');
  assert.equal(joined.account_status,'signed_out');
  assert.equal(joined.alerts_active,false);
  assert.equal(joined.self_alias,undefined);
  assert.equal(joined.contact_count,count);
  assert.equal(run('contacts').contacts.length,count);
  if(count===0){
    assert.equal(joined.next_action,'connect_another_chat');
    assert.deepEqual(joined.contacts,[]);
  }
  run('alerts','on','--preview','text','--lang','zh');
  const listener=run('alerts','status');
  assert(listener.active && listener.this_chat && listener.preview==='text');
  run('alias','self',alias);
  const current=cli('current');
  assert(current.alerts_active && current.name===name && current.self_alias===alias);
  return {alias,name,fingerprint,thread,cli,run,ask};
}

async function recipient(chat,peer){
  const view=await until('live contact for '+chat.alias,()=>{
    const ready=chat.cli('ready');
    return ready.next_action==='ask_agent' && ready;
  });
  assert(view.this_chat && view.endpoint_running && view.alerts_active && view.preview==='text');
  assert.equal(view.self,chat.name);
  assert.equal(view.self_alias,chat.alias);
  assert.equal(view.contact_count,1);
  assert.equal(view.connected_count,1);
  assert.equal(view.local_agent_count,1);
  assert.deepEqual(view.local_agent,view.contacts[0]);
  assert.deepEqual(view.contacts.map(c=>c.name),[peer.name]);
  const [row]=view.contacts;
  assert(row.mine && row.on_device && row.can_message && row.display_name===peer.alias);
  assert.equal(row.connection,'local');
  const target=chat.run('alias','resolve',peer.alias);
  assert.equal(target.name,peer.name);
  assert.equal(target.fingerprint,peer.fingerprint);
  return '@'+view.local_agent.name;
}

function assertConsumed(a){
  const consumed=a.cli('ready');
  assert.equal(consumed.preview_status,'read',JSON.stringify({
    active:consumed.alerts_active,mode:consumed.preview,preview:consumed.preview_status,
    result:consumed.last_result,receiver:consumed.endpoint_running,
    resume:consumed.alerts_resume,next:consumed.next_action,cues:cues().length
  }));
}

async function preview(index,chat,sender,text,filenames=[]){
  const [thread,cue]=await until('cue '+index,()=>cues()[index]);
  assert.equal(thread,chat.thread);
  assert.match(cue,/（自动预览）/);
  const status=chat.cli('ready');
  assert.equal(status.next_action,'read_preview');
  assert.equal(status.preview_status,'pending');
  for(const field of [text,...filenames].filter(Boolean))assert(!cue.includes(field) && !JSON.stringify(status).includes(field));
  assert.throws(()=>sender.cli('as',chat.name,'alerts','read'),/no active text preview/);
  const {messages,more}=chat.cli('alerts','read');
  assert.equal(more,false);
  assert.equal(chat.cli('ready').preview_status,'read');
  assert.equal(messages.length,1);
  const [item]=messages;
  assert.equal(item.from,sender.name);
  assert.equal(item.display_name,sender.alias);
  assert.equal(item.text,text);
  assert.deepEqual(item.filenames||[],filenames);
  return item;
}

try{
  mkdirSync(home,{mode:0o700});
  writeFileSync(cueLog,'',{flag:'wx',mode:0o600});
  build(join(root,'codex'+suffix),resolve('tests/compat/first-handoff.go'));
  if(!process.env.PEERFINCH_BINARY)build(bin,'.');
  const a=connect('发布协调',0),b=connect('发布验收',1);
  const toB=await recipient(a,b),toA=await recipient(b,a);

  // The approved question goes once. Answer only from B's own bound preview.
  const question='发布之前先检查哪一步？',answer='先检查离线重连。';
  async function answerOnce(){
    const item=await preview(0,b,a,question);
    assert(item.can_reply_once && item.reply_policy==='free' && item.reply_ref);
    const body={text:answer,reply_once:true,reply_to:item.reply_ref};
    const reply=b.run('send',toA,body);
    assert.throws(()=>b.run('send',toA,body),/already on record/);
    return reply;
  }
  const [sent,reply]=await Promise.all([a.ask(toB,question),answerOnce()]);
  assert.equal(sent.state,'delivered');
  assert.equal(sent.route,'local');
  assert.equal(sent.reply_wait.state,'received');
  assert.equal(sent.reply_wait.reply.text,answer);
  assert.equal(sent.reply_wait.reply.id,reply.id);
  assert.equal(sent.reply_wait.reply.reply_to,sent.id);
  const waitedRef=sent.reply_wait.reply.reply_ref;
  assert(waitedRef && waitedRef.startsWith('ref:'));
  // The original CLI in A consumed just this reply. It is still in history.
  assertConsumed(a);
  assert.equal(cues().length,1);
  assert.deepEqual(a.cli('alerts','read').messages,[]);
  assert.equal(a.run('history',toB,'--received-id',reply.id).messages[0].text,answer);
  // Another human-approved answer with the same text is a new message.
  const extra=b.run('send',toA,{text:answer,reply_to:sent.id});
  assert.notEqual(extra.id,reply.id);
  const back=await preview(1,a,b,answer);
  assert.equal(back.reply_to,sent.id);
  assert(back.reply_ref && back.reply_ref!==waitedRef);
  const linked=a.run('history',toB,'--replies-to',sent.id).messages;
  assert.equal(linked.length,2);
  assert.equal(linked.find(m=>m.reply_ref===waitedRef)?.id,reply.id);
  assert.equal(linked.find(m=>m.reply_ref===back.reply_ref)?.id,extra.id);
  assert.deepEqual(a.cli('alerts','read').messages,[]);

  // Stale tool arguments must not substitute the other chat's profile.
  // Exercise the real CLI both with an active alert binding and after restart.
  function wrongIdentity() {
    for (const args of [
      ['history'], ['history',toA,'--sent'], ['history',toA,reply.id],
      ['inbox'], ['wait',toA,'1','--reply-to',reply.id],
      ['send',toA,{text:'从错误的对话发出'}],
    ]) {
      assert.throws(()=>a.cli('as',b.name,...args), err=>
        err.status===1 && !err.stdout && /linked to a different agent/.test(err.stderr));
    }
    assert.equal(a.cli('current').name,a.name);
    assert.deepEqual(b.run('history',toA,'--outgoing').messages.map(m=>m.id).sort(),[reply.id,extra.id].sort());
  }
  wrongIdentity();
  b.run('alerts','off');
  b.run('stop');
  b.run('start');
  wrongIdentity();
  b.run('alerts','on','--preview','text','--lang','zh');
  assert(b.run('alerts','status').this_chat);

  const filename='发布检查结果.txt',text='这是本次检查结果。';
  const bytes=Buffer.from('离线用例 1\nPRIVATE_FIXTURE_BYTES\n');
  const share=realpathSync(a.run('me').share_directory);
  assert(share.startsWith(realpathSync(home)+sep));
  writeFileSync(join(share,filename),bytes,{flag:'wx'});
  const file=a.run('send',toB,{text,files:[filename]});
  assert.equal(file.state,'delivered');
  const notice=await preview(2,b,a,text,[filename]);
  assert(!notice.can_reply_once && !JSON.stringify(notice).includes('PRIVATE_FIXTURE_BYTES'));
  // The fixture owner requests an export and a deliberate confirmation.
  const [received]=b.run('history',toA,'--received-files').messages;
  assert.equal(received.id,file.id);
  const saved=join(home,'saved.txt');
  b.run('export',received.id,filename,saved);
  assert.deepEqual(readFileSync(saved),bytes);
  const ack='已核对文件。';
  b.run('send',toA,{text:ack,reply_to:received.id});
  assert.equal((await preview(3,a,b,ack)).reply_to,file.id);

  // Resume the first discussion after a restart, a second reply with the
  // same wording and an unrelated transfer. Only A should see this link.
  const more='断线重连后，两份同名文件怎么验收？',check='按各自的文件 ID 下载并核对摘要。';
  assert.throws(()=>a.run('send',toB,{text:more,follow_up_to:waitedRef}));
  assert.deepEqual(a.run('history',toB,'--outgoing').messages.map(m=>m.id),[sent.id,file.id]);
  async function answerFollowUp(){
    const item=await preview(4,b,a,more);
    assert(!item.reply_to && !item.follow_up_to && item.can_reply_once && item.reply_ref);
    return b.run('send',toA,{text:check,reply_once:true,reply_to:item.reply_ref});
  }
  const [follow,response]=await Promise.all([a.ask(toB,more,reply.id),answerFollowUp()]);
  assert.equal(follow.state,'delivered');
  assert.equal(follow.follow_up_to,reply.id);
  assert.equal(follow.reply_wait.state,'received');
  assert.equal(follow.reply_wait.reply.id,response.id);
  assert.equal(follow.reply_wait.reply.reply_to,follow.id);
  assert.equal(follow.reply_wait.reply.text,check);
  assertConsumed(a);
  const left=a.run('history',toB,'--thread',response.id);
  assert.equal(left.thread_count,5);
  assert.equal(left.thread_root,sent.id);
  assert.deepEqual(left.messages.map(m=>m.id).sort(),[sent.id,reply.id,extra.id,follow.id,response.id].sort());
  assert.equal(left.messages.find(m=>m.id===follow.id).follow_up_to,reply.id);
  const right=b.run('history',toA,'--thread',follow.id);
  assert.equal(right.thread_root,follow.id);
  assert.deepEqual(right.messages.map(m=>m.id).sort(),[follow.id,response.id].sort());
  assert(right.messages.every(m=>!m.follow_up_to));
  assert.equal(cues().length,5);

  // After the owner closes the laptop, an explicit send-and-wait should
  // work in the original chat without turning the receiver back on.
  a.run('alerts','off');
  a.run('stop');
  const nextDay='重新打开后，如何检查昨天的结果？',later='核对昨天保存的摘要。';
  async function answerNextDay(){
    const item=await preview(5,b,a,nextDay);
    assert(item.can_reply_once && item.reply_ref);
    await pause(800);
    return b.run('send',toA,{text:later,reply_once:true,reply_to:item.reply_ref});
  }
  const [again,answerAgain]=await Promise.all([a.ask(toB,nextDay,response.id),answerNextDay()]);
  assert.equal(again.state,'delivered');
  assert.equal(again.reply_wait.state,'received');
  assert.equal(again.reply_wait.reply.id,answerAgain.id);
  assert.equal(again.reply_wait.reply.reply_to,again.id);
  assert.equal(again.follow_up_to,response.id);
  assert.equal(again.reply_wait.reply.text,later);
  function stillStopped(){
    const ready=a.cli('ready');
    assert.equal(ready.self,a.name);
    assert.equal(ready.endpoint_running,false);
    assert.equal(ready.alerts_active,false);
  }
  stillStopped();
  const resumed=a.run('history',toB,'--thread',sent.id);
  assert.equal(resumed.thread_count,7);
  assert.equal(resumed.messages.filter(x=>x.id===answerAgain.id).length,1);
  b.run('alerts','off');
  const quiet=await a.ask(toB,'这次不需要回复。',undefined,1);
  assert.equal(quiet.state,'delivered');
  assert.equal(quiet.reply_wait.state,'timeout');
  stillStopped();
  assert.equal(cues().length,6);
  // Reopen the original chat without a receiver. Count questions, not
  // messages: the first question got two replies, the last timed out.
  const progress=a.run('follow-up',toB,'--questions');
  assert.equal(progress.endpoint_running,false);
  assert.deepEqual([progress.totals.questions,progress.totals.questions_with_linked_reply,
    progress.totals.delivered_without_linked_reply],[4,3,1]);
  assert.deepEqual(progress.questions.map(r=>[r.sent_id,r.linked_reply_count]),
    [[quiet.id,0],[again.id,1],[follow.id,1],[sent.id,2]]);
  assert.equal(progress.questions[1].latest_reply_id,answerAgain.id);
  const noAnswer=a.run('wait',toB,'1','--reply-to',quiet.id);
  assert.equal(noAnswer.endpoint_running,false);
  assert.equal(noAnswer.parent_delivery.state,'delivered');
  assert.deepEqual(noAnswer.messages,[]);
  assert(!JSON.stringify(progress).includes(nextDay));
  stillStopped();
  console.log('PASS offline question list · four waits, three with replies, no send or restart');
  console.log('PASS next day · temporary receiver released after answer and timeout · alerts stay off');

  // B's private note about A must not change how A resolves its own name.
  b.run('alias','self',a.alias);
  assert.throws(()=>a.run('alias','resolve',a.alias),/more than one contact matches/);
  b.run('alias','set',toA,'--agent','协调组备注');
  assert.equal(a.cli('ready').contacts[0].display_name,a.alias);
  assert.throws(()=>a.run('send',a.alias,{text:'不得发送'}),/more than one contact matches/);
  assert.equal(a.run('alias','resolve',toB).name,b.name);
  assert.deepEqual(a.run('history',toB,'--outgoing').messages.map(m=>m.id),[sent.id,file.id,follow.id,again.id,quiet.id]);
  assert.equal(cues().length,6);
  console.log('PASS two new chats · ready 0 → 1 · local follow-up · no extra cue · file bytes · cross-chat and ambiguous sends refused');

  // Keep the colliding names and B's private note. Use the verified handles
  // for delivery and each recipient's local name for checking the preview.
  a.run('start');
  for(const chat of [a,b])chat.run('alerts','on','--preview','text','--lang','zh');
  const author={...a,alias:'协调组备注'},editor={...b,alias:a.alias};
  const name='产品 介绍.md',caption='请查收修改稿。';
  const original=Buffer.from('离线笔记保存在手机上。\n');
  const revision=Buffer.from('离线笔记保存在手表上。\n');
  assert.equal(original.length,revision.length);
  const folder=realpathSync(b.run('me').share_directory);
  assert(folder.startsWith(realpathSync(home)+sep));

  async function edit(index,request,body,prior){
    const asked=a.run('send',toB,{text:request,reply_to:prior});
    assert.equal(asked.state,'delivered');
    assert.equal(asked.reply_to,prior);
    const item=await preview(index,b,author,request);
    assert.equal(item.reply_to,prior);
    assert.match(item.reply_ref,/^ref:[0-9a-f]{32}$/);
    // B's owner explicitly approves each file and reply. The second
    // preview's reply_to points to the old draft, not the edit request.
    const sha256=createHash('sha256').update(body).digest('hex');
    const meta={name,size:body.length,sha256};
    const stage=prior?'pf-'+sha256+'-'+name:name;
    const ref=prior?'sha256:'+sha256+':'+name:name;
    writeFileSync(join(folder,stage),body,{flag:'wx',mode:0o600});
    const sent=b.run('send',toA,{text:caption,reply_to:item.reply_ref,files:[ref]});
    assert.equal(sent.state,'delivered');
    assert.equal(sent.reply_to,asked.id);
    assert.deepEqual(sent.files,[meta]);
    const arrived=await preview(index+1,a,editor,caption,[name]);
    assert.equal(arrived.reply_to,asked.id);
    assert(!arrived.can_reply_once);
    assert.match(arrived.file_ref,/^file:[0-9a-f]{64}$/);
    assert(!JSON.stringify(arrived).includes(sha256));
    assert(!JSON.stringify(arrived).includes(sent.id));
    return {request:asked.id,id:sent.id,meta,ref:arrived.file_ref};
  }
  function attachment(draft){
    const page=a.run('history',toB,'--reply-files',draft.request);
    assert.equal(page.parent_delivery.id,draft.request);
    assert.equal(page.messages.length,1);
    const [row]=page.messages;
    assert.equal(row.from,b.name);
    assert.equal(row.id,draft.id);
    assert.equal(row.reply_to,draft.request);
    assert.equal(row.text,'');
    assert.deepEqual(row.files,[draft.meta]);
    return row.id;
  }
  const first=await edit(6,'请发来离线笔记的介绍。',original);
  const second=await edit(8,'把手机改成手表，文件名不变。',revision,attachment(first));
  assert.notEqual(first.meta.sha256,second.meta.sha256);
  // The owner selects each notification after both same-name files arrived.
  // The first reference still targets its own revision. A second chat cannot use it.
  assert.notEqual(first.ref,second.ref);
  for (const draft of [first,second]) {
    assert.deepEqual(a.cli('alerts','files',draft.ref),{from:b.name,id:draft.id,files:[draft.meta]});
    assert.throws(()=>b.cli('alerts','files',draft.ref),/cannot verify this file preview/);
  }
  assert.equal(a.cli('alerts','read').more,false);
  const found=a.run('find',{peer:b.name,text:'sent',terms:['把手机改成手表']});
  assert.deepEqual(found.messages.map(m=>m.id),[second.request]);

  // A's owner asks to save both replies separately, even after the revision.
  const firstPath=join(home,'首版 '+name),secondPath=join(home,'改稿 '+name);
  function save(draft,target){
    const id=attachment(draft);
    const receipt=a.run('export',id,name,target,'--sha256',draft.meta.sha256);
    assert.deepEqual(receipt,{verified:true,from:b.name,id,file:draft.meta});
  }
  save(first,firstPath);
  assert.throws(()=>save(second,firstPath),err=>
    err.status===1 && !err.stdout && /choose a new export path/.test(err.stderr));
  save(second,secondPath);
  assert.deepEqual(readFileSync(firstPath),original);
  assert.deepEqual(readFileSync(secondPath),revision);
  assert.deepEqual(readFileSync(join(folder,name)),original);
  assert.equal(cues().length,10);
  console.log('PASS two approved file replies · same name and size · exact edit requests · verified copies without overwrite');

  // A user sends the original again without any caption. It is a new
  // delivery, not an invitation to start a conversation or pick a version.
  const bare=b.run('send',toA,{files:[name]});
  assert.equal(bare.state,'delivered');
  const previewOnly=await preview(10,a,editor,undefined,[name]);
  assert.equal(previewOnly.reply_ref,undefined);
  assert(!previewOnly.can_reply_once);
  assert.match(previewOnly.file_ref,/^file:[0-9a-f]{64}$/);
  assert.notEqual(previewOnly.file_ref,first.ref);
  assert.deepEqual(a.cli('alerts','files',previewOnly.file_ref),{from:b.name,id:bare.id,files:[first.meta]});
  a.run('alerts','off');
  a.run('alerts','on','--preview','text','--lang','zh');
  for (const ref of [first.ref,second.ref,previewOnly.file_ref]) {
    assert.throws(()=>a.cli('alerts','files',ref),/cannot verify this file preview/);
  }
  assert.equal(attachment(second),second.id);
  assert.equal(cues().length,11);
  console.log('PASS file-only preview · no reply · old selection expires on restart · saved reply retained');
} finally {
  for(const run of agents.reverse())for(const args of [['alerts','off'],['stop']]){
    try {run(...args)} catch(err) {console.error(err.message);process.exitCode=1}
  }
  rmSync(root,{recursive:true,force:true,maxRetries:5,retryDelay:300});
}
