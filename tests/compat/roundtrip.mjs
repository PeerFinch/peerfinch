// Optional, isolated Linux smoke test. Calls tools directly without model turns.
import {NativeToolRegistry} from '@deepseek-ai/dsh-tools/pipeline';
import {SystemPrompt} from '@deepseek-ai/dsh-system-prompt';
import {Context} from '@deepseek-ai/cordis';
import {McpClientHost} from '@deepseek-ai/dsh-mcp-client';
import {ToolsService} from '@deepseek-ai/dsh-tools';
import assert from 'node:assert/strict';
import {execFileSync,spawn} from 'node:child_process';
import {mkdtempSync, mkdirSync,rmSync,writeFileSync,readFileSync} from 'node:fs';
import {createInterface} from 'node:readline';
import {once} from 'node:events';
import {setTimeout as pause} from 'node:timers/promises';
import {tmpdir} from 'node:os';
import {join} from 'node:path';
import {pilot} from '../fixture.mjs';

async function codex(env,cwd) {
  const p=spawn('codex',['app-server'],{env,cwd,stdio:['pipe','pipe','ignore']});
  const calls=new Map();
  let seq=0;
  const lines=createInterface({input:p.stdout});
  lines.on('line',line=>{
    const obj=JSON.parse(line);
    if(!calls.has(obj.id))return;
    const {ok,fail}=calls.get(obj.id);
    calls.delete(obj.id);
    if(obj.error)fail(Error(obj.error.message));
    else ok(obj.result);
  });
  function rpc(method,params,notify=false) {
    const id=notify?undefined:++seq;
    return new Promise((ok,fail)=>{
      if(!notify){
        calls.set(id,{ok,fail});
        setTimeout(()=>{if(calls.delete(id))fail(Error('Codex tool timeout'))},12000).unref();
      }
      p.stdin.write(JSON.stringify({method,params,id,jsonrpc:'2.0'})+'\n');
      if(notify)ok();
    });
  }
  try{
    await rpc('initialize',{clientInfo:{name:'finch-smoke',title:'Local smoke test',version:'0.1.0'},capabilities:{}});
    await rpc('initialized',{},true);
    const state=await rpc('mcpServerStatus/list',{});
    assert.equal(Object.keys(state.data.find(s=>s.name==='finch').tools).length,4);
    const {thread}=await rpc('thread/start',{ephemeral:true,approvalPolicy:'never',sandbox:'read-only'});
    return {
      async call(name,args={}){
        const o=await rpc('mcpServer/tool/call',{threadId:thread.id,server:'finch',tool:'peerfinch_'+name,arguments:args});
        assert(!o.isError);
        return o.structuredContent;
      },
      async close(){
        if(p.exitCode===null){
          const done=once(p,'close');
          p.stdin.end();
          await Promise.race([done,pause(2500,null,{ref:false})]);
          if(p.exitCode===null)p.kill();
        }
      }
    };
  }catch(e){p.kill();throw e}
}
async function deepseek(bin,dir,local) {
  const context=new Context();
  new SystemPrompt(context,{});
  const tools=new ToolsService(context);
  tools.setRoot(new NativeToolRegistry());
  const host=new McpClientHost(context);
  const config=host.validate({serverName:'finch',transport:'stdio',command:bin,args:['mcp',dir],
    env:{PEERFINCH_SERVER:local,PEERFINCH_ROUTE:'direct'}},['finch']);
  const mounted=host.mount(config);
  try{
    await mounted.ready;
    assert.equal(tools.getAll().length,4);
    return {
      async call(name,args={}){
        const tool=tools.get('mcp__finch__peerfinch_'+name);
        const o=await tool.execute(args,{signal:AbortSignal.timeout(6000)});
        return o.structuredContent;
      },
      async close(){await mounted.dispose()}
    };
  }catch(e){await mounted.dispose();throw e}
}
async function waitFor(fn) {
  for(let i=0;i<80;i++){
    const value=await fn();
    if(value)return value;
    await pause(150);
  }
  throw Error('message did not arrive');
}
const service=await pilot({locked:false,relay:false});
const dir=mkdtempSync(join(tmpdir(),'peerfinch-harness-'));
let a,b;
try{
  const bin=join(dir,'peerfinch');
  const lin=join(dir,'lin'),wang=join(dir,'wang'),home=join(dir,'home'),cfg=join(dir,'codex');
  mkdirSync(cfg);mkdirSync(home);
  const env={HOME:home,CODEX_HOME:cfg,PATH:process.env.PATH,LANG:'C.UTF-8',DISABLE_TELEMETRY:'1',
    CODEX_DISABLE_UPDATE_CHECK:'1',XDG_CONFIG_HOME:home,XDG_DATA_HOME:home,XDG_CACHE_HOME:home};
  execFileSync('go',['build','-o',bin,'.'],{cwd:'client',stdio:'inherit'});
  const cli=(...args)=>execFileSync(bin,args,{env,encoding:'utf8'}).trim();
  const aCard=cli('init',lin,'lin'),bCard=cli('init',wang,'wang');
  cli('add',lin,bCard);cli('add',wang,aCard);
  writeFileSync(join(cfg,'config.toml'),[
    cli('config',lin,'codex').replace('[mcp_servers.peerfinch]','[mcp_servers.finch]'),
    '[mcp_servers.finch.env]','PEERFINCH_SERVER = '+JSON.stringify(service.url),'PEERFINCH_ROUTE = "direct"'
  ].join('\n'));
  const version=execFileSync('codex',['--version'],{env,cwd:dir,encoding:'utf8'}).trim();
  console.log(version+' App Server ↔ DeepSeek Harness MCP client 0.3.0-rc.4');
  a=await codex(env,dir);
  assert.equal((await a.call('contacts')).contacts[0].name,'wang');
  const content=readFileSync('tests/fixtures/orders-1.8.2.zip');
  writeFileSync(join(lin,'share','orders-1.8.2.zip'),content);
  const message=await a.call('send',{to:'wang',text:'Build ready.',files:['orders-1.8.2.zip']});
  assert.equal(message.state,'queued');
  console.log('✓ Codex queued orders-1.8.2.zip while @wang was offline');
  b=await deepseek(bin,wang,service.url);
  const incoming=await waitFor(async()=>(await b.call('inbox')).messages.find(m=>m.id===message.id));
  assert.equal(incoming.text,'Build ready.');
  assert.equal(incoming.files[0].name,'orders-1.8.2.zip');
  assert(incoming.source_notice);
  const saved=join(dir,'saved.bin');
  cli('export',wang,message.id,'orders-1.8.2.zip',saved);
  assert.deepEqual(readFileSync(saved),content);
  console.log('✓ DeepSeek MCP client invoked inbox. The owner export matched byte for byte');
  const reply=await b.call('send',{to:'lin',text:'Received.'});
  const received=await waitFor(async()=>(await a.call('inbox')).messages.find(m=>m.id===reply.id));
  assert.equal(received.text,'Received.');
  await waitFor(async()=>(await b.call('history')).messages.some(m=>m.id===reply.id&&m.state==='delivered'));
  const delivery=await waitFor(async()=>(await a.call('history')).messages.find(m=>m.id===message.id&&m.state==='delivered'));
  if(process.argv.includes('--evidence')){
    const artifact=incoming.files[0];
    console.log('EVIDENCE '+JSON.stringify({
      source:version,receiver:'@deepseek-ai/dsh-mcp-client 0.3.0-rc.4',route:'local direct',
      sender:incoming.from,recipient:incoming.to,filename:artifact.name,bytes:artifact.size,sha256:artifact.sha256,
      sent:message.state,ack:delivery.state,received:incoming.state,body:incoming.text,reply:received.text,matchingBytes:true
    }));
  }
  console.log('✓ DeepSeek MCP client sent a reply. Codex retrieved it. No model or desktop automation');
}finally{
  await b?.close();await a?.close();
  await service.close();
  rmSync(dir,{force:true,recursive:true});
}
