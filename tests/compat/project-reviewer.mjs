// node --test tests/compat/project-reviewer.mjs (PEERFINCH_BINARY or an offline Go cache).
// Scripted chats have separate IDs and one disposable login. Only the reviewer's
// local host inbox is simulated. Each CLI command runs in a fresh process.
import assert from 'node:assert/strict';
import {execFile,execFileSync} from 'node:child_process';
import {randomUUID} from 'node:crypto';
import {once} from 'node:events';
import {mkdirSync,mkdtempSync,readdirSync,realpathSync,rmSync} from 'node:fs';
import {createServer} from 'node:net';
import {homedir,tmpdir} from 'node:os';
import {delimiter,join,resolve} from 'node:path';
import test from 'node:test';
import {setTimeout as pause} from 'node:timers/promises';
import {fileURLToPath} from 'node:url';
import {isDeepStrictEqual,promisify} from 'node:util';

const exec=promisify(execFile),windows=process.platform==='win32';
const same=(actual,expected,label)=>assert(isDeepStrictEqual(actual,expected),label);
class Refused extends Error {}
async function until(label,check){
  const end=Date.now()+20000;
  do{
    if(await check())return;
    await pause(80);
  }while(Date.now()<end);
  assert.fail('Timed out waiting for '+label);
}

test('A project remembers the original reviewing chat and checks each returning asker',async t=>{
  // macOS limits local socket names to 103 bytes including their directory.
  const base=realpathSync(tmpdir());
  const root=realpathSync(mkdtempSync(join(!windows&&Buffer.byteLength(base)>85?'/tmp':base,'pf-rev-')));
  function directory(name){
    const path=join(root,name);
    mkdirSync(path,{mode:0o700});
    return path;
  }
  const home=directory('login'),cwd=directory('sample project'),other=directory('other project');
  const temp=directory('temp'),empty=directory('empty');
  const bin=process.env.PEERFINCH_BINARY?resolve(process.env.PEERFINCH_BINARY):join(root,windows?'client.exe':'client');
  const isolated=dir=>({HOME:dir,USERPROFILE:dir,APPDATA:dir,LOCALAPPDATA:dir,CODEX_HOME:dir,
    XDG_CONFIG_HOME:dir,XDG_CACHE_HOME:dir,XDG_DATA_HOME:dir,XDG_STATE_HOME:dir,TMPDIR:temp,TEMP:temp,TMP:temp,
    SYSTEMROOT:process.env.SYSTEMROOT,WINDIR:process.env.WINDIR,PATH:empty});
  const agents=[],cues=[];
  let calls=0;
  const guard=createServer(socket=>{calls++;socket.destroy()});
  const servers=[guard];
  t.after(async()=>{
    try{
      const stopped=await Promise.allSettled(agents.map(async a=>{
        try{await a.run('alerts','off')}finally{await a.run('stop')}
      }));
      assert(stopped.every(r=>r.status==='fulfilled'),'Failed to stop a fixture listener or receiver');
    }finally{
      await Promise.all(servers.filter(s=>s.listening).map(s=>new Promise(done=>s.close(done))));
      rmSync(root,{recursive:true,force:true,maxRetries:5,retryDelay:200});
    }
    assert.equal(calls,0,'Unexpected call to a service or proxy');
  });
  if(!process.env.PEERFINCH_BINARY){
    const goPath=process.env.GOPATH?.split(delimiter)[0]||join(homedir(),'go');
    execFileSync('go',['build','-buildvcs=false','-mod=readonly','-o',bin,'.'],{
      cwd:fileURLToPath(new URL('../../client/',import.meta.url)),stdio:'inherit',windowsHide:true,
      env:{...isolated(directory('build')),PATH:process.env.PATH,GOROOT:process.env.GOROOT,
        GOCACHE:process.env.GOCACHE,GOMODCACHE:process.env.GOMODCACHE||join(goPath,'pkg','mod'),
        GOENV:'off',GOWORK:'off',GOTOOLCHAIN:'local',GOPROXY:'off',GONOPROXY:'none',GOSUMDB:'off',
        GOTELEMETRY:'off',CGO_ENABLED:'0'}});
  }
  guard.listen(0,'127.0.0.1');
  await once(guard,'listening');
  const local='http://127.0.0.1:'+guard.address().port;
  async function inbox(label){
    const path=windows?'\\\\.\\pipe\\pf-rev-'+randomUUID():join(root,label);
    const server=createServer(socket=>{
      let data='';
      socket.setEncoding('utf8').on('data',chunk=>{data+=chunk}).on('end',()=>cues.push({label,data}));
    });
    servers.push(server);
    server.listen(path);
    await once(server,'listening');
    return {CLAUDE_CODE_MESSAGING_SOCKET:path,CLAUDE_CODE_MESSAGING_TOKEN:'test-'+label};
  }
  function chat(name,host={}){
    const env={...isolated(home),CLAUDE_CODE_SESSION_ID:randomUUID(),...host,PEERFINCH_CONNECT:local,
      PEERFINCH_SERVER:local,PEERFINCH_ACCOUNT_ORIGIN:local,HTTP_PROXY:local,HTTPS_PROXY:local};
    async function cli(...args){
      const input=typeof args.at(-1)==='object'?JSON.stringify(args.pop()):undefined;
      const op=args[0]==='as'?args[2]:args[0];
      const call=exec(bin,args,{cwd:this.cwd,env,windowsHide:true,timeout:40000});
      let pipeError;
      call.child.stdin.on('error',e=>{pipeError=e});
      call.child.stdin.end(input);
      const r=await call.catch(e=>e);
      assert(!pipeError||r.code===1&&['EPIPE','ECONNRESET'].includes(pipeError.code),'Failed to pipe '+op);
      if(r instanceof Error){
        assert(r.code===1&&!r.stdout&&r.stderr.trim()&&!/PRIVATE_|pf-rev-|[0-9a-f]{32}|verifier|builder|tomorrow/i.test(r.stderr),
          'Unexpected failure or private diagnostic for '+op);
        throw new Refused(op+' refused');
      }
      assert(!r.stderr,'Unexpected diagnostic for '+op);
      try{return JSON.parse(r.stdout)}catch{assert.fail('Invalid receipt from '+op)}
    }
    return {name,cwd,cli,run(...args){return this.cli('as',name,...args)}};
  }
  async function joinChat(a,alias){
    assert(!(await a.cli('current')).name);
    agents.push(a);
    const joined=await a.cli('join',a.name,'--online','--here');
    assert(joined.name===a.name&&joined.endpoint_running);
    await a.run('alias','self',alias);
    const r=await a.cli('ready');
    assert(r.this_chat&&r.self===a.name&&r.self_alias===alias&&r.account_status==='signed_out');
  }
  const a=chat('builder'),b=chat('verifier',await inbox('b')),c=chat('tomorrow');
  const save=['reviewer','save','--approved'],show=['reviewer','show','--approved'],forget=['reviewer','forget','--approved'];
  const selection=({to,pair})=>({to,pair});
  const route=({state,self,peer,to,self_pin,peer_pin,pair})=>({state,self,peer,to,self_pin,peer_pin,pair});
  const ready=async x=>route(await x.cli('ready','--for','@'+b.name));
  async function lookup(x){
    const result=await x.cli(...show);
    assert.equal(result.matched_by,'project_choice');
    assert(!JSON.stringify(result).includes('PRIVATE_'),'Reviewer lookup disclosed previous mail');
    return route(result);
  }
  const deny=(a,...args)=>assert.rejects(a.cli(...args),Refused);
  const history=async(x,y,filter)=>(await x.run('history','@'+y.name,filter)).messages.map(m=>m.id);
  async function enable(reviewer,asker){
    const s=await reviewer.run('alerts','on','--from',asker.name,'--names','on','--preview','text');
    assert(s.active&&s.this_chat&&s.from===asker.name&&s.preview==='text'&&s.show_aliases);
  }
  async function round(x,verified,text,answer){
    const n=cues.length;
    await until('local link',async()=>(await x.cli('ready')).contacts.some(p=>p.name===b.name&&p.connection==='local'));
    same(await lookup(x),verified,'Reviewer changed before confirmation');
    async function respond(){
      await until('reviewer preview',async()=>cues[n]&&(await b.run('alerts','status')).notices===1);
      const {label,data}=cues[n];
      assert(label==='b'&&data.includes('test-b')&&data.includes('PeerFinch')&&!data.includes('PRIVATE_'));
      const page=await b.cli('alerts','read'),[item]=page.messages;
      assert(!page.more&&page.messages.length===1&&item.from===x.name&&item.text===text&&item.can_reply_once);
      return b.run('send','@'+x.name,{text:answer,reply_once:true,reply_to:item.reply_ref});
    }
    const results=await Promise.allSettled([
      x.run('ask',verified.to,'--approved',{text,pair:verified.pair,wait_for_reply:30}),respond()
    ]);
    for(const r of results)if(r.status==='rejected')throw r.reason;
    const [sent,reply]=results.map(r=>r.value);
    assert(sent.state==='delivered'&&sent.route==='local'&&sent.to===b.name&&sent.reply_wait.state==='received');
    const received=sent.reply_wait.reply;
    assert(reply.reply_to===sent.id&&received.id===reply.id&&received.from===b.name&&received.text===answer);
    return async()=>{
      for(const [from,to,id] of [[x,b,sent.id],[b,x,received.id]]){
        same(await history(from,to,'--outgoing'),[id],'Unexpected outgoing mail');
        same(await history(to,from,'--received'),[id],'Unexpected incoming mail');
      }
    };
  }

  await joinChat(a,'Developer');
  await joinChat(b,'Reviewer');
  await enable(b,a);
  const first=await ready(a),input=selection(first);
  assert(first.state==='ready'&&first.self===a.name&&first.peer===b.name&&first.to==='@'+b.name);
  assert(first.self_pin&&first.peer_pin&&first.pair);
  await deny(a,'reviewer','save',input);
  await deny(a,...save,{...input,text:'PRIVATE_not_a_question'});
  await deny(a,...show);
  same(await a.cli(...save,input),{state:'saved'},'Unexpected save receipt');
  await deny(a,'reviewer','show');
  await deny(a,'reviewer','forget');
  await deny({...a,cwd:other},...show);
  await deny({...a,cwd:other},...forget);
  await deny(c,...show);
  same(await history(a,b,'--outgoing'),[],'Saving a reviewer sent a message');
  const original=await round(a,first,'PRIVATE_How should a retry behave?','PRIVATE_Charge exactly once.');

  // A new asker has the same display name. Only B can change B's sender filter.
  await joinChat(c,'Developer');
  await deny(c,...show);
  await deny(c,...save,input);
  assert((await b.run('alerts','status')).from===a.name);
  await b.run('alerts','off');
  await deny(a,...show);
  await enable(b,c);
  const fresh=await lookup(c);
  same(fresh,await ready(c),'Lookup did not recheck the new pair');
  assert(fresh.state==='ready'&&fresh.self===c.name&&fresh.peer===b.name&&fresh.peer_pin===first.peer_pin&&
    fresh.self_pin!==first.self_pin&&fresh.pair!==first.pair);
  await deny(a,...show);
  await deny(c,...save,input);
  const probe={text:'PRIVATE_do_not_send',pair:first.pair,wait_for_reply:1};
  await assert.rejects(c.run('ask',fresh.to,'--approved',probe),Refused);
  await assert.rejects(c.run('ask',fresh.to,{...probe,pair:fresh.pair}),Refused);
  same(await history(c,b,'--outgoing'),[],'A lookup or old confirmation sent a message');
  const next=await round(c,fresh,'PRIVATE_Which key should a retry use?','PRIVATE_Reuse the order key.');

  // Same B profile and key in a different chat is a valid ordinary pair only.
  await b.run('alerts','off');
  const replacement=chat(b.name,await inbox('d'));
  await enable(replacement,c);
  const changed=await ready(c);
  assert(changed.state==='ready'&&changed.peer_pin===fresh.peer_pin&&changed.pair!==fresh.pair);
  await deny(c,...show);
  await deny(c,...save,selection(changed));
  await replacement.run('alerts','off');
  assert(!(await b.run('stop')).endpoint_running);
  await deny(c,...show);
  same(await c.cli(...forget),{state:'forgotten'},'Offline removal failed');
  await deny(c,...forget);
  assert(!(await b.cli('current')).endpoint_running);
  await b.run('start');
  await enable(b,c);
  same(await ready(c),fresh,'Forgetting affected the original pair');
  await deny(c,...show);
  await original();
  await next();
  for(const [from,to] of [[a,c],[c,a]])same(await history(from,to,'--outgoing'),[],'Unexpected mail between askers');
  assert.equal(cues.length,2,'Unexpected host activity');
  for(const dir of [cwd,other])same(readdirSync(dir),[],'A project was modified');
});
