// The asking chat may have GitHub access without access to peerfinch.com.
// Inspect only repository files. No browser, external requests or CLI execution.
import assert from 'node:assert/strict';
import {createHash} from 'node:crypto';
import {existsSync, readFileSync} from 'node:fs';
import test from 'node:test';

const file = path => new URL('../' + path, import.meta.url);
const read = path => readFileSync(file(path), 'utf8').replaceAll('\r\n', '\n');
const first2K = text => Buffer.from(text.replaceAll('\n', '\r\n')).subarray(0, 2048).toString().replaceAll('\r\n', '\n');
const repo = 'PeerFinch/peerfinch';
const github = 'https://github.com/' + repo;
const latest = 'https://api.github.com/repos/' + repo + '/releases/latest';
const guidePath = 'docs/github-once.md';
const guide = read(guidePath);
const tag = 'v' + JSON.parse(read('package.json')).version;
const once = 'https://peerfinch.com/once.md';

test('Readers get both requests without opening agent-only instructions', () => {
  const setup = read('docs/first-message.md').split('## GitHub setup')[0];
  const visible = setup.replace(/<details\b[^>]*>[\s\S]*?<\/details>/gi, '');
  assert.doesNotMatch(visible, /Trusted CLI|host_session|peerfinch current|contacts\.self/);
  for (const request of ['Connect me to PeerFinch.', '帮我接入 PeerFinch。']) {
    assert(visible.includes(request + '\nhttps://peerfinch.com/connect.md\n'));
  }
  assert(visible.includes('](#github-setup)'));
});

test('Both empty-chat examples and three GitHub entry pages link directly to the one-question guide', () => {
  for (const name of ['README.md', 'README.zh-CN.md', 'docs/first-message.md', 'docs/quickstart.md', 'docs/integrations.md']) {
    // Ignore folded instructions. A visible link after a closed disclosure is still usable.
    const top = first2K(read(name)).replace(/<details\b[^>]*>[\s\S]*?<\/details>/gi, '').split('<details')[0].replace(/<!--[\s\S]*?-->/g, '');
    const link = name.startsWith('docs/') ? 'github-once.md' : guidePath;
    const prose = top.replace(/```[\s\S]*?```/g, '');
    const marker = Array.from(prose.matchAll(/\[([^\]\n]+)\]\(([^)\n]+)\)/g)).find(m => m[2] === link);
    assert(marker && /GitHub/.test(marker[1]), name);
    if (name.startsWith('README')) {
      const examples = top.slice(0, top.indexOf(marker[0])).split('\n' + once + '\n```');
      assert.equal(examples.length, 3, name);
      assert.match(examples[1], /cache|缓存/i, name);
    }
  }
});

test('Both homepages provide a selectable question and a plain backup link without scripts or expanding a disclosure', () => {
  for (const name of ['public/index.html', 'public/zh/index.html']) {
    const html = read(name).replace(/<!--[\s\S]*?-->|<(script|style|template|details)\b[^>]*>[\s\S]*?<\/\1>/gi, '');
    const block = html.match(/<div class="once-only(?: once-start)?">([\s\S]*?)<div class="once-links">([\s\S]*?)<\/div>/);
    assert(block, name);
    const question = block[1].match(/<p\b([^>]*\sid="once-request"[^>]*)>([\s\S]*?)<\/p>/);
    assert(question, name);
    assert.doesNotMatch(question[1], /hidden|inert|style=/i);
    assert(question[2].includes('href="' + once + '"'), name);
    const zh = name.includes('/zh/');
    assert.equal(question[2].replace(/<[^>]+>/g, ''), (zh ? '问问另一个 Agent，我漏了什么？' : 'Ask another agent what I missed.') + '\n' + once, name);
    const links = Array.from(block[2].matchAll(/<a\b([^>]*)>([^<]+)<\/a>/g));
    const backup = links.find(m => m[1].match(/\shref="([^"]+)"/)?.[1] === github + '/blob/main/' + guidePath);
    assert(backup, name);
    assert.doesNotMatch(backup[1], /hidden|inert|onclick|style=/i);
    assert.match(backup[2], zh ? /指南.*GitHub/ : /Guide.*GitHub/);
  }
});

test('Both GitHub-only prompts fit the first 2 KiB and preserve approval, local scope and code privacy', () => {
  const prompts = Array.from(first2K(guide).matchAll(/```text\n([\s\S]+?)\n```/g), m => m[1]);
  assert.equal(prompts.length, 2);
  for (const prompt of prompts) {
    assert.deepEqual(prompt.match(/https?:\/\/\S+/g), [latest]);
    for (const term of ['tag_name', 'html_url', 'draft=false', 'prerelease=false', 'public/once.md',
      'once-install.md', 'installed.md', 'SHA256SUMS', 'SHA-256', 'guide once-review']) assert(prompt.includes(term), term);
    assert.doesNotMatch(prompt, /\b(?:start|connect|setup|ask-twice)\.md|PFO[QRA2]-|--approved|\bTAG\b|\bv\d+\.\d+\./);
  }
  const [en, zh] = prompts;
  assert.match(en, /Same computer and private OS login.*approve the exact question.*B.*reply.*unsigned install.*No identity, sign-in, background or project access/);
  assert.match(zh, /同机同一私人系统账号.*原题.*B.*读答复.*未签名程序.*我确认.*不建身份.*不登录.*不开后台.*不读项目/);
  assert.match(en, /same release ZIP.*SHA256SUMS before extraction.*size and SHA-256.*before use.*Stop if offline/);
  assert.match(zh, /解压前.*SHA256SUMS.*同版 ZIP.*运行前.*大小.*SHA-256.*离线.*停/);
  assert.match(en, /Verify EXE size and SHA-256 via both guides.*Stop if offline, unsure or another compatible version exists/);
  assert.match(zh, /两份指南.*离线、存疑或另有兼容版就停/);
  assert.match(en, /code-free.*same tag.*installed\.md.*guide once-review.*invite separately.*local stdin.*No codes or chat text to GitHub/);
  assert.match(zh, /不含码.*同版标签.*installed\.md.*guide once-review.*原样邀请.*标准输入.*码和对话绝不发给 GitHub/);
});

test('B verifies the same private install before receiving a single invitation and uses its bundled guide', () => {
  assert.match(guide, /B checks the same tag.*installed\.md.*without installing.*Stop if offline, missing or mismatched.*Only then.*privately.*one reply/);
  assert.match(guide, /B 按同标签.*installed\.md.*不安装.*离线.*缺失.*不符就停.*核验通过.*私下.*只回一次/);
  for (const role of ['once', 'once-review']) {
    const shared = read('public/' + role + '.md');
    assert.equal(read('client/plugins/peerfinch/skills/peerfinch/references/' + role + '.md'), shared);
    assert.doesNotMatch(shared, /join --online|alerts on|--follow-up|--create-if-missing/);
  }
  const a = read('public/once.md'), b = read('public/once-review.md');
  assert.match(a, /exact draft[\s\S]*once ask --lang en --approved[\s\S]*result_code private[\s\S]*once result[\s\S]*Never repeat ask/);
  assert.match(b, /A code alone.*grants nothing[\s\S]*once read --approved.*stdin only[\s\S]*once reply --approved.*Never retry a write/);
  const invitation = read('client/once.go').split('func onceInvitation(')[1].split('\n}')[0];
  assert.equal(invitation.match(/guide once-review/g)?.length, 2, 'English and Chinese invitation routes');
});

test('The stable GitHub download path resolves all six host ZIPs and keeps archive and executable pins distinct', () => {
  const downloads = github + '/releases/download/TAG/FILE';
  for (const url of [github + '/releases/tag/TAG', downloads,
    'https://raw.githubusercontent.com/' + repo + '/refs/tags/TAG/public/GUIDE']) assert(guide.includes('`' + url + '`'), url);
  const install = read('public/once-install.md'), installed = read('public/installed.md');
  const setup = read('public/setup.md');
  assert(install.startsWith('# One question · PeerFinch ' + tag + '\n'));
  assert(installed.startsWith('# Already installed? PeerFinch ' + tag + '\n'));
  assert.match(guide, /replace `TARGET`.*`once-install\.md`.*matching tools host row/);
  assert.match(guide, /ZIP bytes and SHA-256.*digest in the manifest before extraction/);
  assert.match(guide, /both `once-install\.md` and `installed\.md` before running/);
  assert.match(guide, /把 ZIP 文件名里的 `TARGET` 换成工具所在系统唯一匹配行/);
  assert.match(install, /Verify ZIP size then SHA-256 before extracting only P privately/);
  assert.match(install, /Verify EXE size then SHA-256 before running P version/);
  assert(install.includes('/'+tag+'/peerfinch`'));
  assert(install.includes('\\'+tag+'\\peerfinch.exe`'));
  const prefix = 'https://peerfinch.com/downloads/';
  const template = prefix + 'peerfinch-' + tag + '-TARGET.zip';
  assert.deepEqual(install.match(/https?:\/\/\S+/g), ['https://peerfinch.com/reuse-OS.md',template]);
  const rows = Array.from(install.matchAll(/^(\S+) ([1-9]\d*) ([a-f0-9]{64}) ([1-9]\d*) ([a-f0-9]{64})$/gm));
  assert.equal(rows.length, 6);
  const artifacts = 'artifacts/' + tag + '/';
  // A fresh checkout and a source ZIP omit generated archives. Check every
  // published or locally built manifest available for this exact release.
  const built = existsSync(file(artifacts + 'SHA256SUMS'));
  const manifests = ['docs/releases/' + tag + '.SHA256SUMS', artifacts + 'SHA256SUMS']
    .filter(name => existsSync(file(name))).map(name => [name, read(name).split('\n')]);
  for (const os of ['linux', 'darwin', 'windows']) for (const cpu of ['amd64', 'arm64']) {
    const target = os + '-' + cpu, zip = 'peerfinch-' + tag + '-' + target + '.zip';
    const row = rows.find(m => m[1] === target);
    assert(row, zip);
    const [, , bytes, digest, exeBytes, exeDigest] = row;
    const url = template.replace('TARGET', target);
    assert.equal(url, prefix + zip);
    assert.equal(downloads.replace('TAG', tag).replace('FILE', url.slice(prefix.length)),
      github + '/releases/download/' + tag + '/' + zip);
    assert(setup.split('\n').includes('- ' + url + ' `' + digest + '`'), zip);
    const executable = installed.split('\n').find(line => line.startsWith(target + ' '));
    assert.match(executable, /^\S+ [1-9]\d* [a-f0-9]{64}$/, target);
    assert.equal(executable, [target, exeBytes, exeDigest].join(' '));
    assert.notEqual(exeDigest, digest, target);
    for (const [manifest, lines] of manifests) {
      const entries = lines.filter(line => line.endsWith('  ' + zip));
      assert.deepEqual(entries, [digest + '  ' + zip], manifest);
    }
    if (built) {
      const archive = readFileSync(file(artifacts + zip));
      assert.equal(archive.length, Number(bytes), zip);
      assert.equal(createHash('sha256').update(archive).digest('hex'), digest, zip);
    }
  }
});

test('Single chat reviewers are visible before the first invitation in both READMEs', () => {
  for(const lang of ['zh','guide']) {
    const zh=lang==='zh';
    const doc=first2K(read(zh ? 'README.zh-CN.md' : 'README.md'));
    const link='https://peerfinch.com/'+lang+'/two-reviewers/';
    const line=doc.split('\n').find(row=>row.includes(']('+link+')'));
    assert.match(line, zh ? /一个对话.*子 Agent.*明天/ : /One chat.*two subagents.*save/);
    assert(doc.indexOf(link)<doc.indexOf('\n'+once+'\n'));
    assert(doc.indexOf(link)<doc.indexOf('\n```text'));
    assert(existsSync(file('public/'+lang+'/two-reviewers/index.html')));
  }
});
