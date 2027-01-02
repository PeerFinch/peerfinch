// node tests/compat/branch-review.mjs with trusted Git and PEERFINCH_BINARY or an offline Go cache.
// Approvals, native chat IDs and replies are scripted. The CLI, Git history and fixture checks are real.
import {execFileSync,spawnSync} from 'node:child_process';
import {randomUUID} from 'node:crypto';
import {accessSync,constants,lstatSync,mkdirSync,mkdtempSync,readdirSync,readFileSync,
  realpathSync,rmSync,writeFileSync} from 'node:fs';
import {tmpdir} from 'node:os';
import {delimiter,dirname,isAbsolute,join} from 'node:path';
import {isDeepStrictEqual as equal} from 'node:util';
import {selectedClient} from './selected-client.mjs';

class Failure extends Error {}
function check(ok,message){if(!ok)throw new Failure(message)}

const base='refs/heads/main',files=['store/boxes.mjs','desk/boxes.mjs'],[source,other]=files;
const extra='unselected.txt',question='How many cartons hold six items at six per carton? Cite File N of M (UTF-8 order).';
const old=n=>Math.ceil(n/4),bug=n=>Math.floor(n/6)+1,correct=n=>Math.ceil(n/6),fixed=n=>Math.floor((n+5)/6);
const program=fn=>'export const cartons = '+fn+';\n';
// Run only these known functions after matching their exact sources in each copy.
function exercise(read,first,second){
  check(read(source)===program(first)&&read(other)===program(second),'Unexpected packing fixture');
  return [first,second].map(rule=>[5,6,7].map(rule));
}

// Snapshot the working tree and all Git files, including refs, objects, logs and the index.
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
  const cwd=directory('sample orders'),home=directory('login'),temp=directory('temp'),empty=directory('empty');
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
  const gitEnv={...env,GIT_AUTHOR_NAME:'Fixture',GIT_COMMITTER_NAME:'Fixture',
    GIT_AUTHOR_EMAIL:'test@example.invalid',GIT_COMMITTER_EMAIL:'test@example.invalid',
    GIT_AUTHOR_DATE:'2025-01-01T00:00:00Z',GIT_COMMITTER_DATE:'2025-01-01T00:00:00Z'};
  const git=(...args)=>execFileSync(gitBin,['--no-pager','--literal-pathspecs','-c','core.fsmonitor=',
    '-c','core.autocrlf=false','-c','core.hooksPath='+empty,...args],{...options,env:gitEnv,stdio:'pipe'});
  const write=(name,text)=>writeFileSync(join(cwd,name),text);
  function commit(message,...paths){
    git('add','--',...paths);
    git('commit','-qm',message);
  }
  git('init','--quiet','--template='+empty);
  // Keep detached Git housekeeping from racing the full checkout snapshots.
  git('config','maintenance.auto','false');
  git('symbolic-ref','HEAD',base);
  for(const name of files){
    mkdirSync(dirname(join(cwd,name)));
    write(name,program(old));
  }
  commit('FIXTURE_START',...files);
  git('branch','topic/FIXTURE_BRANCH');
  write(source,'// FIXTURE_UPSTREAM_ONLY\n');
  commit('FIXTURE_UPSTREAM',source);
  git('checkout','-q','topic/FIXTURE_BRANCH');
  write(source,program(bug));
  write(extra,'FIXTURE_UNSELECTED\n');
  commit('FIXTURE_FIRST',source,extra);
  write(other,program(correct));
  commit('FIXTURE_SECOND',other);
  const selectedDiff=()=>git('diff',base+'...HEAD','--',...files),original=selectedDiff();
  check(git('rev-list','--count',base+'..HEAD').trim()==='2'&&git('diff','--cached','--name-only')==='',
    'Expected two topic commits with nothing staged');
  check(equal(exercise(name=>git('show','HEAD:'+name),bug,correct),[[1,2,2],[1,1,2]]),
    'Expected only one committed implementation to overcount an exact carton');

  function chat(){
    const id=randomUUID();
    return (args,state,body,approve=true)=>{
      const before=snapshot(cwd),op=args[0]+' '+args[1];
      const call=spawnSync(bin,[...args,...(approve?['--approved']:[])],{
        ...options,env:{...env,CODEX_THREAD_ID:id},input:JSON.stringify(body)});
      check(equal(snapshot(cwd),before),'Checkout changed during '+op);
      const {status,stdout,stderr}=call;
      check(!call.error||status===1&&['EPIPE','ECONNRESET'].includes(call.error.code),'CLI process failed');
      check(!(stdout+stderr).includes(root)&&
        !/pf-branch-review-|FIXTURE_|unselected\.txt|diff --git|[0-9a-f]{40}|[0-9a-f]{8}(-[0-9a-f]{4}){3}-[0-9a-f]{12}/i.test(stdout+stderr),
        'Private repository or session data in '+op);
      check(!/PF[APR]-|[a-f0-9]{32}|boxes\.mjs|@@ |export const|cartons|six items/i.test(stderr),
        'Private review data in diagnostics');
      if(state==='refused'||state==='hidden'&&status!==0){
        check(status>0&&!stdout&&stderr.trim(),'Expected refusal for '+op);
        return;
      }
      check(status===0&&!stderr,'Unexpected failure for '+op);
      const value=JSON.parse(stdout);
      if(state==='hidden'||state==='changed'){
        check(equal(value,{state:'changed'}),'Mismatched review disclosed data for '+op);
      }else if(state==='forgotten'){
        check(equal(value,{state}),'Deletion exposed extra data');
      }else check(value.state===state,'Expected '+state+' for '+op);
      return value;
    };
  }

  function reviewStore(count){
    check(equal(readdirSync(config),['patches-v1']),'Unexpected profile, contact or public message state');
    const store=join(config,'patches-v1'),records=readdirSync(store).filter(name=>name!=='.lock');
    check(records.length===count,'Unexpected number of private reviews');
    for(const record of records){
      const data=readFileSync(join(store,record),'utf8');
      check(!/PF[APR]-|FIXTURE_|refs\/heads\/|boxes\.mjs|unselected\.txt|@@ |export const|\b[0-9a-f]{40}\b/i.test(data),
        'Stored a role code, Git identifier, path or patch');
    }
  }

  const owner=chat(),ask=['branch','ask','--helper','en','--share-paths'],input={base,files,text:question};
  const result=['branch','result','--file-numbers'],forget=['branch','forget'];
  owner(ask,'refused',input,false);
  owner(ask.slice(0,-1),'refused',input);
  function review(mode,manual=false){
    const branch=mode==='branch',scope=branch?{base,files}:{files};
    const flags=manual?['--invite','zh']:['--helper','en'],helper=manual?[]:['--helper'];
    const {invitation,result_code,expires_at,...rest}=owner([mode,'ask',...flags,'--share-paths'],
      'waiting',{...scope,text:question});
    check(equal(rest,{state:'waiting'})&&/^PFR-[a-f0-9]{32}$/.test(result_code)&&Number.isSafeInteger(expires_at),
      'Invalid private receipt');
    // A branch reviewer gets the approved base and paths entirely from the invitation.
    const codes=invitation.match(/PFP-[0-9a-f]{32}/g),names=invitation.match(branch?/\{[^{}\n]+\}/g:/\[[^\[\]\n]+\]/g);
    check(codes?.length===1&&names?.length===1,'Missing or repeated invitation data');
    const selection=branch?JSON.parse(names[0]):{files:JSON.parse(names[0])};
    const prompt=invitation.replace(codes[0],'').replace(names[0],'');
    check(equal(selection,scope)&&prompt.includes('guide '+mode+'-worker')&&!prompt.includes(question)&&
      !/PF[APR]-|[0-9a-f]{32}|refs\/heads\/|boxes\.mjs|https?:|@@ |export const/i.test(prompt),
      'Unexpected invitation scope or private details');
    selection.files.reverse();
    const worker=chat(),receipt={...scope,result_code},request={...selection,review_code:codes[0]};
    const read=[mode,'read',...helper,'--file-numbers'];
    owner(read,'refused',request);
    worker(manual?[mode,'read','--helper']:[mode,'read'],'refused',request);
    worker(read,'hidden',{...request,files:[source]});
    const {answer_code,changes,...match}=worker(read,'match',request);
    check(equal(match,{state:'match',text:question})&&/^PFA-[a-f0-9]{32}$/.test(answer_code),
      'Unexpected question or helper scope');
    const expected=[other,source].map((path,i)=>{
      const committed=path===source?bug:correct;
      return {path,status:'M',before_mode:'100644',after_mode:'100644',file_number:i+1,
        citation:'File '+(i+1)+' of 2 (UTF-8 order).',
        patch:'@@ -1 +1 @@\n-'+program(branch?old:committed)+'+'+program(branch?committed:fixed)};
    });
    check(equal(changes,expected),'Wrong hunks or citations for '+mode);
    const finding={verdict:branch?'block':'pass',text:changes[1].citation+(branch?
      ' Line 1 adds an extra carton. Six items need one carton but get two.':
      ' Line 1 counts one carton for six items and two for seven.')};
    const reply={...selection,answer_code,...finding};
    check(equal(owner([mode,'result'],'waiting',receipt),{state:'waiting'}),'Read produced a reply');
    check(equal(worker([mode,'reply',...helper],'answered',reply),{state:'answered'}),'Reply exposed extra data');
    worker([mode,'result'],'refused',receipt);
    const plain={state:'answered',...finding};
    check(equal(owner([mode,'result'],'answered',receipt),plain),'Unexpected plain result');
    const cited={...plain,cited_file:{number:2,count:2,path:source}};
    function verify(){
      check(equal(owner([mode,'result','--file-numbers'],'answered',receipt),cited),'Wrong result or cited file');
    }
    verify();
    return {receipt,verify};
  }

  // Exercise the entire first review with a genuinely empty Git index.
  git('read-tree','--empty');
  check(git('ls-files','--stage')==='','Expected an empty index');
  const first=review('branch');
  reviewStore(1);
  git('read-tree','HEAD');
  first.verify();
  for(const file of files)write(file,program(fixed));
  write(extra,'FIXTURE_STAGED\n');
  git('add','--',...files,extra);
  write(source,program(correct));
  write(other,program(old));
  write(extra,'FIXTURE_DISK\n');
  check(equal(exercise(name=>git('show',':'+name),fixed,fixed),[[1,1,2],[1,1,2]])&&
    equal(exercise(name=>readFileSync(join(cwd,name),'utf8'),correct,old),[[1,1,2],[2,2,2]]),
    'Expected separate staged and working copies');
  first.verify();
  owner(result,'hidden',{...first.receipt,files:[source]});
  const staged=review('patch');
  reviewStore(2);
  owner(['patch','result','--file-numbers'],'hidden',{files,result_code:first.receipt.result_code});
  owner(result,'hidden',{...staged.receipt,base});
  staged.verify();
  first.verify();
  owner(['patch','forget'],'forgotten',{result_code:staged.receipt.result_code});

  // Change the base tip alone, retaining the merge base and both approved hunks.
  const next=git('commit-tree',base+'^{tree}','-p',base,'-m','FIXTURE_NEW_BASE').trim();
  git('update-ref',base,next);
  check(selectedDiff()===original,'Base advance changed the selected diff');
  owner(result,'changed',first.receipt);
  owner(forget,'forgotten',{result_code:first.receipt.result_code});
  owner(result,'refused',first.receipt);

  // Review again over a dirty checkout, then commit only the unrelated file.
  const second=review('branch');
  const chosen=review('branch',true);
  git('commit','-qm','FIXTURE_NEW_HEAD','--only','--',extra);
  check(selectedDiff()===original,'Unrelated commit changed the selected diff');
  owner(result,'changed',second.receipt);
  owner(['branch','result'],'changed',chosen.receipt);
  for(const {receipt} of [second,chosen]){
    owner(forget,'forgotten',{result_code:receipt.result_code});
    owner(result,'refused',receipt);
  }
  reviewStore(0);
}

try{
  const root=realpathSync(mkdtempSync(join(tmpdir(),'pf-branch-review-')));
  try{run(root)}finally{rmSync(root,{recursive:true,force:true,maxRetries:5,retryDelay:200})}
  console.log('PASS Two commits reviewed with empty and dirty indexes. The citation identified the failing implementation.');
  console.log('PASS Local edits preserved the verdict. Partial selections and staged review receipts kept replies private.');
  console.log('PASS Changes to either tip hid the verdict. All CLI calls left the checkout intact.');
}catch(error){
  // Never print subprocess output, file names, session identifiers or private receipts.
  console.error(error instanceof Failure?error.message:'Isolated branch review checks could not complete.');
  process.exitCode=1;
}
