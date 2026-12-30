// Run node tests/check-mcp.mjs or supply a packaged PEERFINCH_BINARY.
// Only the two synthetic hosts inspect their own fixture bytes. No repository
// access, external service or tool invocation is required to compute a hash.
import assert from 'node:assert/strict';
import {execFileSync,spawn} from 'node:child_process';
import {createHash,randomUUID} from 'node:crypto';
import {mkdtempSync,rmSync,readFileSync,writeFileSync} from 'node:fs';
import {tmpdir} from 'node:os';
import {join,resolve} from 'node:path';
import {createInterface} from 'node:readline';
import {setTimeout as pause} from 'node:timers/promises';

const root=mkdtempSync(join(tmpdir(),'pf-mcp-check-'));
const home=mkdtempSync(join(root,'account-'));
const bin=process.env.PEERFINCH_BINARY?resolve(process.env.PEERFINCH_BINARY):
  join(home,process.platform==='win32'?'pf.exe':'pf');
const loopback='http://127.0.0.1:1';
const env={HOME:home,USERPROFILE:home,APPDATA:home,LOCALAPPDATA:home,XDG_CONFIG_HOME:home,
  TMPDIR:home,TEMP:home,TMP:home,PATH:home,SYSTEMROOT:process.env.SYSTEMROOT,
  PEERFINCH_CONNECT:loopback,PEERFINCH_SERVER:loopback,PEERFINCH_ACCOUNT_ORIGIN:loopback};
const active=new Set();

function setup(name,session){
  const host={...env,[session]:randomUUID()};
  const profile=JSON.parse(execFileSync(bin,['join',name,'--here'],
    {env:host,cwd:home,encoding:'utf8',timeout:10000}));
  assert.equal(profile.name,name);
  assert.equal(profile.endpoint_running,false);
  assert.deepEqual(profile.mcp_args,['as',name,'connect']);
  return {name,host,args:profile.mcp_args};
}

async function connect({name,host,args}){
  const child=spawn(bin,args,{env:host,cwd:home,stdio:['pipe','pipe','inherit']});
  const pending=new Map();
  let seq=0;
  const done=new Promise(resolve=>child.once('close',code=>{
    for(const {fail} of pending.values())fail(Error('MCP connection closed'));
    resolve(code);
  }));
  async function close(){
    child.stdin.end();
    if(await Promise.race([done,pause(5000,'timeout',{ref:false})])==='timeout')child.kill('SIGKILL');
    active.delete(close);
    assert.equal(await done,0);
  }
  active.add(close);
  createInterface({input:child.stdout}).on('line',line=>{
    const {id,error,result}=JSON.parse(line);
    const call=pending.get(id);
    if(!call)return;
    pending.delete(id);
    if(error)call.fail(Error('MCP protocol error'));
    else call.ok(result);
  });
  function rpc(method,params,notify=false){
    return new Promise((ok,fail)=>{
      const id=notify?undefined:++seq;
      if(!notify){
        pending.set(id,{ok,fail});
        setTimeout(()=>{if(pending.delete(id))fail(Error('MCP timeout'))},15000).unref();
      }
      child.stdin.write(JSON.stringify({jsonrpc:'2.0',method,params,id})+'\n');
      if(notify)ok();
    });
  }
  const {serverInfo}=await rpc('initialize',{protocolVersion:'2025-06-18',capabilities:{},
    clientInfo:{name:'check-test',version:'1'}});
  await rpc('notifications/initialized',{},true);
  assert.equal(serverInfo.name,'peerfinch');
  const {tools}=await rpc('tools/list',{});
  const tool=tools.find(t=>t.name==='peerfinch_check');
  assert.deepEqual(tool.inputSchema.required,['op']);
  assert.equal(tool.inputSchema.additionalProperties,false);
  assert.deepEqual(Object.keys(tool.inputSchema.properties).sort(),
    ['before','code','op','peer','previous_question_id','question_id','sha256','text','verdict','wait_seconds']);
  assert(tool.outputSchema?.properties.checks);
  assert(!tool.annotations?.readOnlyHint);
  async function call(tool,args={}){
    const out=await rpc('tools/call',{name:'peerfinch_'+tool,arguments:args});
    if(out.isError){
      assert.equal(out.structuredContent,undefined);
      throw Error('Rejected '+tool);
    }
    const data=out.content[0].text;
    assert.deepEqual(JSON.parse(data),out.structuredContent);
    for(const secret of secrets)assert(!data.includes(secret),'raw fixture, path or digest disclosed');
    return out.structuredContent;
  }
  assert.equal((await call('contacts')).self,name);
  const check=(op,args={})=>call('check',{op,...args});
  return {call,check,close};
}

// These are two independent temporary host fixtures outside the account.
// The second case uses synthetic staged diff bytes. No Git command is run.
const token=randomUUID(),secrets=new Set([root,home,token,'private-input.dat']);
function digest(name,bytes){
  const file=join(root,name+'-private-input.dat');
  writeFileSync(file,bytes);
  const sum=createHash('sha256').update(readFileSync(file)).digest('hex');
  secrets.add(sum);
  return sum;
}

async function waitResult(host,args){
  for(let i=0;i<60;i++){
    const result=await host.check('result',args);
    if(result.state!=='waiting')return result;
    await pause(150);
  }
  assert.fail('No verified result for the original check');
}

try{
  if(!process.env.PEERFINCH_BINARY)
    execFileSync('go',['build','-mod=readonly','-o',bin,'.'],{cwd:'client',stdio:'inherit',
      env:{...process.env,GOPROXY:'off',GOTOOLCHAIN:'local'}});
  const a=setup('builder','CODEX_THREAD_ID'),b=setup('editor','CLAUDE_CODE_SESSION_ID');
  let x=await connect(a);
  const y=await connect(b);
  const toB={peer:b.name},toA={peer:a.name};
  assert.deepEqual((await x.check('status',toB)).checks,[]);
  const file='item_count = 2\n# '+token+'\n';
  const left=digest(a.name,file),right=digest(b.name,file);
  const changed=digest('changed',file+'\n');
  const ask={...toB,text:'Does the approved example set the count to two?',sha256:left};
  await assert.rejects(x.check('ask',{...ask,path:'private-input.dat'}),/Rejected check/);
  await assert.rejects(x.check('ask',{...ask,peer:'@editor'}),/Rejected check/);
  const [status,one,two]=await Promise.all([
    y.check('status',{...toA,wait_seconds:8}),x.check('ask',ask),x.check('ask',ask)
  ]);
  assert.equal(one.id,two.id);
  assert.equal([one,two].filter(r=>r.reused).length,1);
  assert.equal(status.checks.length,1);
  assert(status.source_notice);
  const q=status.checks[0],question_id=q.id;
  assert.equal(q.role,'reviewer');
  assert.equal(q.id,one.id);
  assert.equal(q.text,ask.text);
  const test={...toA,question_id,sha256:right};
  assert.equal((await y.check('match',{...test,sha256:changed})).state,'changed');
  assert.equal((await y.check('match',test)).state,'match');
  const answer={...test,verdict:'pass',text:'The approved example sets it to two.'};
  await assert.rejects(y.check('reply',{...answer,sha256:changed}),/Rejected check/);
  await assert.rejects(y.check('reply',{...answer,verdict:'unverified'}),/Rejected check/);
  const noise=await y.call('send',{to:a.name,reply_to:q.id,text:answer.text});
  const inbox=await x.call('inbox',{...toB,reply_to:q.id,wait_seconds:8});
  assert.equal(inbox.messages[0].id,noise.id);
  const lookup={...toB,question_id,sha256:left};
  assert.equal((await x.check('result',lookup)).state,'waiting');
  await x.close();
  const sent=await y.check('reply',answer);
  assert.equal(sent.reply_to,q.id);
  assert.equal(sent.state,'queued');
  const replay=await y.check('reply',answer);
  assert(replay.reused);
  assert.equal(replay.id,sent.id);
  await assert.rejects(y.check('reply',{...answer,verdict:'block'}),/Rejected check/);
  x=await connect(a);
  const result=await waitResult(x,lookup);
  assert.equal(result.state,'pass');
  assert.equal(result.id,sent.id);
  assert.notEqual(result.id,noise.id);
  assert.equal(result.reply_to,question_id);
  assert.equal(result.text,answer.text);
  assert(result.source_notice);
  const stale=await x.check('result',{...lookup,sha256:changed});
  assert.equal(stale.state,'changed');
  assert.equal(stale.text,undefined);
  const diff='@@ -1 +1 @@\n-old\n+selected-'+token+'\n';
  const staged=digest(b.name,diff);
  const [next,first]=await Promise.all([
    y.check('ask',{...toA,text:'Can you verify this staged change?',sha256:staged}),
    x.check('status',{...toB,wait_seconds:8})
  ]);
  assert(first.checks.some(q=>q.id===next.id&&q.role==='reviewer'));
  const other=digest(a.name,diff+'\n');
  const match=await x.check('match',{...toB,question_id:next.id,sha256:other});
  assert.equal(match.state,'changed');
  const unverified=await x.check('reply',{...toB,question_id:next.id,verdict:'unverified',text:'Different staged bytes.'});
  assert.equal(unverified.reply_to,next.id);
  const final=await waitResult(y,{...toA,question_id:next.id,sha256:staged});
  assert.equal(final.state,'unverified');
  assert.equal(final.reply_to,next.id);

  // Independently set up one old-style meet for these same two profiles.
  // The two peer-based checks above required no invitation or pairing code.
  const code=randomUUID().replaceAll('-','');
  secrets.add(code);
  for(const [side,profile] of [['A',a],['B',b]]){
    const v=JSON.parse(execFileSync(bin,['meet',code,side,'--here','--as',profile.name],
      {env:profile.host,cwd:home,encoding:'utf8',timeout:10000}));
    assert.equal(v.self,profile.name);
  }
  assert.deepEqual((await x.check('status',{code})).checks,[]);
  await assert.rejects(x.check('status',{code,...toB}),/Rejected check/);
  const [byCode,page]=await Promise.all([
    x.check('ask',{code,text:'Is the selected count three?',sha256:left}),
    y.check('status',{code,wait_seconds:8})
  ]);
  assert.deepEqual(page.checks.map(q=>q.id),[byCode.id]);
  const byID={code,question_id:byCode.id,sha256:right};
  assert.equal((await y.check('match',byID)).state,'match');
  const blocked=await y.check('reply',{...byID,verdict:'block',text:'It is two.'});
  const finding=await waitResult(x,{code,question_id:byCode.id,sha256:left});
  assert.equal(finding.state,'block');
  assert.equal(finding.id,blocked.id);
  assert.equal(finding.reply_to,byCode.id);
  assert.equal((await x.check('status',toB)).checks.length,3);
}finally{
  try{await Promise.all([...active].map(close=>close()))}
  finally{rmSync(root,{recursive:true,force:true,maxRetries:4})}
}
console.log('✓ Named MCP check · two hosts, independent digests, exact reply, restart and changed staged bytes');
