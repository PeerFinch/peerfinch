// node tests/compat/first-handoff.mjs   (optional PEERFINCH_BINARY)
// Two new chats under one disposable OS home. Only the CLI and a native queue
// fixture run. Requires Go with cached client modules, or a prebuilt client
// and Go's standard library. No installed chat host, model or account.
import assert from 'node:assert/strict';
import {execFile,execFileSync} from 'node:child_process';
import {randomUUID} from 'node:crypto';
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
  const ask=(to,text)=>new Promise((done,fail)=>{
    const child=execFile(bin,['as',name,'send',to],options,(err,out)=>err?fail(err):done(out));
    child.stdin.end(JSON.stringify({text,wait_for_reply:20}));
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
  assert.deepEqual(view.contacts.map(c=>c.name),[peer.name]);
  const [row]=view.contacts;
  assert(row.mine && row.on_device && row.can_message && row.display_name===peer.alias);
  assert.equal(row.connection,'local');
  const target=chat.run('alias','resolve',peer.alias);
  assert.equal(target.name,peer.name);
  assert.equal(target.fingerprint,peer.fingerprint);
  return '@'+target.name;
}

async function preview(index,chat,sender,text,filenames=[]){
  const [thread,cue]=await until('cue '+index,()=>cues()[index]);
  assert.equal(thread,chat.thread);
  assert.match(cue,/（自动预览）/);
  const status=chat.cli('ready');
  assert.equal(status.next_action,'read_preview');
  assert.equal(status.preview_status,'pending');
  for(const field of [text,...filenames])assert(!cue.includes(field) && !JSON.stringify(status).includes(field));
  assert.throws(()=>sender.cli('as',chat.name,'alerts','read'),/no active text preview/);
  const {messages}=chat.cli('alerts','read');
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
  const back=await preview(1,a,b,answer);
  assert.equal(back.reply_to,sent.id);
  assert(back.reply_ref);
  assert.equal(back.reply_ref,sent.reply_wait.reply.reply_ref);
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
    assert.deepEqual(b.run('history',toA,'--outgoing').messages.map(m=>m.id),[reply.id]);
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

  // B's private note about A must not change how A resolves its own name.
  b.run('alias','self',a.alias);
  assert.throws(()=>a.run('alias','resolve',a.alias),/more than one contact matches/);
  b.run('alias','set',toA,'--agent','协调组备注');
  assert.equal(a.cli('ready').contacts[0].display_name,a.alias);
  assert.throws(()=>a.run('send',a.alias,{text:'不得发送'}),/more than one contact matches/);
  assert.equal(a.run('alias','resolve',toB).name,b.name);
  assert.deepEqual(a.run('history',toB,'--outgoing').messages.map(m=>m.id),[sent.id,file.id]);
  assert.equal(cues().length,4);
  console.log('PASS two new chats · ready 0 → 1 · original reply · file bytes · cross-chat and ambiguous sends refused');
} finally {
  for(const run of agents.reverse())for(const args of [['alerts','off'],['stop']]){
    try {run(...args)} catch(err) {console.error(err.message);process.exitCode=1}
  }
  rmSync(root,{recursive:true,force:true,maxRetries:5,retryDelay:300});
}
