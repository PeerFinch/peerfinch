// Run from the source checkout with node tests/local-check.mjs. For packaged
// clients set PEERFINCH_BINARY and optionally PEERFINCH_OLD_BINARY (v0.14.0).
// Only CLI calls inspect the three test agents. No profile or sidecar reads.
import assert from 'node:assert/strict';
import {execFile,execFileSync,spawnSync} from 'node:child_process';
import {createHash,randomBytes} from 'node:crypto';
import {existsSync,mkdirSync,mkdtempSync,readFileSync,rmSync,writeFileSync} from 'node:fs';
import {tmpdir} from 'node:os';
import {dirname,join,resolve} from 'node:path';
import {setTimeout as pause} from 'node:timers/promises';

const root=mkdtempSync(join(tmpdir(),'pf-local-check-'));
const suffix=process.platform==='win32'?'.exe':'';
const bin=process.env.PEERFINCH_BINARY?resolve(process.env.PEERFINCH_BINARY):join(root,'current'+suffix);
const old=process.env.PEERFINCH_OLD_BINARY?resolve(process.env.PEERFINCH_OLD_BINARY):
  process.env.PEERFINCH_BINARY?null:join(root,'previous'+suffix);
const home=join(root,'home'),active=new Set();
const env={HOME:home,USERPROFILE:home,APPDATA:home,LOCALAPPDATA:home,XDG_CONFIG_HOME:home,
  TMPDIR:home,TEMP:home,TMP:home,PATH:root,SYSTEMROOT:process.env.SYSTEMROOT,
  PEERFINCH_CONNECT:'http://127.0.0.1:1',PEERFINCH_ACCOUNT_ORIGIN:'http://127.0.0.1:1'};
const token=()=>randomBytes(16).toString('hex');
const code=token(),otherCode=token(),tokenSalt=token();
const question='Will a retry keep the original identifier?';
const pass='Yes. Verify one write after a lost response.';
const block='No. The identifier changes on retry.';
const declined='Read access was declined.';
const expected=new Map();
const secrets=new Set([root,home,code,otherCode,tokenSalt,'private-source.js','SECRET_CANARY','persist(','retry(']);

async function prepare(){
  if(process.env.PEERFINCH_BINARY)return;
  const build=(cwd,file)=>execFileSync('go',['build','-mod=readonly','-o',file,'.'],{
    cwd,stdio:'inherit',env:{...process.env,GOPROXY:'off',GOTOOLCHAIN:'local'}});
  build('client',bin);
  if(process.env.PEERFINCH_OLD_BINARY)return;
  const {unzipSync}=await import('fflate');
  const release='public/downloads/peerfinch-v0.14.0-linux-amd64.zip';
  if(process.platform==='linux'&&process.arch==='x64'&&existsSync(release)){
    const zip=readFileSync(release);
    assert.equal(createHash('sha256').update(zip).digest('hex'),
      'd066ad8286fb5130108b79bd9bc88b50d8f28dc294138e794c150e5f772de89d');
    writeFileSync(old,unzipSync(zip).peerfinch,{mode:0o700});
    return;
  }
  // The checkout may omit release archives. Never fetch a missing tag.
  const archive=execFileSync('git',['archive','--format=zip','v0.14.0','client'],{maxBuffer:8<<20});
  for(const [name,data] of Object.entries(unzipSync(archive))){
    if(!name.startsWith('client/')||name.endsWith('/')||name.includes('..')||/[\\:]/.test(name))continue;
    const file=join(root,name);
    mkdirSync(dirname(file),{recursive:true});
    writeFileSync(file,data);
  }
  build(join(root,'client'),old);
}

// A host with permission to read a particular synthetic version supplies
// the digest on stdin. Its own working files never enter PeerFinch's share.
function snapshot(side,revision){
  const path=join(root,side,'private-source.js');
  writeFileSync(path,'persist(key)\nretry('+revision+')\n// SECRET_CANARY '+tokenSalt);
  const sha256=createHash('sha256').update(readFileSync(path)).digest('hex');
  secrets.add(sha256);
  return sha256;
}
function run(args,body,exe=bin){
  const p=spawnSync(exe,args,{cwd:home,env,encoding:'utf8',timeout:15000,stdio:'pipe',
    input:body===undefined?'':JSON.stringify(body)});
  if(p.error)throw p.error;
  assert.equal(p.signal,null);
  assert([0,1].includes(p.status),'Unexpected process exit '+p.status);
  return p;
}
function cli(args,body,exe){
  const p=run(args,body,exe);
  assert.equal(p.status,0,args.join(' ')+' '+p.stderr.trim());
  return JSON.parse(p.stdout);
}
function start(args,body){
  return new Promise(done=>{
    const child=execFile(bin,args,{cwd:home,env,encoding:'utf8',timeout:15000},
      (error,stdout)=>done({error,stdout}));
    child.stdin.end(JSON.stringify(body));
  });
}
function completed({error,stdout}){
  assert.ifError(error);
  return JSON.parse(stdout);
}
const as=(self,...args)=>['as',self,...args];
const op=(self,pair,action,id)=>as(self,'check',pair,action,...id?[id]:[]);
function reject(args,body){
  const p=run(args,body);
  assert.equal(p.status,1,'Expected refusal of '+args.join(' '));
  assert.equal(p.stdout.trim(),'');
}
function retryReply(args,body,id){
  const p=run(args,body);
  if(p.status===0)assert.equal(JSON.parse(p.stdout).id,id,'Retry created a new message');
  else assert.equal(p.stdout.trim(),'');
}
async function until(label,read,timeout=10000){
  const deadline=Date.now()+timeout;
  do{
    const value=read();
    if(value)return value;
    await pause(120);
  }while(Date.now()<deadline);
  assert.fail('Timed out waiting for '+label);
}
function meet(pair,side,existing){
  const m=cli(['meet',pair,side,'--online',...existing?['--as',existing]:[]]);
  active.add(m.self);
  if(existing)assert.equal(m.self,existing);
  return m;
}
function endpoint(self,on,exe){
  const s=cli(as(self,on?'start':'stop'),undefined,exe);
  assert.equal(s.endpoint_running,on);
}
function remember(receipt,from,to,text,replyTo){
  assert.match(receipt.id,/^[0-9a-f]{32}$/);
  assert(['queued','delivered','awaiting_receipt'].includes(receipt.state),receipt.state);
  assert.equal(receipt.reply_to,replyTo);
  assert(!expected.has(receipt.id),'A different message reused an earlier ID');
  expected.set(receipt.id,{from,to,text,replyTo});
  return receipt.id;
}
function noSecrets(data){
  const json=JSON.stringify(data).toLowerCase();
  for(const secret of secrets)assert(!json.includes(secret.toLowerCase()),'Local check metadata escaped into a chat');
}
function verifyChat(self,peer,folder){
  const page=cli(as(self,folder,peer));
  noSecrets(page);
  const rows=page.messages;
  const ids=[...expected].filter(([,m])=>folder==='history'||m.to===self).map(([id])=>id);
  assert.deepEqual(rows.map(m=>m.id).sort(),ids.sort(),'Missing, duplicate or unexpected chat message');
  for(const row of rows){
    const m=expected.get(row.id),incoming=m.to===self;
    assert.deepEqual([row.from,row.to,row.text,row.reply_to],[m.from,m.to,m.text,m.replyTo]);
    assert.equal(row.direction,incoming?'incoming':'outgoing');
    assert.equal(row.state,incoming?'received':'delivered');
    assert.equal(row.route,'local');
    assert.equal(row.direct_replies,true);
    assert(!row.files?.length);
  }
}
async function oldReceiver(sender,receiver,id,text){
  endpoint(receiver,true,old);
  const waiting=()=>cli(as(sender,'history',receiver)).messages.find(m=>m.id===id)?.state;
  const incoming=()=>cli(as(receiver,'inbox',sender),undefined,old).messages;
  await until('peer upgrade required',()=>waiting()==='awaiting_peer_upgrade',25000);
  assert(!incoming().some(m=>m.id===id));
  // An unsupported check must neither be downgraded to text nor block normal mail.
  const ordinary=remember(cli(as(sender,'send',receiver),{text}),sender,receiver,text);
  await until('ordinary mail to old client',()=>incoming().some(m=>m.id===ordinary));
  assert(!incoming().some(m=>m.id===id));
  assert.equal(waiting(),'awaiting_peer_upgrade');
  endpoint(receiver,false,old);
}

try{
  await prepare();
  for(const dir of [home,join(root,'A'),join(root,'B')])mkdirSync(dir,{mode:0o700});
  const a=meet(code,'A').self,b=meet(code,'B').self;
  assert.equal(meet(code,'A',a).peer,b);
  const third=cli(['join','observer','--online']).name;
  active.add(third);
  assert.equal(active.size,3);
  for(const [self,peer] of [[a,b],[b,a]]){
    const c=cli(as(self,'contacts')).contacts.find(c=>c.name===peer);
    assert(c?.mine&&c.on_device&&c.policy==='free');
  }
  const ask=op(a,code,'ask');
  const status=(self,pair=code)=>cli(op(self,pair,'status'));
  const checks=(pair=code)=>status(b,pair).checks;
  const wait=seconds=>[...op(b,code,'status'),'--wait',String(seconds)];
  const match=(id,sha256)=>cli(op(b,code,'match',id),{sha256}).state;
  const result=(id,sha256)=>cli(op(a,code,'result',id),{sha256});
  const finding=(verdict,text,sha256)=>({verdict,text,sha256});
  const questionBody=sha256=>({text:question,sha256});
  const pending=id=>until('delivered question',()=>{
    const row=checks().find(c=>c.id===id);
    if(!row)return false;
    assert.equal(row.text,question);
    assert.equal(row.state,'pending');
    return true;
  });
  function undelivered(self,id,state,replyId){
    const row=status(self).checks.find(c=>c.id===id);
    assert.equal(row?.state,state);
    assert.equal(row.delivery,state);
    assert.equal(row.reply_id,replyId);
  }
  async function received(id,sha256,state,text){
    const r=await until('verified response',()=>{
      const reply=result(id,sha256);
      return reply.state==='waiting'?null:reply;
    });
    assert.equal(r.state,state);
    assert.equal(r.text,text);
    await until('receipt for answer',()=>checks().find(m=>m.id===id)?.state==='answered');
  }

  const v1=snapshot('A','key');
  reject(op(b,code,'ask'),questionBody(v1));
  reject(op(third,code,'ask'),questionBody(v1));
  reject(op(third,code,'status'));
  reject(op(a,token(),'ask'),questionBody(v1));
  reject(ask,{text:question,sha256:'bad'});
  if(old){
    endpoint(a,false);endpoint(a,true,old);
    reject(ask,questionBody(v1));
    endpoint(a,false,old);endpoint(a,true);
  }
  assert.deepEqual(checks(),[]);
  assert.deepEqual(cli(as(a,'history',b)).messages,[]);

  // Identical approved words in normal mail are not a check.
  const plain=remember(cli(as(a,'send',b),{text:question}),a,b,question);
  await until('ordinary question',()=>cli(as(b,'inbox',a)).messages.some(m=>m.id===plain));
  assert.deepEqual(checks(),[]);
  reject(op(b,code,'match',plain),{sha256:v1});
  reject(op(b,code,'reply',plain),finding('pass',pass,v1));
  reject(op(a,code,'result',plain),{sha256:v1});

  // The receiver must have its own saved question before it can act.
  endpoint(b,false);
  if(old){
    endpoint(b,true,old);
    reject(ask,questionBody(v1));
    endpoint(b,false,old);
  }
  const first=cli(ask,questionBody(v1));
  const q1=remember(first,a,b,question);
  assert.equal(first.state,'queued');
  undelivered(a,q1,'queued');
  assert.equal(cli(ask,questionBody(v1)).id,q1);
  assert.deepEqual(checks(),[]);
  reject(op(b,code,'match',q1),{sha256:v1});
  assert.equal(result(q1,v1).state,'waiting');
  assert(!cli(as(b,'status')).endpoint_running);
  if(old){
    await oldReceiver(a,b,q1,'The meeting is at noon.');
    undelivered(a,q1,'awaiting_peer_upgrade');
    assert.deepEqual(checks(),[]);
  }
  endpoint(b,true);
  await pending(q1);
  assert.deepEqual(cli(wait(20)).checks,checks());
  assert.equal(match(q1,snapshot('B','key')),'match');
  const different=snapshot('B','newKey');
  assert.equal(match(q1,different),'changed');
  for(const verdict of ['pass','block']){
    reject(op(b,code,'reply',q1),finding(verdict,'Wrong revision',different));
    reject(op(b,code,'reply',q1),finding(verdict,'No version'));
  }
  if(old){
    endpoint(b,false);endpoint(b,true,old);
    reject(op(b,code,'reply',q1),finding('pass',pass,snapshot('B','key')));
    endpoint(b,false,old);endpoint(b,true);
  }

  // Even a new pairing of these same handles cannot claim the old check.
  meet(otherCode,'A',a);meet(otherCode,'B',b);
  assert.deepEqual(checks(otherCode),[]);
  for(const [who,pair] of [[third,code],[a,code],[b,otherCode]]){
    reject(op(who,pair,'match',q1),{sha256:v1});
    reject(op(who,pair,'reply',q1),finding('pass',pass,v1));
  }
  for(const [who,pair] of [[third,code],[b,code],[a,otherCode]])reject(op(who,pair,'result',q1),{sha256:v1});

  // Ordinary text and even a genuine direct reply do not record a verdict.
  const fake=JSON.stringify({verdict:'pass',text:pass});
  const decoy=remember(cli(as(b,'send',a),{text:fake,reply_to:q1}),b,a,fake,q1);
  await until('ordinary linked reply',()=>cli(as(a,'inbox',b)).messages.some(m=>m.id===decoy));
  assert.equal(result(q1,v1).state,'waiting');
  assert.equal(checks().find(c=>c.id===q1)?.state,'pending');

  // Same question, two versions. Finish the later check first.
  const v2=snapshot('A','newKey');
  assert.notEqual(v1,v2);
  const q2=remember(cli(ask,questionBody(v2)),a,b,question);
  await pending(q2);
  assert.equal(match(q2,snapshot('B','newKey')),'match');
  assert.equal(match(q2,v1),'changed');
  const stop=finding('block',block,v2);
  const r2=remember(cli(op(b,code,'reply',q2),stop),b,a,block,q2);
  await received(q2,v2,'block',block);
  retryReply(op(b,code,'reply',q2),stop,r2);
  reject(op(b,code,'reply',q2),finding('pass',pass,v2));
  assert.equal(result(q2,v1).state,'changed');
  assert.equal(result(q1,v1).state,'waiting');

  // A queued reply must remain invisible to A until A receives the mail.
  endpoint(a,false);
  const ok=finding('pass',pass,snapshot('B','key'));
  if(old){
    endpoint(a,true,old);
    reject(op(b,code,'reply',q1),ok);
    endpoint(a,false,old);
  }
  const firstReply=cli(op(b,code,'reply',q1),ok);
  const r1=remember(firstReply,b,a,pass,q1);
  assert.equal(firstReply.state,'queued');
  assert.equal(result(q1,v1).state,'waiting');
  assert(!cli(as(a,'status')).endpoint_running);
  retryReply(op(b,code,'reply',q1),ok,r1);
  undelivered(b,q1,'queued',r1);
  if(old){
    await oldReceiver(b,a,r1,'The meeting is confirmed.');
    assert.equal(result(q1,v1).state,'waiting');
    undelivered(b,q1,'awaiting_peer_upgrade',r1);
  }
  endpoint(a,true);
  await received(q1,snapshot('A','key'),'pass',pass);
  assert.equal(cli(ask,questionBody(v1)).id,q1);
  assert.equal(result(q1,snapshot('A','newKey')).state,'changed');
  assert.equal(result(q2,v2).state,'block');

  // Existing answers must not wake a waiter before the next question.
  const watcher=start(wait(20));
  await pause(350);
  const v3=snapshot('A','thirdKey');
  const q3=remember(cli(ask,questionBody(v3)),a,b,question);
  assert.equal(completed(await watcher).checks.find(c=>c.id===q3)?.state,'pending');
  await pending(q3);
  // Declined access needs no B-side read or digest.
  remember(cli(op(b,code,'reply',q3),finding('unverified',declined)),b,a,declined,q3);
  await received(q3,v3,'unverified',declined);
  assert.deepEqual(checks(otherCode),[]);
  assert.deepEqual(checks().map(c=>c.id).sort(),[q1,q2,q3].sort());
  // A new pairing starts one fresh check, even with concurrent retries.
  const same=questionBody(snapshot('A','key'));
  const jobs=Array.from({length:4},()=>start(op(a,otherCode,'ask'),same));
  const retries=(await Promise.all(jobs)).map(completed);
  const q4=remember(retries[0],a,b,question);
  for(const sent of retries)assert.equal(sent.id,q4);
  await until('question on second pairing',()=>checks(otherCode).some(c=>c.id===q4));
  assert.deepEqual(checks(otherCode).map(c=>[c.id,c.state]),[[q4,'pending']]);
  assert.equal(cli(op(a,otherCode,'result',q4),{sha256:v1}).state,'waiting');
  assert.equal(result(q1,v1).state,'pass');
  assert.deepEqual(checks().map(c=>c.id).sort(),[q1,q2,q3].sort());
  reject(op(a,otherCode,'result',q1),{sha256:v1});
  reject(op(b,code,'reply',q4),finding('pass',pass,v1));
  // A pending check under the other code must not end this wait early.
  const before=checks(),began=performance.now();
  const timedOut=cli(wait(1)).checks;
  assert(performance.now()-began>=750,'Wrong pairing or old history ended the wait early');
  assert.deepEqual(timedOut,before);
  for(const self of [a,b]){
    const current=status(self);
    assert.deepEqual(status(self),current);
  }
  // Return by contact name after losing the original pairing prompts.
  for(const [self,peer,role] of [[a,b,'asker'],[b,a,'reviewer']]){
    const resumed=status(self,'@'+peer);
    noSecrets(resumed);
    assert.deepEqual(resumed.checks.map(c=>c.id).sort(),[q1,q2,q3,q4].sort());
    assert(resumed.checks.every(c=>c.role===role&&c.created>0));
  }
  reject(op(a,'@'+b,'ask'),same);
  const repeat=cli(op(a,'@'+b,'ask'),questionBody(v2));
  assert.equal(repeat.id,q2);
  assert.equal(repeat.reused,true);
  const declinedAgain=cli(op(a,'@'+b,'ask'),questionBody(v3));
  assert.equal(declinedAgain.id,q3);
  assert.equal(declinedAgain.reused,true);
  assert.equal(cli(op(a,'@'+b,'result',q3),{sha256:v3}).state,'unverified');
  assert.equal(cli(op(b,'@'+a,'match',q4),{sha256:v1}).state,'match');
  assert.equal(cli(op(a,b,'result',q2),{sha256:v2}).state,'block');
  reject(op(third,'@'+a,'result',q2),{sha256:v2});
  await until('all storage receipts',()=>[a,b].every(self=>
    cli(as(self,'history')).messages.every(m=>m.direction!=='outgoing'||m.state==='delivered')));
  for(const [self,peer] of [[a,b],[b,a]])for(const folder of ['history','inbox'])verifyChat(self,peer,folder);
  assert.deepEqual(cli(as(third,'history')).messages,[]);
  assert.equal(cli(['agents']).agents.length,3);
  assert.equal(cli(['account','status']).status,'signed_out');
  console.log('✓ Local checks · three versions, two pairings, wait, wrong roles, ordinary mail, offline recovery, no duplicate or private metadata'+(old?', old clients and in-place upgrades':''));
}finally{
  const errors=[];
  for(const name of active)try{endpoint(name,false)}catch(error){errors.push(error)}
  rmSync(root,{recursive:true,force:true,maxRetries:4,retryDelay:250});
  if(errors.length)throw new AggregateError(errors,'Failed to stop test agents');
}
