// node tests/conversations.mjs [--bin PATH] [--en]
// Two temporary profiles, a loopback friend service and real CLI receivers.
// Stopping the receiver simulates a shutdown. No system clock changes.
import assert from 'node:assert/strict';
import {execFileSync} from 'node:child_process';
import {createHash} from 'node:crypto';
import {mkdirSync, mkdtempSync, readFileSync, realpathSync, rmSync, writeFileSync} from 'node:fs';
import {tmpdir} from 'node:os';
import {join, resolve, sep} from 'node:path';
import {setTimeout as pause} from 'node:timers/promises';

const args=process.argv.slice(2);
const en=args.at(-1)==='--en';
if(en)args.pop();
assert(!args.length || (args.length===2 && args[0]==='--bin' && args[1]),'Expected [--bin PATH] [--en]');
const base=mkdtempSync(join(tmpdir(),'pf-conversations-'));
const supplied=args[1] || process.env.PEERFINCH_BINARY;
const bin=supplied?resolve(supplied):join(base,process.platform==='win32'?'peerfinch.exe':'peerfinch');
const filename=en?'brief.md':'产品介绍.md', caption=en?'Edited copy attached.':'已改好，请看附件。';
const followUp=en?'Can we send it for legal review today?':'法务版今天能完成吗？';
const digest=content=>createHash('sha256').update(content).digest('hex');
const profileEnv=dir=>({HOME:dir,USERPROFILE:dir,APPDATA:dir,LOCALAPPDATA:dir,XDG_CONFIG_HOME:dir,TMPDIR:dir,TMP:dir,TEMP:dir});
const agents=[];
let service;
process.once('exit',()=>rmSync(base,{recursive:true,force:true}));

function agent(name){
  const home=join(base,name);
  mkdirSync(home,{mode:0o700});
  const env={...profileEnv(home),PATH:process.env.PATH,SYSTEMROOT:process.env.SYSTEMROOT,
    PEERFINCH_CONNECT:service.url,PEERFINCH_SERVER:service.url,PEERFINCH_ROUTE:'relay'};
  function cli(...command){
    const input=typeof command.at(-1)==='object'?JSON.stringify(command.pop()):undefined;
    const raw=execFileSync(bin,command,{env,cwd:home,input,encoding:'utf8',stdio:'pipe',timeout:35000});
    return JSON.parse(raw.trim() || 'null');
  }
  const me=cli('join',name,'--online');
  const run=(...args)=>cli('as',name,...args);
  const share=realpathSync(me.share_directory);
  assert(share.startsWith(realpathSync(home)+sep));
  const stage=content=>writeFileSync(join(share,filename),content,{flag:'wx'});
  const item={name,home,run,stage,link:me.link,share};
  agents.push(item);
  return item;
}

async function until(label,check){
  const end=Date.now()+15000;
  do {
    const result=check();
    if(result)return result;
    await pause(120);
  } while(Date.now()<end);
  throw Error('Timed out waiting for '+label);
}

async function delivered(from,to,id){
  await until('original receipt '+id,()=>from.run('history',to.name,id).messages[0]?.state==='delivered');
  return id;
}

function send(from,to,text,reply_to,files){
  const receipt=from.run('send',to.name,{text,reply_to,files});
  return delivered(from,to,receipt.id);
}

try {
  if(!supplied)execFileSync('go',['build','-mod=readonly','-o',bin,'.'],{cwd:'client',stdio:'inherit',
    env:{...process.env,GOPROXY:'off',GOTOOLCHAIN:'local'}});
  Object.assign(process.env,profileEnv(base),{WRANGLER_SEND_METRICS:'false'});
  const {friendService}=await import('./fixture.mjs');
  service=await friendService();
  const a=agent('product'), b=agent('editor');
  a.run('friend',b.link,'free');
  b.run('friend',a.link,'free');
  await until('loopback relay',()=>a.run('contacts').contacts.some(c=>c.name===b.name && c.connection==='relay'));
  const history=(...args)=>a.run('history',b.name,...args);

  const original=en?'# Lark Notes\nToday we introduce the ability to save your notes without a connection.\n':'# 云雀便签\n今天，我们正式发布全新一代支持离线模式的笔记功能。\n';
  a.stage(original);
  const request=await send(a,b,en?'Shorten the first line to 8 words or fewer. Keep offline support and return the file.':'帮我把云雀便签的首段改到 25 字内，保留离线，再发回文稿。',undefined,[filename]);
  const progress=await send(b,a,en?'I will keep offline support in the shorter copy.':'首段正在压缩，离线能力会保留。',request);
  const source=join(b.home,'原稿.md');
  b.run('export',request,filename,source);
  const received=readFileSync(source,'utf8');
  assert.equal(received,original);
  const draft=en?received.replace(/^Today.*$/m,'Saves notes offline on your phone.'):received.replace(/^今天.*$/m,'没网也能写，离线随时记。');
  b.stage(draft);
  const first=await send(b,a,caption,request,[filename]);
  const edit=await send(a,b,en?'Replace “phone” with “watch”. Keep the filename.':'再把“随时记”改成“随手记”，发回同名文件。',first);

  assert.equal(a.run('stop').endpoint_running,false);
  const revised=en?draft.replace('phone','watch'):draft.replace('随时记','随手记');
  // Keep the first copy where it is. Pin the second to the approved bytes.
  const newFile='sha256:'+digest(revised)+':'+filename;
  const staged=join(b.share,'pf-'+digest(revised)+'-'+filename);
  writeFileSync(staged,revised,{flag:'wx'});
  const queued=b.run('send',a.name,{text:caption,reply_to:edit,files:[newFile]});
  assert.deepEqual(queued.files,[{name:filename,size:Buffer.byteLength(revised),sha256:digest(revised)}]);
  assert.equal(readFileSync(join(b.share,filename),'utf8'),draft);
  assert.equal(queued.state,'queued');
  assert.deepEqual(history('--replies-to',edit).messages,[]);
  assert.equal(a.run('status').endpoint_running,false);
  assert.equal(a.run('start').endpoint_running,true);
  const last=await delivered(b,a,queued.id);
  const question=await send(a,b,followUp,last);

  // Identical words without a reply link, a group copy and a private job.
  await send(b,a,caption);
  const room=b.run('group','create','发布会',a.name);
  await until('group membership',()=>a.run('group','list').groups.some(g=>g.id===room.id && g.status==='active'));
  const post=b.run('group','send',room.id,{text:caption,files:[newFile]});
  await until('group copy',()=>a.run('group','history',room.id).messages.some(m=>m.post_id===post.post_id));
  const job=a.run('task',b.name,{op:'assign',text:'请校对另一份产品介绍。'});
  await until('private task',()=>a.run('task',b.name,{op:'status',task_id:job.task_id}).assignee_delivery==='delivered');
  assert.equal(a.run('stop').endpoint_running,false);

  const found=a.run('find',{peer:b.name,files:'received',terms:[filename]}).messages;
  assert.notEqual(digest(draft),digest(revised));
  assert.equal(Buffer.byteLength(draft),Buffer.byteLength(revised));
  const guide=readFileSync(new URL('../public/'+(en?'guide':'zh')+'/find-file-version/index.html',import.meta.url),'utf8');
  for(const body of [draft,revised]){
    assert(guide.includes('<code>'+digest(body).slice(0,8)+'</code>'));
    assert(guide.includes('<span>'+Buffer.byteLength(body)+' B</span>'));
    assert(guide.includes('>'+filename+'</b>'));
    assert(guide.replaceAll(/<[^>]+>/g,'').includes(body.trim().split('\n')[1]));
  }
  const metadata=body=>({name:filename,size:Buffer.byteLength(body),sha256:digest(body)});
  assert.deepEqual(found.map(m=>[m.id,m.text,m.files]),[[first,'',[metadata(draft)]],[last,'',[metadata(revised)]]]);
  for(const [asked,reply,body] of [[request,first,draft],[edit,last,revised]]){
    const page=history('--reply-files',asked);
    assert.deepEqual(page.messages.map(m=>[m.id,m.reply_to,m.text,m.files]),[[reply,asked,'',[metadata(body)]]]);
    const dest=join(a.home,reply+'.md');
    const r=a.run('export',reply,filename,dest,'--sha256',digest(body));
    assert.deepEqual(r,{id:reply,from:b.name,file:metadata(body),verified:true});
    assert.equal(readFileSync(dest,'utf8'),body);
  }
  const expected=[request,progress,first,edit,last,question];
  for(const {id} of found){
    const thread=history('--thread',id);
    assert.equal(thread.thread_root,request);
    assert.equal(thread.thread_count,expected.length);
    assert.deepEqual(thread.messages.map(m=>m.id),expected);
    assert.deepEqual(thread.messages.map(m=>m.reply_to),[undefined,request,request,first,edit,last]);
    assert.deepEqual(thread.messages.flatMap(m=>m.files || []).map(f=>f.sha256),[original,draft,revised].map(digest));
    assert.doesNotMatch(JSON.stringify(thread),/Saves notes offline|离线随时记|离线随手记|"bytes"/);
  }
  for(const other of [post,job])assert.throws(()=>history('--thread',other.deliveries[0].id),{status:1});
  const outgoing=history('--outgoing').messages;
  assert.deepEqual(outgoing.map(m=>[m.id,m.linked_reply_count]),[[request,2],[edit,1],[question,0]]);
  assert.equal(outgoing.at(-1).text,followUp);
  assert.equal(outgoing.at(-1).state,'delivered');
  assert.deepEqual(history('--sent').messages.map(m=>m.id),[request]);
  assert.deepEqual(history('--replies-to',request).messages.map(m=>m.id),[progress,first]);
  assert.equal(a.run('status').endpoint_running,false);
  console.log('✓ Offline retry, two same-name revisions, six linked messages and one follow-up without a linked reply',filename);
} finally {
  for(const peer of agents)try{peer.run('stop')}catch{}
  await service?.close();
}
