// node --test tests/compat/private-receipts.mjs (optional PEERFINCH_BINARY).
// Real local CLI posts and approvals. No clock changes or seeded history.
import assert from 'node:assert/strict';
import {execFile} from 'node:child_process';
import {createHash,randomUUID} from 'node:crypto';
import {once} from 'node:events';
import {lstatSync,mkdirSync,mkdtempSync,readdirSync,readFileSync,realpathSync,rmSync,writeFileSync} from 'node:fs';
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
async function until(label,read){
  const end=Date.now()+30000;
  do{
    if(await read())return;
    await pause(150);
  }while(Date.now()<end);
  assert.fail('Timed out waiting for '+label);
}

// Compare both the contents and write times of the stopped profiles and
// host queue without printing private filenames or contents on failure.
function snapshot(home,cues){
  const hash=createHash('sha256');
  function visit(path){
    const stat=lstatSync(path,{bigint:true});
    hash.update(path+'\0');
    if(stat.isDirectory()){
      for(const name of readdirSync(path).sort())visit(join(path,name));
    }else{
      assert(stat.isFile());
      hash.update(String(stat.mtimeNs)).update(readFileSync(path));
    }
  }
  visit(home);
  visit(cues);
  return hash.digest('hex');
}

test('A morning desk checks private assignments across two editors and a restart',async t=>{
  const root=mkdtempSync(join(tmpdir(),'pf-receipts-'));
  const home=join(root,'home'),cues=join(root,'cues.jsonl');
  const agents=[],threads=[],posts=[];
  let calls=0;
  const guard=createServer(socket=>{calls++;socket.destroy()});
  async function stop(agent){
    try{await agent.run('alerts','off')}finally{
      assert.equal((await agent.run('stop')).endpoint_running,false);
    }
  }
  t.after(async()=>{
    try{
      const stopped=await Promise.allSettled(agents.map(stop));
      for(const r of stopped)assert.equal(r.status,'fulfilled','Failed to stop a test listener or receiver');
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
    env:{...isolated,PATH:process.env.PATH,GOROOT:process.env.GOROOT,
      GOCACHE:process.env.GOCACHE||join(root,'build','go-build'),
      GOENV:'off',GOWORK:'off',GOTOOLCHAIN:'local',GOPROXY:'off',GONOPROXY:'none',CGO_ENABLED:'0'}});
  writeFileSync(cues,'',{flag:'wx',mode:0o600});
  guard.listen(0,'127.0.0.1');
  await once(guard,'listening');
  const local='http://127.0.0.1:'+guard.address().port;
  const env={...isolated,CODEX_HOME:home,PATH:root,
    PEERFINCH_CONNECT:local,PEERFINCH_SERVER:local,PEERFINCH_ACCOUNT_ORIGIN:local};
  const noMail=value=>assert(!/PRIVATE_|校样|加印|校对|截稿|核验|夜班|早班|pf-receipts-/.test(value)&&
    !threads.some(id=>value.includes(id))&&!posts.some(p=>value.includes(p.id)),
    'Private content, a host session or a transport ID escaped a detail read');
  function chat(){
    const thread=randomUUID();
    threads.push(thread);
    const options={cwd:home,env:{...env,CODEX_THREAD_ID:thread},timeout:45000,windowsHide:true};
    return async(...args)=>{
      const input=typeof args.at(-1)==='object'?JSON.stringify(args.pop()):undefined;
      const call=exec(bin,args,options);
      call.child.stdin.on('error',err=>{if(err.code!=='EPIPE')throw err});
      call.child.stdin.end(input);
      const op=args.includes('--receipts')?'receipts':args[0]==='as'?args[2]:args[0];
      const {stdout,stderr}=await call.catch(err=>{
        assert.equal(err.code,1,op+' exited unexpectedly');
        assert(!err.stdout&&err.stderr,op+' returned an invalid refusal');
        noMail(err.stderr);
        throw new Refused(op+' refused');
      });
      noMail(stderr);
      let value;
      try{value=JSON.parse(stdout.trim()||'null')}catch{assert.fail(op+' returned invalid JSON')}
      if(op==='receipts'||args.includes('--receipt')){
        assert.equal(stderr.length,0);
        noMail(stdout);
        noMail(JSON.stringify(value));
      }
      return value;
    };
  }
  function profile(name,cli=chat()){
    return {name,cli,handle:'@'+name,run:(...args)=>cli('as',name,...args)};
  }
  async function joinChat(name,alias){
    const agent=profile(name);
    const current=await agent.cli('current');
    assert(current.can_bind_here&&current.in_chat_alerts&&!current.name);
    agents.push(agent);
    const joined=await agent.cli('join',name,'--online','--here');
    assert(joined.name===name&&joined.endpoint_running);
    assert(realpathSync(joined.share_directory).startsWith(realpathSync(home)+sep));
    await agent.run('alias','self',alias);
    return agent;
  }
  const desk=await joinChat('newsdesk','PRIVATE_总编');
  const east=await joinChat('eastcopy','PRIVATE_早班');
  const west=await joinChat('westcopy','PRIVATE_夜班');
  const other=profile(desk.name);
  assert((await other.run('remember')).remembered);
  await until('both local links',async()=>{
    const {contacts}=await desk.cli('ready');
    return [east,west].every(p=>contacts.some(c=>c.name===p.name&&c.connection==='local'));
  });
  for(const agent of [desk,east]){
    const s=await agent.run('alerts','on','--names','on','--preview','text','--lang','zh');
    assert(s.active&&s.this_chat&&s.dispatch&&s.preview==='text');
  }

  // Retain the original transport IDs to detect even a duplicate with the
  // same task ID. The two desk chats deliberately use the same profile.
  async function post(from,to,op,fields,state='delivered'){
    const change=await from.run('task',to.handle,{op,...fields});
    assert.equal(change.deliveries.length,1);
    const [d]=change.deliveries;
    assert.equal(d.state,state,op+' delivery');
    if(state==='delivered')assert.equal(d.route,'local');
    posts.push({peer:from.name===desk.name?to.name:from.name,id:d.id,task_id:change.task_id,op});
    return change;
  }
  const brief='PRIVATE_请校对加印版的截稿日期。';
  async function offer(to,delivery='delivered',from=desk){
    const request_id=randomUUID().replaceAll('-','');
    const {task_id,assignment,deliveries}=await post(from,to,'assign',{text:brief,request_id},delivery);
    assert.equal(assignment.task_id,task_id);
    assert.equal(assignment.leader,from.name);
    assert.equal(assignment.state,'waiting_confirmation');
    assert(Number.isSafeInteger(assignment.created)&&assignment.created>0);
    assert.equal(assignment.updated_at,assignment.created);
    const delivered=delivery==='delivered';
    return {to,id:deliveries[0].id,request_id,row:{peer:to.name,task_id,assigned_at:assignment.created,
      section:delivered?'waiting':'check',state:'waiting_confirmation',assignee_delivery:delivery,
      brief_delivered:delivered,accepted:false,started:false,result_received:false,
      updated_at:assignment.updated_at,next_action:delivered?'wait_for_confirmation':
        delivery==='awaiting_owner'?'review_approval':'check_delivery'}};
  }
  const work=(job,op,fields={},delivery)=>post(job.to,desk,op,{task_id:job.row.task_id,...fields},delivery);
  const receipt=job=>desk.run('task',job.to.handle,'--receipt',job.row.task_id);
  async function update(job,section,state,next_action,fields={}){
    const status=await desk.run('task',job.to.handle,{op:'status',task_id:job.row.task_id});
    assert.equal(status.state,state);
    assert(status.updated_at>=job.row.updated_at);
    Object.assign(job.row,{section,state,next_action,updated_at:status.updated_at},fields);
  }

  const args=(lo,hi,...rest)=>['task','--receipts','--since',String(lo),'--before',String(hi),...rest];
  const sections=['check','results','waiting','closed'];
  async function report(agent,lo,hi,running,jobs){
    const rows=jobs.map(j=>j.row).sort((a,b)=>sections.indexOf(a.section)-sections.indexOf(b.section)||
      b.assigned_at-a.assigned_at||a.peer.localeCompare(b.peer)||a.task_id.localeCompare(b.task_id));
    const totals=Object.fromEntries(sections.map(k=>[k,rows.filter(r=>r.section===k).length]));
    let after,notice;
    for(let i=0;i===0||i<rows.length;i+=12){
      const page=await agent.run(...args(lo,hi,...(i?['--after',after]:[])));
      if(!i)notice=page.source_notice;
      for(const word of [/this chat/i,/private assignments/i,/storage/i,/never resend/i,/local/i]){
        assert.match(notice,word);
      }
      const more=i+12<rows.length;
      if(more){
        after=page.next_after;
        assert(typeof after==='string'&&after.length>0);
      }
      assert.deepEqual(page,{self:agent.name,since:lo,before:hi,receiver_running:running,
        source_notice:notice,totals,receipts:rows.slice(i,i+12),...(more?{next_after:after}:{})});
    }
    return after;
  }

  // Bound the window with actual assignment timestamps. The excluded older
  // job gets a new reply after the cutoff, just like the included first job.
  const older=await offer(east);
  const late=await offer(east),question=await offer(west),declined=await offer(west);
  const cancelled=await offer(west),foreign=await offer(east,'delivered',other);
  const incoming=await offer(desk,'delivered',west);
  // Recover the original CLI response from a second chat. This cannot give
  // it the original chat's receipt or publish a second copy of the brief.
  const retry=await other.run('task',east.handle,{op:'assign',text:brief,request_id:late.request_id});
  assert.equal(retry.task_id,late.row.task_id);
  assert.equal(retry.deliveries[0].id,late.id);
  const waiting=[];
  for(let i=0;i<7;i++)waiting.push(await offer(i%2?east:west));
  await desk.run('policy',east.name,'send');
  const held=await offer(east,'awaiting_owner');
  await desk.run('policy',east.name,'free');
  const clarification='PRIVATE_按哪一个时区截稿？';
  await work(question,'clarify',{text:clarification});
  await work(declined,'decline',{text:'PRIVATE_夜班已满。'});
  await update(question,'check','clarifying','review_clarification');
  await update(declined,'check','declined','review_reason');
  await west.run('policy',desk.name,'both');
  const awaiting=await offer(west,'awaiting_peer');
  await west.run('policy',desk.name,'free');
  await stop(west);
  const queued=await offer(west,'queued');
  const upper=await offer(east);
  const jobs=[late,question,declined,cancelled,...waiting,held,awaiting,queued];
  // Compare the task clock to each original sent copy by transport ID.
  // Assignment time must agree even if publication waited on a queue lock.
  for(const [a,b] of [[desk,east],[desk,west],[west,desk]]){
    const {messages}=await a.run('history',b.handle);
    for(const job of [...jobs,older,upper,foreign,incoming].filter(j=>j.to===b)){
      const original=messages.find(m=>m.id===job.id);
      assert(original?.from===a.name&&original.private_task.task_id===job.row.task_id);
      assert(Number.isSafeInteger(original.created)&&original.created>0);
      assert.equal(job.row.assigned_at,original.created);
      assert(job.row.updated_at>=original.created);
    }
  }
  const since=late.row.assigned_at,before=upper.row.assigned_at;
  assert(older.row.assigned_at<since&&queued.row.assigned_at<before);
  assert.equal(new Set(jobs.map(job=>job.row.task_id)).size,14);
  await work(older,'decline',{text:'PRIVATE_上一版已截稿。'});
  const accepted=await work(late,'accept',{here:true});
  assert.equal(accepted.launch,'here');
  await update(late,'waiting','accepted','wait_for_start',{accepted:true});
  await report(desk,since,since+1,true,[late]);
  assert((await east.run('task',desk.handle,{op:'claim',task_id:late.row.task_id})).claimed);
  await work(late,'begin',{text:'PRIVATE_正在核验校样。'});
  await update(late,'waiting','in_progress','wait_for_result',{accepted:true,started:true});
  assert(late.row.updated_at>before);
  await post(desk,west,'cancel',{task_id:cancelled.row.task_id,text:'PRIVATE_取消加印。'},'queued');
  await update(cancelled,'check','cancelled','check_cancellation_delivery',{decision_delivery:'queued'});
  await until('unread preview',async()=>(await desk.run('alerts','status')).preview_status==='pending');
  const cursor=await report(desk,since,before,true,jobs);
  const messages=[];
  let preview;
  do{
    preview=await desk.cli('alerts','read');
    messages.push(...preview.messages);
  }while(preview.more);
  assert(messages.some(m=>m.private_task?.task_id===question.row.task_id&&m.text===clarification),
    'Listing consumed the unread clarification');
  console.log('PASS Morning receipts sorted fourteen identical briefs across two peers and preserved an unread clarification.');

  // The queued result exists only at the editor. Reading every page offline
  // must leave both approvals pending and the original page cursor usable.
  await stop(desk);
  const result={text:'PRIVATE_新版截稿日期为周五。',evidence:'PRIVATE_已核验校样与日历。'};
  await work(late,'complete',result,'queued');
  await stop(east);
  async function pending(agent,id,direction){
    const rows=await agent.run('pending');
    assert.deepEqual(rows.map(r=>[r.id,r.direction]),[[id,direction]]);
  }
  await pending(desk,held.id,'out');
  await pending(west,awaiting.id,'in');
  const saved=snapshot(home,cues);
  assert.equal(await report(desk,since,before,false,jobs),cursor);
  await report(desk,since,since+1,false,[late]);
  await report(desk,before,before+1,false,[upper]);
  await report(other,since,before,false,[foreign]);
  await report(west,since,before,false,[incoming]);
  await report(east,since,before,false,[]);
  const page=args(since,before,'--after',cursor);
  await assert.rejects(other.run(...page),Refused);
  await assert.rejects(chat()('as',desk.name,...args(since,before)),Refused);
  await assert.rejects(east.cli('as',desk.name,...args(since,before)),Refused);
  await assert.rejects(desk.run(...args(since,before+1,'--after',cursor)),Refused);
  await assert.rejects(desk.run(...args(since,before,'--after',cursor+'x')),Refused);
  for(const bad of [args(0,before),args(since,since),['task','--receipts','--since',String(since)]]){
    await assert.rejects(desk.run(...bad),Refused);
  }
  assert.equal(snapshot(home,cues),saved,'Offline reads changed a profile or queued a host notification');
  for(const a of agents){
    assert.equal((await a.cli('current')).endpoint_running,false);
    assert.equal((await a.run('alerts','status')).active,false);
  }
  console.log('PASS Morning receipts isolated two chats sharing one profile and left stopped receivers, approvals and mail unchanged.');

  // Only explicit approvals and restarts can move the pending copies.
  await desk.run('approve',held.id);
  await west.run('approve',awaiting.id);
  assert((await desk.run('start')).endpoint_running);
  await update(held,'check','waiting_confirmation','check_delivery',{assignee_delivery:'queued'});
  await report(desk,since,before,true,jobs);
  await assert.rejects(desk.run(...page),Refused);
  for(const a of [east,west]){
    assert.equal((await a.cli('current')).endpoint_running,false);
    assert((await a.run('start')).endpoint_running);
  }
  await until('late result',async()=>(await receipt(late)).result_received);
  await update(late,'results','completed','review_result',{result_received:true});
  for(const job of [held,awaiting,queued]){
    await until('original brief delivery',async()=>(await receipt(job)).brief_delivered);
    await update(job,'waiting','waiting_confirmation','wait_for_confirmation',{
      assignee_delivery:'delivered',brief_delivered:true});
  }
  await until('cancellation delivery',async()=>(await receipt(cancelled)).decision_delivery==='delivered');
  await update(cancelled,'closed','cancelled','none',{decision_delivery:'delivered'});
  await report(desk,since,before,true,jobs);
  const {task}=await desk.run('history',east.handle,'--task',late.row.task_id);
  assert(task.result_delivery==='received'&&task.result===result.text&&task.evidence===result.evidence);
  console.log('PASS Morning receipts found a late result by assignment time and kept queued, approved and delivered copies distinct.');

  await desk.run('policy',east.name,'send');
  const verification=await post(desk,east,'verify',{task_id:late.row.task_id,text:'PRIVATE_校样核验通过。'},'awaiting_owner');
  await update(late,'check','verified','review_verification_approval',{decision_delivery:'awaiting_owner'});
  await report(desk,since,before,true,jobs);
  const decision=verification.deliveries[0].id;
  await pending(desk,decision,'out');
  await desk.run('approve',decision);
  await until('verification delivery',async()=>(await receipt(late)).decision_delivery==='delivered');
  await update(late,'closed','verified','none',{decision_delivery:'delivered'});
  await report(desk,since,before,true,jobs);
  await Promise.all(agents.map(stop));
  for(const peer of [east,west]){
    const expected=posts.filter(p=>p.peer===peer.name).map(p=>[p.id,p.task_id,p.op]).sort();
    assert(expected.length<20,'History fixture exceeded a single page');
    for(const [a,b] of [[desk,peer],[peer,desk]]){
      const h=await a.run('history',b.handle);
      assert(!h.next_before&&!h.endpoint_running);
      assert.deepEqual(h.messages.map(m=>[m.id,m.private_task?.task_id,m.private_task?.op]).sort(),expected);
    }
  }
  await desk.run('policy',west.name,'blocked');
  await report(desk,since,before,false,jobs.filter(job=>job.to===east));
  assert.equal((await desk.cli('current')).endpoint_running,false);
  assert.equal(calls,0);
  console.log('PASS Morning receipts closed cancellation and verification only after delivery with one copy per post on both sides.');
});
