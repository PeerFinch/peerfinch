import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import test from 'node:test';

const read = path => readFileSync(path, 'utf8').replaceAll('\r\n', '\n');
const skill = 'client/plugins/peerfinch/skills/peerfinch/';
const topic = 'references/draft-resume.md';
const url = 'https://peerfinch.com/draft-resume.md';
const guide = read('public/draft-resume.md');
const plain = guide.replaceAll('`', '');

test('The short progress guide is available before a reader needs to open a draft', () => {
  for (const name of ['draft', 'draft-delivery', 'draft-continue', 'draft-resume', 'groups']) {
    const doc = Buffer.from(read('public/' + name + '.md').replaceAll('\n', '\r\n'));
    if (name !== 'groups') assert(doc.length <= 2048, name);
    if (name !== 'draft-resume') assert(doc.subarray(0, 2048).includes(url), name);
  }
  for (const path of ['public/start.md', 'public/llms.txt', skill + 'SKILL.md', skill + 'references/groups.md']) {
    assert(read(path).includes(url), path);
  }
  assert.equal(read(skill + topic), guide);
  assert(read(skill + 'SKILL.md').includes('`' + topic + '`'));
  assert(read('client/guide.go').includes('peerfinch guide draft-resume'));
  const source = read('scripts/source.mjs');
  for (const path of ['public/draft-resume.md', skill + topic, 'tests/resume-guide.test.mjs', 'tests/compat/draft-resume.mjs']) {
    assert(source.includes("'" + path + "'"), path);
  }
});

test('The CLI and private MCP examples give the exact same metadata-only request', () => {
  assert.match(plain, /original chat.*Local metadata only.*No message text or filenames.*Keep files closed.*Never edit, approve, send or retry/);
  assert.match(plain, /peerfinch current.*peerfinch_contacts\.self.*exact group ID.*group list.*action=list.*Ask if group or exact title is unclear/i);
  assert.match(plain, /peerfinch as SELF group draft GROUP_ID --resume.*JSON stdin.*peerfinch_group/);
  assert.match(plain, /Match case.*No cross-group search/);
  const examples = [...guide.matchAll(/`(\{[^`\n]+\})`/g)].map(m => JSON.parse(m[1]));
  const draft = {title: '周末读书会'};
  assert.deepEqual(examples, [draft, {action: 'resume', group: 'GROUP_ID', draft}]);
  assert.doesNotMatch(plain, /group (history|find|send|prepare|publish)|--outgoing|--discussion|list_files|include_file_replies|for_merge|--online/);
});

test('A progress check covers distinct current versions from one local snapshot', () => {
  assert.match(plain, /next_before.*before.*same draft query.*until absent/);
  assert.match(plain, /group_id.*title.*snapshot.*distinct post_id.*head_count.*Recheck page one/);
  assert.match(plain, /stale or changed.*discard pages.*restart once without before.*Stop on repeats.*unsupported clients.*Never fall back to history/);
  assert.match(plain, /not_found.*none visible here.*Stop.*finished task alone creates no draft/i);
  assert.match(plain, /from.*time.*single.*one current version.*parallel.*ask which.*Never pick by recency.*version_count.*past versions/);
});

test('Agents report gaps and delivery evidence without guessing what reviewers decided', () => {
  assert.match(plain, /no blocker is visible.*Updates may arrive later/);
  assert.match(plain, /history=partial.*missing_parent_count.*unpublished_parent_count.*Replies may be missing.*Never guess/);
  assert.match(plain, /task_source.*first version.*finished task.*Null.*no unique link/);
  assert.match(plain, /comment_count.*file_only_count.*ancestors once per branch.*Never sum.*infer approval or resolution/);
  assert.match(plain, /deliveries.*only SELF's versions.*each recipient.*Only delivered confirms storage, never reading/);
  assert.match(plain, /delivery_uncertain.*stopped without confirmation.*ancestor_delivery_uncertain separately/);
  for (const path of ['public/groups.md', skill + 'references/groups.md']) {
    const doc = read(path);
    assert.match(doc, /继续昨天《周末读书会》.*别发群.*guide draft-resume.*group is unclear, ask first.*Never send or retry/);
    assert.match(doc, /actual counts and receipts.*unavailable.*I sent nothing.*Which version should we review/);
  }
});
