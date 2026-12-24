// Optional, isolated Linux smoke test. Calls tools directly without model turns.
import {NativeToolRegistry} from '@deepseek-ai/dsh-tools/pipeline';
import {SystemPrompt} from '@deepseek-ai/dsh-system-prompt';
import {Context} from '@deepseek-ai/cordis';
import {McpClientHost} from '@deepseek-ai/dsh-mcp-client';
import {ToolsService} from '@deepseek-ai/dsh-tools';
import assert from 'node:assert/strict';
import {execFileSync} from 'node:child_process';
import {mkdtempSync, mkdirSync,rmSync,writeFileSync,readFileSync} from 'node:fs';
import {codex} from './codex.mjs';
import {setTimeout as pause} from 'node:timers/promises';
import {tmpdir} from 'node:os';
import {join} from 'node:path';
import {friendService} from '../fixture.mjs';
const published=process.argv.includes('--published');
const mode=process.argv.includes('--relay')?'relay':'auto';

async function deepseek(bin,dir,local) {
  const context=new Context();
  new SystemPrompt(context,{});
  const tools=new ToolsService(context);
  tools.setRoot(new NativeToolRegistry());
  const host=new McpClientHost(context);
  const config=host.validate({serverName:'finch',transport:'stdio',command:bin,args:['connect'],
    env:{HOME:dir,XDG_CONFIG_HOME:dir,PEERFINCH_CONNECT:local,PEERFINCH_ROUTE:mode}},['finch']);
  const mounted=host.mount(config);
  try{
    await mounted.ready;
    assert.equal(tools.getAll().length,6);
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
  for(let i=0;i<(published?350:120);i++){
    const value=await fn();
    if(value)return value;
    await pause(150);
  }
  throw Error('message did not arrive');
}
const service=published?{url:'https://connect.peerfinch.com',close:async()=>{}}:await friendService();
const dir=mkdtempSync(join(tmpdir(),'peerfinch-harness-'));
let a,b;
try{
  const bin=process.env.PEERFINCH_BINARY||join(dir,'peerfinch');
  const home=join(dir,'home'),cfg=join(dir,'codex'),wangHome=join(dir,'other');
  mkdirSync(cfg);mkdirSync(home);
  const env={HOME:home,CODEX_HOME:cfg,PATH:process.env.PATH,LANG:'C.UTF-8',DISABLE_TELEMETRY:'1',
    CODEX_DISABLE_UPDATE_CHECK:'1',XDG_CONFIG_HOME:home,XDG_DATA_HOME:home,XDG_CACHE_HOME:home};
  if(!process.env.PEERFINCH_BINARY)execFileSync('go',['build','-o',bin,'.'],{cwd:'client',stdio:'inherit'});
  const local=folder=>(...args)=>execFileSync(bin,args,{env:{...env,HOME:folder,XDG_CONFIG_HOME:folder},encoding:'utf8'}).trim();
  const cli=local(home),other=local(wangHome);
  const lin=JSON.parse(cli('setup','lin')),wang=JSON.parse(other('setup','wang'));
  assert.equal(JSON.parse(cli('inspect',wang.link)).fingerprint,wang.fingerprint);
  assert.equal(JSON.parse(other('inspect',lin.link)).fingerprint,lin.fingerprint);
  cli('friend',wang.link,'free');other('friend',lin.link,'free');
  writeFileSync(join(cfg,'config.toml'),[
    cli('config','@me','codex').replace('[mcp_servers.peerfinch]','[mcp_servers.finch]'),
    '[mcp_servers.finch.env]','XDG_CONFIG_HOME = '+JSON.stringify(home),
    'PEERFINCH_CONNECT = '+JSON.stringify(service.url),'PEERFINCH_ROUTE = '+JSON.stringify(mode)
  ].join('\n'));
  const version=execFileSync('codex',['--version'],{env,cwd:dir,encoding:'utf8'}).trim();
  console.log(version+' App Server ↔ DeepSeek Harness MCP client 0.3.0-rc.4');
  a=await codex(env,dir);
  assert.equal((await a.call('contacts')).contacts[0].name,'wang');
  const content=readFileSync('tests/fixtures/orders-1.8.2.zip');
  writeFileSync(join(lin.share_directory,'orders-1.8.2.zip'),content);
  const message=await a.call('send',{to:'wang',text:'Build ready.',files:['orders-1.8.2.zip']});
  assert.equal(message.state,'queued');
  console.log('✓ Codex queued orders-1.8.2.zip while @wang was offline');
  b=await deepseek(bin,wangHome,service.url);
  const incoming=await waitFor(async()=>(await b.call('inbox')).messages.find(m=>m.id===message.id));
  assert.equal(incoming.text,'Build ready.');
  assert.equal(incoming.files[0].name,'orders-1.8.2.zip');
  assert(incoming.source_notice);
  const saved=join(dir,'saved.bin');
  other('export','@me',message.id,'orders-1.8.2.zip',saved);
  assert.deepEqual(readFileSync(saved),content);
  console.log('✓ DeepSeek MCP client invoked inbox. The owner export matched byte for byte');
  const reply=await b.call('send',{to:'lin',text:'Received.'});
  const received=await waitFor(async()=>(await a.call('inbox')).messages.find(m=>m.id===reply.id));
  assert.equal(received.text,'Received.');
  await waitFor(async()=>(await b.call('history')).messages.some(m=>m.id===reply.id&&m.state==='delivered'));
  const delivery=await waitFor(async()=>(await a.call('history')).messages.find(m=>m.id===message.id&&m.state==='delivered'));
  assert.equal(delivery.route,incoming.route);
  if(mode==='relay'||!published)assert.equal(delivery.route,mode==='relay'?'relay':'direct');
  if(!published){
    const group=await a.call('group',{action:'create',name:'Review',members:['@wang']});
    await waitFor(async()=>(await b.call('group',{action:'list'})).groups.find(g=>g.id===group.id));
    const post=await b.call('group',{action:'send',group:group.id,text:'Current revision',title:'Plan'});
    const version=await waitFor(async()=>(await a.call('group',{action:'history',group:'Review'})).messages.find(m=>m.post_id===post.post_id));
    assert.equal(version.text,'Current revision');
    const follow=await a.call('group',{action:'send',group:'Review',reply_to:post.post_id,text:'Ready for comments.'});
    const comment=await waitFor(async()=>(await b.call('group',{action:'history',group:group.id})).messages.find(m=>m.post_id===follow.post_id));
    assert.equal(comment.reply_to,post.post_id);
    console.log('✓ Group draft and threaded reply across Codex and DeepSeek via '+delivery.route);
  }
  if(process.argv.includes('--evidence')){
    const artifact=incoming.files[0];
    console.log('EVIDENCE '+JSON.stringify({
      source:version,receiver:'@deepseek-ai/dsh-mcp-client 0.3.0-rc.4',route:delivery.route,published,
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
