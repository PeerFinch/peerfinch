// Build both discovery formats from the same portable plugin directory. A
// top-level public/SKILL.md would make repository installers copy the whole
// website as a skill. Keep that URL via public/_redirects instead.
import assert from 'node:assert/strict';
import { createHash } from 'node:crypto';
import { mkdirSync, writeFileSync, lstatSync, readFileSync, realpathSync } from 'node:fs';
import { dirname, resolve } from 'node:path';
import { zipSync } from 'fflate';

const root = 'client/plugins/peerfinch/skills/peerfinch/';
const zipPath = '/.well-known/agent-skills/peerfinch.zip';
const oldRoot = '/.well-known/skills/peerfinch/';
const json = value => JSON.stringify(value, null, 2) + '\n';

function read(path) {
  assert(lstatSync(path).isFile() && realpathSync(path) === resolve(path), path);
  return readFileSync(path);
}

// For a release, read only from the already verified source archive.
export function skillAssets(source = read) {
  const doc = source(root + 'SKILL.md');
  assert(doc instanceof Uint8Array && doc.byteLength > 0, 'Missing PeerFinch SKILL.md');
  const text = Buffer.from(doc).toString('utf8');
  const description = text.match(/^---\nname: peerfinch\ndescription: (.+)\n---\n/)?.[1];
  assert(description && description.length <= 1024);
  // Don't walk the checkout. Only package the guides named in the skill.
  const topics = new Set(Array.from(text.matchAll(/`(references\/[a-z-]+\.md)`/g), m => m[1]));
  assert(topics.size > 0);
  const files = { 'SKILL.md': doc };
  const assets = {};
  for (const topic of [...topics].sort()) {
    const guide = source(root + topic);
    assert(guide instanceof Uint8Array && guide.byteLength > 0, 'Missing ' + topic);
    files[topic] = guide;
    assets['public' + oldRoot + topic] = guide;
  }
  // Use a fixed local date so ZIP timestamps are identical across time zones.
  const zip = zipSync(files, { level: 7, mtime: new Date(2026, 0, 1) });
  assets['public' + zipPath] = zip;
  const digest = 'sha256:' + createHash('sha256').update(zip).digest('hex');
  const entry = { name: 'peerfinch', description };
  const manifests = {
    'public/.well-known/agent-skills/index.json': json({
      $schema: 'https://schemas.agentskills.io/discovery/0.2.0/schema.json',
      skills: [{ ...entry, type: 'archive', url: zipPath, digest }],
    }),
    'public/.well-known/skills/index.json': json({
      skills: [{ ...entry, files: Object.keys(files) }],
    }),
    ['public' + oldRoot + 'SKILL.md']: text,
  };
  return { assets, manifests };
}

// These generated downloads are ignored by Git. Never follow a link out of
// the build directory or write a new bundle under an outdated digest.
export function materializeSkill(base = '.') {
  const { assets, manifests } = skillAssets();
  for (const [path, content] of Object.entries(manifests)) {
    assert.equal(readFileSync(resolve(base, path), 'utf8'), content,
      'Refresh ' + path + ' with node scripts/skills.mjs --write');
  }
  for (const [path, content] of Object.entries(assets)) {
    const target = resolve(base, path);
    const parent = dirname(target);
    assert.equal(realpathSync(dirname(parent)), dirname(parent));
    mkdirSync(parent, { recursive: true });
    assert.equal(realpathSync(parent), parent);
    try {
      const st = lstatSync(target);
      assert(st.isFile() && st.nlink === 1, path);
    } catch (error) {
      if (error.code !== 'ENOENT') throw error;
    }
    writeFileSync(target, content);
  }
}
