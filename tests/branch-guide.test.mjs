import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import test from 'node:test';

const read = f => readFileSync(new URL('../' + f, import.meta.url), 'utf8').replaceAll('\r\n','\n');
const guide = read('docs/branch.md');
const entry = read('docs/branch-agent.md');
const url = 'https://raw.githubusercontent.com/PeerFinch/peerfinch/main/docs/branch-agent.md';

test('A committed review keeps the same approved task in each language from GitHub or the site', () => {
  for(const [lang,part] of [['guide',0], ['zh',1]]) {
    const section = guide.split('## 中文')[part];
    const [before, prompt] = section.split('\x60\x60\x60text\n');
    assert(Buffer.byteLength(before) < 560);
    const lines = prompt.split('\n\x60\x60\x60')[0].split('\n');
    assert.equal(lines.length,2);
    const published = read('public/'+lang+'/review-staged-changes/index.html');
    const official = published.split('id="ask-branch">')[1].split('\n')[0];
    assert.equal(lines[0],official);
    assert.equal(lines[1],url);
    for (const text of [section,published]) {
      assert.match(text, part ? /先检查.*不会先安装[\s\S]*另一款工具.*改用两个对话.*私下.*查复核结果/ :
        /checks for a private subagent first.*before installing[\s\S]*another app.*Use two chats instead.*privately.*ask here for the review/);
    }
    assert(official.includes('refs/heads/main') && official.includes('1–4'));
    assert.match(section,part ? /本地.*落后.*6 件.*2 箱.*12 件.*旧结论.*24 小时/s : /local.*behind.*Six items.*two.*12 items.*old verdict.*24 hours/s);
    assert(section.includes('](../tests/compat/branch-review.mjs)'));
    const link = 'branch.md'+(part?'#中文':'');
    assert(read(part?'README.zh-CN.md':'README.md').includes('](docs/'+link+')'));
    assert(read('docs/github-staged.md').split('## 中文')[part].slice(0,180).includes(']('+link+')'));
  }
});

test('A branch reviewer can start on GitHub alone with one pinned release and verified local guides', () => {
  assert(Buffer.byteLength(entry.replaceAll('\n','\r\n')) <= 2048);
  assert(entry.includes('https://api.github.com/repos/PeerFinch/peerfinch/releases/latest'));
  assert.match(entry,/≥ v0\.60\.0.*draft=false.*prerelease=false.*releases\/tag\/TAG/);
  for(const path of ['branch','patch-install','installed']) assert(entry.includes(path+'.md'));
  for(const part of ['refs/tags/TAG/public/GUIDE','unsigned install','/releases/download/TAG/FILE',
      'SHA-256 against patch-install.md and SHA256SUMS','verify final executable size and SHA-256',
      'P guide branch','P guide branch-worker','P branch result','same selection and base','No fetch'])
    assert(entry.includes(part),part);
  assert(!entry.includes('https://peerfinch.com'));
  assert.match(entry,/--invite only on explicit request.*first check support.*without parent history.*stop and offer two chats[\s\S]+Manual.*pass privately/);
  assert.match(read('public/branch.md'),/check native isolation.*two chats explicitly requested.*stop before install/);
  for(const name of ['branch','branch-worker']) {
    assert.equal(read('public/'+name+'.md'),read('client/plugins/peerfinch/skills/peerfinch/references/'+name+'.md'));
    assert(read('public/_headers').includes('\n/'+name+'.md\n  Content-Type: text/markdown'));
  }
  const worker = read('public/branch-worker.md');
  assert.match(worker,/--file-numbers before --approved on read only.*Omit --file-numbers on reply.*state=match/s);
  assert.match(worker,/Use just one citation.*state=answered confirms storage/s);
  assert(read('public/patch-install.md').includes('Branch requires v0.60+'));
  for(const path of ['sitemap.xml','start.md','llms.txt']) assert(read('public/'+path).includes('https://peerfinch.com/branch.md'),path);
});
