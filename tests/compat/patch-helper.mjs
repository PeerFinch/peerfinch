// node tests/compat/patch-helper.mjs with trusted Git and PEERFINCH_BINARY or an offline Go cache.
// The host sessions, approvals and finding are scripted. The checkout and CLI calls are real.
import {execFileSync,spawnSync} from 'node:child_process';
import {randomUUID} from 'node:crypto';
import {accessSync,constants,existsSync,lstatSync,mkdirSync,mkdtempSync,readdirSync,readFileSync,
  realpathSync,rmSync,writeFileSync} from 'node:fs';
import {tmpdir} from 'node:os';
import {delimiter,dirname,isAbsolute,join} from 'node:path';
import {isDeepStrictEqual as equal} from 'node:util';
import {selectedClient} from './selected-client.mjs';

class Failure extends Error {}
function check(ok,message){if(!ok)throw new Failure(message)}

// All rows are for a single product. The harness exercises only its own functions,
// after matching their exact source and the test data to each separate snapshot.
const perLine=(stock,rows)=>rows.every(qty=>qty<=stock);
const total=(stock,rows)=>rows.reduce((sum,qty)=>sum+qty,0)<=stock;
const source='checkout.mjs',data='cases.json',extra='unselected.txt';
const program=fn=>'export const accepts = '+fn+';\n';
const cases=[[[3],true],[[4],false],[[2,2],false]];
const inputs=JSON.stringify(cases)+'\n';
function exercise(read,fn){
  check(read(source)===program(fn)&&read(data)===inputs,'Unexpected checkout fixture');
  return cases.map(([rows,accepted])=>fn(3,rows)===accepted);
}

// Include Git objects and index bytes so a CLI write cannot be masked by a later step.
function snapshot(dir){
  return readdirSync(dir).sort().map(name=>{
    const path=join(dir,name),info=lstatSync(path,{bigint:true});
    check(info.isDirectory()||info.isFile(),'Unexpected checkout entry');
    return [name,info.mode,info.mtimeNs,info.isDirectory()?snapshot(path):readFileSync(path)];
  });
}

function run(root){
  function directory(name){
    const path=join(root,name);
    mkdirSync(path,{mode:0o700});
    return path;
  }
  const cwd=directory('sample cart'),home=directory('login'),temp=directory('temp'),empty=directory('empty');
  const config=join(home,process.platform==='darwin'?'Library/Application Support':'','peerfinch');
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
  const write=(name,bytes)=>writeFileSync(join(cwd,name),bytes);
  git('init','--quiet','--template='+empty);
  write(source,program(perLine));
  write(data,inputs);
  write(extra,'UNSELECTED_STAGED\n');
  git('add','--',source,data,extra);
  write(source,program(total));
  write(extra,'UNSELECTED_LOCAL\n');
  check(equal(exercise(index,perLine),[true,true,false])&&equal(exercise(disk,total),[true,true,true]),
    'The two-line stock failure must exist only in the index');

  function chat(){
    const id=randomUUID();
    return (args,state,body,approve=true)=>{
      const before=snapshot(cwd);
      const call=spawnSync(bin,['patch',...args,...(approve?['--approved']:[])],{
        ...options,env:{...env,CODEX_THREAD_ID:id},input:JSON.stringify(body)});
      check(equal(snapshot(cwd),before),'Patch command changed the checkout');
      const {status,stdout,stderr}=call;
      check(!call.error||status===1&&['EPIPE','ECONNRESET'].includes(call.error.code),'CLI process failed');
      const output=stdout+stderr;
      check(!output.includes(root)&&!/pf-patch-helper-|UNSELECTED_|unselected\.txt|rows\.reduce|[0-9a-f]{8}(-[0-9a-f]{4}){3}-[0-9a-f]{12}/i.test(output),
        'Private checkout, session or unselected content in output');
      check(!/PF[APR]-|[a-f0-9]{32}|checkout\.mjs|cases\.json|@@ |rows\.every/i.test(stderr)&&
        (!body.text||!stderr.includes(body.text)),'Private review data in diagnostics');
      if(state==='refused'){
        check(status===1&&!stdout&&stderr.trim(),'Expected refusal for '+args[0]);
        return;
      }
      check(status===0&&!stderr,'Unexpected failure for '+args[0]);
      const value=JSON.parse(stdout);
      check(value.state===state,'Unexpected state for '+args[0]);
      return value;
    };
  }

  function reviewStore(active){
    check(equal(readdirSync(config),['patches-v1']),'Unexpected profile, contact, note or message state');
    const dir=join(config,'patches-v1'),records=readdirSync(dir).filter(name=>name!=='.lock');
    check(records.length===Number(active),'Unexpected number of private reviews');
    if(active){
      const record=readFileSync(join(dir,records[0]),'utf8');
      check(!/PF[APR]-|checkout\.mjs|cases\.json|unselected|@@ |rows\.|export const/i.test(record),
        'Stored a role code, file name or patch');
    }
  }

  const owner=chat(),changed={state:'changed'};
  for(const lang of ['en','zh']){
    const numbered=lang==='en',numbers=numbered?['--file-numbers']:[];
    const files=numbered?[source,data]:[source];
    const question=numbered?'Can this oversell stock? Cite File N of M (UTF-8 order).':'这次改动可能导致超卖吗？';
    const ask=['ask','--helper',lang,'--share-paths'],body={files,text:question};
    if(numbered){
      owner(ask,'refused',body,false);
      owner(['ask','--helper',lang],'refused',body);
      check(!existsSync(config),'Unapproved ask created local state');
    }
    const {invitation,result_code,expires_at,...rest}=owner(ask,'waiting',body);
    check(equal(rest,{state:'waiting'})&&/^PFR-[a-f0-9]{32}$/.test(result_code)&&Number.isSafeInteger(expires_at),
      'Missing or overbroad private ask receipt');
    const codes=invitation.match(/PFP-[a-f0-9]{32}/g),paths=invitation.match(/\["[^"\]]+"(?:,"[^"\]]+")*\]/g);
    check(codes?.length===1&&paths?.length===1&&equal(JSON.parse(paths[0]),files)&&
      invitation.includes('guide patch-worker')&&invitation.includes(numbered?'staged':'暂存')&&!invitation.includes(question)&&
      !/PF[RA]-|https?:|@@ |rows\.|export const/i.test(invitation),'Invalid or overbroad worker invitation');
    reviewStore(true);
    // B receives only its invitation. Use the paths in the invitation, in reverse input order.
    const worker=chat(),request={review_code:codes[0],files:JSON.parse(paths[0]).reverse()};
    const read=['read','--helper',...numbers],result=['result',...numbers],receipt={result_code,files};
    owner(read,'refused',request);
    worker(['read'],'refused',request);
    const {answer_code,changes,text,...match}=worker(read,'match',request);
    check(equal(match,{state:'match'})&&text===question&&/^PFA-[a-f0-9]{32}$/.test(answer_code)&&
      equal(changes.map(c=>c.path),[...files].sort()),'Unexpected worker scope or question');
    for(const [i,change] of changes.entries()){
      check(change.patch==='@@ -0,0 +1,1 @@\n+'+index(change.path),'Worker saw something other than the staged addition');
      if(numbered)check(change.file_number===i+1&&change.citation==='File '+(i+1)+' of 2 (UTF-8 order).',
        'Wrong staged file label');
    }
    const finding={verdict:'block',text:numbered?
      changes[1].citation+' Line 1 checks each row separately. With three left, reject two rows of two for the same item.':
      '第 1 行逐行查库存。库存三件，同一商品分两行各买两件，应拒绝整单。'};
    const reply={files:request.files,answer_code,...finding};
    worker(['reply'],'refused',reply);
    check(equal(owner(result,'waiting',receipt),{state:'waiting'}),'A read or refused reply produced a finding');
    check(equal(worker(['reply','--helper'],'answered',reply),{state:'answered'}),'Reply disclosed extra data');
    worker(result,'refused',receipt);
    const expected={state:'answered',...finding};
    if(numbered)expected.cited_file={number:2,count:2,path:source};
    check(equal(owner(result,'answered',receipt),expected),'Lost or altered the private finding');
    check(equal(owner(result,'changed',{result_code,files:[data]}),changed),'A different selection revealed a finding');
    reviewStore(true);
    if(!numbered){
      // Only the harness explicitly stages the fix, after both languages have reviewed the original.
      git('add','--',source);
      check(equal(exercise(index,total),[true,true,true]),'Staging the fix did not correct the failing case');
      check(equal(owner(result,'changed',receipt),changed),'Restaging disclosed the previous verdict');
    }
    check(equal(owner(['forget'],'forgotten',{result_code}),{state:'forgotten'}),'Deletion disclosed extra data');
    owner(result,'refused',receipt);
    reviewStore(false);
  }
}

try{
  const root=realpathSync(mkdtempSync(join(tmpdir(),'pf-patch-helper-')));
  try{run(root)}finally{rmSync(root,{recursive:true,force:true,maxRetries:5,retryDelay:200})}
  console.log('PASS Cart checks scored 2/3 staged and 3/3 on disk. Two rows of two exceeded stock of three.');
  console.log('PASS English and Chinese helper reviews returned private findings. Mixed roles and changed selections hid them.');
  console.log('PASS Only the fixture staged the fix. The stale verdict was withheld and both reviews were deleted.');
}catch(error){
  // Never print process errors, JSON, session identifiers, hunks or local paths.
  console.error(error instanceof Failure?error.message:'Isolated patch helper checks could not complete.');
  process.exitCode=1;
}
