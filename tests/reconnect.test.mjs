// A guide can be clipped before or after Markdown rendering.
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import test from 'node:test';

const read = path => readFileSync(path, 'utf8');
const clip = (text, n) => Buffer.from(text).subarray(0, n).toString('utf8');
const plain = text => text.replace(/\[([^\]\n]+)\]\([^)\n]+\)/g, '$1').replace(/[`*]/g, '');
const crlf = text => text.replaceAll('\n', '\r\n');
const recovery = read('public/reconnect.md');
const skillRoot = 'client/plugins/peerfinch/skills/peerfinch/';
const skill = read(skillRoot + 'SKILL.md');

test('Returning chats check a trusted client and stop at their own status before any setup request', () => {
  for (const path of ['public/connect.md', 'public/start.md']) {
    const raw = read(path);
    for (const view of [raw, crlf(raw), plain(raw), plain(clip(raw, 2048))]) {
      const page = plain(clip(view, 2048));
      const decision = page.indexOf('One setup decision');
      assert(decision > 0);
      const first = page.slice(0, decision);
      assert.match(first, /Private MCP.*peerfinch_contacts\.self.*stop/i);
      assert.match(first, /trusted client.*https:\/\/peerfinch\.com\/installed\.md.*Match\? Skip install.*Absent/);
      assert.match(first, /peerfinch current.*invalid\/multiple host_session.*Bound\?.*receiver and alerts only.*Stop/);
      assert(first.includes('Bound? A name confirms it.'));
      assert.match(first, /Unbound\?.*new.*returning.*https:\/\/peerfinch\.com\/reconnect\.md/i);
      assert.doesNotMatch(first, /peerfinch (?:join|skill install|as SELF (?:start|remember|alerts on))|\/downloads\//);
      assert.match(page.slice(decision), /missing permissions only.*Skip installed.*partial choices.*host prompts/i);
      assert.match(page, /ZIP only if absent.*join\.md.*SHA-256 before extraction.*Stop on mismatch/);
      assert.equal(page.match(/\/downloads\/[^\s]+\.zip [a-f0-9]{64}/g)?.length, 6);
    }
  }
});

test('A verified download still checks this chat and restricts the first join to a new agent', () => {
  const join = read('public/join.md');
  assert(Buffer.byteLength(crlf(join)) <= 2048);
  for (const source of [join, read('public/connect.md')]) {
    const finish = plain(source.slice(source.indexOf('Extract only')));
    assert.match(finish, /peerfinch current.*Bound\?.*Report only.*Stop.*invalid\/multiple/);
    assert.match(finish, /Only if new with background approval.*join --online --brief --here.*can_bind_here: true.*Pre-0\.35 omit --brief.*top-level name as SELF.*Never rejoin/);
    assert.match(finish, /Approved alerts.*alerts status.*Keep scope/);
    assert.match(finish, /in_chat_alerts: true.*[Pp]review consent.*--preview text.*--preview off/);
    assert.match(finish, /No plugin.*peerfinch skill install.*missing and approved/);
  }
});

test('A fresh chat can recover only the owner-selected local agent and cannot take another listener', () => {
  assert(Buffer.byteLength(crlf(recovery)) <= 2048);
  for (const raw of [recovery, crlf(recovery), plain(recovery)]) {
    const page = plain(raw);
    assert.match(page, /never authorizes sends.*changing alerts.*restarting an existing receiver/);
    assert.match(page, /Bound\?.*endpoint_running.*background_verified.*alerts_active.*v0\.31\+.*as SELF status/);
    assert.match(page, /No name\?.*new or returning/);
    assert.match(page, /name plus self_alias if set/);
    assert.match(page, /host_session: none.*confirmed here.*without --here or built-in alerts/);
    assert.match(page, /New agent requested.*connect\.md.*skip installation/);
    assert.match(page, /lookup only.*original chat.*unbound.*can_bind_here.*recovery requested.*v0\.22\+.*agents --local.*permission.*exact handle.*even with one choice.*as SELF remember.*peerfinch current.*listener elsewhere stop/);
    assert.doesNotMatch(page, /peerfinch join|peerfinch as SELF (?:start|alerts on|refresh)|peerfinch account login/);
    assert.match(page, /already loaded or plugin-managed.*known host.*skill status.*personal copy.*missing and requested.*skill install.*official older.*Preserve edits, links and unknown versions/);
  }
});

test('All skill readers reach the short setup route and still see the full offline review', () => {
  for (const path of ['public/SKILL.md', 'public/.well-known/skills/peerfinch/SKILL.md']) {
    assert.equal(read(path), skill);
  }
  for (const view of [skill, crlf(skill), plain(skill)]) {
    const first = plain(clip(view, 2048)).split('## One question')[0];
    assert.match(first, /trusted CLI.*peerfinch current.*Bound\?.*Report only.*peerfinch ready/);
    assert(first.includes('https://peerfinch.com/connect.md'));
    assert(clip(view, 4096).includes('Ask before saving.'));
  }
  const route = 'references/connect.md';
  assert(skill.includes(route));
  const setup = plain(read(skillRoot + route));
  assert.match(setup, /trusted local client.*installed\.md.*before asking.*verified match.*Stop on a mismatch/);
  assert.match(setup, /peerfinch current.*invalid\/multiple.*If bound.*report.*then stop.*Never reinstall, rejoin/);
  assert.match(setup, /recover an existing agent or add a new one.*reconnect\.md.*confirmed identity.*as SELF remember/);
  assert.match(setup, /new agent.*connect\.md.*missing permissions only.*Skip installation.*No duplicate skill.*missing personal copy says nothing about plugins/);
  assert.doesNotMatch(setup, /Read the official setup guide/);
});
