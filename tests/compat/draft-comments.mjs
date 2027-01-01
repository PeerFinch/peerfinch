// node tests/compat/draft-comments.mjs [--binary PATH]
// With no --binary, use PEERFINCH_BINARY or build with cached Go modules.
// Three scripted, signed-out chats. Restart the foreground receivers without
// rejoining. No host UI, model, background service or real account is needed.
import assert from 'node:assert/strict';
import {execFile,execFileSync,spawn} from 'node:child_process';
import {createHash,randomUUID} from 'node:crypto';
import {once} from 'node:events';
import {mkdtempSync,readdirSync,readFileSync,realpathSync,rmSync,writeFileSync} from 'node:fs';
import {createServer} from 'node:net';
import {tmpdir} from 'node:os';
import {dirname,join,resolve,sep} from 'node:path';
import {setTimeout as pause} from 'node:timers/promises';
import {parseArgs,promisify} from 'node:util';

const {values}=parseArgs({options:{binary:{type:'string'}}});
const supplied=values.binary ?? process.env.PEERFINCH_BINARY;
const home=realpathSync(mkdtempSync(join(tmpdir(),'pf-comments-')));
const bin=supplied?resolve(supplied):join(home,process.platform==='win32'?'cli.exe':'cli');
const exec=promisify(execFile),receivers=[];
let serviceCalls=0;
const guard=createServer(socket=>{serviceCalls++;socket.destroy()});

function chat(name){
  const local='http://127.0.0.1:'+guard.address().port;
  const env={HOME:home,USERPROFILE:home,APPDATA:home,LOCALAPPDATA:home,CODEX_HOME:home,
    TMPDIR:home,TEMP:home,TMP:home,PATH:home,CODEX_THREAD_ID:randomUUID(),
    XDG_CONFIG_HOME:home,XDG_DATA_HOME:home,XDG_CACHE_HOME:home,XDG_STATE_HOME:home,
    SYSTEMROOT:process.env.SYSTEMROOT,WINDIR:process.env.WINDIR,HTTP_PROXY:local,HTTPS_PROXY:local,
    PEERFINCH_CONNECT:local,PEERFINCH_SERVER:local,PEERFINCH_ACCOUNT_ORIGIN:local};
  const opts={cwd:home,env,windowsHide:true};
  const run=async(...args)=>{
    const input=typeof args.at(-1)==='object'?JSON.stringify(args.pop()):undefined;
    const call=exec(bin,args,{...opts,timeout:20000});
    call.child.stdin.end(input);
    const {stdout,stderr}=await call;
    assert.equal(stderr,'');
    return JSON.parse(stdout);
  };
  const as=(...args)=>run('as',name,...args);
  const group=(...args)=>as('group',...args);
  const online=async()=>{
    const state=await run('current');
    assert.deepEqual([state.name,state.alerts_active,state.background_verified],[name,false,false]);
    return state.endpoint_running;
  };
  return {name,opts,run,as,group,online};
}

async function connect(self){
  const child=spawn(bin,['as',self.name,'connect'],{...self.opts,timeout:90000});
  const closed=once(child,'close');
  child.stdout.resume();
  child.stderr.resume();
  receivers.push(async()=>{
    child.stdin.end();
    assert.deepEqual(await closed,[0,null]);
  });
  const deadline=Date.now()+15000;
  while(!await self.online()){
    assert(child.exitCode===null && Date.now()<deadline,'Receiver did not start for '+self.name);
    await pause(75);
  }
}

async function stopAll(){
  const results=await Promise.allSettled(receivers.splice(0).map(close=>close()));
  for(const r of results)if(r.status==='rejected')throw r.reason;
}

// Compare the saved copies and the queues. A read that sent, queued or
// requested approval for a post must fail even while all receivers are down.
function mail(team){
  return team.map(self=>['sent','outbox','pending','decisions','cancelled','inbox'].map(folder=>{
    const dir=join(self.root,folder);
    return readdirSync(dir).sort().map(f=>[f,createHash('sha256').update(readFileSync(join(dir,f))).digest('hex')]);
  }));
}

async function exercise(author,editor,reviewer){
  const team=[author,editor,reviewer],title='Saturday reading club';
  for(const self of team){
    const card=await self.run('join',self.name,'--here');
    assert.equal(card.name,self.name);
    self.share=realpathSync(card.share_directory);
    self.root=dirname(self.share);
    assert(self.root.startsWith(home+sep));
    assert.equal((await self.run('account','status')).status,'signed_out');
    await connect(self);
  }
  const room=await author.group('create','Club newsletter',editor.name,reviewer.name);
  async function post(sender,body){
    const sent=await sender.group('send',room.id,body);
    assert(sent.post_id);
    assert.deepEqual(sent.deliveries.map(d=>d.to).sort(),team.filter(m=>m!==sender).map(m=>m.name).sort());
    for(const d of sent.deliveries)assert.deepEqual([d.state,d.route,d.delivery_uncertain],['delivered','local',undefined]);
    return sent.post_id;
  }
  const publish=(sender,text,...parents)=>post(sender,{title,text,parents});
  const reply=(sender,reply_to,text)=>post(sender,{reply_to,text});
  const draft=()=>author.group('draft',room.id,{title});
  const comments=(post_id,options={})=>author.group('draft',room.id,'--comments',{title,post_id,...options});
  const original=await publish(author,'Saturday in Room 1.');
  const early=await reply(reviewer,original,'Keep the opening.');
  const left=await publish(author,'Meet the neighbors on Saturday in Room 1.',original);
  const right=await publish(editor,'Saturday in Room 1. Register in advance.',original);
  const preview=await editor.group('draft',room.id,{title,for_merge:true});
  assert.deepEqual(preview.versions.map(v=>v.post_id).sort(),[left,right].sort());
  assert.deepEqual([...preview.recipients].sort(),[author.name,reviewer.name].sort());
  assert(preview.merge_guard);
  const merged=await post(editor,{title,text:'Meet the neighbors on Saturday in Room 1. Register in advance.',
    parents:[left,right],merge_guard:preview.merge_guard});
  const changes='Use Room 2 and add the Friday 18:00 deadline.';
  const review=await reply(reviewer,merged,changes);
  const question=await reply(editor,review,'PRIVATE_Are walk-ins allowed?');
  const answer=await reply(reviewer,question,'PRIVATE_No walk-ins.');
  const updated=await publish(editor,'Meet the neighbors on Saturday in Room 2. Register in advance.',merged);
  const adjacent=await post(editor,{title:title+' artwork',text:'PRIVATE_cover'});
  await reply(reviewer,adjacent,'PRIVATE_change the cover');
  await post(reviewer,{text:title+' PRIVATE_unlinked'});

  await stopAll();
  const offline=mail(team);
  for(const self of team)assert.equal(await self.online(),false);
  // The other author's review is missing from my personal catch-up and from
  // the latest revision's own thread. Use the selected version's ancestry.
  const summary=await author.as('follow-up','--group-names');
  assert.deepEqual(summary.group_posts.map(p=>p.post_id),[early]);
  const head=await draft();
  assert.deepEqual(head.versions.map(v=>v.post_id),[updated]);
  assert.match(head.versions[0].text,/Room 2/);
  assert.doesNotMatch(head.versions[0].text,/18:00/);
  const thread=id=>author.group('history',room.id,'--thread',id);
  assert.deepEqual((await thread(updated)).messages.map(m=>m.post_id),[updated]);
  const found=await comments(head.versions[0].post_id);
  assert.deepEqual([found.group_id,found.title,found.post_id,found.from,found.version_count,
    found.merge_count,found.other_versions,found.comment_count,found.next_before],
    [room.id,title,updated,editor.name,5,1,false,2,undefined]);
  const byID=new Map(found.comments.map(m=>[m.post_id,m]));
  assert.equal(found.comments.length,2);
  for(const [id,version,writer,text] of [[early,original,author,'Keep the opening.'],[review,merged,editor,changes]]){
    const m=byID.get(id);
    assert.deepEqual([m.from,m.reply_to,m.version_from,m.text],[reviewer.name,version,writer.name,text]);
    assert(m.created>0 && m.version_created>0);
  }
  assert.doesNotMatch(JSON.stringify(found),/PRIVATE_|Meet the neighbors/);
  // Ask explicitly for the discussion. This includes the two nested replies
  // on the merged ancestor, without a second thread query or another draft.
  const feedback=(post_id,options={})=>author.group('draft',room.id,'--discussion',{title,post_id,...options});
  const complete=await feedback(updated);
  assert.equal(complete.includes_replies,true);
  assert.match(complete.snapshot,/^[a-f0-9]{32}$/);
  assert.notEqual(complete.snapshot,found.snapshot);
  assert.equal(complete.comment_count,4);
  assert.deepEqual(complete.comments.map(m=>m.post_id).sort(),[early,review,question,answer].sort());
  const branchAnswer=complete.comments.find(m=>m.post_id===answer);
  assert.deepEqual([branchAnswer.version_post_id,branchAnswer.reply_to,branchAnswer.depth,branchAnswer.text],
    [merged,question,3,'PRIVATE_No walk-ins.']);
  assert.doesNotMatch(JSON.stringify(complete),/cover|PRIVATE_unlinked|Meet the neighbors/);
  const discussion=await thread(review);
  assert.equal(discussion.thread_root,merged);
  const nested=discussion.messages.find(m=>m.post_id===answer);
  assert.deepEqual([nested.reply_to,nested.text],[question,'PRIVATE_No walk-ins.']);
  const refused=err=>err.code===1 && err.stdout==='' && !!err.stderr && !/PRIVATE_/.test(err.stderr);
  await assert.rejects(comments(adjacent),refused);
  await assert.rejects(comments(review),refused);
  assert.equal(await author.online(),false);
  assert.deepEqual(mail(team),offline);
  console.log('PASS Offline coauthor found two earlier notes. A discussion review also found the nested answer on the same version.');

  for(const self of team)await connect(self);
  const restarted=mail(team);
  assert.deepEqual(await comments(updated),found);
  assert.deepEqual(await feedback(updated),complete);
  assert.deepEqual(mail(team),restarted);
  // Scripted owner approvals for the correction and the extra test posts.
  const next={title,text:'Room 2 on Saturday. Register by Friday 18:00.',parents:[updated]};
  const proposal=await author.group('prepare',room.id,next);
  assert.equal(proposal.discussion_snapshots[updated],complete.snapshot);
  assert.deepEqual([...proposal.recipients].sort(),[editor.name,reviewer.name].sort());
  assert.deepEqual(mail(team),restarted);
  const correction=await author.group('publish',room.id,{...next,publish_guard:proposal.publish_guard});
  assert.deepEqual(correction.deliveries.map(d=>d.state),['delivered','delivered']);
  const final=correction.post_id;
  assert(final);
  const checked=await reply(reviewer,final,'Both changes are present.');
  const onLeft=await reply(reviewer,left,'Keep this greeting.');
  const file='PRIVATE_report.txt';
  writeFileSync(join(reviewer.share,file),'PRIVATE_attachment body',{flag:'wx',mode:0o600});
  const onRight=await post(reviewer,{reply_to:right,text:'This explains registration.',files:[file]});
  const alternative=await publish(editor,'PRIVATE_Afternoon edition.',left);
  const unrelated=await reply(reviewer,alternative,'PRIVATE_Only for the afternoon edition.');
  const online=mail(team);
  assert.deepEqual((await draft()).versions.map(m=>m.post_id).sort(),[alternative,final].sort());
  const first=await comments(final);
  assert(first.next_before);
  const second=await comments(final,{before:first.next_before});
  assert.deepEqual([first.comments.length,second.comments.length,second.next_before],[4,1,undefined]);
  for(const page of [first,second]){
    assert.deepEqual([page.post_id,page.version_count,page.merge_count,page.other_versions,page.comment_count],
      [final,6,1,true,5]);
    assert.doesNotMatch(JSON.stringify(page),/PRIVATE_|"(files|members|deliveries|id|task|mentions|resolved)"/);
  }
  const ids=rows=>rows.map(m=>m.post_id).sort();
  const all=[...first.comments,...second.comments];
  assert.deepEqual(ids(all),[early,review,checked,onLeft,onRight].sort());
  assert.equal(all.find(m=>m.post_id===onRight).text,'This explains registration.');
  assert.equal(all.find(m=>m.post_id===checked).reply_to,final);
  const branch=await comments(alternative);
  assert.deepEqual(ids(branch.comments),[early,onLeft,unrelated].sort());
  await assert.rejects(comments(alternative,{before:first.next_before}),refused);
  await assert.rejects(feedback(final,{before:first.next_before}),refused);
  const current=await feedback(final);
  const earlier=await feedback(final,{before:current.next_before});
  assert.equal(earlier.snapshot,current.snapshot);
  assert.equal(current.comment_count,7);
  assert.deepEqual(ids([...current.comments,...earlier.comments]),[...ids(all),question,answer].sort());
  assert.doesNotMatch(JSON.stringify([current,earlier]),/PRIVATE_(Only|report|Afternoon|attachment)/);
  await assert.rejects(comments(final,{before:current.next_before}),refused);
  assert.deepEqual(mail(team),online);
  const both={title,text:'Two sessions on Saturday. Register by Friday 18:00.',parents:[final,alternative]};
  const previewBoth=await author.group('prepare',room.id,both);
  assert.equal(previewBoth.discussion_snapshots[final],current.snapshot);
  const approved={...both,publish_guard:previewBoth.publish_guard};
  await reply(reviewer,final,'Late note for this version.');
  const changed=mail(team);
  await assert.rejects(comments(final,{before:first.next_before}),refused);
  assert.equal((await comments(final)).comment_count,6);
  await assert.rejects(feedback(final,{before:current.next_before}),refused);
  assert.notEqual((await feedback(final)).snapshot,current.snapshot);
  assert.deepEqual(mail(team),changed);
  await assert.rejects(author.group('publish',room.id,approved),refused);
  await assert.rejects(author.group('send',room.id,approved),refused);
  assert.deepEqual(mail(team),changed);
  const secondPass=await author.group('prepare',room.id,both);
  assert.notEqual(previewBoth.publish_guard,secondPass.publish_guard);
  const approvedAgain={...both,publish_guard:secondPass.publish_guard};
  await reply(reviewer,unrelated,'PRIVATE_Late nested reply on the other branch.');
  const refreshed=mail(team);
  await assert.rejects(author.group('publish',room.id,approvedAgain),refused);
  assert.deepEqual(mail(team),refreshed);
  const last=await author.group('prepare',room.id,both);
  assert.equal(last.discussion_snapshots[final],secondPass.discussion_snapshots[final]);
  assert.notEqual(last.discussion_snapshots[alternative],secondPass.discussion_snapshots[alternative]);
  const confirmed={...both,publish_guard:last.publish_guard};
  await reply(reviewer,adjacent,'An unrelated note.');
  const sent=await author.group('publish',room.id,confirmed);
  assert.deepEqual(sent.deliveries.map(d=>d.state),['delivered','delivered']);
  assert.deepEqual((await draft()).versions.map(v=>v.post_id),[sent.post_id]);
  console.log('PASS Reviewed recipients and text. A late nested reply stopped a merge. Unrelated chat did not.');
  console.log('PASS Restart kept the same comments. Both merge parents, shared ancestry and parallel drafts paged correctly.');
}

try{
  if(!supplied)execFileSync('go',['build','-buildvcs=false','-mod=readonly','-o',bin,'.'],{
    cwd:new URL('../../client/',import.meta.url),stdio:'inherit',env:{...process.env,GOWORK:'off',
      GOPROXY:'off',GONOPROXY:'none',GOSUMDB:'off',GOTOOLCHAIN:'local',GOTELEMETRY:'off'}});
  guard.listen(0,'127.0.0.1');
  await once(guard,'listening');
  await exercise(chat('qa-author'),chat('qa-editor'),chat('qa-reviewer'));
  await stopAll();
  assert.equal(serviceCalls,0,'A client attempted to contact a service');
  console.log('PASS Local delivery only. Reads left all mail and approval queues unchanged.');
}finally{
  try{await stopAll()}finally{
    guard.close();
    rmSync(home,{recursive:true,force:true,maxRetries:5,retryDelay:150});
  }
}
