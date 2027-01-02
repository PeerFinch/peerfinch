// node tests/compat/patch-helper-return.mjs with PEERFINCH_BINARY or an offline Go cache.
// Approvals, fresh host sessions and findings are scripted. Git, CLI and fixture checks are real.
import {execFileSync,spawnSync} from 'node:child_process';
import {randomUUID} from 'node:crypto';
import {accessSync,constants,mkdirSync,mkdtempSync,readFileSync,realpathSync,rmSync,writeFileSync} from 'node:fs';
import {tmpdir} from 'node:os';
import {delimiter,dirname,isAbsolute,join} from 'node:path';
import {isDeepStrictEqual as equal} from 'node:util';
import {selectedClient} from './selected-client.mjs';

class Failure extends Error {}
function check(ok,message){if(!ok)throw new Failure(message)}

// Each positive daily total is rounded up once. Execute only these fixture functions,
// after checking that both selected files in the requested copy contain their exact sources.
const perBooking=minutes=>minutes.reduce((hours,n)=>hours+Math.ceil(n/60),0);
const partial=minutes=>Math.max(1,Math.floor(minutes.reduce((sum,n)=>sum+n,0)/60));
const daily=minutes=>Math.ceil(minutes.reduce((sum,n)=>sum+n,0)/60);
const program=fn=>'export const hours = '+fn+';\n';
const files=['office/rate.mjs','mobile/rate.mjs'],[source,companion]=files;
const sorted=[companion,source],moved='office/renamed.mjs';
function exercise(read,rule){
  check(read(source)===program(rule)&&read(companion)===program(daily),'Unexpected billing fixture');
  return [[1],[1,1],[61]].map(minutes=>rule(minutes));
}

function run(root){
  function directory(name){
    const path=join(root,name);
    mkdirSync(path,{mode:0o700});
    return path;
  }
  const home=directory('login'),cwd=directory('sample billing'),temp=directory('temp'),empty=directory('empty');
  const gitName=process.platform==='win32'?'git.exe':'git';
  const gitDir=process.env.PATH.split(delimiter).find(dir=>{
    if(!isAbsolute(dir))return false;
    try{accessSync(join(dir,gitName),constants.X_OK);return true}catch{return false}
  });
  check(gitDir,'A trusted local Git is required');
  const gitBin=realpathSync(join(gitDir,gitName)),bin=selectedClient(root);
  const env={HOME:home,USERPROFILE:home,APPDATA:home,LOCALAPPDATA:home,CODEX_HOME:home,
    XDG_CONFIG_HOME:home,XDG_DATA_HOME:home,XDG_CACHE_HOME:home,XDG_STATE_HOME:home,TMPDIR:temp,TEMP:temp,TMP:temp,
    SYSTEMROOT:process.env.SYSTEMROOT,WINDIR:process.env.WINDIR,PATH:dirname(gitBin),
    GIT_CONFIG_NOSYSTEM:'1',GIT_CONFIG_GLOBAL:join(empty,'gitconfig'),GIT_ATTR_NOSYSTEM:'1',
    GIT_CEILING_DIRECTORIES:root,GIT_TERMINAL_PROMPT:'0',GIT_NO_LAZY_FETCH:'1',GIT_ALLOW_PROTOCOL:'',
    PEERFINCH_SERVER:'disabled',PEERFINCH_CONNECT:'disabled',PEERFINCH_ACCOUNT_ORIGIN:'disabled'};
  const options={cwd,env,encoding:'utf8',timeout:30000,windowsHide:true};
  const git=(...args)=>execFileSync(gitBin,['--no-pager','--literal-pathspecs','-c','core.fsmonitor=',
    '-c','core.autocrlf=false','-c','core.hooksPath='+empty,...args],{...options,stdio:'pipe'});
  const disk=name=>readFileSync(join(cwd,name),'utf8');
  const index=name=>git('show',':'+name);
  const write=(name,fn)=>writeFileSync(join(cwd,name),program(fn));
  git('init','--quiet','--template='+empty);
  for(const file of files)mkdirSync(dirname(join(cwd,file)));
  write(source,perBooking);
  write(companion,daily);
  git('add','--',...files);
  check(equal(exercise(index,perBooking),[1,2,2]),'Missing duplicate rounding in the original selection');

  function chat(){
    const id=randomUUID();
    return (args,state,body,approve=true)=>{
      const before=readFileSync(join(cwd,'.git','index'));
      const call=spawnSync(bin,[...args,...(approve?['--approved']:[])],{
        ...options,env:{...env,CODEX_THREAD_ID:id},input:JSON.stringify(body)??''});
      check(before.equals(readFileSync(join(cwd,'.git','index'))),'CLI changed the Git index');
      const {status,stdout,stderr}=call,op=args[0]+' '+args[1];
      check(!call.error||status===1&&['EPIPE','ECONNRESET'].includes(call.error.code),'CLI process failed');
      check(!(stdout+stderr).includes(root)&&!(stdout+stderr).includes(id)&&
        !/PF[APRH]-|[0-9a-f]{32}|rate\.mjs|@@ |export const/i.test(stderr),'Private data in diagnostics');
      if(state==='refused'){
        check(status===1&&!stdout&&stderr.trim(),'Expected refusal for '+op);
        return;
      }
      check(status===0&&!stderr,'Unexpected failure for '+op);
      const value=JSON.parse(stdout);
      check(value.state===state,'Expected '+state+' for '+op);
      return value;
    };
  }

  const result=['patch','result','--file-numbers'],ask=['patch','ask','--helper','en','--share-paths'];
  const revisit=['patch','revisit','--helper','en','--share-paths'];
  const used=new Set();
  function review(owner,question,verdict,reason,prior){
    const text=question+' Cite File N of M (UTF-8 order).';
    const {result_code,invitation}=owner(prior?revisit:ask,'waiting',{...prior,files,text});
    check(!used.has(result_code),'A revisit reused a receipt');
    if(prior)check(!Object.values(prior).some(code=>invitation.includes(code))&&
      !/separately|goal|two short|rate changes|answer_code/i.test(invitation),'Prior data in new invitation');
    used.add(result_code);
    const codes=invitation.match(/PFP-[0-9a-f]{32}/g),paths=invitation.match(/\["[^"\]]+","[^"\]]+"\]/g);
    check(codes?.length===1&&paths?.length===1&&equal(JSON.parse(paths[0]),files)&&!invitation.includes(result_code),
      'Unexpected helper invitation');
    check(!used.has(codes[0]),'A revisit reused an invitation');
    used.add(codes[0]);
    // Only the invitation supplies the isolated worker with its paths and review code.
    const worker=chat(),request={files:JSON.parse(paths[0]).reverse(),review_code:codes[0]};
    const match=worker(['patch','read','--helper','--file-numbers'],'match',request);
    check(match.text===text&&equal(match.changes.map(c=>c.path),sorted),'Wrong helper selection');
    for(const [i,c] of match.changes.entries()){
      check(c.file_number===i+1&&c.citation==='File '+(i+1)+' of 2 (UTF-8 order).'&&
        c.patch==='@@ -0,0 +1,1 @@\n+'+index(c.path),'Unexpected helper citation or hunk');
    }
    const finding={verdict,text:match.changes[1].citation+' '+reason};
    const receipt={files,result_code};
    owner(result,'waiting',receipt);
    worker(['patch','reply','--helper'],'answered',{files:request.files,answer_code:match.answer_code,...finding});
    const reply=owner(result,'answered',receipt);
    check(equal(reply,{state:'answered',...finding,cited_file:{number:2,count:2,path:source}}),
      'The two identical basenames confused the finding');
    return receipt;
  }

  const a=chat(),first=review(a,'Do two short bookings round up twice?','block',
    'Line 1 rounds each booking separately. Two one-minute bookings should cost one hour.');
  const summary={goal:'Check daily rounding',context:'Two short bookings can be charged separately.',
    next:'Do two one-minute bookings cost one hour in total?'};
  const save=['handoff','save','--here','--patch'],input={...first,...summary};
  a(save,'refused',input,false);
  a(['handoff','here'],'empty');
  const saved=a(save,'saved',input);
  check(saved.here&&saved.has_patch_snapshot&&saved.expires-saved.created===7*86400000,'Missing staged handoff');
  write(source,partial);
  const differences=[{path:companion,state:'same_bytes'},{path:source,state:'different_bytes'}];
  check(equal(a(['patch','compare'],'different_files',first).files,differences),'Lost the unstaged edit');

  // A new chat locates the historical summary by folder without inheriting the private receipt.
  const c=chat();
  c(result,'refused',first);
  const {choices}=c(['handoff','here'],'found');
  check(choices?.length===1&&choices[0].goal===summary.goal&&choices[0].has_patch_snapshot&&
    choices[0].code===saved.code,'Could not rediscover the staged handoff');
  const note=choices[0].code,opened=c(['handoff','open',note],'open');
  check(opened.here&&opened.has_patch_snapshot&&equal(opened.note,summary)&&equal(opened.patch_files,files)&&
    !/PF[APR]-|"verdict"|"cited_file"|@@ |export const|rounds each booking/i.test(JSON.stringify(opened)),
    'The historical summary lost its scope or exposed the review');
  const compare=['handoff','check',note,'--patch'],working=[...compare,'--working'];
  const selection={files:[...opened.patch_files].reverse()};
  const staged=c(compare,'same_staged_changes',selection);
  check(!staged.working_files&&!staged.working_state,'Index-only check returned disk details');
  c(working,'refused',{files:[source]});
  // An edit on disk is not a new staged review. Neither path may create a worker request.
  const prior={result_code:first.result_code},fromNote={note_code:note};
  const recheck={files,text:'Check daily totals again.'};
  const unchanged={state:'unchanged'};
  a(revisit,'refused',{...recheck,...prior},false);
  c(revisit,'refused',{...recheck,...prior});
  c(revisit,'refused',{...recheck,...prior,...fromNote});
  a(revisit,'refused',{...recheck,...prior,files:[source]});
  c(revisit,'refused',{...recheck,...fromNote,files:[companion]});
  check(equal(a(revisit,'unchanged',{...recheck,...prior}),unchanged)&&
    equal(c(revisit,'unchanged',{...recheck,...fromNote}),unchanged),'Unstaged edits requested another reviewer');
  const current=c(working,'same_staged_changes',selection);
  check(current.working_state==='different_files'&&equal(current.working_files,differences),'Wrong disk comparison on return');

  // File reports have their own note. Pin each working copy before exercising the approved case.
  const goal='Daily rounding tests';
  const tested=c(['handoff','save','--here','--files'],'saved',{...opened.note,goal,files:opened.patch_files});
  check(tested.here&&tested.file_count===2&&!tested.has_patch_snapshot,'Expected a separate file note');
  function record(after,rule,expected){
    const prior=c(['handoff','open',tested.code],'open');
    check((prior.revision??0)===after&&prior.note.goal===goal,'Unexpected report history');
    const {pin}=c(['handoff','check',tested.code,'--pin'],'checked',selection);
    check(pin?.after===after&&pin.expected_snapshot,'Missing pre-test pin');
    const observed=exercise(disk,rule);
    check(equal(observed,expected),'Unexpected saved billing results');
    const report=c(['handoff','report',tested.code,'--files'],'reported',{...selection,...pin,
      done:'Checked one minute, two one-minute bookings and 61 minutes.',
      evidence:'Hours charged in order: '+observed.join(', ')+'.',
      remaining:after?'Check the index.':'A 61-minute booking needs two hours.',next:'Compare selected copies.'});
    check(report.revision===after+1,'Wrong file report revision');
  }
  record(0,partial,[1,1,1]);
  write(source,daily);
  record(1,daily,[1,1,2]);
  const d=chat(),found=d(['handoff','here','--goal'],'found',{goal});
  check(found.choices?.length===1&&found.choices[0].code===tested.code,'Failed to find the test record');
  const code=found.choices[0].code,history=d(['handoff','open',code],'open');
  check(history.revision===2&&history.reports[0].evidence!==history.reports[1].evidence,'Missing test revisions');
  const both=['handoff','check',code,'--staged-report','--working'];
  function verify(revision,relation){
    const same=relation==='all_same',state=same?'same_staged_bytes':'different_staged_bytes';
    const comparison=d(both,state,{...selection,revision});
    check(comparison.revision===revision&&equal(comparison.versions,[
      {label:source,state:same?'same_bytes':'different_bytes'},{label:companion,state:'same_bytes'}])&&
      equal(comparison.working_report,[{label:source,state:relation},{label:companion,state:'all_same'}]),
      'File comparison did not follow the selected revision');
  }
  verify(2,'working_only');
  // The first fix is now in the index. The correct code on disk must not reach the fresh reviewer.
  write(source,partial);
  git('add','--',source);
  write(source,daily);
  check(equal(exercise(index,partial),[1,1,1]),'Staged fixture was not the partial fix');
  const blocked=review(a,'What happens just after an hour?','block',
    'Line 1 drops a partial hour. At sixty one minutes the total should be two.',prior);
  check(equal(a(result,'changed',first),{state:'changed'}),'Stale result visible after revisit');
  check(equal(a(revisit,'unchanged',{...recheck,result_code:blocked.result_code}),unchanged),
    'The complete fix on disk started a review');
  git('add','--',source);
  check(equal(a(result,'changed',blocked),{state:'changed'}),'Intermediate result followed the final fix');
  check(equal(exercise(index,daily),[1,1,2]),'The staged fix failed a billing case');
  verify(1,'index_and_working_only');
  verify(2,'all_same');
  const changed={state:'changed'};
  check(equal(a(result,'changed',first),changed)&&equal(a(['patch','compare'],'changed',first),changed),
    'A restaged fix exposed a stale finding');
  a(save,'refused',input);
  const {source_notice,...historical}=c(working,'changed',selection);
  check(source_notice&&equal(historical,changed),'The historical snapshot returned stale working details');

  // Erase both reviews. The saved risk should work with fresh consent even in a new chat.
  a(['patch','forget'],'forgotten',prior);
  a(['patch','forget'],'forgotten',{result_code:blocked.result_code});
  a(revisit,'refused',{...recheck,...prior});
  c(revisit,'refused',{...recheck,note_code:code});
  c(revisit,'refused',{...recheck,...fromNote},false);
  // A fresh approval starts a separate review. Even its pass cannot follow a rename.
  const second=review(c,opened.note.next,'pass',
    'Line 1 rounds the total once. Expect one hour for two one-minute bookings and two hours for 61 minutes.',fromNote);
  check(first.result_code!==second.result_code,'A new review reused the old receipt');
  git('mv','--',source,moved);
  const renamed={files:[moved,companion]};
  check(equal(c(result,'changed',second),changed)&&equal(c(result,'changed',{...second,...renamed}),changed),
    'A rename retained the previous pass');
  c(revisit,'refused',{...recheck,...fromNote});
  c(revisit,'refused',{...recheck,...fromNote,...renamed});
  c(revisit,'refused',{...recheck,result_code:second.result_code});
  c(working,'refused',renamed);
  d(both,'refused',{...renamed,revision:2});
  const missing=d(both,'unverified',{...selection,revision:2});
  check(!missing.working_report&&equal(missing.versions,files.map(label=>({label,state:'unverified'}))),
    'A missing path produced a partial match');
  c(['patch','forget'],'forgotten',{result_code:second.result_code});
  for(const key of [note,code])d(['handoff','forget',key],'forgotten');
  d(['handoff','here'],'empty');
}

try{
  const root=realpathSync(mkdtempSync(join(tmpdir(),'pf-helper-return-')));
  try{run(root)}finally{rmSync(root,{recursive:true,force:true,maxRetries:5,retryDelay:200})}
  console.log('PASS Reversed same-name files mapped to the cited path. A new chat found the saved risk and the unstaged edit.');
  console.log('PASS Two test revisions distinguished the 61-minute failure. Only the second matched the staged fix.');
  console.log('PASS Unstaged fixes started no review. A fresh worker saw the staged failure even with a correct local file.');
  console.log('PASS A new chat rechecked the fix using the saved risk after both original receipts were erased.');
  console.log('PASS Restaging hid the original finding. A fresh helper pass did not survive a rename.');
}catch(error){
  // Never print subprocess output, paths, session identifiers or receipts.
  console.error(error instanceof Failure?error.message:'Isolated helper return checks could not complete.');
  process.exitCode=1;
}
