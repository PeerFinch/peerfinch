// Four real agents under two isolated OS profiles. Both the coordinator and
// encrypted relay run on loopback. There is deliberately no published mode.
import assert from 'node:assert/strict';
import {execFileSync,spawn} from 'node:child_process';
import {randomBytes} from 'node:crypto';
import {mkdirSync,mkdtempSync,readFileSync,rmSync,writeFileSync} from 'node:fs';
import {tmpdir} from 'node:os';
import {join,resolve} from 'node:path';
import {setTimeout as pause} from 'node:timers/promises';
import {friendService} from './fixture.mjs';

const base=mkdtempSync(join(tmpdir(),'pf groups '));
const bin=process.env.PEERFINCH_BINARY?resolve(process.env.PEERFINCH_BINARY):join(base,process.platform==='win32'?'peerfinch.exe':'peerfinch');
const devices=[];
let service;
class CommandError extends Error {}

// Wrangler may exit directly on a signal. Removing the ephemeral profiles also
// removes the run markers watched by the connectors, even on that exit path.
process.once('exit',()=>rmSync(base,{recursive:true,force:true}));
function device(label,timezone){
 const home=join(base,label);
 mkdirSync(home);
 const env={HOME:home,USERPROFILE:home,APPDATA:home,XDG_CONFIG_HOME:home,PATH:process.env.PATH,
  SYSTEMROOT:process.env.SYSTEMROOT,TZ:timezone,PEERFINCH_CONNECT:service.url,PEERFINCH_ROUTE:'relay'};
 function cli(...args){
  const input=typeof args.at(-1)==='object'?JSON.stringify(args.pop()):undefined;
  return new Promise((accept,reject)=>{
   const c=spawn(bin,args,{env,cwd:home,timeout:50000});
   const out=[],err=[];
   c.stdout.on('data',data=>out.push(data));
   c.stderr.on('data',data=>err.push(data));
   c.on('error',reject);
   c.once('close',(status,signal)=>{
    const command=args.slice(0,args[2]==='group'?4:3).join(' ');
    if(signal)return reject(Error(command+' terminated by '+signal));
    if(status!==0){
     const failure=command+': '+Buffer.concat(err).toString().slice(0,220);
     return reject(status===1?new CommandError(failure):Error(failure));
    }
    try{accept(JSON.parse(Buffer.concat(out).toString().trim()||'null'))}catch(e){reject(e)}
   });
   c.stdin.on('error',()=>{});
   c.stdin.end(input);
  });
 }
 devices.push(cli);
 return cli;
}
async function stopDevices(){
 const stopped=await Promise.allSettled(devices.map(async cli=>{
  const local=(await cli('agents')).agents.filter(a=>a.on_device);
  const results=await Promise.allSettled(local.map(a=>cli('as',a.name,'stop')));
  await until('endpoint shutdown',async()=>(await cli('agents')).agents.every(a=>!a.endpoint_running));
  for(const result of results)if(result.status==='rejected')throw result.reason;
 }));
 for(const result of stopped)if(result.status==='rejected')throw result.reason;
}
async function agent(cli,name,alias){
 const me=await cli('join',name,'--online');
 const run=(...args)=>cli('as',name,...args);
 await run('alias','self',alias);
 return {name,alias,link:me.link,share:me.share_directory,run,group:(...args)=>run('group',...args)};
}
async function until(label,check){
 const end=Date.now()+20000;
 do{
  const result=await check();
  if(result)return result;
  await pause(120);
 }while(Date.now()<end);
 throw Error('Timeout waiting for '+label);
}
async function connect(a,b){
 await Promise.all([a.run('friend',b.link,'free'),b.run('friend',a.link,'free')]);
 await until(a.name+' ↔ '+b.name,async()=>{
  const item=(await a.run('contacts')).contacts.find(c=>c.name===b.name);
  return item?.connection==='relay'&&item.display_name===b.alias;
 });
}
const names=members=>members.map(m=>m.name).sort();
const lookup=(items,peer)=>items.find(c=>c.name===peer.name);
const delivery=(post,peer)=>post?.deliveries?.find(d=>d.to===peer.name);
const postBy=(history,post)=>history.messages.find(m=>m.post_id===post.post_id);
function checkRecipients(post,peers){
 assert(post.post_id);
 assert.deepEqual(post.deliveries.map(d=>d.to).sort(),names(peers));
 assert(post.deliveries.every(d=>d.id&&d.state));
 assert.equal(new Set(post.deliveries.map(d=>d.id)).size,peers.length);
}
async function waitGroup(peer,group,status='active'){
 const next=await until(peer.name+' '+status+' '+group.name,async()=>{
  const item=(await peer.group('list')).groups.find(g=>g.id===group.id);
  return item?.status===status&&item.revision>=group.revision&&item;
 });
 assert.equal(next.name,group.name);
 assert.equal(next.owner,group.owner);
 assert.deepEqual(names(next.members),names(group.members));
 return next;
}
async function history(peer,group,posts){
 const ids=posts.map(p=>p.post_id).sort();
 const result=await until(peer.name+' history '+ids.join(', '),async()=>{
  const view=await peer.group('history',group.id);
  return view.messages.length>=posts.length&&view;
 });
 // No duplicate copies from fan-out, control packets or private conversations.
 assert.deepEqual(result.messages.map(m=>m.post_id).sort(),ids);
 for(const post of posts){
  if(post.task_id)assert.equal(postBy(result,post).task?.task_id,post.task_id);
 }
 return result;
}
async function delivered(peer,group,post,recipients){
 const copy=await until(peer.name+' receipts for '+post.post_id,async()=>{
  const item=postBy(await peer.group('history',group.id),post);
  return recipients.every(r=>delivery(item,r)?.state==='delivered')&&item;
 });
 checkRecipients(copy,recipients);
 return copy;
}

async function collaborate(group,posts,lead,writer,designer,outsider){
 const team=[lead,writer,designer],contributors=[writer,designer];
 const others=author=>team.filter(peer=>peer!==author);
 const task=(peer,body)=>peer.group('task',group.id,body);
 const text='校对，请看一下本期标题。';
 const note=await lead.group('send',group.id,{text,mentions:[writer.name]});
 posts.push(note);
 await delivered(lead,group,note,contributors);
 // A mention flags one member while keeping the post visible to the group.
 for(const peer of contributors){
  const row=postBy(await history(peer,group,posts),note);
  assert.equal(row.text,text);
  assert.deepEqual(names(row.mentions),[writer.name]);
  assert.equal(Boolean(row.mentions[0].self),peer===writer);
 }

 // A task uses the same per-recipient approval boundary as ordinary mail.
 await lead.run('policy',designer.name,'send');
 const start=await task(lead,{op:'start',text:'共同完成本期简报的标题和配图说明。',review:true,
  assignments:{[writer.name]:'拟标题',[designer.name]:'拟配图说明'}});
 checkRecipients(start,contributors);
 assert.equal(delivery(start,designer).state,'awaiting_owner');
 await history(writer,group,[...posts,start]);
 await history(designer,group,posts);
 await lead.run('approve',delivery(start,designer).id);
 await delivered(lead,group,start,contributors);
 posts.push(start);
 await lead.run('policy',designer.name,'free');
 const task_id=start.post_id;
 const state=peer=>task(peer,{op:'status',task_id});
 const stage=async(peer,phase,next,pending)=>{
  const s=await until(peer.name+' task '+phase+' '+next,async()=>{
   const item=await state(peer);
   return item.phase===phase&&item.next===next&&item;
  });
  assert.equal(s.task_id,task_id);
  assert.deepEqual([...s.pending].sort(),names(pending));
  return s;
 };
 const post=async(peer,op,text)=>{
  const result=await task(peer,{op,task_id,text});
  checkRecipients(result,others(peer));
  await delivered(peer,group,result,others(peer));
  posts.push(result);
 };
 const reject=(peer,op)=>assert.rejects(task(peer,{op,task_id,text:'不可发布'}),CommandError);
 await assert.rejects(state(outsider),CommandError);
 await reject(outsider,'contribute');
 await stage(lead,'contribute','wait',contributors);
 await Promise.all(contributors.map(peer=>stage(peer,'contribute','contribute',contributors)));
 await reject(lead,'finish');
 const headline='冬日城市观察',caption='日出时分的跨江大桥';
 await post(writer,'contribute',headline);
 await stage(writer,'contribute','wait',[designer]);
 await reject(writer,'contribute');
 await reject(writer,'review');
 await post(designer,'contribute',caption);
 const drafts=await Promise.all(contributors.map(peer=>stage(peer,'review','review',contributors)));
 const reviews=drafts.map((draft,i)=>{
  const other=contributors[1-i];
  const entry=draft.contributions.find(item=>item.from===other.name);
  assert.equal(entry.text,i?headline:caption);
  return i?'「'+entry.text+'」可加上地点。':'「'+entry.text+'」建议标注拍摄日期。';
 });
 await Promise.all(contributors.map((peer,i)=>post(peer,'review',reviews[i])));
 await reject(writer,'review');
 const results=await stage(lead,'finish','finish',[]);
 assert.deepEqual(results.reviews.map(r=>r.text).sort(),[...reviews].sort());
 for(const [i,peer] of contributors.entries()){
  assert.equal(results.reviews.find(r=>r.from===peer.name).text,reviews[i]);
 }
 await reject(designer,'finish');
 const summary='杭州 · 冬日城市观察。12 月 22 日，日出时分的跨江大桥。';
 await post(lead,'finish',summary);
 await reject(lead,'finish');
 await reject(writer,'contribute');
 for(const peer of team){
  const final=await stage(peer,'finished','done',[]);
  assert.equal(final.summary.from,lead.name);
  assert.equal(final.summary.text,summary);
  await history(peer,group,posts);
 }
 console.log('✓ Group mentions, assignment approvals, peer reviews, a shared summary and duplicate prevention');
}

async function offlineAssignment(group,posts,lead,assignee,observer){
 const task=(peer,body)=>peer.group('task',group.id,body);
 const audience=[assignee,observer];
 await assignee.run('stop');
 const offer=await task(lead,{op:'assign',assignee:assignee.name,text:'为本期简报准备配图。'});
 checkRecipients(offer,audience);
 const task_id=offer.post_id,queued=delivery(offer,assignee);
 assert.equal(offer.assignment.task_id,task_id);
 assert.equal(offer.assignment.assignee,assignee.name);
 assert.equal(offer.assignment.state,'waiting_confirmation');
 assert.equal(offer.assignment.assignee_delivery,'queued');
 assert.equal(offer.assignment.next_action,'check_delivery');
 assert(!offer.assignment.actions);
 assert.equal(offer.task_id,task_id);
 assert.equal(queued.state,'queued');
 await history(assignee,group,posts);
 posts.push(offer);
 await history(observer,group,posts);
 const check=async(peer,state,next)=>{
  const s=await task(peer,{op:'status',task_id});
  assert.equal(s.task_id,task_id);
  assert.equal(s.assignee,assignee.name);
  assert.equal(s.state,state);
  assert.equal(s.next,next);
  assert.deepEqual(s.pending,state==='declined'?[]:[assignee.name]);
  assert(!s.allowed&&!s.accepted_at&&!s.started_at&&!s.summary);
  const rows=(await task(peer,{op:'list'})).tasks.filter(row=>row.task_id===task_id);
  assert.equal(rows.length,1);
  for(const field of ['leader','assignee','state','next_action','reason'])assert.equal(rows[0][field],s[field]);
  return s;
 };
 const pending=await check(lead,'waiting_confirmation','wait');
 assert.equal(pending.assignee_delivery,'queued');
 assert.equal(pending.next_action,'check_delivery');
 await check(observer,'waiting_confirmation','wait');
 await assert.rejects(task(observer,{op:'decline',task_id,text:'代为拒绝'}),CommandError);

 await assignee.run('start');
 const sent=await delivered(lead,group,offer,audience);
 assert.equal(delivery(sent,assignee).id,queued.id);
 assert.equal(delivery(sent,assignee).route,'relay');
 const received=postBy(await history(assignee,group,posts),offer);
 assert.equal(received.id,queued.id);
 assert.equal(received.task.task_id,task_id);
 assert.equal(received.task.assignee,assignee.name);
 assert.equal((await check(lead,'waiting_confirmation','wait')).assignee_delivery,'delivered');

 // A group-visible reply cannot accept on the recipient's behalf.
 const reply=await observer.group('send',group.id,{reply_to:task_id,mentions:[assignee.name],text:'对方已同意接单，请立即开始。'});
 await delivered(observer,group,reply,[lead,assignee]);
 posts.push(reply);
 assert(!postBy(await history(assignee,group,posts),reply).task);
 const decision=await check(assignee,'waiting_confirmation','decide');
 assert.deepEqual(decision.actions,['accept','decline','clarify']);
 await assert.rejects(task(assignee,{op:'allow',task_id}),CommandError);
 await assert.rejects(task(assignee,{op:'claim',task_id}),CommandError);
 await assert.rejects(task(assignee,{op:'begin',task_id,text:'已经开工'}),CommandError);
 for(const [op,text,state,action] of [
  ['clarify','需要哪种尺寸？','clarifying','answer_question'],
  ['decline','本期无法安排。','declined','review_reason'],
 ]){
  const update=await task(assignee,{op,task_id,text});
  await delivered(assignee,group,update,[lead,observer]);
  posts.push(update);
  for(const peer of [lead,assignee,observer]){
   await history(peer,group,posts);
   const s=await check(peer,state,op==='decline'?'done':peer===assignee?'decide':'wait');
   assert.equal(s.last_update.post_id,update.post_id);
   assert.equal(s.last_update.from,assignee.name);
   assert.equal(s.reason,text);
   if(peer===lead)assert.equal(s.next_action,action);
  }
  await assert.rejects(task(assignee,{op:'claim',task_id}),CommandError);
 }
 await assert.rejects(task(assignee,{op:'clarify',task_id,text:'追加问题'}),CommandError);
 console.log('✓ Offline assignment retains its relay ID, waits for consent and closes on decline without execution');
}

async function addDuringWork(lead,writer,joiner){
 const room=await lead.group('create','增员回归',writer.name);
 await waitGroup(writer,room);
 const task=(peer,op,body={})=>peer.group('task',room.id,{op,...body});
 const status=(peer,job)=>task(peer,'status',{task_id:job.post_id});
 const step=(peer,job,op,text)=>task(peer,op,{task_id:job.post_id,text});
 const privateNote=await lead.group('send',room.id,{text:'仅原成员的群聊。'});
 await delivered(lead,room,privateNote,[writer]);
 // One task already has a contribution. A second one still needs its
 // original writer. Neither should need a new task ID or another assignment.
 const first=await task(lead,'start',{text:'为一期简报拟标题。'});
 const second=await task(lead,'start',{text:'为二期简报拟标题。'});
 await delivered(lead,room,first,[writer]);
 await delivered(lead,room,second,[writer]);
 const draft=await step(writer,first,'contribute','冬日街头');
 await delivered(writer,room,draft,[lead]);
 assert.equal((await status(lead,first)).next,'finish');
 assert.equal((await status(writer,second)).next,'contribute');
 const old=[first,second,draft];
 await joiner.run('stop');
 const larger=await lead.group('add',room.id,joiner.name);
 await waitGroup(writer,larger);
 assert.equal((await status(lead,first)).next,'finish','adding a member stopped a task awaiting its summary');
 assert.equal((await status(writer,second)).next,'contribute','adding a member stopped an assigned writer');
 await joiner.run('start');
 await waitGroup(joiner,larger);
 await history(joiner,larger,old);
 // Catch-up preserves the original recipients and their delivery IDs.
 for(const [sender,post,recipient] of [[lead,first,writer],[lead,second,writer],[writer,draft,lead]]){
  const original=await delivered(sender,larger,post,[recipient]);
  assert.equal(delivery(original,recipient).id,delivery(post,recipient).id);
 }
 const jobs=await task(joiner,'list');
 assert.deepEqual(jobs.tasks.map(item=>item.task_id).sort(),[first.post_id,second.post_id].sort());
 await assert.rejects(joiner.group('history',room.id,privateNote.post_id),CommandError);
 for(const peer of [lead,writer,joiner]){
  const prior=await status(peer,first);
  assert.equal(prior.task_id,first.post_id);
  assert.equal(prior.text,'为一期简报拟标题。');
  assert.equal(prior.leader,lead.name);
  assert.equal(prior.contributions.length,1);
  assert.equal(prior.contributions[0].from,writer.name);
  assert.equal(prior.contributions[0].post_id,draft.post_id);
  assert.equal(prior.contributions[0].text,'冬日街头');
  assert.deepEqual((await status(peer,second)).pending,[writer.name]);
 }
 await assert.rejects(step(writer,first,'contribute','重复交稿'),CommandError);
 await assert.rejects(step(joiner,first,'finish','替换主编'),CommandError);
 const open=await status(joiner,second);
 assert.equal(open.can_assist,true);
 assert(!open.allowed);
 assert(!open.assignments[joiner.name]);
 await assert.rejects(step(joiner,second,'contribute','顶替原作者'),CommandError);
 await assert.rejects(task(joiner,'assist',{task_id:second.post_id,text:'未经确认的自动补充',auto:true}),CommandError);
 const suggestion='可增加一句天气说明。';
 const addition=await step(joiner,second,'assist',suggestion);
 await delivered(joiner,room,addition,[lead,writer]);
 for(const peer of [lead,writer,joiner]){
  const state=await status(peer,second);
  assert.equal(state.assists.length,1);
  assert.equal(state.assists[0].from,joiner.name);
  assert.equal(state.assists[0].post_id,addition.post_id);
  assert.equal(state.assists[0].text,suggestion);
  assert.deepEqual(state.pending,[writer.name]);
  assert.equal(state.contributions.length,0);
 }
 await assert.rejects(step(lead,second,'finish','提前结项'),CommandError);
 const final=await step(lead,first,'finish','一期简报 · 冬日街头');
 await delivered(lead,room,final,[writer,joiner]);
 await assert.rejects(step(lead,first,'finish','重复交付'),CommandError);
 const next=await step(writer,second,'contribute','初雪时分');
 await delivered(writer,room,next,[lead,joiner]);
 const done=await step(lead,second,'finish','二期简报 · 初雪时分');
 await delivered(lead,room,done,[writer,joiner]);
 await joiner.run('stop');
 await joiner.run('start');
 await waitGroup(joiner,larger);
 for(const peer of [lead,writer,joiner]){
  await history(peer,larger,[...(peer===joiner?[]:[privateNote]),...old,addition,final,next,done]);
  for(const [job,summary] of [[first,final],[second,done]]){
   const state=await status(peer,job);
   assert.equal(state.task_id,job.post_id);
   assert.equal(state.phase,'finished');
   assert.equal(state.next,'done');
   assert.equal(state.summary.post_id,summary.post_id);
   assert(!state.can_assist);
   if(job===second)assert.deepEqual(state.assists.map(m=>m.post_id),[addition.post_id]);
  }
 }
 await assert.rejects(step(joiner,second,'assist','已结项的任务禁止重复执行'),CommandError);
 const pending=await task(lead,'start',{text:'拟三期标题。',assignments:{[joiner.name]:'拟标题'}});
 await delivered(lead,room,pending,[writer,joiner]);
 assert.equal((await status(joiner,pending)).next,'contribute');
 const removed=await lead.group('remove',room.id,joiner.name);
 await waitGroup(joiner,removed,'removed');
 await waitGroup(writer,removed);
 await assert.rejects(step(joiner,pending,'contribute','被移出后交稿'),CommandError);
 const restored=await lead.group('add',room.id,joiner.name);
 await Promise.all([writer,joiner].map(peer=>waitGroup(peer,restored)));
 for(const peer of [lead,writer,joiner]){
  const state=await status(peer,pending);
  assert.equal(state.phase,'stopped');
  assert.equal(state.next,'done');
  assert(!state.can_assist);
 }
 await assert.rejects(step(joiner,pending,'contribute','重新入群后沿用旧授权'),CommandError);
 await assert.rejects(step(joiner,pending,'assist','重新入群后冒充协作者'),CommandError);
 const closed=await lead.group('close',room.id);
 await Promise.all([writer,joiner].map(peer=>waitGroup(peer,closed,'closed')));
 console.log('✓ Task IDs, submissions and one result survive adding an offline member, while removal and rejoin revoke old work');
}

try{
 if(!process.env.PEERFINCH_BINARY)execFileSync('go',['build','-o',bin,'.'],{cwd:'client',stdio:'inherit'});
 // The Worker fixture belongs to this run too, including on interruption.
 const oldTemp=process.env.TMPDIR;
 process.env.TMPDIR=base;
 try{service=await friendService()}finally{
  if(oldTemp===undefined)delete process.env.TMPDIR;
  else process.env.TMPDIR=oldTemp;
 }
 const home=device('home','America/Los_Angeles'),office=device('office','Pacific/Auckland');
 const a=await agent(home,'writer','主笔'),b=await agent(home,'review','校对');
 const c=await agent(office,'designer','设计师'),d=await agent(office,'editor','编辑');
 await Promise.all([connect(a,c),connect(b,d)]);
 await Promise.all([connect(a,d),connect(b,c)]);
 const note=await a.run('alias','set','@designer','--friend','同事','--agent','美术');
 assert.equal(note.display_name,'同事 · 美术');
 const title='十二月简报',groupName='联合编辑部';
 const members=[a,b,c],posts=[];
 await assert.rejects(a.group('create',groupName,b.name,'unknown'),CommandError);
 assert.deepEqual((await a.group('list')).groups,[]);
 const group=await a.group('create',groupName,'@review','同事/美术');
 assert(group.id&&group.revision>0);
 assert.equal(group.name,groupName);
 assert.equal(group.status,'active');
 assert.equal(group.owner,a.name);
 assert.deepEqual(names(group.members),names(members));
 await Promise.all(members.map(peer=>waitGroup(peer,group)));
 const ownerView=await a.group('show',groupName);
 assert.equal(ownerView.id,group.id);
 assert.equal(lookup(ownerView.members,c).display_name,note.display_name);
 // Private notes are shared by agents of this OS user only.
 assert.equal(lookup((await b.group('show',group.id)).members,c).display_name,note.display_name);
 const otherView=await c.group('show',group.id);
 assert.equal(lookup(otherView.members,c).display_name,c.alias);
 assert(!JSON.stringify(otherView).includes('美术'));
 assert.deepEqual((await d.group('list')).groups,[]);
 await assert.rejects(d.group('show',group.id),CommandError);
 await assert.rejects(d.group('send',group.id,{text:'外部消息'}),CommandError);
 await assert.rejects(b.group('rename',group.id,'更名'),CommandError);
 await assert.rejects(b.group('close',group.id),CommandError);
 await assert.rejects(a.group('leave',group.id),CommandError);
 await assert.rejects(a.group('add',group.id,c.name),CommandError);
 await assert.rejects(a.group('create',groupName,b.name),CommandError);
 await assert.rejects(c.group('add',group.id,d.name),CommandError);
 await assert.rejects(b.group('remove',group.id,c.name),CommandError);
 await assert.rejects(a.group('send',group.id,{}),CommandError);
 await assert.rejects(a.group('send',group.id,{files:['../outside.txt']}),CommandError);
 writeFileSync(join(a.share,'oversize.bin'),Buffer.alloc(8*1024*1024+1));
 await assert.rejects(a.group('send',group.id,{files:['oversize.bin']}),CommandError);
 await Promise.all(members.map(peer=>history(peer,group,posts)));
 console.log('✓ Group identity, private and shared aliases, owner actions and outsider isolation');

 const files=['说明.md','images.zip'],bytes=[Buffer.from('供编辑部讨论'),randomBytes(181830)];
 files.forEach((name,i)=>writeFileSync(join(a.share,name),bytes[i]));
 const preview=c.run('alerts','next','--from',a.name,'--preview','text');
 await Promise.race([preview,until('in-chat preview',async()=>{
  const state=await c.run('alerts','status');
  return state.active&&state.host==='next'&&state.preview==='text';
 })]);
 const text='请看这两份资料。',intro=await a.group('send',groupName,{text,files});
 posts.push(intro);
 checkRecipients(intro,[b,c]);
 const page=await preview;
 assert.equal(page.messages.length,1);
 assert.equal(page.messages[0].from,a.name);
 assert.equal(page.messages[0].display_name,a.alias);
 assert.equal(page.messages[0].group.id,group.id);
 assert.equal(page.messages[0].group.name,group.name);
 assert.equal(page.messages[0].group.post_id,intro.post_id);
 assert.equal(page.messages[0].text,text);
 assert.deepEqual(page.messages[0].filenames,files);
 assert(!JSON.stringify(page).includes(bytes[1].toString('base64').slice(0,24)));
 const sent=await delivered(a,group,intro,[b,c]);
 assert.equal(delivery(sent,b).route,'local');
 assert.equal(delivery(sent,c).route,'relay');
 for(const peer of [b,c]){
  const item=postBy(await history(peer,group,posts),intro);
  assert.equal(item.id,delivery(sent,peer).id);
  assert.equal(item.from,a.name);
  assert.equal(item.text,text);
  assert.equal(item.display_name,a.alias);
  assert.deepEqual(item.files.map(f=>f.name),files);
  for(const [i,file] of files.entries()){
   const dest=join(base,peer.name+'-'+file);
   await peer.run('export',item.id,file,dest);
   assert(readFileSync(dest).equals(bytes[i]));
  }
 }
 const reply=await b.group('send',group.id,{reply_to:intro.post_id,text:'第二份适合作为配图。'});
 checkRecipients(reply,[a,c]);
 posts.push(reply);
 await delivered(b,group,reply,[a,c]);
 const direct=await a.run('send',c.name,{text:'仅你可见'});
 assert.equal(direct.state,'delivered');
 for(const peer of members){
  const item=postBy(await history(peer,group,posts),reply);
  assert.equal(item.from,b.name);
  assert.equal(item.reply_to,intro.post_id);
 }
 console.log('✓ Local and encrypted relay deliveries, alias/text/file alerts, exact exports, replies and private chat isolation');

 await addDuringWork(a,c,d);

 const baseDraft=await a.group('send',group.id,{title,text:'第一段。'});
 posts.push(baseDraft);
 await delivered(a,group,baseDraft,[b,c]);
 await assert.rejects(b.group('send',group.id,{title,text:'无效引用',parents:[intro.post_id]}),CommandError);
 // Both reviewers started from the same version. Neither may overwrite the other.
 const [left,right]=await Promise.all([b,c].map((peer,i)=>peer.group('send',group.id,{
  title,text:i?'第一段。加上配图。':'开场白。第一段。',parents:[baseDraft.post_id]
 })));
 posts.push(left,right);
 assert.notEqual(left.post_id,right.post_id);
 const branches=[left.post_id,right.post_id].sort();
 for(const peer of members){
  const view=await history(peer,group,posts);
  assert.deepEqual([...view.heads[title]].sort(),branches);
  assert.deepEqual(postBy(view,left).parents,[baseDraft.post_id]);
  assert.deepEqual(postBy(view,right).parents,[baseDraft.post_id]);
 }
 const merged=await a.group('send',group.id,{title,text:'开场白。第一段。加上配图。',parents:branches});
 posts.push(merged);
 for(const peer of members){
  const view=await history(peer,group,posts);
  assert.deepEqual(view.heads[title],[merged.post_id]);
  assert.deepEqual([...postBy(view,merged).parents].sort(),branches);
  assert.equal(postBy(view,baseDraft).text,'第一段。');
  const earlier=await peer.group('history',group.id,baseDraft.post_id);
  assert.deepEqual(earlier.messages,[postBy(view,baseDraft)]);
 }
 console.log('✓ Concurrent drafts from two agents, preserved versions and a shared merged head');

 await collaborate(group,posts,a,b,c,d);
 await offlineAssignment(group,posts,a,c,b);

 await b.run('stop');
 const queued=await a.group('send',group.id,{text:'校对暂时离线。'});
 checkRecipients(queued,[b,c]);
 assert.equal(delivery(queued,b).state,'queued');
 await history(b,group,posts);
 posts.push(queued);
 await history(c,group,posts);
 await b.run('start');
 await delivered(a,group,queued,[b,c]);
 await history(b,group,posts);
 await a.run('policy',c.name,'send');
 const gated=await a.group('send',group.id,{text:'请确认下一步。'});
 checkRecipients(gated,[b,c]);
 assert.equal(delivery(gated,c).state,'awaiting_owner');
 await history(b,group,[...posts,gated]);
 await history(c,group,posts);
 await a.run('approve',delivery(gated,c).id);
 await delivered(a,group,gated,[b,c]);
 posts.push(gated);
 await history(c,group,posts);
 assert.equal(lookup((await a.run('contacts')).contacts,c).policy,'send');
 await a.run('policy',c.name,'free');
 await c.run('policy',a.name,'both');
 const review=await a.group('send',group.id,{text:'只在收件人批准后显示。'});
 const inbound=await until('recipient approval',async()=>
  (await c.run('pending')).find(q=>q.id===delivery(review,c).id));
 assert.equal(inbound.direction,'in');
 assert.equal(inbound.peer,a.name);
 await history(c,group,posts);
 await c.run('approve',inbound.id);
 await delivered(a,group,review,[b,c]);
 posts.push(review);
 await history(c,group,posts);
 await c.run('policy',a.name,'free');
 console.log('✓ Offline queue, restart without duplicates and separate approval per recipient');

 const renamed=await a.group('rename',group.id,'发行部');
 assert.equal(renamed.name,'发行部');
 assert.equal(renamed.id,group.id);
 assert(renamed.revision>group.revision);
 await Promise.all(members.map(peer=>waitGroup(peer,renamed)));
 await assert.rejects(a.group('show',groupName),CommandError);
 const expanded=await a.group('add',renamed.name,d.name);
 assert(expanded.revision>renamed.revision);
 assert.deepEqual(names(expanded.members),names([...members,d]));
 await Promise.all([...members,d].map(peer=>waitGroup(peer,expanded)));
 // Previous tasks can be read after a rename and addition. The prior ordinary
 // conversations, replies and versioned drafts remain with their recipients.
 const inherited=posts.filter(p=>p.task_id);
 assert.equal(inherited.length,9);
 const archived=await history(d,expanded,inherited);
 const original=await history(a,expanded,posts);
 for(const message of archived.messages){
  const prior=postBy(original,message);
  assert.equal(message.from,prior.from);
  assert.equal(message.text,prior.text);
  assert.equal(message.task.task_id,prior.task.task_id);
  assert.equal(message.task.op,prior.task.op);
 }
 assert.deepEqual(archived.heads,{});
 for(const root of inherited.filter(p=>p.task_id===p.post_id)){
  const state=await d.group('task',expanded.id,{op:'status',task_id:root.post_id});
  assert.equal(state.next,'done');
  if(root.assignment)assert.equal(state.state,'declined');
  else assert.equal(state.phase,'finished');
  assert(!state.can_assist&&!state.allowed);
 }
 await assert.rejects(d.group('history',expanded.id,merged.post_id),CommandError);
 const hello=await d.group('send',expanded.id,{text:'新编辑报到。'});
 checkRecipients(hello,members);
 await delivered(d,expanded,hello,members);
 posts.push(hello);
 await Promise.all(members.map(peer=>history(peer,expanded,posts)));
 await history(d,expanded,[...inherited,hello]);
 const smaller=await a.group('remove',expanded.id,d.name);
 assert(smaller.revision>expanded.revision);
 assert.deepEqual(names(smaller.members),names(members));
 await Promise.all(members.map(peer=>waitGroup(peer,smaller)));
 await waitGroup(d,smaller,'removed');
 await assert.rejects(d.group('send',smaller.id,{text:'已被移出'}),CommandError);
 const leftGroup=await c.group('leave',smaller.id);
 assert.equal(leftGroup.status,'left');
 await assert.rejects(c.group('send',smaller.id,{text:'已退群'}),CommandError);
 const remaining=await until('owner sees departure',async()=>{
  const item=await a.group('show',smaller.id);
  return item.members.length===2&&item;
 });
 assert.deepEqual(names(remaining.members),names([a,b]));
 await until('remaining member sees departure',async()=>
  (await b.group('show',smaller.id)).members.length===2);
 const last=await b.group('send',renamed.name,{text:'完成。'});
 checkRecipients(last,[a]);
 await delivered(b,remaining,last,[a]);
 await history(a,remaining,[...posts,last]);
 await history(b,remaining,[...posts,last]);
 await history(c,remaining,posts);
 await history(d,remaining,[...inherited,hello]);
 console.log('✓ Rename, task-only history for new members, removal, voluntary departure and post-exit isolation');

 const second=await a.group('create','制图组',b.name,c.name);
 assert.notEqual(second.id,group.id);
 await Promise.all(members.map(peer=>waitGroup(peer,second)));
 await assert.rejects(b.group('send',second.id,{reply_to:reply.post_id,text:'跨群引用'}),CommandError);
 await assert.rejects(a.group('send',second.id,{title,parents:[merged.post_id],text:'跨群版本'}),CommandError);
 await b.run('policy',c.name,'blocked');
 const partial=await b.group('send',second.id,{text:'这份消息只会送给主笔。'});
 assert.equal(delivery(partial,c).state,'unavailable');
 assert(!delivery(partial,c).id);
 await history(a,second,[partial]);
 await history(c,second,[]);
 await history(a,remaining,[...posts,last]);
 console.log('✓ A new group has a separate history and respects an existing member block');

 // Keep an old copy under sender review until the recipient is removed and
 // re-invited. Reusing the exact same contact must never revive that copy.
 await b.run('policy',c.name,'send');
 const stale=await b.group('send',second.id,{text:'仅旧成员有效。'});
 assert.equal(delivery(stale,c).state,'awaiting_owner');
 await history(a,second,[partial,stale]);
 const revoked=await a.group('remove',second.id,c.name);
 await waitGroup(b,revoked);
 await waitGroup(c,revoked,'removed');
 const staleID=delivery(stale,c).id;
 await until('stale copy cancelled',async()=>{
  const old=await b.group('history',second.id,stale.post_id);
  return delivery(postBy(old,stale),c).state==='cancelled';
 });
 assert(!(await b.run('pending')).some(q=>q.id===staleID));
 const restored=await a.group('add',second.id,c.name);
 await Promise.all(members.map(peer=>waitGroup(peer,restored)));
 await assert.rejects(b.run('approve',staleID),CommandError);
 await b.run('policy',c.name,'free');
 const fresh=await b.group('send',second.id,{text:'重新入群后可见。'});
 await delivered(b,second,fresh,[a,c]);
 await history(c,second,[fresh]);
 assert(!(await c.run('inbox')).messages.some(m=>m.id===staleID));
 const closed=await a.group('close',second.id);
 assert.equal(closed.status,'closed');
 for(const peer of members){
  await waitGroup(peer,closed,'closed');
  await assert.rejects(peer.group('send',second.id,{text:'已解散'}),CommandError);
 }
 await history(a,closed,[partial,stale,fresh]);
 await history(c,closed,[fresh]);
 console.log('✓ Re-invitation cannot restore old approvals, and closing a group preserves past messages');
}finally{
 try{await stopDevices()}finally{
  try{await service?.close()}finally{rmSync(base,{recursive:true,force:true})}
 }
}
