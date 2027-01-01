// Verify the local CLI's file labels using a fresh private login and checkout.
// A trusted Git and either an offline Go cache or PEERFINCH_BINARY are required.
import assert from 'node:assert/strict';
import {spawnSync,execFileSync} from 'node:child_process';
import {accessSync,constants,realpathSync,mkdirSync,mkdtempSync,readFileSync,rmSync,writeFileSync} from 'node:fs';
import {homedir,tmpdir} from 'node:os';
import {delimiter,dirname,isAbsolute,join,resolve} from 'node:path';
import {fileURLToPath} from 'node:url';

const guide=name=>readFileSync('public/'+name+'.md','utf8');
const format=guide('patch').match(/Request "([^"]+)" in approved text/)?.[1];
assert.equal(format,'File N of M (UTF-8 order)');
assert(guide('patch-review').includes('question requests "'+format+'"'));
const prefix=(n,m)=>format.replace(' N ',' '+n+' ').replace(' M ',' '+m+' ')+'.';
const sorted=paths=>[...paths].sort((a,b)=>Buffer.compare(Buffer.from(a),Buffer.from(b)));
function locate(paths,asked,result){
  if(!asked || result.state!=='answered')return;
  const matches=[...result.text.matchAll(/File ([1-4]) of ([2-4]) \(UTF-8 order\)\./g)];
  if(matches.length!==1 || matches[0].index!==0)return;
  const [,n,m]=matches[0];
  if(+m===paths.length && +n<=+m)return sorted(paths)[n-1];
}
const suffix=process.platform==='win32'?'.exe':'';
const gitDir=process.env.PATH.split(delimiter).find(dir=>{
  if(!isAbsolute(dir))return false;
  try{accessSync(join(dir,'git'+suffix),constants.X_OK);return true}catch{return false}
});
assert(gitDir,'This test needs a trusted Git installation');
const gitBin=realpathSync(join(gitDir,'git'+suffix));
const root=realpathSync(mkdtempSync(join(tmpdir(),'pf-file-order-')));
function directory(name){
  const dir=join(root,name);
  mkdirSync(dir,{mode:0o700});
  return dir;
}
const home=directory('login'),cwd=directory('sample project'),empty=directory('empty'),temp=directory('temp');
const bin=process.env.PEERFINCH_BINARY?resolve(process.env.PEERFINCH_BINARY):join(root,'client'+suffix);
const isolated=dir=>({HOME:dir,USERPROFILE:dir,APPDATA:dir,LOCALAPPDATA:dir,CODEX_HOME:dir,
  XDG_CONFIG_HOME:dir,XDG_DATA_HOME:dir,XDG_CACHE_HOME:dir,XDG_STATE_HOME:dir,TMPDIR:temp,TEMP:temp,TMP:temp,
  SYSTEMROOT:process.env.SYSTEMROOT,WINDIR:process.env.WINDIR,PATH:dirname(gitBin)});
function build(){
  const goPath=process.env.GOPATH?.split(delimiter)[0]||join(homedir(),'go');
  execFileSync('go',['build','-buildvcs=false','-mod=readonly','-o',bin,'.'],{
    cwd:fileURLToPath(new URL('../../client/',import.meta.url)),stdio:'inherit',windowsHide:true,
    env:{...isolated(directory('build')),PATH:process.env.PATH,GOROOT:process.env.GOROOT,
      GOCACHE:process.env.GOCACHE,GOMODCACHE:process.env.GOMODCACHE||join(goPath,'pkg','mod'),
      GOENV:'off',GOWORK:'off',GOTOOLCHAIN:'local',GOPROXY:'off',GONOPROXY:'none',GOSUMDB:'off',
      GOTELEMETRY:'off',CGO_ENABLED:'0'}});
}
try {
  if(!process.env.PEERFINCH_BINARY)build();
  const env={...isolated(home),
    GIT_CEILING_DIRECTORIES:root,GIT_CONFIG_NOSYSTEM:'1',GIT_CONFIG_GLOBAL:join(empty,'gitconfig'),
    GIT_ATTR_NOSYSTEM:'1',GIT_TERMINAL_PROMPT:'0',GIT_NO_LAZY_FETCH:'1',GIT_ALLOW_PROTOCOL:'',
    PEERFINCH_CONNECT:'disabled',PEERFINCH_SERVER:'disabled',PEERFINCH_ACCOUNT_ORIGIN:'disabled'};
  function run(exe,args,data,refuse=false){
    const r=spawnSync(exe,args,{cwd,env,encoding:'utf8',input:JSON.stringify(data)??'',timeout:30000});
    if(refuse){
      assert(r.status===1 && !r.stdout && r.stderr,'Expected refusal');
      return;
    }
    assert(r.status===0 && !r.stderr,'Local command failed');
    if(exe===bin)return JSON.parse(r.stdout);
  }
  const git=(...args)=>run(gitBin,['--literal-pathspecs','-c','core.fsmonitor=','-c','core.autocrlf=false','-c','core.hooksPath='+empty,...args]);
  const cli=(args,data,refuse)=>run(bin,[...args,'--approved'],data,refuse);
  const save=['handoff','save','--here','--patch'];
  const note={goal:'Check retries',context:'Two orders by one customer need distinct keys.',next:'Try a second order by the same customer.'};
  git('init','--quiet','--template='+empty);
  const all=['web/cart.ts','app/cart.ts','文/cart.ts','Z/cart.ts'];
  for(const file of all){
    mkdirSync(join(cwd,file.split('/')[0]));
    const key=file===all[0]?'customer':'id';
    writeFileSync(join(cwd,file),'export const retryKey = order => order.'+key+';\n');
  }
  git('add','--',...all);
  writeFileSync(join(cwd,all[0]),'export const retryKey = order => order.id;\n');

  // A legacy finding with no explicit order can never select one of two paths.
  {
    const files=all.slice(0,2);
    const {result_code,review_code}=cli(['patch','ask'],{files,text:'Which retry could fail?'});
    const {answer_code}=cli(['patch','read'],{files,review_code});
    cli(['patch','reply'],{files,answer_code,text:'The second file. Try two orders.',verdict:'block'});
    const old=cli(['patch','result'],{files,result_code});
    assert(old.state==='answered' && old.verdict==='block');
    assert.equal(locate(files,true,old),undefined);
    cli(['patch','forget'],{result_code});
    console.log('PASS an older reply still displays the risk without selecting a file');
  }

  // Deliberately different invitation, read and result argument orders.
  for(const count of [2,3,4]){
    const files=all.slice(0,count),text='Can a retry count twice? Please cite '+format+'.';
    const share=count===2;
    const start=cli(['patch','ask','--invite','en',...share?['--share-paths']:[]],{files,text});
    assert(start.state==='waiting');
    assert(share?start.invitation.includes(JSON.stringify(files)):!start.invitation.includes('cart.ts'));
    const review_code=start.invitation.match(/PFP-[0-9a-f]{32}/)?.[0];
    const request={result_code:start.result_code,files};
    const read=cli(['patch','read'],{review_code,files:[...files].reverse()});
    assert(read.state==='match' && read.text===text);
    assert.deepEqual(read.changes.map(c=>c.path),sorted(files));
    const index=read.changes.findIndex(c=>c.patch.includes('order.customer'));
    assert(index>0 && read.changes[index].path===all[0]);
    const labeled=cli(['patch','read','--file-numbers'],{review_code,files:[...files].reverse()});
    assert.equal(labeled.answer_code===read.answer_code,true);
    for(const [i,change] of labeled.changes.entries()){
      assert.equal(change.file_number,i+1);
      assert.equal(change.citation,prefix(i+1,count));
      assert.equal(change.path,read.changes[i].path);
    }
    const reply=labeled.changes[index].citation+' Line 1. Try two different orders for one customer.';
    const outcome=cli(['patch','reply'],{files,answer_code:read.answer_code,text:reply,verdict:'block'});
    assert.equal(outcome.state,'answered');
    const result=cli(['patch','result'],{...request,files:sorted(files)});
    assert(result.state==='answered' && result.verdict==='block' && result.text===reply);
    assert(!/cart\.ts|retryKey|order\.customer|PF[APR]-/.test(JSON.stringify(result)));
    assert(!result.cited_file);
    const pointed=cli(['patch','result','--file-numbers'],request);
    assert.deepEqual(pointed.cited_file,{number:index+1,count,path:all[0]});
    assert.equal(pointed.text,reply);
    assert.equal(locate(files,true,result),all[0]);
    assert.equal(locate(files,false,result),undefined);
    for(const bad of ['the second file','File 2 of 2.',prefix(0,count),prefix(4,2),prefix(1,5),
      prefix(1,count===2?3:2),reply+' '+reply,'quote '+reply]) {
      assert.equal(locate(files,true,{...result,text:bad}),undefined);
    }
    console.log('PASS',count,'matching basenames, reversed inputs, no path or code in finding, ambiguous replies left unlocated');
    if(count===4){
      assert.equal(cli(['handoff','here']).state,'empty');
      run(bin,save,{...request,...note},true);
      assert.equal(cli(['handoff','here']).state,'empty');
      const saved=cli(save,{...request,...note});
      assert(saved.state==='saved' && saved.has_patch_snapshot && saved.expires-saved.created===7*86400000);
      git('add','--',all[0]);
      const stale=cli(['patch','result'],request);
      assert.deepEqual(stale,{state:'changed'});
      assert.deepEqual(cli(['patch','result','--file-numbers'],request),stale);
      assert.equal(locate(files,true,stale),undefined);
      cli(save,{...request,...note},true);
      assert.equal(cli(['handoff','here']).choices.length,1);
      console.log('PASS no automatic note, approved save before restaging only, stale verdict withheld');
    }
    assert.equal(cli(['patch','forget'],{result_code:start.result_code}).state,'forgotten');
  }
} finally {
  rmSync(root,{recursive:true,force:true,maxRetries:5,retryDelay:200});
}
