import {checkPrevious} from '../tests/previous-client.mjs';
import {execFileSync} from 'node:child_process';
import {readFileSync} from 'node:fs';
// Suites supply their own host sessions, even when run from an agent chat.
for(const key of ['CODEX_THREAD_ID','CLAUDE_CODE_SESSION_ID','CLAUDE_CODE_MESSAGING_SOCKET','CLAUDE_CODE_MESSAGING_TOKEN'])delete process.env[key];
function run(cmd,args,cwd='.'){
  console.log('\n› '+cmd+' '+args.join(' '));
  execFileSync(cmd,args,{cwd,stdio:'inherit',env:{...process.env,WRANGLER_SEND_METRICS:'false',CI:'1'}});
}
checkPrevious();
run(process.execPath,['scripts/skills.mjs']);
run(process.execPath,['docs/order-retry.mjs']);
if(process.argv.includes('--release')){
  // Generated downloads stay out of Git. Exercise exactly the files that will
  // be served, including the source archive, in a clean release checkout.
  const {version}=JSON.parse(readFileSync('package.json','utf8'));
  const pinned=readFileSync('docs/releases/v'+version+'.SHA256SUMS');
  run(process.execPath,['scripts/release.mjs']);
  run(process.execPath,['scripts/installed.mjs']);
  const built=readFileSync('artifacts/v'+version+'/SHA256SUMS');
  if(!built.equals(pinned))throw Error('Rebuilt release differs from the pinned archives');
}else{
  run(process.execPath,['scripts/source.mjs']);
}
run(process.execPath,['--test','tests/previous-client.test.mjs','tests/autosave.test.mjs','tests/booking-review.test.mjs','tests/alerts.test.mjs','tests/probe.test.mjs','tests/signals.test.mjs','tests/summary.test.mjs','tests/onboarding.test.mjs','tests/skill-assets.test.mjs','tests/github-once.test.mjs','tests/github-staged.test.mjs','tests/revisit-guide.test.mjs','tests/branch-guide.test.mjs','tests/branch-entry.test.mjs','tests/patch-context.test.mjs','tests/reuse.test.mjs','tests/installed.test.mjs','tests/reconnect.test.mjs','tests/inbox-guide.test.mjs','tests/receipts-guide.test.mjs','tests/resume-guide.test.mjs','tests/draft-return-page.test.mjs','tests/media.test.mjs','tests/billing.test.mjs','tests/store.test.mjs','tests/friends.test.mjs','tests/identity.test.mjs','tests/cloud.test.mjs','tests/mailbox.test.mjs','tests/contacts-migration.test.mjs','tests/mailbox-retention.test.mjs']);
run('go',['vet','./...'],'client');
// The client suite includes real listener restarts and offline timeouts.
run('go',['test','-count=1','-timeout=25m','./...'],'client');
run('go',['vet','-tags','devicecheck','./...'],'client');
run('go',['test','-tags','devicecheck','-run','^TestCheck','-count=1','./...'],'client');
run(process.execPath,['node_modules/wrangler/bin/wrangler.js','deploy','--dry-run','--outdir','.build/worker']);
run(process.execPath,['scripts/connect.mjs','https://connect.example.org','live-relay']);
for(const suite of ['login','website','opinion','chat-to-chat','two-reviewers','check-before-commit','delegate','ask-twice','packing-story','order-retry','review','review-invites','review-mcp','check-mcp','staged-review','browser','native','friends','account','groups','cloud','mail-client','mail-ui','private-tasks','task-files','direct-replies','conversations','local-check','follow-up'])run(process.execPath,['tests/'+suite+'.mjs']);
run(process.execPath,['tests/compat/selected-check.mjs']);
run(process.execPath,['tests/compat/handoff.mjs']);
run(process.execPath,['tests/compat/handoff-files.mjs']);
run(process.execPath,['tests/compat/project-review.mjs']);
run(process.execPath,['--test','tests/compat/project-reviewer.mjs']);
run(process.execPath,['tests/compat/staged-exact.mjs']);
run(process.execPath,['tests/compat/once.mjs']);
run(process.execPath,['tests/compat/once-pair.mjs']);
run(process.execPath,['tests/compat/keep-check.mjs']);
run(process.execPath,['tests/compat/ticket-preview.mjs']);
run(process.execPath,['--test','tests/compat/private-receipt.mjs']);
run(process.execPath,['--test','tests/compat/private-receipts.mjs']);
run(process.execPath,['--test','tests/compat/private-draft.mjs']);
run(process.execPath,['tests/site-static.mjs','--hold-main']);
run(process.execPath,['tests/compat/decision.mjs']);
run(process.execPath,['--test','tests/compat/ask-here.mjs']);
run(process.execPath,['--test','tests/compat/ask-inbox.mjs']);
run(process.execPath,['tests/compat/patch.mjs']);
run(process.execPath,['tests/compat/patch-helper.mjs']);
run(process.execPath,['tests/compat/patch-helper-return.mjs']);
run(process.execPath,['tests/compat/branch-review.mjs']);
run(process.execPath,['tests/compat/patch-compare.mjs']);
run(process.execPath,['tests/compat/patch-order.mjs']);
run(process.execPath,['tests/compat/next-day.mjs']);
run(process.execPath,['tests/compat/editor.mjs']);
run(process.execPath,['tests/compat/draft-comments.mjs']);
run(process.execPath,['tests/compat/draft-resume.mjs']);
run(process.execPath,['tests/draft-story.mjs']);
run(process.execPath,['tests/compat/exchange.mjs']);
run(process.execPath,['tests/compat/compare-file.mjs']);
run(process.execPath,['tests/compat/exact-answer.mjs']);
run(process.execPath,['tests/compat/first-handoff.mjs']);
run(process.execPath,['--test','tests/compat/ask-restart.mjs']);
run(process.execPath,['tests/compat/one-answer.mjs']);
run(process.execPath,['tests/compat/answer-by-id.mjs']);
run(process.execPath,['tests/compat/later-after-reply.mjs']);
run(process.execPath,['tests/compat/group-draft.mjs']);
run(process.execPath,['tests/conversations.mjs','--en']);
run(process.execPath,['tests/cloud.mjs','--auto']);
console.log('\n✓ Local checks complete. No live deployment.');
