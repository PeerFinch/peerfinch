// node tests/task-files.mjs [--bin PATH] [--previous PATH]
// Temporary chats on two isolated profiles with real local and loopback relay transfers.
// --previous uses an older leader through receipt, then opens its saved mail
// with the current client. No real host, account, model or credentials.
import assert from 'node:assert/strict';
import {execFileSync,spawn} from 'node:child_process';
import {createHash,randomBytes,randomUUID} from 'node:crypto';
import {once} from 'node:events';
import {mkdirSync,mkdtempSync,readFileSync,realpathSync,rmSync,unlinkSync,writeFileSync} from 'node:fs';
import {createServer} from 'node:net';
import {tmpdir} from 'node:os';
import {join,resolve,sep} from 'node:path';
import {createInterface} from 'node:readline';
import {setTimeout as pause} from 'node:timers/promises';
import {parseArgs} from 'node:util';

const {values}=parseArgs({options:{bin:{type:'string'},previous:{type:'string'}}});
const base=mkdtempSync(join(tmpdir(),'pf-task-files-'));
const windows=process.platform==='win32';
const supplied=values.bin||process.env.PEERFINCH_BINARY;
const bin=supplied?resolve(supplied):join(base,windows?'peerfinch.exe':'peerfinch');
const previous=values.previous&&resolve(values.previous);
const socket=windows?'\\\\.\\pipe\\pf-tasks-'+randomUUID():join(base,'cue');
const host=createServer(stream=>stream.resume());
const homes=dir=>({HOME:dir,USERPROFILE:dir,APPDATA:dir,LOCALAPPDATA:dir,XDG_CONFIG_HOME:dir,
  TMPDIR:dir,TMP:dir,TEMP:dir});
const id=()=>randomBytes(16).toString('hex');
const digest=body=>createHash('sha256').update(body).digest('hex');
const meta=(name,body)=>({name,size:Buffer.byteLength(body),sha256:digest(body)});
const filename='brief.md', agents=[];
let service;
process.once('exit',()=>rmSync(base,{recursive:true,force:true,maxRetries:4}));

function agent(name,binary,home=join(base,name)){
  mkdirSync(home,{recursive:true,mode:0o700});
  const env={...homes(home),PATH:base,SYSTEMROOT:process.env.SYSTEMROOT,
    PEERFINCH_CONNECT:service.url,PEERFINCH_SERVER:service.url,PEERFINCH_ACCOUNT_ORIGIN:service.url,
    PEERFINCH_ROUTE:'relay',CLAUDE_CODE_SESSION_ID:randomUUID()};
  // Only the assignee needs an alert adapter. A local socket absorbs fixed
  // wake-up notices. The test makes every approval explicitly via the CLI.
  if(name==='editor')Object.assign(env,{CLAUDE_CODE_MESSAGING_SOCKET:socket,CLAUDE_CODE_MESSAGING_TOKEN:randomUUID()});
  const self={name,binary,env,home};
  function cli(...args){
    const input=typeof args.at(-1)==='object'?JSON.stringify(args.pop()):undefined;
    const output=execFileSync(self.binary,args,{cwd:home,env,input,encoding:'utf8',timeout:35000,stdio:'pipe'});
    return JSON.parse(output.trim()||'null');
  }
  const run=(...args)=>cli('as',name,...args);
  const task=(peer,input)=>run('task','@'+peer.name,input);
  const status=(peer,task_id)=>task(peer,{op:'status',task_id});
  const me=cli('join',name,'--online','--here');
  Object.assign(self,{cli,run,task,status,me});
  agents.push(self);
  assert.equal(cli('current').name,name);
  self.share=realpathSync(me.share_directory);
  assert(self.share.startsWith(realpathSync(home)+sep));
  return self;
}

async function until(label,check){
  const end=Date.now()+25000;
  do {
    const result=check();
    if(result)return result;
    await pause(120);
  }while(Date.now()<end);
  throw Error('Timed out waiting for '+label);
}

function refused(fn){
  assert.throws(fn,e=>e.status===1&&!e.stdout.trim());
}

// A still-open connect session could take over a stopped receiver.
// Close it before any offline assertion.
async function withTaskTool(self,scope,check){
  const name=scope.group?'peerfinch_group':'peerfinch_task';
  const child=spawn(self.binary,self.me.mcp_args,{cwd:self.home,env:self.env,timeout:20000,stdio:['pipe','pipe','inherit']});
  const closed=once(child,'close');
  const lines=createInterface({input:child.stdout})[Symbol.asyncIterator]();
  let seq=0;
  async function rpc(method,params,notify=false){
    const id=notify?undefined:++seq;
    child.stdin.write(JSON.stringify({jsonrpc:'2.0',method,params,id})+'\n');
    if(notify)return;
    for(;;){
      const {value,done}=await lines.next();
      assert(!done,'MCP closed during '+method);
      const reply=JSON.parse(value);
      if(reply.id===undefined)continue;
      assert.equal(reply.id,id);
      assert(!reply.error,reply.error?.message);
      return reply.result;
    }
  }
  try{
    await rpc('initialize',{protocolVersion:'2025-06-18',capabilities:{},clientInfo:{name:'task-files',version:'1'}});
    await rpc('notifications/initialized',{},true);
    await check(async(task,reject=false)=>{
      const out=await rpc('tools/call',{name,arguments:{...scope,task}});
      if(reject)return assert(out.isError,'Execution must stay in the bound chat CLI');
      assert(!out.isError,out.content?.[0]?.text);
      const data=JSON.parse(out.content[0].text);
      if(out.structuredContent)assert.deepEqual(data,out.structuredContent);
      return data;
    });
  }finally{
    child.stdin.end();
    assert.equal((await closed)[0],0);
  }
}

async function openTask(leader,editor,text){
  const job=leader.task(editor,{op:'assign',text,request_id:id()});
  const {task_id}=job;
  const step=(op,fields={})=>editor.task(leader,{op,task_id,...fields});
  await until('private offer',()=>editor.cli('alerts','read').private_offers?.some(
    o=>o.peer===leader.name&&o.task_id===task_id&&o.actions.includes('accept')));
  refused(()=>step('claim'));
  const answer=step('accept',{here:true});
  assert.deepEqual(answer.private_executions,[{peer:leader.name,task_id,next:'claim'}]);
  assert.equal(step('claim').claimed,true);
  assert.equal(step('claim').claimed,false);
  step('begin',{text:'Checking the approved copy for '+text});
  await until('work started',()=>leader.status(editor,task_id).state==='in_progress');
  return task_id;
}

function checkDelivery(row,job,state){
  assert(row,'Missing file receipt for '+job.task_id);
  assert.equal(row.id,job.delivery_id);
  assert.equal(row.state,state);
  assert.deepEqual(row.files,job.metadata);
  assert(!JSON.stringify(row).includes(base));
}

// Reuse the private-task fixture, its listener and the two-member group.
// The editor sends one local copy and one through the loopback relay.
async function checkGroupFiles(leader,editor,group,unrelated){
  const call=(who,action,...args)=>who.run('group',action,group.id,...args);
  const task=(who,input)=>call(who,'task',input);
  const scope={action:'task',group:group.id};
  async function add(name){
    const member=agent(name,bin,editor.home);
    leader.run('friend',member.me.link,'free');
    member.run('friend',leader.me.link,'free');
    await until('relay to '+name,()=>leader.run('contacts').contacts.some(c=>c.name===name&&c.connection==='relay'));
    const roster=call(leader,'add',name);
    await until('shared roster with '+name,()=>agents.every(a=>a.run('group','list').groups.some(
      g=>g.id===group.id&&g.status==='active'&&g.revision===roster.revision)));
    return member;
  }
  const reader=await add('reader');
  const {task_id}=task(leader,{op:'assign',assignee:editor.name,text:'Compare both editions and select one.'});
  const submit=(op,fields={})=>task(editor,{op,task_id,...fields});
  const query={op:'status',task_id};
  await until('group offer',()=>editor.cli('alerts','read').task_offers?.some(
    o=>o.group_id===group.id&&o.task_id===task_id&&o.actions.includes('accept')));
  refused(()=>submit('claim'));
  assert.deepEqual(submit('accept',{here:true}).executions,[{group_id:group.id,task_id,next:'claim'}]);
  assert.equal(submit('claim').claimed,true);
  submit('begin',{text:'Comparing editions.'});
  await until('reader sees work',()=>call(reader,'history').messages.some(m=>m.post_id===task_id)&&
    task(reader,query).state==='in_progress');

  function send(who,body){
    const path=join(who.share,filename);
    writeFileSync(path,body,{flag:'wx'});
    try{return call(who,'send',{text:'Candidate',reply_to:task_id,files:[filename]})}
    finally{unlinkSync(path)}
  }
  const copy=(post,who)=>post.deliveries.find(d=>d.to===who.name);
  const delivered=post=>until('both file receipts',()=>{
    const row=call(editor,'history',post.post_id).messages[0];
    return row.deliveries.length===2&&row.deliveries.every(d=>d.state==='delivered')&&row;
  });
  const older='Edition A\n',newer='Edition B\n';
  const chosen=meta(filename,older);
  const selected=who=>call(who,'find',{in:'deliveries',terms:[filename]}).messages;
  assert.equal(chosen.size,Buffer.byteLength(newer));
  assert.notEqual(chosen.sha256,digest(newer));

  // The reader has a separate approval decision for the incoming file.
  reader.run('policy',editor.name,'both');
  const draft=send(editor,older);
  const local=copy(draft,reader).id;
  await until('reader approval',()=>reader.run('pending').some(q=>q.id===local&&q.direction==='in'));
  const result={op:'complete',task_id,delivery_post_id:draft.post_id,text:'First edition selected.',evidence:'Compared both editions.'};
  refused(()=>task(editor,result));
  reader.run('approve',local);
  const first=await delivered(draft);
  reader.run('policy',editor.name,'free');
  const second=await delivered(send(editor,newer));
  const editions=call(reader,'history','--thread',task_id).messages.filter(m=>m.from===editor.name&&m.files);
  assert.deepEqual(editions.map(m=>m.post_id),[first.post_id,second.post_id]);
  assert.deepEqual(editions.map(m=>m.files),[[chosen],[meta(filename,newer)]]);
  const remote=copy(first,leader).id;
  assert.equal(copy(first,reader).route,'local');
  assert.equal(copy(first,leader).route,'relay');
  assert.equal(new Set([group.id,task_id,first.post_id,second.post_id,local,remote]).size,6);
  const foreign=send(reader,older);
  await until('another author',()=>call(editor,'history').messages.some(m=>m.post_id===foreign.post_id));
  for(const delivery_post_id of [unrelated.post_id,foreign.post_id,local,remote,task_id,group.id]){
    refused(()=>task(editor,{...result,delivery_post_id}));
  }
  const session=editor.env.CLAUDE_CODE_SESSION_ID;
  try{
    editor.env.CLAUDE_CODE_SESSION_ID=randomUUID();
    refused(()=>task(editor,result));
  }finally{editor.env.CLAUDE_CODE_SESSION_ID=session}
  await withTaskTool(editor,scope,async run=>{
    await run(result,true);
    assert.equal((await run(query)).state,'in_progress');
  });
  assert.deepEqual(selected(reader),[]);
  const done=task(editor,result);
  await until('group completion',()=>[leader,reader].every(a=>task(a,query).state==='completed'));
  const sent=task(editor,query).delivery;
  assert.equal(sent.post_id,first.post_id);
  assert.equal(sent.state,'delivered');
  assert.equal(sent.id,undefined);
  assert.deepEqual(sent.files,[chosen]);
  assert.equal(sent.deliveries.length,2);
  for(const who of [leader,reader]){
    assert.equal(copy(sent,who).id,copy(first,who).id);
    assert.equal(copy(sent,who).state,'delivered');
  }
  for(const [who,id] of [[reader,local],[leader,remote]]){
    const view=task(who,query);
    assert.equal(view.summary.post_id,done.post_id);
    assert.equal(view.evidence,result.evidence);
    assert.deepEqual(view.delivery,{post_id:first.post_id,id,state:'received',files:[chosen]});
    const hits=selected(who);
    assert.equal(hits.length,1);
    assert.equal(hits[0].post_id,first.post_id);
    assert.equal(hits[0].received_id,id);
    assert.equal(hits[0].reply_to,task_id);
    assert.deepEqual(hits[0].files,[chosen]);
    for(const key of ['text','title','task','evidence','deliveries'])assert(!(key in hits[0]));
    assert(!JSON.stringify(view).includes('[PeerFinch group file v1]'));
  }
  const receipt={post_id:first.post_id,id:local,state:'received',files:[chosen]};
  await withTaskTool(reader,scope,async run=>assert.deepEqual((await run(query)).delivery,receipt));

  const later=await add('later');
  const history=await until('task-only history',()=>{
    const rows=call(later,'history').messages;
    return rows.some(m=>m.post_id===task_id)&&rows.some(m=>m.post_id===done.post_id)&&rows.length>=4&&rows;
  });
  assert.deepEqual(history.map(m=>m.task?.op).sort(),['accept','assign','begin','complete']);
  const late=task(later,query);
  assert.equal(late.state,'completed');
  assert.equal(late.summary.text,result.text);
  assert(late.delivery_notice&&!late.delivery);
  const archived=JSON.stringify([late,history]);
  for(const privateValue of [filename,chosen.sha256,local,remote,first.post_id]){
    assert(!archived.includes(privateValue),'Earlier file metadata reached the new member');
  }
  assert.deepEqual(call(later,'find',{in:'files',terms:[filename]}).messages,[]);
  assert.deepEqual(selected(later),[]);
  refused(()=>call(later,'history',first.post_id));

  assert.equal(reader.run('stop').endpoint_running,false);
  const offline=task(reader,query).delivery;
  assert.equal(selected(reader)[0].received_id,offline.id);
  assert.deepEqual(offline,receipt);
  const output=join(reader.home,'selected.md');
  reader.run('export',offline.id,filename,output);
  assert.equal(readFileSync(output,'utf8'),older);
  assert.equal(reader.run('status').endpoint_running,false);
  console.log('✓ Group file selection, per-recipient approval, CLI and MCP receipts, task-only history and offline export');
}

try{
  if(!supplied)execFileSync('go',['build','-mod=readonly','-o',bin,'.'],{cwd:'client',stdio:'inherit',
    env:{...process.env,GOPROXY:'off',GOTOOLCHAIN:'local'}});
  Object.assign(process.env,homes(base),{WRANGLER_SEND_METRICS:'false'});
  const {friendService}=await import('./fixture.mjs');
  service=await friendService();
  assert.match(service.url,/^http:\/\/127\.0\.0\.1:\d+$/);
  host.listen(socket);
  await once(host,'listening');
  const earlier=previous?execFileSync(previous,['version'],{encoding:'utf8'}).trim():'';
  if(previous)assert.match(earlier,/^0[.]\d+[.]\d+$/);
  const oldFormat=previous&&Number(earlier.split('.')[1])<21;
  const leader=agent('product',previous||bin), editor=agent('editor',bin);
  leader.run('friend',editor.me.link,'free');
  editor.run('friend',leader.me.link,'free');
  await until('loopback relay',()=>leader.run('contacts').contacts.some(c=>c.name===editor.name&&c.connection==='relay'));
  const listener=editor.run('alerts','on','--preview','text');
  assert(listener.active&&listener.this_chat&&listener.dispatch);
  const submit=body=>editor.task(leader,body);
  const status=task_id=>leader.status(editor,task_id);
  const sent=message=>editor.run('history',leader.name,message).messages[0];
  const received=message=>leader.run('history',editor.name,'--received-id',message).messages[0];
  const stage=(name,body)=>writeFileSync(join(editor.share,name),body,{flag:'wx'});
  const clear=name=>unlinkSync(join(editor.share,name));

  // A single group with the very same members and a same-name attachment.
  const group=leader.run('group','create','Announcements',editor.name);
  await until('group roster',()=>editor.run('group','list').groups.some(g=>g.id===group.id&&g.status==='active'));
  stage(filename,'Unrelated group draft\n');
  const post=editor.run('group','send',group.id,{text:'Public copy',files:[filename]});
  clear(filename);
  await until('group copy',()=>leader.run('group','history',group.id).messages.some(m=>m.post_id===post.post_id));
  refused(()=>received(post.deliveries[0].id));

  const plain=await openTask(leader,editor,'Count the words in “PeerFinch delivery confirmed”.');
  const evidence='PeerFinch delivery confirmed contains three words.';
  submit({op:'complete',task_id:plain,text:'Three words.',evidence});
  await until('text-only result',()=>status(plain).state==='completed');
  assert.equal(status(plain).evidence,evidence);
  assert.equal(status(plain).delivery,undefined);

  const supplements=[
    ['proof.txt','Six words, including offline.\n'],
    ['devices.csv','device\nwatch\n'],
    ['校对.md','已核对设备名称和离线功能。\n']
  ];
  const jobs=[];
  for(const device of ['phone','watch']){
    const extra=device==='watch'?supplements:[];
    const files=[filename,...extra.map(([name])=>name)];
    const task_id=await openTask(leader,editor,'Write an offline '+device+' headline and return '+files.join(', ')+'.');
    const body='Save notes offline on your '+device+'.\n';
    assert.equal(body.trim().split(' ').length,6);
    assert(body.includes('offline')&&body.includes(device));
    const request={op:'deliver',task_id,files,request_id:id(),approved:true};
    jobs.push({task_id,body,request,metadata:[meta(filename,body),...extra.map(([name,text])=>meta(name,text))]});
  }
  const [first,second]=jobs;
  assert.equal(first.metadata[0].size,second.metadata[0].size);
  assert.notEqual(digest(first.body),digest(second.body));

  // Claiming a task alone grants no file permission. Peer choice and
  // disclosure stay with the original chat even if this folder is shared.
  stage(filename,first.body);
  stage('other.md','Different file\n');
  for(const [name,text] of supplements)stage(name,text);
  const req=first.request;
  for(const change of [{approved:undefined},{approved:false},{request_id:undefined},{files:[]},
    {text:'unrelated text'},{files:['../'+filename]},{files:[filename,filename]},
    {files:[...second.request.files,'other.md']}]){
    refused(()=>submit({...req,...change}));
  }
  refused(()=>leader.task(editor,req));
  refused(()=>editor.run('group','task',group.id,req));
  const session=editor.env.CLAUDE_CODE_SESSION_ID;
  try{
    editor.env.CLAUDE_CODE_SESSION_ID=randomUUID();
    refused(()=>submit(req));
  }finally{
    editor.env.CLAUDE_CODE_SESSION_ID=session;
  }
  await withTaskTool(editor,{peer:leader.name},async task=>{
    assert.equal((await task({op:'status',task_id:first.task_id})).state,'in_progress');
    await task(req,true);
  });
  assert.deepEqual(editor.run('history',leader.name,'--sent-files').messages,[]);

  function deliver(job,retry=false){
    const response=submit(job.request);
    assert.equal(response.peer,leader.name);
    assert.equal(response.task_id,job.task_id);
    if(retry)assert.equal(response.reused,true);
    else {
      assert(!response.reused);
      assert.match(response.delivery.id,/^[a-f0-9]{32}$/);
      job.delivery_id=response.delivery.id;
    }
    return response.delivery;
  }

  assert.equal(leader.run('stop').endpoint_running,false);
  checkDelivery(deliver(first),first,'queued');
  refused(()=>submit({...req,files:['other.md']}));
  clear(filename);
  stage(filename,second.body);
  // Simulate losing stdout after a successful queue operation. Reusing the
  // original request must recover the snapshot, even with replacement bytes.
  checkDelivery(deliver(first,true),first,'queued');
  checkDelivery(deliver(second),second,'queued');
  assert.notEqual(first.delivery_id,second.delivery_id);
  for(const name of second.request.files)clear(name);
  clear('other.md');
  checkDelivery(deliver(second,true),second,'queued');

  const completion=job=>({op:'complete',task_id:job.task_id,delivery_id:job.delivery_id,
    request_id:id(),text:'Headline ready.',evidence:'Checked the device name and offline wording.'});
  for(const job of jobs){
    refused(()=>submit(completion(job)));
    assert.equal(status(job.task_id).state,'in_progress');
    assert.equal(status(job.task_id).delivery,undefined);
  }
  assert.deepEqual(leader.run('history',editor.name,'--received-files').messages,[]);
  assert.equal(leader.run('status').endpoint_running,false);
  assert.equal(leader.run('start').endpoint_running,true);
  await until('both original file receipts',()=>jobs.every(job=>sent(job.delivery_id).state==='delivered'));
  for(const job of jobs){
    checkDelivery(deliver(job,true),job,'delivered');
    checkDelivery(received(job.delivery_id),job,'received');
    const pending=editor.status(leader,job.task_id);
    assert.equal(pending.file_attempts.length,1);
    checkDelivery(pending.file_attempts[0],job,'delivered');
    assert.equal(pending.result_delivery,undefined);
    // The file cannot be disconnected from the job by accidentally
    // submitting a text-only completion after a restart.
    refused(()=>submit({...completion(job),delivery_id:undefined}));
    assert.equal(status(job.task_id).state,'in_progress');
    assert.equal(status(job.task_id).delivery,undefined);
  }

  // Neither the other assignment's file nor this recipient's group copy
  // can be substituted, even after both files reached this recipient.
  for(const delivery_id of [second.delivery_id,post.deliveries[0].id,id()]){
    refused(()=>submit({...completion(first),delivery_id}));
  }
  assert.equal(status(first.task_id).state,'in_progress');
  for(const job of [second,first]){
    const input=completion(job);
    const done=submit(input);
    assert.equal(submit(input).post_id,done.post_id);
    await until('completed assignment',()=>status(job.task_id).state==='completed');
    const view=status(job.task_id);
    assert.equal(view.summary.task.op,'complete');
    assert.equal(view.summary.task.task_id,job.task_id);
    assert.notEqual(view.summary.id,job.delivery_id);
    if(oldFormat){
      assert(!view.delivery);
      assert(JSON.stringify(view.summary).includes(job.delivery_id),'Older leader needs a visible file reference');
    }else checkDelivery(view.delivery,job,'received');
    checkDelivery(editor.status(leader,job.task_id).delivery,job,'delivered');
  }

  await until('both completion receipts',()=>jobs.every(job=>editor.status(leader,job.task_id).result_delivery==='delivered'));
  // Restart the CLI with the original identity and no receiver or MCP
  // session. The two equal-length versions must be recoverable offline.
  assert.equal(leader.run('stop').endpoint_running,false);
  leader.binary=bin;
  assert.equal(leader.cli('current').name,leader.name);
  assert.equal(leader.run('status').fingerprint,leader.me.fingerprint);
  const saved=leader.run('find',{peer:editor.name,files:'received',terms:[filename]}).messages;
  assert.deepEqual(saved.map(m=>m.id).sort(),jobs.map(job=>job.delivery_id).sort());
  for(const job of jobs){
    const view=status(job.task_id);
    checkDelivery(view.delivery,job,'received');
    assert(!JSON.stringify(view).includes('Save notes offline on your'));
    const local=leader.run('history',editor.name,'--task',job.task_id);
    assert.equal(local.endpoint_running,false);
    assert.match(local.receiver_notice,/receiver stopped/);
    const found=local.task;
    checkDelivery(found.delivery,job,'received');
    assert.equal(found.result_delivery,'received');
    assert.equal(found.evidence,'Checked the device name and offline wording.');
    assert(!JSON.stringify(found).includes('Save notes offline on your'));
    const target=join(leader.home,job.task_id+'.md');
    refused(()=>leader.run('export',view.summary.id,filename,target));
    leader.run('export',view.delivery.id,view.delivery.files[0].name,target);
    const content=readFileSync(target);
    assert.equal(content.toString(),job.body);
    assert.equal(digest(content),view.delivery.files[0].sha256);
    refused(()=>leader.run('export',view.delivery.id,filename,target));
  }
  const follow=leader.run('follow-up',editor.name);
  assert(!JSON.stringify(follow).includes(filename));
  assert.equal(follow.deliveries.length,2);
  assert.equal(leader.run('group','history',group.id).messages.length,1);
  assert.equal(leader.run('status').endpoint_running,false);

  assert.equal(leader.run('start').endpoint_running,true);
  for(const [self,peer,state] of [[editor,leader,'delivered'],[leader,editor,'received']]){
    await withTaskTool(self,{peer:peer.name},async task=>{
      for(const job of jobs){
        const view=await task({op:'status',task_id:job.task_id});
        assert.equal(view.task_id,job.task_id);
        checkDelivery(view.delivery,job,state);
        assert.equal(view.result_delivery,state);
        assert.equal(view.file_attempts,undefined);
        assert(!JSON.stringify(view).includes('[PeerFinch file v1]'));
      }
      assert.equal((await task({op:'status',task_id:plain})).delivery,undefined);
    });
  }
  refused(()=>submit({op:'verify',task_id:first.task_id,text:'Self review'}));
  leader.task(editor,{op:'verify',task_id:first.task_id,text:'Compared the exported phone copy.'});
  await until('verification',()=>editor.status(leader,first.task_id).state==='verified');
  checkDelivery(status(first.task_id).delivery,first,'received');
  assert.equal(status(second.task_id).state,'completed');
  await checkGroupFiles(leader,editor,group,post);
  leader.run('policy',editor.name,'blocked');
  refused(()=>status(second.task_id));
  refused(()=>received(second.delivery_id));
  console.log('✓ Private task files, explicit approval, lost receipts, two same-name copies, CLI and MCP status, offline export'+
    (previous?' and an earlier receiver':''));
}finally{
  for(const peer of agents){
    try{if(peer.run('alerts','status').active)peer.run('alerts','off')}catch{}
    try{peer.run('stop')}catch{}
  }
  if(host.listening)host.close();
  await service?.close();
}
