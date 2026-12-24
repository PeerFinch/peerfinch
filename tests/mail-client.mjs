// Real CLI profiles against disposable local account objects. Never uses a live account.
import {execFileSync} from 'node:child_process';
import {mkdtempSync,mkdirSync,rmSync} from 'node:fs';
import {tmpdir} from 'node:os';
import {join,resolve} from 'node:path';
import {randomBytes} from 'node:crypto';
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
    function cli(...args){
      const input=typeof args.at(-1)==='object'?JSON.stringify(args.pop()):undefined;
      return JSON.parse(execFileSync(bin,args,{cwd:home,env,input,timeout:18000,stdio:'pipe'}));
    }
    for(const agent of [name,...others])cli('join',agent);
    const {approval_url}=cli('account','login',name);
    assert(approval_url.startsWith(origin+'/account/#link='));
    await web('pair/approve',{code:new URL(approval_url).hash.slice(6)});
    assert.equal(cli('account','sync','--wait','10').status,'connected');
    const as=who=>(op,values={})=>cli('as',who,'mailbox',{op,account,...values});
    const contacts=()=>cli('as',name,'contacts').contacts;
    return {cli,as,contacts,mail:as(name),sync:()=>cli('account','sync')};
  }
  return {account,connect,web};
}
try{
  if(!process.env.PEERFINCH_BINARY)execFileSync('go',['build','-o',bin,'.'],{cwd:'client',stdio:'inherit'});
  const left=await owner(),right=await owner();
  const A={peer:right.account},B={peer:left.account};
  const x=await left.connect('editor','othereditor'), y=await right.connect('proofreader');
  assert.equal(x.mail('view').enabled,false);
  for(const p of [x,y])assert.equal(p.mail('enable').enabled,true);
  assert.throws(()=>x.mail('view',{account:right.account}));
  assert.throws(()=>x.mail('send',{...A,text:'before approval'}));
  const relation=x.mail('request',A).id;
  assert.equal(y.mail('view').peers[0].id,relation);
  y.mail('accept',{...B,id:relation});
  assert.equal(y.contacts().length,0);
  const msg={...A,text:'第一稿完成了吗？',nonce:randomBytes(16).toString('hex')};
  const {id}=x.mail('send',msg);
  assert.equal(x.mail('send',msg).id,id);
  const card=x.mail('share',A).id;
  // Neither receiver was running at delivery. A new machine resumes the conversation.
  const z=await right.connect('laptop','notchosen');
  const thread=z.mail('thread',B);
  assert.equal(thread.messages.length,1);
  assert.equal(thread.messages[0].text,msg.text);
  assert.equal(thread.cards[0].card.name,'editor');
  assert(!JSON.stringify(thread).includes('othereditor'));
  assert.equal(z.mail('view').unread,1);
  z.mail('read',{...B,id});
  assert.equal(y.mail('view').unread,0);
  y.mail('done',{...B,id});
  assert.equal(z.mail('thread',B).messages[0].done,true);
  z.mail('send',{...B,reply_to:id,text:'请看修订版'});
  assert.equal(x.mail('thread',A).messages[1].reply_to,id);
  z.mail('apply',{...B,id:card});
  assert.throws(()=>x.as('othereditor')('confirm',{...A,id:card}));
  x.mail('confirm',{...A,id:card});
  z.sync();y.sync();
  assert(z.contacts().some(c=>c.name==='editor'));
  const unchosen=y.contacts().find(c=>c.name==='editor');
  assert.equal(unchosen.can_message,false);
  assert.equal(unchosen.policy,'off');
  assert(x.contacts().some(c=>c.name==='laptop'));
  assert(!x.contacts().some(c=>c.name==='notchosen'));
  z.mail('revoke',{...B,id:card});x.sync();
  assert(!x.contacts().some(c=>c.name==='laptop' && c.can_message));
  assert.throws(()=>x.mail('confirm',{...A,id:card}));
  const devices=(await right.web('view')).devices;
  await right.web('device/remove',{id:devices.find(d=>d.label==='laptop').id});
  assert.throws(()=>z.mail('thread',B));
  y.mail('block',{...B,id:relation});
  assert.throws(()=>x.mail('send',{...A,text:'after block'}));
  console.log('✓ CLI account inbox across 2 accounts, 3 devices and 5 agents, offline catch-up, deduplication, card scope and revocation');
}finally{
  await server.close();
  rmSync(dir,{recursive:true,force:true});
}
