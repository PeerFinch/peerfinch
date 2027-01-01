// node tests/compat/staged-report.mjs with PEERFINCH_BINARY or an offline Go cache.
// All commands use fresh processes, synthetic files and a private local checkout.
import {execFileSync,spawnSync} from 'node:child_process';
import {randomUUID} from 'node:crypto';
import {accessSync,constants,mkdirSync,mkdtempSync,readdirSync,readFileSync,realpathSync,rmSync,writeFileSync} from 'node:fs';
import {tmpdir} from 'node:os';
import {delimiter,dirname,isAbsolute,join} from 'node:path';
import {selectedClient} from './selected-client.mjs';
import {isDeepStrictEqual} from 'node:util';

class Failure extends Error {}
function check(ok,message){if(!ok)throw new Failure(message)}

function exercise(root){
  function directory(name){
    const path=join(root,name);
    mkdirSync(path,{mode:0o700});
    return path;
  }
  const home=directory('login'),project=directory('checkout'),other=directory('other'),empty=directory('empty');
  const suffix=process.platform==='win32'?'.exe':'';
  const gitDir=process.env.PATH.split(delimiter).find(dir=>{
    if(!isAbsolute(dir))return false;
    try{accessSync(join(dir,'git'+suffix),constants.X_OK);return true}catch{return false}
  });
  check(gitDir,'A trusted local Git is required');
  const gitBin=realpathSync(join(gitDir,'git'+suffix));
  const isolated=dir=>({HOME:dir,USERPROFILE:dir,APPDATA:dir,LOCALAPPDATA:dir,CODEX_HOME:dir,
    XDG_CONFIG_HOME:dir,XDG_DATA_HOME:dir,XDG_CACHE_HOME:dir,XDG_STATE_HOME:dir,TMPDIR:dir,TEMP:dir,TMP:dir,
    SYSTEMROOT:process.env.SYSTEMROOT,WINDIR:process.env.WINDIR,PATH:dirname(gitBin)});
  const bin=selectedClient(root);
  const env={...isolated(home),GIT_CONFIG_NOSYSTEM:'1',GIT_CONFIG_GLOBAL:join(empty,'gitconfig'),
    GIT_ATTR_NOSYSTEM:'1',GIT_CEILING_DIRECTORIES:root,GIT_TERMINAL_PROMPT:'0',GIT_ALLOW_PROTOCOL:'',
    GIT_AUTHOR_NAME:'Fixture',GIT_COMMITTER_NAME:'Fixture',
    GIT_AUTHOR_EMAIL:'fixture@example.invalid',GIT_COMMITTER_EMAIL:'fixture@example.invalid'};
  function git(cwd,...args){
    execFileSync(gitBin,['--no-pager','--literal-pathspecs','-c','core.fsmonitor=','-c','core.autocrlf=false',
      '-c','core.hooksPath='+empty,...args],{env,cwd,timeout:15000,stdio:'pipe',windowsHide:true});
  }
  const approved='--approved',files=['cart [2].js','cart test.js'],[source,test]=files;
  const draft='PRIVATE_FIXTURE_draft\n',fix='PRIVATE_FIXTURE_fix\n',later='PRIVATE_FIXTURE_later fix\n',cases='PRIVATE_FIXTURE_cases\n';
  const write=(name,text)=>writeFileSync(join(project,name),text);
  const stage=(...names)=>git(project,'add','--',...names);
  for(const cwd of [project,other]){
    git(cwd,'init','--quiet','--template='+empty);
    writeFileSync(join(cwd,source),'PRIVATE_FIXTURE_baseline\n');
    git(cwd,'add','--',source);
    git(cwd,'commit','--quiet','-m','Synthetic baseline');
    writeFileSync(join(cwd,source),cwd===project?draft:later);
    writeFileSync(join(cwd,test),cases);
    git(cwd,'add','--',...files);
  }

  let session=randomUUID();
  function cli(args,state,body,cwd=project,scenario=args[0]){
    const call=spawnSync(bin,['handoff',...args],{cwd,env:{...env,CODEX_THREAD_ID:session},
      input:JSON.stringify(body)??'',encoding:'utf8',timeout:30000,windowsHide:true});
    const {status,stdout,stderr}=call;
    check(!call.error&&!(stdout+stderr).includes(root)&&!(stdout+stderr).includes(session)&&
      !/PRIVATE_FIXTURE_|PFH-|[0-9a-f]{40}/i.test(stderr),'CLI failed or exposed private diagnostics');
    if(state==='refused'){
      check(status===1&&!stdout&&stderr.trim(),'Expected a private refusal for '+args[0]);
      return;
    }
    check(status===0&&!stderr,'Unexpected failure for '+args[0]);
    const value=JSON.parse(stdout);
    const safe=['same_staged_bytes','different_staged_bytes','unverified'].includes(value.state)?value.state:'unexpected state';
    check(value.state===state,scenario+' expected '+state+', got '+safe);
    return value;
  }
  const {code}=cli(['save','--here','--files',approved],'saved',{
    goal:'Checkout retry',context:'PRIVATE_FIXTURE_draft',next:'Compare staged files',files});
  const staged=['check',code,'--staged-report'],both={files:files.toReversed()};
  const summary={done:'Read the fixtures',evidence:'PRIVATE_FIXTURE_fixture comparison',remaining:'No application tests',next:'Check staging'};
  function report(after,expected){
    const {pin}=cli(['check',code,'--pin',approved],'checked',both);
    check(pin?.after===after&&files.every((name,i)=>readFileSync(join(project,name),'utf8')===expected[i]),
      'Pinned fixture does not match the intended report');
    const report=cli(['report',code,'--files',approved],'reported',{...pin,...summary,...both});
    check(report.revision===after+1,'Wrong report revision');
  }
  function compare(revision,state,states,scenario){
    const index=join(project,'.git','index'),before=readFileSync(index);
    const value=cli([...staged,approved],state,{revision,...both},project,scenario);
    const {source_notice,...result}=value;
    const versions=files.map((label,i)=>({label,state:states[i]}));
    check(isDeepStrictEqual(result,{state,revision,versions}),'Wrong report or path states for '+scenario);
    check(source_notice?.includes('tests')&&!/PRIVATE_FIXTURE_|PFH-|[0-9a-f]{40}/i.test(source_notice),'Missing scope or leaked data');
    check(before.equals(readFileSync(index)),'Comparison modified the Git index');
  }
  const same=(n,why)=>compare(n,'same_staged_bytes',['same_bytes','same_bytes'],why);
  const changed=(n,why)=>compare(n,'different_staged_bytes',['different_bytes','same_bytes'],why);
  const unknown=(n,why)=>compare(n,'unverified',['unverified','unverified'],why);

  // The initial note already matches the index. It cannot replace a file report.
  cli([...staged,approved],'refused',{revision:1,...both});
  write(source,fix);
  report(0,[fix,cases]);
  session=randomUUID();
  cli(staged,'refused',{revision:1,...both});
  cli([...staged,approved],'refused',{revision:1,files:[source]});
  changed(1,'old staged draft');
  stage(source);
  same(1,'staged fix');
  write(source,later);
  same(1,'working-only edit');
  check(cli(['check',code,approved],'checked',{revision:1,...both}).since_revision?.version_state==='changed',
    'Working comparison did not detect the edit');

  cli(['report',code,approved],'reported',{after:1,...summary});
  report(2,[later,cases]);
  cli([...staged,approved],'refused',{revision:2,...both});
  same(1,'explicit earlier revision');
  changed(3,'newer report before restaging');
  stage(source);
  changed(1,'old report after restaging');
  same(3,'new report after restaging');
  cli([...staged,approved],'refused',{revision:3,...both},other);

  // Never publish even one same_bytes when another selected path is unverifiable.
  git(project,'reset','--quiet','HEAD','--',test);
  unknown(3,'one unstaged file');
  git(project,'reset','--quiet','HEAD','--',source);
  unknown(3,'fully unstaged selection');
  stage(...files);
  git(project,'rm','--quiet','--cached','--',source);
  unknown(3,'staged deletion');
  write(test,'PRIVATE\0binary');
  stage(...files);
  unknown(3,'binary addition');
  write(test,'');
  stage(test);
  report(3,[later,'']);
  unknown(4,'empty addition matching the report');
  write(test,cases);
  write(source,'');
  stage(...files);
  report(4,['',cases]);
  unknown(5,'tracked file emptied to match the report');

  cli(['forget',code,approved],'forgotten');
  cli([...staged,approved],'refused',{revision:1,...both});
  const config=join(home,process.platform==='darwin'?'Library/Application Support':'','peerfinch');
  check(isDeepStrictEqual(readdirSync(config),['handoffs-v1'])&&
    isDeepStrictEqual(readdirSync(join(config,'handoffs-v1')),['.members.lock']),'Unexpected profile or retained data');
}

try{
  const root=realpathSync(mkdtempSync(join(tmpdir(),'pf-staged-report-')));
  try{exercise(root)}finally{rmSync(root,{recursive:true,force:true,maxRetries:5,retryDelay:200})}
  console.log('PASS Staged bytes matched only the selected report. Incomplete selections stayed unverified.');
}catch(error){
  // Subprocess, parser and filesystem exceptions may contain private codes or paths.
  console.error(error instanceof Failure?error.message:'Could not run the isolated staged-report checks.');
  process.exitCode=1;
}
