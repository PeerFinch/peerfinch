import test from 'node:test';
import assert from 'node:assert/strict';
import {createHash} from 'node:crypto';
import {readFileSync,readdirSync} from 'node:fs';
import {unzipSync} from 'fflate';

const contents=f=>readFileSync(f,'utf8');
const proof=JSON.parse(contents('docs/recording.json'));
test('Both READMEs and both site languages share the English recording',()=>{
 const english=contents('README.md'),translated=contents('README.zh-CN.md');
 assert.match(english,/<h1 align="center"><img src="public\/finch.svg" [^>]+> PeerFinch<\/h1>/);
 assert.match(english,/Let your AI agents work together\./);
 assert.match(translated,/让你的 AI Agent 一起干活/);
 for(const [md,lang] of [[english,'en'],[translated,'zh']]){
   const diagram=lang==='zh'?'public/zh/delivery.png':'media/delivery-en.png';
   const intro=md.split('\n## ')[0];
   assert(intro.includes(diagram));
   assert(intro.includes('#connect')&&intro.includes('recordings/en.mp4'));
   assert.doesNotMatch(intro,/demo-|Maya|release\.zip|小王/);
   assert(intro.includes('https://peerfinch.com/connect.md'));
   assert(md.includes('https://peerfinch.com/start.md#upgrade'));
   const landing=contents(lang==='zh'?'public/zh/index.html':'public/index.html');
   assert.match(landing,/<link [^>]+type="text\/markdown" [^>]*href="https:\/\/peerfinch\.com\/connect\.md">/);
   assert(intro.includes('#review'));
   assert(md.includes('template=first-review.yml'));
   assert.match(intro,lang==='zh'?/无需注册|不用注册/:/no sign-?up/i);
   const narrow='media/delivery-mobile-'+lang+'.png';
   assert(intro.includes('<source media="(max-width: 600px)" srcset="'+narrow+'">'));
   const mobile=readFileSync(narrow);
   assert.equal(mobile.readUInt32BE(16),648);
   assert(mobile.readUInt32BE(20)>=580);
   const bytes=readFileSync(diagram);
   if(lang==='zh') assert.deepEqual(bytes,readFileSync('media/delivery-zh.png'));
   assert.equal(bytes.readUInt32BE(16),1648);
   assert.equal(bytes.readUInt32BE(20),668);
 }
 assert.match(english,/href="README.zh-CN.md"/);
 assert.match(translated,/href="README.md"/);
 assert.doesNotMatch(english.replaceAll('简体中文',''),/\p{Script=Han}/u);
 for(const md of [english,translated]){
  assert.match(md,/media\/roundtrip\.gif/);
  assert.match(md,/public\/recordings\/en\.mp4/);
  assert.match(md,/public\/recordings\/en\.vertical\.mp4/);
  assert.ok(md.includes('v'+JSON.parse(contents('package.json')).version));
 }
 assert.deepEqual(readdirSync('public/recordings').sort(),['en.jpg','en.mp4','en.vertical.mp4']);
 for(const file of ['public/index.html','public/lab/index.html']){
   assert.match(contents(file),/<html lang="en">/);
   assert.doesNotMatch(contents(file),/\p{Script=Han}/u);
 }
});
test('Recorded package matches the two-file source fixture and media hashes',()=>{
 for(const [file,value] of Object.entries(proof.sha256_files)){
   const digest=createHash('sha256').update(readFileSync(file)).digest('hex');
   assert.equal(value,digest,file);
 }
 const received=readFileSync('tests/fixtures/recorded-build.zip');
 assert.equal(received.length,proof.bytes);
 assert.equal(createHash('sha256').update(received).digest('hex'),proof.sha256);
 const files=unzipSync(received);
 assert.deepEqual(Object.keys(files).sort(),['site/','site/index.html','site/site.css']);
 for(const name of ['site/index.html','site/site.css']){
  assert(readFileSync('tests/fixtures/orders-site/'+name).equals(files[name]));
 }
 const t=proof.elapsed_ms;
 assert(t.send<=t.stored && t.stored<=t.notification_attempt && t.notification_attempt<t.inbox_tool && t.inbox_tool<t.visible_response);
 assert.equal(proof.inbox_reads,1);
 assert.equal(proof.attempts,1);
 assert.equal(proof.environment.receiver_input_after_start,false);
});

test('Field evidence separates stock clients, private relay and unsuccessful direct runs',()=>{
 const raw=contents('docs/field-check.json');
 const record=JSON.parse(raw);
 assert.doesNotMatch(raw,/(?:\b(?:\d{1,3}\.){3}\d{1,3}\b(?!-alpha)|@|(?:\/Users\/|\/home\/|[a-z]:\\\\)|pf-lan1\.|\b(?:credential|password|token|sessionId|pilot_access)\b)/i);
 assert.equal(record.preview,'0.1.0-alpha.2');
 assert.deepEqual(record.device_tests.map(d=>d.target).sort(),['darwin-arm64','linux-amd64','windows-amd64']);
 for(const d of record.device_tests){
   assert.equal(d.cli_demo,'pass');
   assert(d.matched_reference && d.local_wake_ms>0);
   assert.match(d.client_zip_sha256,/^[a-f0-9]{64}$/);
   assert.match(d.checker_zip_sha256,/^[a-f0-9]{64}$/);
 }
 const round=record.three_clients;
 assert.equal(round.version,record.preview);
 assert.equal(round.order[0],round.order.at(-1));
 assert.equal(new Set(round.order).size,3);
 assert.equal(round.test_log.filter(l=>l.includes('ACK, ZIP verified')).length,3);
 assert(round.test_log.some(line=>line.includes(round.sha256)));
 assert.deepEqual(round.after_restart,{linux:2,macos:3,windows:3});
 const trials=record.cross_network.trials;
 assert.deepEqual(trials.filter(t=>t.outcome!=='pass').map(t=>t.requested),['direct','direct']);
 assert.deepEqual(trials.filter(t=>t.requested==='auto').map(t=>t.selected),['srflx','relay']);
 const live=trials.filter(t=>t.read_ms>0);
 assert.equal(new Set(live.map(t=>t.recipient)).size,3);
 assert(live.every(t=>t.matched_reference && t.notice_count===1 && t.inbox_reads===1));
 for(const f of ['README.md','README.zh-CN.md']){
   assert(contents(f).includes('docs/field-check.md'));
 }
});

test('deployed service evidence keeps diagnostic routes, built clients and real inbox reads distinct',()=>{
 const raw=contents('docs/cloudflare-check.json'), record=JSON.parse(raw);
 assert.doesNotMatch(raw,/(?:\b(?:\d{1,3}\.){3}\d{1,3}\b|@|\/home\/|\/Users\/|[a-z]:\\\\|workers\.dev|pf1\.|https?:|Bearer |ice-ufrag|candidate:|\b(?:credential|password|token|sessionId|pilot_access)\b)/i);
 // The remote trial belongs to alpha.3. Later local builds must never inherit
 // credit for a provider trial until that exact build is tested on real devices.
 assert.equal(record.preview,'0.1.0-alpha.3');
 const build=JSON.parse(contents('package.json')).version;
 assert.ok(contents('public/index.html').includes('v'+build));
 assert.ok(contents('client/main.go').includes('const version = "'+build+'"'));
 assert.deepEqual(Object.keys(record.archives).sort(),['darwin-arm64','linux-amd64','windows-amd64']);
 for(const f of ['README.md','README.zh-CN.md'])assert(contents(f).includes('docs/cloudflare-check.md'));
 assert.equal(record.deployment.ssh_forwarding_for_app,false);
 assert.equal(record.network.mainland_validated,false);
 assert.equal(record.round_trip.runs.length,4);
 for(const r of record.round_trip.runs){
  assert.deepEqual(r.history_rows,{linux:2,mac:3,win:3});
  assert.equal(r.duplicates,0);
  assert.equal(r.ack_export_verified_at_seconds.length,3);
  assert(r.restart_verified_at_seconds>=r.ack_export_verified_at_seconds.at(-1));
 }
 const forced=record.route_observations.runs.relay;
 assert.equal(forced.length,6);
 assert(forced.every(x=>x.local_type==='relay'&&x.peer_type==='relay'));
 const live=record.live_codex.runs;
 assert.equal(new Set(live.map(r=>r.receiver)).size,3);
 assert(live.every(r=>r.matched_reference&&r.inbox_reads===1&&r.notice_count===1&&r.inbox_read_after_save_ms>0));
 const files=record.larger_payloads.runs;
 assert(files.some(r=>r.outcome==='unconfirmed'&&r.last_seen==='queued'));
 const large=files.filter(r=>r.bytes===8*1024*1024&&r.offered_turn==='tls443');
 assert.equal(new Set(large.map(r=>r.receiver)).size,2);
 assert(large.every(r=>r.outcome==='verified'&&r.sha256===large[0].sha256));
 assert.equal(record.cleanup.worker_get_after_delete,404);
 assert.equal(record.cleanup.turn_key_get_after_delete,404);
 assert.equal(record.cleanup.cli_authenticated_after_logout,false);
});
