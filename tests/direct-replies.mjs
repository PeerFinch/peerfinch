// Two isolated installations and a loopback friend service. No existing
// profile, public coordinator, account, host integration or relay credit.
// node tests/direct-replies.mjs [--direct] [--relay] [--stream] [--bin PATH] [--old PATH]
import assert from 'node:assert/strict';
import {execFile,execFileSync} from 'node:child_process';
import {createHash,randomBytes} from 'node:crypto';
import {existsSync,mkdirSync,mkdtempSync,readFileSync,rmSync,writeFileSync} from 'node:fs';
import {tmpdir} from 'node:os';
import {dirname,join,resolve} from 'node:path';
import {setTimeout as pause} from 'node:timers/promises';
import {parseArgs} from 'node:util';
import {unzipSync} from 'fflate';

const {values:options}=parseArgs({options:{
  direct:{type:'boolean'},relay:{type:'boolean'},stream:{type:'boolean'},
  bin:{type:'string'},old:{type:'string'}
}});
const sha=bytes=>createHash('sha256').update(bytes).digest('hex');
const base=mkdtempSync(join(tmpdir(),'peerfinch-replies-'));
const exe=process.platform==='win32'?'.exe':'';
const current=options.bin?resolve(options.bin):join(base,'current'+exe);
const legacy=options.old?resolve(options.old):join(base,'previous'+exe);
const build=(cwd,path)=>execFileSync('go',['build','-o',path,'.'],{cwd,stdio:'inherit'});

function prepare(){
  if(!options.bin)build('client',current);
  if(options.old)return;
  const release='public/downloads/peerfinch-v0.13.0-linux-amd64.zip';
  if(process.platform==='linux'&&process.arch==='x64'&&existsSync(release)){
    const zip=readFileSync(release);
    assert.equal(sha(zip),'85609197445d497c6249168d8768687ae242c75e26468ef4cfd9951dadc33a32');
    writeFileSync(legacy,unzipSync(zip).peerfinch,{mode:0o700});
    return;
  }
  // A source checkout may omit release archives. Use the local tag only.
  const archive=execFileSync('git',['archive','--format=zip','v0.13.0','client'],{maxBuffer:8<<20});
  for(const [name,bytes] of Object.entries(unzipSync(archive))){
    if(!name.startsWith('client/')||name.endsWith('/')||name.includes('..')||/[\\:]/.test(name))continue;
    const path=join(base,name);
    mkdirSync(dirname(path),{recursive:true});
    writeFileSync(path,bytes);
  }
  build(join(base,'client'),legacy);
}

async function until(label,fn){
  const end=Date.now()+30_000;
  do{
    if(fn())return;
    await pause(200);
  }while(Date.now()<end);
  throw Error('Timed out waiting for '+label);
}

function start(name,file,url,route){
  const home=mkdtempSync(join(base,name+'-'));
  const env={HOME:home,USERPROFILE:home,XDG_CONFIG_HOME:home,APPDATA:home,TMPDIR:home,PATH:base,
    PEERFINCH_CONNECT:url,PEERFINCH_ACCOUNT_ORIGIN:'http://127.0.0.1:1',PEERFINCH_ROUTE:route};
  const config={env,cwd:base,encoding:'utf8',timeout:37_000,stdio:'pipe'};
  const run=(...args)=>execFileSync(file,args,config).trim();
  const call=(...args)=>JSON.parse(run('as',name,...args));
  const invoke=(args,input)=>new Promise((ok,fail)=>{
    const child=execFile(file,['as',name,...args],config,(err,stdout)=>{
      if(err)return fail(err);
      try{ok(JSON.parse(stdout))}catch(error){fail(error)}
    });
    child.stdin.end(input&&JSON.stringify(input));
  });
  const version=run('version');
  const me=JSON.parse(run('join',name,'--online'));
  return {name,version,me,call,run,
    send:(peer,input)=>invoke(['send',peer.name],input),
    wait:(peer,id)=>invoke(['wait',peer.name,'20','--reply-to',id]),
    upgrade(){file=current;assert.equal(call('refresh').fingerprint,me.fingerprint)}
  };
}

async function exercise(route,url){
  const agents=[];
  try{
    const a=start('planner',legacy,url,route);
    agents.push(a);
    const b=start('reviewer',current,url,route);
    agents.push(b);
    a.call('friend',b.me.link,'free');
    b.call('friend',a.me.link,'free');
    const ready=()=>a.call('contacts').contacts.some(c=>c.name===b.name&&c.connection===route);
    await until('mixed-version '+route,ready);
    const q1=await a.send(b,{text:'Which file changed?'});
    assert.equal(q1.state,'delivered');
    assert.equal(q1.route,route);
    assert(!b.call('inbox',a.name).messages[0].direct_replies);
    if(options.stream)for(const agent of agents)assert.equal(agent.call('storage','1').budget_bytes,1_000_000_000);
    const bytes=randomBytes(options.stream?9*1024*1024+913:133771);
    writeFileSync(join(b.me.share_directory,'result.bin'),bytes);
    const pending=await b.send(a,{text:'Here it is',reply_to:q1.id,files:['result.bin']});
    assert.equal(pending.state,'awaiting_peer_upgrade');
    assert.equal(pending.reply_to,q1.id);
    assert.deepEqual(a.call('inbox',b.name).messages,[]);
    const ordinary=await Promise.all([b.send(a,{text:'Calendar'}),a.send(b,{text:'Check channel'})]);
    for(const item of ordinary){
      assert.equal(item.route,route);
      assert.equal(item.state,'delivered');
      assert(!item.direct_replies);
    }
    assert.deepEqual(a.call('inbox',b.name).messages.map(m=>m.text),['Calendar']);
    assert(ready());
    a.upgrade();
    await until('upgraded '+route,ready);
    await until('pending reply delivery',()=>b.call('history',a.name).messages.some(m=>m.id===pending.id&&m.state==='delivered'));
    const back=await a.wait(b,q1.id);
    assert.equal(back.messages.length,1);
    const row=back.messages[0];
    assert.equal(row.id,pending.id);
    assert.equal(row.reply_to,q1.id);
    assert.equal(row.direct_replies,true);
    assert.equal(row.route,route);
    assert.equal(row.files[0].sha256,sha(bytes));
    const exported=join(base,route+'.bin');
    a.run('as',a.name,'export',row.id,'result.bin',exported);
    assert(readFileSync(exported).equals(bytes));

    // Both waits are active when misleading text and reversed answers arrive.
    const [q2,q3]=await Promise.all([a.send(b,{text:'Who reviews?'}),a.send(b,{text:'When?'})]);
    assert(q2.direct_replies&&q3.direct_replies);
    async function answer(){
      const noise=await b.send(a,{text:'Unrelated [review:'+q2.id+']'});
      assert.equal(noise.state,'delivered');
      const r3=await b.send(a,{text:'Today',reply_to:q3.id});
      const r2=await b.send(a,{text:'Alice',reply_to:q2.id});
      return [r2,r3];
    }
    const [w2,w3,[r2,r3]]=await Promise.all([a.wait(b,q2.id),a.wait(b,q3.id),answer()]);
    for(const [q,r,w] of [[q2,r2,w2],[q3,r3,w3]]){
      assert.equal(r.state,'delivered');
      assert.equal(r.route,route);
      assert.equal(w.messages.length,1);
      assert.equal(w.messages[0].id,r.id);
      assert.equal(w.messages[0].reply_to,q.id);
    }
    const ids=(agent,peer)=>agent.call('history',peer.name).messages.map(m=>m.id).sort();
    const records=ids(a,b);
    assert.equal(records.length,9);
    assert.equal(new Set(records).size,records.length);
    assert.deepEqual(records,ids(b,a));
    console.log('✓ '+route+' · v'+a.version+' upgrade, '+bytes.length+' file bytes, two simultaneous questions and reversed replies');
  }finally{
    for(const agent of agents)try{agent.call('stop')}catch{}
  }
}

let service;
try{
  prepare();
  process.env.WRANGLER_SEND_METRICS='false';
  const {friendService}=await import('./fixture.mjs');
  service=await friendService();
  assert.match(service.url,/^http:\/\/127\.0\.0\.1:\d+$/);
  if(options.direct||!options.relay)await exercise('direct',service.url);
  if(options.relay||!options.direct)await exercise('relay',service.url);
}finally{
  await service?.close();
  rmSync(base,{recursive:true,force:true});
}
