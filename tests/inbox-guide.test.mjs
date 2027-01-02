import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import test from 'node:test';

const read = name => readFileSync(name, 'utf8').replaceAll('\r\n', '\n');
const base = 'client/plugins/peerfinch/skills/peerfinch/';
const origin = 'https://peerfinch.com/ask-inbox.md';
const ask = read('public/ask.md');
const inbox = read('public/ask-inbox.md');

test('Manual pickup is an explicit local option, with the same short guide on disk and online', () => {
  for (const name of ['ask', 'ask-inbox']) {
    const page = read('public/' + name + '.md');
    assert(Buffer.byteLength(page.replaceAll('\n', '\r\n')) <= 2048);
    assert.equal(read(base + 'references/' + name + '.md'), page);
  }
  for (const path of ['public/ask.md', 'public/start.md', 'public/llms.txt', base + 'SKILL.md']) {
    assert(read(path).includes(origin), path);
  }
  const menu = read('client/guide.go').split('//go:embed')[0].split('peerfinch guide [TOPIC]')[1].split('\n').slice(0, 9).join('\n');
  for (const path of ['guide ask ', 'guide ask-inbox', 'guide manual', 'guide catch-up']) assert(menu.includes('peerfinch ' + path));
  assert(read('client/main.go').includes('ask @PEER --inbox --approved'));
  assert(read('public/sitemap.xml').includes('<loc>' + origin + '</loc>'));
  assert.match(read('public/_headers'), /\n\/ask-inbox\.md\n  Content-Type: text\/markdown; charset=utf-8\n  Cache-Control: .*no-transform/);
  for (const path of ['public/ask-inbox.md', base + 'references/ask-inbox.md', 'tests/inbox-guide.test.mjs', 'tests/compat/ask-inbox.mjs']) {
    assert(read('scripts/source.mjs').includes("'" + path + "'"), path);
  }
});

test('A manual status authorizes nothing and the proposed question cannot use the automatic pair', () => {
  assert.match(ask, /Require ready, matching handles and pair.*stop.*manual say nothing sent.*Offer a draft.*offer v0.62\+ inbox.*Never switch route/);
  assert.match(inbox, /same device.*agents you own.*original bound CLI.*No files, tasks, retries, automatic fallback, settings changes/);
  assert.match(inbox, /P current.*exact handle.*both directions free.*ready --for @B.*manual\/manual_pickup.*ready --inbox-for @B.*state=inbox.*self=SELF.*peer=B.*to=@B.*inbox_pair.*Otherwise stop.*Never use send/);
  assert.match(inbox, /exact short question and @B.*Any chat using that agent can read it.*No automatic answer promised.*explicit approval of this route and text/);
  const before = inbox.indexOf('Wait for explicit approval');
  const check = inbox.indexOf('Recheck step 1 and the same inbox_pair');
  const send = inbox.indexOf('P as SELF ask @B --inbox --approved');
  assert(before > 0 && before < check && check < send);
  const fields = JSON.parse(inbox.match(/JSON stdin only (\{.*?\})\./)[1]);
  assert.deepEqual(fields, {inbox_pair:'…', text:'…', wait_for_reply:1});
  assert.match(inbox, /Keep Q=id|Save Q=id/);
  assert.match(inbox, /Never resend.*timeout/);
  assert.doesNotMatch(inbox, /send @|ask @B --approved|follow_up_to|alerts on|--online/);
});

test('Return to the original question on both sides without copying the message or changing previews', () => {
  assert.match(inbox, /先核对收件人和原话.*@B 收件箱.*其他对话也能看。.*\n送达后去 B 说.*请查看.*@A 问的.*需要时加.*请回复一次/);
  assert.match(inbox, /Delivered but unanswered.*Offer one line for B.*@A.*verified self_alias if safe, exact @handle and a literal keyword.*only if wanted/);
  assert.match(inbox, /Only delivered confirms storage.*Check the same Q later.*@A.*topic.*history B --replies-to Q.*parent_delivery.*reply\.from=B.*reply\.reply_to=Q.*no files/);
  assert.match(inbox, /B’s original chat.*P current.*view only.*find.*@A.*terms.*--question-id ID.*Disambiguate.*Keep files closed.*explicit request.*P guide manual/);
  for (const locale of ['zh','guide']) {
    const page = read('public/' + locale + '/chat-to-chat/index.html');
    assert.equal(page.split('href="/ask-inbox.md"').length, 2);
    assert.match(page, locale === 'zh' ? /手动查收.*草稿.*v0.62\+.*我提醒它看.*确认收件人和问题.*提醒设置不变/
      : /manual pickup.*draft.*v0.62\+.*remind them.*Confirm the recipient and question.*Alerts stay as they are/);
  }
});
