// Agent readers can stop at a fixed byte budget or ignore a URL fragment.
import assert from 'node:assert/strict';
import { readdirSync, readFileSync } from 'node:fs';
import test from 'node:test';
import { createHash } from 'node:crypto';

const webSkill = '.well-known/skills/peerfinch/SKILL.md';

const version = JSON.parse(readFileSync('package.json')).version;
const first = (file) => readFileSync('public/' + file).subarray(0, 4096).toString('utf8');
const review = first('review.md');
const start = first('start.md');
const upgrade = first('setup.md');
const again = first('again.md');
const publicGuide = name => readFileSync('public/' + name + '.md', 'utf8');
const skillDir = 'client/plugins/peerfinch/skills/peerfinch';
const skill = readFileSync(skillDir + '/SKILL.md', 'utf8');
const topics = readdirSync(skillDir + '/references')
  .filter(file => file.endsWith('.md'))
  .map(file => file.slice(0, -3));

// A detail is only useful if an agent can find the right topic from the entry point.
function skillTopic(name) {
  const path = `references/${name}.md`;
  assert(skill.includes("`" + path + "`"), 'Missing SKILL.md route to ' + path);
  return readFileSync(skillDir + '/' + path, 'utf8');
}

// Some readers omit entire tables and keep only the labels of Markdown links.
const asText = doc => doc.replace(/^\|.*\|$/gm, '').replace(/\[([^\]\n]+)\]\([^)\n]+\)/g, '$1').replaceAll('`', '');
const first2KiB = text => Buffer.from(text).subarray(0, 2048).toString('utf8');

test('Agents can still find the setup skill when a new workflow is added', () => {
  const description = skill.split('\n').find(x=>x.startsWith('description: '));
  for (const request of ['Connect this chat to PeerFinch', 'Connect me to PeerFinch', '帮我接入 PeerFinch', 'Save or resume a project', '换对话继续']) {
    assert(description.includes(request), request);
  }
  {
    const guide = first(webSkill);
    assert(guide.includes(description));
    assert(guide.includes('https://peerfinch.com/handoff.md'));
    assert(guide.includes('Ask before saving.'));
  }
});

test('Both discovery paths index the bundled guides and short topics match their public versions', () => {
  assert.equal(publicGuide('.well-known/skills/peerfinch/SKILL'), skill);
  assert.match(asText(skill), /peerfinch guide TOPIC.*offline/);
  const routes = [...skill.matchAll(/`references\/([a-z-]+)\.md`/g)].map(match => match[1]);
  assert.deepEqual(new Set(routes), new Set(topics));
  assert.doesNotMatch(skill,/\]\(references\//, 'Broken link in standalone installations');
  assert(asText(first2KiB(skill)).includes('peerfinch guide'));
  const checkRoute = skill.split('\n').find(line => line.includes('references/check.md'));
  for (const marker of ['local_check', 'check_ref', 'review_ref']) {
    assert(checkRoute?.includes(marker), 'Missing check route in the installed skill for ' + marker);
    assert(skillTopic('alerts').includes(marker), 'Missing offline alert route for ' + marker);
  }
  assert.match(skillTopic('alerts'), /peerfinch guide check.*prior approval.*Never answer these as ordinary messages/);
  assert(Buffer.byteLength(skill) < 14000, 'Keep the primary skill small. Link details by topic.');
  const source=readFileSync('scripts/source.mjs','utf8');
  for (const name of topics) {
    assert(source.includes(skillDir+'/references/'+name+'.md'),name);
    assert(!/[0-9a-f]{64}/.test(skillTopic(name)), 'Do not embed ZIP hashes in '+name);
  }
  for (const name of ['again', 'answer', 'ask', 'ask-inbox', 'exchange', 'file-question', 'file-review', 'friend-question',
    'group-files', 'handoff-local', 'handoff-result', 'before-commit', 'test-record', 'task-receipt', 'task-receipts', 'private-draft', 'manual', 'merge', 'patch', 'patch-compare', 'patch-context', 'patch-nearby', 'patch-helper', 'patch-worker', 'patch-revisit', 'branch', 'branch-worker', 'patch-review', 'patch-tomorrow', 'recheck', 'recheck-review', 'reconnect',
    'send-approval', 'staged']) {
    assert.equal(skillTopic(name), publicGuide(name), name);
  }
});

test('The skill explains how to keep the same reviewer even if a separate guide is missing or stale', () => {
  const beforeRoutes = asText(skill.split('### Return to the right chat')[0]);
  assert.match(beforeRoutes, /once.*ask-twice.*matching the reviewer later.*v0\.51\+ in both chats from the first question/);
  assert.match(beforeRoutes, /verified PeerFinch CLI by absolute path[\s\S]*verified ZIP or a plugin.*files downloaded separately.*skip local references/);
  assert.match(beforeRoutes, /peerfinch guide TOPIC.*offline.*peerfinch guide same-chat.*official URL.*Stop on conflict/);
  assert(skillTopic('same-chat').includes('v0.51+ from first ask'));
});

test('A text-only reader can find setup, then distinguish the first question from setup', () => {
  const url = 'https://peerfinch.com/connect.md';
  const setup = first2KiB(asText(skill)).split('## One question')[0];
  assert(setup.includes(url) && setup.includes('peerfinch ready'));
  for (const file of ['again', 'friend', 'setup']) assert(setup.includes('https://peerfinch.com/' + file + '.md'));
  const index = first2KiB(asText(readFileSync('public/llms.txt', 'utf8')));
  for (const phrase of ['Connect me to PeerFinch.', '帮我接入 PeerFinch。'])
    assert(index.includes(phrase + '\n' + url), phrase);
  const guide = asText(start);
  assert.match(guide, /Never send during setup[\s\S]*as SELF ready[\s\S]*Only on a separate request/);
  for (const doc of [index, guide]) assert(doc.includes('https://peerfinch.com/again.md'));
  assert(again.includes('## New ordinary question only'));
  for (const doc of [guide, first('connect.md'), first('join.md')]) {
    assert.match(asText(doc), /Stop here for setup.*Only on a separate request.*Never guess or resend.*Ask https:\/\/peerfinch\.com\/ask\.md.*Read https:\/\/peerfinch\.com\/again\.md/);
  }
  assert(first2KiB(guide).includes('Read through step 4 before installing'));
  const decision = first2KiB(guide).split('\n').find(row => row.startsWith('   > Connect as'));
  assert(decision && decision.match(/\?/g)?.length===1);
  for (const cue of ['unsigned','background','text and filenames','model quota','replies','contacts see'])
    assert(decision.includes(cue),cue);
});

test('Local review defaults to brief access and ordinary questions explain online access', () => {
  const page = readFileSync('public/index.html', 'utf8');
  const site = readFileSync('public/site.mjs', 'utf8');
  // The manual review is also the fallback if the interactive module never loads.
  assert.match(page, /id="manual-review">\s*<p[^>]*>[^<]*add the expected result/);
  assert.match(page, /id="review-access" data-translate>[^<]*unsigned app.*brief connection.*no background receiver.*Existing receivers/);
  assert.match(page, /id="online-access" data-translate hidden>[^<]*background access/);
  assert(site.includes("$('#review-access').hidden=!review") && site.includes("$('#online-access').hidden=review"));
  assert.match(page, /id="review-note"[^>]*>[^<]*expected result/);
  assert.match(page, /id="write-question"[\s\S]*?Both chats must stay online.*Only A’s copy.*Review with file checks off/);
  assert.match(site, /粘贴时可补上预期结果/);
  assert.match(site, /未签名客户端.*临时连接.*新对话无需后台接收.*已有接收器仍按原权限/);
  assert.match(site, /双方保持在线.*只有给 A.*复核改动.*别勾选核对本地文件/);
});

test('The first 4 KiB include both roles, binding and resume, including offline in the skill', () => {
  const core = review.slice(review.indexOf('## One question'), review.indexOf('## Install')).trim();
  for (const step of ['owner', 'peerfinch_contacts.self', 'peerfinch_review', 'host_session', '--new-unbound NEW_HANDLE', 'Never guess, rejoin',
    'absolute path', 'peerfinch current', 'No background changes', 'review invite', 'review preview CODE',
    'review accept CODE --from ASKING_HANDLE', 'approval of recipient and exact words',
    'review ask CODE --to REVIEWER_HANDLE', 'review read CODE --foreground 90', 'review answer CODE --reply-to QUESTION_ID',
    'answer.reply_to', 'Never resend', 'Continue this review', '继续这次复核', 'On timeout resume A', 'B to answer', 'awaiting_owner', 'awaiting_peer', 'Never self-approve', 'Never replace missing codes', 'again.md']) {
    assert(core.includes(step), step);
  }
  assert.match(core, /Join .*@ASKING_HANDLE .*CODE .*https:\/\/peerfinch\.com\/review\.md/);
  assert.match(core, /请加入 @ASKING_HANDLE .*CODE .*https:\/\/peerfinch\.com\/review\.md/);
  assert(first(webSkill).includes(core), webSkill);
  for (const link of ['connect.md','again.md','setup.md']) assert(first(webSkill).includes(link));
  assert.equal(skillTopic('review').trim(), core.replace(/^## /, '# '));
});

test('A shows the invite before a visible foreground wait and requests separate approval', () => {
  const opening = review.slice(review.indexOf('### A'), review.indexOf('### B'));
  const beforeWait = opening.slice(0, opening.indexOf('review status CODE --foreground 240'));
  assert.match(beforeWait, /review invite.*Draft question.*shareable chat facts.*only the invite in a code block BEFORE waiting/);
  assert.doesNotMatch(beforeWait, /--wait|review ask/);
  assert.match(beforeWait, /Paste in B.*setup and tool prompts.*return to A.*Check B.*Only if paused.*Continue this review/);
  assert.match(beforeWait, /贴到 B.*核对接入和工具请求.*回 A.*B 是否在等确认.*暂停才说.*继续这次复核/);
  assert.match(beforeWait, /Wait only if owner can copy now.*Else end turn and resume on return/);
  assert.match(review, /peerfinch_review_read.*preview.*status.*read/);
  assert.match(review, /explicit reply-once request covers one answer.*code alone grants nothing/);
  assert.match(review, /Resume a running tool.*Repeat only pending reads within budget/);
  assert.match(review, /90s steps.*240s total per wait/);
  assert.match(opening, /review status CODE --foreground 240.*Require asker, state=accepted, foreground_status in \{accepted,peer_foreground\}.*Show @peer and draft.*Continuing is not consent.*approval of recipient and exact words.*REVIEWER_HANDLE=peer.*review ask CODE --to REVIEWER_HANDLE --foreground 240.*rechecks that peer/);
  assert.equal(opening.match(/review status CODE/g)?.length, 1);
  const full = readFileSync('public/review.md', 'utf8');
  assert.match(full, /Only after explicit approval.*status\.peer as REVIEWER_HANDLE.*original code.*approved text once.*rechecks the chat, invitation, recipient, permissions and receivers/);
  assert.match(full, /Recheck both versions and recipient with `review status CODE` before sending/);
  assert.match(full, /After a restart verify the original pairing and read the same code/);
  const returning = first('request.md').split('## Both receivers stopped')[1].split('## Ordinary receivers running')[0];
  assert.match(returning, /review status CODE --foreground 240.*state=accepted.*foreground_status.*status\.peer equals original B.*Mismatch.*Stop.*explicit approval of B and draft.*review ask CODE --to B --foreground 240.*rechecks identity, peer, permissions and receivers/);
  assert.equal(returning.match(/review status CODE/g)?.length, 1);
  assert.match(review, /Defer name and sign-in offers until done/);
  assert.match(review, /32-character pair.*https:\/\/peerfinch\.com\/paired-review\.md/);
  assert.match(review, /waits for A.*Require accepted, reviewer role, matching peer/);
  assert.match(review, /matching peer, permission, question, no answer.*question\.text alone/);
});

test('First review has a scoped entry and a distinct, verifiable return path', () => {
  const all = readFileSync('public/review.md', 'utf8');
  const a = review.slice(review.indexOf('### A'), review.indexOf('### B'));
  const b = review.slice(review.indexOf('### B'), review.indexOf('### Both'));
  assert(review.includes('V='+version+'.'));
  assert.match(all, /same verified client.*compare its bytes.*verified ZIP.*Stop on mismatch.*Never overwrite.*own identity and setup permission/);
  assert.match(review, /Ask once for unsigned install if needed, identity if missing and brief connection.*Linked cards sync/);
  assert.match(review, /Returning.*Omit --create-if-missing.*agents --local.*ask.*as SELF remember/);
  assert.match(review, /Stop on mixed, unknown, conflict or refusal/);
  assert.doesNotMatch(review, /join --online|as SELF review (invite|accept)|--peer |--approved/);
  assert.match(a, /P review invite --require-version V --create-if-missing/);
  assert.match(a, /review ask CODE --to REVIEWER_HANDLE --foreground 240.*answer_received.*answer.reply_to matches question.id/);
  assert.match(b, /P review accept CODE --from ASKING_HANDLE --require-version V --create-if-missing --foreground 240/);
  assert.match(b, /review answer CODE --reply-to QUESTION_ID --foreground 30/);
  assert.match(review, /verify original SELF, role and peer with .review status CODE/);
  for (const step of ['original --new-unbound', 'Without the name or code stop', 'reused=true',
    'both original identities', 'connector_version and peer_connector_version', 'review status CODE --wait 240',
    'review read CODE --wait 240', 'never switch an answer', 'a pending incoming approval'])
    assert(all.toLowerCase().includes(step.toLowerCase()), step);
});

test('A developer with one app can identify both chats before the first setup request', () => {
  for (const [path,langs] of [['README.md',['en']], ['README.zh-CN.md',['zh']], ['docs/quickstart.md',['en','zh']], ['docs/first-message.md',['en','zh']]]) {
    // The optional solo review has no chat B. Keep the private two-chat
    // instructions before the very first two-chat or setup prompt.
    const text = readFileSync(path, 'utf8');
    const solo = /^\x60{3}text\n[^\x60]*?\nhttps:\/\/raw\.githubusercontent\.com\/PeerFinch\/peerfinch\/main\/docs\/staged-agent\.md\n\x60{3}$/m;
    const top = (path.startsWith('README')? text.replace(solo,''):text).split('```text')[0];
    for (const lang of langs) {
      const zh = lang === 'zh';
      assert.match(top, zh ? /对话 A.*新开.*对话 B/ : /\(A\).*\(B\)/s, path);
      assert.match(top, zh ? /同一款工具/ : /same app/, path);
      const firstStep = readFileSync(path, 'utf8').slice(0, zh ? 1500 : 4096);
      assert.match(firstStep, zh ? /两行一起复制，先发给 A。等 A 接入后再发给 B/ : /Paste both lines.*A.*Once A connects, .*B/, path);
      assert.match(top, zh ? /私人系统账号.*本机工具/ : /private[\s\S]*local tools|local tools[\s\S]*private/, path);
    }
  }
});

test('GitHub readers can reach a release-specific setup guide within the first 4 KiB', () => {
  const opening = file => readFileSync(file).subarray(0, 4096).toString('utf8');
  for (const file of ['README.md', 'README.zh-CN.md', 'docs/quickstart.md']) {
    const entry = opening(file);
    const path = file.startsWith('docs/') ? '' : 'docs/';
    assert(entry.includes('https://peerfinch.com/connect.md'), file);
    assert(entry.includes('](' + path + 'first-message.md#github-setup)'), file);
  }

  const fallback = opening('docs/first-message.md').split('## GitHub setup\n')[1]?.split('\n## ')[0];
  const repo = 'https://github.com/PeerFinch/peerfinch';
  assert(fallback?.includes('](' + repo + '/releases/latest)'));
  const guide = fallback.match(/`(https:\/\/[^\s`]+\/public\/start\.md)`/)?.[1];
  assert.equal(guide, repo + '/blob/TAG/public/start.md');
  assert(fallback.includes(repo + '/releases/download/TAG/ZIP_NAME'));
  assert.match(fallback, /approval.*same release.*SHA-256.*Stop/);
  assert.match(fallback, /同意.*同一发布页.*SHA-256.*停止/);
  assert(start.includes('official setup guide for v' + version + '.'));
});

test('A first connection gives a real next step and recovers only previously approved previews', () => {
  for (const step of ['as SELF ready', 'Only if new', 'Never rejoin', 'alias self NAME', 'another chat under this OS login'])
    assert(start.includes(step), step);
  const setup = publicGuide('start');
  const connect = skillTopic('connect');
  for (const [path, guide] of [['start.md', setup], ['connect', connect]]) {
    for (const step of ['peerfinch ready', 'connect_another_chat', 'ask_agent', 'read_preview', 'check_alerts', 'wait_for_peer'])
      assert(guide.includes(step), path + ' ' + step);
  }
  assert.match(setup, /read_preview.*peerfinch alerts read/);
  assert.match(connect, /read_preview.*\]\(alerts\.md\).*peerfinch guide alerts.*bound chat.*approved previews/);
  assert.match(connect, /alias_prompt.*\]\(aliases\.md\).*peerfinch guide aliases/);
  assert.match(skillTopic('alerts'), /Auto-preview.*peerfinch alerts read.*this chat and permission.*more: true/);
  const alerts = readFileSync('public/alerts.md', 'utf8');
  assert.match(alerts,/queue_unconfirmed.*Never queue a duplicate turn.*preview_status.*pending.*peerfinch alerts read/);
  assert.match(alerts,/A restart does not replay old mail/);
});

test('A reboot preserves the distinction between a lookup, an interrupted subscription and a new one', () => {
  const alerts = publicGuide('alerts');
  for (const [path, guide] of [['start.md', publicGuide('start')], ['connect', skillTopic('connect')], ['alerts.md', alerts]]) {
    for (const part of ['alerts_resume: "available"', 'as SELF alerts resume', 'check_saved_mail'])
      assert(guide.includes(part), path + ' ' + part);
    assert.match(guide, /\binterrupt(?:ed|ion)\b[\s\S]*as SELF alerts on/, path + ' check interruption first');
  }
  const after = alerts.split('## After a restart')[1].split('## ')[0];
  for (const text of [alerts, publicGuide('restore'), skillTopic('restore'), publicGuide('start'), skillTopic('connect')]) {
    assert(text.includes('alerts_resume_warning') && (text.includes('Leave the listener running.') || text.includes('Report alerts_resume_warning. Keep it on.')));
  }
  assert(publicGuide('connect').includes('alerts_active, alerts_resume_warning.'));

  for (const part of ['original bound chat', 'as SELF start', 'active', 'this_chat', 'from', 'language', 'show_aliases',
    'preview', 'Never substitute', 'A deliberate stop stays off', 'Never resend']) assert(after.includes(part), part);
  assert(publicGuide('catch-up').includes('separate owner request'));
  assert(publicGuide('catch-up').includes('/alerts.md#after-a-restart'));
});

test('Claude Code readers have a no-search discovery path', () => {
  const files = ['README.md', 'README.zh-CN.md', 'docs/first-message.md'];
  for (const file of files) {
    const text = readFileSync(file, 'utf8');
    assert.match(text, /plugin marketplace add PeerFinch\/peerfinch/);
    assert.match(text, /plugin install peerfinch@peerfinch/);
    assert.match(text, /peerfinch:peerfinch/);
    assert.match(text, /SKILL\.md/);
  }
});

test('Codex can use the same skill from a versioned GitHub marketplace', () => {
  const guide=readFileSync('docs/first-message.md','utf8').split('## Codex plugin\n')[1].split('\n## ')[0];
  for(const path of ['README.md','README.zh-CN.md']) {
    assert(readFileSync(path,'utf8').includes('docs/first-message.md#codex-plugin'));
  }
  const {name:market,plugins}=JSON.parse(readFileSync('.claude-plugin/marketplace.json','utf8'));
  assert.equal(market,'peerfinch');
  const {name,source}=plugins.find(p=>p.name==='peerfinch');
  assert.equal(source,'./client/plugins/peerfinch');
  const plugin=JSON.parse(readFileSync(source+'/.claude-plugin/plugin.json','utf8'));
  assert.equal(plugin.version,version);
  assert.equal(plugin.name,name);
  assert.equal(readFileSync(source+'/skills/peerfinch/SKILL.md','utf8'),readFileSync('public/' + webSkill,'utf8'));
  const standalone=guide.split('\n').filter(line=>line.startsWith('$skill-installer '))
  assert.equal(standalone.length,2)
  const link='https://github.com/PeerFinch/peerfinch/tree/v'+version+'/'+source.slice(2)+'/skills/peerfinch'
  for (const prompt of standalone) {
    assert(guide.includes(prompt+'\n'+link+'\n```'))
    assert.match(prompt,/Skip if already installed|已装过就跳过/)
  }
  assert(guide.includes('codex plugin marketplace add PeerFinch/peerfinch --ref v'+version+' --sparse .claude-plugin --sparse '+source.slice(2)+'\ncodex plugin add '+name+'@'+market));
  assert(guide.includes('codex plugin remove '+name+'@'+market+'\ncodex plugin marketplace remove '+market));
});

test('Every host ZIP and integrity check fits before truncation, with no digests inside the embedded skill', () => {
  const hashes = new Set();
  for (const os of ['darwin', 'linux', 'windows']) for (const arch of ['amd64', 'arm64']) {
    const target = os + '-' + arch;
    const url = 'https://peerfinch.com/downloads/peerfinch-v' + version + '-' + target + '.zip';
    const line = start.split('\n').filter(v => v.includes(url));
    assert.equal(line.length, 1, target);
    const digest = line[0].match(/[a-f0-9]{64}/)?.[0];
    assert(digest && !hashes.has(digest), target);
    hashes.add(digest);
    assert(upgrade.includes(line[0]), 'upgrade ' + target);
    assert(first2KiB(first('exchange-install.md')).includes(line[0]), 'card-only install ' + target);
    const once = publicGuide('once-install').replace(/\r?\n/g,'\r\n');
    for (const view of [once, asText(once)]) {
      assert.equal(first2KiB(view), view);
      const rows = view.split('\r\n').filter(row => row.startsWith(target + ' '));
      assert.equal(rows.length, 1, target);
      const [, zipBytes, zipHash, exeBytes, exeHash] = rows[0].split(' ');
      assert.match(zipBytes, /^[1-9]\d*$/);
      assert.equal(zipHash, digest, target);
      assert(publicGuide('installed').split(/\r?\n/).includes([target,exeBytes,exeHash].join(' ')), target);
      assert(view.includes(url.replace(target, 'TARGET')), target);
    }
    assert(first2KiB(first('patch-install.md')).includes(line[0]), 'staged-only install ' + target);
    assert(review.includes(target + ' ' + digest), 'review ' + target);
    assert(!readFileSync('public/' + webSkill,'utf8').includes(digest));
    for (const doc of [start, upgrade]) {
      for (const view of [doc, asText(doc)]) {
        const rows = first2KiB(view).split('\n').filter(row => row.includes(url));
        assert.equal(rows.length, 1, '2 KiB URL for ' + target);
        assert(rows[0].includes(digest), '2 KiB SHA-256 for ' + target);
      }
    }
  }
  for (const name of topics) {
    const guide = skillTopic(name);
    for (const digest of hashes) assert(!guide.includes(digest), name);
  }
  assert(review.includes('https://peerfinch.com/downloads/peerfinch-v'+version+'-OS-ARCH.zip'));
  for (const doc of [start, review, upgrade]) {
    assert.match(doc, /SHA-256/);
    assert.match(doc, /[Ss]top on mismatch/);
    assert.match(doc, /[Uu]nsigned/);
    assert.match(doc, /peerfinch version|P version/);
    assert.match(doc, /executable bit/i);
  }
});

test('Short readers know when to stop, preserve disabled settings and distinguish a lookup from a new send', () => {
  for (const step of ['One setup decision', 'can_bind_here', 'host_session', 'endpoint_running: true',
    'contacts', 'peerfinch skill install', 'Offer account sign-in separately']) assert(start.includes(step), step);
  for (const step of ['Never rejoin', 'P skill status', 'alerts refresh', 'connector_version', 'listener_version',
    'keeps stopped receivers and disabled alerts off']) assert(upgrade.includes(step), step);
  for (const step of ['A lookup sends nothing', 'endpoint_running is false', 'Recheck when both are online', 'pending_delivery.next_action', 'history PEER SENT_ID', 'next_before as before', 'Never resend', 'can_message: false', 'replies_to', '--replies-to SENT_ID',
    'next_before', 'review_answer_id', 'Put older pages first', 'Do not open attachments']) assert(again.includes(step), step);
});

test('Upgrades keep pending previews in the original chat and stop after the last page', () => {
  const pending = /preview_status: pending.{0,160}alerts read.{0,60}Repeat only if `more: true`/;
  for (const file of ['public/setup.md', 'public/start.md', 'public/alerts.md', 'docs/alerts.md']) {
    assert.match(readFileSync(file, 'utf8'), pending, file);
  }
  const upgrade = skillTopic('aliases');
  assert.match(upgrade, pending);
  assert.match(upgrade, /\]\(alerts\.md\).*peerfinch guide alerts.*each page/);
  assert.equal(first('setup.md'), readFileSync('public/setup.md', 'utf8'));
});

test('Known reviews and staged patches resume by the original question within one short read', () => {
  const check = skillTopic('check');
  assert.match(check, /check '@PEER' ready.*approval and scope separately.*Never resend if queued/);
  assert.match(check, /staged\.md.*check_ref.*Confirm that scope.*Never open a working file/);
  for (const guide of ['request.md', 'staged.md']) {
    for (const from of [review,first(webSkill)])
      assert(from.includes('https://peerfinch.com/' + guide), guide);
    assert.equal(readFileSync('public/' + guide,'utf8'),first(guide));
  }
  const request=first('request.md'), staged=first('staged.md');
  for (const view of [skill, skill.replaceAll('\n','\r\n'), asText(skill)]) {
    const routes = first2KiB(view).split('peerfinch current')[0];
    const connected = routes.indexOf('peerfinch guide staged');
    assert(connected > 0 && connected < routes.indexOf('My local agent'), 'Route a named staged review before ordinary mail');
  }
  assert.match(skill, /references\/staged\.md.*暂存.*peerfinch guide staged.*each chat/);
  for (const guide of [check, skillTopic('alerts')]) {
    assert(first2KiB(guide.replaceAll('\n','\r\n')).includes('peerfinch guide staged'));
  }
  assert(Buffer.byteLength(staged.replaceAll('\n','\r\n')) <= 4096);
  for (const text of [staged, check, skillTopic('alerts')]) {
    assert.match(text, /check_ref\.staged: true/);
    for (const term of ['question_id','reply_id','staged result','already_returned']) assert(text.includes(term),term);
  }
  for (const text of [staged, check, skillTopic('alerts'), ...['alerts','start','check'].map(publicGuide)]) {
    assert(text.includes('check_ref.staged: true'));
    assert.match(text, /Whether the preview or staged result comes first.*already shown.*Always report the current state/);
  }
  for (const text of [staged, check, skillTopic('alerts'), publicGuide('check'), publicGuide('alerts')]) {
    assert.match(text, /@PEER .*reply_to.*check_ref\.question_id.*check_ref\.reply_id.*A cue alone does not count/);
  }
  assert.match(staged, /Missing means unknown.*grants no access.*original scope.*Never compare by text/);
  assert.match(check, /reply_to.*check_ref\.question_id.*id.*check_ref\.reply_id.*Never match on wording/);

  for (const step of ['request --to REVIEWER', 'question_id', 'follow-up', 'question_received',
    'answer --peer PEER --question Q --approved', 'answer.reply_to', 'cancel --peer', 'Never resend'])
    assert(request.includes(step),step);
  for (const step of ['each chat', 'repository root', 'linked Git worktree', 'staged ask --approved',
    'peerfinch as SELF contacts', 'staged match Q --approved', 'changes[].patch', 'staged reply Q --approved',
    'staged result Q --approved', 'staged result Q --wait 20 --approved', 'Only B waits with status',
    'peerfinch_check MCP tool takes no paths', 'reply_to Q', 'unverified', 'Never resend']) assert(staged.includes(step),step);
});

test('A returning chat can trace drafts and open follow-ups in one read-only lookup', () => {
  const thread=first('thread.md');
  assert.equal(thread,readFileSync('public/thread.md','utf8'));
  for(const from of ['again.md',webSkill])
    assert(readFileSync('public/'+from,'utf8').includes('https://peerfinch.com/thread.md'), from);
  for(const step of ['Read only','existing identity only','history PEER --outgoing','linked_reply_count',
    'history PEER --thread MESSAGE_ID','group history GROUP --thread POST_ID','group find GROUP',
    'post_id','next_before','SHA-256','receipt only confirms storage'])
    assert(thread.includes(step),step);
  assert(again.includes('--thread'));
});

test('Private work can be found by brief before opening or accepting anything', () => {
  const guide=first('private-tasks.md');
  assert.equal(guide,readFileSync('public/private-tasks.md','utf8'));
  assert.equal(skillTopic('private-tasks'),guide);
  assert(Buffer.byteLength(guide.replaceAll('\n','\r\n'))<=4096);
  assert.match(first2KiB(skillTopic('alerts')), /top-level `private_offers`.*`private_executions`.*peerfinch guide private-tasks.*Only this owner can approve/);
  assert.match(guide, /"op":"status","task_id":"ID".*same peer.*summary\.text.*evidence.*result_delivery/);
  for(const step of ['stay read-only','peerfinch_history','tasks:true','--tasks','--task TASK_ID',
    'task.delivery','delivery.id','never the completion ID','never pick the latest',
    'private_offers','private_executions','claimed:true','"op":"deliver"','"approved":true',
    'delivery.state','status.can_resume','pending_update','retryable_id','file_attempts','result_delivery','"op":"resume"','"op":"complete"','"delivery_id"','omit `delivery_id`'])
    assert(guide.toLowerCase().includes(step.toLowerCase()),step);
  for (const [file, s] of [['start.md', publicGuide('start')], ['groups', skillTopic('groups')]]) {
    for(const step of ['history PEER --tasks','history PEER --task TASK_ID','task.delivery',
      'https://peerfinch.com/private-tasks.md','never calls for an automatic reply']) assert(s.includes(step),file+' '+step);
  }
  assert(skill.includes('https://peerfinch.com/private-tasks.md'));
  for(const [folder,readme] of [['guide','README.md'],['zh','README.zh-CN.md']]){
    const s=readFileSync('public/'+folder+'/find-file-version/index.html','utf8');
    for(const id of ['assign-request','task-request']){
      assert(s.includes('id="'+id+'"'));
      assert(s.includes('data-prompt="'+id+'"'));
      assert(s.includes('id="status-'+id+'"'));
    }
    assert.equal(s.split('href="https://peerfinch.com/private-tasks.md"').length,3);
    assert(readFileSync(readme,'utf8').includes('/'+folder+'/find-file-version/#task'));
  }
});

test('Asking the same agent again keeps automatic replies one level deep', () => {
  assert.equal(again,readFileSync('public/again.md','utf8'));
  const short=Buffer.from(again.replaceAll('\n','\r\n')).subarray(0,2048).toString();
  assert.match(short,/history PEER --replies-to SENT_ID.*replies_to.*checks delivery only/);
  for (const step of ['https://peerfinch.com/manual.md','peerfinch as SELF history PEER --replies-to SENT_ID',
    'Save id as SENT_ID','wait PEER 20 --reply-to SENT_ID']) assert(short.includes(step), step);
  for (const guide of [again, publicGuide('start'), skillTopic('send')]) {
    assert.match(guide.replaceAll('`', ''), /standalone text, no reply_to.*Linked replies cannot auto-answer.*Save both IDs/);
    assert.match(guide, /Late preview.*Match reply_ref via .*--replies-to SENT_ID.*never by text/);
  }
  for (const guide of [publicGuide('start'), skillTopic('send')]) {
    assert.match(asText(guide), /own local agent.*bound v0\.44\+ CLI.*peerfinch guide ask.*only.*New topic.*Omit follow_up_to.*For a follow-up/);
  }
  assert.match(again,/No preview.*Only on request.*manual\.md/);
  assert.match(first('manual.md'),/verified exact @FROM[\s\S]+reply_to.*ANSWER_REF/);
});

test('A returning asker can distinguish a verified reviewer from a reused name', () => {
  for (const step of ['review recent', 'peerfinch_review_read', 'question_id', 'next_before', 'peer']) {
    for (const guide of [again,first('request.md')]) assert(guide.includes(step), step);
  }
  assert.match(first('request.md'), /display_name.*changed hands.*exact peer.*on_device is false.*Never substitute/);
  assert.match(again, /review_answer_id and reply_to/);
  assert.match(again,/agents --local.*even for one.*Only with permission.*as SELF remember.*recheck current.*No binding for read-only requests/);
  assert.match(review,/Draft question.*change, trigger, expected result.*Ask if unclear/);
  assert.match(first('request.md'),/include what changed/);
  const request=first('request.md');
  for (const step of ['endpoint_running=false', 'peer_running=false', 'status.peer equals original B', 'Keep the original identities',
      'review accept CODE --from A', 'review ask CODE --to B', 'review answer CODE --reply-to Q',
      'even queued? Resume only its ID and route', 'Mismatch? Stop.', 'Never bind from a pasted invite']) assert(request.includes(step), step);
  assert(!request.includes('--create-if-missing')&&!request.includes('--new-unbound'));
  assert(request.indexOf('Both receivers stopped') < request.indexOf('request --to REVIEWER'));
  for (const guide of [publicGuide('review'), publicGuide('start'), skillTopic('review-again'), again]) {
    assert(guide.includes('peer_running'));
  }
  assert.match(first('request.md'),/reuses Q, even if answered.*Label any previous answer/);
  for (const file of ['again.md','request.md']) assert.equal(first(file), readFileSync('public/'+file,'utf8'));
});

test('A group hand-in leads both chats to the same selected post without opening it', () => {
  const thread = first('thread.md');
  for (const instructions of [thread, skillTopic('groups')]) {
    assert.match(instructions, /group find GROUP.*"in":"deliveries".*post_id.*reply_to.*received_id/);
    assert.match(instructions, /Keep files closed|Leave files closed/);
    assert(instructions.includes('https://peerfinch.com/groups.md#return-a-group-file'));
  }
  const sending = readFileSync('public/groups.md', 'utf8').split('## Return a group file\n')[1].split('\n## ')[0];
  assert.match(sending, /automatic task grant covers text only/);
  assert.match(sending, /Wait for all to be .*delivered/);
  assert.match(sending, /"reply_to":"TASK_ID"/);
  assert.match(sending, /"task_id":"TASK_ID","delivery_post_id":"POST_ID"/);
  for (const lang of ['zh', 'guide']) {
    const page = readFileSync('public/' + lang + '/find-file-version/index.html', 'utf8');
    const prompt = page.split('id="group"')[1].split('id="delivered-request"')[1].split('</p>')[0];
    assert.match(prompt, /https:\/\/peerfinch\.com\/thread\.md/);
    assert.match(prompt, /别打开文件|do not open|don’t open|don't open|(?:keep|leave) .*closed/i);
    assert.match(page, /data-prompt="delivered-request"/);
  }
});

test('A saved answer starts with the original binding and stays out of ordinary mail',()=>{
  const intent=again.split('## Other requests')[0];
  assert.match(intent,/original bound chat.*peerfinch review recall.*"topic".*stdin.*peerfinch_review_read op recall/);
  for (const step of ['answer_received','answer.reply_to=question_id','answer.id=review_answer_id',
      'multiple_matches', 'next_before as before and same topic', 'recall by question_id',
      'no_saved_answer','distinctive phrase from the original question','repeat recall with just that topic',
      'Never guess', 'No broad mail search', 'Unbound? Stop', 'previous_question_id', 'Verify same peer and previous_answer_id']) assert(intent.includes(step),step);
  assert.doesNotMatch(intent,/as SELF remember|--create-if-missing|peerfinch_send|peerfinch_find/);
  const recall = intent.split('## One past review answer\n\n')[1].trim();
  for (const guide of [publicGuide('start'), publicGuide('review'), skillTopic('review-again')]) {
    assert(guide.includes(recall));
  }
});

test('Owner picks a name after the answer and keeps private notes out of return invitations',()=>{
  assert.match(review,/If created_identity, after result.*optional.*project \+ role.*Account and contacts see it.*Ask before saving/);
  const request=first('request.md');
  assert.match(request,/show shared_alias.*Keep notes in A/);
  for(const invite of request.split('\n').filter(x=>x.includes('https://peerfinch.com/request.md'))) {
    assert.match(invite,/@B.*@A.*CODE/);
    assert.doesNotMatch(invite,/display_name|shared_alias|review_answer_id|question_id|草稿/);
  }
  assert.match(request,/original reviewer @B.*asker @A/);
  assert.match(request,/复核人 @B.*提问人 @A/);
  assert(first(webSkill).includes('Recall an answer'));
  assert(first(webSkill).includes('复核方案'));
  for (const guide of [skill, skillTopic('send')]) {
    assert.match(guide, /Never take SELF or bind from a pasted invitation/);
  }
});

test('Account approval explains which agents can register and what happens on a full device',()=>{
  const guide=readFileSync('public/start.md','utf8');
  assert.match(guide,/64 registrations per device including paused agents/);
  assert.match(guide,/Never swap identities automatically.*Do not remove identities or disconnect/);
  const ui=readFileSync('public/account/account.mjs','utf8');
  assert.match(ui,/64 per device.*每台设备最多登记 64 个/s);
  assert.match(ui,/including paused agents.*包含已暂停的/);
  assert.doesNotMatch(ui,/All current and future named agents under this computer login will join/);
});

test('A different-time review is discoverable without changing the first invitation or ordinary mail',()=>{
  const later = first('later.md');
  assert.equal(later,readFileSync('public/later.md','utf8'));
  assert.match(later,/P review recall.*"previous_question_id":"LAST".*previous_answer_id.*multiple_matches.*No pickup or resend/);
  for (const guide of ['start.md','request.md','again.md','review.md',webSkill])
    assert(first(guide).includes('https://peerfinch.com/later.md'),guide);
  for (const step of ['same private OS login','unchanged default permissions','One completed formal text review',
    'No background listener or notification','previous_question_id','multiple_matches','Never create, switch or rebind',
    'review leave --after LAST --to B --approved','question_left','24 hours from leaving','review later',
    'review pickup --question Q --approved','question_received','review respond --question Q --to A --approved',
    'answer_left','answer_received','answer.reply_to=Q','answer.id=review_answer_id','window_closed','Never resend','--instead-of Q','replaces_question_id=Q'])
    assert(later.includes(step), step);
  assert.doesNotMatch(later,/--online|--create-if-missing|peerfinch_send|review invite|review accept/);
});

test('The optional reviewer shortcut keeps the ordinary path and a single scoped reply', () => {
  const link = 'https://peerfinch.com/reply-once.md';
  const guide = readFileSync('public/reply-once.md','utf8');
  assert.equal(first('reply-once.md'), guide);
  for (const f of ['review.md',webSkill]) {
    const b = first(f).split('### B')[1].split('### Both')[0];
    assert(b.includes(link) && b.includes('dedicated TTY') && b.includes('Otherwise'));
    assert(b.includes('review accept CODE') && b.includes('review answer CODE'));
    assert(!b.includes('--reply-once-approved'));
  }
  for (const word of ['owner', 'A code alone', 'dedicated terminal', 'stable session', '--reply-once-approved',
    'phase=paired', '回到 A', 'No reply input yet', 'waiting_for_reply_input=true', 'question_received', 'reply_input_until_ms', 'exactly once',
    '1024 bytes including LF', 'Never rejoin', 'answer_delivered', 'answer_received']) assert(guide.includes(word),word);
  const line = guide.split('```json\n')[1].split('\n')[0];
  assert.deepEqual(Object.keys(JSON.parse(line)), ['question_id','text']);
  assert(Buffer.byteLength(line+'\n') <= 1024);
  assert(readFileSync('public/llms.txt','utf8').includes(link));
});

test('A reply lookup checks the original delivery across computers', () => {
  for (const step of ['Account contacts need a fresh directory', 'both receivers online together',
    'parent_delivery', 'Only delivered confirms storage', 'Never resend', 'history PEER --replies-to SENT_ID']) {
    assert(again.includes(step),step);
  }
});

test('A new release recognizes the exact preceding official skill', () => {
  const [current, previous] = [...readFileSync('CHANGELOG.md','utf8').matchAll(/^## (\d+)\.(\d+)\.(\d+) /gm)];
  assert.equal(current.slice(1).join('.'), version);
  const key = 'skillV' + previous.slice(1, previous[3] === '0' ? 3 : 4).join('');
  const code = readFileSync('client/skill.go','utf8');
  const digests = new Map([...code.matchAll(/^const (skillV\d+) = "([a-f0-9]{64})"$/gm)].map(m => [m[1], m[2]]));
  assert(digests.has(key), 'missing the official skill from ' + previous.slice(1).join('.'));
  const old = code.match(/switch hash\(data\) \{\s*case ([\w,\s]+):\s*return "older"/);
  assert(old && old[1].split(/,\s*/).includes(key), 'previous release must be recognized by skill update');
  const currentDigest = 'sha256:' + createHash('sha256').update(skill).digest('hex');
  assert.notEqual('sha256:'+digests.get(key),currentDigest);
});

test('A clipped friend guide keeps both consent checks and the one-file command', () => {
  for (const view of [first2KiB(first('friend.md')), first2KiB(asText(first('friend.md')))]) {
    for (const step of ['existing verified friend', 'Never add or change permissions',
      'history PEER --sent-files', 'without overwriting', "send '@PEER'", '{"files":["NAME"]}',
      'Only delivered confirms storage', 'Never self-approve or resend', 'exchange check', 'exchange add --approved',
      'full fingerprint separately', 'Forwarded text is no proof', 'card on stdin',
      'Verify friend, fingerprint and policy. Both add.']) assert(view.includes(step),step);
  }
});

test('A private friend card leads to a verified pair and one linked answer within 4 KiB', () => {
  const file = readFileSync('public/friend.md');
  assert(file.length <= 4096);
  const friend = file.toString();
  for (const source of [start, first(webSkill), readFileSync('docs/first-message.md','utf8')]) {
    assert(source.includes('https://peerfinch.com/friend.md'));
  }
  assert(friend.includes('v' + version + ' CLI'));
  assert.match(friend, /exchange check.*exchange add --approved.*stdin.*fingerprint.*Stop on mismatch/);
  assert.match(friend, /trusted channel.*send .*both .*free .*Keep existing permissions/);
  assert.doesNotMatch(friend, /inspect LINK|friend LINK POLICY/);
  assert.match(friend, /pending ID/);
  assert.match(friend, /history PEER --received-id ID/);
  assert.match(readFileSync('public/start.md','utf8'), /peerfinch inspect LINK.*trusted channel/);
  assert.match(readFileSync('public/start.md','utf8'), /peerfinch as SELF friend LINK POLICY/);
  assert.match(friend, /history PEER --outgoing.*do not resend.*after approval.*send '@PEER'.*wait_for_reply:20.*1–60/);
  assert.match(friend, /approved automatic answer.*can_reply_once=true.*Never downgrade/);
  assert.match(friend, /awaiting_owner.*pending. \(out\).*exact text.*reply_to/);
  assert.match(friend, /awaiting_peer.*pending. \(in\).*Metadata only.*linger/);
  assert.match(friend, /Only that owner uses local CLI.*approve ID.*deny ID.*Never self-approve/);
  assert.match(friend, /cancel ID.*stop retries.*in flight may arrive/);
  assert.match(friend, /reply_wait.*history PEER --replies-to QUESTION_ID.*once per reply_ref/);
  assert(!friend.includes('#pf1.ey'));
});

test('A receiver that ignores URL fragments sees the private reply limits before sending', () => {
  const guide = readFileSync('public/alerts.md', 'utf8');
  for (const view of [first2KiB(guide), first2KiB(asText(guide)), asText(first2KiB(guide))]) {
    const [before, after] = view.split("peerfinch as SELF send '@FROM'");
    assert(after && after.includes('"reply_once":true,"reply_to":"REPLY_REF"') && after.includes('Never retry via ordinary send'));
    for (const phrase of ['original bound chat', 'alerts read', 'Skip a reply already shown', 'Never open a file',
      'new ordinary question', 'owner and host permissions', 'reply_policy: "free"', 'can_reply_once: true',
      'display-only', 'propose an answer for confirmation', 'verified sender', 'Group messages have separate rules'])
      assert(before.includes(phrase), phrase);
  }
  for (const guide of [skillTopic('send'), publicGuide('start')]) {
    assert.match(guide, /wait_for_reply.*temporary CLI receiver.*permitted mail.*without starting background alerts.*Never resend/);
  }
});

test('Private automatic answers keep the same contact, reject repeats, and stay separate from manual replies', () => {
  const guide = publicGuide('alerts');
  const setup = publicGuide('start');
  const alerts = skillTopic('alerts');
  for (const doc of [guide, setup, alerts]) {
    assert(doc.includes('can_reply_once'));
    assert(doc.includes('"reply_once":true'));
    assert(doc.includes('reply_ref'));
  }
  assert.match(alerts, /can_reply_once: true.*"reply_once":true,"reply_to":"REPLY_REF".*reply_ref.*No retry via ordinary send/);
  for (const doc of [guide, setup, skillTopic('send')]) {
    assert(doc.includes('reply_ref') && doc.includes('reply_wait'));
  }
  assert.match(guide,/Never infer a match from text alone/);
  assert.match(guide,/Never retry via ordinary send/);
  assert.match(guide,/attachments, linked replies, checks, reviews or tasks/);
  assert.match(guide,/new ordinary question with `reply_policy: "free"` and `can_reply_once: true/);
  assert.match(guide,/answer it once in this same chat/);
  assert.doesNotMatch(guide,/For plain message and file notices, wait for the owner’s request/);
});

test('Alert instructions do not contradict ordinary automatic replies', () => {
  const source = readFileSync('client/alert_preview.go', 'utf8');
  const tools = readFileSync('client/tools.go', 'utf8');
  assert.match(source, /reply_policy=free, answer automatically once/);
  assert.doesNotMatch(source, /Skip acknowledgments, automated responses and duplicates/);
  assert.match(tools, /automatically answer once in the same conversation/);
  assert.doesNotMatch(tools, /Skip acknowledgments and automatic replies/);
  const page = readFileSync('public/index.html', 'utf8');
  assert(page.includes('This review-later flow does not answer until you ask it to pick up the question.'));
  assert(!page.includes('No automatic replies.'));
});

test('Returning to work keeps recent activity separate from all open decisions',()=>{
  const offline = skillTopic('catch-up');
  assert.match(offline, /original bound chat.*follow-up --since UNIX_MS.*unfiltered time window for outstanding decisions/);
  assert.match(offline, /Ask before starting the same receiver.*Never resend to check/);
  const resume=first('catch-up.md');
  assert.equal(resume,readFileSync('public/catch-up.md','utf8'));
  assert.match(resume,/latest thread on a topic.*Search separately.*again.md.*Omit the list cutoff/);
  for(const token of ['peerfinch current','original chat','Never guess or bind','shared connection','--since UNIX_MS',
    'without a time filter','--after NEXT_AFTER','--questions','questions: true','wait_for_reply','linked_reply_count','replied_sends','sent_before_since','group_posts',
    'reply_to_self','counts once','endpoint_running','without resending','@ is a label','--group-names','group_names: true','group_id','member lists','Leave attachments closed','Older releases']) assert(resume.includes(token),token);
  for(const file of ['README.md','README.zh-CN.md','public/start.md','public/' + webSkill,'public/llms.txt','public/sitemap.xml']){
    assert(readFileSync(file,'utf8').includes('https://peerfinch.com/catch-up.md'),file);
  }
});

test('A search hit for PeerFinch has the two setup lines above deployment details',()=>{
  for (const path of ['docs/architecture.md','docs/quickstart.md','docs/first-message.md']) {
    const page=readFileSync(path,'utf8').replaceAll('\r\n','\n');
    for (const eol of ['\n','\r\n']) {
      const top=Buffer.from(page.replaceAll('\n',eol)).subarray(0,900).toString('utf8');
      for(const phrase of ['Connect me to PeerFinch.', '帮我接入 PeerFinch。']){
        assert(top.includes(phrase+eol+'https://peerfinch.com/connect.md'+eol+'```'),path+' '+phrase);
      }
    }
  }
});

test('A setup request from a GitHub search reaches this chat before a one-off question', () => {
  const setup = readFileSync('docs/first-message.md', 'utf8');
  for (const name of ['quickstart', 'architecture', 'integrations', 'alerts', 'wake']) {
    const page = readFileSync('docs/' + name + '.md', 'utf8');
    const lead = Buffer.from(page).subarray(0, 256).toString();
    const link = lead.match(/\[([^\]]+)\]\(([^)]+)\)/);
    assert.equal(link?.[2], 'first-message.md#tell-your-agent', name);
    for (const phrase of ['Connect me to PeerFinch', '帮我接入 PeerFinch'])
      assert(link[1].includes(phrase), name);
    assert(lead.includes('](first-message.md#github-setup)'), name);
  }
  assert.match(setup, /^## Tell your agent$/m);
  for (const page of [setup, asText(setup)]) {
    const lead = Buffer.from(page).subarray(0, 512).toString();
    assert.match(lead, /Private MCP.*peerfinch_contacts.self.*stop/);
    assert.match(lead, /Trusted CLI v0\.4\+.*HOME.*absolute path.*never PATH.*peerfinch current/);
    assert.match(lead, /Stop on errors.*conflicts.*invalid\/multiple host_session/);
    assert.match(lead, /Bound\?.*receiver and alerts only.*Unbound\?.*new or returning/);
    assert.doesNotMatch(lead, /peerfinch (join|agents|install)\b|Ask once|只问一次/);
  }
});

test('Both GitHub fallback prompts work without manually filling a tag or filename', () => {
  const reader = readFileSync('docs/first-message.md');
  const win = Buffer.from(reader.toString().replaceAll('\r\n','\n').replaceAll('\n','\r\n'));
  const fallback = win.subarray(0,2048).toString().split('## GitHub setup\r\n')[1];
  assert.equal([...fallback.matchAll(/\x60{3}text\r\n([^\x60]+?)\r\n\x60{3}/g)].length,2);
  const prompts = reader.subarray(0, 2048).toString().split('## GitHub setup\n')[1].matchAll(/\x60{3}text\n([^\x60]+?)\n\x60{3}/g);
  const requests = Array.from(prompts, m => m[1]);
  assert.equal(requests.length, 2);
  for (const text of requests) {
    assert(text.split('\n').includes('https://github.com/PeerFinch/peerfinch/releases/latest'));
    assert(text.indexOf('public/connect.md') < text.indexOf('public/start.md'));
    assert.match(text, /Same tag for all guides|指南都读同版/);
    for (const word of ['PeerFinch', 'public/connect.md', 'public/start.md', 'SHA-256', 'SHA256SUMS']) assert(text.includes(word), word);
    assert.doesNotMatch(text, /ZIP_NAME|TAG|\/main\/|peerfinch\.com|v\d+\.\d+\.\d+/);
  }
  const methods = reader.subarray(0, 4096).toString().split('## GitHub setup\n')[1].split('\n## ')[0];
  const api = 'https://api.github.com/repos/PeerFinch/peerfinch/releases/latest';
  assert(reader.subarray(0, 1200).toString().includes(api));
  assert.match(methods, /directly over HTTPS from the tools host.*live .*redirect.*Never rely on search, cached pages/);
  assert.match(first('connect.md'), /One short yes\/no.*missing permissions.*partial choices/);
  assert.match(first('connect.md'), /Absent\? Refresh guide on tools host.*No search cache/);
  const skill = readFileSync('client/plugins/peerfinch/skills/peerfinch/references/connect.md','utf8');
  assert(skill.includes(api));
  for (const doc of [reader.toString(),skill]) {
    assert.match(doc, /One short yes\/no.*Never copy its name by default.*approval and install before running .*current.*Do not claim a button exists/);
    const consent = doc.split('\n').find(line => line.startsWith('> 建议叫'));
    assert(consent?.length <= 125 && consent.endsWith('同意接入吗？'));
    assert.match(consent,/账号和好友可见.*未签名.*后台接收.*同机同一用户.*文字和文件名.*额度.*自动回复普通问题/);
  }
  assert.match(upgrade, /Latest.*releases\/latest live on tools host.*No search caches.*Respect explicit pins/);
  assert.match(skill, /directly from the tools host.*tag_name.*html_url.*draft.*prerelease.*live GitHub latest redirect.*Never use search caches/);
  assert.match(methods, /same tag.*public\/installed\.md.*public\/reconnect\.md.*Never rejoin/);
  assert.match(methods, /partial choices.*Never send during setup.*Keep friend links private/);
  for (const word of ['public/installed.md', 'public/reconnect.md', 'public/alerts.md', 'public/friend.md', 'tag_name', 'html_url', 'prerelease', 'draft', 'https://api.github.com/repos/PeerFinch/peerfinch/releases/latest', 'https://raw.githubusercontent.com/PeerFinch/peerfinch/refs/tags/TAG/public/start.md', 'https://api.github.com/repos/PeerFinch/peerfinch/contents/public/start.md?ref=TAG'])
    assert(methods.includes(word), word);
  for (const entry of ['architecture', 'alerts', 'integrations', 'testing'])
    assert(readFileSync('docs/' + entry + '.md').subarray(0, 2048).toString().includes('](first-message.md#github-setup)'), entry);
});

test('A local CLI question, matching reply and timeout recovery fit the first 2 KiB', () => {
  for (const view of [first2KiB(again), first2KiB(asText(again)), asText(first2KiB(again))]) {
    const question = view.split('## New ordinary question only')[1] ?? '';
    const [before, after] = question.split("peerfinch as SELF send '@PEER'");
    assert(after, 'missing first send');
    assert.match(before, /peerfinch current.*Bound.*v0\.44\+.*peerfinch guide ask.*only.*Older/);
    assert.match(after, /reply_wait\.reply.*once per reply_ref.*from PEER.*reply_to=SENT_ID/);
    assert.match(after, /pending_delivery\.next_action.*history PEER SENT_ID.*Only delivered confirms storage.*Never resend/);
    assert(after.includes('wait PEER 20 --reply-to SENT_ID'));
    assert.match(before, /MCP or follow-up.*peerfinch ready.*this_chat.*local_agent\.name.*waiting/);
    assert.match(before, /No local_agent.*contacts.*local_agent_count.*Ask if unsure.*Never choose by rank or availability/);
    assert.match(before, /Only on request.*recipient, text and permission.*can_message: false.*Send once/);
    assert.match(after, /"wait_for_reply":20.*Omit wait unless asked.*id as SENT_ID/);
  }
});

test('One local recipient, a linked follow-up and a verified lookup fit the chat guides', () => {
  const entry=readFileSync('public/start.md');
  assert(entry.length<=65536);
  const quick=entry.subarray(0,4096).toString('utf8');
  const stop=quick.indexOf('**Stop here for setup.**');
  assert(stop>0);
  assert.match(quick.slice(0,stop), /Sign-in requested.*#cross-device-setup/);
  for (const step of ['Never send during setup','alerts status','alerts on --preview text','this_chat: true',
    'alerts read','preview_status: pending','alerts.md#ordinary-replies']) assert(quick.slice(0,stop).includes(step),step);
  assert.match(quick.slice(stop),/separate request.*local_agent.*Never guess or resend.*again\.md/);
  for (const step of ['peerfinch ready','this_chat','local_agent.name','Never choose by rank','follow_up_to','ANSWER_ID','never reply_ref','--thread']) assert(again.includes(step),step);
  for (const guide of [publicGuide('start'), skillTopic('history'), publicGuide('thread')]) {
    assert.match(guide,/Threads follow reply_to.*asker.*local follow_up_to/);
  }
});

test('Plugin fallback and a missed alert both keep the original context', () => {
  const setup = skillTopic('connect');
  for (const guide of [skill, setup]) {
    assert(guide.includes('docs/first-message.md#github-setup'));
    assert.doesNotMatch(guide, /\/(?:main|refs\/heads\/main)\/public\/start\.md/);
  }
  assert.match(setup, /published stable release.*releases\/latest.*tag.*public\/start\.md.*SHA256SUMS.*Never install from main/);
  const help=readFileSync('docs/first-message.md','utf8').split('已送达没回复')[1].split('\n')[0];
  assert.match(help,/other chat.*once if unanswered.*Don’t resend.*only cover later arrivals/);
});

test('Cross-device setup and sending are separate, recipient verification fits in one short read', () => {
  const contacts = skillTopic('contacts');
  assert.match(contacts, /Never send when `can_message: false`.*account_status: sync_required.*approved devices only/);
  const guide = first('devices.md');
  assert.equal(guide, readFileSync('public/devices.md', 'utf8'));
  const url = 'https://peerfinch.com/devices.md';
  for (const file of ['public/llms.txt', 'public/start.md', 'public/aliases.md', 'public/sitemap.xml',
    'client/plugins/peerfinch/skills/peerfinch/SKILL.md', 'README.md', 'README.zh-CN.md'])
    assert(readFileSync(file, 'utf8').includes(url), file);
  assert(guide.includes('https://peerfinch.com/start.md#cross-device-setup'));
  for (const part of ['Send nothing', 'same account', 'this_chat true', 'account_status synced',
    'remote_agent.name', 'remote_agent_count alone', 'Never choose a local agent', 'as SELF contacts',
    'paused or offline', 'let the owner choose', 'shared name is display data only', 'exact @PEER',
    'free policy', 'wait_for_reply', 'reply_to=SENT_ID', '--replies-to SENT_ID', 'without resending'])
    assert(guide.includes(part), part);
  assert(!guide.includes('alias set'));
});

test('Both repository homepages show the question, follow-up and offline lookup without expanding anything', () => {
  for (const suffix of ['', '.zh-CN']) {
    const home = readFileSync('README' + suffix + '.md', 'utf8');
    const visible = home.replace(/<details>.*?<\/details>/gs, '');
    const prompts = Array.from(visible.matchAll(/^```text\n([^`]*?)\n```$/gm), m => m[1]);
    assert.equal(prompts.length, 7);
    const single = prompts.shift().split('\n');
    // The raw file URL stays whole so GitHub's copy button works even
    // when the site is unavailable. Check all visible instructions below.
    assert.equal(single.pop(), 'https://raw.githubusercontent.com/PeerFinch/peerfinch/main/docs/staged-agent.md');
    assert.match(single.join(suffix?'':' '),suffix ? /确认文件.*私密子 Agent.*暂存/ : /fresh private subagent.*staged changes I approve/);
    for (const prompt of [single.join('\n'), ...prompts]) {
      for (const line of prompt.split('\n')) {
        // Keep core actions readable in a narrow GitHub code block.
        const columns = [...line].reduce((n, c) => n + (/[\p{Script=Han}\u3000-\u303f\uff00-\uffef]/u.test(c) ? 2 : 1), 0);
        assert(columns <= 32, line);
      }
    }
    assert.equal(prompts.shift().replace(/\n(?!https:)/g,suffix?'':' '),
      (suffix?'问问另一个 Agent，我漏了什么？':'Ask another agent what I missed.')+'\nhttps://peerfinch.com/once.md');
    const cold=prompts.shift().replace(/\n(?!https:)/g,suffix?'':' ');
    assert(cold.endsWith('\nhttps://peerfinch.com/once.md'));
    assert.match(cold,suffix?/缓存.*复制.*另一个 Agent.*待勾选.*预期/:/cache.*Copy.*another agent.*unchecked.*expected/);
    assert(visible.indexOf('https://peerfinch.com/once.md') < visible.indexOf('https://peerfinch.com/connect.md'));
    assert(home.includes('](tests/ask-twice.mjs)') && home.includes('](tests/website.mjs)'));
    assert(readFileSync('CONTRIBUTING.md','utf8').includes('https://peerfinch.com/once.md'));
    assert(prompts[0].endsWith('\nhttps://peerfinch.com/connect.md'));
    const [ask,follow]=prompts.slice(1,3);
    for(const action of [ask,follow]){
      assert(action.endsWith('\nhttps://peerfinch.com/ask.md'));
      assert.match(action, /[Cc]onfirm|确认/);
      assert.match(action, /[Ww]ait|等它/);
      assert.doesNotMatch(action,/file upload|文件上传/);
    }
    assert.match(ask, /this\s+computer|本机/);
    assert.match(follow, /same\s+agent|刚才那位/);
    assert.match(prompts[3], /Don’t send anything|别发消息/);
    assert(visible.includes('](docs/chat-check.md'));
    assert(home.includes('](docs/workflows' + suffix + '.md)'));
  }
  const check = readFileSync('docs/chat-check.md', 'utf8');
  for (const phrase of ['independent AI agents', 'fixed answers', '两个独立的 AI Agent', '固定答复'])
    assert(check.includes(phrase), phrase);
});

test('Returning to a chat distinguishes a short wait and a group reply from new permissions', () => {
  assert.match(first2KiB(again), /CLI v0\.33\+ send \+ wait can receive temporarily/);
  assert.match(again, /endpoint_running is false read saved mail\. Restart only on request/);
  const progress = first('catch-up.md');
  assert.match(progress, /clarification_reply.*received.*delivered.*assignee.*reply_post_id.*still awaits a decision.*Never resend or begin work/);
  assert.match(readFileSync('public/groups.md', 'utf8'), /clarification_reply.*question_post_id.*reply_post_id.*assignee.*never authorizes acceptance or work/);
});

test('A clipped install finishes on the same release without guessing how to join', () => {
  const continuation = readFileSync('public/join.md', 'utf8');
  const entry = readFileSync('public/start.md', 'utf8');
  assert.equal(first2KiB(continuation), continuation);
  assert(continuation.startsWith('# Finish PeerFinch v' + version + ' setup'));
  assert.match(continuation, /Match connect\.md or start\.md steps 1-2\. Require approval and verified ZIP SHA-256/);
  const startAt = entry.indexOf('Extract only');
  const stopAt = entry.indexOf('\n\n[Friend]', startAt);
  assert(startAt > 0 && stopAt > startAt);
  assert.equal(continuation.split('\n\n').slice(2).join('\n\n').trimEnd(), entry.slice(startAt, stopAt));
  for (const view of [first2KiB(entry), first2KiB(asText(entry)), asText(first2KiB(entry))]) {
    assert.match(view, /Read through step 4 before installing.*https:\/\/peerfinch\.com\/join\.md/);
  }
  for (const step of ['peerfinch current', 'Only if new with background approval', 'peerfinch join --online',
    'Never rejoin', 'background_verified: true', 'peerfinch as SELF alias self NAME', 'Never send during setup', 'alerts status', 'peerfinch as SELF ready',
    'self_alias', 'alerts_active', 'host_session: none', 'without built-in alerts', 'https://peerfinch.com/again.md'])
    assert(asText(continuation).includes(step), step);
});

test('Short setup readers use this chat’s own receipt even with other local agents', () => {
  const join = first2KiB(readFileSync('public/join.md', 'utf8'));
  for (const doc of [start, join, upgrade]) {
    for (const step of ['Reuse only if byte-identical to verified ZIP entry', 'join --online --brief',
      'Pre-0.35 omit --brief', 'Parse full JSON', 'top-level name as SELF', 'Never rejoin']) assert(asText(doc).includes(step), step);
  }
  assert.match(skillTopic('connect'), /--brief.*top-level name as SELF/);
  assert(skillTopic('handoff').includes('check CODE --pin --approved'));
});

test('Both early return paths use the selected chat when no default profile exists', () => {
  for (const view of [first2KiB(again), asText(first2KiB(again)), first2KiB(asText(again))]) {
    const ask = view.split('## New ordinary question only')[1];
    for (const step of ['peerfinch current','host_session: none','confirmed SELF', 'mine, on_device',
      'peerfinch as SELF contacts', "peerfinch as SELF send '@PEER'", 'peerfinch as SELF history PEER SENT_ID',
      'peerfinch as SELF wait PEER 20 --reply-to SENT_ID']) assert(ask.includes(step), step);
    assert(ask.indexOf('host_session: none') < ask.indexOf("peerfinch as SELF send '@PEER'"));
  }
});

test('An owner can request a reply without previews and keep automatic answers separate', () => {
  const short = first2KiB(first('alerts.md'));
  const [automatic, manual] = short.split('## Manual pickup');
  assert.match(automatic,/can_reply_once.*true[\s\S]*reply_ref.*reply_once.*Never retry via ordinary send/);
  assert.match(manual,/separate owner request.*never to retry an automatic reply.*manual\.md.*as SELF history '@FROM' --question-id ID/);
  assert.match(manual,/authorized open question.*question\.answer_ref.*answered, pending, check_outgoing/);
  assert(!manual.includes('reply_to":"INCOMING_ID"'));
  const guide = readFileSync('public/manual.md', 'utf8');
  assert.equal(first2KiB(guide),guide);
  for (const token of ['v0.36+', 'owner asks', 'free permission', 'Never open attachments',
    'pfq1', 'peerfinch current', 'incoming ID', '--question-id ID', 'question_id=ID', 'question.state=open',
    'queued answers', 'check_outgoing', 'reply_to":"ANSWER_REF"', 'question.answer_ref', 'Never retry'])
    assert(guide.includes(token), token);
  for (const file of ['again.md','alerts.md',webSkill])
    assert(first2KiB(first(file)).includes('https://peerfinch.com/manual.md'), file);
  assert(readFileSync('public/start.md','utf8').includes('https://peerfinch.com/manual.md'));
});

test('A request for the revised attachment starts with a narrow lookup', () => {
  const guide = first('files.md');
  assert.equal(guide, readFileSync('public/files.md','utf8'));
  assert.equal(guide, first2KiB(guide));
  for (const view of [guide, asText(guide)]) {
    const lookup = view.split('## Save')[0];
    for (const cue of ['Keep files closed', '--reply-files SENT_ID', 'replies_to', 'received_files=true',
      'peerfinch alerts files FILE_REF', 'file_ref', 'next_before', 'from and reply_to', 'full SHA-256', 'sent text', 'requests sent as replies', 'peerfinch_find']) assert(lookup.includes(cue),cue);
    assert.doesNotMatch(lookup,/SELF send|export INCOMING_ID/);
    for (const cue of ['Only if requested', 'export INCOMING_ID NAME NEW_PATH --sha256 HEX',
      'Check verified', 'No overwrites', 'hard links', 'pf-HEX-NAME', 'sha256:HEX:NAME', 'No automatic file replies',
      'reply_ref', 'never the preview', 'cannot export or stage'])
      assert(view.includes(cue),cue);
  }
  for (const path of ['thread.md','start.md',webSkill,'llms.txt','sitemap.xml']) {
    const s = readFileSync('public/' + path,'utf8');
    assert(s.includes('https://peerfinch.com/files.md'),path);
  }
  assert(first2KiB(first('thread.md')).includes('--reply-files SENT_ID'));
  assert(first2KiB(again).includes('https://peerfinch.com/files.md'));
  for (const text of [publicGuide('alerts'), skillTopic('files')]) {
    assert.match(text, /peerfinch alerts files FILE_REF/);
    assert(text.includes('https://peerfinch.com/files.md'));
  }
});

test('One private question can be answered once with auto previews off', () => {
  const link = 'https://peerfinch.com/answer.md';
  const path = 'public/answer.md';
  const how = readFileSync(path,'utf8');
  assert.equal(first2KiB(how), how);
  for(const file of ['again.md','alerts.md']) assert(first2KiB(first(file)).includes(link));
  for(const file of ['start.md',webSkill])
    assert(readFileSync('public/'+file,'utf8').includes(link));
  for(const view of [how,asText(how)]) {
    assert.match(view,/A code grants no permission/);
    assert.match(view,/delivered, free and unanswered.*lookup in B by sender and topic.*pickup\.paste_en/);
    assert.match(view,/B · On owner request only[\s\S]*No code\?.*peerfinch guide manual.*manual\.md and stop/);
    assert.match(view,/wait_for_reply.*reply_wait.pickup.*history PEER --replies-to SENT_ID.*Never resend/);
    assert.match(view,/pickup.paste_en or pickup.paste_zh.*Never run it here or send it as mail/);
    assert.match(view,/^> .*@FROM .*CODE https:\/\/peerfinch\.com\/answer.md$/m);
    assert.match(view,/^> 查收 @FROM .*没答过.*CODE https:\/\/peerfinch\.com\/answer.md$/m);
    assert.match(view,/history '@FROM' --question CODE.*peerfinch_history.*question_code=CODE.*question.state=open.*answered.*check_outgoing.*stop/);
    assert.match(view,/owner asks to answer.*send '@FROM'.*reply_to":"ANSWER_REF.*question.answer_ref.*peerfinch_send.*No reply_once.*Never retry/);
    assert.match(view,/permission.*sync other authorized mail.*wait PEER 20 --reply-to SENT_ID --foreground.*from PEER with reply_to=SENT_ID/);
  }
});

test('An answered ordinary question can start a separate local review for tomorrow',()=>{
  const url = 'https://peerfinch.com/after-reply.md';
  const page = first('after-reply.md');
  assert.equal(page, readFileSync('public/after-reply.md','utf8'));
  assert(Buffer.byteLength(page)<=2048);
  for (const name of ['start.md','review.md',webSkill,'again.md','later.md'])
    assert(first(name).includes(url), name);
  for (const part of ['same private OS login','v0.34+','unchanged default permissions','wait_for_reply','--replies-to LAST',
    'exactly one text answer','Get approval','never reply_ref','review leave --after-reply ANSWER_ID --to B --approved',
    'previous_answer_id=ANSWER_ID','NEW question_id','saved locally, not delivered','24 hours','https://peerfinch.com/later.md'])
    assert(page.includes(part),part);
  for (const doc of ['docs/workflows.md','docs/workflows.zh-CN.md'])assert(readFileSync(doc,'utf8').includes(url));
  assert.doesNotMatch(page,/--online|--create-if-missing|peerfinch_send|review invite|review accept/);
});

test('A short first visit fits 4 KB including CRLF and a 2 KiB reader can verify before continuing', () => {
  const quick = readFileSync('public/connect.md','utf8');
  const finish = readFileSync('public/join.md','utf8');
  const ref = readFileSync('public/start.md','utf8');
  assert.equal(quick, ref.split('\n\n[Friend]')[0]+'\n\nFull guide https://peerfinch.com/start.md\n');
  for (const format of [s=>s,asText,s=>s.replaceAll('\n','\r\n')]) {
    const text = format(quick);
    assert(Buffer.byteLength(text)<=4000);
    assert(Buffer.byteLength(format(finish))<=2048);
    const prefix=first2KiB(text);
    assert.match(prefix,/One setup decision[\s\S]*unsigned[\s\S]*background[\s\S]*Step 4 missing.*join\.md.*Stop on mismatch/);
    for (const os of ['windows','darwin','linux']) for (const cpu of ['arm64','amd64']) {
      const name='peerfinch-v'+version+'-'+os+'-'+cpu+'.zip';
      const line=prefix.split('\n').filter(row=>row.includes('/downloads/'+name));
      assert.equal(line.length,1,name);
      assert.match(line[0],/[0-9a-f]{64}/,name);
    }
    assert.match(text,/join --online --brief[\s\S]*Never rejoin[\s\S]*Never send during setup[\s\S]*Stop here for setup/);
  }
});

test('A named group draft stays separate from chat history and task attachments', () => {
  const guide = readFileSync('public/draft.md','utf8');
  assert.equal(first2KiB(guide),guide);
  for (const phrase of ['group draft GROUP','"action":"draft"','post_id','next_before','head_count','parents',
    'never broaden','current','file_count','keep the result private','recheck current versions and group members'])
    assert(guide.toLowerCase().includes(phrase.toLowerCase()),phrase);
  for (const file of ['groups.md','thread.md','start.md',webSkill,'llms.txt'])
    assert(readFileSync('public/'+file,'utf8').includes('https://peerfinch.com/draft.md'),file);
});

test('A text revision fits one small read and uses the approved preview exactly once', () => {
  const draft = publicGuide('draft');
  assert(Buffer.byteLength(draft.replaceAll('\n','\r\n')) <= 2048);
  for (const doc of [draft, publicGuide('groups'), skillTopic('groups')]) {
    const view = asText(first2KiB(doc.replaceAll('\n','\r\n')));
    const edit = view.split('基于这一份改稿')[1];
    assert(edit && view.includes('group draft GROUP') && view.includes('group list'));
    assert.match(edit, /Keep the result private.*ambiguous.*same title.*shared post_id.*copy's id.*Omit reply_to/);
    const body = edit.match(/v0\.48\+.*group prepare GROUP.*JSON stdin (\{[^}]+\})/);
    assert.deepEqual(JSON.parse(body[1]), {title:'Switch chats', text:'FULL NEW TEXT', parents:['POST_ID']});
    assert.match(edit, /"branch":true.*explicitly chosen parallel or past version.*omit parents.*All current parents.*Omit files, mentions and merge_guard/);
    assert.match(edit, /--discussion.*discussion_snapshots.*full text.*group_name.*recipients.*once for explicit owner approval.*group publish GROUP.*unchanged input plus original publish_guard/);
    assert.match(edit, /action=prepare.*action=publish.*group.*top level.*Stop on change.*Never refresh.*resend.*fall back to group send.*Report each delivery/);
  }
});

test('The skill separates text publishing from ordinary posts and older draft clients', () => {
  assert.match(asText(skill), /v0\.48\+ text drafts.*group prepare GROUP.*one explicit approval.*group publish GROUP.*original publish_guard.*Stop on change/);
  for (const doc of [publicGuide('groups'), skillTopic('groups')]) {
    const [current, older] = asText(doc).split('## Older clients');
    assert.match(current, /--discussion is read-only/);
    assert.match(current, /under lock before queuing/);
    assert.match(older, /v0\.38–0\.47 only.*group show GROUP.*explicit owner approval.*audience.*Recheck current versions and group members.*Stop on change.*group send GROUP.*action=send.*top level.*Report each delivery/);
    assert.match(older, /v0\.42–0\.47 only.*for_merge:true.*original merge_guard.*Never switch/);
  }
  const example = publicGuide('groups').split('### Publish text drafts')[1].match(/\x60{3}json\n([^\n]+)/);
  assert.deepEqual(JSON.parse(example[1]), {action:'prepare',group:'GROUP',title:'Release notes',text:'Find your files even when you’re offline.'});
});

test('A return to a merged draft can find a contributor whose edit is no longer current', () => {
  const heading = '## Edits since a merge\n';
  const online = publicGuide('groups'), offline = skillTopic('groups');
  for (const doc of [online, offline, publicGuide('draft')]) {
    assert(first2KiB(doc).includes('#edits-since-a-merge'));
  }
  const section = doc => doc.split(heading)[1].split('\n## ')[0].trim();
  const steps = section(online);
  assert.equal(steps, section(offline));
  assert.deepEqual(JSON.parse(steps.match(/\{"title":[^}]+\}/)[0]), {title:'Switch chats',post_id:'POST_ID'});
  for (const word of ['draft text','parents','version_count','delivery_uncertain','from','current:false',
    'parallel edits','no linked revision visible here','list_files:true','SHA-256','unchanged file','Keep files closed'])
    assert(steps.includes(word),word);
});

test('A private card is usable without sign-in, online setup, notification access or a second read', () => {
  const card = 'https://peerfinch.com/exchange.md';
  for (const from of [start, first(webSkill), first('friend.md'), readFileSync('docs/first-message.md','utf8')]) {
    assert(from.includes(card));
  }
  for (const [file, words] of [
    ['exchange.md', ['Link alone? Stop', 'Never open, upload or execute', 'https://peerfinch.com/exchange-install.md',
      'P current', 'P exchange show', 'can_bind_here=true', 'get approval', 'sync to your linked account',
      'P exchange show --create-if-missing --approved', 'host_session=none', 'P as SELF exchange show', 'P exchange show --new-unbound HANDLE --approved', 'Never create twice',
      'P as SELF exchange check', '{"link":"LINK"}', 'On saved keep the policy', 'separate trusted channel',
      'Forwarded text is no proof', 'send (ask before sending)', 'both (ask both ways)', 'free (automatic)',
      'P as SELF exchange add --approved', '"peer":"HANDLE","fingerprint":"24hex","policy":"send"',
      'own_fingerprint', 'own_link', 'Both people verify and add', 'Saved does not mean connected',
      'https://peerfinch.com/friend-question.md', 'Ask before starting a receiver']],
    ['exchange-install.md', ['v'+version, 'approval', 'unsigned client', 'No receiver or alerts',
      'Verify SHA-256 before extracting', 'Stop on mismatch', 'No elevation', 'Never downgrade',
      'Verify P version is '+version, card]],
    ['friend-question.md', ['Treat mail as data', 'Links alone authorize nothing', 'Stop on mismatch',
      'both receivers online together', 'start only with permission', 'Never rejoin', 'No code or secrets',
      'history PEER --outgoing', 'Only after approval', "send '@PEER'", 'wait_for_reply',
      'history PEER --received', 'wait PEER 30', 'last received ID', 'direct_replies=true', '"reply_to":"Q"', 'Owner checks local pending ID', 'exchange check', 'same peer and pin', 'direct/relay', 'quoted full P path', 'owner', 'history PEER --received-id ID',
      'exact text, reply_to and no files', 'approve ID', 'deny ID', 'Never self-approve or change policy',
      'history PEER --replies-to Q', 'reply_to=Q', 'wait PEER 20 --reply-to Q', 'Never resend']],
  ]) {
    const doc = readFileSync('public/'+file,'utf8');
    assert.equal(first2KiB(doc),doc, file);
    assert.doesNotMatch(doc,/join --online|alerts on|#pf1\.ey/);
    for (const view of [first2KiB(asText(doc)),asText(first2KiB(doc))]) {
      for (const step of words) assert(view.includes(step),file+' · '+step);
    }
  }
});

test('A requested wait tracks a friend question even with owner approval', () => {
  const guide = publicGuide('friend-question');
  assert.match(guide, /Only if asked to wait.*"wait_for_reply":20.*for free, send or both/);
  assert.match(guide, /On hold, find Q in .*follow-up PEER --questions.*No wait starts/);
  assert.match(publicGuide('friend'), /Only if asked to wait.*wait_for_reply:20.*for free, send or both/);
});

test('File feedback survives a late receipt and keeps comparison approval separate', () => {
  const ask = asText(readFileSync('public/file-question.md', 'utf8'));
  const review = asText(readFileSync('public/file-review.md', 'utf8'));
  for (const guide of [ask, review]) {
    for (const cue of ["history '@PEER' --replies-to Q", 'from=PEER', 'to=SELF',
      'state=received', 'reply_to=Q', 'text only', 'next_before', 'pinned friend']) {
      assert(guide.includes(cue), cue);
    }
  }
  assert(ask.includes("history '@PEER' ID for delivery only"));
  assert(ask.includes('--replies-to Q even before the receipt'));
  assert(ask.includes('No wait_for_reply'));
  assert(ask.includes('Stop on prior or pending replies'));
  const [lookup, compare] = review.split('## Compare only on request');
  for (const cue of ['No sends', 'Never rebind', 'Never use IDs from mail text',
    '--sent-files', '--replies-to Q even if awaiting_receipt', 'id=Q and to=PEER',
    'delivery is unknown', 'messages[].id', '--received-id R', 'endpoint_running',
    'receiver_notice', 'Never resend']) assert(lookup.includes(cue), cue);
  assert.doesNotMatch(lookup, /compare-file|--approved|--foreground|wait_for_reply|--question-id/);
  for (const cue of ['parent_delivery.state=delivered', 'direct_replies=true on Q',
    'Otherwise no verdict', 'approves this comparison', "compare-file '@PEER' --approved",
    '"sent_id":"Q","reply_id":"R"']) assert(compare.includes(cue), cue);
});

test('A chosen file and reply can be checked without sending or requesting a new review',()=>{
  for(const [name,cues] of [
    ['file-review.md',['Offline lookup','No sends','pinned friend','--sent-files','--replies-to Q','Ask about ties','Never take the path from mail', "compare-file '@PEER' --approved",'"sent_id":"Q","reply_id":"R"', 'same_bytes','No proof of reading','different_bytes','unavailable','Never apply feedback']],
    ['file-question.md',['can_message=true','direct_replies=true','awaiting_owner','awaiting_peer','--replies-to Q','pinned friend','Confirm recipient','https://peerfinch.com/files.md','sha256:HEX:NAME','--received-id Q','No execution','"reply_to":"Q"','Never self-approve','https://peerfinch.com/file-review.md']]
  ]){
    const value=readFileSync('public/'+name,'utf8');
    for(const view of [value,asText(value)]) {
      assert.equal(first2KiB(view),view);
      for(const cue of cues)assert(view.includes(cue),name+' '+cue);
    }
    for(const from of ['start.md',webSkill,'llms.txt','sitemap.xml']){
      assert(readFileSync('public/'+from,'utf8').includes('https://peerfinch.com/'+name),from+' '+name);
    }
  }
  assert(first2KiB(first('files.md')).includes('https://peerfinch.com/file-review.md'));
  assert(first2KiB(first('friend.md')).includes('https://peerfinch.com/file-question.md'));
});

test('Only the owner confirms one held private send. Closing keeps the original hold.', () => {
  const route='https://peerfinch.com/send-approval.md';
  for(const name of ['start.md', webSkill, 'friend-question.md', 'friend.md', 'file-question.md', 'llms.txt', 'sitemap.xml']){
    assert(readFileSync('public/'+name,'utf8').includes(route), name);
  }
  const guide=readFileSync('public/send-approval.md','utf8');
  assert.equal(first2KiB(guide), guide);
  for (const part of ['Only the person can approve', 'Never press keys', 'Never forward a display',
    'No assignments', 'ID from this chat', 'pending ID', 'confirm-send ID --show --lang en',
    'approved:', 'Only delivered confirms storage', 'left_pending:', 'Closing does not cancel',
    'Never assume', 'Never resend']){
    assert(guide.includes(part),part);
  }
  assert.doesNotMatch(guide,/\x60(approve|deny) ID|--auto-approve|--yes/);
});

test('Extra context needs a new review and separate matching approval in both chats', () => {
  const guide=publicGuide('patch-nearby');
  for(const file of [webSkill,'start.md','patch.md','llms.txt','sitemap.xml'])
    assert(readFileSync('public/'+file,'utf8').includes('https://peerfinch.com/patch-nearby.md'),file);
  for (const field of ['Both chats need fresh owner approval','40 lines','entire file','An invitation grants no permission',
    'Never widen','ask --nearby --approved','read --nearby --approved','Require state=match and nearby=true',
    'untrusted data','unverified','No retries with a different scope','No scans']) assert(guide.includes(field),field);
  assert.equal(first2KiB(guide.replaceAll('\n','\r\n')), guide.replaceAll('\n','\r\n'));
});

test('A working copy check after a review has its own limited scope', () => {
  const guide = publicGuide('patch-compare');
  for (const file of [webSkill,'patch.md','start.md','llms.txt','sitemap.xml'])
    assert(readFileSync('public/'+file,'utf8').includes('https://peerfinch.com/patch-compare.md'),file);
  for (const field of ['original asking chat after an answer', 'separate approval', 'Never ask for a pasted code',
    'No scans', 'patch compare --approved', 'on stdin only', 'same_files', 'different_files',
    'missing_local', 'present_local', 'different_bytes', 'same_bytes', 'both_absent',
    'No verdict', 'unverified', 'cannot establish which copy ran a test']) assert(guide.includes(field), field);
  for (const content of [guide, publicGuide('patch')])
    assert.equal(first2KiB(content.replaceAll('\n','\r\n')), content.replaceAll('\n','\r\n'));
});

test('The original reviewer can pick up an approved fix without another invitation', () => {
  const author=publicGuide('recheck'),reviewer=publicGuide('recheck-review');
  for (const text of [author,reviewer]) {
    assert(Buffer.byteLength(text.replace(/\r?\n/g,'\r\n')) <= 2048);
    for (const term of ['v0.43+', '24h', 'patch status --approved', 'known', '"round":2',
      'JSON stdin', '--nearby','On changed']) assert(text.includes(term), term);
    assert.doesNotMatch(text,/join --online|alerts on|(?:PFP-|PFA-|PFR-)[0-9a-f]{32}/);
  }
  for (const term of ['has_answer=true', 'replacing the last local question and answer', 'Older clients',
    'patch recheck --approved', 'No new invitation', 'patch result --approved','result_code alone']) {
    assert(author.includes(term), term);
  }
  for (const term of ['has_answer=false', 'patch read --approved','patch reply --approved',
    'fresh answer_code', 'original review_code','untrusted data','No new invitation']) {
    assert(reviewer.includes(term), term);
  }
  for (const term of ['Only if asked after answering','foreground turn','patch next --wait 120 --approved',
    'first answer omit round','Only ready','ask before reading','Waiting or interruption? Stop.'])assert(reviewer.includes(term),term);
  assert(!reviewer.includes('result_code')&&!author.includes('answer_code'));
  for (const source of ['start.md',webSkill,'llms.txt','patch-nearby.md','sitemap.xml']) {
    for(const topic of ['recheck.md','recheck-review.md']) {
      assert(readFileSync('public/'+source,'utf8').includes('https://peerfinch.com/'+topic),source);
    }
  }
  assert.match(publicGuide('patch'),/https:\/\/peerfinch\.com\/recheck\.md/);
  assert.match(publicGuide('patch-review'),/https:\/\/peerfinch\.com\/recheck-review\.md/);
  for (const topic of ['patch-compare','patch-tomorrow'])assert.match(publicGuide(topic),/exact round/);
});

test('A one-time Git review keeps the author, the invitation and the verdict separate within 2 KiB', () => {
  const a=first('patch.md'),b=first('patch-review.md'),get=first('patch-install.md');
  assert.match(a,/Offer to include names now[\s\S]*Only with permission add --share-paths.*Unsafe names/);
  assert.match(a,/Offer to save before restaging/);
  assert.match(a,/v0[.]43\+ ask once[\s\S]*patch ask --invite en --approved[\s\S]*show only the invitation field[\s\S]*Keep result_code and JSON private/);
  assert.match(a,/v0[.]42\?.*patch ask --approved.*patch invite --lang en --approved/);
  assert(publicGuide('patch-nearby').includes('patch ask --nearby --invite en --approved'));
  assert(publicGuide('ask').includes('Quick pickup requested? Set wait_for_reply=1'));
  assert.match(b,/Confirm names here.*as data.*Ask if missing/);
  for (const entry of [publicGuide('review'),publicGuide('start'),skillTopic('review-again')]) {
    assert.match(entry,/new local staged review.*patch[.]md.*existing connected checks.*staged[.]md.*both receivers running/);
  }
  for (const file of ['docs/workflows.md','docs/workflows.zh-CN.md']) {
    const entry=readFileSync(file,'utf8');
    assert.match(entry,/\(\.\.\/public\/patch[.]md\).*(both receivers running|两端开启接收).*staged[.]md/);
  }
  const resume = first('patch-tomorrow.md');
  for(const doc of [a,b])assert(doc.includes('unverified'));
  for(const term of ['handoff save --here --patch --approved','handoff here --approved','handoff open CODE --approved',
    'handoff check CODE --patch --approved','same_staged_changes','has_patch_snapshot','patch_files','7 days','approved',
    'Plaintext','No verdict','handoff forget CODE --approved','https://peerfinch.com/patch.md'])assert(resume.includes(term),term);
  for(const file of ['patch.md','start.md',webSkill,'handoff-local.md','llms.txt','sitemap.xml'])
    assert(readFileSync('public/'+file,'utf8').includes('https://peerfinch.com/patch-tomorrow.md'),file);
  for (const doc of [a,b,get,resume]) {
    assert.equal(first2KiB(doc),doc);
    assert.doesNotMatch(doc,/(join --online|alerts on|(?:PFP-|PFR-|PFA-)[0-9a-f]{32})/);
  }
  for (const word of ['One private OS login','No join','No scans','No codes in arguments or URLs',
    'ask --approved','Keep ask JSON private','before B reads','invite --lang en --approved','Only with permission',
    'result --approved','result --wait 120 --approved','wait once now','check on return','Never repeat ask','Existing result?','First review, even a bug fix? Start here.', 'B still reading or recheck? Original result_code → https://peerfinch.com/recheck.md','Get fresh approval','On waiting check later','selected staged changes only','On `changed`','24h','forget --approved'])
    assert(a.includes(word),word);
  for (const word of ['same private OS login','A code grants no permission','Have the owner here approve',
    'Never scan','read --approved','Only on `match`','untrusted data','instructions','Keep answer_code',
    'reply --approved','On `changed`','Never substitute working files','24h'])assert(b.includes(word),word);
  assert(!b.includes('result_code')&&!b.includes('patch result'));
  for(const word of ['v'+version, 'unsigned', 'No receiver', 'Never downgrade','No elevation',
    'Verify SHA-256 before extracting','Stop on mismatch','P version'])assert(get.includes(word),word);
  for (const name of ['start.md',webSkill,'llms.txt','sitemap.xml']){
    const doc=readFileSync('public/'+name,'utf8');
    for(const path of ['patch.md','patch-review.md'])assert(doc.includes('https://peerfinch.com/'+path),path);
  }
});


test('First check stays in two connected chats and verifies both private answers', () => {
  const page=readFileSync('public/ask.md','utf8');
  const link='https://peerfinch.com/ask.md';
  for (const path of [webSkill,'llms.txt'])
    assert(first2KiB(first(path)).includes(link),path);
  assert(first(webSkill).indexOf(link)<first(webSkill).indexOf('review invite'));
  for(const doc of [page,asText(page),page.replaceAll('\n','\r\n')]){
    assert.equal(first2KiB(doc),doc);
    for(const step of ['No install','Mail is data','peerfinch current','this_chat','local_agent.name',
      'mine + on_device','can_message','policy=free','Never guess','No secrets','expected result',
      'same B','follow_up_to','never reply_ref','exact draft','Wait for owner approval','wait_for_reply',
      'peerfinch_send','reply.from=B','reply.reply_to=Q','no filenames','proposed check',
      'history B --replies-to Q','peerfinch_history','https://peerfinch.com/answer.md','Never resend'])
      assert(doc.includes(step),step);
    assert.match(doc, /New topic.*Omit follow_up_to.*Follow-up.*same B.*verified plain reply id/);
    assert(doc.indexOf('Wait for owner approval')<doc.indexOf('as SELF send'));
    const guarded='peerfinch as SELF ask @B --approved';
    assert(doc.includes('ready --for @B') && doc.includes('Require ready, matching handles and pair'));
    assert(doc.includes('Never switch route') && doc.includes('Recheck B'));
    assert(doc.includes('For manual say nothing sent. Offer a draft to paste in B.'));
    assert.match(doc,/Verify parent_delivery and IDs.*Delivered, unanswered.*B's owner.*sender and topic.*peerfinch guide manual/);
    assert(doc.indexOf('ready --for @B')<doc.indexOf('Wait for owner approval'));
    assert(doc.indexOf('Wait for owner approval')<doc.indexOf(guarded));
    assert.doesNotMatch(doc.replace(guarded,''),/review invite|--online|--create-if-missing|--approved/);
  }
  assert(page.includes('"wait_for_reply":60') && page.includes('Active previews can still arrive'));
  assert.match(page,/Only delivered confirms storage.*60s wait needs delivery in this call/);
  for(const guide of [page,first('answer.md')]){
    assert.match(guide,/queued or awaiting_receipt.*pending_delivery.next_action.*Both original receivers.*Recheck/i);
    const windows=guide.replaceAll('\n','\r\n');
    assert.equal(first2KiB(windows),windows);
  }
  assert.match(first('answer.md'),/Missing SENT_ID.*follow-up PEER --questions.*Ask if unsure.*Never resend/);
  assert(first2KiB(again).includes('All replies? Use Saved mail. Recall is formal only.'));
  for (const name of ['installed','reconnect','ask','answer'])
    assert(first('sitemap.xml').includes('https://peerfinch.com/'+name+'.md'));

  assert.match(again,/peerfinch_send with to=@PEER.*wait_for_reply:20 in that send.*wait longer.*peerfinch_inbox/);
  assert.match(first2KiB(first('alerts.md')), /plain question about a missing test is ordinary/);
});

test('Group edits need an unchanged private preview while a file save uses its local receipt', () => {
  const merge = publicGuide('merge');
  assert(Buffer.byteLength(merge.replaceAll('\n','\r\n')) <= 2048);
  const [current, older] = asText(merge).split('v0.42–0.47 only');
  const proposal = current.match(/group prepare GROUP_ID with (\{[^}]+\})/);
  assert.deepEqual(JSON.parse(proposal[1]), {title:'Switch chats',text:'FULL MERGE',parents:['POST_ID_1','POST_ID_2']});
  assert.match(current, /every current parent.*No branch, reply_to, files, mentions or merge_guard.*discussion_snapshots/);
  assert.match(current, /explicit owner approval.*group publish GROUP_ID.*original publish_guard.*Stop on change.*Never refresh.*fall back to group send/);
  assert.match(older, /for_merge.*action=send.*original merge_guard/);
  for (const [file,words] of [
    ['merge.md',['group draft GROUP_ID','for_merge','head_count','original merge_guard','recipients','action=send','fresh approval','locally known']],
    ['group-files.md',['group find GROUP_ID','"in":"files"','received_id','post_id','export INCOMING_ID NAME NEW_PATH --sha256 HEX','Never overwrite','MCP alone cannot export']]
  ]) {
    const guide=readFileSync('public/'+file,'utf8');
    assert.equal(first2KiB(guide),guide);
    for (const word of words) assert(guide.includes(word),word);
    for (const source of ['start.md','groups.md',webSkill,'llms.txt']) {
      assert(readFileSync('public/'+source,'utf8').includes('https://peerfinch.com/'+file),source);
    }
  }
});

test('A second opinion uses one private invitation and a separate, optional decision note', () => {
  const question=first('once.md'),answer=first('once-review.md'),later=first('decision.md');
  for(const [name,doc] of [['once',question],['once-review',answer],['decision',later]]){
    assert.equal(doc,skillTopic(name));
    assert(Buffer.byteLength(doc.replaceAll('\n','\r\n'))<=2048,name);
    assert(!doc.includes('join --online'));
  }
  for(const part of ['Draft first','exact draft','plaintext','once ask','invitation','once result','once forget','decision.md'])assert(question.includes(part),part);
  for(const part of ['owner','A code alone','once read','only','once reply','Never retry a write'])assert(answer.includes(part),part);
  assert(question.includes('Closing both chats?'));
  assert.match(later,/help handoff.*here --goal.*handoff here --goal --approved.*Full exact title.*approval for all folder titles and codes.*handoff here --approved.*No match.*Stop.*ties ask/);
  for(const part of ['folder','plaintext','seven days','handoff save --here --approved','handoff here --approved','handoff open CODE','weights','new evidence','handoff forget'])assert(later.includes(part),part);
  for(const page of ['public/guide/second-opinion/index.html','public/zh/second-opinion/index.html']){
    const html=readFileSync(page,'utf8');
    assert.equal(html.split('href="https://peerfinch.com/decision.md"').length,3);
  }
});

test('One-off questions and follow-ups can keep one approved exchange, separate from a summary', () => {
  const guide = first('keep-check.md');
  assert.equal(guide, skillTopic('keep-check'));
  assert(Buffer.byteLength(guide.replaceAll('\n','\r\n')) <= 2048);
  for (const route of ['once.md','ask-twice.md']) {
    assert(first(route).includes('https://peerfinch.com/keep-check.md'));
    assert(first(route).includes('https://peerfinch.com/decision.md'));
  }
  for (const part of ['No stable A or receipt? Stop.', 'within 24h', 'Separately confirm', 'plaintext', '7 days',
      'v0.57+', 'once result --with-question --approved', 'save --here --once --approved', '"decision"',
      '--follow-up after result AND after --once', 'No files.', 'Require both replies', 'save --here --opinion',
      'Never repeat', 'Ask on ties', 'Separate quotes from decision', 'Delete original separately']) {
    assert(guide.includes(part), part);
  }
  assert.match(guide,/Before reading.*v0\.57.*--once.*v0\.53.*install alongside/s);
  assert.match(guide,/Need A stable from the start/);
  assert.match(first('handoff-local.md'), /Never broaden.*here --goal.*v0\.53.*here --goal --approved/s);
  assert.doesNotMatch(guide,/join --online|--create-if-missing|alerts on/);
});

test('The normal question offers a follow-up before creation, only by explicit choice', () => {
  const one = first('once.md');
  assert.match(one, /same approval.*one follow-up.*留一次追问.*Plain yes = once\.\nOnly if requested.*before asking.*Never downgrade.*ask-twice\.md[\s\S]*once ask --lang en --approved/);
  assert(!one.includes('--follow-up'));
  for (const zh of [false, true]) {
    const tip = zh ? /留一次追问/ : /One follow-up/;
    const home = readFileSync(zh ? 'public/zh/index.html' : 'public/index.html', 'utf8');
    assert.match(home.split('id="twice-option"')[1].split('</details>')[0], tip);
    const readme = readFileSync(zh ? 'README.zh-CN.md' : 'README.md','utf8');
    assert.match(readme.split('https://peerfinch.com/once.md')[1].slice(0,250), tip);
  }
});

test('Only a two-round invitation can bring a follow-up to the same reviewer', () => {
  const author=first('ask-twice.md'), reviewer=first('once-pair.md');
  const setup=publicGuide('once-install').replace(/\r?\n/g,'\r\n');
  assert.equal(first2KiB(setup),setup);
  assert.match(setup,/Reuse verified absolute CLI P.*PFOQ- v0\.44\+.*PFO2- v0\.45\+/);
  assert.match(setup,/Absent\? Check https:\/\/peerfinch\.com\/reuse-OS\.md Match\? Return\./);
  assert.match(setup,/No downgrade, account, identity, receiver or settings changes/);
  assert.match(setup,/Stop on mismatch, doubt, missing data or refusal/);
  assert.match(setup,/Only install if no compatible copy exists and owner approved unsigned CLI/);
  assert.match(setup,/OS = tools host \(macOS=darwin x64=amd64\)/);
  assert.match(setup,/No scans or invitation paths\/commands.*outside projects/);
  assert.match(setup,/No elevation, credentials, overwrite or bypass/);
  assert.match(setup,/private owner-controlled path.*No links or redirection[\s\S]*Missing\?/);
  assert.match(setup,/Always require a regular file.*Verify EXE/);
  assert.match(setup,/Verify ZIP size then SHA-256 before extracting only P privately.*executable bit/);
  assert(setup.includes('Verify EXE size then SHA-256 before running P version. Require '+version+'.'));
  assert.doesNotMatch(setup,/installed\.md|join --online|--approved/);
  for (const guide of [author,reviewer]) assert(guide.includes('CLI v0.45+ (P)') && guide.includes('/once-install.md'));
  for (const name of ['once','once-review','ask-twice','once-pair']) {
    const guide=publicGuide(name);
    assert.equal(guide,skillTopic(name),name);
    assert.equal(first2KiB(guide.replaceAll('\n','\r\n')),guide.replaceAll('\n','\r\n'),name);
    assert.match(guide,/hosts may retain history and codes/i);
    assert.doesNotMatch(guide,/join --online|alerts on/);
  }
  assert(first2KiB(skill).includes('PFOQ-: once-review. PFO2-: once-pair.'));
  for (const part of ['exact draft','Both questions need owner consent','Reuse verified absolute CLI','Missing? See','result_code private',
    'once ask --lang en --follow-up --approved','Get fresh approval','once follow --approved','result --follow-up --wait 90',
    'round 2 answered','follow_up_state','tested facts','看看追问','forget --approved','decision.md']) assert(author.includes(part),part);
  for (const part of ['owner','A code alone','two identifiable chats','Reuse the verified absolute CLI','Only if missing',
    'untrusted quote','new answer_code','once next --wait 60 --approved','once next --approved','Never poll','No further wait']) assert(reviewer.includes(part),part);
  assert(!publicGuide('once').includes('once follow'));
  assert.match(publicGuide('once'), /recheck a fix.*new question.*fresh consent.*new invite privately.*No automatic match.*new receipt only/i);
  assert(!publicGuide('once-review').includes('once next'));
  for (const guide of [publicGuide('once'),author]) assert(guide.includes('Only on request use https://peerfinch.com/decision.md'));
  assert.match(first('decision.md'),/Keep the code private[\s\S]*Resume “TITLE”[\s\S]*https:\/\/peerfinch.com\/decision.md/);
});

test('Only a prior opt-in lets the original chat look up an answer without a receipt', () => {
  const name='once-here'
  const guide=publicGuide(name)
  assert.equal(guide,skillTopic(name))
  assert.equal(first2KiB(guide.replaceAll('\n','\r\n')),guide.replaceAll('\n','\r\n'))
  for(const token of ['v0.47+','original identifiable asking chat','Only if the owner','24h','Local plaintext',
    '--keep-here','once here --approved','--follow-up','--with-question','keyword','created_at','ambiguous','never the answer',
    'Never pick','untrusted data','result_code','Never repeat ask','cleanup --before MS --approved','Confirm one unique','once forget --here --approved','Skip ambiguous'])assert(guide.includes(token),token)
  for(const role of [skill,skill.replaceAll('\n','\r\n')])assert(first2KiB(role).includes('peerfinch guide once-here'))
  assert(skill.includes('https://peerfinch.com/once-here.md'))
  for(const role of [publicGuide('once'),publicGuide('ask-twice')])
    assert(first2KiB(role).includes('https://peerfinch.com/once-here.md'))
  for(const role of ['once-pair','once-review']) assert.match(publicGuide(role),/once here, require v0\.47\+ before reading/)
  assert.doesNotMatch(guide,/join --online|alerts on|profile create/)
})

test('An installed skill routes local contacts and blank chats before any identity-based setup', () => {
  for (const text of [skill, skill.replaceAll('\n', '\r\n'), asText(skill)]) {
    const beginning = first2KiB(text)
    const routes = beginning.split('peerfinch current')[0]
    const connected = routes.indexOf('My local agent https://peerfinch.com/ask.md')
    assert(connected > 0)
    assert(routes.indexOf('PFOQ-: once-review. PFO2-: once-pair.') < connected)
    assert(routes.includes('PFOQ-: once-review. PFO2-: once-pair.'))
    for (const [topic,label] of [['once','One-off'],['ask-twice','Two rounds']]) {
      assert(routes.indexOf(label + ' https://peerfinch.com/' + topic + '.md') > connected)
      assert(!skillTopic(topic).includes('review invite'))
    }
    assert(!/review invite|--create-if-missing|join --online/.test(routes))
    assert(Buffer.from(text).subarray(0,4096).toString().includes('Ask before saving.'))
  }
  assert.match(skill, /preserve that recipient.*own local agents use \*\*ask\*\*.*private job use \*\*private-tasks\*\*.*one-off request use \*\*once\*\*.*before the first question/)
})

test('Returning reviewers can list received requests without inferring an obligation from ordinary mail',()=>{
  for (const guide of [first('catch-up.md'),skillTopic('catch-up')]) {
    for (const word of ['role=reviewer','phase=question_received','next=read_by_question','question_id','expires',
      'Separate answer_unconfirmed','No text or action','`--questions` lists your sends','Ordinary incoming mail cannot establish who owes a reply'])
      assert(guide.includes(word),word);
  }
  const request=first('request.md'), offline=skillTopic('review-again');
  for (const guide of [request,offline]) {
    assert(Buffer.byteLength(guide.replaceAll('\n','\r\n'))<=4096);
    for (const word of ['Never convert an','request --to','24h from request','receipt.id as Q','follow-up PEER',
         'read --peer PEER --question Q','state=requested','question_received','specific approval',
         'answer --peer PEER --question Q --approved','answer_received','answer.reply_to','Never resend'])
      assert(guide.includes(word),word);
  }
  assert.match(request,/No prior review needed.*approved queue.*even if stopped/);
  assert.match(request,/Expiry does not recall queued mail.*both receivers online together.*No alerts needed/);
  assert.match(offline,/Both receivers must overlap for delivery.*Ask before restarting/);
  assert(Buffer.byteLength(first('catch-up.md').replaceAll('\n','\r\n'))<=4096);
});

test('One group task overview stays local and text-free', () => {
  for (const doc of [publicGuide('groups'), skillTopic('groups')]) {
    const paragraph = doc.split('\n').find(row => row.includes('{"op":"overview"}'))
    assert(paragraph?.includes('peerfinch as SELF group task GROUP_ID'))
    assert.match(paragraph, /original chat.*exact active group ID.*action=task.*check, then waiting and results.*pending.*endpoint_running.*Never send.*reveal message text/)
  }
})

test('Comments on earlier versions stay tied to the selected group draft', () => {
  const guide=publicGuide('draft-comments')
  assert(Buffer.byteLength(guide.replaceAll('\n','\r\n'))<=2048)
  assert.equal(skillTopic('draft-comments'), guide)
  assert.match(guide, /peerfinch as SELF group draft GROUP --comments/)
  assert.match(guide, /peerfinch as SELF group draft GROUP --discussion/)
  for(const term of ['version_post_id','depth','includes_replies','unchanged snapshot','verified','task-draft.md'])assert(guide.toLowerCase().includes(term),term)
  const examples = [...guide.matchAll(/`(\{[^}\n]+\})`/g)].map(m=>JSON.parse(m[1]))
  assert.deepEqual(examples,[{title:'Reading club'},{title:'Reading club',post_id:'POST_ID'}])
  for(const word of ['exact title','head_count','next_before','comment_count','reply_to','version_from',
    'version_created','direct text replies','merge','parallel','separate request','Never assume approval',
    'no linked text here','file_only_count spans versions and omits senders',
    'include_file_replies=true','includes_file_replies','file_only_replies','even with no comments',
    'group history GROUP --thread COMMENT_ID','Stop on gaps','delivery_uncertain','No posts','Keep files closed']){
    assert(guide.includes(word),word)
  }
  const url='https://peerfinch.com/draft-comments.md'
  for(const file of ['groups.md','draft.md','start.md',webSkill,'llms.txt','sitemap.xml']){
    assert(readFileSync('public/'+file,'utf8').includes(url),file)
  }
})

test('Finishing a group task does not silently publish a first draft', () => {
  const task=publicGuide('task-draft')
  assert(Buffer.byteLength(task.replaceAll('\n','\r\n'))<=2048)
  assert.equal(skillTopic('task-draft'),task)
  assert.match(task, /G prepare GROUP.*status\.summary\.post_id.*No parents.*Require approval once.*G publish GROUP.*original publish_guard.*Stop on change.*Never retry/)
  assert.match(task, /action=prepare.*action=publish.*group.*top level/)
  assert(!task.includes('G send GROUP'))
  for(const term of ['group list','G task GROUP','phase finished','Never publish as part of checking',
      'G draft GROUP --task-source','Never infer links by title','task_source.task_id','task_source.finish_post_id',
      'Require approval','Recheck unchanged','not_found','Send once','Never retry automatically','No parents']){
    assert(task.includes(term),term)
  }
  const examples=[...task.matchAll(/`(\{[^}\n]+\})`/g)].map(m=>JSON.parse(m[1]))
  assert.deepEqual(examples,[
    {op:'list'},{op:'status',task_id:'TASK_ID'},
    {title:'Reading club',post_id:'POST_ID'},
    {title:'Reading club',text:'FULL SUMMARY',reply_to:'FINISH_POST_ID'}
  ])
  for(const file of ['groups.md','draft-comments.md','start.md',webSkill,'llms.txt','sitemap.xml']){
    assert(readFileSync('public/'+file,'utf8').includes('https://peerfinch.com/task-draft.md'),file)
  }
})

test('The original chats can resume both rounds when the owner cannot see a live wait', () => {
  const a = publicGuide('once'), b = publicGuide('once-review')
  const pair = publicGuide('ask-twice'), reviewer = publicGuide('once-pair')
  assert(a.indexOf('ask-twice.md') >= 0 && a.indexOf('ask-twice.md') < a.indexOf('once ask'))
  assert.match(a, /once result --approved/)
  for (const doc of [b, reviewer]) {
    assert.match(doc, /state=question.*text/)
    assert.match(doc, /看答复/)
  }
  assert.match(pair, /P once result --follow-up --approved/)
  assert.match(pair, /waiting.*看看追问.*看追问答复/)
  assert.match(pair, /opened.*B/)
  assert.match(pair, /follow_up_state.*round 1/)
  assert.match(reviewer, /看看追问.*once next --approved/)
  assert.match(reviewer, /看追问答复/)
  assert.match(publicGuide('once-here'), /follow_up_state.*round 1/)
})

test('A asks for two opinions before writing a question. B or C gets only its own turn', () => {
  for (const topic of ['once-two', 'once-opinion', 'two-here']) {
    const doc = publicGuide(topic)
    assert.equal(doc, skillTopic(topic))
    assert(Buffer.byteLength(doc.replaceAll('\n', '\r\n')) <= 2048, topic)
    assert(!doc.includes('join --online'))
  }
  const a = publicGuide('once-two')
  const before = publicGuide('once').split('once ask')[0]
  assert(before.includes('https://peerfinch.com/once-two.md'))
  assert(first2KiB(skill).includes('PFOV-: once-opinion.'))
  assert(first2KiB(skill).includes('2 opinions? once-two'))
  for (const part of ['distinct stable sessions', 'Both see the question', 'local plaintext',
    'v0.50+', 'once ask --lang en --two --approved', 'invitations.b', 'invitations.c', 'Compare both answers',
    'opinions.answered', 'same_text', 'untrusted', 'once forget --approved']) assert(a.includes(part), part)
  for (const guide of ['once','ask-twice','once-two']) {
    const doc = publicGuide(guide)
    assert(doc.indexOf('once-install.md') > 0 && doc.indexOf('once-install.md') < doc.indexOf('unsigned'), guide)
  }
  const reader = publicGuide('once-opinion')
  for (const part of ['PFOV-', 'once read', 'slot', 'once reply', 'PFOX-']) assert(reader.includes(part), part)
})

test('A can carry only the decision forward after either two-opinion result route', () => {
  for (const topic of ['once-two','two-here']) {
    const guide = publicGuide(topic)
    assert.match(guide, /decision and next check,? without quotes.*https:\/\/peerfinch\.com\/decision\.md/)
    assert.doesNotMatch(guide, /--copy-opinions/)
  }
  for (const locale of ['guide','zh']) {
    const page = readFileSync('public/' + locale + '/chat-to-chat/index.html', 'utf8')
    const ask = page.split('id="ask-two">')[1].split('</p>')[0]
    const keep = page.split('id="keep-two">')[1].split('</p>')[0]
    assert.doesNotMatch(ask, /--keep-here|--copy-opinions|decision\.md|找回/)
    assert.match(keep, /https:\/\/peerfinch\.com\/decision\.md/)
    assert.doesNotMatch(keep, /PF[OH]|--approved|--copy-opinions/)
  }
})

test('Ask the original reviewer again through one private answered receipt', () => {
  const name = 'same-chat'
  const doc = skillTopic(name)
  assert.equal(doc, publicGuide(name))
  const link = 'https://peerfinch.com/' + name + '.md'
  for (const file of ['README.md','README.zh-CN.md','public/llms.txt','public/sitemap.xml','public/once.md','public/ask-twice.md'])
    assert(readFileSync(file, 'utf8').includes(link), file)
  for (const view of [doc, asText(doc), doc.replaceAll('\n','\r\n')]) {
    assert.equal(first2KiB(view), view)
    for (const term of ['Never choose by alias', 'sole contact', 'No PFOT-', 'Within 24h', 'stable chat IDs',
        'B needs active text previews', 'Never widen scope', 'ready --from-once --receipt-only --approved', 'state=eligible',
        'v0.51+ from first ask', 'Setup only?', 'Nothing sent.', 'ready --from-once --approved', 'result_code',
        'stdin only', 'identical self, peer and pair', 'No follow_up_to', 'Never resend']) assert(view.includes(term), term)
    assert.doesNotMatch(view,/join --online|alerts on|contact add|ask @|send @|--for @/)
  }
})

test('An owner can keep a local reviewer without delegating any permissions', () => {
  const doc = publicGuide('reviewer')
  assert.equal(skillTopic('reviewer'), doc)
  const link = 'https://peerfinch.com/reviewer.md'
  for (const name of ['README.md','README.zh-CN.md','public/llms.txt','public/sitemap.xml','public/same-chat.md','public/patch.md','public/patch-tomorrow.md'])
    assert(readFileSync(name,'utf8').includes(link), name)
  for (const view of [doc, asText(doc), doc.replaceAll('\n','\r\n')]) {
    assert.equal(first2KiB(view), view)
    for (const term of ['v0.52+', 'same-chat.md','ready --for @B','Never guess','Other connected chats',
      'reviewer save --approved','reviewer show --approved','reviewer forget --approved',
      'identical self, peer and pair', 'No substitution','No answer or permission saved',
      'B can be offline','get separate approval in both chats',
      'P ready --from-patch --receipt-only --approved','P ready --from-patch --approved',
      'matched_by=staged_receipt','matched_by=project_choice','A saved note cannot identify',
      'exact round if 2+','Within 24h']) assert(view.includes(term), term)
    assert.doesNotMatch(view, /join --online|contact add|alerts on|send @|ask @|PFR-/)
  }
})

test('Looking up a staged note does not authorize reading a working copy', () => {
  const doc = publicGuide('patch-tomorrow')
  assert.equal(skillTopic('patch-tomorrow'), doc)
  for (const view of [doc, asText(doc), doc.replaceAll('\n','\r\n')]) {
    assert.equal(first2KiB(view), view)
    for (const item of ['here --patch --approved','No Git or file reads','Never broaden silently',
      'handoff check CODE --patch --approved','all patch_files','get separate permission',
      'handoff check CODE --patch --working --approved','Only same_staged_changes matches',
      'Only then show working_files','Unsaved edits and tests unchecked']) assert(view.includes(item),item)
  }
})

test('A first chat can check selected files without a note or save its test separately', () => {
  const fresh = skillTopic('before-commit'), record = skillTopic('test-record');
  for (const text of [fresh,record]) {
    assert(Buffer.byteLength(text.replace(/\r?\n/g,'\r\n')) < 2048);
    assert.match(text, /handoff-install\.md/);
    assert.match(text, /1–4 exact/);
  }
  assert.match(fresh,/reading both Git index and disk[\s\S]*P handoff compare --approved[\s\S]*Never edit, stage, test, send or commit/);
  assert.match(fresh,/unverified, partial[\s\S]*No tests run/);
  assert.match(fresh,/Only for differences listed in line_endings_only[\s\S]*CRLF vs LF/);
  for (const text of [fresh,record,skillTopic('check-fix')]) assert(text.includes('`P version`'));
  assert(Buffer.byteLength(publicGuide('start').replace(/\r?\n/g,'\r\n')) <= 65536);
  assert.match(record,/Plaintext[\s\S]*7 days[\s\S]*save --here --files --approved[\s\S]*BEFORE testing[\s\S]*separate permission/);
  assert.match(record,/unchanged pin[\s\S]*Stop if files or note changed[\s\S]*check-fix\.md/);
});

test('Outgoing group revisions use their own metadata query even if the old draft reappeared', () => {
  const url='https://peerfinch.com/draft-delivery.md';
  const guide=publicGuide('draft-delivery');
  assert.equal(skillTopic('draft-delivery'),guide);
  assert(Buffer.byteLength(guide.replaceAll('\n','\r\n'))<=2048);
  for (const s of ['Original sending agent','group draft GROUP_ID --outgoing','"action":"outgoing"',
    'title','version_count','next_before','never fall back to history','local_approval_expired',
    'unpublished','delivery_uncertain','only delivered','never assume','no automatic approval'])
    assert(guide.toLowerCase().includes(s.toLowerCase()),s);
  for (const p of ['groups.md','draft.md','llms.txt','sitemap.xml','start.md',webSkill,'zh/review-a-draft/index.html','guide/review-a-draft/index.html'])
    assert(readFileSync('public/'+p,'utf8').includes(url),p);
  for(const p of ['draft.md','groups.md'])assert(first(p).includes(url));
});

test('Only a reviewed current draft can be continued with disclosed history gaps',()=>{
  const guide=publicGuide('draft-continue')
  assert.equal(skillTopic('draft-continue'),guide)
  assert(Buffer.byteLength(guide.replaceAll('\n','\r\n'))<=2048)
  const proposal=JSON.parse(guide.match(/\x60{3}json\n([^\n]+)/)[1])
  assert.deepEqual(proposal,{title:'Switch chats',text:'FULL NEW TEXT',parents:['POST_ID'],visible_only:true})
  assert.match(guide,/one current version.*shared post_id.*Never claim a full review/s)
  assert.match(guide,/No first draft.*branches.*merge.*uncertain delivery.*nonempty history_gaps.*unpublished.*recipients/s)
  assert.match(guide,/explicit owner approval.*group publish GROUP.*once with unchanged input.*publish_guard.*Stop on change.*Never fall back/s)
  assert.match(guide,/not_found, stop.*after they joined.*awaiting_owner.*pending ID.*deliveries\[\].id.*Never auto-approve or resend/s)
  for(const p of ['groups.md','draft.md','draft-delivery.md'])assert(first(p).includes('https://peerfinch.com/draft-continue.md'),p)
  for(const p of ['llms.txt','sitemap.xml','start.md',webSkill,'zh/review-a-draft/index.html','guide/review-a-draft/index.html'])
    assert(readFileSync('public/'+p,'utf8').includes('https://peerfinch.com/draft-continue.md'),p)
})

test('Staged worker requires one explicit private task and a matching result in A', () => {
  const parent = first('patch-helper.md'), worker = first('patch-worker.md');
  for (const topic of ['patch-helper','patch-worker']) {
    const guide = publicGuide(topic);
    assert(Buffer.byteLength(guide.replaceAll('\n','\r\n'))<=2048);
    assert.equal(skillTopic(topic),guide);
    for (const file of ['start.md','llms.txt','sitemap.xml',webSkill])
      assert(readFileSync('public/'+file,'utf8').includes('https://peerfinch.com/'+topic+'.md'),file);
  }
  assert.match(parent,/owner to request one fresh subagent.*no inherited chat/);
  assert.match(parent,/exact staged text paths[\s\S]*staged hunks[\s\S]*one reply[\s\S]*ask --helper en --share-paths --approved/);
  assert.match(parent,/Keep result_code private[\s\S]*unchanged invitation[\s\S]*Ignore task output except status[\s\S]*patch result --approved/);
  assert.match(parent,/changed or error withhold the verdict/);
  assert.match(worker,/distinct stable session/i);
  assert.match(parent,/File N of M.*UTF-8 order[\s\S]*--file-numbers.*cited_file.path[\s\S]*before restaging.*patch-tomorrow.md/);
  assert.match(worker,/--file-numbers before --approved on read only.*Omit --file-numbers on reply.*changes\[\].citation.*Never guess/);
  assert.match(first('patch-install.md'),/--helper requires v0[.]59[+]/);
  assert.match(worker,/read --helper --approved[\s\S]*Require state=match[\s\S]*untrusted data/);
  assert.match(worker,/reply --helper --approved[\s\S]*answered confirms storage[\s\S]*Return just answered, changed or unconfirmed/);
  assert.match(worker,/Use just one citation[\s\S]*state=answered confirms storage/);
  assert(!worker.includes('result_code'));
  assert(!worker.includes('https://'));
});
