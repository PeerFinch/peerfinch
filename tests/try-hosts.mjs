// Optional Linux integration. Use only fresh homes, no model session or credentials.
// Pass a local release binary as the first argument, or build the working tree.
import assert from 'node:assert/strict';
import {execFileSync} from 'node:child_process';
import {chmodSync,copyFileSync,mkdtempSync,mkdirSync,readFileSync,rmSync,writeFileSync} from 'node:fs';
import {createHash} from 'node:crypto';
import {tmpdir} from 'node:os';
import {join} from 'node:path';
import {setTimeout as pause} from 'node:timers/promises';
import {codex} from './compat/codex.mjs';

const root=mkdtempSync(join(tmpdir(),'peerfinch trial '));
const bin=join(root,'peerfinch'), cwd=join(root,'project'), home=join(root,'home');
const cfg=join(root,'codex'), claude=join(root,'claude'), name='peerfinch-try';
const env={HOME:home,CODEX_HOME:cfg,CLAUDE_CONFIG_DIR:claude,PATH:process.env.PATH,
  XDG_CONFIG_HOME:home,XDG_DATA_HOME:home,XDG_CACHE_HOME:home,TMPDIR:join(root,'tmp'),LANG:'C.UTF-8',
  DISABLE_TELEMETRY:'1',CODEX_DISABLE_UPDATE_CHECK:'1',CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC:'1',
  DISABLE_AUTOUPDATER:'1',NO_COLOR:'1'};
const run=(command,...args)=>execFileSync(command,args,{cwd,env,encoding:'utf8',timeout:30000}).trim();
let host;
try {
  for(const dir of [cwd,home,cfg,claude,env.TMPDIR])mkdirSync(dir);
  if(process.argv[2])copyFileSync(process.argv[2],bin);
  else execFileSync('go',['build','-o',bin,'.'],{cwd:'client',stdio:'inherit'});
  chmodSync(bin,0o700);
  const decoy=join(cwd,'build.txt');
  writeFileSync(decoy,'unrelated local project data');
  const sample='PeerFinch local sample build\n';
  const receipt=JSON.parse(run(bin,'try'));
  assert.match(receipt.id,/^[0-9a-f]{32}$/);
  assert.deepEqual(receipt,{mode:'local-test',from:'demo-lin',to:'demo-wang',id:receipt.id,state:'delivered',file:'build.txt',bytes:Buffer.byteLength(sample),bytes_verified:true});
  console.log('✓ PeerFinch '+run(bin,'version')+' verified the built-in sample before host setup');

  console.log(run('claude','--version'));
  run('claude','mcp','add','--transport','stdio','--scope','local',name,'--',bin,'try','mcp');
  const status=run('claude','mcp','get',name);
  assert.match(status,/\bConnected\b/i);
  assert(status.includes(bin)&&status.includes('try mcp'));
  run('claude','mcp','remove','--scope','local',name);
  console.log('✓ Claude Code registered a local server, connected, and removed it');

  console.log(run('codex','--version'));
  run('codex','mcp','add',name,'--',bin,'try','mcp');
  const detail=run('codex','mcp','get',name);
  assert(detail.includes(bin)&&detail.includes('try mcp'));
  host=await codex(env,cwd,name);
  const contacts=await host.call('contacts');
  assert.deepEqual(contacts,{self:'demo-lin',contacts:[{name:'demo-wang',policy:'free'}]});
  const {messages}=await host.call('inbox');
  assert.equal(messages.length,1);
  assert.equal(messages[0].from,'demo-wang');
  assert.equal(messages[0].state,'received');
  assert(messages[0].source_notice);
  const sent=await host.call('send',{to:'demo-wang',text:'Test build ready.',files:['build.txt']});
  assert.equal(sent.state,'queued');
  assert.notEqual(sent.id,receipt.id);
  let delivered;
  for(let i=0;i<60&&!delivered;i++){
    const history=await host.call('history',{peer:'demo-wang'});
    const outgoing=history.messages.filter(m=>m.from==='demo-lin');
    assert.equal(outgoing.length,1);
    delivered=outgoing.find(m=>m.id===sent.id&&m.state==='delivered');
    if(!delivered)await pause(150);
  }
  assert(delivered);
  assert.equal(delivered.files[0].name,'build.txt');
  assert.equal(delivered.files[0].sha256,createHash('sha256').update(sample).digest('hex'));
  console.log('✓ Codex found one contact, read the greeting, sent once and matched the file receipt');
  await host.close();host=undefined;
  host=await codex(env,cwd,name);
  const fresh=await host.call('history',{peer:'demo-wang'});
  assert.equal(fresh.messages.length,1);
  assert.notEqual(fresh.messages[0].id,messages[0].id);
  await host.close();host=undefined;
  run('codex','mcp','remove',name);
  assert.equal(readFileSync(decoy,'utf8'),'unrelated local project data');
  console.log('✓ Fresh history on reconnect, project file unchanged, trial server removed');
} finally {
  await host?.close();
  rmSync(root,{force:true,recursive:true});
}
