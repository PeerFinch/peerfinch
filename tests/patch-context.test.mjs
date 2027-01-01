import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import test from 'node:test';

const guide = name => readFileSync('public/' + name + '.md', 'utf8').replace(/\r\n/g, '\n');
const context = guide('patch-context');
const route = 'https://peerfinch.com/patch-context.md';
const [common, author, reviewer] = context.split(/^## [AB]$/m);

test('A short reader can find the same-question option without widening a normal patch review', () => {
  for (const name of ['patch', 'patch-review', 'patch-nearby', 'recheck', 'recheck-review', 'patch-context']) {
    const doc = guide(name);
    assert(Buffer.byteLength(doc.replaceAll('\n', '\r\n')) <= 2048, name);
    assert.doesNotMatch(doc, /join --online|alerts on|PF[APR]-[0-9a-f]{32}/);
    if (name === 'patch-context') continue;
    assert(doc.replaceAll('`', '').includes(route), name);
    assert(!doc.includes('--same-question'), name);
  }
  for (const name of ['patch', 'patch-review', 'patch-nearby', 'recheck']) {
    assert(guide(name).split(route)[0].includes('unverified'), name);
  }
  const pickup = guide('recheck-review').split('P patch read --approved')[0];
  assert.match(pickup, /confirm_context.*pending_context.*same_question.*metadata only/i);
  assert(pickup.includes(route));
  assert(guide('patch-review').split('P patch read --approved')[0].includes(route));
});

test('Each original chat checks its version and scope before a same-question request or read', () => {
  for (const cue of ['原题补看', 'original identifiable chats', 'private OS login', 'trusted Git root',
    'P version', 'v0.46+', 'No auto-update', "can't read or erase", '24h from first ask',
    'fresh approval in each chat', 'same question, staged version and 1-4 files', '40 lines on each side',
    'entire file', '8 MiB', '128 KiB', 'No scans', 'working files', 'JSON stdin only',
    'patch status --approved', 'result_code (A)', 'review_code (B)', 'known']) {
    assert(common.includes(cue), cue);
  }
  assert.match(author, /unverified.*nearby=false.*no pending_context.*round\+1/);
  assert.match(author, /waiting.*pending_context\.round.*Never resend.*previous_round/);
  assert.match(author, /Check the request.*补看前先问我/);
  const beforeRead = reviewer.split('P patch read')[0];
  assert.match(beforeRead, /confirm_context is metadata only.*before reading or retrying.*pending_context\.round/);
  assert.match(beforeRead, /same_question=true.*has_answer=false.*status\.round/);

  // Parse the examples as a user would paste them. No text, other role's code or extra flags.
  for (const [part, op, input] of [
    [author, 'recheck', {files: ['cart.ts'], result_code: 'PFR-...', round: 2}],
    [reviewer, 'read', {files: ['cart.ts'], review_code: 'PFP-...', round: 2}],
  ]) {
    const examples = [...part.matchAll(/^`P patch ([^`]+)`\n`(\{.*\})`$/gm)];
    assert.equal(examples.length, 1);
    assert.equal(examples[0][1], op + ' --same-question --nearby --approved');
    assert.deepEqual(JSON.parse(examples[0][2]), input);
  }
  assert.doesNotMatch(author, /answer_code|review_code/);
  assert.doesNotMatch(reviewer, /result_code/);
});

test('Only a matched read replaces the finding, and later fixes return to narrow scope', () => {
  assert.match(reviewer, /match, nearby=true, same_question=true and exact round.*replaces.*fresh answer_code/);
  assert(reviewer.includes('Reply at https://peerfinch.com/recheck-review.md'));
  assert(guide('recheck-review').includes('## Reply\n'));
  const reply=guide('recheck-review').split('## Reply\n')[1];
  assert.match(reply, /match omits nearby when false.*Require true for wider/);
  assert.match(reply, /same round and scope/);
  assert(reviewer.includes('Result at https://peerfinch.com/recheck.md'));
  assert(guide('recheck').includes('## Result\n'));
  assert.match(reviewer, /No verdict.*status before retry.*Timeouts don't cancel/);
  assert.match(reviewer, /forget the whole review.*pending_context\.fix_round.*3 lines per side/);
  const fix = guide('recheck').split('P patch recheck --approved')[0];
  assert.match(fix, /pending_context.*round for Result.*fix_round/);
  assert.match(fix, /--nearby.*same_question omit it/);
});

test('Retiring a pending review requires a changed snapshot, the original chats and fresh approvals', () => {
  const a = guide('recheck');
  const b = guide('recheck-review');
  assert.match(guide('patch'), /B still reading.*https:\/\/peerfinch\.com\/recheck\.md/);
  assert.match(guide('patch-review'), /before replying.*https:\/\/peerfinch\.com\/recheck-review\.md/);
  assert.match(a, /Changed staging only.*fresh approval.*24h from first ask/);
  assert.match(a, /has_answer=false:.*B opened the first invite.*A v0\.46\+.*B v0\.46\+.*Ask before retiring.*recheck --replace-pending --approved.*Never on timeout alone/);
  assert.match(a, /exact round and original expiry.*notify B.*No new invitation or wake/);
  assert.match(b, /Original reviewer, same identifiable chat/);
  assert.match(b, /replacement.*has_answer=false.*round >=2[^]*fresh approval here[^]*P patch read --approved/);
  assert.match(b, /fresh answer_code[^]*never guess a round or reuse an answer/i);
  assert(!b.includes('--replace-pending'));
});
