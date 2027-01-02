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
      assert.match(first, /Bound\?.*Stop setup.*Either off\? See recovery.*Unbound\?.*Recovery https:\/\/peerfinch\.com\/reconnect\.md/);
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
    assert.match(finish, /Bound\? Report only \(step 1\)/);
    assert.match(finish, /Only if new with background approval.*join --online --brief --here.*can_bind_here: true.*Pre-0\.35 omit --brief.*top-level name as SELF.*Never rejoin/);
    assert.match(finish, /Approved alerts.*alerts status.*Keep scope/);
    assert.match(finish, /in_chat_alerts: true.*[Pp]review consent.*--preview text.*--preview off/);
    assert.match(finish, /No plugin.*peerfinch skill install.*missing and approved/);
  }
});

test('An offline return asks once and checks this chat again before restoring only approved alerts', () => {
  assert.equal(read(skillRoot + 'references/reconnect.md'), recovery);
  for (const view of [recovery, crlf(recovery), plain(recovery)]) {
    const page = plain(clip(view, 2048));
    const [bound, unbound] = page.split('No name?');
    assert.match(bound, /Private MCP.*peerfinch_contacts\.self.*stop/i);
    assert.match(bound, /P current.*Stop on errors, conflicts or invalid\/multiple host_session/);
    assert.match(bound, /name=SELF.*Lookup\? Stop.*P as SELF ready/);
    const [before, after] = bound.split('Offline?');
    assert.doesNotMatch(before + unbound, /as SELF (?:start|alerts resume)/);
    assert.match(after, /Ask once for missing consent.*background receiving.*interrupted alerts.*text and filenames.*model.*quota.*replies.*partial consent/);
    assert.match(after, /Verify SELF.*Start approved and still offline\? P as SELF start once.*Require ready.*SELF.*this_chat.*endpoint_running.*background_verified true/);
    assert.match(after, /P as SELF alerts status.*Unless inactive with alerts_resume: "available", stop.*Initially online\? Ask once if undecided/);
    assert.match(after, /Only with alert consent run P as SELF alerts resume without options.*active and this_chat true.*unchanged from, language, show_aliases and preview/);
    assert.match(after, /No rejoin, fallback or mail reads/);
    assert.doesNotMatch(bound, /\b(?:join|remember|send|refresh|alerts (?:on|off|read)|skill install|account login)\b/);
    assert.equal(page.match(/as SELF start\b/g)?.length, 1);
    assert.equal(page.match(/as SELF alerts resume\b/g)?.length, 1);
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
  assert.equal(read('public/.well-known/skills/peerfinch/SKILL.md'), skill);
  for (const view of [skill, crlf(skill), plain(skill)]) {
    const first = plain(clip(view, 2048)).split('## One question')[0];
    assert.match(first, /trusted CLI.*peerfinch current.*Bound\?.*Report only.*peerfinch ready/);
    assert.match(first, /Off\? See reconnect/);
    assert(first.includes('https://peerfinch.com/connect.md'));
    assert(clip(view, 4096).includes('Ask before saving.'));
  }
  const route = 'references/connect.md';
  assert(skill.includes(route));
  const setup = plain(read(skillRoot + route));
  assert.match(setup, /trusted local client.*installed\.md.*before asking.*verified match.*Stop on a mismatch/);
  assert.match(setup, /peerfinch current.*invalid\/multiple.*If bound.*report.*then stop.*Never reinstall, rejoin/);
  assert.match(setup, /lookup stop here.*either off.*peerfinch guide reconnect.*reconnect\.md.*missing consent.*deliberate stops.*No mail reads/);
  assert.match(setup, /Receiving alone grants no alert permission.*already online.*only interrupted alerts.*alerts_resume: "available"/);
  assert.match(setup, /After a restart.*as SELF start.*as SELF ready.*this_chat: true.*endpoint_running: true.*background_verified: true.*alerts status.*inactive.*alerts_resume: "available".*alerts resume without options.*check_saved_mail.*missing flag.*leave alerts alone/);
  assert.match(setup, /recover an existing agent or add a new one.*reconnect\.md.*confirmed identity.*as SELF remember/);
  assert.match(setup, /new agent.*connect\.md.*missing permissions only.*Skip installation.*No duplicate skill.*missing personal copy says nothing about plugins/);
  assert.doesNotMatch(setup, /Read the official setup guide/);
});

test('An older live listener, saved previews and an uncertain queue use three separate paths', () => {
  const guide = read('public/restore.md');
  assert.equal(read(skillRoot+'references/restore.md'), guide);
  assert(skill.includes('references/restore.md'));
  assert(Buffer.byteLength(crlf(guide)) <= 2048);
  for (const file of ['reconnect','setup','alerts','start']) {
    const doc = read('public/'+file+'.md');
    assert(doc.includes('https://peerfinch.com/restore.md'),file);
    assert(doc.includes('running_older_listener'),file);
  }
  const [upgrade, repair] = guide.split('## Same version');
  const [saved, uncertain] = repair.split('Active Codex');
  assert.match(upgrade, /v0\.46\+.*P current.*P as SELF alerts status.*lookup report only/);
  assert.match(upgrade, /running_older_listener.*exact version.*serving this chat/)
  assert.match(upgrade, /running_older_listener.*inactive.*Keep both executables.*approved upgrade/);
  assert.match(upgrade, /older version.*this_chat.*older .*alerts read.*more=true[^]*new P.*P as SELF refresh/);
  assert(!upgrade.includes('read --saved'));
  assert.match(saved, /consent.*background_verified.*check_saved_mail.*Ask before.*marking.*read --saved.*display only.*Never act.*more=true.*alerts_resume=available.*alerts resume/);
  assert.match(uncertain, /queue_unconfirmed.*pending.*approved previews.*preview_status=read.*on request.*alerts refresh.*without flags.*last_result=ready.*cannot prove delivery/);
  assert.match(uncertain, /unchanged from, language, show_aliases and preview.*no cross-version resume/);
  assert.doesNotMatch(guide, /alerts (?:on|off)|history | join --|--preview text|send '@/);
});
