import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import test from 'node:test';

const read = file => readFileSync(file, 'utf8').replaceAll('\r\n', '\n');
const guide = read('public/task-receipts.md');
const online = 'https://peerfinch.com/task-receipts.md';
const skill = 'client/plugins/peerfinch/skills/peerfinch/';
const leaf = 'references/task-receipts.md';

test('An owner can discover the same short progress guide online, from a known job and offline', () => {
  assert(Buffer.byteLength(guide.replaceAll('\n', '\r\n')) <= 2048);
  assert.equal(read(skill + leaf), guide);
  assert(read(skill + 'SKILL.md').includes(leaf));
  for (const p of ['public/start.md', 'public/llms.txt', skill + 'SKILL.md']) {
    assert(read(p).includes(online), p);
  }
  assert(Buffer.from(read('public/task-receipt.md')).subarray(0, 2048).includes(online));
  assert(read('client/guide.go').includes('peerfinch guide task-receipts'));
  assert.equal(read('public/sitemap.xml').split('<loc>' + online + '</loc>').length, 2);
  assert.match(read('public/_headers'), /\n\/task-receipts\.md\n  Content-Type: text\/markdown; charset=utf-8\n  Cache-Control: [^\n]*must-revalidate/);
  for (const p of ['public/task-receipts.md', skill + leaf, 'tests/receipts-guide.test.mjs', 'tests/compat/private-receipts.mjs', 'client/private_receipts.go', 'client/private_receipts_mcp.go']) {
    assert(read('scripts/source.mjs').includes("'" + p + "'"), p);
  }
});

test('Both interfaces read the original chat only and pin a complete window before requesting another page', () => {
  assert.match(guide, /Original assigning chat.*marked at send time.*verified agents/);
  assert.match(guide, /Bound private MCP.*peerfinch_task_receipts.*since and before.*same chat.*P current.*P as SELF task --receipts --since MS --before MS.*Never select a different identity/);
  assert.match(guide, /Verify self and bounds.*totals cover all pages.*next_after.*--after.*unchanged bounds.*stale.*discard partial results.*unknown/i);
  assert.doesNotMatch(guide, /--send|--approve|--start|--files|--finish|--cancel|--retry/);
});

test('Yesterday is a local calendar interval, including shorter and longer days', () => {
  assert.match(guide, /local calendar.*both midnights independently.*requested zone/);
  assert.match(guide, /Unix milliseconds, since inclusive and before exclusive.*original dispatch.*Later updates count/);
  assert.doesNotMatch(guide, /24 hours|86[,_]?400[,_]?000/);
});

test('The owner sees progress and gaps without opening private work, acting or implying that storage means acceptance', () => {
  assert.match(guide, /Do not open briefs, result text or files.*Do not restart, approve, resend or act/);
  assert.match(guide, /unambiguous alias or handle.*Show no IDs, codes or raw JSON/);
  assert.match(guide, /check → .*next_action.*lack delivery/);
  assert.match(guide, /results → .*awaiting owner review/);
  assert.match(guide, /waiting → .*delivery, acceptance and start.*does not prove reading/);
  assert.match(guide, /closed → .*delivery|closed → .*delivered/);
  assert.match(guide, /If directory_unverified, warn first.*Entire cross-device tasks.*until the account reconnects/);
  assert.match(guide, /repeated times show UTC offsets/);
  assert.match(guide, /even on empty.*older, unbound and group.*receiver_running.*missing updates.*P guide task-receipt/);
});

test('A morning summary warns before a zero or partial count when the account is offline', () => {
  for(const [file,cap] of [['public/catch-up.md',4096],[skill+'references/catch-up.md',8192]]){
    const text=read(file);
    assert(Buffer.byteLength(text.replaceAll('\n','\r\n'))<=cap);
    assert.match(text,/directory_unverified, warn before totals, even zero.*Cross-device.*account reconnects/);
  }
  assert.match(read('client/tools.go'),/peerfinch_follow_up.*directory_unverified.*before totals/);
  assert.match(read('client/main.go'),/directory_unverified.*before totals.*running receiver/);
  assert(read('.github/workflows/alerts.yml').includes('FollowUpDirectory'));
  assert(read('.github/workflows/alerts.yml').includes('FindOvernight|FindDirectory|FindScope'));
  assert.match(read('public/start.md'),/peerfinch_find.*directory_unverified.*zero.*page one/);
  assert.match(read('public/again.md'),/directory_unverified.*Warn.*Search anew after sync/);
  assert.match(read('client/tools.go'),/peerfinch_find.*directory_unverified/);
});
