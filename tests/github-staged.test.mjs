// Exercise the GitHub fallback with repository files and synthetic release metadata.
// No website, network requests, CLI execution or installed client required.
import assert from 'node:assert/strict';
import {createHash} from 'node:crypto';
import {existsSync, readFileSync} from 'node:fs';
import test from 'node:test';

const file = path => new URL('../' + path, import.meta.url);
const read = path => readFileSync(file(path), 'utf8').replaceAll('\r\n', '\n');
const guide = read('docs/github-staged.md');
const steps = read('docs/staged-agent.md');
const start = Buffer.from(steps.replaceAll('\n', '\r\n')).subarray(0, 2048).toString().replaceAll('\r\n', '\n');
const repo = 'PeerFinch/peerfinch';
const github = 'https://github.com/' + repo;
const raw = 'https://raw.githubusercontent.com/' + repo;

test('Both requests ask for one fresh reviewer and use main only to find the release', () => {
  const prompts = [...guide.matchAll(/```text\n([^\n]+)\n([^\n]+)\n```/g)];
  assert.equal(prompts.length, 2);
  for (const [, request, url] of prompts) {
    assert.equal(url, raw + '/main/docs/staged-agent.md');
    assert(Buffer.byteLength(request) <= 150);
  }
  assert.match(prompts[0][1], /one fresh private subagent.*missing test.*staged changes I approve/);
  assert.match(prompts[1][1], /确认文件.*新开一个私密子 Agent.*暂存改动.*漏测/);
  assert.doesNotMatch(guide + steps, /peerfinch\.com|--approved|PF[PRA]-/i);
  assert.match(start, /main only for discovery.*tag_name/);
  assert(start.includes('https://api.github.com/repos/' + repo + '/releases/latest\n'));
  assert.match(start, /Ignore PeerFinch site links throughout.*Stop if offline.*mismatched.*newer CLI.*Never downgrade/);
  assert.match(guide, /未签名程序需另行同意.*ZIP 大小.*SHA256SUMS.*installed\.md.*大小与 SHA-256.*不降级/);
});

test('A stable GitHub release resolves every guide and download from the pinned tag', () => {
  const release = {
    tag_name: 'v0.59.0', draft: false, prerelease: false,
    html_url: github + '/releases/tag/v0.59.0',
    assets: [['SHA256SUMS', 654], ['peerfinch-v0.59.0-linux-amd64.zip', 7100000]].map(([name, size]) => ({
      name, size, browser_download_url: github + '/releases/download/v0.59.0/' + name
    }))
  };
  const [page, docs, downloads] = Array.from(start.matchAll(/`(https:\/\/[^\s`]+)`/g), m => m[1]);
  assert.match(start, /stable `vX\.Y\.Z` ≥ v0\.59\.0.*`draft=false`.*`prerelease=false`.*`html_url` exactly/);
  // Apply the fields, floor and URL template printed in the guide to local API responses.
  const minimum = start.match(/≥ (v[0-9.]+)/)[1];
  const flags = Array.from(start.matchAll(/`(\w+)=false`/g), m => m[1]);
  const accepts = response => {
    const tag = response.tag_name;
    return /^v\d+\.\d+\.\d+$/.test(tag) && tag.localeCompare(minimum, 'en', {numeric: true}) >= 0 &&
      flags.every(field => response[field] === false) && response.html_url === page.replace('TAG', tag);
  };
  const tagged = tag => ({...release, tag_name: tag, html_url: github + '/releases/tag/' + tag});
  assert(accepts(release));
  assert(accepts(tagged('v0.100.0')));
  for (const bad of [tagged('v0.58.9'), tagged('v0.59.1-rc.1'), tagged('main'), {...release, draft: true},
    {...release, prerelease: true}, {...release, html_url: github + '/releases/tag/v0.59.1'}]) assert(!accepts(bad));
  const pin = url => url.replace('TAG', release.tag_name);
  assert.equal(pin(page), release.html_url);
  for (const role of ['patch-helper', 'patch-install', 'installed']) {
    const name = role + '.md';
    assert(start.includes('`' + name + '`'));
    assert.equal(pin(docs).replace('GUIDE', name), raw + '/refs/tags/v0.59.0/public/' + name);
  }
  const size = start.match(/host asset’s `(\w+)`/)[1];
  for (const asset of release.assets) {
    assert(Number.isSafeInteger(asset[size]) && asset[size] > 0);
    assert.equal(pin(downloads).replace('FILE', asset.name), asset.browser_download_url);
  }
});

test('The clean install verifies the host ZIP, then the executable, before first use or reuse', () => {
  assert.match(start, /private path in installed\.md.*separate approval.*unsigned install.*patch-install\.md.*only the host ZIP filename/);
  assert.match(start, /ZIP size.*asset.*size.*SHA-256 against patch-install\.md and SHA256SUMS before extracting only the executable/);
  assert.match(start, /Unix executable bit.*atomically without replacement.*final executable size and SHA-256 against installed\.md before running.*P version.*TAG without v/);
  const tag = 'v' + JSON.parse(read('package.json')).version;
  const install = read('public/patch-install.md');
  const installed = read('public/installed.md');
  const table = read('public/once-install.md').split('\n');
  for (const text of [install, installed]) assert(text.split('\n')[0].endsWith('PeerFinch ' + tag));
  const artifacts = 'artifacts/' + tag + '/';
  // The current release manifest is intentionally absent from the source ZIP.
  const manifests = ['docs/releases/' + tag + '.SHA256SUMS', artifacts + 'SHA256SUMS']
    .filter(path => existsSync(file(path))).map(path => read(path).split('\n'));
  for (const os of ['linux', 'darwin', 'windows']) for (const cpu of ['amd64', 'arm64']) {
    const target = os + '-' + cpu;
    const zip = 'peerfinch-' + tag + '-' + target + '.zip';
    const row = table.find(line => line.startsWith(target + ' '));
    assert.match(row, /^\S+ [1-9]\d* [a-f0-9]{64} [1-9]\d* [a-f0-9]{64}$/);
    const [, bytes, hash, exeBytes, exeHash] = row.split(' ');
    assert.notEqual(hash, exeHash);
    assert.deepEqual(install.split('\n').filter(line => line.includes(zip)), [
      '- https://peerfinch.com/downloads/' + zip + ' `' + hash + '`'
    ]);
    assert.deepEqual(installed.split('\n').filter(line => line.startsWith(target + ' ')), [
      [target, exeBytes, exeHash].join(' ')
    ]);
    for (const lines of manifests)
      assert.deepEqual(lines.filter(line => line.endsWith('  ' + zip)), [hash + '  ' + zip]);
    if (existsSync(file(artifacts + 'SHA256SUMS'))) {
      const archive = readFileSync(file(artifacts + zip));
      assert.equal(archive.length, Number(bytes));
      assert.equal(createHash('sha256').update(archive).digest('hex'), hash);
    }
  }
});

test('The first 2 KiB lead to a scoped local review and a result checked by the asking chat', () => {
  assert.equal(start,steps);
  assert.match(start,/Check first.*Unsupported.*Stop and offer two chats[\s\S]*main only for discovery/);
  assert.match(read('public/patch-helper.md'),/offer .*seven days.*before restaging/);
  assert.match(start, /owner must request one fresh private subagent.*native task without chat history.*distinct stable chat IDs.*trusted Git root and private OS login/);
  assert.match(start, /No scans or access to other project paths.*No codes, secrets or project data in URLs or GitHub requests/);
  assert.match(start, /P guide patch-helper.*Confirm root, 1–4 exact staged text paths.*question.*sharing hunks.*one reply here before project access/);
  assert.match(start, /only the unchanged invitation, P and root.*P guide patch-worker.*local JSON stdin.*except status/);
  assert.match(start, /only if `P patch result` returns answered for the same selection.*Withhold on change or error.*No retry/);
  for (const role of ['patch-helper', 'patch-worker']) {
    const text = read('public/' + role + '.md');
    assert.equal(read('client/plugins/peerfinch/skills/peerfinch/references/' + role + '.md'), text);
  }
  assert.match(read('public/patch-helper.md'), /patch ask --helper en --share-paths --approved[\s\S]*result_code private[\s\S]*patch result --approved[\s\S]*changed or error withhold/);
  assert.match(read('public/patch-worker.md'), /patch read --helper --approved.*state=match[\s\S]*patch reply --helper --approved[\s\S]*Return just answered, changed or unconfirmed/);
});

test('The first GitHub review link leads to a copyable task in each language before asking for a second chat', () => {
  for (const zh of [false, true]) {
    const front = read(zh ? 'README.zh-CN.md' : 'README.md').split('---')[0];
    const anchor = '](docs/github-staged.md' + (zh ? '#中文' : '') + ')';
    assert(front.includes(anchor));
    assert.match(front, zh ? /私密子 Agent.*1–4[\s\S]*独立对话 ID.*不继承.*路径和改动.*未签名[\s\S]*不支持子 Agent/ : /private subagents.*1–4[\s\S]*own chat ID.*no inherited history.*paths and edits.*unsigned[\s\S]*No subagents/);
    const other = '](https://peerfinch.com/' + (zh ? 'zh' : 'guide') + '/review-staged-changes/#patch)';
    assert(front.includes(other) && front.indexOf(anchor) < front.indexOf(other));
    assert.match(front, zh ? /子 Agent.*暂存.*旧结论/ : /subagent.*staged changes.*old verdict/);
    const body = guide.split('## 中文')[+zh];
    const prompt = body.split('```text\n')[1]?.split('\n```')[0];
    assert(prompt && Buffer.byteLength(body.split(prompt)[0]) < 600);
    assert.equal(prompt.split('\n').length, 2);
    assert.equal(prompt.split('\n')[1], raw + '/main/docs/staged-agent.md');
    const primary = front.split('```text\n')[1]?.split('\n```')[0];
    assert.equal(primary.replace(/\n(?!https:)/g, zh?'':' '), prompt);
    assert(Buffer.byteLength(front.slice(0,front.indexOf(primary)+primary.length).replaceAll('\n','\r\n'))<=950);
    assert(front.indexOf(primary)<front.indexOf(anchor));
    assert(front.indexOf(zh?'旧结论':'old verdict')<front.indexOf(primary));
    assert(front.includes(zh?'本机两个对话':'two local chats'));
    assert(body.includes('](../tests/compat/patch-helper-return.mjs)'));
    assert(body.includes('](' + github + '/discussions/2)'));
    assert.match(body, zh ? /暂存版本.*61 分钟/s : /staged version.*61-minute/s);
  }
});
