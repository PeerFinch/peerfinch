// node tests/compat/group-draft.mjs (optional PEERFINCH_BINARY)
// Three temporary bound chats. Only local foreground receivers handle mail.
import assert from 'node:assert/strict';
import {execFile,execFileSync,spawn} from 'node:child_process';
import {randomUUID} from 'node:crypto';
import {once} from 'node:events';
import {mkdtempSync,realpathSync,rmSync,writeFileSync} from 'node:fs';
import {createServer} from 'node:net';
import {tmpdir} from 'node:os';
import {join,resolve,sep} from 'node:path';
import {setTimeout as pause} from 'node:timers/promises';
import {promisify} from 'node:util';

const home=mkdtempSync(join(tmpdir(),'pf-group-draft-'));
const bin=process.env.PEERFINCH_BINARY?resolve(process.env.PEERFINCH_BINARY):
  join(home,process.platform==='win32'?'test-client.exe':'test-client');
const exec=promisify(execFile),sessions=[];
let serviceCalls=0;
const guard=createServer(socket=>{serviceCalls++;socket.destroy()});
const refused=e=>e.code===1 && !e.stdout && !!e.stderr && !/PRIVATE_|DRAFT_/.test(e.stderr);

function chat(name,alias){
  const local='http://127.0.0.1:'+guard.address().port;
  const env={HOME:home,USERPROFILE:home,APPDATA:home,LOCALAPPDATA:home,XDG_CONFIG_HOME:home,
    TMPDIR:home,TEMP:home,TMP:home,PATH:home,CODEX_HOME:home,CODEX_THREAD_ID:randomUUID(),
    SYSTEMROOT:process.env.SYSTEMROOT,PEERFINCH_CONNECT:local,PEERFINCH_SERVER:local,PEERFINCH_ACCOUNT_ORIGIN:local};
  const opts={cwd:home,env,timeout:40000};
  const run=async(...args)=>{
    const input=typeof args.at(-1)==='object'?JSON.stringify(args.pop()):undefined;
    const call=exec(bin,args,opts);
    call.child.stdin.end(input);
    const {stdout,stderr}=await call;
    assert.doesNotMatch(stderr,/PRIVATE_|DRAFT_/);
    return JSON.parse(stdout||'null');
  };
  const as=(...args)=>run('as',name,...args);
  const group=(...args)=>as('group',...args);
  const running=async()=>{
    const state=await run('current');
    assert.deepEqual([state.name,state.alerts_active,state.background_verified],[name,false,false]);
    return state.endpoint_running;
  };
  return {name,alias,opts,run,as,group,running};
}

async function start(self){
  const card=await self.run('join',self.name,'--here');
  self.share=realpathSync(card.share_directory);
  assert(self.share.startsWith(realpathSync(home)+sep));
  await self.as('alias','self',self.alias);
  const child=spawn(bin,['as',self.name,'connect'],{...self.opts,timeout:180000});
  const closed=once(child,'close');
  sessions.push(async()=>{
    child.stdin.end();
    assert.deepEqual(await closed,[0,null]);
  });
  const deadline=Date.now()+15000;
  while(!await self.running()){
    assert(child.exitCode===null && Date.now()<deadline,'Receiver failed to start');
    await pause(100);
  }
}

async function stopAll(){
  const results=await Promise.allSettled(sessions.splice(0).map(close=>close()));
  for(const r of results)if(r.status==='rejected')throw r.reason;
}

async function exercise(a,b,c){
  const team=[a,b,c],title='切换·说明 A';
  for(const self of team)await start(self);
  const room=await a.group('create','编辑部',b.name,c.name);
  const other=await a.group('create','PRIVATE_ROOM',b.name);
  async function post(self,group,body){
    const sent=await self.group('send',group.id,body);
    assert(sent.post_id);
    const others=group.members.filter(m=>m.name!==self.name).map(m=>m.name);
    assert.deepEqual(sent.deliveries.map(d=>d.to).sort(),others.sort());
    for(const d of sent.deliveries)assert.deepEqual([d.state,d.route],['delivered','local']);
    return sent.post_id;
  }
  async function publish(self,text,parents=[],files=[]){
    const post_id=await post(self,room,{title,text,parents,files});
    return {post_id,from:self.name,display_name:self.alias,text,parents,file_count:files.length};
  }
  const file='PRIVATE_attachment.txt';
  writeFileSync(join(a.share,file),'PRIVATE_file_contents',{flag:'wx'});
  const root=await publish(a,'DRAFT_第一稿。',[],[file]);
  const [left,right]=await Promise.all([
    publish(b,'DRAFT_改开头。\n第二段保留。',[root.post_id]),
    publish(c,'DRAFT_补充配图说明。',[root.post_id])
  ]);
  assert.notEqual(left.post_id,right.post_id);
  const adjacent=await post(a,room,{title:title+' 附录',text:'PRIVATE_appendix'});
  const ordinary=await post(b,room,{reply_to:root.post_id,text:'PRIVATE_comment '+title});
  const elsewhere=await post(a,other,{title,text:'PRIVATE_other_group'});
  const direct=await c.as('send','@'+a.name,{text:'PRIVATE_direct '+title});
  assert.deepEqual([direct.state,direct.route],['delivered','local']);

  // Match by exact title and group, even when newer posts mention the draft.
  const unrelated=[adjacent,ordinary,elsewhere,direct.id];
  const read=(self,query,group=room.id)=>self.group('draft',group,query);
  function check(page,heads,total,selected=heads,expectedTitle=title){
    const state=['not_found','single','parallel'][heads.length];
    assert.deepEqual([page.state,page.group_id,page.title,page.head_count,page.version_count],
      [state,room.id,expectedTitle,heads.length,total]);
    const output=JSON.stringify(page);
    assert.doesNotMatch(output,/PRIVATE_|附录|"members"|"deliveries"|"files"|"fingerprint"/);
    for(const id of unrelated)assert(!output.includes(id),'Unexpected unrelated ID');
    assert.doesNotMatch(JSON.stringify({...page,versions:[]}),/DRAFT_/);
    assert.equal(page.next_before,undefined);
    assert.equal(page.versions.length,selected.length);
    for(const expected of selected){
      const row=page.versions.find(v=>v.post_id===expected.post_id);
      assert(row && Number.isSafeInteger(row.created) && row.created>0);
      assert.deepEqual({parents:[],file_count:0,...row},
        {...expected,created:row.created,current:heads.includes(expected)});
    }
  }
  const heads=[left,right];
  check(await read(a,{title},room.name),heads,3);
  check(await read(b,{title,post_id:root.post_id}),heads,3,[root]);
  check(await read(c,{title,post_id:left.post_id}),heads,3,[left]);
  const missing=title.toLowerCase();
  check(await read(a,{title:missing}),[],0,[],missing);
  for(const post_id of unrelated)await assert.rejects(read(a,{title,post_id}),refused);
  await assert.rejects(read(a,{title,before:adjacent}),refused);
  await assert.rejects(read(chat(a.name),{title}),refused);
  console.log('PASS parallel revisions, exact title, one earlier version, aliases and scoped post IDs');

  const invalid={title:'切换 · 说明'};
  const titleHint=e=>refused(e) && /spaces around punctuation/i.test(e.stderr);
  await assert.rejects(read(a,invalid),titleHint);
  await assert.rejects(a.group('send',room.id,{...invalid,text:'PRIVATE_invalid'}),titleHint);
  console.log('PASS draft and send explain spaces around title punctuation');

  const merged=await publish(a,'DRAFT_改开头并补充配图说明。',heads.map(v=>v.post_id));
  await stopAll();
  for(const self of team){
    assert.equal(await self.running(),false);
    check(await read(self,{title}),[merged],4);
    check(await read(self,{title,post_id:right.post_id}),[merged],4,[right]);
    assert.equal(await self.running(),false);
  }
  console.log('PASS all three chats read one merged draft and a superseded branch offline');
}

try{
  if(!process.env.PEERFINCH_BINARY)execFileSync('go',['build','-buildvcs=false','-mod=readonly','-o',bin,'.'],{
    cwd:'client',stdio:'inherit',env:{...process.env,GOWORK:'off',GOPROXY:'off',GONOPROXY:'none',GOTOOLCHAIN:'local'}});
  guard.listen(0,'127.0.0.1');
  await once(guard,'listening');
  await exercise(chat('qa-editor','主编'),chat('qa-writer','撰稿人'),chat('qa-art','设计师'));
  assert.equal(serviceCalls,0,'External service attempted');
}finally{
  try{await stopAll()}finally{
    guard.close();
    rmSync(home,{recursive:true,force:true,maxRetries:4,retryDelay:150});
  }
}
