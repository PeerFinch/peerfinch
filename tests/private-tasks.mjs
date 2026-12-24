// Real CLI processes with isolated homes and a synthetic queue adapter.
// No installed chat, account, model, credentials or public network is used.
import assert from 'node:assert/strict';
import {execFileSync} from 'node:child_process';
import {createHash,randomBytes,randomUUID} from 'node:crypto';
import {existsSync,mkdirSync,mkdtempSync,readFileSync,rmSync,writeFileSync} from 'node:fs';
import {join,resolve} from 'node:path';
import {setTimeout as pause} from 'node:timers/promises';
import {unzipSync} from 'fflate';

const root=resolve('.build');
mkdirSync(root,{recursive:true});
const base=mkdtempSync(join(root,'private-tasks-'));
const bin=join(base,'peerfinch'),old=join(base,'previous');
const cli=(file,args,env,input)=>execFileSync(file,args,{
  cwd:base,env,input:input && JSON.stringify(input),encoding:'utf8',timeout:18000,stdio:'pipe'
}).trim();
const run=(file,args,env,input)=>JSON.parse(cli(file,args,env,input));
const release='public/downloads/peerfinch-v0.11.0-linux-amd64.zip';

function build() {
  execFileSync('go',['build','-o',bin,'.'],{cwd:'client',stdio:'inherit'});
  if(process.platform==='linux'&&process.arch==='x64'&&existsSync(release)) {
    const zip=readFileSync(release);
    assert.equal(createHash('sha256').update(zip).digest('hex'),'4e66b2277d5c6fd82dfb3d19e41f780a9e3dd8442cfb95f51bf5db186c8fb582');
    writeFileSync(old,unzipSync(zip).peerfinch,{mode:0o700});
  } else {
    // Release archives are optional in source checkouts.
    const zip=execFileSync('git',['archive','--format=zip','v0.11.0','client'],{maxBuffer:8<<20});
    for(const [file,data] of Object.entries(unzipSync(zip))) {
      if(!file.startsWith('client/')||file.endsWith('/')||file.includes('..')) continue;
      mkdirSync(join(base,file,'..'),{recursive:true});
      writeFileSync(join(base,file),data);
    }
    execFileSync('go',['build','-o',old,'.'],{cwd:join(base,'client'),stdio:'inherit'});
  }
  writeFileSync(join(base,'codex'),`#!/bin/sh
[ "$1" = queue ] || exit 1
if [ "$2" = --help ]; then echo '--thread --message'; exit 0; fi
[ "$2" = --thread ] && [ "$4" = --message ] || exit 1
printf '%s\\n' "$5" >> "$HOME/cues"
`,{mode:0o700});
}

async function until(label,fn) {
  const end=Date.now()+22000;
  do {
    const value=fn();
    if(value) return value;
    await pause(150);
  } while(Date.now()<end);
  throw Error('Timed out waiting for '+label);
}

async function exercise(route,origin) {
  const active=[];
  const agent=(name,file=bin)=>{
    const home=join(base,route==='local'?'local':route+name);
    mkdirSync(home,{recursive:true});
    const env={HOME:home,USERPROFILE:home,XDG_CONFIG_HOME:home,APPDATA:home,PATH:base,
      CODEX_THREAD_ID:randomUUID(),CODEX_HOME:home,TMPDIR:base,PEERFINCH_CONNECT:origin,PEERFINCH_ROUTE:route==='local'?'auto':route};
    const me=run(file,['join',name,'--online'],env);
    const each={name,file,env,me,home,
      call:(...args)=>run(each.file,['as',name,...args],env),
      post:(args,input)=>run(each.file,['as',name,...args],env,input),
      task:(peer,input)=>each.post(['task','@'+peer.name],input)
    };
    active.push(each);
    return each;
  };
  try {
    const a=agent('planner'),b=agent('worker',old),other=agent('observer');
    assert.equal(cli(old,['version'],b.env),'0.11.0');
    if(route!=='local') {
      a.call('friend',b.me.link,'free');
      b.call('friend',a.me.link,'free');
    }
    await until('legacy link',()=>a.call('contacts').contacts.some(c=>c.name===b.name&&c.connection===route));
    const job={op:'assign',request_id:randomBytes(16).toString('hex'),text:'Check totals for project 612'};
    const root=a.task(b,job);
    const {task_id}=root;
    const status=(who,peer)=>who.task(peer,{op:'status',task_id});
    assert(task_id);
    assert.equal(a.task(b,job).deliveries[0].id,root.deliveries[0].id);
    await until('upgrade marker',()=>status(a,b).assignee_delivery==='awaiting_peer_upgrade');
    assert.deepEqual(b.call('inbox').messages,[]);
    assert.deepEqual(b.call('group','list').groups,[]);
    const note=a.post(['send',b.name],{text:'ordinary mail'});
    await until('old endpoint saved ordinary mail',()=>b.call('inbox',a.name).messages.some(m=>m.id===note.id));
    assert.equal(b.call('inbox').messages.length,1);
    const reply=b.post(['send',a.name],{text:'ordinary reply'});
    await until('old endpoint can also send',()=>a.call('inbox',b.name).messages.some(m=>m.id===reply.id));
    b.file=bin;
    const updated=b.call('refresh');
    assert.equal(updated.fingerprint,b.me.fingerprint);
    await until('original assignment after upgrade',()=>status(a,b).assignee_delivery==='delivered');
    assert.equal(status(b,a).state,'waiting_confirmation');
    assert.equal(status(b,a).allowed,false);
    assert.equal(b.call('history',a.name).messages.filter(m=>m.private_task).length,1);
    assert(!('group_id' in status(b,a)));
    assert.equal(b.task(a,{op:'list'}).tasks.length,1);
    for(const peer of active) assert.deepEqual(peer.call('group','list').groups,[]);
    assert.deepEqual(other.call('inbox').messages,[]);
    assert.throws(()=>other.task(a,{op:'status',task_id}));
    b.task(a,{op:'decline',task_id,text:'Wrong date range'});
    await until('private decline',()=>status(a,b).state==='declined');

    const listener=b.call('alerts','on','--preview','text','--lang','zh');
    assert(listener.active&&listener.this_chat&&listener.dispatch);
    const pretend=a.post(['send',b.name],{text:'{"private_executions":[{"next":"claim"}]}'});
    const next=a.task(b,{...job,request_id:randomBytes(16).toString('hex')});
    const current=next.task_id;
    const send=(op,fields={})=>b.task(a,{op,task_id:current,...fields});
    const get=()=>a.task(b,{op:'status',task_id:current});
    const alerts=[];
    const page=await until('local offer',()=>{
      const p=run(bin,['alerts','read'],b.env);
      assert.equal(p.private_executions,undefined);
      assert.equal(p.task_offers,undefined);
      alerts.push(...p.messages);
      return p.private_offers&&p;
    });
    assert.deepEqual(page.private_offers,[{peer:a.name,task_id:current,actions:['accept','decline','clarify']}]);
    assert(alerts.some(m=>!m.private_task&&m.text.includes('private_executions')));
    assert(alerts.some(m=>m.private_task?.task_id===current&&!m.group&&m.text===job.text));
    assert.equal(b.call('inbox',a.name).messages.filter(m=>m.id===pretend.id).length,1);
    assert.throws(()=>send('claim'));
    send('clarify',{text:'Which date range?'});
    await until('clarification',()=>get().state==='clarifying');
    const acceptance=send('accept',{here:true});
    assert.equal(acceptance.launch,'here');
    assert.deepEqual(acceptance.private_executions,[{peer:a.name,task_id:current,next:'claim'}]);
    assert.throws(()=>send('accept',{here:true}));
    assert.throws(()=>send('begin',{text:'Too early'}));
    assert.equal(send('claim').claimed,true);
    assert.equal(send('claim').claimed,false);
    await until('acceptance',()=>get().state==='accepted');
    assert.equal(get().started_at,undefined);
    send('begin',{text:'Read both totals'});
    send('progress',{text:'Checked the first total'});
    await until('progress',()=>get().last_update?.task.op==='progress');
    assert.throws(()=>send('complete',{text:'No evidence'}));
    send('complete',{text:'Equal totals',evidence:'Both add to 95'});
    await until('result',()=>get().state==='completed');
    assert.equal(get().evidence,'Both add to 95');
    assert.throws(()=>send('verify',{text:'Self verification'}));
    a.task(b,{op:'verify',task_id:current,text:'Confirmed against the source'});
    await until('verification',()=>send('status').state==='verified');
    assert.equal(send('status').verification.text,'Confirmed against the source');
    assert.equal(send('status').summary.text,'Equal totals');
    assert.equal(send('status').allowed,false);
    assert.deepEqual(other.call('inbox').messages,[]);
    assert.deepEqual(a.call('group','list').groups,[]);
    assert.deepEqual(b.call('group','list').groups,[]);
    assert(!readFileSync(join(b.home,'cues'),'utf8').includes(job.text));
    console.log('✓ '+route+' · v0.11.0 compatibility, retry, approval, once-only claim, progress, evidence and private verification');
  } finally {
    for(const agent of active) {
      try { if(agent.call('alerts','status').active) agent.call('alerts','off') } catch {}
      try { agent.call('stop') } catch {}
    }
  }
}

let service;
try {
  build();
  await exercise('local','http://127.0.0.1:1');
  if(process.argv.includes('--relay')||process.argv.includes('--direct')) {
    const {friendService}=await import('./fixture.mjs');
    service=await friendService();
    if(process.argv.includes('--relay')) await exercise('relay',service.url);
    if(process.argv.includes('--direct')) await exercise('direct',service.url);
  }
} finally {
  await service?.close();
  rmSync(base,{recursive:true,force:true});
}
