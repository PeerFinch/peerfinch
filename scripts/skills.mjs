// The client, Claude plugin and both discovery formats share one skill.
import { mkdirSync, readFileSync, writeFileSync } from 'node:fs';
import { dirname } from 'node:path';
import { skillAssets } from './skill-assets.mjs';
import assert from 'node:assert/strict';

// Keep the first visit in a single small read. Existing bookmarks and setup
// anchors still work on the longer reference. Both must pin identical ZIPs.
const guide = readFileSync('public/start.md', 'utf8');
const stop = guide.indexOf('\n\n[Friend]');
assert(stop > 0 && guide.slice(0, stop).includes('**Stop here for setup.**'));
const connect = guide.slice(0, stop) + '\n\nFull guide https://peerfinch.com/start.md\n';
assert(Buffer.byteLength(connect) <= 4000, 'Keep setup under 4000 bytes');
const files = { 'public/connect.md': connect };
// The CLI and plugins can consult these same short guides without network access.
// Never embed setup manifests or hashes of the program that contains them.
const references = 'client/plugins/peerfinch/skills/peerfinch/references/';
const mirrored = [
  'again', 'answer', 'ask', 'ask-inbox', 'decision', 'draft-comments', 'draft-continue', 'draft-delivery', 'draft-resume', 'task-draft', 'exchange', 'file-question', 'file-review', 'friend-question',
  'group-files', 'handoff-local', 'handoff-result', 'before-commit', 'test-record', 'manual', 'merge', 'once', 'once-review', 'once-here', 'same-chat', 'reviewer', 'ask-twice', 'once-pair', 'once-two', 'once-opinion', 'helpers', 'helper', 'keep-check', 'check-fix', 'two-here', 'patch', 'patch-compare', 'patch-context', 'patch-nearby', 'patch-helper', 'patch-worker', 'patch-revisit', 'branch', 'branch-worker', 'patch-review',
  'patch-tomorrow', 'private-tasks', 'private-draft', 'task-receipt', 'task-receipts', 'recheck', 'recheck-review', 'reconnect', 'send-approval', 'staged',
];
for (const topic of mirrored) {
  files[references + topic + '.md'] = readFileSync('public/' + topic + '.md', 'utf8');
}
function sync(outputs) {
  for (const [file, content] of Object.entries(outputs)) {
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
}
// Update mirrored guides before computing the archive checksum.
sync(files);
sync(skillAssets().manifests);
console.log('PeerFinch · discovery manifests match the embedded skill');
