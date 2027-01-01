import test from 'node:test';
import assert from 'node:assert/strict';
import {execFileSync} from 'node:child_process';
import {readFileSync,mkdtempSync,rmSync,mkdirSync,writeFileSync} from 'node:fs';
import {tmpdir} from 'node:os';
import {dirname,join} from 'node:path';

const dep=new URL('./previous-client.mjs',import.meta.url).href;
const check="import {checkPrevious} from "+JSON.stringify(dep)+";checkPrevious()";
const versions=['0.11.0','0.13.0','0.14.0'];
function fixture(t){
  const cwd=mkdtempSync(join(tmpdir(),'pf-source-'));
  t.after(()=>rmSync(cwd,{recursive:true,force:true}));
  return {
    write(name,body){
      const f=join(cwd,name);
      mkdirSync(dirname(f),{recursive:true});
      writeFileSync(f,body);
    },
    run:()=>execFileSync(process.execPath,['--input-type=module','-e',check],{
      cwd,stdio:'pipe',timeout:10000,env:{...process.env,GIT_CEILING_DIRECTORIES:cwd}
    })
  };
}
test('a source checkout reports every missing compatibility input before running tests',t=>{
  const f=fixture(t);
  assert.throws(f.run,e=>{
    for(const v of versions)assert(e.stderr.toString().includes('/v'+v+'/peerfinch-v'+v+'-source.zip'));
    return e.stderr.toString().includes('No download was attempted');
  });
  const script=readFileSync('scripts/check.mjs','utf8');
  assert(script.indexOf('checkPrevious();')>=0&&script.indexOf('checkPrevious();')<script.indexOf('run(process.execPath,'));
});
test('mismatched older sources are rejected before extraction or execution',t=>{
  const f=fixture(t);
  for(const v of versions){
    const name='docs/releases/v'+v+'.SHA256SUMS';
    f.write(name,readFileSync(name));
    f.write('.build/previous/peerfinch-v'+v+'-source.zip','truncated');
  }
  assert.throws(f.run,e=>(e.stderr.toString().match(/Unexpected checksum for/g)||[]).length===3);
});
