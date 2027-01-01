// Run with PEERFINCH_BINARY or an offline Go cache. Only the test harness runs Node and stages fixtures.
import {execFileSync,spawnSync} from 'node:child_process';
import {randomUUID} from 'node:crypto';
import {accessSync,constants,existsSync,mkdirSync,mkdtempSync,readdirSync,readFileSync,realpathSync,rmSync,writeFileSync} from 'node:fs';
import {tmpdir} from 'node:os';
import {delimiter,dirname,isAbsolute,join} from 'node:path';
import {isDeepStrictEqual as equal} from 'node:util';
import {selectedClient} from './selected-client.mjs';

class Failure extends Error {}
function check(ok,message){if(!ok)throw new Failure(message)}

// All preview programs and tests are fixed here. No mailer, dependency or input from a user or a note.
const buggy=`export function preview(rows){
  const addresses=rows.map(row=>row.email).filter(Boolean);
  return addresses.map((email,i)=>[email,rows[i].ticket,rows[i].name]);
}
`;
const fixed=`export function preview(rows){
  return rows.filter(row=>row.email).map(row=>[row.email,row.ticket,row.name]);
}
`;
const later=fixed+'// A later local edit.\n';
const tests=`import {isDeepStrictEqual as equal} from 'node:util';
import {preview} from './handler.mjs';
const a={name:'A',email:'a@example.invalid',ticket:'T-01'};
const b={name:'B',email:'b@example.invalid',ticket:'T-02'};
const c={name:'C',email:'c@example.invalid',ticket:'T-03'};
const A=[a.email,'T-01','A'],B=[b.email,'T-02','B'],C=[c.email,'T-03','C'];
const middle=preview([a,{...b,email:''},c]);
const results=[
  equal(preview([a,b,c]),[A,B,C]),
  equal(middle,[A,C]),
  equal(preview([a,b,{...c,email:''}]),[A,B])
];
console.log(JSON.stringify({results,middle}));
if(!results.every(Boolean))process.exitCode=1;
`;

function exercise(root){
  function directory(name){
    const dir=join(root,name);
    mkdirSync(dir,{mode:0o700});
    return dir;
  }
  const project=directory('checkout'),home=directory('login'),empty=directory('empty');
  const config=join(home,process.platform==='darwin'?'Library/Application Support':'','peerfinch');
  const gitName=process.platform==='win32'?'git.exe':'git';
  const gitDir=process.env.PATH.split(delimiter).find(dir=>{
    if(!isAbsolute(dir))return false;
    try{accessSync(join(dir,gitName),constants.X_OK);return true}catch{return false}
  });
  check(gitDir,'A trusted local Git is required');
  const gitBin=realpathSync(join(gitDir,gitName)),bin=selectedClient(root);
  const env={HOME:home,USERPROFILE:home,APPDATA:home,LOCALAPPDATA:home,CODEX_HOME:home,
    XDG_CONFIG_HOME:home,XDG_DATA_HOME:home,XDG_CACHE_HOME:home,XDG_STATE_HOME:home,TMPDIR:home,TEMP:home,TMP:home,
    SYSTEMROOT:process.env.SYSTEMROOT,WINDIR:process.env.WINDIR,PATH:dirname(gitBin),
    GIT_CONFIG_NOSYSTEM:'1',GIT_CONFIG_GLOBAL:join(empty,'gitconfig'),GIT_ATTR_NOSYSTEM:'1',
    GIT_CEILING_DIRECTORIES:root,GIT_TERMINAL_PROMPT:'0',GIT_ALLOW_PROTOCOL:'',
    GIT_AUTHOR_NAME:'Fixture',GIT_COMMITTER_NAME:'Fixture',
    GIT_AUTHOR_EMAIL:'fixture@example.invalid',GIT_COMMITTER_EMAIL:'fixture@example.invalid'};
  const options={cwd:project,env,timeout:15000,windowsHide:true};
  const git=(...args)=>execFileSync(gitBin,['--no-pager','--literal-pathspecs','-c','core.fsmonitor=',
    '-c','core.autocrlf=false','-c','core.hooksPath='+empty,...args],{...options,stdio:'pipe'});
  const files=['handler.mjs','test.mjs'],[source,test]=files,approval='--approved';
  const write=text=>writeFileSync(join(project,source),text);
  const disk=name=>readFileSync(join(project,name));
  const index=name=>git('show',':'+name);
  const indexBytes=()=>disk(join('.git','index'));
  const stage=()=>git('add','--',source);
  git('init','--quiet','--template='+empty);
  write(buggy);
  writeFileSync(join(project,test),tests);
  git('add','--',...files);
  git('commit','--quiet','-m','Synthetic ticket preview');

  // Export each side separately. Run only byte-for-byte copies of our own constants in fresh private directories.
  function run(read,expected){
    const bytes=files.map(read);
    check([buggy,fixed,later].includes(expected)&&bytes[0].equals(Buffer.from(expected))&&
      bytes[1].equals(Buffer.from(tests)),'Unexpected fixture bytes. Nothing executed.');
    const cwd=mkdtempSync(join(root,'preview-'));
    files.forEach((name,i)=>writeFileSync(join(cwd,name),bytes[i],{flag:'wx'}));
    const call=spawnSync(process.execPath,[test],{...options,cwd,encoding:'utf8'});
    const ok=expected!==buggy;
    check(!call.error&&!call.stderr&&call.status===(ok?0:1),'Unexpected preview test exit');
    const {results,middle}=JSON.parse(call.stdout);
    check(equal(results,[true,ok,true])&&equal(middle,[['a@example.invalid','T-01','A'],
      ok?['c@example.invalid','T-03','C']:['c@example.invalid','T-02','B']]),'Unexpected ticket allocation');
    return results.filter(Boolean).length;
  }

  let session=randomUUID();
  function cli(args,state,body){
    const call=spawnSync(bin,['handoff',...args],{...options,env:{...env,CODEX_THREAD_ID:session},
      input:JSON.stringify(body)??'',encoding:'utf8'});
    const {status,stdout,stderr}=call;
    check(!call.error&&!(stdout+stderr).includes(root)&&!(stdout+stderr).includes(session)&&
      !/PRIVATE_FIXTURE_|PFH-|[0-9a-f]{40}|example\.invalid/i.test(stderr),'Private data in diagnostics or CLI failure');
    if(state==='refused'){
      check(status===1&&!stdout&&stderr.trim(),'Expected refusal for '+args[0]);
      return;
    }
    check(status===0&&!stderr,'Unexpected failure for '+args[0]);
    const value=JSON.parse(stdout);
    check(value.state===state,'Expected '+state+' for '+args[0]);
    return value;
  }
  function compare(args,body,expected){
    const before=indexBytes();
    const {source_notice,...result}=cli([...args,approval],expected.state,body);
    check(equal(result,expected),'Wrong comparison details for '+expected.state);
    check(source_notice&&!/PRIVATE_FIXTURE_|PFH-|[0-9a-f]{40}|example\.invalid/i.test(source_notice),'Unsafe comparison output');
    check(before.equals(indexBytes()),'Comparison modified the Git index');
  }
  function direct(same){
    compare(['compare'],{files},{state:same?'same_files':'different_files',working_files:[
      {path:source,state:same?'same_bytes':'different_bytes'},{path:test,state:'same_bytes'}]});
  }

  // A first-time comparison has no history. The tracked test never changes.
  cli(['compare'],'refused',{files});
  cli(['compare',approval],'refused',{files,revision:1});
  cli(['compare',approval],'refused',{files:[]});
  compare(['compare'],{files:[source,'missing.mjs']},{state:'unverified'});
  direct(true);
  // Windows checkout of LF text. Only a CRLF-only change gets the extra label.
  write(buggy.replaceAll('\n','\r\n'));
  compare(['compare'],{files:[test,source]},{state:'different_files',working_files:[
    {path:source,state:'different_bytes'},{path:test,state:'same_bytes'}],line_endings_only:[source]});
  write(fixed.replaceAll('\n','\r\n'));
  direct(false);
  write(fixed);
  direct(false);
  check(!existsSync(config),'A direct comparison created a profile');

  const goal='Check tickets after skipping a blank email';
  write(buggy);
  const saved=cli(['save','--here','--files',approval],'saved',{
    goal,context:'PRIVATE_FIXTURE_C was paired with B’s ticket in the preview.',next:'Test the fix.',files});
  check(saved.here&&saved.file_count===2,'Wrong note scope');
  const selection={files:[test,source],revision:1};
  cli(['check',saved.code,'--staged-report','--working',approval],'refused',selection);
  write(fixed);
  const {pin}=cli(['check',saved.code,'--pin',approval],'checked',{files});
  check(pin?.after===0&&pin.expected_snapshot,'Expected a pre-test pin');
  const stagedCount=run(index,buggy),localCount=run(disk,fixed);
  const summary={done:'Generated local previews.',evidence:`Disk ${localCount}/3, index ${stagedCount}/3. C gets T-03 on disk.`,
    remaining:'No email sent.',next:'Check the selected report against the index.'};
  const report=cli(['report',saved.code,'--files',approval],'reported',{...pin,...summary,files});
  check(report.revision===1,'Wrong file report revision');
  const newer=cli(['report',saved.code,approval],'reported',{...summary,after:1,evidence:'Text only.'});
  check(newer.revision===2,'Wrong later revision');
  const decoy=cli(['save','--here',approval],'saved',{goal:goal+' again',context:'Other event',next:'Keep separate.'});

  // Simulate another chat with a fresh session and an exact title. Never choose by recency.
  session=randomUUID();
  const {choices}=cli(['here','--goal',approval],'found',{goal});
  check(choices?.length===1&&choices[0].goal===goal&&choices[0].code===saved.code,'Ambiguous or wrong title');
  const {code}=choices[0];
  const opened=cli(['open',code,approval],'open');
  check(opened.here&&opened.note.goal===goal&&opened.revision===2&&opened.reports[0].revision===1&&
    opened.reports[0].evidence===summary.evidence,'The first report was not preserved');
  const both=['check',code,'--staged-report','--working'];
  cli(both,'refused',selection);
  cli([...both,approval],'refused',{...selection,files:[source]});
  cli([...both,approval],'refused',{...selection,revision:2});

  function scenario(staged,working,relation){
    check(git('diff','--cached','--name-only','-z','--').equals(Buffer.from(staged===buggy?'':source+'\0')),
      'Only the handler may be staged');
    const same=staged===fixed;
    direct(staged===working);
    compare(both,selection,{revision:1,state:same?'same_staged_bytes':'different_staged_bytes',
      versions:[{label:source,state:same?'same_bytes':'different_bytes'},{label:test,state:'same_bytes'}],
      working_report:[{label:source,state:relation},{label:test,state:'all_same'}]});
    run(index,staged);
    run(disk,working);
  }
  scenario(buggy,fixed,'working_only');
  stage();
  scenario(fixed,fixed,'all_same');
  write(later);
  scenario(fixed,later,'index_only');
  write(buggy);
  scenario(fixed,buggy,'index_only');
  write(later);
  stage();
  scenario(later,later,'index_and_working_only');
  write(buggy);
  scenario(later,buggy,'all_different');

  // A missing working file or missing index entry must not yield a partial match.
  rmSync(join(project,source));
  cli(['compare',approval],'refused',{files});
  cli([...both,approval],'refused',selection);
  write(later);
  git('rm','--quiet','--cached','--',source);
  compare(['compare'],{files},{state:'unverified'});
  compare(both,selection,{state:'unverified',revision:1,versions:files.map(label=>({label,state:'unverified'}))});
  check(index(test).equals(Buffer.from(tests))&&disk(test).equals(Buffer.from(tests)),'Test file changed');
  cli(['forget',code,approval],'forgotten');
  cli(['forget',decoy.code,approval],'forgotten');
  cli([...both,approval],'refused',selection);
  check(equal(readdirSync(config),['handoffs-v1'])&&equal(readdirSync(join(config,'handoffs-v1')),['.members.lock']),
    'Unexpected profile or retained data');
}

try{
  const root=realpathSync(mkdtempSync(join(tmpdir(),'pf-ticket-')));
  try{exercise(root)}finally{rmSync(root,{recursive:true,force:true,maxRetries:5,retryDelay:200})}
  console.log('PASS Ticket preview: 2/3 in the Git index, 3/3 on disk. Staging the handler fixed the preview.');
  console.log('PASS Ticket report: five file relationships verified. Incomplete selections gave no partial result.');
}catch(error){
  // Raw errors may include a local path, test body or private code.
  console.error(error instanceof Failure?error.message:'Could not run the isolated ticket preview checks.');
  process.exitCode=1;
}
