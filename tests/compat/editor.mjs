// Run node path/to/editor.mjs from the source root. Supply PEERFINCH_BINARY
// or use Go with cached modules. The temporary volume must support hard links.
// Four synthetic chat IDs share one temporary home and signed-out account. The CLI
// uses foreground receivers only. Approval means a scripted owner decision
// between preview and send. This does not test a host UI, pending-mail policy,
// cloud service, remote transport, or an actual human's approval.
import assert from 'node:assert/strict';
import {execFile,execFileSync,spawn} from 'node:child_process';
import {createHash,randomUUID} from 'node:crypto';
import {once} from 'node:events';
import {mkdirSync,mkdtempSync,readdirSync,readFileSync,realpathSync,rmSync,writeFileSync} from 'node:fs';
import {createServer} from 'node:net';
import {tmpdir} from 'node:os';
import {dirname,join,resolve,sep} from 'node:path';
import {setTimeout as pause} from 'node:timers/promises';
import {promisify} from 'node:util';

const home=realpathSync(mkdtempSync(join(tmpdir(),'pf-editor-')));
const bin=process.env.PEERFINCH_BINARY?resolve(process.env.PEERFINCH_BINARY):
  join(home,process.platform==='win32'?'test-client.exe':'test-client');
const exec=promisify(execFile),receivers=[];
const sha256=bytes=>createHash('sha256').update(bytes).digest('hex');
let calls=0;
const guard=createServer(socket=>{calls++;socket.destroy()});

function chat(name){
  const local='http://127.0.0.1:'+guard.address().port;
  const env={HOME:home,USERPROFILE:home,APPDATA:home,LOCALAPPDATA:home,CODEX_HOME:home,
    XDG_CONFIG_HOME:home,XDG_CACHE_HOME:home,XDG_DATA_HOME:home,XDG_STATE_HOME:home,
    TMPDIR:home,TEMP:home,TMP:home,PATH:home,CODEX_THREAD_ID:randomUUID(),
    SYSTEMROOT:process.env.SYSTEMROOT,WINDIR:process.env.WINDIR,HTTP_PROXY:local,HTTPS_PROXY:local,
    PEERFINCH_CONNECT:local,PEERFINCH_SERVER:local,PEERFINCH_ACCOUNT_ORIGIN:local};
  const opts={cwd:home,env,timeout:40000,windowsHide:true};
  const run=async(...args)=>{
    const input=typeof args.at(-1)==='object'?JSON.stringify(args.pop()):undefined;
    const call=exec(bin,args,opts);
    call.child.stdin.end(input);
    const {stdout,stderr}=await call;
    assert.equal(stderr,'');
    return args[0]==='version'?stdout.trim():JSON.parse(stdout||'null');
  };
  const as=(...args)=>run('as',name,...args);
  const group=(...args)=>as('group',...args);
  const running=async()=>{
    const state=await run('current');
    assert.deepEqual([state.name,state.alerts_active,state.background_verified],[name,false,false]);
    return state.endpoint_running;
  };
  return {name,run,as,group,running,opts};
}

async function start(self){
  const card=await self.run('join',self.name,'--here');
  assert.equal(card.name,self.name);
  assert(card.account);
  self.account=card.account;
  self.share=realpathSync(card.share_directory);
  assert(self.share.startsWith(home+sep));
  assert.equal((await self.run('account','status')).status,'signed_out');
  const child=spawn(bin,['as',self.name,'connect'],{...self.opts,timeout:180000});
  const closed=once(child,'close');
  child.stdout.resume();
  child.stderr.resume();
  receivers.push(async()=>{
    child.stdin.end();
    assert.deepEqual(await closed,[0,null]);
  });
  const deadline=Date.now()+20000;
  while(!await self.running()){
    assert(child.exitCode===null && Date.now()<deadline,'Receiver failed to start for '+self.name);
    await pause(100);
  }
}

async function stopAll(){
  const results=await Promise.allSettled(receivers.splice(0).map(close=>close()));
  for(const r of results)if(r.status==='rejected')throw r.reason;
}

const names=team=>team.map(self=>self.name).sort();
function delivered(change,sender,team){
  assert.deepEqual(names(change.members),names(team));
  const recipients=names(team.filter(m=>m!==sender));
  assert.deepEqual(change.deliveries.map(d=>d.to).sort(),recipients);
  for(const d of change.deliveries){
    assert(d.id);
    assert.deepEqual([d.state,d.route,d.delivery_uncertain],['delivered','local',undefined]);
  }
}

// Compare actual saved copies as well as the CLI's view. A refusal must leave
// no delivery, queued request or approval record, even for a late joiner.
function mail(team){
  return team.map(self=>['sent','outbox','pending','decisions','cancelled','inbox'].map(folder=>{
    const dir=join(dirname(self.share),folder);
    return readdirSync(dir).sort().map(file=>[file,sha256(readFileSync(join(dir,file)))]);
  }));
}

const refused=reason=>err=>err.code===1 && err.stdout==='' && reason.test(err.stderr) &&
  !/Saturday|PRIVATE_|[a-f0-9]{32}/.test(err.stderr);

// Two ordinary attachments have identical names and lengths. Pick the earlier
// one by author and post, then use only the editor's match for the export.
async function shareFiles(a,b,post){
  const file='reading list.txt';
  async function share(self,text){
    const bytes=Buffer.from(text);
    writeFileSync(join(self.share,file),bytes,{flag:'wx',mode:0o600});
    const sent=await post(self,{text:'PRIVATE_ordinary note',files:[file]});
    const receivedID=who=>sent.deliveries.find(d=>d.to===who.name).id;
    return {self,bytes,post_id:sent.post_id,receivedID,meta:{name:file,size:bytes.length,sha256:sha256(bytes)}};
  }
  const chosen=await share(a,'Chapter 3, page 12\n');
  const later=await share(b,'Chapter 4, page 32\n');
  assert.equal(chosen.meta.size,later.meta.size);
  assert.notEqual(chosen.meta.sha256,later.meta.sha256);
  return {file,chosen,later};
}

async function verifySave(editor,room,{file,chosen,later}){
  assert.equal(await editor.running(),false);
  const find=(self,scope)=>self.group('find',room.id,{in:scope,terms:[file]});
  const result=await find(editor,'files');
  assert.deepEqual(result.group,{id:room.id,name:room.name});
  assert.equal(result.messages.length,2);
  assert.equal(result.next_before,undefined);
  for(const sent of [chosen,later]){
    const row=result.messages.find(m=>m.post_id===sent.post_id && m.from===sent.self.name);
    assert(row);
    assert.deepEqual([row.files,row.received_id,row.title,row.text,row.deliveries],
      [[sent.meta],sent.receivedID(editor),undefined,undefined,undefined]);
    assert.notEqual(row.received_id,row.post_id);
  }
  assert.doesNotMatch(JSON.stringify(result),/PRIVATE_|Chapter/);
  const sender=await find(chosen.self,'files');
  assert.equal(sender.messages.find(m=>m.post_id===chosen.post_id).received_id,undefined);
  assert.deepEqual((await find(editor,'deliveries')).messages,[]);
  console.log('PASS two same-name, equal-size attachments have distinct receipts and no assignment deliveries');

  const row=result.messages.find(m=>m.post_id===chosen.post_id);
  const other=result.messages.find(m=>m.post_id===later.post_id);
  assert.notEqual(row.received_id,other.received_id);
  const destination=join(home,'Saved copies');
  mkdirSync(destination,{mode:0o700});
  const save=(id,hash)=>editor.as('export',id,row.files[0].name,join(destination,file),'--sha256',hash);
  const digest=row.files[0].sha256;
  await assert.rejects(save(row.post_id,digest),refused(/received message unavailable/i));
  await assert.rejects(save(chosen.receivedID(later.self),digest),refused(/received message unavailable/i));
  await assert.rejects(save(other.received_id,digest),refused(/does not match/i));
  await assert.rejects(save(row.received_id,other.files[0].sha256),refused(/does not match/i));
  assert.deepEqual(readdirSync(destination),[]);
  const receipt=await save(row.received_id,digest);
  assert.deepEqual(receipt,{id:row.received_id,from:chosen.self.name,file:chosen.meta,verified:true});
  await assert.rejects(save(other.received_id,other.files[0].sha256),refused(/new export path/i));
  assert.deepEqual(readFileSync(join(destination,file)),chosen.bytes);
  assert.deepEqual(readdirSync(destination),[file]);
  console.log('PASS offline verified save matches chosen bytes, wrong IDs and SHA-256 refused, no overwrite');
}

async function exercise(a,b,editor,newcomer){
  const team=[a,b,editor],title='Saturday reading club';
  for(const self of team)await start(self);
  assert.equal(new Set(team.map(self=>self.account)).size,1);
  const room=await a.group('create','Club newsletter',b.name,editor.name);
  delivered(room,a,team);
  const post=async(self,body)=>{
    const sent=await self.group('send',room.id,body);
    assert(sent.post_id);
    delivered(sent,self,team);
    return sent;
  };
  const publish=async(self,text,parents=[])=>{
    const {post_id}=await post(self,{title,text,parents});
    return {post_id,from:self.name,text,parents};
  };
  const draft=(self,query={})=>self.group('draft',room.id,{title,...query});
  function check(page,heads,total){
    assert.deepEqual([page.group_id,page.title,page.state,page.version_count,page.head_count,
      page.versions.length,page.next_before],
      [room.id,title,heads.length===1?'single':'parallel',total,heads.length,heads.length,undefined]);
    for(const expected of heads){
      const row=page.versions.find(v=>v.post_id===expected.post_id);
      assert(row);
      assert.deepEqual([row.from,row.text,row.parents,row.current,row.delivery_uncertain],
        [expected.from,expected.text,expected.parents,true,undefined]);
    }
  }
  async function preview(heads,total){
    const page=await draft(editor,{for_merge:true});
    check(page,heads,total);
    assert.equal(page.group_name,room.name);
    assert.deepEqual([...page.recipients].sort(),names(team.filter(m=>m!==editor)));
    assert.match(page.merge_guard,/^[0-9a-f]{64}$/);
    return page;
  }
  const proposal=(page,text)=>({title:page.title,text,parents:page.versions.map(v=>v.post_id),
    merge_guard:page.merge_guard});
  const history=()=>Promise.all(team.map(self=>self.group('history',room.id)));
  async function reject(body){
    const before=await history(),records=mail(team);
    await assert.rejects(editor.group('send',room.id,body),refused(/nothing queued/i));
    assert.deepEqual(mail(team),records);
    assert.deepEqual(await history(),before);
  }

  const original=await publish(a,'Saturday at 2 in South Hall. Bring a book.');
  const left=await publish(a,'Saturday at 2 in North Hall. Bring a book.',[original.post_id]);
  const right=await publish(b,'Saturday at 2 in South Hall. Bring a book and a pen.',[original.post_id]);
  const first=await preview([left,right],3);
  const pending=proposal(first,'Saturday at 2 in North Hall. Bring a book and a pen.');
  console.log('REVIEW before correction',first.versions.find(v=>v.from===a.name).text);
  const correction=await publish(a,'Saturday at 3 in North Hall. Bring a book.',[left.post_id]);
  await reject(pending);
  const heads=[correction,right];
  const second=await preview(heads,4);
  assert.notEqual(second.merge_guard,first.merge_guard);
  console.log('REVIEW after correction',second.versions.find(v=>v.from===a.name).text);
  const finalText='Saturday at 3 in North Hall. Bring a book and a pen.';
  const corrected=proposal(second,finalText);
  await reject({...corrected,merge_guard:pending.merge_guard});
  await reject({...corrected,parents:pending.parents});
  console.log('PASS stale approval and superseded parents refused with no mail or history changes');

  // Only the audience changes here. The two current texts and parent IDs stay fixed.
  await start(newcomer);
  assert.equal(newcomer.account,a.account);
  team.push(newcomer);
  const added=await a.group('add',room.id,newcomer.name);
  delivered(added,a,team);
  await reject(corrected);
  const fresh=await preview(heads,4);
  assert.notEqual(fresh.merge_guard,second.merge_guard);
  assert.deepEqual(fresh.versions,second.versions);
  assert.deepEqual((await newcomer.group('history',room.id)).messages,[]);
  console.log('PASS unchanged versions, two recipients became three, stale approval reached nobody');

  const approved=proposal(fresh,finalText);
  const merged=await post(editor,approved);
  console.log('APPROVED for all three recipients',approved.text);
  const final={post_id:merged.post_id,from:editor.name,text:finalText,parents:approved.parents};
  await reject(approved);
  const files=await shareFiles(a,b,post);
  await stopAll();
  await verifySave(editor,room,files);
  for(const self of team){
    assert.equal(await self.running(),false);
    const page=await draft(self);
    check(page,[final],self===newcomer?1:5);
    assert.equal(page.merge_guard,undefined);
    assert.deepEqual([...page.versions[0].parents].sort(),[correction.post_id,right.post_id].sort());
    const seen=await self.group('history',room.id);
    assert.deepEqual(seen.heads[title],[merged.post_id]);
    assert.equal(seen.messages.length,self===newcomer?3:7);
    assert(!JSON.stringify(seen).includes(fresh.merge_guard));
    assert.equal(await self.running(),false);
  }
  const single=await draft(editor,{for_merge:true});
  check(single,[final],5);
  assert.deepEqual([single.merge_guard,single.recipients,single.group_name],[undefined,undefined,undefined]);
  console.log('PASS four offline readers see one merged version with the corrected parents, replay refused');
}

try{
  if(!process.env.PEERFINCH_BINARY)execFileSync('go',['build','-buildvcs=false','-mod=readonly','-o',bin,'.'],{
    cwd:'client',stdio:'inherit',env:{...process.env,GOWORK:'off',GOPROXY:'off',GONOPROXY:'none',
      GOSUMDB:'off',GOTOOLCHAIN:'local',GOTELEMETRY:'off'}});
  guard.listen(0,'127.0.0.1');
  await once(guard,'listening');
  const editor=chat('qa-editor');
  console.log('PeerFinch',await editor.run('version'),process.platform,process.arch);
  await exercise(chat('qa-author'),chat('qa-writer'),editor,chat('qa-reader'));
  assert.equal(calls,0,'A client attempted to contact a service');
  console.log('PASS all deliveries local, zero service connections, all foreground receivers stopped');
}finally{
  try{await stopAll()}finally{
    guard.close();
    rmSync(home,{recursive:true,force:true,maxRetries:5,retryDelay:150});
  }
}
