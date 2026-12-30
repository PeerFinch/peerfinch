// Exercise the installed Codex App Server without any model turn.
import assert from 'node:assert/strict';
import {spawn} from 'node:child_process';
import {createInterface} from 'node:readline';
import {once} from 'node:events';
import {setTimeout as pause} from 'node:timers/promises';

export async function codex(env,cwd,server='finch',{named=false}={}) {
  const p=spawn('codex',['app-server'],{env,cwd,stdio:['pipe','pipe','ignore']});
  const calls=new Map();
  let seq=0;
  const lines=createInterface({input:p.stdout});
  lines.on('line',line=>{
    const obj=JSON.parse(line);
    if(!calls.has(obj.id))return;
    const {ok,fail}=calls.get(obj.id);
    calls.delete(obj.id);
    if(obj.error)fail(Error(obj.error.message));
    else ok(obj.result);
  });
  function rpc(method,params,notify=false) {
    const id=notify?undefined:++seq;
    return new Promise((ok,fail)=>{
      if(!notify){
        calls.set(id,{ok,fail});
        setTimeout(()=>{if(calls.delete(id))fail(Error('Codex tool timeout'))},12000).unref();
      }
      p.stdin.write(JSON.stringify({method,params,id,jsonrpc:'2.0'})+'\n');
      if(notify)ok();
    });
  }
  try{
    await rpc('initialize',{clientInfo:{name:'finch-smoke',title:'Local smoke test',version:'0.1.0'},capabilities:{}});
    await rpc('initialized',{},true);
    const state=await rpc('mcpServerStatus/list',{});
    const tools=Object.keys(state.data.find(s=>s.name===server).tools);
    const expected=['alias','contacts','group','history','inbox','mailbox','send','task'];
    if(named)expected.push('find','follow_up','review','review_read','check');
    assert.deepEqual(tools.sort(),expected.map(x=>'peerfinch_'+x).sort());
    const {thread}=await rpc('thread/start',{ephemeral:true,approvalPolicy:'never',sandbox:'read-only'});
    return {
      async call(name,args={}){
        const o=await rpc('mcpServer/tool/call',{threadId:thread.id,server,tool:'peerfinch_'+name,arguments:args});
        assert(!o.isError);
        return o.structuredContent;
      },
      async close(){
        if(p.exitCode===null){
          const done=once(p,'close');
          p.stdin.end();
          await Promise.race([done,pause(2500,null,{ref:false})]);
          if(p.exitCode===null)p.kill();
        }
      }
    };
  }catch(e){p.kill();throw e}
}
