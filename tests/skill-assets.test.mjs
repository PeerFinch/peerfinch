import assert from 'node:assert/strict';
import { createHash } from 'node:crypto';
import { existsSync, readFileSync, readdirSync } from 'node:fs';
import test from 'node:test';
import { unzipSync } from 'fflate';
import { skillAssets } from '../scripts/skill-assets.mjs';

const plugin = 'client/plugins/peerfinch/skills/peerfinch/';
const expected = ['SKILL.md', ...readdirSync(plugin + 'references')
  .filter(file => file.endsWith('.md')).sort().map(file => 'references/' + file)];

test('Repository installers see the portable plugin before any website directory', () => {
  // Installers can take the first same-named skill only, including its siblings.
  for (const entry of readdirSync('.', { withFileTypes: true })) {
    if (entry.isDirectory()) assert(!existsSync(entry.name + '/SKILL.md'), entry.name);
  }
  assert.match(readFileSync('public/_redirects', 'utf8'),
    /^\/SKILL\.md \/\.well-known\/skills\/peerfinch\/SKILL\.md 200$/m);
});

test('Discovery serves one complete text-only skill in either format', () => {
  const { manifests, assets } = skillAssets();
  for (const [name, content] of Object.entries(manifests)) {
    assert.equal(readFileSync(name, 'utf8'), content, name);
  }
  const [modern] = JSON.parse(manifests['public/.well-known/agent-skills/index.json']).skills;
  const [legacy] = JSON.parse(manifests['public/.well-known/skills/index.json']).skills;
  assert.equal(modern.type, 'archive');
  assert.equal(modern.name, 'peerfinch');
  assert.equal(legacy.name, modern.name);
  assert.equal(modern.url, '/.well-known/agent-skills/peerfinch.zip');
  const zip = assets['public' + modern.url];
  assert.equal(modern.digest, 'sha256:' + createHash('sha256').update(zip).digest('hex'));
  const files = unzipSync(zip);
  assert.deepEqual(Object.keys(files), expected);
  assert.deepEqual(legacy.files, expected);
  assert.deepEqual(Buffer.from(files['references/staged.md']), readFileSync('public/staged.md'));
  assert.equal(Object.keys(assets).length, expected.length);
  for (const name of expected) {
    const path = 'public/.well-known/skills/peerfinch/' + name;
    const actual = Buffer.from(files[name]);
    assert.deepEqual(actual, readFileSync(plugin + name), name);
    assert.deepEqual(actual, Buffer.from(assets[path] ?? manifests[path]), path);
  }
});

test('A missing guide fails the build and an edited one changes the advertised digest', () => {
  const target = plugin + 'references/again.md';
  assert.throws(() => skillAssets(path => path === target ? undefined : readFileSync(path)), /Missing/);
  const modified = skillAssets(path => path === target ? Buffer.from('revised') : readFileSync(path));
  const index = 'public/.well-known/agent-skills/index.json';
  assert.notEqual(modified.manifests[index], skillAssets().manifests[index]);
});
