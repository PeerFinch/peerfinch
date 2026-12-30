// Real CLI profiles against disposable local account objects. Never uses a live account.
import {execFileSync} from 'node:child_process';
import {createHash} from 'node:crypto';
import {unzipSync} from 'fflate';
import {existsSync,mkdtempSync,mkdirSync,readFileSync,rmSync,writeFileSync} from 'node:fs';
import {tmpdir} from 'node:os';
import {join,resolve} from 'node:path';
import assert from 'node:assert/strict';
import {pilot} from './fixture.mjs';

const dir=mkdtempSync(join(tmpdir(),'peerfinch-mail-'));
const bin=process.env.PEERFINCH_BINARY?resolve(process.env.PEERFINCH_BINARY):join(dir,process.platform==='win32'?'peerfinch.exe':'peerfinch');
const server=await pilot({accounts:true,relay:false});
const origin=server.url.replace('127.0.0.1','localhost');
async function owner(){
  let cookie;
  async function web(path,body={}){
    const res=await fetch(origin+'/api/account/'+path,{method:'POST',headers:{'Content-Type':'application/json',Origin:origin,...(cookie?{Cookie:cookie}:{})},body:JSON.stringify(body)});
    assert.equal(res.status,200,path);
    cookie ||= res.headers.get('set-cookie').split(';')[0];
    return res.json();
  }
  const account='pf_'+(await web('key/create')).uid;
  async function connect(name,...others){
    const home=join(dir,name);
    mkdirSync(home);
    const env={HOME:home,USERPROFILE:home,APPDATA:home,XDG_CONFIG_HOME:home,PATH:process.env.PATH,
      SYSTEMROOT:process.env.SYSTEMROOT,PEERFINCH_ACCOUNT_ORIGIN:origin};
    const cli=(...args)=>run(bin,...args);
    function run(file,...args){
      const input=typeof args.at(-1)==='object'?JSON.stringify(args.pop()):undefined;
      return JSON.parse(execFileSync(file,args,{cwd:home,env,input,timeout:18000,stdio:'pipe'}).toString().trim()||'null');
    }
    for(const agent of [name,...others])cli('join',agent);
    assert.throws(()=>cli('as',name,'mailbox',{op:'view'}),/sign in/);
    const {approval_url}=cli('account','login',name);
    assert(approval_url.startsWith(origin+'/account/#link='));
    await web('pair/approve',{code:new URL(approval_url).hash.slice(6)});
    assert.equal(cli('account','sync','--wait','10').status,'connected');
    const as=who=>(op,values={})=>cli('as',who,'mailbox',{op,account,...values});
    const contacts=()=>cli('as',name,'contacts').contacts;
    return {cli,run,as,contacts,mail:as(name),sync:()=>cli('account','sync')};
  }
  return {account,connect,web};
}
try{
  if(!process.env.PEERFINCH_BINARY)execFileSync('go',['build','-o',bin,'.'],{cwd:'client',stdio:'inherit'});
  const left=await owner(),right=await owner();
  const A={peer:right.account},B={peer:left.account};
  const x=await left.connect('editor','othereditor'), y=await right.connect('proofreader');
  const initial=x.cli('as','editor','mailbox',{op:'view'});
  assert.equal(initial.account,left.account);
  assert.equal(initial.contacts_v2,true);
  assert.equal(initial.account_alerts,false);
  assert.equal(initial.accepting,true);
  assert.equal(initial.pending,0);
  assert.deepEqual(initial.peers,[]);
  assert(!('enabled' in initial || 'unread' in initial));
  assert.throws(()=>x.mail('view',{account:right.account}),/account changed/);
  for(const op of ['enable','disable','read','done','delete','send','claim','requests'])
    assert.throws(()=>x.mail(op,A),/account friends or agent cards/);
  assert.throws(()=>x.mail('request',{...A,text:'note'}));
  assert.throws(()=>x.mail('share',A));
  const relation=x.mail('request',A).id;
  const incoming=y.mail('view');
  assert.equal(incoming.pending,1);
  assert.equal(incoming.peers[0].id,relation);
  assert.equal(incoming.peers[0].state,'incoming');
  y.mail('accept',{...B,id:relation});
  assert.equal(y.contacts().length,0);
  assert.equal(y.mail('view').pending,0);
  assert.throws(()=>x.mail('send',{...A,text:'retired'}));
  const card=x.mail('share',A).id;
  // A newly paired machine sees the selected card without running a receiver.
  const z=await right.connect('laptop','notchosen');
  const thread=z.mail('thread',B);
  assert.equal(thread.contacts_v2,true);
  assert.equal(thread.id,relation);
  assert.equal(thread.state,'friend');
  assert(!('messages' in thread || 'more' in thread));
  assert.equal(thread.cards.length,1);
  const editor=x.cli('as','editor','me');
  const laptop=z.cli('as','laptop','me');
  assert.deepEqual(thread.cards[0].card,{name:'editor',fingerprint:editor.fingerprint});
  assert(!JSON.stringify(thread).includes('othereditor'));
  assert.equal(z.mail('view').pending,1);
  assert.throws(()=>z.mail('thread',{...B,before:card}));
  z.mail('apply',{...B,id:card});
  assert.equal(y.mail('view').pending,0);
  assert.equal(x.mail('view').pending,1);
  assert.deepEqual(x.mail('thread',A).cards[0].back,{name:'laptop',fingerprint:laptop.fingerprint});
  assert(!x.contacts().some(c=>c.name==='laptop'));
  assert.throws(()=>x.as('othereditor')('confirm',{...A,id:card}));
  assert.equal(x.mail('confirm',{...A,id:card}).directory_refreshed,true);
  z.sync();y.sync();
  assert.equal(x.mail('view').pending,0);
  assert.equal(z.mail('thread',B).cards[0].state,'linked');
  assert.equal(z.contacts().find(c=>c.name==='editor').policy,'both');
  const unchosen=y.contacts().find(c=>c.name==='editor');
  assert.equal(unchosen.can_message,false);
  assert.equal(unchosen.policy,'off');
  assert.equal(x.contacts().find(c=>c.name==='laptop').policy,'both');
  assert(!x.contacts().some(c=>c.name==='notchosen'));
  assert.deepEqual(z.cli('as','laptop','inbox').messages,[]);
  assert.deepEqual(x.cli('as','editor','history').messages,[]);
  // Run an unchanged released binary in the disposable profile when available.
  // A source checkout has no release archives and never downloads one here.
  const archive='public/downloads/peerfinch-v0.12.3-linux-amd64.zip';
  if(process.platform==='linux' && process.arch==='x64' && existsSync(archive)){
    const data=readFileSync(archive);
    assert.equal(createHash('sha256').update(data).digest('hex'),'2e844700f016fe1628e3766bcd20d8c78acfdcf8ccabf6a0df58384a3af59e3b');
    const old=join(dir,'previous');
    writeFileSync(old,unzipSync(data).peerfinch,{mode:0o700});
    const legacy=(op,values={})=>x.run(old,'as','editor','mailbox',{op,account:left.account,...values});
    const summary=legacy('view');
    assert.equal(summary.enabled,true);
    assert.equal(summary.unread,0);
    assert.equal(summary.peers[0].id,relation);
    for(const [op,values] of [['send',{...A,text:'obsolete'}],['read',{...A,id:card}],
      ['done',{...A,id:card}],['delete',{...A,id:card}],['enable',{}]]){
      assert.throws(()=>legacy(op,values),/could not reach the PeerFinch account service/);
    }
    const oldThread=legacy('thread',A);
    assert.deepEqual(oldThread.messages,[]);
    assert.equal(oldThread.more,false);
    assert.equal(oldThread.cards[0].id,card);
    assert.equal(oldThread.cards[0].state,'linked');
    assert.equal(z.mail('view').pending,0);
    assert.equal(x.contacts().find(c=>c.name==='laptop').policy,'both');
    console.log('✓ Verified v0.12.3 binary reads cards only and cannot send or mutate account messages');
  }
  z.mail('revoke',{...B,id:card});x.sync();
  assert(!x.contacts().some(c=>c.name==='laptop' && c.can_message));
  assert.throws(()=>x.mail('confirm',{...A,id:card}));
  const devices=(await right.web('view')).devices;
  await right.web('device/remove',{id:devices.find(d=>d.label==='laptop').id});
  assert.throws(()=>z.mail('thread',B));

  // A local block and an independent cloud grant both survive card exchange.
  x.cli('as','editor','friend',y.cli('as','proofreader','me').link,'send');
  x.cli('as','editor','policy','proofreader','blocked');
  const agent=(await right.web('view')).agents.find(a=>a.name==='proofreader').key;
  const key=(await left.web('view')).agents.find(a=>a.name==='editor').key;
  await right.web('friend/save',{name:'editor',key});
  await right.web('friend/grant',{agent,key,policy:'send'});
  const id=x.mail('share',A).id;
  y.mail('apply',{...B,id});
  x.mail('confirm',{...A,id});y.sync();
  assert.equal(x.contacts().find(c=>c.name==='proofreader').read_only_reason,'blocked');
  assert.equal(y.contacts().find(c=>c.name==='editor').policy,'send');
  y.mail('block',{...B,id:relation});
  assert.throws(()=>x.mail('request',A));
  assert.throws(()=>x.mail('share',A));
  assert.throws(()=>x.cli('as','editor','friend',y.cli('as','proofreader','me').link,'free'),/blocked/);
  assert.equal(y.contacts().find(c=>c.name==='editor').policy,'send');
  console.log('✓ Account friends and scoped cards across 2 accounts, 3 devices and 5 agents, local blocks and independent grants preserved');

  // Continue on the device that has a real grant. Verify the *account*
  // roster after adding two more identities, including one suspended slot.
  for (let i=1;i<64;i++) y.cli('join','worker'+i);
  const full=y.sync();
  assert.equal(full.status,'connected');
  const original=(await right.web('view')).agents.filter(a=>a.device===full.device);
  assert.equal(original.length,64);
  const paused=original.find(a=>a.name==='worker19');
  await right.web('agent/set',{key:paused.key,enabled:false});
  y.sync();
  for (const i of [1,2]) {
    const name='extra'+i;
    assert.match(y.cli('join',name).account_notice,/local only/i);
    const report=y.sync();
    assert.equal(report.status,'connected');
    assert.equal(report.local_only_count,i);
    const members=(await right.web('view')).agents.filter(a=>a.device===full.device);
    assert.deepEqual(members.map(a=>a.key).sort(),original.map(a=>a.key).sort());
    assert.equal(members.find(a=>a.key===paused.key).enabled,false);
    assert.equal(y.contacts().find(c=>c.name==='editor').policy,'send');
    const local=y.cli('as',name,'contacts');
    assert.equal(local.account_status,'not_enrolled');
    assert.match(local.account_notice,/local only/i);
    assert(!local.contacts.some(c=>c.name==='editor'));
    assert.equal(y.cli('agents').agents.find(a=>a.name===name).local_only_reason,'device_enrollment_limit');
  }
  await right.web('agent/set',{key:paused.key,enabled:true});
  assert.equal(y.sync().local_only_count,2);
  assert.equal((await right.web('view')).agents.filter(a=>a.device===full.device&&a.enabled).length,64);
  console.log('✓ All 64 registrations and existing grant retained, one pause and resume, two local-only agents');
}finally{
  await server.close();
  rmSync(dir,{recursive:true,force:true});
}
