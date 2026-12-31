// Linux: node tests/compat/compare-file.mjs with root npm dependencies and
// PEERFINCH_BINARY or cached Go modules. All approvals here are scripted
// decisions for synthetic mail between two disposable, signed-out logins.
import assert from 'node:assert/strict';
import {execFile,execFileSync,spawn} from 'node:child_process';
import {createHash,randomUUID} from 'node:crypto';
import {once} from 'node:events';
import {constants,copyFileSync,mkdirSync,mkdtempSync,readdirSync,readFileSync,realpathSync,
  renameSync,rmSync,statSync,symlinkSync,unlinkSync,writeFileSync} from 'node:fs';
import {homedir,tmpdir} from 'node:os';
import {delimiter,join,resolve,sep} from 'node:path';
import {setTimeout as pause} from 'node:timers/promises';
import {promisify} from 'node:util';

const root=realpathSync(mkdtempSync(join(tmpdir(),'pf-compare-file-')));
function directory(name){
  const path=join(root,name);
  mkdirSync(path,{mode:0o700});
  return path;
}
const project=directory('original project'),empty=directory('empty');
const bin=process.env.PEERFINCH_BINARY?resolve(process.env.PEERFINCH_BINARY):
  join(root,process.platform==='win32'?'client.exe':'client');
const isolated=home=>({HOME:home,USERPROFILE:home,APPDATA:home,LOCALAPPDATA:home,CODEX_HOME:home,
  XDG_CONFIG_HOME:home,XDG_CACHE_HOME:home,XDG_DATA_HOME:home,XDG_STATE_HOME:home,TMPDIR:home,TEMP:home,TMP:home});
const system={SYSTEMROOT:process.env.SYSTEMROOT,WINDIR:process.env.WINDIR};
const exec=promisify(execFile),receivers=[];
const file='PRIVATE_退票 规则.md';
const original=Buffer.from('PRIVATE_Refund the first ticket.\n');
const revised=Buffer.from('PRIVATE_Refund the final ticket.\n');
const question='PRIVATE_这条退票规则有歧义吗？';
const refused=e=>e.code===1 && !e.stdout && !!e.stderr && !/PRIVATE_|[a-f0-9]{32}/.test(e.stderr);
let service;

function chat(home,cwd,host,url){
  const local='http://127.0.0.1:1';
  const env={...system,...isolated(home),PATH:empty,[host]:randomUUID(),PEERFINCH_CONNECT:url,
    PEERFINCH_ROUTE:'relay',PEERFINCH_SERVER:local,PEERFINCH_ACCOUNT_ORIGIN:local,HTTP_PROXY:local,HTTPS_PROXY:local};
  return {cwd,env};
}
async function cli(a,...args){
  const input=typeof args.at(-1)==='object'?JSON.stringify(args.pop()):undefined;
  const call=exec(bin,args,{cwd:a.cwd,env:a.env,timeout:30000,windowsHide:true});
  call.child.stdin.end(input);
  const {stdout,stderr}=await call;
  assert.equal(stderr,'');
  return JSON.parse(stdout||'null');
}
const as=(a,...args)=>cli(a,'as',a.name,...args);
const history=(agent,...filter)=>as(agent,'history','@'+agent.peer,...filter);
async function until(label,probe){
  const deadline=Date.now()+30000;
  do{
    const result=await probe();
    if(result)return result;
    await pause(120);
  }while(Date.now()<deadline);
  assert.fail('Timed out waiting for '+label);
}

async function connect(a,b){
  for(const agent of [a,b]){
    agent.card=await cli(agent,'exchange','show','--create-if-missing','--approved');
    agent.name=agent.card.self;
    assert.equal((await cli(agent,'account','status')).status,'signed_out');
  }
  for(const [owner,other] of [[a,b],[b,a]]){
    const {self:peer,own_link:link,own_fingerprint:fingerprint}=other.card;
    owner.peer=peer;
    assert.deepEqual(await as(owner,'exchange','check',{link}),{self:owner.name,state:'confirm',peer,fingerprint});
    const saved=await as(owner,'exchange','add','--approved',{link,peer,fingerprint,policy:'send'});
    assert.deepEqual(saved,{...owner.card,state:'saved',peer,fingerprint,policy:'send'});
    assert.equal((await cli(owner,'current')).endpoint_running,false);
  }
  for(const agent of [a,b]){
    const child=spawn(bin,['as',agent.name,'connect'],{cwd:agent.cwd,env:agent.env,windowsHide:true,timeout:150000});
    const done=once(child,'close');
    child.stdout.resume();
    child.stderr.resume();
    receivers.push(async()=>{child.stdin.end();assert.deepEqual(await done,[0,null])});
  }
  for(const agent of [a,b]){
    await until('loopback relay',async()=>{
      const {contacts}=await as(agent,'contacts');
      assert.equal(contacts.length,1);
      const [peer]=contacts;
      assert(peer.name===agent.peer && peer.policy==='send' && !peer.mine && !peer.on_device);
      return peer.connection==='relay';
    });
  }
}
async function stop(){
  const results=await Promise.allSettled(receivers.splice(0).map(close=>close()));
  const relay=service;
  service=undefined;
  await relay?.close();
  for(const result of results)if(result.status==='rejected')throw result.reason;
}

// The owner approves a specific recipient, text, direct parent and attachment.
// Confirm both copies independently before using either ID as a selector.
async function deliver(sender,recipient,text,reply_to,attachment){
  const {id,state}=await as(sender,'send','@'+recipient.name,{text,reply_to,files:attachment&&[attachment.ref]});
  assert.match(id,/^[a-f0-9]{32}$/);
  assert.equal(state,'awaiting_owner');
  function verify(row,status){
    assert.deepEqual([row.id,row.from,row.to,row.text,row.reply_to,row.files,row.state],
      [id,sender.name,recipient.name,text,reply_to,attachment&&[attachment.meta],status]);
  }
  const item=await as(sender,'pending',id);
  assert.deepEqual([item.id,item.peer,item.direction],[id,recipient.name,'out']);
  assert(!item.expired && !item.closed);
  verify(item.review,'awaiting_owner');
  await assert.rejects(as(recipient,'approve',id),refused);
  await as(sender,'approve',id);
  await assert.rejects(as(sender,'pending',id),refused);
  const sent=await until('delivery receipt',async()=>{
    const [row]=(await history(sender,id)).messages;
    return row.state==='delivered'&&row;
  });
  verify(sent,'delivered');
  const [received]=(await history(recipient,'--received-id',id)).messages;
  verify(received,'received');
  for(const row of [sent,received])assert(row.route==='relay' && row.direct_replies);
  return received;
}

async function exercise(a,b){
  await connect(a,b);
  assert.equal(original.length,revised.length);
  assert.notDeepEqual(original,revised);
  const share=realpathSync((await as(a,'me')).share_directory);
  assert(share.startsWith(a.env.HOME+sep));
  const current=join(a.cwd,file);
  async function review(bytes,reply,previous){
    writeFileSync(current,bytes,{mode:0o600});
    const sha256=createHash('sha256').update(bytes).digest('hex');
    const meta={name:file,size:bytes.length,sha256};
    // Keep both staged versions. The recipient sees the same original name.
    const stage=previous?'pf-'+sha256+'-'+file:file;
    const ref=previous?'sha256:'+sha256+':'+file:file;
    copyFileSync(current,join(share,stage),constants.COPYFILE_EXCL);
    const q=await deliver(a,b,question,previous,{ref,meta});

    const target=join(b.cwd,q.id+' '+file);
    const receipt=await as(b,'export',q.id,file,target,'--sha256',sha256);
    assert.deepEqual(receipt,{verified:true,from:a.name,id:q.id,file:meta});
    assert.deepEqual(readFileSync(target),bytes);
    assert.equal(statSync(target).mode&0o077,0);
    const r=await deliver(b,a,reply,q.id);
    const page=await history(a,'--replies-to',q.id);
    assert.equal(page.parent_delivery.id,q.id);
    assert.deepEqual(page.messages.map(m=>m.id),[r.id]);
    return {sent_id:q.id,reply_id:r.id,file};
  }
  const one=await review(original,'PRIVATE_请改成最后一张。');
  console.log('PASS signed-out friends approved one file question, verified a private export and linked a text reply');
  const two=await review(revised,'PRIVATE_已改成最后一张。',one.reply_id);
  const ids=[one.sent_id,one.reply_id,two.sent_id,two.reply_id].sort();
  assert.equal(new Set(ids).size,4);
  assert.deepEqual(readFileSync(join(share,file)),original);
  await stop();
  for(const agent of [a,b]){
    const c=await cli(agent,'current');
    assert.deepEqual([c.name,c.endpoint_running,c.alerts_active,c.background_verified],[agent.name,false,false,false]);
    assert.deepEqual((await history(agent)).messages.map(m=>m.id).sort(),ids);
    assert.deepEqual(await as(agent,'pending'),[]);
  }
  console.log('PASS same name and size, revised file sent as a reply and answered directly, both receivers and relay stopped');

  const command=['compare-file','@'+b.name];
  async function compare(input,state){
    assert.deepEqual(await as(a,...command,'--approved',input),{state});
  }
  await assert.rejects(as(a,...command,one),refused);
  await assert.rejects(as(a,...command,'--approved',{...one,extra:true}),refused);
  await assert.rejects(as(a,...command,'--approved',{...one,file:'../'+file}),refused);
  await compare(one,'different_bytes');
  await compare(two,'same_bytes');
  assert.deepEqual(readFileSync(current),revised);
  writeFileSync(current,original);
  await compare(two,'different_bytes');
  await compare(one,'same_bytes');
  console.log('PASS offline comparison follows the approved question and answer after restoring the original bytes');

  // The chosen path may change. Never fall back to a staged copy or follow a symlink.
  const moved='PRIVATE_renamed.md';
  renameSync(current,join(a.cwd,moved));
  await compare(one,'unavailable');
  await compare({...one,file:moved},'same_bytes');
  symlinkSync(moved,current);
  await compare(one,'unavailable');
  unlinkSync(current);
  renameSync(join(a.cwd,moved),current);
  console.log('PASS an explicitly selected rename works while missing paths and symlinks stay unavailable');

  await compare({...one,reply_id:two.reply_id},'unavailable');
  await compare({...two,reply_id:one.reply_id},'unavailable');
  assert.deepEqual((await history(a)).messages.map(m=>m.id).sort(),ids);
  // Both would require a separate incoming decision, absent on this send-only exchange.
  await as(a,'policy',b.name,'both');
  await compare(one,'unavailable');
  await as(a,'policy',b.name,'send');
  await compare(one,'same_bytes');
  await as(a,'policy',b.name,'blocked');
  await compare(one,'unavailable');
  await compare(two,'unavailable');
  assert.deepEqual(readdirSync(a.cwd),[file]);
  assert.deepEqual(readFileSync(current),original);
  assert.equal((await cli(a,'current')).endpoint_running,false);
  console.log('PASS missing approval, crossed replies and revoked access yield no file verdict or private data');
}

try{
  if(!process.env.PEERFINCH_BINARY){
    const gopath=process.env.GOPATH?.split(delimiter)[0]||join(homedir(),'go');
    const env={...system,...isolated(directory('build')),PATH:process.env.PATH,GOROOT:process.env.GOROOT,
      GOCACHE:process.env.GOCACHE,GOMODCACHE:process.env.GOMODCACHE||join(gopath,'pkg','mod'),
      GOENV:'off',GOWORK:'off',GOTOOLCHAIN:'local',GOPROXY:'off',GONOPROXY:'none',GOSUMDB:'off',CGO_ENABLED:'0'};
    execFileSync('go',['build','-buildvcs=false','-mod=readonly','-o',bin,'.'],{cwd:'client',env,stdio:'inherit'});
  }
  // The local Worker has a separate disposable home and no host session,
  // deployment credentials, metrics or asynchronous log files.
  for(const key of Object.keys(process.env)){
    if(/^(CLOUDFLARE|CF|WRANGLER|CODEX|CLAUDE_CODE|PEERFINCH)_/i.test(key))delete process.env[key];
  }
  Object.assign(process.env,isolated(directory('worker')),{WRANGLER_SEND_METRICS:'false',WRANGLER_WRITE_LOGS:'false',CI:'1'});
  const {friendService}=await import('../fixture.mjs');
  service=await friendService();
  assert.match(service.url,/^http:\/\/127\.0\.0\.1:\d+$/);
  await exercise(chat(directory('asker'),project,'CODEX_THREAD_ID',service.url),
    chat(directory('friend'),directory('other project'),'CLAUDE_CODE_SESSION_ID',service.url));
}finally{
  try{await stop()}finally{rmSync(root,{recursive:true,force:true,maxRetries:5,retryDelay:200})}
}
