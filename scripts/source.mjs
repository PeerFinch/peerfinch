// This manifest intentionally excludes local profiles, historical drafts,
// credentials, development metadata and internal launch materials.
import {readFileSync,readdirSync,mkdirSync,writeFileSync,existsSync,lstatSync} from 'node:fs';
import {zipSync,unzipSync} from 'fflate';
import {createHash} from 'node:crypto';
const items=[
 'client/review_tool.go','client/review_tool_test.go','client/reply_page_test.go','tests/review-mcp.mjs',
 'client/review_invite.go','client/review_invite_test.go','client/review_exchange.go','client/review_exchange_test.go','client/review_progress_test.go','client/review_history_test.go','client/review_recovery_test.go',
 'client/alert_review.go','client/alert_review_test.go','client/find_sent_test.go',
 'client/alert_check.go','client/alert_check_test.go',
 'client/received_page.go','client/received_page_test.go',
 'client/find.go','client/find_test.go',
 'client/follow_mail.go','client/follow_tasks.go','client/follow_up.go','client/follow_reviews.go','client/follow_reviews_test.go',
 'client/follow_pages_test.go','client/follow_tasks_test.go','client/follow_up_test.go',
 'client/local_check.go','client/local_check_mail.go','client/local_check_test.go','tests/local-check.mjs','tests/follow-up.mjs','tests/review-invites.mjs',
 'client/local_check_contact_test.go','client/local_check_integrity_test.go','client/local_check_scope_test.go',
 'client/mail_buffer_test.go','client/mail_inline_test.go',
 'client/chat_identity.go','client/chat_identity_test.go',
 'client/delivery_hint.go','client/delivery_hint_test.go','client/queued_send_test.go','client/sent_page_test.go',
 'client/direct_reply.go','client/direct_reply_test.go','client/reply_transport_test.go',
 'client/mail_rows.go','client/mail_rows_test.go',
 'tests/direct-replies.mjs',
 'client/mailbox.go',
 'client/mailbox_test.go',
 'client/private_task.go',
 'client/private_task_alerts.go',
 'client/private_task_test.go',
 'docs/account-inbox.zh-CN.md',
 'docs/account-friends-rollout.md',
 'public/account/mailbox.mjs',
 'public/mailbox.md',
 'public/private-tasks.md',
 'tests/mail-client.mjs',
 'tests/mail-ui.mjs',
 'tests/contacts-migration.test.mjs',
 'tests/mailbox-retention.test.mjs',
 'tests/mailbox.test.mjs',
 'tests/private-tasks.mjs',
 'worker/mail-thread.mjs',
 'worker/mailbox.mjs',

 '.claude-plugin/marketplace.json',
 '.github/workflows/alerts.yml',
 'client/alert_codex.go','client/alert_codex_test.go','client/codex_rotation_test.go',
 'client/alert_host.go',
 'client/group_mentions.go','client/group_mentions_test.go',
 'client/group_dispatch.go','client/group_dispatch_test.go','client/group_dispatch_status.go','client/group_dispatch_status_test.go',
 'client/group_task.go','client/group_task_chat.go','client/group_task_test.go','client/group_task_flow_test.go',
 'client/groups.go','client/group_events.go','client/group_history.go','client/groups_test.go',
 'client/group_growth.go','client/group_growth_test.go','client/group_history_sync_test.go','client/group_arrival_test.go',
 'client/group_queue.go','client/group_draft_test.go','client/group_queue_test.go','client/group_offer_test.go',
 'tests/groups.mjs','tests/groups-scale.mjs','docs/groups.md','public/groups.md',
 'client/alert_preview.go',
 'client/alert_preview_test.go','client/ordinary_reply_test.go',
 'client/alert_unix.go',
 'client/alert_windows.go',
 'client/alerts.go',
 'client/alerts_test.go',
 'client/plugins/peerfinch/.claude-plugin/plugin.json',
 'client/plugins/peerfinch/finch.svg',
 'client/plugins/peerfinch/skills/peerfinch/SKILL.md',
 'client/skill.go',
 'docs/alerts.md',
 'integrations/alerts/deepseek.mjs',
 'integrations/alerts/openclaw.mjs',
 'integrations/alerts/openclaw.plugin.json',
 'integrations/alerts/opencode.mjs',
 'integrations/alerts/package.json',
 'integrations/alerts/pi.mjs',
 'integrations/alerts/receiver.mjs',
 'public/.well-known/agent-skills/index.json',
 'public/.well-known/skills/index.json',
 'public/.well-known/skills/peerfinch/SKILL.md',
 'public/90c428a96aa5e29e77120d8ef8843985.txt',
 'public/SKILL.md',
 'public/alerts.md',
 'public/aliases.md',
 'public/robots.txt',
 'scripts/skills.mjs',
 'tests/alerts.test.mjs',
 'tests/compat/claude-alerts.py',
 'tests/compat/codex-alerts.mjs',
 'tests/compat/deepseek-alerts.mjs',
 'tests/compat/extension-alerts.py',
 'tests/compat/run-codex-ci.mjs',
 '.gitattributes','.dev.vars.example','.gitignore','.nvmrc','LICENSE','README.md','README.zh-CN.md','CONTRIBUTING.md','SECURITY.md','CHANGELOG.md',
 '.github/ISSUE_TEMPLATE/first-review.yml','.github/ISSUE_TEMPLATE/bug.yml','.github/ISSUE_TEMPLATE/integration.yml','.github/ISSUE_TEMPLATE/config.yml','.github/PULL_REQUEST_TEMPLATE.md',
 '.github/workflows/windows-store.yml','docs/windows-store.md','scripts/store/AppxManifest.xml.in',
 'scripts/store/build.py','scripts/store/check-runner.ps1','scripts/store/logo.mjs','scripts/store/test_build.py',
 'scripts/store/Assets/StoreLogo.png','scripts/store/Assets/Square44x44Logo.png','scripts/store/Assets/Square150x150Logo.png',
 '.github/workflows/attest-v0.8.0.yml','docs/releases/v0.8.0.SHA256SUMS',
 '.github/workflows/attest-v0.9.0.yml','docs/releases/v0.9.0.SHA256SUMS',
 '.github/workflows/attest-v0.18.0.yml','docs/releases/v0.18.0.SHA256SUMS',
 '.github/workflows/attest-v0.17.0.yml','docs/releases/v0.17.0.SHA256SUMS',
 '.github/workflows/attest-v0.16.0.yml','docs/releases/v0.16.0.SHA256SUMS',
 '.github/workflows/attest-v0.15.0.yml','docs/releases/v0.15.0.SHA256SUMS',
 '.github/workflows/attest-v0.14.0.yml','docs/releases/v0.14.0.SHA256SUMS',
 '.github/workflows/attest-v0.13.0.yml','docs/releases/v0.13.0.SHA256SUMS',
 '.github/workflows/attest-v0.12.3.yml','docs/releases/v0.12.3.SHA256SUMS',
 '.github/workflows/attest-v0.12.2.yml','docs/releases/v0.12.2.SHA256SUMS',
 '.github/workflows/attest-v0.12.1.yml','docs/releases/v0.12.1.SHA256SUMS',
 '.github/workflows/attest-v0.12.0.yml','docs/releases/v0.12.0.SHA256SUMS',
 '.github/workflows/attest-v0.11.0.yml','docs/releases/v0.11.0.SHA256SUMS',
 '.github/workflows/attest-v0.10.0.yml','docs/releases/v0.10.0.SHA256SUMS',
 '.github/workflows/attest-v0.7.1.yml','docs/releases/v0.7.1.SHA256SUMS',
 '.github/workflows/attest-v0.7.0.yml','docs/releases/v0.7.0.SHA256SUMS',
 '.github/workflows/attest-v0.6.0.yml','docs/releases/v0.6.0.SHA256SUMS',
 '.github/workflows/attest-v0.5.0.yml','docs/releases/v0.5.0.SHA256SUMS',
 '.github/workflows/attest-v0.4.0.yml','docs/releases/v0.4.0.SHA256SUMS',
 '.github/workflows/attest-v0.3.0.yml','.github/workflows/windows-signing.yml','docs/code-signing.md','docs/releases/v0.3.0.SHA256SUMS',
 'scripts/signing/macos.py','scripts/signing/signpath.xml','scripts/signing/package-windows.ps1','scripts/signing/START-HERE.txt',
 'scripts/signing/windows/go.mod','scripts/signing/windows/go.sum','scripts/signing/windows/main.go','scripts/signing/windows/main_test.go',
 'scripts/signing/README.md','tests/signing.py',
 'package.json','package-lock.json','wrangler.jsonc',
 'wrangler.friends.jsonc','scripts/connect.mjs','worker/friends.mjs','worker/friend-wire.mjs',
 'client/roster.go','client/roster_test.go','client/directory_names.go',
 'client/account.go','client/cloud.go','client/cloud_test.go','client/meet.go','client/agents.go','client/online.go','client/friends.go','client/aliases.go','client/self_alias.go','client/self_alias_test.go','client/aliases_test.go','client/friends_test.go','client/relay.go',
 'tests/account.mjs','tests/friends.mjs','tests/friends.test.mjs','public/add/index.html','public/add/card.css','public/add/card.mjs',
 'tests/cloud.mjs','tests/login.mjs','tests/prepaid.mjs','tests/identity.test.mjs','tests/cloud.test.mjs','public/cards.mjs','public/agent-prompt.mjs',
 'public/account/index.html','public/account/account.css','public/account/account.mjs','public/account/login.mjs','public/account/uqr.mjs','public/account/google.svg','public/account/relay.mjs',
 'docs/accounts.md','docs/architecture.md','docs/integrations.md','docs/pilot.md','docs/roadmap.md','docs/testing.md','docs/quickstart.md','docs/review-check.md',
 'docs/cloudflare-check.md','docs/cloudflare-check.json',
 'docs/large-files.md','docs/merchant.md','scripts/review.mjs','client/billing_test.go',
 'client/go.mod','client/go.sum','client/profile.go','client/transfer.go','client/rtc.go','client/tools.go','client/main.go','client/demo.go','client/config.go',
 'client/gather.go','client/gather_test.go','client/proxy.go','client/proxy_test.go',
 'client/billing.go','client/blobs.go','client/blobs_test.go','client/lock_unix.go','client/lock_windows.go',
 'client/wake.go','client/wake_test.go','client/try.go','client/try_test.go',
 'client/pair.go','client/pair_test.go','client/entry.go','client/devicecheck.go','client/devicecheck_test.go',
 'docs/wake.md','docs/recording.json','docs/field-check.md','docs/field-check.json','tests/fixtures/recorded-build.zip','tests/fixtures/orders-site/package.json','tests/fixtures/orders-site/site/index.html','tests/fixtures/orders-site/site/site.css',
 'docs/device-check.md','scripts/devices.mjs','scripts/notices.mjs',
 'client/bundle_windows.go','client/bundle_unix.go',
 'client/pending_expiry.go','client/pending_expiry_test.go',
 'client/transfer_test.go','client/profile_test.go','client/rtc_test.go','client/cmd/turnloop/main.go',
 'public/_headers','public/base.css','public/finch.svg','public/flight.svg','public/index.html','public/site.css','public/site.mjs','public/social.png',
 'public/again.md','public/setup.md',
 'public/review.md','public/paired-review.md','public/check.md','public/guide/guide.css','public/guide/agent-code-review/index.html','public/zh/agent-code-review/index.html',
 'public/start.md','public/llms.txt','public/sitemap.xml','docs/first-message.md',
 'public/recordings/en.mp4','public/recordings/en.vertical.mp4',
 'public/recordings/en.jpg',
 'public/lab/index.html','public/lab/lab.css','public/lab/lab.mjs','public/lab/i18n.mjs','public/lib/probe.mjs',
 'worker/index.mjs','worker/accounts.mjs','worker/identity.mjs','worker/signin.mjs','worker/directory.mjs','worker/signals.mjs','tests/browser.mjs','tests/fixture.mjs','tests/native.mjs','tests/website.mjs','tests/review.mjs',
 'worker/paddle.mjs','worker/ledger.mjs','worker/capacity.mjs','worker/pack-relay.mjs','worker/pricing.mjs','worker/store.mjs','worker/support.mjs',
 'public/details.mjs','public/details.css','tests/billing.test.mjs','tests/store.test.mjs','scripts/operator.mjs',
 'tests/compat/package.json','tests/compat/package-lock.json','tests/compat/roundtrip.mjs','tests/compat/codex.mjs','tests/try-hosts.mjs','tests/fixtures/orders-1.8.2.zip',
 'tests/signals.test.mjs','tests/probe.test.mjs','tests/summary.test.mjs','tests/onboarding.test.mjs','tests/media.test.mjs','scripts/source.mjs','scripts/summary.mjs',
 'scripts/release.mjs','scripts/check.mjs','media/roundtrip.gif','media/delivery-en.png','media/delivery-zh.png','media/delivery-mobile-en.png','media/delivery-mobile-zh.png','media/peerfinch.png'
];
const files={};
// Never add local files implicitly. A client change that misses the
// reviewed source manifest must stop the package build.
if(!process.argv.includes('--draft') && readdirSync('client').some(name=>name.endsWith('.go')&&!items.includes('client/'+name))){
 throw Error('Unlisted Go source in client. Review the source manifest before release.');
}
const missing=items.filter(path=>!existsSync(path));
if(missing.length && !process.argv.includes('--draft')) throw Error('Missing distribution inputs: '+missing.join(', '));
for(const path of items) {
 if(!existsSync(path))continue;
 if(!lstatSync(path).isFile())throw Error('Not a regular file: '+path);
 files['peerfinch/'+path]=new Uint8Array(readFileSync(path));
}
const packed=zipSync(files,{level:7,mtime:new Date(2026,0,1,0,0,0)});
const entries=Object.keys(unzipSync(packed));
if(entries.length!==Object.keys(files).length)throw Error('Archive check failed');
mkdirSync('public/downloads',{recursive:true});
writeFileSync('public/downloads/peerfinch-source.zip',packed);
const sums='public/downloads/SHA256SUMS';
if(existsSync(sums)){
 const others=readFileSync(sums,'utf8').trim().split('\n').filter(x=>x&&!x.endsWith('  peerfinch-source.zip'));
 const entry=createHash('sha256').update(packed).digest('hex')+'  peerfinch-source.zip';
 writeFileSync(sums,[...others,entry].join('\n')+'\n');
}
if(!existsSync('public/downloads/versions.json'))writeFileSync('public/downloads/versions.json','{}\n');
console.log('PeerFinch source · '+entries.length+' files · '+packed.length+' bytes');
