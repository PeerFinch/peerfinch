// Internal synthetic regression · 内部合成回归
// node --test tests/autosave.test.mjs  (Node only, no agents or PeerFinch)
import assert from 'node:assert/strict';
import test from 'node:test';
import {pathToFileURL} from 'node:url';

export const byName=(_workspace,file)=>file;
export const byPair=(workspace,file)=>JSON.stringify([workspace,file]);
export function makeAutosave(keyFor){
  return (store,clock=globalThis)=>{
    const pending=new Map();
    return (workspace,file,text)=>{
      const key=keyFor(workspace,file);
      clock.clearTimeout(pending.get(key));
      pending.set(key,clock.setTimeout(()=>{
        pending.delete(key);
        store(workspace,file,text);
      },60));
    };
  };
}
export function makeTabs(autosave){
  return (store,clock)=>{
    const save=autosave(store,clock);
    return (workspace,file)=>({edit:text=>save(workspace,file,text)});
  };
}

// All three edits arrive before the 60 ms timers fire. Flush them without sleeping.
export function simulate(key,secondFile='draft.md'){
  const writes=[],timers=new Set();
  const clock={
    setTimeout(fn,ms){assert.equal(ms,60);timers.add(fn);return fn},
    clearTimeout(fn){timers.delete(fn)}
  };
  const open=makeTabs(makeAutosave(key))((...row)=>writes.push(row),clock);
  const a=open('A','draft.md'),b=open('B',secondFile);
  a.edit('A1');
  a.edit('A2');
  b.edit('B1');
  assert.deepEqual(writes,[]);
  for(const save of timers)save();
  return writes;
}

// staged-review.mjs imports the same code to generate its two staged files.
if(import.meta.main ?? (process.argv[1] && import.meta.url===pathToFileURL(process.argv[1]).href)){
  function check(label,key,secondFile,expected){
    test(label,t=>{
      const writes=simulate(key,secondFile);
      t.diagnostic('A1 → A2 → B1  |  saved / 已保存  '+writes.map(row=>row[2]).join(' + '));
      assert.deepEqual(writes,expected);
    });
  }
  const a2=['A','draft.md','A2'],b1=['B','draft.md','B1'];
  check('Control · different names / 不同名',byName,'notes.md',[a2,['B','notes.md','B1']]);
  check('Before · same name / 同名，修复前',byName,'draft.md',[b1]);
  check('After · same name / 同名，修复后',byPair,'draft.md',[a2,b1]);

  // Follow the independent reviewer's test suggestion on the same timer.
  test('20 ms apart · one edit per workspace / 每个工作区改一次', t => {
    t.mock.timers.enable({apis:['setTimeout']});
    for (const key of [byName,byPair]) {
      const writes=[];
      const open=makeTabs(makeAutosave(key))((...row)=>writes.push(row));
      open('A','draft.md').edit('from A');
      t.mock.timers.tick(20);
      open('B','draft.md').edit('from B');
      assert.deepEqual(writes,[]);
      t.mock.timers.tick(60);
      const a=['A','draft.md','from A'], b=['B','draft.md','from B'];
      assert.deepEqual(writes,key===byName ? [b] : [a,b]);
      t.diagnostic((key===byName ? 'before' : 'after')+' · '+writes.map(w=>w[2]).join(' + '));
    }
  });
}
