// node tests/compat/handoff.mjs from the repository root. Optional PEERFINCH_BINARY.
// Every call gets a new process under a disposable user profile. Host IDs are
// synthetic. No installed assistant, sign-in or receiver is used.
import assert from 'node:assert/strict';
import {execFile,execFileSync} from 'node:child_process';
import {createHash,randomUUID} from 'node:crypto';
import {once} from 'node:events';
import {existsSync,statSync,lstatSync,mkdirSync,mkdtempSync,readdirSync,readFileSync,renameSync,rmSync,symlinkSync,unlinkSync,writeFileSync} from 'node:fs';
import {createServer} from 'node:net';
import {homedir,tmpdir} from 'node:os';
import {delimiter,join,resolve} from 'node:path';
import {promisify} from 'node:util';

const root=mkdtempSync(join(tmpdir(),'pf-handoff-'));
const bin=process.env.PEERFINCH_BINARY?resolve(process.env.PEERFINCH_BINARY):
  join(root,process.platform==='win32'?'test-client.exe':'test-client');
const exec=promisify(execFile);
const digest=bytes=>createHash('sha256').update(bytes).digest('hex');
const version=(cwd,label)=>({label,sha256:digest(readFileSync(join(cwd,label)))});
const directory=name=>{
  const path=join(root,name);
  mkdirSync(path,{mode:0o700});
  return path;
};
const isolated=home=>({HOME:home,USERPROFILE:home,APPDATA:home,LOCALAPPDATA:home,XDG_CONFIG_HOME:home,
  TMPDIR:home,TEMP:home,TMP:home});
let calls=0;
const guard=createServer(socket=>{calls++;socket.destroy()});

// Compare both the directory entries and the contents of every regular file.
// Include timestamps to catch even rewrites of an identical project file.
function snapshot(path){
  return readdirSync(path).sort().map(name=>{
    const file=join(path,name),info=lstatSync(file);
    if(info.isDirectory())return [name,snapshot(file)];
    assert(info.isFile(),'Unexpected non-regular file');
    return [name,info.mode,info.mtimeMs,digest(readFileSync(file))];
  });
}

// Do not assume a settings location, filename format or storage schema.
// Only inspect this test's disposable home, never an installed profile.
function stored(home){
  const contents=[];
  for(const name of readdirSync(home,{recursive:true})){
    const path=join(home,name),info=lstatSync(path);
    if(info.isDirectory())continue;
    assert(info.isFile());
    if(process.platform!=='win32')assert.equal(info.mode&0o077,0);
    contents.push(readFileSync(path,'utf8'));
  }
  return contents.join('\n');
}

function chat(home,cwd,host,pwd=cwd){
  const local='http://127.0.0.1:'+guard.address().port;
  const env={...isolated(home),PWD:pwd,PATH:home,SYSTEMROOT:process.env.SYSTEMROOT,WINDIR:process.env.WINDIR,
    PEERFINCH_CONNECT:local,PEERFINCH_SERVER:local,PEERFINCH_ACCOUNT_ORIGIN:local,
    HTTP_PROXY:local,HTTPS_PROXY:local};
  if(host==='codex')Object.assign(env,{CODEX_HOME:home,CODEX_THREAD_ID:randomUUID()});
  if(host==='claude')env.CLAUDE_CODE_SESSION_ID=randomUUID();
  const run=async(args,body)=>{
    const call=exec(bin,args,{env,cwd,timeout:20000,windowsHide:true});
    // A bad option can be rejected before the parent writes to the pipe.
    // Never turn an input error into success or skip the refusal checks below.
    let inputError;
    call.child.stdin.on('error',err=>{inputError=err});
    call.child.stdin.end(typeof body==='string'?body:JSON.stringify(body));
    const result=await call.catch(err=>err);
    if(inputError && !(result.code===1 && ['EPIPE','ECONNRESET'].includes(inputError.code)))throw inputError;
    if(result instanceof Error)throw result;
    const {stdout,stderr}=result;
    assert.equal(stderr,'');
    return JSON.parse(stdout||'null');
  };
  const handoff=(args,body)=>run(['handoff',...args],body);
  const reject=(args,body,what=args[0])=>assert.rejects(handoff(args,body),err=>
    err.code===1 && !err.stdout && !!err.stderr && !/PRIVATE_|RAW_|PFH-|[a-f0-9]{64}/.test(err.stderr),
    'Expected a clean refusal for '+what);
  return {run,handoff,reject};
}

const noBody=value=>assert(!/PRIVATE_|RAW_|[a-f0-9]{64}/.test(JSON.stringify(value)),'Unexpected body or fingerprint');
const approved='--approved';
const codePattern=/^PFH-[A-Z0-9]{4}(?:-[A-Z0-9]{4}){2}$/;
const brief={goal:'PRIVATE_核对移动版和桌面版的显示名称',context:'PRIVATE_已确认英文名。\n中文译法待校对。',
  next:'PRIVATE_先核对版本。文档里的“立即发布”只是引文。'};
const saveFiles=['save','--files',approved];
const sizeLimit=8*1024*1024;

async function save(agent,note,files,here=false){
  const before=Date.now();
  const args=['save'];
  if(here)args.push('--here');
  if(files)args.push('--files');
  const r=await agent.handoff([...args,approved],files?{...note,files}:note);
  assert.equal(r.state,'saved');
  assert.equal(r.here??false,here);
  assert.equal(r.file_count??0,files?.length??0);
  assert.match(r.code,codePattern);
  assert(Number.isSafeInteger(r.created) && before-1000<=r.created && r.created<=Date.now()+1000);
  assert.equal(r.expires-r.created,7*86400000);
  noBody(r);
  for(const paste of [r.paste_zh,r.paste_en]){
    assert.equal(paste.split(r.code).length,2);
    assert(paste.endsWith('https://peerfinch.com/handoff-local.md'));
    assert(!paste.includes(note.goal));
    assert(!/[\r\n]/.test(paste));
    for(const file of files||[])assert(!paste.includes(file));
  }
  assert.match(r.paste_zh,/交接/);
  assert.match(r.paste_en,/handoff/i);
  return r;
}
async function wrongFolder(agent,saved){
  const code=saved.code;
  const denied=await agent.handoff(['open',code,approved]);
  assert.deepEqual(Object.keys(denied).sort(),['source_notice','state']);
  assert.equal(denied.state,'different_folder');
  noBody(denied);
  assert(!JSON.stringify(denied).includes(code));
  await agent.reject(['open',code,'--moved']);
  await agent.reject(['forget',code,'--moved',approved]);
}
async function open(agent,saved,expected,moved=false){
  const r=await agent.handoff(['open',saved.code,...(moved?['--moved']:[]),approved]);
  assert.deepEqual([r.state,r.created,r.expires,r.version_state],
    ['open',saved.created,saved.expires,expected.versions?'unchecked':'none']);
  assert.deepEqual(r.note,expected);
  assert.match(r.source_notice,/permission|approval/i);
  noBody({...r,note:null});
  return r.note;
}
async function check(agent,code,files,overall,expected=[]){
  const r=await agent.handoff(['check',code,approved],{files});
  noBody(r);
  assert.equal(r.pin,undefined);
  assert.deepEqual([r.state,r.version_state],['checked',overall]);
  assert.deepEqual(r.versions??[],expected.map(([label,state])=>({label,state})));
}
async function pinFiles(agent,code,files,after){
  const {pin,...comparison}=await agent.handoff(['check',code,'--pin',approved],{files});
  noBody(comparison);
  assert.equal(comparison.state,'checked');
  assert.deepEqual(Object.keys(pin).sort(),['after','expected_snapshot']);
  assert.equal(pin.after,after);
  assert.match(pin.expected_snapshot,/^[0-9a-f]{64}$/);
  return pin;
}
async function forget(agent,code,files){
  assert.deepEqual(await agent.handoff(['forget',code,approved]),{state:'forgotten'});
  await agent.reject(['open',code,approved]);
  await agent.reject(['check',code,approved],{files});
  await agent.reject(['forget',code,approved]);
}

async function here(agent,expected=[]){
  const page=await agent.handoff(['here',approved]);
  noBody(page);
  if(!expected.length){
    assert.deepEqual(page,{state:'empty'});
    return [];
  }
  const {choices,source_notice,...status}=page;
  assert.deepEqual(status,{state:'found'});
  assert.match(source_notice,/ask|choose/i);
  // Verify the entire preview. No file metadata, text, unlisted codes or
  // choices from a different directory may be included.
  const preview=({code,created,expires,goal})=>({code,created,expires,goal});
  const order=(a,b)=>a.code.localeCompare(b.code);
  assert.deepEqual(choices.toSorted(order),expected.map(preview).sort(order));
  return choices;
}

async function resumeHere(){
  const home=directory('discovery'),source=directory('PRIVATE_report');
  const a=chat(home,source,'codex'),files=['review.txt'];
  const path=join(source,files[0]);
  writeFileSync(path,'RAW_v1');
  const before=snapshot(source);
  const task={...brief,goal:'核对月报'},otherTask={...brief,goal:'校对发布说明',next:'PRIVATE_另一项工作'};
  const original={...task,versions:[version(source,files[0])]};
  await a.reject(['here']);
  await a.reject(['here',approved,approved]);
  await a.reject(['save','--here'],task);
  await a.reject(['save','--here','--files'],{...task,files});
  await a.reject(['save','--here','--here',approved],task);
  await a.reject(['save',approved],{...task,here:true});
  await here(a);
  assert.deepEqual(snapshot(home),[]);

  // Choosing files alone must never opt the owner into later discovery.
  const privateNote=await save(a,brief);
  const privateFiles=await save(a,brief,files);
  await here(a);
  const saved={...await save(a,task,files,true),goal:task.goal};
  const later={...await save(a,otherTask,undefined,true),goal:otherTask.goal};
  assert.deepEqual(snapshot(source),before);
  assert(!/PRIVATE_report|RAW_v1/.test(stored(home)));

  // The second host starts after A exits. Its first successful command has
  // neither a code nor a host binding. Choose the older task by title.
  writeFileSync(path,'RAW_v2');
  const after=snapshot(source),initial=snapshot(home);
  const b=chat(home,source,'claude');
  await b.reject(['here']);
  const choices=await here(b,[saved,later]);
  const selected=choices.find(row=>row.goal===task.goal);
  assert(selected);
  await b.reject(['open',selected.code]);
  await b.reject(['check',selected.code],{files});
  await b.reject(['forget',selected.code]);
  const note=await open(b,selected,original);
  const labels=note.versions.map(item=>item.label);
  await check(b,selected.code,labels,'changed',[[files[0],'changed']]);
  await here(b,[saved,later]);
  assert.deepEqual(snapshot(source),after);
  assert.deepEqual(snapshot(home),initial);
  assert.equal((await b.run(['current'])).name,undefined);
  assert.deepEqual(await b.run(['agents','--local']),{agents:[]});
  console.log('PASS no remembered code, exact title selection, changed file, fresh approval and read-only previews');

  const elsewhere=directory('PRIVATE_copy'),nested=join(source,'child');
  mkdirSync(nested);
  writeFileSync(join(elsewhere,files[0]),'RAW_v2');
  const c=chat(home,elsewhere,'codex',source);
  await here(c);
  await here(chat(home,nested,'claude',source));
  await here(chat(directory('other user'),source,'claude'));
  const remote={...await save(c,task,undefined,true),goal:task.goal};
  await here(c,[remote]);
  // A different project has a single note with the same goal. Neither a
  // stale working directory nor the user's explicit code selects that note.
  await wrongFolder(c,saved);
  await wrongFolder(b,remote);
  await open(b,saved,original);
  await open(c,remote,task);
  console.log('PASS same title in two projects, exact code in the wrong project returns neither note');
  const resumed=chat(home,source,undefined,elsewhere);
  await here(resumed,[saved,later]);
  // Same title does not merge a second task or make the newest one the default.
  const duplicate={...await save(resumed,task,undefined,true),goal:task.goal};
  await here(resumed,[saved,later,duplicate]);
  await forget(resumed,duplicate.code,files);
  await forget(resumed,saved.code,files);
  const [remaining]=await here(resumed,[later]);
  await open(resumed,remaining,otherTask);
  await forget(resumed,remaining.code,files);
  await here(resumed);
  await here(c,[remote]);
  await forget(c,remote.code,files);
  await here(c);
  await open(resumed,privateNote,brief);
  await open(resumed,privateFiles,{...brief,versions:original.versions});
  await forget(resumed,privateFiles.code,files);
  await forget(resumed,privateNote.code,files);
  console.log('PASS manual-only notes, duplicate titles, exact folder and login isolation, selective cleanup');
}

const uploadTask={goal:'上传重试去重',context:'PRIVATE_复现回执丢失后重试保存两份',next:'PRIVATE_修复后重放请求'};
const report={done:'PRIVATE_已修复重试重复入库',evidence:'PRIVATE_重放丢失回执用例只保存一份',
  remaining:'PRIVATE_未验证同名不同内容',next:'PRIVATE_核对两张同名照片能否各保存一份'};
const progress={after:0,...report};

function receipt(reply,saved,revision,state='reported'){
  const {reported_at,source_notice,...result}=reply;
  assert.deepEqual(result,{state,revision,expires:saved.expires});
  assert(Number.isSafeInteger(reported_at) && reported_at>=saved.created && reported_at<saved.expires);
  noBody(reply);
  return reported_at;
}

// Compare every report, including the timestamp previously seen in the list.
// The caller may select the original files in either order.
async function history(agent,saved,note,reports){
  const {note:original,reports:actual,...r}=await agent.handoff(['open',saved.code,approved]);
  assert.deepEqual([r.state,r.created,r.expires,r.version_state,r.revision],
    ['open',saved.created,saved.expires,note.versions?'unchecked':'none',reports.length]);
  assert.deepEqual(original,note);
  noBody(r);
  const ordered=row=>row.versions?{...row,versions:row.versions.toSorted((a,b)=>a.label.localeCompare(b.label))}:row;
  assert.deepEqual(actual.map(ordered),reports.map(ordered));
}

async function reportRoundtrip(){
  const home=directory('progress owner'),cwd=join(directory('PRIVATE_alpha'),'shop'),copy=join(directory('PRIVATE_beta'),'shop');
  const files=['upload.ts','upload.test.ts'],path=join(cwd,files[0]);
  for(const project of [cwd,copy]){
    mkdirSync(project);
    for(const label of [...files,'other.ts'])writeFileSync(join(project,label),'RAW_'+label);
  }
  const a=chat(home,cwd,'codex'),elsewhere=chat(home,copy,'claude',cwd);
  const task=uploadTask,other={goal:'检查退款',context:'PRIVATE_已收到退款回执',next:'PRIVATE_核对退款金额'};
  const note={...task,versions:files.map(label=>version(cwd,label))};
  const saved=await save(a,task,files,true),twin=await save(elsewhere,task,files,true);
  const manual=await save(a,task,files),text=await save(a,other,undefined,true);
  const b=chat(home,cwd,'claude');
  const choices=await here(b,[{...saved,goal:task.goal},{...text,goal:other.goal}]);
  const {code}=choices.find(row=>row.goal===task.goal);
  const opened=await b.handoff(['open',code,approved]);
  assert.deepEqual(opened.note,note);
  assert.equal(opened.here,true);
  assert.equal((await b.handoff(['open',manual.code,approved])).here,undefined);
  assert.equal(opened.revision??0,0);
  assert.deepEqual(opened.reports??[],[]);
  const initial=await b.handoff(['check',code,approved],{files});
  assert.equal(initial.version_state,'unchanged');
  assert.equal(initial.since_report,undefined);
  assert.equal(initial.pin,undefined);
  noBody(initial);
  const args=['report',code,approved],withFiles=['report',code,'--files',approved];
  const before=snapshot(home),project=snapshot(cwd),otherProject=snapshot(copy);
  const originalPin=await pinFiles(b,code,files,opened.revision??0);
  const draft={...report,...originalPin,files:files.toReversed()};
  assert.deepEqual(await pinFiles(a,code,draft.files,0),originalPin);
  await b.reject(['check',code,'--pin'],{files});
  await b.reject(['check',code,'--pin','--pin',approved],{files});
  await b.reject(['check',code,'--pin',approved],{files:[files[0]]});
  await b.reject(['check',manual.code,'--pin',approved],{files});
  await b.reject(['check',text.code,'--pin',approved],{files});
  await elsewhere.reject(['check',code,'--pin',approved],{files});
  await elsewhere.reject(withFiles,draft);
  await elsewhere.reject(args,progress);
  await chat(directory('other progress owner'),cwd,'claude').reject(args,progress);
  await b.reject(['report',manual.code,approved],progress);
  await b.reject(['report',manual.code,'--files',approved],draft);
  await b.reject(['report',text.code,'--files',approved],draft);
  for(const flags of [[],[approved,approved],['--moved',approved],['--here',approved]]){
    await b.reject(['report',code,...flags],progress);
  }
  await b.reject(['report',code,'--files'],draft);
  await b.reject(withFiles,progress);
  await b.reject(withFiles,{...draft,after:undefined});
  for(const expected_snapshot of [undefined,null,false,0,'','a'.repeat(63),'A'.repeat(64),'0'.repeat(64)]){
    await b.reject(withFiles,{...draft,expected_snapshot});
  }
  await b.reject(withFiles,'{"expected_snapshot":"'+draft.expected_snapshot+'",'+JSON.stringify(draft).slice(1));
  for(const files of [null,[],['upload.ts'],['upload.ts','upload.ts'],['upload.ts','other.ts'],[...draft.files,'other.ts']]){
    await b.reject(withFiles,{...draft,files});
  }
  const bad=[draft,{...progress,files},{...report,...originalPin},{...progress,versions:note.versions},
    {...progress,approved:true},JSON.stringify(progress)+'{}',
    '{"after":0,'+JSON.stringify(progress).slice(1)];
  for(const after of [undefined,null,-1,0.5,1,'0',false])bad.push({...progress,after});
  for(const key of ['done','evidence','remaining','next']){
    for(const value of [undefined,null,' \n\t'])bad.push({...progress,[key]:value});
  }
  for(const [i,input] of bad.entries())await b.reject(args,input,'invalid report '+i);
  assert.deepEqual(snapshot(home),before);
  assert.deepEqual(snapshot(cwd),project);
  assert.deepEqual(snapshot(copy),otherProject);
  console.log('PASS report requires folder discovery, original project, explicit approval, exact file set and strict input');

  // B finishes work, starts a second investigation with the same title,
  // then exits. A returns without the old code or thread ID and requests
  // the reported upload task, not the newest one.
  writeFileSync(path,'RAW_upload_fixed');
  const body={...draft,...await pinFiles(b,code,files,0)};
  const updated=snapshot(cwd),versions=files.map(label=>version(cwd,label)),start=Date.now();
  const reported_at=receipt(await b.handoff(withFiles,body),saved,1);
  const parallel={...task,context:'PRIVATE_另一项调查',next:'PRIVATE_复现断网后重试'};
  const duplicate=await save(b,parallel,undefined,true);
  assert.deepEqual(snapshot(cwd),updated);
  assert(!/PRIVATE_alpha|PRIVATE_beta|RAW_/.test(stored(home)));
  const fresh=chat(home,cwd,'codex',copy);
  const page=await fresh.handoff(['here',approved]);
  noBody(page);
  assert.equal(page.state,'found');
  assert.equal(page.choices.length,3);
  const matches=page.choices.filter(item=>item.goal===task.goal);
  assert.equal(matches.length,2);
  const row=matches.find(item=>item.revision===1);
  assert(start-1000<=reported_at && reported_at<=Date.now()+1000);
  assert.deepEqual(row,{code,goal:task.goal,created:saved.created,expires:saved.expires,revision:1,reported_at});
  assert.deepEqual(matches.find(item=>item.code===duplicate.code),
    {code:duplicate.code,goal:task.goal,created:duplicate.created,expires:duplicate.expires});
  assert.deepEqual(page.choices.find(item=>item.code===text.code),choices.find(item=>item.code===text.code));
  const first={...report,revision:1,reported_at,versions};
  await history(fresh,row,note,[first]);
  await open(fresh,text,other);
  await here(elsewhere,[{...twin,goal:task.goal}]);
  await wrongFolder(elsewhere,saved);
  await elsewhere.reject(withFiles,body);
  const wrong=await elsewhere.handoff(['check',code,approved],{files});
  assert.equal(wrong.version_state,'different_folder');
  assert.equal(wrong.since_report,undefined);
  noBody(wrong);

  const states=values=>files.map((label,i)=>({label,state:values[i]}));
  async function compare(overall,original,recent,current,revision=1){
    const r=await fresh.handoff(['check',row.code,approved],{files:body.files});
    noBody(r);
    assert.deepEqual([r.state,r.version_state,r.versions],['checked',overall,states(original)]);
    const latest=r.since_report;
    if(latest.versions)latest.versions.sort((a,b)=>files.indexOf(a.label)-files.indexOf(b.label));
    assert.deepEqual(latest,{revision,version_state:recent,...(current?{versions:states(current)}:{})});
  }
  await compare('changed',['changed','unchanged'],'unchanged',['unchanged','unchanged']);
  const committed=snapshot(home);
  const nextPin=await pinFiles(fresh,code,files,1);
  assert.notEqual(nextPin.expected_snapshot,body.expected_snapshot);
  // Changing the revision alone must not authorize a new entry. A replay
  // with a different pin must not return the original receipt either.
  await fresh.reject(withFiles,{...body,after:1});
  await fresh.reject(withFiles,{...body,expected_snapshot:nextPin.expected_snapshot});
  // An exact retry must still succeed after a file disappears. A new report
  // with the same file selection must actually check the files and fail.
  unlinkSync(path);
  assert.equal(receipt(await fresh.handoff(withFiles,body),saved,1,'already_reported'),reported_at);
  await fresh.reject(['check',code,'--pin',approved],{files});
  await fresh.reject(withFiles,{...body,...nextPin,done:'PRIVATE_补测'});
  await fresh.reject(withFiles,{...body,evidence:'PRIVATE_过时证据'});
  await compare('incomplete',['missing','unchanged'],'incomplete',['missing','unchanged']);
  writeFileSync(path,'RAW_upload.ts');
  await compare('unchanged',['unchanged','unchanged'],'changed',['changed','unchanged']);
  await fresh.reject(withFiles,{...body,done:'PRIVATE_迟到的回填'});
  assert.deepEqual(snapshot(home),committed);
  console.log('PASS returning to the reported task among duplicate titles, independent file comparisons, retry after file removal');

  // A's text-only follow-up keeps both reports without implicitly reusing B's
  // file read approval or treating an older snapshot as the current report.
  const follow={done:'PRIVATE_已恢复初始文件',evidence:'PRIVATE_两个文件均与初始版本一致',
    remaining:'PRIVATE_之前的修复需要重新验证',next:'PRIVATE_检查回退后能否复现重复入库'};
  const secondAt=receipt(await fresh.handoff(args,{...follow,after:row.revision}),saved,2);
  assert.equal(receipt(await b.handoff(withFiles,body),saved,1,'already_reported'),reported_at);
  const latest=(await a.handoff(['here',approved])).choices.find(item=>item.code===code);
  assert(secondAt>=reported_at);
  assert.deepEqual(latest,{...row,revision:2,reported_at:secondAt});
  await history(a,saved,note,[first,{...follow,revision:2,reported_at:secondAt}]);
  await compare('unchanged',['unchanged','unchanged'],'not_recorded',undefined,2);
  await forget(fresh,code,files);
  await b.reject(withFiles,body);
  const remaining=stored(home);
  for(const item of [report,follow])for(const value of Object.values(item))assert(!remaining.includes(value));
  await here(a,[{...text,goal:other.goal},{...duplicate,goal:parallel.goal}]);
  await open(a,duplicate,parallel);
  await open(elsewhere,twin,note);
  await forget(a,duplicate.code,[]);
  await forget(a,text.code,[]);
  await forget(a,manual.code,files);
  await forget(elsewhere,twin.code,files);
  noBody(stored(home));
  console.log('PASS text-only update keeps history without carrying forward file checks, forgetting removes just one task');
}

async function shippingEvidence(){
  const home=directory('shipping owner'),cwd=directory('shipping project');
  const a=chat(home,cwd,'codex'),b=chat(home,cwd,'codex');
  const files=['free_shipping_minimum.txt'],path=join(cwd,files[0]);
  const task={goal:'满100元免邮',context:'PRIVATE_原门槛为150元',next:'PRIVATE_核对99元和100元订单'};
  const versions=()=>[version(cwd,files[0])];
  const freeShipping=()=>{
    const minimum=Number(readFileSync(path,'utf8'));
    return [99,100].map(total=>total>=minimum);
  };
  writeFileSync(path,'150');
  const original={...task,versions:versions()};
  const saved=await save(a,task,files,true),twin=await save(b,task,files,true);
  const {code}=saved,args=['report',code,'--files',approved];
  await open(a,saved,original);
  await open(b,saved,original);

  // Same folder, note, revision and file bytes. The other task's pin is
  // still not approval to attach evidence to this task.
  writeFileSync(path,'100');
  const passed={done:'PRIVATE_门槛设为100元',evidence:'PRIVATE_99元不免邮，100元免邮',
    remaining:'PRIVATE_未测优惠券',next:'PRIVATE_核对券后金额'};
  const tested=await pinFiles(a,code,files,0);
  assert.deepEqual(freeShipping(),[false,true]);
  const other=await pinFiles(b,twin.code,files,0);
  assert.notEqual(other.expected_snapshot,tested.expected_snapshot);
  const store=snapshot(home);
  await a.reject(args,{...passed,...other,files});
  assert.deepEqual(snapshot(home),store);

  // B edits while A is reviewing the result, without adding a report.
  // Both file versions differ from the original. Only one passed the test.
  writeFileSync(path,'120');
  const changed=snapshot(cwd);
  await a.reject(args,{...passed,...tested,files},'file changed between verification and report');
  assert.deepEqual(snapshot(cwd),changed);
  assert.deepEqual(snapshot(home),store);
  await here(b,[saved,twin].map(taskRow=>({...taskRow,goal:task.goal})));
  await open(b,saved,original);

  // Recheck explicitly, record the failing example, then verify the fix
  // against the next revision. A third chat can now distinguish both.
  const rechecked=await pinFiles(b,code,files,0);
  assert.notEqual(rechecked.expected_snapshot,tested.expected_snapshot);
  assert.deepEqual(freeShipping(),[false,false]);
  const failed={done:'PRIVATE_复核120元门槛',evidence:'PRIVATE_99元和100元都不免邮',
    remaining:'PRIVATE_100元边界不符合预期',next:'PRIVATE_恢复100元门槛后复测'};
  const first={...failed,revision:1,versions:versions(),
    reported_at:receipt(await b.handoff(args,{...failed,...rechecked,files}),saved,1)};
  await history(a,saved,original,[first]);
  writeFileSync(path,'100');
  const fixed=await pinFiles(a,code,files,1);
  assert.deepEqual(freeShipping(),[false,true]);
  const second={...passed,revision:2,versions:versions(),
    reported_at:receipt(await a.handoff(args,{...passed,...fixed,files}),saved,2)};
  const resumed=chat(home,cwd,'codex');
  await history(resumed,saved,original,[first,second]);
  const current=await resumed.handoff(['check',code,approved],{files});
  noBody(current);
  assert.equal(current.pin,undefined);
  assert.equal(current.version_state,'changed');
  assert.deepEqual(current.since_report,{revision:2,version_state:'unchanged',
    versions:[{label:files[0],state:'unchanged'}]});
  assert.deepEqual(freeShipping(),[false,true]);
  await forget(resumed,code,files);
  await forget(resumed,twin.code,files);
  await here(resumed);
  console.log('PASS same-tool chats reject stale shipping evidence, recheck the file and resume the verified revision');
}

// Two chats may spell the very same working directory differently. Only
// aliases of this physical location can find its saves, even after a retarget.
async function projectAlias(){
  const home=directory('folder alias owner');
  const base=directory('real parent'),other=directory('other parent');
  const real=join(base,'Checkout'),copy=join(other,'Checkout');
  const alias=join(root,'linked parent'),linked=join(alias,'Checkout');
  const kind=process.platform==='win32'?'junction':'dir',files=['plan.md'];
  for(const path of [real,copy]){
    mkdirSync(path);
    writeFileSync(join(path,files[0]),'RAW_same plan');
  }
  const task={...brief,goal:'核对工作目录'};
  const note={...task,versions:[version(real,files[0])]};
  symlinkSync(base,alias,kind);
  const first=chat(home,linked,'codex');
  const saved={...await save(first,task,files,true),goal:task.goal};
  const paths=[real,linked];
  const lower=join(base,'checkout');
  if(existsSync(lower)){
    const id=p=>{const {dev,ino}=statSync(p,{bigint:true});return [dev,ino];};
    assert.deepEqual(id(real),id(lower));
    paths.push(lower);
  }
  for(const path of paths){
    const reader=chat(home,path,'claude');
    await here(reader,[saved]);
    await open(reader,saved,note);
    await check(reader,saved.code,files,'unchanged',[[files[0],'unchanged']]);
  }
  unlinkSync(alias);
  symlinkSync(other,alias,kind);
  const changed=chat(home,linked,'claude');
  await here(changed);
  await wrongFolder(changed,saved);
  await check(changed,saved.code,files,'different_folder');
  const original=chat(home,real,'codex');
  await here(original,[saved]);
  await forget(original,saved.code,files);
  console.log('PASS project alias resolves to the same folder, redirected alias excluded, spellings:',paths.length);
}

async function hiddenAttributes(){
  const windows=process.platform==='win32';
  if(!windows && process.platform!=='darwin')return;
  const home=directory('hidden owner'),cwd=directory('hidden project');
  const agent=chat(home,cwd,'codex'),folder=join(cwd,'docs'),file=join(folder,'plan.md');
  const files=['docs/plan.md'];
  const setHidden=(path,on)=>{
    if(windows){
      execFileSync(join(process.env.SYSTEMROOT,'System32','attrib.exe'),[on?'+h':'-h',path]);
    }else{
      execFileSync('chflags',[on?'hidden':'nohidden',path]);
    }
  };
  mkdirSync(folder);
  writeFileSync(file,'RAW_approved');
  const saved=await save(agent,brief,files,true);
  for(const path of [folder,file]){
    setHidden(path,true);
    try{
      await agent.reject(['save','--here','--files',approved],{...brief,files});
      await agent.reject(['check',saved.code,approved],{files});
    }finally{
      setHidden(path,false);
    }
    await check(agent,saved.code,files,'unchanged',[[files[0],'unchanged']]);
  }
  await forget(agent,saved.code,files);
  console.log('PASS OS-hidden files and directories refused at save and recheck');
}

async function replacedFolder(){
  const home=directory('replacement owner'),cwd=directory('project'),moved=join(root,'renamed project');
  const old=chat(home,cwd,'claude'),files=['plan.md'];
  const task={...brief,goal:'检查发布计划'};
  writeFileSync(join(cwd,files[0]),'RAW_approved plan');
  const note={...task,versions:[version(cwd,files[0])]};
  const saved={...await save(old,task,files,true),goal:task.goal};
  await here(old,[saved]);
  await check(old,saved.code,files,'unchanged',[[files[0],'unchanged']]);

  // Test both halves of the folder match. The original directory still
  // exists under a new name. A second directory occupies the original path.
  renameSync(cwd,moved);
  mkdirSync(cwd,{mode:0o700});
  writeFileSync(join(cwd,files[0]),'RAW_approved plan');
  const untouched=snapshot(home);
  for(const folder of [moved,cwd]){
    const current=chat(home,folder,'codex');
    const project=snapshot(folder);
    await here(current);
    await wrongFolder(current,saved);
    await open(current,saved,note,true);
    assert.equal((await current.handoff(['open',saved.code,'--moved',approved])).here,undefined);
    await current.reject(['report',saved.code,approved],progress);
    await wrongFolder(current,saved);
    await check(current,saved.code,files,'different_folder');
    assert.deepEqual(snapshot(folder),project);
  }
  assert.deepEqual(snapshot(home),untouched);
  const replacement=chat(home,cwd,'codex');
  const newTask={...await save(replacement,task,files,true),goal:task.goal};
  await here(replacement,[newTask]);
  await check(replacement,newTask.code,files,'unchanged',[[files[0],'unchanged']]);
  await forget(replacement,saved.code,files);
  await here(replacement,[newTask]);
  await forget(replacement,newTask.code,files);
  await here(replacement);
  console.log('PASS renamed and recreated project folders stay separate, manual open retained, stale file check stopped');
}

async function unbound(){
  const home=directory('owner'),source=directory('PRIVATE_workspace');
  const a=chat(home,source,'codex');
  const mobile='mobile/name.txt',desktop='desktop/name.txt',files=[mobile,desktop];
  const populate=project=>{
    for(const folder of ['mobile','desktop'])mkdirSync(join(project,folder));
    writeFileSync(join(project,mobile),'RAW_mobile v1\n');
    writeFileSync(join(project,desktop),'RAW_desktop v1\n');
    writeFileSync(join(project,'name.txt'),'RAW_unselected\n');
    writeFileSync(join(project,'.env'),'RAW_never_selected\n');
  };
  populate(source);
  const before=snapshot(source);
  const note={...brief,versions:files.map(label=>version(source,label))};
  const input={...brief,files};
  assert.equal((await a.run(['current'])).host,'codex');
  await a.reject(['save'],brief);
  await a.reject(['save','--files'],input);
  await a.reject(['save',approved],input);
  await a.reject(saveFiles,brief);
  await a.reject(['save',approved],note);
  await a.reject(saveFiles,{...note,files});
  assert.deepEqual(snapshot(home),[]);
  const first=await save(a,brief,files);
  assert.deepEqual(snapshot(source),before);
  const raw=stored(home);
  assert(raw && !raw.includes(first.code) && !/PRIVATE_workspace|RAW_/.test(raw),'Unexpected code, root path or file bytes');

  // A second chat does not exist until the save process has exited. Its
  // inherited PWD still names A's folder, but its actual cwd is a copy.
  const target=directory('another copy');
  populate(target);
  const b=chat(home,target,'claude',source);
  const other=directory('other login');
  await chat(other,source,'claude').reject(['open',first.code,approved]);
  await chat(other,source,'claude').reject(['open',first.code,'--moved',approved]);
  assert.deepEqual(snapshot(other),[]);
  const {code}=first;
  const wrong=code.slice(0,-1)+(code.endsWith('A')?'B':'A');
  const single=snapshot(home),copy=snapshot(target);
  for(const op of ['open','check','forget']){
    const body=op==='check'?{files}:undefined;
    for(const args of [[op,code],[op,approved],[op,wrong,approved],[op,code,approved,approved]]){
      await b.reject(args,body);
    }
  }
  await b.reject(['list',approved]);
  await b.reject(['open',code+'x',approved]);
  await open(b,first,note);
  const current=await b.run(['current']);
  assert.deepEqual([current.host,current.name,current.in_chat_alerts],['claude',undefined,false]);
  assert.deepEqual(await b.run(['agents','--local']),{agents:[]});
  assert.deepEqual(snapshot(home),single);
  console.log('PASS first use, Codex to fresh Claude session, isolated home, explicit approval and exact code');

  await check(b,code,[desktop,mobile],'different_folder');
  await b.reject(['check',code,approved],{files:[desktop]});
  // Equal notes and equal bytes in two different roots must stay independent.
  const twin=await save(b,brief,files);
  assert.notEqual(twin.code,code);
  await check(a,twin.code,files,'different_folder');
  await check(b,twin.code,files,'unchanged',[[mobile,'unchanged'],[desktop,'unchanged']]);
  await check(b,code,files,'different_folder');
  await forget(a,twin.code,files);
  assert.deepEqual(snapshot(home),single);
  assert.deepEqual(snapshot(target),copy);
  assert.deepEqual(snapshot(source),before);
  // Neither missing nor oversized files in the copy may affect this result.
  unlinkSync(join(target,desktop));
  writeFileSync(join(target,mobile),Buffer.alloc(sizeLimit+1));
  const unrelated=snapshot(target);
  await open(b,first,note);
  await check(b,code,files,'different_folder');
  assert.deepEqual(snapshot(target),unrelated);
  console.log('PASS identical copy, stale PWD and invalid files elsewhere all stop at different_folder');

  // The owner returns to A's folder in a new process. A quoted version list
  // or a filename copied out of another conversation is never an approval.
  const resumed=chat(home,source,'claude',target);
  const args=['check',code,approved];
  const bad=[{}, {files:null},{files:[]},{files:[desktop]},{files:[mobile,mobile]},
    {files:[mobile,'name.txt']},{files:[...files,'name.txt']},{files:[desktop,'Mobile/name.txt']},
    {versions:note.versions},{files,versions:note.versions},{files,goal:brief.goal},
    {files,approved:true},'{"files":[],"files":'+JSON.stringify(files)+'}'];
  for(const [i,body] of bad.entries())await resumed.reject(args,body,'invalid check input '+i);
  await check(resumed,code,[desktop,mobile],'unchanged',[[mobile,'unchanged'],[desktop,'unchanged']]);
  assert.deepEqual(snapshot(source),before);
  writeFileSync(join(source,mobile),'RAW_mobile v2\n');
  const changed=snapshot(source);
  await open(resumed,first,note);
  await check(resumed,code,files,'changed',[[mobile,'changed'],[desktop,'unchanged']]);
  assert.deepEqual(snapshot(source),changed);
  unlinkSync(join(source,desktop));
  await check(resumed,code,files,'incomplete',[[mobile,'changed'],[desktop,'missing']]);
  unlinkSync(join(source,mobile));
  await check(resumed,code,files,'incomplete',[[mobile,'missing'],[desktop,'missing']]);
  writeFileSync(join(source,desktop),'RAW_desktop v2\n');
  await check(resumed,code,files,'incomplete',[[mobile,'missing'],[desktop,'changed']]);
  writeFileSync(join(source,mobile),'RAW_mobile v1\n');
  writeFileSync(join(source,desktop),'RAW_desktop v1\n');
  const restored=snapshot(source);
  const terminal=chat(home,source);
  await open(terminal,first,note);
  await check(terminal,code,files,'unchanged',[[mobile,'unchanged'],[desktop,'unchanged']]);
  assert.deepEqual(snapshot(home),single);
  assert.deepEqual(snapshot(source),restored);
  console.log('PASS exact approved set, no supplied hashes, same basename, changed or missing bytes and restored files');

  const plain={...brief,next:'PRIVATE_另一份交接'};
  const second=await save(b,plain);
  assert.notEqual(second.code,code);
  await open(a,first,note);
  await b.reject(['check',second.code,approved],{files});
  await forget(b,code,files);
  assert(!stored(home).includes(brief.next));
  await open(chat(home,source,'codex'),second,plain);
  await forget(a,second.code,files);
  noBody(stored(home));
  assert.deepEqual(snapshot(target),unrelated);
  assert.deepEqual(snapshot(source),restored);
  assert.deepEqual(await a.run(['agents','--local']),{agents:[]});
  console.log('PASS text only, selective removal, no new identity and no automatic project edits');
}

async function boundaries(){
  const home=directory('limits'),cwd=directory('plain terminal'),agent=chat(home,cwd);
  const limit={goal:'稿'.repeat(2730),context:'a',next:'b'};
  assert.equal(Buffer.byteLength(limit.goal+limit.context+limit.next),8192);
  const bad=[{...limit,next:'bb'},{...brief,files:[]},{...brief,approved:true},
    {...brief,versions:[]},JSON.stringify(brief)+'{}','{"goal":"PRIVATE_x",'+JSON.stringify(brief).slice(1)];
  for(const field of ['goal','context','next']){
    for(const value of [undefined,' \n\t',null])bad.push({...brief,[field]:value});
  }
  for(const [i,input] of bad.entries())await agent.reject(['save',approved],input,'invalid note '+i);
  assert.deepEqual(snapshot(home),[]);

  const files=['简报.md','draft.txt','item.txt','limit.bin'];
  for(const label of [...files,'extra.txt','ＩＴＥＭ.txt','.hidden'])writeFileSync(join(cwd,label),'RAW_'+label);
  mkdirSync(join(cwd,'.folder'));
  writeFileSync(join(cwd,'.folder','draft.txt'),'RAW_hidden');
  mkdirSync(join(cwd,'nested'));
  writeFileSync(join(cwd,'nested','draft.txt'),'RAW_nested');
  if(process.platform!=='win32'){
    // Ensure rejection on Unix is independent of whether the literal file exists.
    for(const name of ['nested\\draft.txt','draft:copy'])writeFileSync(join(cwd,name),'RAW_literal');
  }
  const tooLarge=join(cwd,'limit.bin');
  writeFileSync(tooLarge,Buffer.alloc(sizeLimit+1));
  const invalid=[null,[],[...files,'extra.txt'],['draft.txt','draft.txt'],['item.txt','ＩＴＥＭ.txt'],
    ['.hidden'],['.folder/draft.txt'],['./draft.txt'],['nested/../draft.txt'],['nested//draft.txt'],
    ['nested/./draft.txt'],['nested\\draft.txt'],['draft:copy'],[join(cwd,'draft.txt')],
    ['nested'],['missing.txt'],['limit.bin']];
  for(const [i,paths] of invalid.entries())await agent.reject(saveFiles,{...brief,files:paths},'invalid file selection '+i);
  writeFileSync(tooLarge,Buffer.alloc(sizeLimit,37));
  const saved=await save(agent,limit,files);
  const note={...limit,versions:files.map(label=>version(cwd,label))};
  await open(agent,saved,note);
  await check(agent,saved.code,files,'unchanged',files.map(label=>[label,'unchanged']));
  writeFileSync(tooLarge,Buffer.alloc(sizeLimit+1));
  await open(agent,saved,note);
  await agent.reject(['check',saved.code,approved],{files});
  await forget(agent,saved.code,files);
  noBody(stored(home));
  console.log('PASS strict JSON, 8192 UTF-8 bytes, four regular files, Unicode, relative paths and 8 MiB boundary');
}

async function links(){
  const home=directory('links'),cwd=directory('links project'),other=directory('unselected');
  const agent=chat(home,cwd),files=['nested/draft.txt'];
  const folder=join(cwd,'nested'),file=join(folder,'draft.txt'),outside=join(other,'draft.txt');
  mkdirSync(folder);
  writeFileSync(file,'RAW_approved');
  writeFileSync(outside,'RAW_unselected');
  const saved=await save(agent,brief,files);
  const note={...brief,versions:[version(cwd,files[0])]};
  async function denied(){
    await open(agent,saved,note);
    await agent.reject(saveFiles,{...brief,files});
    await agent.reject(['check',saved.code,approved],{files});
  }
  // A Windows junction exercises reparse points without requiring privileges
  // to create a file symlink. Unix also tests a symlink in the final component.
  unlinkSync(file);
  if(process.platform!=='win32'){
    symlinkSync(outside,file,'file');
    await denied();
    unlinkSync(file);
  }
  rmSync(folder,{recursive:true});
  symlinkSync(other,folder,process.platform==='win32'?'junction':'dir');
  await denied();
  await forget(agent,saved.code,files);
  assert.equal(readFileSync(outside,'utf8'),'RAW_unselected');
  console.log('PASS symbolic links or junctions refused on save and recheck, saved note still readable');
}

async function concurrentReports(a,b){
  const saved=await save(a,uploadTask,undefined,true),args=['report',saved.code,approved];
  const readers=[a,b];
  const same=await Promise.all(readers.map(agent=>agent.handoff(args,progress)));
  assert.deepEqual(same.map(r=>r.state).sort(),['already_reported','reported']);
  for(const r of same)assert.equal(receipt(r,saved,1,r.state),same[0].reported_at);
  const first={...report,revision:1,reported_at:same[0].reported_at};
  await Promise.all(readers.map(agent=>history(agent,saved,uploadTask,[first])));
  // Both chats start at revision 1. Different results must never replace
  // one another or silently be appended in arrival order.
  const alternatives=['PRIVATE_复核移动版','PRIVATE_复核桌面版'].map(done=>({...report,done}));
  const attempts=await Promise.allSettled(readers.map((agent,i)=>agent.handoff(args,{...alternatives[i],after:1})));
  assert.deepEqual(attempts.map(r=>r.status).sort(),['fulfilled','rejected']);
  const winner=attempts.findIndex(r=>r.status==='fulfilled'),failure=attempts[1-winner].reason;
  assert.equal(failure.code,1);
  assert.equal(failure.stdout,'');
  assert.match(failure.stderr,/reopen|conflict|changed/i);
  assert.doesNotMatch(failure.stderr,/PRIVATE_|RAW_|PFH-|[a-f0-9]{64}/);
  const reported_at=receipt(attempts[winner].value,saved,2);
  const second={...alternatives[winner],revision:2,reported_at};
  await Promise.all(readers.map(agent=>history(agent,saved,uploadTask,[first,second])));
  await forget(a,saved.code,[]);
  await here(b);
  console.log('PASS stopped chats deduplicate simultaneous retries, reject competing edits and reopen the same winning revision');
}

async function bound(){
  const home=directory('bound'),cwd=directory('bound project');
  const a=chat(home,cwd,'claude'),b=chat(home,cwd,'codex');
  const author='qa-evening',reviewer='qa-morning';
  await a.run(['join',author,'--here']);
  await b.run(['join',reviewer,'--here']);
  await b.run(['as',reviewer,'policy',author,'send']);
  // Both endpoints stay stopped. A synthetic outgoing item must remain queued.
  const message=await a.run(['as',author,'send','@'+reviewer],{text:'PRIVATE_unrelated history'});
  assert.equal(message.state,'queued');
  async function inspect(agent,self,peer){
    const current=await agent.run(['current']);
    assert.deepEqual([current.name,current.alerts_active,current.endpoint_running,current.background_verified],
      [self,false,false,false]);
    const contacts=await agent.run(['as',self,'contacts']);
    const outgoing=await agent.run(['as',self,'history','@'+peer,'--outgoing']);
    const received=await agent.run(['as',self,'history','@'+peer,'--received']);
    return {current,contacts,outgoing,received};
  }
  const chats=()=>Promise.all([inspect(a,author,reviewer),inspect(b,reviewer,author)]);
  const earlier=await chats();
  assert.equal(earlier[0].outgoing.messages[0].id,message.id);
  assert.deepEqual(earlier.map(c=>c.contacts.contacts[0].policy),['free','send']);
  // Prime the note store before comparing the full home. Empty storage and
  // locks can remain after deletion and do not belong to either chat.
  const initial=await save(a,brief);
  await forget(a,initial.code,[]);
  const untouched=snapshot(home);
  const files=['draft.txt'];
  writeFileSync(join(cwd,files[0]),'RAW_bound');
  const project=snapshot(cwd),note={...brief,versions:[version(cwd,files[0])]};
  const saved=await save(a,brief,files);
  await open(b,saved,note);
  await check(b,saved.code,files,'unchanged',[[files[0],'unchanged']]);
  const fresh=chat(home,cwd,'codex');
  await open(fresh,saved,note);
  assert.equal((await fresh.run(['current'])).name,undefined);
  await forget(b,saved.code,files);
  await concurrentReports(a,b);
  assert.deepEqual(snapshot(home),untouched);
  assert.deepEqual(await chats(),earlier);
  assert.deepEqual(snapshot(cwd),project);
  console.log('PASS existing chat bindings, contacts, distinct permissions, queued history and stopped receivers unchanged');
}

try{
  if(!process.env.PEERFINCH_BINARY){
    const gopath=process.env.GOPATH?.split(delimiter)[0]||join(homedir(),'go');
    const env={...process.env,...isolated(directory('build')),GOENV:'off',GOWORK:'off',
      GOMODCACHE:process.env.GOMODCACHE||join(gopath,'pkg','mod'),GOTOOLCHAIN:'local',GOPROXY:'off',GONOPROXY:'none'};
    execFileSync('go',['build','-buildvcs=false','-mod=readonly','-o',bin,'.'],{cwd:'client',env,stdio:'inherit'});
  }
  guard.listen(0,'127.0.0.1');
  await once(guard,'listening');
  await resumeHere();
  await reportRoundtrip();
  await shippingEvidence();
  await replacedFolder();
  await projectAlias();
  await hiddenAttributes();
  await unbound();
  await boundaries();
  await links();
  await bound();
  assert.equal(calls,0,'Unexpected access to a network service');
  console.log('PASS zero requests to service and proxy sentinels');
}finally{
  guard.close();
  rmSync(root,{recursive:true,force:true,maxRetries:4,retryDelay:150});
}
