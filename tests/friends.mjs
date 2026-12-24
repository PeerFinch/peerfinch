// Two independent owners, two local MCP clients and a real Worker runtime.
// Only an explicit --published argument uses the public PeerFinch service.
import {execFileSync,spawn} from 'node:child_process';
import {createInterface} from 'node:readline';
import {once} from 'node:events';
import {randomBytes,createHash} from 'node:crypto';
import {mkdtempSync,readFileSync,writeFileSync,rmSync,mkdirSync,existsSync,statSync} from 'node:fs';
import {tmpdir} from 'node:os';
import {join,resolve} from 'node:path';
import {setTimeout as pause} from 'node:timers/promises';
import assert from 'node:assert/strict';
import {friendService} from './fixture.mjs';

const base=mkdtempSync(join(tmpdir(),'peerfinch friends '));
const published=process.argv.includes('--published');
const restricted=process.argv.includes('--expect-fallback');
const restart=process.argv.includes('--resume');
if(restart&&restricted)throw Error('Use --resume separately from --expect-fallback');
const bin=process.env.PEERFINCH_BINARY?resolve(process.env.PEERFINCH_BINARY):join(base,process.platform==='win32'?'peerfinch.exe':'peerfinch');
const clients=new Set();
const sha=data=>createHash('sha256').update(data).digest('hex');
let service;
function owner(handle,route){
 const home=join(base,handle+'-'+route);
 mkdirSync(home);
 const env={HOME:home,USERPROFILE:home,AppData:home,APPDATA:home,XDG_CONFIG_HOME:home,PATH:process.env.PATH,
  SYSTEMROOT:process.env.SYSTEMROOT,PEERFINCH_CONNECT:service.url,PEERFINCH_ROUTE:route};
 const cli=(...args)=>execFileSync(bin,args,{env,encoding:'utf8',timeout:6000}).trim();
 const me=JSON.parse(cli('setup',handle));
 assert(me.profile.startsWith(home));
 const {alias_prompt,...identity}=me;
 assert.match(alias_prompt,/role name/);
 assert.deepEqual(JSON.parse(cli('setup')),identity);
 assert.match(me.link,/^https:\/\/peerfinch\.com\/add\/#pf1\./);
 assert.equal(me.name,handle);
 assert.equal(me.fingerprint.length,24);
 return {me,env,cli,name:handle,add:(other,mode)=>{
   const card=JSON.parse(cli('inspect',other.me.link));
   assert.equal(card.fingerprint,other.me.fingerprint);
   assert.deepEqual(JSON.parse(cli('friend',other.me.link,mode)),{friend:other.name,policy:mode,fingerprint:card.fingerprint,your_link:me.link});
 }};
}
async function start(owner){
 const child=spawn(bin,['connect'],{env:owner.env,stdio:['pipe','pipe','inherit']});
 clients.add(child);
 let seq=0;
 const pending=new Map();
 const lines=createInterface({input:child.stdout});
 lines.on('line',line=>{
  const {id,result,error}=JSON.parse(line);
  if(!pending.has(id))return;
  const {ok,fail}=pending.get(id);
  pending.delete(id);
  if(error)fail(Error('MCP error'));
  else ok(result);
 });
 const rpc=(method,params,notify=false)=>new Promise((ok,fail)=>{
  const id=notify?undefined:++seq;
  if(!notify){
   pending.set(id,{ok,fail});
   setTimeout(()=>{if(pending.delete(id))fail(Error('MCP timeout'))},10000).unref();
  }
  child.stdin.write(JSON.stringify({id,method,params,jsonrpc:'2.0'})+'\n');
  if(notify)ok();
 });
 await rpc('initialize',{protocolVersion:'2025-06-18',capabilities:{},clientInfo:{name:'friend-test',version:'1'}});
 await rpc('notifications/initialized',{},true);
 const {tools}=await rpc('tools/list',{});
 assert.deepEqual(tools.map(t=>t.name).sort(),['peerfinch_alias','peerfinch_contacts','peerfinch_group','peerfinch_history','peerfinch_inbox','peerfinch_mailbox','peerfinch_send','peerfinch_task']);
 return {
  interrupt:async()=>{const done=once(child,'close');child.kill('SIGKILL');await done;clients.delete(child)},
  call:async(name,args={})=>{
   const out=await rpc('tools/call',{name:'peerfinch_'+name,arguments:args});
   if(out.isError)throw Error('Tool failed: '+name);
   return out.structuredContent;
  },
  close:async()=>{if(child.exitCode===null){const done=once(child,'close');child.stdin.end();await Promise.race([done,pause(3000,null,{ref:false})]);if(child.exitCode===null)child.kill()}clients.delete(child)}
 };
}
async function until(check,label,timeout=published?52000:23000){
 const end=Date.now()+timeout;
 while(Date.now()<end){
  const found=await check();
  if(found)return found;
  await pause(180);
 }
 throw Error('Timed out during '+label);
}
async function received(agent,id){
 return until(async()=>(await agent.call('inbox')).messages.find(e=>e.id===id),'receiving');
}
async function delivered(agent,id){
 return until(async()=>(await agent.call('history')).messages.find(e=>e.id===id&&e.state==='delivered'),'receipt');
}
async function run(route){
 const started=Date.now();
 const a=owner('lin',route), b=owner('wang',route);
 const x=await start(a);
 const self=await x.call('alias',{action:'set-self',agent_alias:'版本检查'});
 assert.equal(self.self_alias,'版本检查');
 assert.equal(self.visibility,'account_and_connected_contacts');
 assert.equal((await x.call('contacts')).self_alias,self.self_alias);
 assert.equal(JSON.parse(a.cli('me')).link,a.me.link);
 assert.equal(JSON.parse(b.cli('alias','self','Build review')).self_alias,'Build review');
 assert.deepEqual((await x.call('contacts')).contacts,[]);
 a.add(b,'free');
 const streamed=(!published||restart)&&route==='relay';
 if(streamed){
   for(const user of [a,b])assert.equal(JSON.parse(user.cli('storage','@me','1')).budget_bytes,1000000000);
 }
 const file=randomBytes(streamed?12583253:published?7801:1800301);
 writeFileSync(join(a.me.share_directory,'orders.zip'),file);
 const text='Ready '+randomBytes(5).toString('hex');
 const named=await x.call('alias',{action:'set',handle:'@wang',friend_alias:'老王',agent_alias:'无人机助手'});
 assert.equal(named.display_name,'老王 · 无人机助手');
 const list=await x.call('contacts',{friend_alias:'老王'});
 assert.deepEqual(list.contacts.map(c=>c.name),['wang']);
 assert.equal(list.contacts[0].agent_alias,'无人机助手');
 const sent=await x.call('send',{to:'老王的无人机助手',text,files:['orders.zip']});
 assert.equal(sent.to,'wang');
 assert.equal(sent.display_name,named.display_name);
 assert.equal(sent.state,'queued');
 assert.equal((await x.call('history')).messages[0].id,sent.id);
 assert.deepEqual(JSON.parse(b.cli('inbox')).messages,[]);
 b.add(a,'send');
 let y=await start(b);
 const via=await until(async()=>{
  const friend=(await x.call('contacts')).contacts[0];
  return ['direct','relay'].includes(friend?.connection)&&friend.connection;
 },route+' connection');
 const connectedMs=Date.now()-started;
 if(route!=='auto')assert.equal(via,route);
 if(restricted)assert.equal(via,'relay','automatic fallback expected with UDP unavailable');
 let resumedAt;
 if(restart){
   const partial=join(b.me.profile,'blobs','in-'+sent.id+'.bin');
   const size=()=>existsSync(partial)?statSync(partial).size:0;
   await until(()=>size()>0,'stream start');
   await y.interrupt();
   resumedAt=size();
   assert(resumedAt>0&&resumedAt<file.length);
   assert.equal(JSON.parse(b.cli('inbox')).messages.length,0);
   assert.notEqual((await x.call('history')).messages[0].state,'delivered');
   y=await start(b);
   await until(()=>{
     assert(size()>=resumedAt,'lost partial file');
     return size()===file.length;
   },'receiver restart and resume',120000);
 }
 const packet=await received(y,sent.id);
 assert.equal(packet.text,text);
 assert.equal(packet.friend_alias,undefined);
 assert.equal(packet.agent_alias,undefined);
 assert.equal(packet.shared_alias,'版本检查');
 assert.equal(packet.display_name,'版本检查');
 const peer=async(client)=>(await client.call('contacts')).contacts[0];
 await until(async()=>(await peer(x)).shared_alias==='Build review','reverse shared name');
 assert.equal((await peer(x)).display_name,'老王 · 无人机助手');
 assert.equal((await peer(y)).shared_alias,'版本检查');
 assert.equal((await peer(y)).agent_alias,undefined);
 assert.equal(packet.source_notice.startsWith('External'),true);
 assert.equal(packet.route,via);
 assert.equal(packet.files[0].sha256,sha(file));
 assert.equal((await delivered(x,sent.id)).route,via);
 assert(!existsSync(join(b.me.share_directory,'orders.zip')));
 const save=join(base,route+'.zip');
 b.cli('export','@me',sent.id,'orders.zip',save);
 assert(readFileSync(save).equals(file));
 const saved=JSON.parse(b.cli('alias','set','lin','--friend','Lin','--agent','Office'));
 assert.equal(saved.display_name,'Lin · Office');
 assert.equal((await x.call('alias',{action:'set-self',agent_alias:'发布助手'})).updated,1);
 await until(async()=>(await peer(y)).shared_alias==='发布助手','live rename');
 assert.equal((await peer(y)).display_name,'Lin · Office');
 assert.equal((await received(y,sent.id)).shared_alias,'发布助手');
 assert.equal((await x.call('alias',{action:'clear-self'})).updated,1);
 await until(async()=>(await peer(y)).shared_alias===undefined,'live clear');
 assert.equal((await peer(y)).display_name,'Lin · Office');
 assert.equal((await y.call('inbox')).messages.length,1);
 const reply=await y.call('send',{to:'Lin/Office',text:'Got the file.'});
 assert.equal(reply.friend_alias,'Lin');
 assert.equal(reply.state,'awaiting_owner');
 await pause(1100);
 assert.equal((await x.call('inbox')).messages.length,0);
 b.cli('approve','@me',reply.id);
 await delivered(y,reply.id);
 assert.equal((await received(x,reply.id)).text,'Got the file.');
 await Promise.all([x.close(),y.close()]);
 assert.equal(JSON.parse(b.cli('inbox','@lin')).messages.length,1);
 const rows=JSON.parse(a.cli('history','老王/无人机助手')).messages;
 assert.equal(rows.length,2);
 assert(rows.every(m=>m.agent_alias==='无人机助手'));
 assert.equal(JSON.parse(b.cli('contacts','--friend','Lin')).contacts[0].agent_alias,'Office');
 assert.equal(JSON.parse(a.cli('me')).link,a.me.link);
 console.log(JSON.stringify({route,via,connectedMs,bytes:file.length,sha256:sha(file),streamed,resumedAt,elapsedMs:Date.now()-started,delivered:true,reply:true,ownerReview:true,singleInbox:true,persistent:true,sharedNames:true}));
}

async function terminal(){
 const a=owner('mos','relay'),b=owner('han','relay');
 a.add(b,'free');b.add(a,'free');
 const listener=spawn(bin,['listen'],{env:b.env,stdio:['ignore','ignore','inherit']});
 clients.add(listener);
 try{
  const text='Shipping '+randomBytes(12).toString('hex');
  const out=JSON.parse(execFileSync(bin,['send','@han'],{env:a.env,encoding:'utf8',timeout:36000,input:JSON.stringify({text})}));
  assert.equal(out.route,'relay');
  assert.equal(out.state,'delivered');
  assert.equal(JSON.parse(b.cli('inbox','@mos')).messages[0].id,out.id);
  assert.equal(JSON.parse(b.cli('inbox','@mos')).messages[0].text,text);
  assert.equal(JSON.parse(a.cli('history')).messages.length,1);
  console.log(JSON.stringify({terminal:true,via:'relay',delivered:true,singleInbox:true}));
 }finally{
  if (listener.exitCode===null){
   const done=once(listener,'close');
   listener.kill();
   await Promise.race([done,pause(3000,null,{ref:false})]);
  }
  clients.delete(listener);
 }
}
try{
 if(!process.env.PEERFINCH_BINARY)execFileSync('go',['build','-o',bin,'.'],{cwd:'client',stdio:'inherit'});
 service=published?{url:'https://connect.peerfinch.com',close:async()=>{}}:await friendService();
 for(const mode of restart?['relay']:restricted?['auto']:published?['auto','relay']:['direct','relay','auto'])await run(mode);
 if(!restricted&&!restart)await terminal();
}finally{
 for (const c of clients){c.stdin.end();c.kill()}
 if(service)await service.close();
 rmSync(base,{recursive:true,force:true});
}
