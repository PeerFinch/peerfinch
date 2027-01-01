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

test('Multiple staged files have a shared order only when both chats agree on it', () => {
  const a=guide('patch'), b=guide('patch-review');
  const requested=a.match(/Request "([^"]+)" in approved text/)?.[1];
  assert.equal(requested,'File N of M (UTF-8 order)');
  assert(a.includes('Add --file-numbers just before --approved on result'));
  assert(a.includes('Use cited_file.path if present. Else location unknown. Never guess.'));
  assert(b.includes('question requests "'+requested+'"'));
  assert(b.includes('Add --file-numbers just before --approved on read'));
  assert.match(b,/exact changes\[\]\.citation and a space.*Omit if missing.*Never use invite order/);
  assert.match(a,/Block\? Offer to save before restaging.*7 days, opt-in.*patch-tomorrow\.md/);
  for(const topic of ['recheck','recheck-review']) assert(guide(topic).includes('UTF-8 order'));
  for(const lang of ['zh','guide']) {
    const page=readFileSync('public/'+lang+'/review-staged-changes/index.html','utf8');
    assert.match(page,lang==='zh'?/id="ask-result">.*先问我.*重新暂存前保存/:/id="ask-result">.*ask whether to save.*before restaging/);
    assert.match(page,/id="patch-block">.*href="#patch-tomorrow"/);
    assert.match(page,/id="patch-location">.*app\/cart\.ts.*web\/cart\.ts/);
    assert.match(page,lang==='zh'?/位置未确认，别按邀请顺序猜/:/location is unknown.*Never guess from invitation order/);
  }
});

test('Multiple-file steps appear before the command, including when A returns directly to Result', () => {
  const request = 'File N of M (UTF-8 order)';
  for (const [name, action] of [['patch','ask'], ['recheck','recheck']]) {
    const doc = guide(name);
    assert(doc.split('P patch ' + action)[0].includes(request), name);
    const result = doc.split('## Result\n')[1];
    assert.match(result.split('P patch result')[0], /2\+ files.*v0\.50\+.*approval.*path here.*--file-numbers.*--approved/);
    assert(result.includes('cited_file.path') && result.includes('Never guess.'));
  }
  for (const name of ['patch-review','patch-nearby','patch-context','recheck-review']) {
    const doc = guide(name);
    const reader = name === 'patch-context' || name === 'patch-nearby' ? doc.split('## B\n')[1] : doc;
    assert.match(reader.split('P patch read')[0], /2\+ files.*v0\.50\+.*--file-numbers.*--approved/, name);
  }
  for (const name of ['patch-review','recheck-review']) {
    const doc = guide(name);
    const reply = (doc.split('## Reply\n')[1] || doc).split('P patch reply')[0];
    assert(reply.includes(request) && reply.includes('changes[].citation') && reply.includes('Omit if missing.'), name);
  }
  assert.doesNotMatch(guide('patch').match(/P patch ask --invite [^`]+/)[0], /--share-paths/);
});
