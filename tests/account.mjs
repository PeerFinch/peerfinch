// Two real, independent CLIs. No existing profiles, sign-in or model turn.
// With --published ONLY the two-device section uses the public coordinator.
import {execFileSync,spawn} from 'node:child_process';
import {mkdtempSync,mkdirSync,writeFileSync,readFileSync,rmSync} from 'node:fs';
import {tmpdir} from 'node:os';
import {join,resolve} from 'node:path';
import {randomBytes} from 'node:crypto';
import {setTimeout as pause} from 'node:timers/promises';
import assert from 'node:assert/strict';
import {friendService} from './fixture.mjs';

const base=mkdtempSync(join(tmpdir(),'pf two chats '));
const bin=process.env.PEERFINCH_BINARY?resolve(process.env.PEERFINCH_BINARY):join(base,process.platform==='win32'?'peerfinch.exe':'peerfinch');
const homes=[];
let service;
function device(name,url='http://127.0.0.1:1'){
 const home=join(base,name);mkdirSync(home);
 const env={HOME:home,USERPROFILE:home,APPDATA:home,XDG_CONFIG_HOME:home,PATH:process.env.PATH,
   SYSTEMROOT:process.env.SYSTEMROOT,PEERFINCH_CONNECT:url,PEERFINCH_ROUTE:'relay'};
 function cli(...args){
  const input=typeof args.at(-1)==='object'?JSON.stringify(args.pop()):undefined;
  return new Promise((accept,reject)=>{
   const c=spawn(bin,args,{env,cwd:home,timeout:50000});
   const buffer=[],err=[];
   c.stdout.on('data',data=>buffer.push(data));
   c.stderr.on('data',data=>err.push(data));
   c.on('error',reject);
   c.once('exit',()=>{});
   c.once('close',status=>{
    if(status!==0)return reject(Error(args[0]+': '+Buffer.concat(err).toString().slice(0,125)));
    try{accept(JSON.parse(Buffer.concat(buffer).toString().trim()||'null'))}catch(e){reject(e)}
   });
   c.stdin.on('error',()=>{});c.stdin.end(input);
  });
 }
 homes.push(cli);
 return cli;
}
const text=()=>randomBytes(12).toString('hex');
try{
 if(!process.env.PEERFINCH_BINARY)execFileSync('go',['build','-o',bin,'.'],{cwd:'client',stdio:'inherit'});
 // Follow the plain connect request from start.md, with no pair code,
 // sign-in or outbound message. An unrelated friend must never count as mine.
 const local=device('first connection'),external=device('external friend');
 const ownPeers=async self=>{
   const status=await local('as',self,'status');
   assert.equal(status.name,self);
   assert(status.endpoint_running);
   const book=await local('as',self,'contacts');
   assert.equal(book.self,self);
   return book.contacts.filter(c=>c.mine===true).map(c=>c.name).sort();
 };
 const joined=await local('join','--online');
 for(const hint of [joined.alias_prompt,joined.account_prompt])
   assert.match(hint,/review or handoff, finish it before offering setup/);
 assert.match(joined.alias_prompt,/Skip if already named.*first success reply/);
 assert.match(joined.alias_prompt,/connected contacts/);
 assert.match(joined.alias_prompt,/project.*role|role.*project/);
 assert.match(joined.alias_prompt,/PeerFinch Code Review/);
 assert.match(joined.account_prompt,/Sign in to add account friends and exchange agent cards/);
 assert.doesNotMatch(joined.account_prompt,/account inbox|opt-in/i);
 assert.match(joined.account_prompt,/friend links.*messages and files/);
 assert.equal(joined.self_alias,undefined);
 const first=joined.name;
 const status=await local('as',first,'status');
 assert.equal(status.alias_prompt,undefined);
 assert.equal(status.account_prompt,undefined);
 const nickname='PeerFinch 代码审查';
 const selfName=await local('as',first,'alias','self',nickname);
 assert.equal(selfName.name,first);
 assert.equal(selfName.self_alias,nickname);
 assert.equal(selfName.connector_update_required,undefined);
 assert.equal((await local('as',first,'me')).link,joined.link);
 assert.equal((await local('agents')).agents[0].self_alias,nickname);
 assert.deepEqual(await ownPeers(first),[]);
 assert.equal((await local('account','status')).status,'signed_out');
 const sender=await local('join','--online'),second=sender.name;
 assert.deepEqual(await ownPeers(second),[first]);
 assert.equal((await local('as',second,'contacts')).contacts[0].display_name,nickname);
 assert.equal((await local('as',second,'contacts')).self_alias,undefined);
 assert.equal((await local('as',first,'contacts')).self_alias,nickname);
 await local('as',first,'stop');
 const resumed=await local('as',first,'start');
 assert.equal(resumed.alias_prompt,undefined);
 assert.equal(resumed.account_prompt,undefined);
 assert.equal(resumed.self_alias,nickname);
 assert.equal(resumed.fingerprint,joined.fingerprint);
 const third=(await local('join','--online')).name;
 const other=await external('join','outside');
 assert.equal(other.account_prompt,undefined);
 await local('as',third,'friend',other.link,'send');
 assert.equal((await local('account','status')).status,'signed_out');
 assert.equal((await local('as',third,'contacts')).contacts.length,3);
 assert.deepEqual(await ownPeers(third),[first,second].sort());
 assert.deepEqual(await ownPeers(first),[second,third].sort());
 assert.deepEqual((await local('as',first,'inbox')).messages,[]);
 await local('as',third,'stop');
 assert.equal((await local('as',third,'status')).endpoint_running,false);
 await local('as',third,'start');
 assert.equal((await local('agents')).agents.length,3);
 await local('as',third,'policy',first,'blocked');
 assert.deepEqual(await ownPeers(third),[second]);
 console.log('✓ Plain connection, real sibling discovery, friend exclusion, no setup mail, restart and blocks');
 // Each send is a separate process sharing one outbox. Snapshotting the same
 // attachment makes the writes overlap without relying on a timed sleep.
 writeFileSync(join(sender.share_directory,'brief.bin'),randomBytes(256*1024));
 const recipients=[first,third];
 const batch=Array.from({length:8},(_,i)=>({to:recipients[i%recipients.length],text:'Brief '+i}));
 const results=await Promise.allSettled(batch.map(({to,text})=>
   local('as',second,'send',to,{text,files:['brief.bin']})));
 const expected=results.map((result,i)=>{
   if(result.status==='rejected')throw result.reason;
   assert.equal(result.value.state,'delivered');
   return {id:result.value.id,from:second,...batch[i]};
 });
 assert.equal(new Set(expected.map(m=>m.id)).size,batch.length);
 const records=messages=>messages.map(m=>[m.id,m.from,m.to,m.text]).sort();
 assert.deepEqual(records((await local('as',second,'history')).messages),records(expected));
 for(const to of recipients){
   const messages=(await local('as',to,'inbox',second)).messages;
   assert.deepEqual(records(messages),records(expected.filter(m=>m.to===to)));
 }
 console.log('✓ Concurrent sends from one agent to two contacts persisted exactly once in both histories');
 const home=device('account'),separate=device('unrelated');
 assert.deepEqual((await home('agents')).agents,[]);
 const code=randomBytes(16).toString('hex');
 const b=await home('meet',code,'B','--online');
 assert.equal(b.state,'waiting_for_other_agent');assert.equal(b.peer,undefined);
 assert.equal((await home('agents')).agents.length,1);
 assert.equal((await home('as',b.self,'contacts')).contacts.length,0);
 // Even the exact same code cannot link a different OS account.
 const unrelated=await separate('meet',code,'A','--online');
 assert.equal(unrelated.state,'waiting_for_other_agent');
 assert.equal((await home('as',b.self,'contacts')).contacts.length,0);
 const [a,again]=await Promise.all(['A','B'].map(role=>home('meet',code,role,'--online','--wait','10')));
 assert.equal(a.state,'ready');assert.equal(again.state,'ready');
 assert.notEqual(a.self,b.self);assert.equal(again.self,b.self);assert.equal(a.peer,b.self);assert.equal(again.peer,a.self);
 const am=await home('as',a.self,'me');
 assert.equal(am.contacts.length,1);
 assert.equal(am.contacts[0].mine,true);assert.equal(am.contacts[0].policy,'free');
 assert.deepEqual(am.mcp_args,['as',a.self,'connect']);
 const bytes=randomBytes(153200),question=text();
 writeFileSync(join(am.share_directory,'orders.zip'),bytes);
 const waiting=home('as',b.self,'wait','--mine','12');
 const sent=await home('as',a.self,'send',b.self,{text:question,files:['orders.zip']});
 assert.equal(sent.state,'delivered');assert.equal(sent.route,'local');
 const inbox=(await waiting).messages;
 assert.equal(inbox.length,1);assert.equal(inbox[0].id,sent.id);assert.equal(inbox[0].text,question);
 assert(inbox[0].source_notice);
 const path=join(base,'exported.zip');
 await home('as',b.self,'export',sent.id,'orders.zip',path);
 assert(readFileSync(path).equals(bytes));
 const reply=await home('as',b.self,'send',a.self,{text:inbox[0].text+' received'});
 assert.equal(reply.state,'delivered');assert.equal(reply.route,'local');
 assert.equal((await home('as',a.self,'wait',b.self,'1')).messages[0].id,reply.id);
 await home('as',b.self,'stop');
 const queued=await home('as',a.self,'send',b.self,{text:text()});
 assert.equal(queued.state,'queued');
 assert.equal((await home('as',b.self,'inbox')).messages.length,1);
 await home('as',b.self,'start');
 const after=await home('as',b.self,'wait',a.self,'12',sent.id);
 assert.equal(after.messages[0].id,queued.id);
 assert.equal((await home('as',a.self,'history',b.self)).messages.length,3);
 await home('as',a.self,'policy',b.self,'send');
 assert.equal((await home('as',a.self,'send',b.self,{text:text()})).state,'awaiting_owner');
 await home('as',b.self,'policy',a.self,'blocked');
 await assert.rejects(home('meet',code,'B'));
 assert.equal((await home('as',b.self,'contacts')).contacts.length,0);
 console.log('✓ Separate agents joined in reverse order, local-only chat, file, reply, offline queue, restart, block and cross-account isolation');
 service=process.argv.includes('--published')?{url:'https://connect.peerfinch.com',close:async()=>{}}:await friendService();
 const left=device('device 1',service.url),right=device('device 2',service.url);
 const [l,r]=await Promise.all([left('join','build','--online'),right('join','review','--online')]);
 await assert.rejects(left('account','link',r.link,'incorrect-fingerprint'));
 await left('account','link',r.link,r.fingerprint);
 assert.equal((await right('as','review','contacts')).contacts.length,0);
 await right('account','link',l.link,l.fingerprint);
 const note=text();
 const job=await left('as','build','send','review',{text:note});
 assert.equal(job.state,'delivered');assert.equal(job.route,'relay');
 assert.equal((await right('as','review','wait','--mine','2')).messages[0].text,note);
 const answer=await right('as','review','send','build',{text:'Got it.'});
 assert.equal(answer.state,'delivered');assert.equal(answer.route,'relay');
 await left('account','remove','review',r.fingerprint);
 await assert.rejects(left('as','build','send','review',{text:text()}));
 console.log('✓ Two device profiles, mutually confirmed own links, encrypted '+(process.argv.includes('--published')?'public':'worker')+' relay, both receipts and revocation');
}finally{
 for(const fn of homes){
  const {agents}=await fn('agents');
  for(const a of agents)if(a.on_device)await fn('as',a.name,'stop');
  await pause(110);
  assert((await fn('agents')).agents.every(a=>!a.endpoint_running));
 }
 await service?.close();rmSync(base,{recursive:true,force:true});
}
