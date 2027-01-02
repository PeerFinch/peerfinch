import assert from 'node:assert/strict';
import {readFileSync} from 'node:fs';
import test from 'node:test';

const read = path => readFileSync(new URL('../'+path, import.meta.url), 'utf8').replaceAll('\r\n','\n');
const link = 'https://peerfinch.com/patch-revisit.md';
const skill = 'client/plugins/peerfinch/skills/peerfinch/';

test('Staged review offers a fresh check after restaging in the same chat or from a saved risk', () => {
  for (const name of ['patch-revisit','patch-tomorrow','patch-helper']) {
    const body = read('public/'+name+'.md');
    assert.equal(body, read(skill+'references/'+name+'.md'));
    assert(Buffer.byteLength(body.replaceAll('\n','\r\n'))<=2048,name);
    if(name!=='patch-revisit') assert(body.includes('guide patch-revisit'),name);
  }
  const guide = read('public/patch-revisit.md');
  for(const term of ['stable chat IDs','24h','7 days','note_code','result_code','Never a branch receipt',
    'JSON stdin','File N of M (UTF-8 order)','unchanged','Only waiting','No retries','one fresh task',
    'P patch revisit --helper en --share-paths --approved','P guide patch-helper steps 2–3']) assert(guide.includes(term),term);
  assert.doesNotMatch(guide,/PF[APHFR]-[0-9a-f]{32}|--nearby|patch recheck|patch reply|join --online/);
  const docs = read('docs/github-staged.md');
  assert.match(docs,/I restaged.*fresh subagent.*No new review starts.*seven days/);
  assert.match(docs,/我重新暂存了.*新开一个子 Agent.*不会再发起复核.*七天/);
});

test('The offline and online paths reach one guide each', () => {
  for (const f of ['public/start.md','public/llms.txt','public/sitemap.xml',skill+'SKILL.md']) {
    assert(read(f).includes(link),f);
  }
  const urls=[...read('public/sitemap.xml').matchAll(/<loc>([^<]+)<\/loc>/g)].map(x=>x[1]);
  assert.equal(new Set(urls).size,urls.length,'duplicate sitemap entries');
  assert(urls.includes(link));
  assert(urls.includes('https://peerfinch.com/branch-worker.md'));
  assert(read('public/_headers').includes('/patch-*.md\n  Content-Type: text/markdown; charset=utf-8'));
});
