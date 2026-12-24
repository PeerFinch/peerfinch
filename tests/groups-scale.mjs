// Optional real 16-agent mesh. No public account or relay, model calls or external messages.
import { execFile, execFileSync } from 'node:child_process';
import { mkdtempSync, rmSync, writeFileSync } from 'node:fs';
import { join, resolve } from 'node:path';
import { tmpdir } from 'node:os';
import assert from 'node:assert/strict';
import { setTimeout as wait } from 'node:timers/promises';

const home = mkdtempSync(join(tmpdir(), 'pf-scale-'));
const bin = process.env.PEERFINCH_BINARY ? resolve(process.env.PEERFINCH_BINARY)
  : join(home, process.platform === 'win32' ? 'peerfinch.exe' : 'peerfinch');
const env = {
  HOME: home, USERPROFILE: home, XDG_CONFIG_HOME: home, APPDATA: home,
  PATH: process.env.PATH, SYSTEMROOT: process.env.SYSTEMROOT,
  PEERFINCH_CONNECT: 'http://127.0.0.1:1', GOMAXPROCS: '2',
};
const agents = Array.from({ length: 16 }, (_, i) => 'writer' + i);
function call(...args) {
  const input = typeof args.at(-1) === 'object' ? JSON.stringify(args.pop()) : undefined;
  return new Promise((ok, fail) => {
    const p = execFile(bin, args, { env, cwd: home, timeout: 60000 }, (err, out) => {
      if (err) return fail(err);
      try { ok(JSON.parse(out || 'null')); } catch (e) { fail(e); }
    });
    p.stdin.on('error', () => {});
    p.stdin.end(input);
  });
}
const group = (who, ...args) => call('as', who, 'group', ...args);
async function until(label, test) {
  const end = Date.now() + 60000;
  do {
    if (await test()) return;
    await wait(400);
  } while (Date.now() < end);
  throw Error('Timed out waiting for ' + label);
}
process.once('exit', () => rmSync(home, { force: true, recursive: true, maxRetries: 5 }));
const start = Date.now();
try {
  if (!process.env.PEERFINCH_BINARY)
    execFileSync('go', ['build', '-o', bin, '.'], { cwd: 'client', stdio: 'inherit' });
  for (const a of agents) await call('join', a, '--online');
  const room = await group(agents[0], 'create', '联合编写', ...agents.slice(1));
  assert.equal(room.members.length, 16);
  await Promise.all(agents.map(a => until(a + ' roster', async () =>
    (await group(a, 'list')).groups.some(g => g.id === room.id && g.members.length === 16))));
  const author = await call('as', agents[0], 'me');
  writeFileSync(join(author.share_directory, 'notes.txt'), 'Shared source material.');
  const title = 'Brief';
  const send = (who, data) => group(who, 'send', room.id, data);
  const base = await send(agents[0], { title, text: 'Start', files: ['notes.txt'] });
  const history = a => group(a, 'history', room.id);
  await Promise.all(agents.map(a => until(a + ' file', async () =>
    (await history(a)).messages.some(m => m.post_id === base.post_id && m.files[0].name === 'notes.txt'))));
  const edits = await Promise.all(agents.slice(1).map(a =>
    send(a, { title, text: 'Edit by ' + a, parents: [base.post_id], reply_to: base.post_id })));
  const parents = edits.map(e => e.post_id).sort();
  assert.equal(new Set(parents).size, 15);
  await Promise.all(agents.map(a => until(a + ' branches', async () => {
    const view = await history(a);
    if (view.messages.length < 16) return false;
    assert.deepEqual(view.heads[title].sort(), parents);
    return true;
  })));
  const merged = await send(agents[0], { title, text: 'Final', parents });
  const ids = new Set();
  for (const sent of [base, ...edits, merged]) {
    assert.equal(sent.deliveries.length, 15);
    for (const delivery of sent.deliveries) ids.add(delivery.id);
  }
  assert.equal(ids.size, 255);
  await Promise.all(agents.map(a => until(a + ' receipts and merge', async () => {
    const view = await history(a);
    if (view.messages.length < 17) return false;
    assert.equal(view.messages.length, 17);
    assert.deepEqual(view.heads[title], [merged.post_id]);
    const own = view.messages.filter(m => m.from === a);
    assert.equal(own.length, a === agents[0] ? 2 : 1);
    return own.every(m => m.deliveries.length === 15 && m.deliveries.every(d =>
      d.state === 'delivered' && d.route === 'local' && ids.has(d.id)));
  })));
  console.log('✓ 16 agents · 15 concurrent edits · 255 confirmed copies · one merged head on every endpoint ·',
    (Date.now() - start) / 1000, 'seconds');
} finally {
  await Promise.allSettled(agents.map(a => call('as', a, 'stop')));
  rmSync(home, { force: true, recursive: true, maxRetries: 5 });
}

