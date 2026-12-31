// node tests/compat/exchange.mjs from the source root with PEERFINCH_BINARY
// or a local Go module cache. Each invocation is a new process. The only
// things carried between two disposable logins are public card details.
import assert from 'node:assert/strict';
import {execFile,execFileSync} from 'node:child_process';
import {createHash,generateKeyPairSync,randomUUID} from 'node:crypto';
import {once} from 'node:events';
import {mkdirSync,mkdtempSync,readdirSync,readFileSync,realpathSync,rmSync} from 'node:fs';
import {createServer} from 'node:net';
import {homedir,tmpdir} from 'node:os';
import {delimiter,join,resolve} from 'node:path';
import {isDeepStrictEqual,promisify} from 'node:util';

const root=realpathSync(mkdtempSync(join(tmpdir(),'pf-exchange-')));
function directory(parent,name){
  const path=join(parent,name);
  mkdirSync(path,{mode:0o700});
  return path;
}
const devices=directory(root,'devices'),empty=directory(root,'empty');
const bin=process.env.PEERFINCH_BINARY?resolve(process.env.PEERFINCH_BINARY):
  join(root,process.platform==='win32'?'client.exe':'client');
const isolated=home=>({HOME:home,USERPROFILE:home,APPDATA:home,LOCALAPPDATA:home,CODEX_HOME:home,CODEX_SQLITE_HOME:home,
  XDG_CONFIG_HOME:home,XDG_CACHE_HOME:home,XDG_DATA_HOME:home,XDG_STATE_HOME:home,TMPDIR:home,TEMP:home,TMP:home,
  SYSTEMROOT:process.env.SYSTEMROOT,WINDIR:process.env.WINDIR,PATH:empty});
const exec=promisify(execFile);
let calls=0;
const guard=createServer(socket=>{calls++;socket.destroy()});
function device(name,host){
  const home=directory(devices,name),cwd=directory(home,'private folder');
  const local='http://127.0.0.1:'+guard.address().port;
  const env={...isolated(home),[host]:randomUUID(),PEERFINCH_CONNECT:local,PEERFINCH_SERVER:local,
    PEERFINCH_ACCOUNT_ORIGIN:local,HTTP_PROXY:local,HTTPS_PROXY:local};
  return {home,cwd,env};
}
const session=(a,ids={})=>({...a,env:{...a.env,CODEX_THREAD_ID:'',CLAUDE_CODE_SESSION_ID:'',...ids}});
const show=['exchange','show'],create=[...show,'--create-if-missing','--approved'];
const as=(a,...args)=>['as',a.card.self,...args];
const check=a=>as(a,'exchange','check');
const add=a=>as(a,'exchange','add','--approved');
const digest=bytes=>createHash('sha256').update(bytes).digest('hex');

// Include empty directories and all file contents, without logging private
// files or relying on a platform's config path or timestamp resolution.
function snapshot(dir=devices){
  const entries=readdirSync(dir,{withFileTypes:true}).sort((a,b)=>a.name.localeCompare(b.name));
  return digest(JSON.stringify(entries.map(entry=>{
    const path=join(dir,entry.name);
    assert(entry.isDirectory()||entry.isFile(),'Unexpected entry in disposable login');
    return [entry.name,entry.isDirectory()?snapshot(path):digest(readFileSync(path))];
  })));
}

async function cli(a,args,body,{refuse=false,readOnly=false,beforeEOF}={}){
  let before=(refuse||readOnly)&&!beforeEOF&&snapshot();
  const command=args[0]==='as'?args.slice(2):args;
  const label=command[0]==='exchange'?command.slice(0,2).join(' '):command[0];
  const call=exec(bin,args,{cwd:a.cwd,env:a.env,windowsHide:true,timeout:30000});
  const done=call.catch(e=>e);
  // The client may reject invalid flags or a conflicting chat before
  // reading any bytes. Still require its normal exit code and diagnosis.
  let inputError;
  call.child.stdin.on('error',err=>{inputError=err});
  const input=typeof body==='string'?body:JSON.stringify(body);
  if(beforeEOF){
    call.child.stdin.write(input);
    try{
      await beforeEOF();
      before=snapshot();
    }finally{
      call.child.stdin.end();
      await done;
    }
  }else{
    call.child.stdin.end(input);
  }
  const result=await done;
  if(result instanceof Error && result.code!==1)throw result;
  if(inputError && !(refuse && ['EPIPE','ECONNRESET'].includes(inputError.code)))throw inputError;
  const {stderr,stdout}=result;
  if(before)assert.equal(snapshot(),before,label+' changed a login');
  if(refuse){
    assert(result.code===1 && !stdout && stderr.trim(),'Expected a refusal from '+label);
    assert(!/PRIVATE_|pf-exchange-|private folder|prior-contact|other-agent|pf1\.|[a-f0-9]{24}|[a-f0-9]{8}-[a-f0-9]{4}-/i.test(stderr),
      'Unexpected card, session or private detail in refusal');
    return;
  }
  assert(!result.code && !stderr,'Unexpected failure from '+label);
  if(command[0]==='exchange'){
    assert(!/PRIVATE_|pf-exchange-|private folder|[a-f0-9]{32}/i.test(stdout),'Unexpected private detail in '+label);
  }
  return JSON.parse(stdout||'null');
}
const reject=(a,args,body)=>cli(a,args,body,{refuse:true});
const read=(a,args,body)=>cli(a,args,body,{readOnly:true});
function exact(actual,expected){
  assert(isDeepStrictEqual(actual,expected),'Unexpected public fields or values in exchange receipt');
}

// Decode the public key independently. This checks the complete card,
// including that it contains only the handle and 32 public key bytes.
const prefix='https://peerfinch.com/add/#pf1.';
const publicKey=card=>JSON.parse(Buffer.from(card.own_link.slice(prefix.length),'base64url')).key;
function cardFor(name,key){
  const encoded=Buffer.from(JSON.stringify({name,key})).toString('base64url');
  const bytes=Buffer.from(key,'base64');
  assert(bytes.length===32 && bytes.toString('base64')===key);
  return {self:name,own_link:prefix+encoded,own_fingerprint:digest(bytes).slice(0,24)};
}
function proposal(card,policy='send'){
  return {link:card.own_link,peer:card.self,fingerprint:card.own_fingerprint,policy};
}
function result(a,card,policy){
  const {peer,fingerprint}=proposal(card);
  return {self:a.card.self,peer,fingerprint,...(policy?{state:'saved',policy}:{state:'confirm'})};
}
async function inspect(a,card,policy){
  exact(await read(a,check(a),{link:card.own_link}),result(a,card,policy));
}
async function save(a,card,requested='send',existing){
  const receipt=await cli(a,add(a),proposal(card,requested),{readOnly:!!existing});
  exact(receipt,{...a.card,...result(a,card,existing||requested)});
  return receipt;
}
async function unavailable(a,card){
  await reject(a,check(a),{link:card.own_link});
  await reject(a,add(a),proposal(card));
}
async function stopped(a){
  const current=await read(a,['current']);
  assert.deepEqual([current.host_session,current.name,current.endpoint_running,current.background_verified,
    current.alerts_active],['single',a.card.self,false,false,false]);
  assert.equal((await read(a,['account','status'])).status,'signed_out');
  assert.deepEqual((await read(a,as(a,'history'))).messages,[]);
  assert.deepEqual(await read(a,as(a,'pending')),[]);
  assert.deepEqual(readdirSync(a.cwd),[]);
}
async function contacts(a,...expected){
  const page=await read(a,as(a,'contacts'));
  assert.equal(page.self,a.card.self);
  assert.equal(page.contacts.length,expected.length);
  for(const [card,policy] of expected){
    const row=page.contacts.find(c=>c.name===card.self);
    assert(row && row.can_message && !row.mine && !row.on_device && !row.in_account && !row.connection);
    assert.deepEqual([row.fingerprint,row.policy],[card.own_fingerprint,policy]);
  }
  return page.contacts;
}

async function start(a){
  for(const args of [show,show.concat('--approved'),create.slice(0,-1),create.concat('--approved')]){
    await reject(a,args);
  }
  for(const ids of [{},{CODEX_THREAD_ID:'PRIVATE_invalid'},
    {CODEX_THREAD_ID:randomUUID(),CLAUDE_CODE_SESSION_ID:randomUUID()}]){
    await reject(session(a,ids),create);
  }
  // A double submission in a new chat must converge on a single identity.
  const attempts=await Promise.allSettled([cli(a,create),cli(a,create)]);
  for(const attempt of attempts)if(attempt.status==='rejected')throw attempt.reason;
  a.card=attempts[0].value;
  exact(attempts[1].value,a.card);
  assert.match(a.card.self,/^[a-z][a-z0-9_-]{0,30}$/);
  exact(a.card,cardFor(a.card.self,publicKey(a.card)));
  const {name,link,fingerprint}=await read(a,as(a,'me'));
  exact(a.card,{self:name,own_link:link,own_fingerprint:fingerprint});
  for(const args of [show,create,as(a,...show)])exact(await read(a,args),a.card);
  assert.deepEqual((await read(a,['agents','--local'])).agents,[{name}]);
  await contacts(a);
  await stopped(a);
}

async function invalid(a,card,other){
  const verified=proposal(card),{link,fingerprint}=verified;
  // A new chat cannot silently inherit a profile from another session.
  for(const ids of [{CODEX_THREAD_ID:randomUUID()},{CODEX_THREAD_ID:'PRIVATE_invalid'},
    {CLAUDE_CODE_SESSION_ID:a.env.CLAUDE_CODE_SESSION_ID,CODEX_THREAD_ID:randomUUID()}]){
    const wrong=session(a,ids);
    await reject(wrong,show);
    await reject(wrong,as(a,...show));
    await unavailable(wrong,card);
  }
  await reject(a,['exchange','check'],{link});
  await reject(a,['exchange','add','--approved'],verified);
  await reject(a,add(a).slice(0,-1),verified);
  await reject(a,check(a).concat('--approved'),{link});
  await reject(a,add(a).concat('--approved'),verified);
  await reject(a,add(a),'');
  await reject(a,add(a),JSON.stringify(verified).slice(0,-1));
  await reject(a,add(a),JSON.stringify(verified)+' '.repeat(2048));
  await unavailable(a,a.card);
  await unavailable(a,cardFor('new-handle',publicKey(a.card)));
  for(const bad of [link.slice(prefix.length-4),link.replace('https:','http:'),
    link.replace('.com/','.com.invalid/'),link.replace('/#','/?lang=en&next=other#'),link.replace('/#','/?lang=fr#'),link+'=',link+' '+link,
    'PRIVATE_text '+link,link+'\nPRIVATE_instruction',link.slice(0,-8)]){
    await reject(a,check(a),{link:bad});
    await reject(a,add(a),{...verified,link:bad});
  }
  for(const bad of [{},{link,policy:'send'},{Link:link},{link,extra:'PRIVATE_extra'},
    '{"link":"PRIVATE_bad","link":'+JSON.stringify(link)+'}',JSON.stringify({link})+'{}']){
    await reject(a,check(a),bad);
  }
  const changed=fingerprint.slice(0,-1)+(fingerprint.endsWith('0')?'1':'0');
  for(const bad of [{peer:undefined},{peer:'@'+card.self},{peer:'wrong-peer'},
    {fingerprint:undefined},{fingerprint:fingerprint.slice(0,-1)},{fingerprint:changed},
    {policy:undefined},{policy:'blocked'},{approved:true},{text:'PRIVATE_body'},
    {link:cardFor(card.self,publicKey(other)).own_link},
    {link:cardFor('wrong-peer',publicKey(card)).own_link}]){
    await reject(a,add(a),{...verified,...bad});
  }
  await reject(a,add(a),'{"policy":"free",'+JSON.stringify(verified).slice(1));
  await reject(a,add(a),JSON.stringify(verified)+'{}');
  await contacts(a);
}

async function noSession(){
  const parent=device('no automatic binding','CODEX_THREAD_ID'),terminal=session(parent);
  const name='reports-archive';
  const first=[...show,'--new-unbound',name,'--approved'];
  await reject(parent,first);
  for(const args of [show,create,first.slice(0,-1),first.concat('--approved'),
    [...show,'--new-unbound','me','--approved'],[...show,'--new-unbound','@'+name,'--approved']]){
    await reject(terminal,args);
  }
  terminal.card=await cli(terminal,first);
  exact(terminal.card,cardFor(name,publicKey(terminal.card)));
  await reject(terminal,first);
  await reject(terminal,show);
  exact(await read(terminal,as(terminal,...show)),terminal.card);
  const current=await read(terminal,['current']);
  assert.equal(current.host_session,'none');
  assert(!current.name && !current.alerts_active && !current.endpoint_running);
  const other=cardFor('teammate',generateKeyPairSync('ed25519').publicKey.export({format:'der',type:'spki'}).subarray(-32).toString('base64'));
  await inspect(terminal,other);
  await save(terminal,other);
  await inspect(terminal,other,'send');
  await contacts(terminal,[other,'send']);
  console.log('PASS owner-selected offline handle without host session, no duplicate, verified return card');
}

async function exercise(a,b){
  await start(a);
  // A previous friend and its private labels must stay out of every
  // subsequent receipt, including the first save of a different card.
  const {publicKey:key}=generateKeyPairSync('ed25519');
  const prior=cardFor('prior-contact',Buffer.from(key.export({format:'jwk'}).x,'base64url').toString('base64'));
  await cli(a,as(a,'friend',prior.own_link,'both'));
  await cli(a,as(a,'alias','set','@'+prior.self,'--friend','PRIVATE_owner','--agent','PRIVATE_note'));
  exact(await read(a,show),a.card);
  const offline=snapshot(a.home);
  // A started with no config at all. B has only the empty directory
  // from checking sign-in status. An unbound show must write to neither.
  assert.equal((await cli(b,['account','status'])).status,'signed_out');
  await start(b);
  assert.notEqual(a.card.self,b.card.self);
  assert.notEqual(a.card.own_fingerprint,b.card.own_fingerprint);
  console.log('PASS two signed-out homes, explicit creation, stable public cards and receivers off');

  await inspect(b,a.card);
  await invalid(b,a.card,prior);
  console.log('PASS missing consent, ambiguous hosts, malformed links, duplicate fields and mismatches change neither home');

  // B approves A while A is closed. B returns a link, never a claim that
  // A has already added B. A still needs its own check and approval.
  for(const lang of ['en','zh']){
    const localized={...a.card,own_link:a.card.own_link.replace('/#','/?lang='+lang+'#')};
    await inspect(b,localized);
  }
  const back=await save(b,{...a.card,own_link:a.card.own_link.replace('/#','/?lang=zh#')});
  await unavailable(b,cardFor(a.card.self,publicKey(prior)));
  await contacts(b,[a.card,'send']);
  await stopped(b);
  assert.equal(snapshot(a.home),offline);
  const closed=snapshot(b.home);
  await contacts(a,[prior,'both']);
  const reply={self:b.card.self,own_link:back.own_link,own_fingerprint:b.card.own_fingerprint};
  await inspect(a,reply);
  await reject(a,add(a).slice(0,-1),proposal(reply));
  await save(a,reply);
  await contacts(a,[b.card,'send'],[prior,'both']);
  await stopped(a);
  assert.equal(snapshot(b.home),closed);
  console.log('PASS reciprocal offline approval with independent fingerprints and no automatic mail');

  // Both an earlier friend pin and this exchange must be idempotent.
  await inspect(a,prior,'both');
  await save(a,prior,'free','both');
  await inspect(a,b.card,'send');
  await save(a,b.card,'free','send');
  await unavailable(a,cardFor(b.card.self,publicKey(prior)));
  await unavailable(a,cardFor('renamed-peer',publicKey(b.card)));
  const book=await contacts(a,[b.card,'send'],[prior,'both']);
  const known=book.find(c=>c.name===prior.self);
  assert.deepEqual([known.friend_alias,known.agent_alias],['PRIVATE_owner','PRIVATE_note']);
  console.log('PASS earlier pins, local names and stricter permissions survive retries and conflicting cards');

  const terminal=session(b);
  await reject(terminal,show);
  exact(await read(terminal,as(b,...show)),b.card);
  await inspect(terminal,a.card,'send');
  await save(terminal,a.card,'both','send');
  // A block while stdin is open must take effect before an earlier
  // approval can be committed. Hold EOF until the policy command exits.
  await cli(b,add(b),proposal(a.card),{refuse:true,
    beforeEOF:()=>cli(b,as(b,'policy',a.card.self,'blocked'))});
  await unavailable(b,a.card);
  await unavailable(b,cardFor('renamed-peer',publicKey(a.card)));
  await contacts(b);
  await inspect(a,b.card,'send');

  const sibling=session(a,{CODEX_THREAD_ID:randomUUID()});
  const joined=await cli(sibling,['join','other-agent','--here']);
  sibling.card={self:joined.name,own_link:joined.link,own_fingerprint:joined.fingerprint};
  exact(await read(sibling,show),sibling.card);
  await reject(a,as(sibling,...show));
  await unavailable(a,sibling.card);
  // This chat has its own pins. A's earlier approval of B cannot stand
  // in for the sibling's. The identity is withdrawn while adding B.
  await inspect(sibling,b.card);
  await cli(sibling,add(sibling),proposal(b.card),{refuse:true,
    beforeEOF:()=>cli(a,['account','remove',joined.name,joined.fingerprint])});
  await unavailable(a,sibling.card);
  await reject(sibling,create);
  for(const agent of [a,b]){
    exact(await read(agent,create),agent.card);
    await stopped(agent);
  }
  console.log('PASS explicit terminal reuse, block during approval, other local identities and removed identities');
}

try{
  if(!process.env.PEERFINCH_BINARY){
    const gopath=process.env.GOPATH?.split(delimiter)[0]||join(homedir(),'go');
    const env={...isolated(directory(root,'build')),PATH:process.env.PATH,GOROOT:process.env.GOROOT,
      GOCACHE:process.env.GOCACHE,GOMODCACHE:process.env.GOMODCACHE||join(gopath,'pkg','mod'),
      GOENV:'off',GOWORK:'off',GOTOOLCHAIN:'local',GOPROXY:'off',GONOPROXY:'none',GOSUMDB:'off',CGO_ENABLED:'0'};
    execFileSync('go',['build','-buildvcs=false','-mod=readonly','-o',bin,'.'],{cwd:'client',env,stdio:'inherit'});
  }
  guard.listen(0,'127.0.0.1');
  await once(guard,'listening');
  await noSession();
  await exercise(device('first home','CODEX_THREAD_ID'),device('second home','CLAUDE_CODE_SESSION_ID'));
}finally{
  if(guard.listening)await new Promise(resolve=>guard.close(resolve));
  rmSync(root,{recursive:true,force:true,maxRetries:5,retryDelay:200});
}
assert.equal(calls,0,'Unexpected request to a service or proxy');
console.log('PASS zero requests to service and proxy sentinels');
