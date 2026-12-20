import { spawn,execFileSync } from 'node:child_process';
import {once} from 'node:events';
import {mkdtempSync,writeFileSync,readFileSync,rmSync,cpSync,existsSync} from 'node:fs';
import {tmpdir} from 'node:os';
import {join} from 'node:path';
import {createServer} from 'node:net';
import {createInterface} from 'node:readline';
import {setTimeout as pause} from 'node:timers/promises';
import {unstable_dev} from 'wrangler';
import {randomUUID} from 'node:crypto';

async function port() {
  const socket=createServer();
  socket.listen(0,'127.0.0.1');
  await once(socket,'listening');
  const value=socket.address().port;
  await new Promise(resolve=>socket.close(resolve));
  return value;
}
export function chrome() {
  return process.env.CHROME_PATH || ['/usr/bin/google-chrome','/usr/bin/chromium','/Applications/Google Chrome.app/Contents/MacOS/Google Chrome'].find(existsSync);
}
export async function pilot({relay=true,locked=true,repository}={}) {
  const path=mkdtempSync(join(tmpdir(),'pf-isolated-'));
  const children=[];
  let runtime;
  async function close(){
    if(runtime)await runtime.stop();
    for (const child of children.reverse()) {
      if (child.exitCode!==null || child.signalCode) continue;
      child.stdin.end();
      child.kill('SIGINT');
      await Promise.race([once(child,'close'),pause(1800,null,{ref:false})]);
      if (child.exitCode===null && !child.signalCode) child.kill('SIGKILL');
    }
    rmSync(path,{recursive:true,force:true});
  }
  try {
    const config=JSON.parse(readFileSync('wrangler.jsonc','utf8'));
    config.vars={};
    if(repository)config.vars.PUBLIC_REPOSITORY=repository;
    if (locked) config.vars.PILOT_ACCESS=randomUUID();
    if (relay) {
      const binary=join(path,process.platform==='win32'?'turnloop.exe':'turnloop');
      execFileSync('go',['build','-o',binary,'./cmd/turnloop'],{cwd:'client',stdio:'inherit'});
      const turn=spawn(binary,[],{stdio:['pipe','pipe','inherit']});
      children.push(turn);
      const lines=createInterface({input:turn.stdout});
      const [cfg]=await Promise.race([once(lines,'line'),pause(7000,[],{ref:false})]);
      if (!cfg || !JSON.parse(cfg)[0]?.urls[0].startsWith('turn:127.0.0.1:')) throw Error('Local-only TURN did not start');
      config.vars.LOCAL_TEST_ICE=cfg;
    }
    const addr=await port();
    const url='http://127.0.0.1:'+addr;
    cpSync('worker',join(path,'worker'),{recursive:true});
    cpSync('public',join(path,'public'),{recursive:true});
    writeFileSync(join(path,'wrangler.json'),JSON.stringify(config),{mode:0o600});
    runtime=await unstable_dev(join(path,'worker/index.mjs'),{
      config:join(path,'wrangler.json'),ip:'127.0.0.1',port:addr,inspectorPort:await port(),
      local:true,persist:false,inspect:false,logLevel:'error',envFiles:[],
      experimental:{disableExperimentalWarning:true}
    });
    const response=await fetch(url+'/api/config',{signal:AbortSignal.timeout(7000)});
    if(response.ok && (await response.json()).turn===relay)return {url,pass:config.vars.PILOT_ACCESS,close};
    throw Error('Wrangler test worker unavailable');
  } catch(e) {
    await close();
    throw e;
  }
}
