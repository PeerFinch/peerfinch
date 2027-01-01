// Run from the repository root. Set PEERFINCH_BINARY to test a built client.
// Optionally supply PEERFINCH_PREVIOUS_BINARY from v0.45 for a cross-version save.
import assert from 'node:assert/strict';
import {execFileSync, spawnSync} from 'node:child_process';
import {mkdirSync, mkdtempSync, readFileSync, renameSync, rmSync, writeFileSync} from 'node:fs';
import {tmpdir} from 'node:os';
import {dirname, join, resolve} from 'node:path';

const guide = name => readFileSync('public/handoff' + name + '.md', 'utf8');
for (const name of ['', '-local', '-install', '-reply', '-exact-reply', '-review', '-result']) {
  const text = guide(name);
  assert(Buffer.byteLength(text.replace(/\r?\n/g, '\r\n')) <= 2048, 'handoff' + name + ' exceeds 2 KiB');
  if (['-reply', '-exact-reply', '-review', '-result'].includes(name)) {
    assert(text.includes('https://peerfinch.com/handoff-local.md'));
    assert.doesNotMatch(text, /handoff here --approved/);
  }
}
const local = guide('-local');
const query = local.match(/`P (handoff here --files --approved)` with `(\{[^\n`]+\})`/);
assert(query, 'Show the exact command with a working JSON example');
const args = query[1].split(' ');
const {files:[client]} = JSON.parse(query[2]);
assert.equal(client, '客户/周报.md');
for (const name of [client, 'mobile/cart.ts']) assert(guide('').includes(name));
for (const cue of ['P help handoff', '--here --files', '--patch', 'Never broaden without approval',
                   'Ask on ties', 'Never pick by time', 'full saved files array']) assert(local.includes(cue), cue);

const root = mkdtempSync(join(tmpdir(), 'pf-handoff-files-'));
const project = join(root, 'project');
const home = join(root, 'home');
const binary = process.env.PEERFINCH_BINARY ? resolve(process.env.PEERFINCH_BINARY)
  : join(root, process.platform === 'win32' ? 'client.exe' : 'client');
const old = process.env.PEERFINCH_PREVIOUS_BINARY ? resolve(process.env.PEERFINCH_PREVIOUS_BINARY) : binary;
const env = {HOME:home, USERPROFILE:home, XDG_CONFIG_HOME:home, APPDATA:home, LOCALAPPDATA:home,
  TEMP:root, TMP:root, TMPDIR:root, PATH:home};
function run(bin, argv, body, success = true) {
  const r = spawnSync(bin, argv, {cwd:project, env, encoding:'utf8', input:JSON.stringify(body), timeout:10000});
  assert.ifError(r.error);
  assert.equal(r.signal, null);
  if (!success) {
    assert.notEqual(r.status, 0);
    assert.equal(r.stdout, '');
    return;
  }
  assert.equal(r.status, 0, r.stderr);
  return argv[0] === 'handoff' ? JSON.parse(r.stdout) : r.stdout;
}
function save(bin, goal, files, indexed = true) {
  const flags = [...(indexed ? ['--here'] : []), ...(files ? ['--files'] : [])];
  const result = run(bin, ['handoff','save',...flags,'--approved'],
    {goal,context:'PRIVATE_BODY',next:'PRIVATE_NEXT',files});
  assert.equal(result.state, 'saved');
  return result.code;
}
function find(files, ...expected) {
  const result = run(binary, args, {files});
  assert.equal(result.state, expected.length ? 'found' : 'empty');
  assert.deepEqual((result.choices || []).map(c=>c.code).sort(), expected.sort());
  assert.doesNotMatch(JSON.stringify(result), /PRIVATE_|\.md|\.csv|\.ts|sha256/);
}
try {
  if (!process.env.PEERFINCH_BINARY) {
    execFileSync('go', ['build','-buildvcs=false','-mod=readonly','-o',binary,'.'], {cwd:'client',
      env:{...process.env,GOPROXY:'off',GONOPROXY:'none',GOTOOLCHAIN:'local',GOWORK:'off'}});
  }
  for (const dir of [home,project]) mkdirSync(dir, {mode:0o700});
  assert.equal(run(binary, ['guide','handoff-local']), local);
  assert.match(run(binary, ['help','handoff']), /here --files/);
  if (old !== binary) assert.doesNotMatch(run(old, ['help','handoff']), /here --files/);
  const internal = '内部/周报.md', totals = '客户/合计.csv', mobile = 'mobile/cart.ts', web = 'web/cart.ts';
  const details = 'mobile/retry.ts';
  for (const file of [client,internal,totals,mobile,web,details]) {
    mkdirSync(dirname(join(project,file)), {recursive:true});
    writeFileSync(join(project,file), 'PRIVATE_CONTENT');
  }
  const weekly = save(old, '本周周报', [client,totals]);
  const team = save(binary, '本周周报', [internal]);
  save(binary, '本周周报');
  save(binary, '本周周报', [client], false);
  renameSync(join(project,client), join(project,'moved.md'));
  find([client], weekly);
  find([internal], team);
  for (const files of [['周报.md'],['客户/周报.MD'],['moved.md'],[client,internal]]) find(files);
  run(binary, args.slice(0,-1), {files:[client]}, false);
  run(binary, args, {files:[]}, false);
  if (old !== binary) run(old, args, {files:[client]}, false);
  const retry = save(binary, 'Prevent duplicate orders', [mobile,details]);
  const other = save(binary, 'Prevent duplicate orders', [mobile]);
  const desktop = save(binary, 'Prevent duplicate orders', [web]);
  find([web], desktop);
  find([mobile], retry, other);
  find([details,mobile], retry);
  run(binary, ['handoff','check',retry,'--approved'], {files:[mobile]}, false);
  const check = run(binary, ['handoff','check',retry,'--approved'], {files:[details,mobile]});
  assert.equal(check.version_state, 'unchanged');
  assert.equal(run(old, ['handoff','open',retry,'--approved']).note.context, 'PRIVATE_BODY');
  console.log('PASS file lookup in a new process, same titles, exact paths, ties, old records and separate checks');
} finally {
  rmSync(root, {recursive:true, force:true, maxRetries:3});
}
