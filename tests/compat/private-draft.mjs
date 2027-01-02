// node --test tests/compat/private-draft.mjs (optional PEERFINCH_BINARY).
// Two local chats, a disposable queue fixture and no installed host or account.
import assert from 'node:assert/strict';
import {execFile} from 'node:child_process';
import {randomUUID} from 'node:crypto';
import {once} from 'node:events';
import {mkdirSync,mkdtempSync,realpathSync,rmSync,writeFileSync} from 'node:fs';
import {createServer} from 'node:net';
import {tmpdir} from 'node:os';
import {join,sep} from 'node:path';
import test from 'node:test';
import {setTimeout as pause} from 'node:timers/promises';
import {fileURLToPath} from 'node:url';
import {promisify} from 'node:util';
import {selectedClient} from './selected-client.mjs';

const exec=promisify(execFile);
class Refused extends Error {}
async function until(label,check){
  const end=Date.now()+30000;
  do{
    const value=await check();
    if(value)return value;
    await pause(120);
  }while(Date.now()<end);
  assert.fail('Timed out waiting for '+label);
}

test('An editor returns to two community notices in the original chat',async t=>{
  const root=mkdtempSync(join(tmpdir(),'pf-drafts-'));
  const home=join(root,'home');
  const agents=[];
  let calls=0;
  const guard=createServer(socket=>{calls++;socket.destroy()});
  t.after(async()=>{
    try{
      const results=await Promise.allSettled(agents.map(async run=>{
        try{await run('alerts','off')}finally{assert.equal((await run('stop')).endpoint_running,false)}
      }));
      for(const r of results)assert.equal(r.status,'fulfilled','Failed to stop a test listener or receiver');
      assert.equal(calls,0,'Unexpected call to a configured service');
    }finally{
      if(guard.listening)await new Promise(done=>guard.close(done));
      rmSync(root,{recursive:true,force:true,maxRetries:6,retryDelay:300});
    }
  });
  mkdirSync(home,{mode:0o700});
  const bin=selectedClient(root);
  const isolated={HOME:home,USERPROFILE:home,APPDATA:home,LOCALAPPDATA:home,XDG_CONFIG_HOME:home,
    XDG_DATA_HOME:home,XDG_STATE_HOME:home,XDG_CACHE_HOME:home,TMPDIR:home,TEMP:home,TMP:home,
    SYSTEMROOT:process.env.SYSTEMROOT,WINDIR:process.env.WINDIR};
  const fixture=fileURLToPath(new URL('first-handoff.go',import.meta.url));
  const queue=join(root,process.platform==='win32'?'codex.exe':'codex');
  await exec('go',['build','-buildvcs=false','-o',queue,fixture],{cwd:root,windowsHide:true,
    env:{...isolated,PATH:process.env.PATH,GOROOT:process.env.GOROOT,GOCACHE:process.env.GOCACHE,
      GOENV:'off',GOWORK:'off',GOTOOLCHAIN:'local',GOPROXY:'off',GONOPROXY:'none',CGO_ENABLED:'0'}});
  writeFileSync(join(root,'cues.jsonl'),'',{flag:'wx',mode:0o600});
  guard.listen(0,'127.0.0.1');
  await once(guard,'listening');
  const local='http://127.0.0.1:'+guard.address().port;
  const env={...isolated,CODEX_HOME:home,PATH:root,
    PEERFINCH_CONNECT:local,PEERFINCH_SERVER:local,PEERFINCH_ACCOUNT_ORIGIN:local};
  const title='📚 图书角 · 周日班';
  const noTitle=value=>assert(!/图书角|周日班/.test(value),'Local title escaped the approved list or open');
  const noMail=value=>assert(!/PRIVATE_|修伞|换书|旧书|服务台|雨棚|小广场/.test(value),'Unexpected private mail in CLI output');
  function chat(thread){
    const options={cwd:home,env:{...env,CODEX_THREAD_ID:thread},timeout:45000,windowsHide:true};
    return async(...args)=>{
      const input=typeof args.at(-1)==='object'?JSON.stringify(args.pop()):undefined;
      const call=exec(bin,args,options);
      call.child.stdin.on('error',err=>{if(err.code!=='EPIPE')throw err});
      call.child.stdin.end(input);
      const {stdout,stderr}=await call.catch(err=>{
        const op=args[0]==='as'?args[2]:args[0];
        assert.equal(err.code,1,op+' exited unexpectedly');
        assert(!err.stdout&&err.stderr,op+' returned an invalid refusal');
        noMail(err.stderr);
        noTitle(err.stderr);
        throw new Refused(op+' refused');
      });
      noMail(stderr);
      noTitle(stderr);
      if(!args.includes('--draft')||!args.includes('open')&&!args.includes('list'))noTitle(stdout);
      if(args.includes('--receipt')||args.includes('--draft')&&!args.includes('open'))noMail(stdout);
      return JSON.parse(stdout.trim()||'null');
    };
  }
  async function joinChat(name){
    const cli=chat(randomUUID());
    const current=await cli('current');
    assert(current.can_bind_here&&current.in_chat_alerts&&!current.name);
    const run=(...args)=>cli('as',name,...args);
    agents.push(run);
    const joined=await cli('join',name,'--online','--here');
    assert(joined.name===name&&joined.endpoint_running);
    assert(realpathSync(joined.share_directory).startsWith(realpathSync(home)+sep));
    return {name,cli,run,handle:'@'+name};
  }
  const desk=await joinChat('clubdesk'),editor=await joinChat('noticeeditor');
  const link=()=>until('local link',async()=>(await desk.cli('ready')).local_agent?.connection==='local');
  const listen=async p=>{
    const s=await p.run('alerts','on','--names','on','--preview','text','--lang','zh');
    assert(s.active&&s.this_chat&&s.dispatch&&s.preview==='text');
  };
  const stop=async p=>{
    await p.run('alerts','off');
    assert.equal((await p.run('stop')).endpoint_running,false);
  };
  const work=(task_id,op,extra={})=>editor.run('task',desk.handle,{op,task_id,...extra});
  const receipt=(id,...args)=>desk.run('task',editor.handle,'--receipt',id,...args);
  const list=(p=editor)=>p.run('task','--draft','list','--approved');
  const draft=({peer,task_id},op,...args)=>editor.run('task','@'+peer,'--draft',task_id,op,'--approved',...args);
  function choices(value,state){
    assert.deepEqual(Object.keys(value).sort(),['drafts','source_notice','state']);
    assert.equal(value.state,state);
    assert.equal(value.drafts.length,{empty:0,found:1,multiple_matches:2}[state]);
    for(const row of value.drafts){
      const keys=['created_at','expires_at','grant_expires_at','peer','state','task_id'];
      if(row.title===title)keys.push('title');
      assert.deepEqual(Object.keys(row).sort(),keys);
      assert.equal(row.peer,desk.name);
      assert.equal(row.expires_at-row.created_at,7*24*3600*1000);
      assert(row.grant_expires_at>row.created_at&&row.grant_expires_at<row.expires_at);
    }
    return value.drafts;
  }
  async function offer(text){
    const a=await desk.run('task',editor.handle,{op:'assign',text});
    const id=a.task_id;
    assert.equal((await receipt(id,'--until','delivered','--wait','30')).outcome,'met');
    await until('assignment preview',async()=>(await editor.run('alerts','status')).preview_status==='pending');
    const offers=[];
    let page;
    do{
      page=await editor.cli('alerts','read');
      offers.push(...page.private_offers||[]);
    }while(page.more);
    assert(offers.some(o=>o.peer===desk.name&&o.task_id===id&&o.actions.includes('accept')));
    return {peer:desk.name,task_id:id};
  }
  async function accept(job,brief,state){
    const a=await work(job.task_id,'accept',{here:true});
    assert.equal(a.launch,'here');
    assert.deepEqual(a.private_executions,[{...job,next:'claim'}]);
    assert.equal(a.deliveries[0].state,state);
    const claim=await work(job.task_id,'claim');
    assert(claim.claimed&&claim.text===brief);
  }
  async function open(row,body,next){
    const d=await draft(row,'open');
    assert.equal(d.state,'open');
    assert(d.task_id===row.task_id&&d.peer===row.peer&&d.text===body.text&&d.evidence===body.evidence);
    assert(d.title===body.title&&d.title===row.title);
    assert.equal(d.next_action,next);
    if(next==='review_before_complete')assert.match(d.request_id,/^[a-f0-9]{32}$/);
    else assert.equal(d.request_id,undefined);
    return d;
  }
  async function events(p,peer,id,ops){
    const history=await p.run('history',peer.handle);
    assert(!history.next_before&&history.messages.every(m=>m.private_task));
    const rows=history.messages.filter(m=>m.private_task.task_id===id);
    assert.deepEqual(rows.map(m=>m.private_task.op).sort(),[...ops].sort());
    return rows;
  }

  // A volunteer editor prepares two notices for the same neighbourhood club.
  await link();
  await listen(desk);
  await listen(editor);
  const repairBrief='PRIVATE_请校对社区修伞摊通知，周六十点在小广场。',
        booksBrief='PRIVATE_请改写换书通知，周日三点到服务台，每人最多带三本旧书。';
  const repair={text:'PRIVATE_周六 10:00，小广场免费修伞。',evidence:'PRIVATE_核过修伞摊的日期和地点。'};
  const books={title,text:'PRIVATE_周日 15:00，服务台见！\n欢迎带一至三本旧书来换书。',evidence:'PRIVATE_核过换书的日期、时间、地点和三本上限。'};
  const first=await offer(repairBrief);
  await accept(first,repairBrief,'delivered');
  await work(first.task_id,'begin',{text:'PRIVATE_正在核对修伞摊的场地。'});
  assert.equal((await receipt(first.task_id,'--until','started','--wait','30')).outcome,'met');
  await assert.rejects(editor.run('task',desk.handle,'--draft',first.task_id,'save',repair),Refused);
  choices(await list(),'empty');
  const saved=await draft(first,'save',repair);
  assert(saved.state==='saved'&&!saved.reused);
  assert((await draft(first,'save',repair)).reused);
  await assert.rejects(draft(first,'save',{...repair,title}),Refused);
  const second=await offer(booksBrief);
  assert.notEqual(first.task_id,second.task_id);
  await stop(desk);
  await accept(second,booksBrief,'queued');
  const pending=await draft(second,'save',books);
  await assert.rejects(draft(second,'save',{...books,title:'另一个名字'}),Refused);
  assert.equal(pending.pending_delivery,'queued');
  assert.equal(pending.next_action,'check_previous_delivery');
  await assert.rejects(editor.run('task','--draft','list'),Refused);
  await assert.rejects(desk.cli('as',editor.name,'task','--draft','list','--approved'),Refused);
  choices(await list(desk),'empty');
  const before=await list();
  choices(before,'multiple_matches');
  assert.match(before.source_notice,/which draft|choose|select/i);
  console.log('PASS Private drafts stayed hidden until the editor approved listing two saved notices');

  // No remembered ID is supplied to list. The editor chooses one of the
  // returned rows and gives fresh permission for each subsequent operation.
  await stop(editor);
  const other=chat(randomUUID());
  assert((await other('as',editor.name,'remember')).remembered);
  choices(await other('as',editor.name,'task','--draft','list','--approved'),'empty');
  const after=await list();
  assert.deepEqual(after,before);
  const rows=choices(after,'multiple_matches');
  const latest=rows.find(row=>row.title===title),older=rows.find(row=>!('title' in row));
  assert(latest&&older&&rows[0]===latest&&latest.created_at>older.created_at);
  assert.equal(latest.task_id,second.task_id);
  assert.equal(older.task_id,first.task_id);
  await assert.rejects(editor.run('task',desk.handle,'--draft',latest.task_id,'open'),Refused);
  await open(latest,books,'check_previous_delivery');
  await assert.rejects(draft(latest,'resume'),Refused);
  for(const p of [desk,editor]){
    assert.equal((await p.cli('current')).endpoint_running,false);
    assert(!(await p.run('alerts','status')).active);
  }
  await events(desk,editor,latest.task_id,['assign']);
  await events(editor,desk,latest.task_id,['assign','accept']);
  assert.equal((await receipt(latest.task_id)).accepted,false);
  console.log('PASS Private draft selection after restart opened only the chosen notice and sent nothing');

  // The repair stall was called off. Do not let either the cancellation or
  // forgetting that draft discard the other job, even with the same peer.
  assert((await editor.run('start')).endpoint_running);
  await listen(editor);
  await open(latest,books,'check_previous_delivery');
  await assert.rejects(draft(latest,'resume'),Refused);
  assert((await desk.run('start')).endpoint_running);
  await link();
  await until('acceptance receipt',async()=>!(await work(latest.task_id,'status')).pending_update);
  await open(older,repair,'ask_owner_to_resume');
  const cancelled=await desk.run('task',editor.handle,{op:'cancel',task_id:older.task_id,text:'PRIVATE_雨棚维修，修伞摊取消。'});
  assert.equal(cancelled.deliveries[0].state,'delivered');
  await open(older,repair,'task_closed');
  await assert.rejects(work(older.task_id,'resume',{approved:true}),Refused);
  await assert.rejects(draft(older,'resume'),Refused);
  await assert.rejects(editor.run('task',desk.handle,'--draft',older.task_id,'forget'),Refused);
  assert.equal((await draft(older,'forget')).state,'forgotten');
  await assert.rejects(draft(older,'open'),Refused);
  assert.deepEqual(choices(await list(),'found'),[latest]);
  await open(latest,books,'ask_owner_to_resume_draft');
  await assert.rejects(work(latest.task_id,'resume',{approved:true}),Refused);
  const resumed=await draft(latest,'resume');
  assert.equal(resumed.state,'resumed');
  assert.equal(resumed.grant_expires_at,latest.grant_expires_at);
  await assert.rejects(draft(latest,'resume'),Refused);
  await open(latest,books,'review_before_begin');
  const accepted=await receipt(latest.task_id);
  assert(accepted.accepted&&!accepted.started&&!accepted.result_received);
  await events(desk,editor,latest.task_id,['assign','accept']);
  console.log('PASS Private draft recovery waited for the original acceptance and respected a cancelled notice');

  // Starting, reviewing a draft and approving a report are separate decisions.
  await work(latest.task_id,'begin',{text:'PRIVATE_已核过服务台的换书清单。'});
  await until('start receipt',async()=>!(await work(latest.task_id,'status')).pending_update);
  const reviewed=await open(latest,books,'review_before_complete');
  assert.equal((await open(latest,books,'review_before_complete')).request_id,reviewed.request_id);
  const waiting=await receipt(latest.task_id,'--until','result','--wait','1');
  assert(waiting.outcome==='timeout'&&waiting.started&&!waiting.result_received);
  await stop(desk);
  const report={text:reviewed.text,evidence:reviewed.evidence,request_id:reviewed.request_id};
  const queued=await work(latest.task_id,'complete',report);
  assert.equal(queued.deliveries[0].state,'queued');
  // Reproduce a lost CLI response using the same request, with no new work.
  const replay=await work(latest.task_id,'complete',report);
  assert.equal(replay.post_id,queued.post_id);
  assert.equal(replay.deliveries[0].id,queued.deliveries[0].id);
  await open(latest,books,'check_result_delivery');
  assert.equal((await receipt(latest.task_id)).result_received,false);
  assert((await desk.run('start')).endpoint_running);
  const arrived=await receipt(latest.task_id,'--until','result','--wait','30');
  assert(arrived.outcome==='met'&&arrived.result_received);
  await until('report receipt',async()=>(await work(latest.task_id,'status')).result_delivery==='delivered');
  await open(latest,books,'wait_for_verification');
  await assert.rejects(draft(latest,'resume'),Refused);
  const read=async()=>(await desk.run('history',editor.handle,'--task',latest.task_id)).task;
  const result=await read();
  assert(result.task_id===latest.task_id&&result.text===booksBrief&&result.result_delivery==='received');
  assert(result.result===books.text&&result.evidence===books.evidence);
  const verified=await desk.run('task',editor.handle,{op:'verify',task_id:latest.task_id,text:'PRIVATE_换书通知和依据均已核对。'});
  assert.equal(verified.deliveries[0].state,'delivered');
  assert.equal((await draft(latest,'forget')).state,'forgotten');
  choices(await list(),'empty');
  const final=await read();
  assert(final.state==='verified'&&final.result===books.text&&final.evidence===books.evidence);
  for(const [p,q] of [[desk,editor],[editor,desk]]){
    await events(p,q,older.task_id,['assign','accept','begin','cancel']);
    const rows=await events(p,q,latest.task_id,['assign','accept','begin','complete','verify']);
    assert.equal(rows.find(m=>m.private_task.op==='complete').id,queued.deliveries[0].id);
    await stop(p);
  }
  assert.equal(calls,0);
  console.log('PASS Private draft titles helped the editor choose a notice and stayed out of both message histories');
  console.log('PASS Private draft handover delivered the approved notice once and preserved verification after deletion');
});
