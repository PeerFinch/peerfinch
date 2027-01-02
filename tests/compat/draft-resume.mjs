// node tests/compat/draft-resume.mjs [--binary PATH]
// Three temporary signed-out chats, with foreground receivers on one device.
// All posts, policy decisions and files belong to this test.
import assert from 'node:assert/strict';
import {execFile,execFileSync,spawn} from 'node:child_process';
import {createHash,randomUUID} from 'node:crypto';
import {once} from 'node:events';
import {existsSync,lstatSync,mkdirSync,mkdtempSync,readdirSync,readFileSync,realpathSync,rmSync,writeFileSync} from 'node:fs';
import {createServer} from 'node:net';
import {tmpdir} from 'node:os';
import {dirname,join,resolve,sep} from 'node:path';
import {setTimeout as pause} from 'node:timers/promises';
import {parseArgs,promisify} from 'node:util';

const {values}=parseArgs({options:{binary:{type:'string'}}});
const supplied=values.binary ?? process.env.PEERFINCH_BINARY;
const home=realpathSync(mkdtempSync(join(tmpdir(),'pf-resume-')));
const project=join(home,'PRIVATE_project');
const bin=supplied?resolve(supplied):join(home,process.platform==='win32'?'client.exe':'client');
const exec=promisify(execFile),receivers=[];
let calls=0;
const guard=createServer(socket=>{calls++;socket.destroy()});
const refused=err=>err.code===1 && err.stdout==='' && !!err.stderr && !/PRIVATE_|[a-f0-9]{32}/.test(err.stderr);

function chat(name){
  const local='http://127.0.0.1:'+guard.address().port;
  const env={HOME:home,USERPROFILE:home,APPDATA:home,LOCALAPPDATA:home,CODEX_HOME:home,
    XDG_CONFIG_HOME:home,XDG_DATA_HOME:home,XDG_CACHE_HOME:home,XDG_STATE_HOME:home,
    TMPDIR:home,TEMP:home,TMP:home,PATH:home,CODEX_THREAD_ID:randomUUID(),
    SYSTEMROOT:process.env.SYSTEMROOT,WINDIR:process.env.WINDIR,HTTP_PROXY:local,HTTPS_PROXY:local,
    PEERFINCH_CONNECT:local,PEERFINCH_SERVER:local,PEERFINCH_ACCOUNT_ORIGIN:local};
  const opts={cwd:project,env,windowsHide:true};
  const run=async(...args)=>{
    const input=typeof args.at(-1)==='object'?JSON.stringify(args.pop()):undefined;
    const call=exec(bin,args,{...opts,timeout:20000,killSignal:'SIGKILL'});
    call.child.stdin.end(input);
    const {stdout,stderr}=await call;
    assert.equal(stderr,'');
    return JSON.parse(stdout||'null');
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
  const child=spawn(bin,['as',self.name,'connect'],{...self.opts,timeout:120000,killSignal:'SIGKILL'});
  const closed=once(child,'close');
  child.stdout.resume();
  child.stderr.resume();
  receivers.push(async()=>{
    const timer=setTimeout(()=>child.kill('SIGKILL'),5000);
    try{
      child.stdin.end();
      assert.deepEqual(await closed,[0,null]);
    }finally{clearTimeout(timer)}
  });
  const deadline=Date.now()+15000;
  while(!await self.online()){
    assert(child.exitCode===null && Date.now()<deadline,'Receiver did not start for '+self.name);
    await pause(75);
  }
}

async function stopAll(){
  const results=await Promise.allSettled(receivers.splice(0).map(stop=>stop()));
  for(const r of results)if(r.status==='rejected')throw r.reason;
}

// A read must leave the group index, saved mail, queues and share folders intact.
function records(team){
  const folders=['groups','sent','outbox','pending','decisions','cancelled','inbox','share'];
  return team.map(self=>folders.map(folder=>{
    const dir=join(dirname(self.share),folder);
    return readdirSync(dir,{recursive:true}).sort().filter(f=>lstatSync(join(dir,f)).isFile())
      .map(f=>[f,createHash('sha256').update(readFileSync(join(dir,f))).digest('hex')]);
  }));
}

async function exercise(lead,writer,editor){
  const team=[lead,writer,editor],title='周末读书会 A';
  for(const self of team){
    const card=await self.run('join',self.name,'--here');
    assert.equal(card.name,self.name);
    self.share=realpathSync(card.share_directory);
    assert(self.share.startsWith(home+sep));
    assert.equal((await self.run('account','status')).status,'signed_out');
    await connect(self);
  }
  const room=await lead.group('create','周刊',writer.name,editor.name);
  async function post(self,body,action='send',blocked){
    const sent=await self.group(action,room.id,body);
    assert(sent.post_id);
    assert.deepEqual(sent.deliveries.map(d=>d.to).sort(),team.filter(m=>m!==self).map(m=>m.name).sort());
    for(const d of sent.deliveries){
      if(d.to===blocked?.name)assert.deepEqual([d.state,d.id],['unavailable',undefined]);
      else assert.deepEqual([d.state,d.route,!!d.id],['delivered','local',true]);
    }
    return sent;
  }
  const resume=async(self,query={},group=room.id)=>{
    const page=await self.group('draft',group,'--resume',{title,...query});
    assert.deepEqual([page.group_id,page.title],[group,query.title??title]);
    assert.doesNotMatch(JSON.stringify(page),/PRIVATE_|"(text|files|received_id|members|comments|task|mentions|merge_guard|publish_guard)"/);
    return page;
  };
  const task=(self,body)=>post(self,body,'task');
  const brief=join(project,'brief.txt');
  writeFileSync(brief,'PRIVATE_prepare a weekend announcement');
  const {post_id:task_id}=await task(lead,{op:'start',text:readFileSync(brief,'utf8'),review:true,
    assignments:{[writer.name]:'PRIVATE_opening',[editor.name]:'PRIVATE_heading'}});
  for(const op of ['contribute','review']){
    for(const self of [writer,editor])await task(self,{op,task_id,text:'PRIVATE_'+op+' '+self.name});
  }
  const finish=await task(lead,{op:'finish',task_id,text:'PRIVATE_周六下午两点见。'});
  const status=await lead.group('task',room.id,{op:'status',task_id});
  assert.deepEqual([status.phase,status.summary.post_id],['finished',finish.post_id]);
  assert.equal((await resume(lead)).state,'not_found','A task finish alone must not create a draft');
  const first=await post(lead,{title,text:status.summary.text,reply_to:finish.post_id});
  const source={task_id,finish_post_id:finish.post_id,first_post_id:first.post_id};
  const note=await post(editor,{reply_to:first.post_id,text:'PRIVATE_Which room?'});
  await post(lead,{reply_to:note.post_id,text:'PRIVATE_Room two.'});
  const file='PRIVATE_schedule.txt';
  writeFileSync(join(writer.share,file),'PRIVATE_attachment contents');
  await post(writer,{reply_to:first.post_id,files:[file]});
  const parents=[first.post_id];
  const left=await post(lead,{title,parents,text:'PRIVATE_Include room two.'});
  await post(editor,{reply_to:left.post_id,text:'PRIVATE_Keep the time.'});
  // Only the writer can see that this branch never reached the editor.
  await writer.as('policy',editor.name,'blocked');
  const right=await post(writer,{title,parents,text:'PRIVATE_Change the time.',files:[file]},'send',editor);
  await writer.as('policy',editor.name,'free');
  await post(editor,{title:title+' 附录',text:'PRIVATE_another draft'});
  await post(lead,{text:'PRIVATE_unlinked '+title});
  // Matching title and full text in another group cannot establish a task link.
  const other=await lead.group('create','另一组',writer.name);
  const unrelated=await lead.group('send',other.id,{title,text:status.summary.text});
  assert.equal(unrelated.deliveries[0].state,'delivered');
  for(const sent of [left,right]){
    const linked=await writer.group('draft',room.id,'--task-source',{title,post_id:sent.post_id});
    assert.deepEqual(linked.task_source,source);
  }

  await stopAll();
  for(const self of team)self.opts.cwd=home;
  rmSync(project,{recursive:true});
  rmSync(join(writer.share,file));
  const saved=records(team);
  const pages=[];
  for(const self of team){
    assert.equal(await self.online(),false);
    const page=await resume(self);
    pages.push(page);
    const heads=self===editor?[left]:[left,right];
    assert(page.snapshot && page.source_notice);
    assert.deepEqual([page.state,page.version_count,page.head_count,page.versions.length,page.next_before],
      [self===editor?'single':'parallel',heads.length+1,heads.length,heads.length,undefined]);
    for(const sent of heads){
      const row=page.versions.find(v=>v.post_id===sent.post_id);
      const author=sent===left?lead:writer;
      assert(row && Number.isSafeInteger(row.created) && row.created>0);
      assert.deepEqual([row.from,row.parents,row.history,row.comment_count,row.file_only_count,row.task_source,row.delivery_uncertain],
        [author.name,parents,'known',sent===left?3:2,1,source,false]);
      if(author!==self)assert.equal(row.deliveries,undefined);
      else assert.deepEqual(row.deliveries,sent.deliveries.map(({to,id='',state})=>({to,id,state,delivery_uncertain:false})));
    }
    assert.equal(await self.online(),false);
  }
  const absent=await resume(writer,{title:title.toLowerCase()});
  assert.deepEqual([absent.state,absent.version_count,absent.head_count,absent.versions],['not_found',0,0,[]]);
  const elsewhere=await resume(writer,{},other.id);
  assert.deepEqual(elsewhere.versions.map(v=>[v.post_id,v.task_source,v.comment_count]),[[unrelated.post_id,null,0]]);
  for(const extra of [{post_id:right.post_id},{before:first.post_id},{list_files:true},{for_merge:false},{include_file_replies:true}]){
    await assert.rejects(resume(writer,extra),refused);
  }
  await assert.rejects(resume(writer,{},room.name),refused);
  await assert.rejects(lead.run('as',writer.name,'group','draft',room.id,'--resume',{title}),refused);
  assert.deepEqual(records(team),saved);
  console.log('PASS Offline branches retain the exact finished task, linked discussion counts and only the author’s receipts.');

  for(const self of team)await connect(self);
  for(const [i,self] of team.entries())assert.deepEqual(await resume(self),pages[i]);
  assert.deepEqual(records(team),saved);
  assert(!existsSync(project));
  console.log('PASS Restart without the project or shared file preserves all three views and leaves mail unchanged.');

  // A real gap, with no edits to saved records. The editor has the first
  // version but cannot trace this new revision back through the missing one.
  const child=await post(lead,{title,parents:[right.post_id],text:'PRIVATE_Updated time.'});
  await post(editor,{reply_to:child.post_id,text:'PRIVATE_Confirm Friday.'});
  for(const self of [lead,editor]){
    const page=await resume(self);
    const row=page.versions.find(v=>v.post_id===child.post_id);
    assert.deepEqual(row.parents,[right.post_id]);
    assert.deepEqual([row.history,row.missing_parent_count,row.task_source,row.comment_count,row.file_only_count],
      self===editor?['partial',1,null,1,0]:['known',undefined,source,3,1]);
    const sibling=page.versions.find(v=>v.post_id===left.post_id);
    assert.deepEqual([sibling.history,sibling.task_source],['known',source]);
  }
  console.log('PASS A missing parent affects only its branch. The other branch keeps its verified source.');

  const expected=[left.post_id,child.post_id];
  for(let i=0;i<3;i++)expected.push((await post(writer,{title,parents,text:'PRIVATE_option '+i})).post_id);
  const page=await resume(writer);
  assert(page.next_before && page.snapshot);
  const cursor={before:page.next_before};
  const last=await resume(writer,cursor);
  assert.deepEqual([last.snapshot,last.next_before,last.head_count],[page.snapshot,undefined,5]);
  assert.deepEqual([...page.versions,...last.versions].map(v=>v.post_id).sort(),expected.sort());
  await assert.rejects(resume(lead,cursor),refused);
  await assert.rejects(writer.group('draft',room.id,{title,...cursor}),refused);
  await post(editor,{reply_to:note.post_id,text:'PRIVATE_Late reply.'});
  const changed=records(team);
  await assert.rejects(resume(writer,cursor),refused);
  assert.notEqual((await resume(writer)).snapshot,page.snapshot);
  assert.deepEqual(records(team),changed);
  console.log('PASS Five heads page once each. A different chat or a late reply invalidates the cursor.');
}

try{
  if(!supplied)execFileSync('go',['build','-buildvcs=false','-mod=readonly','-o',bin,'.'],{
    cwd:new URL('../../client/',import.meta.url),stdio:'inherit',timeout:120000,
    env:{...process.env,GOWORK:'off',GOPROXY:'off',GONOPROXY:'none',GOSUMDB:'off',GOTOOLCHAIN:'local',GOTELEMETRY:'off'}});
  mkdirSync(project);
  guard.listen(0,'127.0.0.1');
  await once(guard,'listening');
  await exercise(chat('qa-lead'),chat('qa-writer'),chat('qa-editor'));
  await stopAll();
  assert.equal(calls,0,'A client attempted to contact a service');
}finally{
  try{await stopAll()}finally{
    guard.close();
    rmSync(home,{recursive:true,force:true,maxRetries:5,retryDelay:150});
  }
}
