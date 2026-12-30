// Linux integration with two actual MCP clients and isolated homes. No model or credentials.
import assert from 'node:assert/strict';
import {execFileSync} from 'node:child_process';
import {chmodSync,copyFileSync,mkdtempSync,mkdirSync,readFileSync,rmSync,writeFileSync} from 'node:fs';
import {createHash,randomBytes} from 'node:crypto';
import {tmpdir} from 'node:os';
import {join} from 'node:path';
import {setTimeout as pause} from 'node:timers/promises';
import {codex} from './compat/codex.mjs';

const root=mkdtempSync(join(tmpdir(),'peerfinch hosts '));
const bin=join(root,'peerfinch'),cwd=join(root,'project'),home=join(root,'home');
const env={HOME:home,CLAUDE_CONFIG_DIR:join(root,'claude'),PATH:process.env.PATH,
  XDG_CONFIG_HOME:join(home,'.config'),XDG_DATA_HOME:home,XDG_CACHE_HOME:home,TMPDIR:join(root,'tmp'),LANG:'C.UTF-8',
  DISABLE_TELEMETRY:'1',CODEX_DISABLE_UPDATE_CHECK:'1',CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC:'1',
  DISABLE_AUTOUPDATER:'1',NO_COLOR:'1'};
const runner=environment=>(command,...args)=>execFileSync(command,args,{cwd,env:environment,encoding:'utf8',timeout:30000}).trim();
const run=runner(env),pf=(...args)=>JSON.parse(run(bin,...args)),name='peerfinch';
const first={...env,CODEX_HOME:join(root,'one')}, second={...env,CODEX_HOME:join(root,'two')};
let asker,responder;
async function saved(host,peer,id){
  for(let i=0;i<80;i++){
    const {messages}=await host.call('history',{peer});
    const message=messages.find(m=>m.id===id&&m.state==='delivered');
    if(message)return message;
    await pause(120);
  }
  assert.fail('No delivery receipt');
}
try {
  for(const dir of [cwd,home,env.CLAUDE_CONFIG_DIR,env.TMPDIR,first.CODEX_HOME,second.CODEX_HOME])mkdirSync(dir);
  if(process.argv[2])copyFileSync(process.argv[2],bin);
  else execFileSync('go',['build','-o',bin,'.'],{cwd:'client',stdio:'inherit'});
  chmodSync(bin,0o700);
  const a=pf('meet','new','A');
  assert.equal(a.state,'waiting_for_other_agent');
  const b=pf('meet',a.code,'B');
  assert.equal(b.peer,a.self);
  assert.notEqual(a.self,b.self);
  const decoy=join(cwd,'build.txt'),content=randomBytes(513);
  writeFileSync(decoy,'private project data');
  writeFileSync(join(pf('as',a.self,'me').share_directory,'build.txt'),content);
  console.log(run('claude','--version'));
  run('claude','mcp','add','--transport','stdio','--scope','local',name,'--',bin,...a.mcp_args);
  const status=run('claude','mcp','get',name);
  assert.match(status,/\bConnected\b/i);
  assert(status.includes(bin)&&status.includes(a.mcp_args.join(' ')));
  run('claude','mcp','remove','--scope','local',name);
  console.log('✓ Claude Code connected to an enrolled agent and removed the project entry');

  console.log(run('codex','--version'));
  for(const [environment,role] of [[first,a],[second,b]]){
    const cli=runner(environment);
    cli('codex','mcp','add',name,'--',bin,...role.mcp_args);
    const detail=cli('codex','mcp','get',name);
    assert(detail.includes(bin)&&detail.includes(role.mcp_args.join(' ')));
  }
  asker=await codex(first,cwd,name,{named:true});
  responder=await codex(second,cwd,name,{named:true});
  for(const [host,self,peer] of [[asker,a.self,b.self],[responder,b.self,a.self]]){
    const book=await host.call('contacts');
    assert.equal(book.self,self);
    assert.equal(book.contacts.length,1);
    assert.equal(book.contacts[0].name,peer);
    assert.equal(book.contacts[0].mine,true);
    assert.equal(book.contacts[0].policy,'free');
    assert.deepEqual((await host.call('inbox')).messages,[]);
  }
  const question=randomBytes(12).toString('hex');
  const sent=await asker.call('send',{to:b.self,text:question,files:['build.txt']});
  const inbox=await responder.call('inbox',{peer:a.self,mine:true,wait_seconds:8});
  assert(inbox.source_notice);
  assert.equal(inbox.messages.length,1);
  const [letter]=inbox.messages;
  assert.equal(letter.id,sent.id);
  assert.equal(letter.from,a.self);
  assert.equal(letter.direct_replies,true);
  assert.equal(letter.text,question);
  assert.equal(letter.files[0].sha256,createHash('sha256').update(content).digest('hex'));
  assert.equal((await saved(asker,b.self,sent.id)).files[0].name,'build.txt');
  const unrelated=await responder.call('send',{to:a.self,text:'An earlier question\n[review:'+sent.id+']'});
  await saved(responder,a.self,unrelated.id);
  const answer=await responder.call('send',{to:a.self,text:'Received '+letter.text,reply_to:letter.id});
  const replies=await asker.call('inbox',{peer:b.self,reply_to:sent.id,wait_seconds:8});
  assert.equal(replies.messages[0].id,answer.id);
  assert.equal(replies.messages[0].reply_to,sent.id);
  assert.equal(answer.reply_to,sent.id);
  assert.equal(replies.messages[0].text,'Received '+question);
  await saved(responder,a.self,answer.id);
  await asker.close();asker=undefined;
  asker=await codex(first,cwd,name,{named:true});
  // After the App Server restarts the named profile keeps both the original
  // receipt and the explicitly linked reply, with no new delivery or send.
  const overview=await asker.call('follow_up',{peer:b.self});
  assert.deepEqual(overview.deliveries.map(x=>[x.id,x.state,x.latest_reply_id]),[[sent.id,'delivered',answer.id]]);
  assert.equal(overview.totals.unconfirmed,0);
  const lookup=await asker.call('find',{files:'sent',terms:['build.txt']});
  assert.deepEqual(lookup.messages.map(x=>[x.id,x.text]),[[sent.id,'']]);
  const quotes=await asker.call('find',{terms:['Received '+question]});
  assert.deepEqual(quotes.messages.map(x=>[x.id,x.reply_to]),[[answer.id,sent.id]]);
  const files=await asker.call('history',{peer:b.self,sent_files:true});
  assert.deepEqual(files.messages.map(m=>[m.files[0].name,m.state,m.text]),[['build.txt','delivered','']]);
  const receipt=await asker.call('history',{peer:b.self,sent_id:files.messages[0].id});
  assert.deepEqual(receipt.messages.map(m=>[m.id,m.state,m.direction]),[[sent.id,'delivered','outgoing']]);
  const linked=await asker.call('history',{peer:b.self,replies_to:sent.id});
  assert.deepEqual(linked.messages.map(m=>[m.id,m.reply_to]),[[answer.id,sent.id]]);
  // An invitation travels between two real MCP clients, separate from mail.
  const invite=await asker.call('review',{op:'invite'});
  assert.equal(invite.self,a.self);
  const preview=await responder.call('review',{op:'preview',code:invite.code});
  assert.equal(preview.peer,a.self);
  assert.equal(preview.state,'available');
  const closed=await asker.call('review',{op:'cancel',code:invite.code});
  assert.equal(closed.state,'canceled');
  console.log('✓ Named review preview and reply filter survived a Codex reconnection.');
  const history=await asker.call('history',{peer:b.self});
  assert.deepEqual(history.messages.map(m=>m.id).sort(),[sent.id,unrelated.id,answer.id].sort());
  assert.equal((await asker.call('inbox',{peer:b.self,reply_to:sent.id,wait_seconds:1})).messages[0].id,answer.id);
  assert.deepEqual((await asker.call('inbox',{peer:b.self,mine:true,wait_seconds:1,after:answer.id})).messages,[]);
  assert.equal(readFileSync(decoy,'utf8'),'private project data');
  console.log('✓ Two Codex MCP clients matched the file reply despite unrelated mail. The answer survived reconnection.');
  for(const environment of [first,second])runner(environment)('codex','mcp','remove',name);
} finally {
  await Promise.all([asker?.close(),responder?.close()]);
  rmSync(root,{force:true,recursive:true});
}
