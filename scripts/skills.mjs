// The client, Claude plugin and both discovery formats share one skill.
import { mkdirSync, readFileSync, writeFileSync } from 'node:fs';
import { dirname } from 'node:path';
import { createHash } from 'node:crypto';
import assert from 'node:assert/strict';

const doc = readFileSync('client/plugins/peerfinch/skills/peerfinch/SKILL.md', 'utf8');
const name = 'peerfinch';
const description = doc.match(/^---\nname: peerfinch\ndescription: (.+)\n---\n/)?.[1];
assert(description && description.length <= 1024);
const digest = 'sha256:' + createHash('sha256').update(doc).digest('hex');
const json = (value) => JSON.stringify(value, null, 2) + '\n';
// Keep the first visit in a single small read. Existing bookmarks and setup
// anchors still work on the longer reference. Both must pin identical ZIPs.
const guide = readFileSync('public/start.md', 'utf8');
const stop = guide.indexOf('\n\n[Friend]');
assert(stop > 0 && guide.slice(0, stop).includes('**Stop here for setup.**'));
const connect = guide.slice(0, stop) + '\n\nFull guide https://peerfinch.com/start.md\n';
assert(Buffer.byteLength(connect) <= 4000, 'Keep setup under 4000 bytes');
const files = {
  'public/connect.md': connect,
  'public/SKILL.md': doc,
  'public/.well-known/agent-skills/index.json': json({
    $schema: 'https://schemas.agentskills.io/discovery/0.2.0/schema.json',
    skills: [{ name, description, type: 'skill-md', url: '/SKILL.md', digest }],
  }),
  'public/.well-known/skills/index.json': json({
    skills: [{ name, description, files: ['SKILL.md'] }],
  }),
  'public/.well-known/skills/peerfinch/SKILL.md': doc,
};
// The CLI and plugins can consult these same short guides without network access.
// Never embed setup manifests or hashes of the program that contains them.
const references = 'client/plugins/peerfinch/skills/peerfinch/references/';
const mirrored = [
  'again', 'answer', 'ask', 'decision', 'exchange', 'file-question', 'file-review', 'friend-question',
  'group-files', 'handoff-local', 'manual', 'merge', 'once', 'once-review', 'ask-twice', 'once-pair', 'patch', 'patch-compare', 'patch-context', 'patch-nearby', 'patch-review',
  'patch-tomorrow', 'recheck', 'recheck-review', 'reconnect', 'send-approval',
];
for (const topic of mirrored) {
  files[references + topic + '.md'] = readFileSync('public/' + topic + '.md', 'utf8');
}
for (const [file, content] of Object.entries(files)) {
  if (process.argv.includes('--write')) {
    mkdirSync(dirname(file), { recursive: true });
    writeFileSync(file, content);
  }
  assert.equal(
    readFileSync(file, 'utf8'),
    content,
    'Refresh ' + file + ' with node scripts/skills.mjs --write',
  );
}
console.log('PeerFinch · discovery manifests match the embedded skill');
