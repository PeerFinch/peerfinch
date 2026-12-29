// node tests/follow-up.mjs, or set PEERFINCH_BINARY to test a packaged client.
// Three synthetic agents. Only the public CLI reads or changes their records.
import assert from 'node:assert/strict';
import {execFileSync,spawnSync} from 'node:child_process';
import {createHash,randomBytes,randomUUID} from 'node:crypto';
import {mkdtempSync,realpathSync,rmSync,writeFileSync} from 'node:fs';
import {tmpdir} from 'node:os';
import {join,resolve,sep} from 'node:path';

const home=mkdtempSync(join(tmpdir(),'pf-follow-'));
const bin=process.env.PEERFINCH_BINARY?resolve(process.env.PEERFINCH_BINARY):
  join(home,process.platform==='win32'?'pf.exe':'pf');
const loopback='http://127.0.0.1:1';
const env={HOME:home,USERPROFILE:home,APPDATA:home,LOCALAPPDATA:home,XDG_CONFIG_HOME:home,
  TMPDIR:home,TEMP:home,TMP:home,PATH:home,SYSTEMROOT:process.env.SYSTEMROOT,
  PEERFINCH_CONNECT:loopback,PEERFINCH_SERVER:loopback,PEERFINCH_ACCOUNT_ORIGIN:loopback};
const agents=[];
const as=(self,...args)=>['as',self,...args];
function cli(args,body,refuse=false){
  const r=spawnSync(bin,args,{cwd:home,env,encoding:'utf8',timeout:37000,input:JSON.stringify(body)});
  if(r.error)throw r.error;
  assert.equal(r.status,refuse?1:0,args.join(' ')+' '+r.stderr.trim());
  if(refuse)return assert.equal(r.stdout.trim(),'');
  return r.stdout.trim()?JSON.parse(r.stdout):null;
}
const ids=rows=>rows.map(row=>row.id).sort();
const stop=name=>assert.equal(cli(as(name,'stop')).endpoint_running,false);

try{
  if(!process.env.PEERFINCH_BINARY)execFileSync('go',['build','-mod=readonly','-o',bin,'.'],{
    cwd:'client',stdio:'inherit',env:{...process.env,GOPROXY:'off',GOTOOLCHAIN:'local'}});
  const code=randomBytes(16).toString('hex');
  for(const side of ['A','B'])agents.push(cli(['meet',code,side,'--online']).self);
  agents.push(cli(['join','delivery']).name);
  const [a,b,c]=agents;
  assert.equal(new Set(agents).size,3);
  const share=realpathSync(cli(as(a,'me')).share_directory);
  assert(share.startsWith(realpathSync(home)+sep));
  for(const name of ['changes.txt','draft.txt'])writeFileSync(join(share,name),'PRIVATE_BYTES',{flag:'wx'});

  const text='Did release [v2] pass?';
  const question=cli(as(b,'send',a),{text});
  assert.equal(question.state,'delivered');
  const file={files:['changes.txt'],text:'PRIVATE_COMMENT release'};
  const sent=cli(as(a,'send',b),{...file,reply_to:question.id});
  assert.equal(sent.state,'delivered');
  const sha256=createHash('sha256').update('private revision').digest('hex');
  const q=cli(as(a,'check',b,'ask'),{text:'Keep the identifier?',sha256});
  assert.equal(cli(as(b,'check',a,'status','--wait','10')).checks[0]?.id,q.id);
  assert.equal(cli(as(b,'check',a,'match',q.id),{sha256}).state,'match');
  const reply=cli(as(b,'check',a,'reply',q.id),{text:'Line 2 changes it.',verdict:'block',sha256});
  assert.equal(cli(as(a,'wait',b,'10','--reply-to',q.id)).messages[0]?.id,reply.id);
  const queued=cli(as(a,'send',c),file);
  assert.equal(queued.state,'queued');

  // One more than a find page. Approval-held drafts exercise both cursors
  // without extra network deliveries or changing the system clock.
  cli(as(a,'policy',b,'send'));
  const drafts=[];
  for(let i=0;i<19;i++){
    const draft=cli(as(a,'send',b),{text:'PRIVATE_COMMENT '+i,files:['draft.txt']});
    assert.equal(draft.state,'awaiting_owner');
    drafts.push(draft);
  }
  const all=ids([sent,queued,...drafts]);
  assert.equal(new Set(all).size,21);
  stop(a);
  stop(b);

  // A fresh conversation cannot select a mailbox just by naming a handle.
  env.CLAUDE_CODE_SESSION_ID=randomUUID();
  const words={terms:['release','Line 2']};
  cli(as(a,'find'),words,true);
  cli(as(a,'follow-up'),undefined,true);
  assert.equal(cli(as(a,'remember')).name,a);
  cli(as(b,'find'),words,true);
  cli(as(b,'follow-up'),undefined,true);
  const find=input=>cli(as(a,'find'),input);
  const follow=(...args)=>cli(as(a,'follow-up',...args));
  const page=follow();
  assert.equal(page.self,a);
  assert.equal(page.totals.received,1);
  assert.equal(page.totals.sent,1);
  assert.equal(page.totals.unconfirmed,20);
  assert.equal(page.totals.deliveries,21);
  assert.deepEqual(page.checks.map(x=>[x.id,x.reply_id,x.next]),[[q.id,reply.id,'check_result']]);
  assert(page.next_after);
  const end=follow('--after',page.next_after);
  assert.deepEqual(end.totals,page.totals);
  assert(!end.next_after);
  assert.doesNotMatch(JSON.stringify([page,end]),/PRIVATE_|changes\.txt|draft\.txt|Did release|Line 2/);
  const deliveries=[...page.deliveries,...end.deliveries];
  assert.deepEqual(ids(deliveries),all);
  assert.equal(deliveries.find(x=>x.id===queued.id).next,'start_sender');
  assert.equal(deliveries.find(x=>x.id===sent.id).reply_to,question.id);
  assert.deepEqual(ids(deliveries.filter(x=>x.next==='review_approval')),ids(drafts));

  const matches=find(words).messages;
  assert.deepEqual(ids(matches),ids([question,reply]));
  assert.equal(matches.find(x=>x.id===question.id).text,text);
  assert.equal(matches.find(x=>x.id===reply.id).check_verdict,'block');
  const filter={files:'sent',terms:['changes.txt']};
  assert.deepEqual(find({files:'sent',terms:['PRIVATE_COMMENT']}).messages,[]);
  const files=find(filter).messages;
  assert.deepEqual(ids(files),ids([sent,queued]));
  for(const [receipt,to] of [[sent,b],[queued,c]]){
    const item=files.find(x=>x.id===receipt.id);
    assert.deepEqual([item.to,item.state,item.files[0].name],[to,receipt.state,'changes.txt']);
  }
  assert.equal(files.find(x=>x.id===sent.id).reply_to,question.id);
  const first=find({files:'sent'});
  assert(first.next_before);
  const last=find({files:'sent',before:first.next_before});
  assert(!last.next_before);
  const rows=[...first.messages,...last.messages];
  assert.deepEqual(ids(rows),all);
  assert.deepEqual(ids(rows.filter(x=>x.state==='awaiting_owner')),ids(drafts));
  assert.doesNotMatch(JSON.stringify([files,first,last]),/PRIVATE_/);
  assert.deepEqual(ids(cli(as(a,'pending'))),ids(drafts));
  for(const name of agents)assert.equal(cli(as(name,'status')).endpoint_running,false);
  console.log('✓ Offline follow-up and find · three agents, a linked check, two recipients, 21 files, both cursors and unchanged approvals');
}finally{
  const errors=[];
  for(const name of agents)try{stop(name)}catch(e){errors.push(e)}
  rmSync(home,{recursive:true,force:true,maxRetries:4,retryDelay:250});
  if(errors.length)throw new AggregateError(errors,'Failed to stop test agents');
}
