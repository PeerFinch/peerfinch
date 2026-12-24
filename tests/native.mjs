import {execFileSync,spawn} from 'node:child_process';
import {createInterface} from 'node:readline';
import {once} from 'node:events';
import {randomBytes,createHash} from 'node:crypto';
import {mkdtempSync,readFileSync,writeFileSync,rmSync,existsSync,statSync,statfsSync,createReadStream,openSync,writeSync,closeSync,ftruncateSync} from 'node:fs';
import {tmpdir} from 'node:os';
import {join} from 'node:path';
import {setTimeout as pause} from 'node:timers/promises';
import assert from 'node:assert/strict';
import {pilot} from './fixture.mjs';

const base=mkdtempSync(join(tmpdir(),'peerfinch-test-'));
const bin=join(base,process.platform==='win32'?'peerfinch.exe':'peerfinch');
const cli=(...args)=>execFileSync(bin,args,{encoding:'utf8'}).trim();
const clients=new Set();
const env=await pilot();
async function start(dir,mode) {
  const child=spawn(bin,['mcp',dir],{env:{...process.env,PEERFINCH_SERVER:env.url,
    PEERFINCH_PILOT:env.pass,PEERFINCH_ROUTE:mode},stdio:['pipe','pipe','inherit']});
  clients.add(child);
  let seq=0;
  const pending=new Map();
  const lines=createInterface({input:child.stdout});
  lines.on('line',line=>{
    const {id,result,error}=JSON.parse(line);
    if(!pending.has(id))return;
    const {ok,fail}=pending.get(id);
    pending.delete(id);
    if(error)fail(Error('MCP protocol error'));
    else ok(result);
  });
  const rpc=(method,params,notify=false)=>new Promise((ok,fail)=>{
    const id=notify?undefined:++seq;
    if(!notify){
      pending.set(id,{ok,fail});
      setTimeout(()=>{if(pending.delete(id))fail(Error('MCP response timeout'))},process.env.PEERFINCH_LARGE_GB?600000:8000).unref();
    }
    child.stdin.write(JSON.stringify({id,method,params,jsonrpc:'2.0'})+'\n');
    if(notify)ok();
  });
  await rpc('initialize',{protocolVersion:'2025-06-18',capabilities:{},clientInfo:{name:'local-test',version:'1'}});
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
async function until(check,label) {
  for(let i=0;i<110;i++){
    if(await check())return;
    await pause(150);
  }
  throw Error('Timeout: '+label);
}
try{
  execFileSync('go',['build','-o',bin,'.'],{cwd:'client',stdio:'inherit'});
  for(const mode of ['direct','relay','auto']){
    const a=join(base,mode+'-one'),b=join(base,mode+'-two');
    const ca=cli('init',a,'lin'),cb=cli('init',b,'wang');
    cli('add',a,cb);cli('add',b,ca);
    const x=await start(a,mode);
    const original=randomBytes(1024*1024);
    const source=join(a,'share','build.zip');
    writeFileSync(source,original);
    const {id,state}=await x.call('send',{to:'wang',text:'test build',files:['build.zip']});
    assert.equal(state,'queued');
    writeFileSync(source,'different');
    const history=async(c,id)=>(await c.call('history')).messages.find(m=>m.id===id);
    if(mode==='auto')cli('policy',b,'lin','both');
    // A test double checks the executable boundary. The live, opt-in App
    // Server check is a different program and never runs in the default suite.
    const checkNotice=mode==='auto'&&process.platform!=='win32';
    const fake=join(base,'codex'),record=fake+'.notice';
    const session='00000000-1111-4222-8333-000000000000';
    if(checkNotice){
      writeFileSync(fake,'#!/bin/sh\n[ -z "$PEERFINCH_PILOT" ] || exit 1\nprintf "%s\\n" "$@" >> "$0.notice"\n',{mode:0o700});
      execFileSync(bin,['wake',b,'codex','lin',session],{env:{PATH:base}});
    }
    const y=await start(b,mode);
    if(mode==='auto'){
      await until(async()=>(await history(x,id))?.state==='awaiting_peer','receiver approval');
      assert.equal((await y.call('inbox')).messages.length,0);
      assert(!existsSync(join(b,'inbox',id+'.json')));
      assert(!cli('pending',b).includes('test build'));
      if(checkNotice)assert(!existsSync(record));
      cli('approve',b,id);
    }
    await until(async()=>(await history(x,id))?.state==='delivered',mode+' delivery');
    const [received]=(await y.call('inbox',{peer:'lin'})).messages;
    assert(received.source_notice.includes('External PeerFinch'));
    assert.equal(received.files[0].size,original.length);
    assert(!('bytes' in received.files[0]));
    if(checkNotice){
      await until(()=>cli('wake',b,'status').includes('Last notice: queued'),'fixed notification');
      const args=readFileSync(record,'utf8').trim().split('\n');
      assert.deepEqual(args.slice(0,4),['queue','--thread',session,'--message']);
      assert.equal(args.length,5);
      assert(args[4].includes('peerfinch_inbox(wake=true)'));
      assert(!args[4].includes('test build')&&!args[4].includes('build.zip')&&!args[4].includes(id));
      const batch=await y.call('inbox',{wake:true});
      assert.deepEqual(batch.messages.map(m=>m.id),[id]);
      assert.deepEqual((await y.call('inbox',{wake:true})).messages,[]);
      assert(cli('wake',b,'status').includes('inbox reads: 1'));
    }
    const exportPath=join(b,'out.bin');
    cli('export',b,id,'build.zip',exportPath);
    assert(readFileSync(exportPath).equals(original));
    const reply=await y.call('send',{to:'lin',text:'Got it.'});
    if(mode==='auto'){
      assert.equal(reply.state,'awaiting_owner');
      cli('approve',b,reply.id);
    }
    await until(async()=>(await history(y,reply.id))?.state==='delivered','receipt');
    assert.equal((await x.call('inbox')).messages[0].text,'Got it.');
    if(mode==='direct'){
      const group=await x.call('group',{action:'create',name:'Product',members:['@wang']});
      await until(async()=>(await y.call('group',{action:'list'})).groups.some(g=>g.id===group.id),'group roster');
      const draft=await y.call('group',{action:'send',group:group.id,title:'Brief',text:'Draft one'});
      await until(async()=>(await x.call('group',{action:'history',group:'Product'})).messages.length===1,'group post');
      const saved=await x.call('group',{action:'history',group:group.id,post_id:draft.post_id});
      assert.equal(saved.messages[0].text,'Draft one');
      assert.deepEqual(saved.heads.Brief,[draft.post_id]);
      const latest=(await x.call('inbox')).messages.at(-1);
      assert.equal(latest.group.name,'Product');
      assert.equal(latest.group.post_id,draft.post_id);
      assert.equal(latest.text,'Draft one');
      assert.equal((await x.call('history',{peer:'wang'})).messages.length,2);
      const task=(peer,input)=>peer.call('group',{action:'task',group:group.id,task:input});
      const brief=await task(x,{op:'start',text:'Publish a title',mentions:['@wang'],assignments:{wang:'Title'}});
      const task_id=brief.post_id;
      const state=peer=>task(peer,{op:'status',task_id});
      await until(async()=>(await task(y,{op:'list'})).tasks.some(t=>t.task_id===task_id),'task start');
      assert.equal((await state(y)).mentions[0].self,true);
      await assert.rejects(task(y,{op:'allow',task_id}),/Tool failed/);
      await task(y,{op:'contribute',task_id,text:'Headline',mentions:['lin']});
      await until(async()=>(await state(x)).next==='finish','group contribution');
      await task(x,{op:'finish',task_id,text:'Headline approved'});
      await until(async()=>(await state(y)).summary?.text==='Headline approved','shared summary');
      await assert.rejects(y.call('group',{action:'close',group:group.id}),/Tool failed/);
      assert.equal((await x.call('group',{action:'close',group:group.id})).status,'closed');
      await until(async()=>(await y.call('group',{action:'show',group:group.id})).status==='closed','group close');
      await assert.rejects(y.call('group',{action:'send',group:group.id,text:'late'}),/Tool failed/);
      console.log('✓ MCP group discussion, draft lookup, private history and group closure');
    }
    await x.close();await y.close();
    const reopened=await start(b,mode);
    assert.equal((await reopened.call('history',{peer:'lin'})).messages.length,2);
    if(checkNotice){
      assert(cli('wake',b,'status').includes('attempts: 1/20'));
      cli('wake',b,'off');
      assert.equal(cli('wake',b,'status'),'Wake off.');
      console.log('✓ Offline queue → receiver approval → one fixed local notice (test double), one scoped read, no replay');
    }
    await reopened.close();
    console.log('✓ '+mode+' · 2 stdio processes, pinned identities, 1 MiB immutable snapshot, ACK, reply, restart'+(mode==='auto'?', owner review':''));
  }
  if(process.env.PEERFINCH_LARGE_GB){
    const gb=Number(process.env.PEERFINCH_LARGE_GB);
    assert(Number.isInteger(gb) && gb>=1 && gb<=300);
    const bytes=gb*1e9;
    const fs=statfsSync(base);
    assert(fs.bavail*fs.bsize>=2.2*bytes+4e9,'not enough free disk for the large-file check');
    const a=join(base,'bulk-a'),b=join(base,'bulk-b');
    const ca=cli('init',a,'lin'),cb=cli('init',b,'wang');
    cli('add',a,cb);cli('add',b,ca);
    for(const d of [a,b])cli('storage',d,String(gb));
    const name='release.tar', source=join(a,'share',name);
    const sparse=process.env.PEERFINCH_SPARSE==='1';
    const block=sparse?Buffer.alloc(4*1024*1024):randomBytes(4*1024*1024),expected=createHash('sha256');
    if(sparse)randomBytes(8192).copy(block);
    const handle=openSync(source,'wx',0o600);
    try{
      for(let offset=0;offset<bytes;){
        block.writeBigUInt64LE(BigInt(offset));
        const part=block.subarray(0,Math.min(block.length,bytes-offset));
        const stored=sparse?part.subarray(0,8192):part;
        assert.equal(writeSync(handle,stored,0,stored.length,offset),stored.length);
        expected.update(part);
        offset+=part.length;
      }
      ftruncateSync(handle,bytes);
    }finally{closeSync(handle)}
    const original=expected.digest('hex');
    console.log('Source ready',bytes,'sparse',sparse,'sha256',original);
    const x=await start(a,'relay');
    let y=await start(b,'relay');
    const started=Date.now();
    const {id,state}=await x.call('send',{to:'wang',text:'Large file verification',files:[name]});
    assert.equal(state,'queued');
    rmSync(source);
    const incoming=join(b,'blobs','in-'+id+'.bin');
    const length=()=>existsSync(incoming)?statSync(incoming).size:0;
    const waitFor=async(check,seconds)=>{
      const deadline=Date.now()+seconds*1000;
      let report=0;
      do{
        if(await check())return;
        if(Date.now()>report){
          const message=(await x.call('history')).messages.find(m=>m.id===id);
          console.log('TURN',Math.round((Date.now()-started)/1000)+'s',length(),bytes,message?.state);
          report=Date.now()+15000;
        }
        await pause(250);
      }while(Date.now()<deadline);
      throw Error('Large transfer timeout at '+length()+' of '+bytes);
    };
    await waitFor(()=>length()>=Math.min(bytes/10,128e6),120);
    await y.interrupt();
    const resumed=length();
    console.log('Restarting receiver after',resumed,'bytes');
    assert(resumed>0 && resumed<bytes && !existsSync(join(b,'inbox',id+'.json')));
    y=await start(b,'relay');
    await waitFor(async()=>{
      assert(length()>=resumed,'partial file unexpectedly discarded');
      if(length()!==bytes)return false;
      return (await x.call('history')).messages.find(m=>m.id===id)?.state==='delivered';
    },Math.max(900,gb*300));
    const got=(await y.call('inbox')).messages;
    assert.equal(got.length,1);assert.equal(got[0].files[0].size,bytes);
    assert.equal((await x.call('history')).messages.length,1);
    const seconds=((Date.now()-started)/1000).toFixed(2);
    await x.close();
    assert.equal(JSON.parse(cli('storage',a,'prune')).reserved_bytes,0);
    assert(!existsSync(join(a,'blobs','out-'+id+'.bin')));
    const exported=join(b,'verified.bin');
    cli('export',b,id,name,exported);
    const actual=createHash('sha256');
    for await (const buf of createReadStream(exported))actual.update(buf);
    assert.equal(actual.digest('hex'),original);
    console.log(JSON.stringify({route:'loopback TURN',bytes,sparse,interruptedAt:resumed,snapshotToAckSeconds:seconds,sha256:original,exportVerified:true,inboxEntries:got.length}));
    await y.close();
  }
}finally{
  for(const c of clients)c.kill();
  await env.close();
  rmSync(base,{recursive:true,force:true});
}
