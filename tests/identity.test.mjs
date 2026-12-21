import test from 'node:test';
import assert from 'node:assert/strict';
import { identityIndex, signInWindow } from '../worker/identity.mjs';

function memory() {
  const values = new Map();
  return {
    get: (key) =>
      Array.isArray(key)
        ? new Map(key.filter((k) => values.has(k)).map((k) => [k, values.get(k)]))
        : structuredClone(values.get(key)),
    async put(key, value) {
      values.set(key, structuredClone(value));
    },
    async delete(key) {
      values.delete(key);
    },
    async setAlarm(time) {
      this.alarm = time;
    },
    async transaction(run) {
      return run(this);
    },
  };
}

test('The code expires after five minutes, cannot be replayed and stays bound to its request', async (t) => {
  const db = memory();
  const op = (kind, args) => signInWindow(db, db.get('record'), kind, args, (a, b) => a === b);
  const one = { id: 'browser-one', hash: 'digest-one', google: 'pinned' };
  const two = { id: 'browser-two', hash: 'digest-two' };
  const start = Date.UTC(2026, 10, 1);
  t.mock.timers.enable({ apis: ['Date'], now: start });
  await op('issue', one);
  assert.equal(db.alarm, start + 300000);
  await assert.rejects(op('issue', two), { code: 'slow_down' });
  t.mock.timers.tick(60001);
  await op('issue', two);
  assert.equal(db.alarm, start + 300000);
  await assert.rejects(op('verify', { id: two.id, hash: one.hash }), { code: 'invalid_code' });
  t.mock.timers.tick(239999);
  await assert.rejects(op('verify', one), { code: 'code_expired' });
  assert.deepEqual(await op('verify', two), { auth: undefined, google: undefined });
  await assert.rejects(op('verify', two), { code: 'code_expired' });
  await op('issue', one);
  await op('discard', { id: one.id });
  await assert.rejects(op('verify', one), { code: 'code_expired' });
  await assert.rejects(op('issue', one), { code: 'slow_down' });
});

test('A busy network is throttled without using a site-wide budget', async () => {
  async function source(store) {
    return signInWindow(store, store.get('record'), 'source', {});
  }
  const first = memory();
  for (let i = 0; i < 20; i++) await source(first);
  await assert.rejects(source(first), { status: 429 });
  // 100 other networks remain independent even when one source is limited.
  for (let i = 0; i < 100; i++) assert((await source(memory())).ok);
});

test('The sign-in index recovers an owner commit even after an interrupted response', async () => {
  const db = memory();
  const proof = {
    mail: 'hashed-mail',
    google: 'pinned-subject',
    email: 'synthetic@example.com',
  };
  let saved,
    creations = 0;
  const invoke = async (uid, op, input) => {
    if (op === 'identity/create') {
      creations++;
      saved = { uid, login: input.login };
      throw new Error('response interrupted');
    }
    assert.equal(uid, saved.uid);
    if (op === 'identity/state') return { login: saved.login };
    assert.equal(op, 'identity/login');
    return { uid };
  };
  await assert.rejects(identityIndex(db, invoke, 'login', { proof }), /interrupted/);
  const resumed = await identityIndex(db, invoke, 'login', { proof });
  assert.equal(resumed.uid, saved.uid);
  assert.equal(creations, 1);
  assert.equal(db.get('mail:' + proof.mail), saved.uid);
  assert.equal(db.get('google:' + proof.google), saved.uid);
  assert.equal(db.get('pending'), undefined);
  await assert.rejects(
    identityIndex(db, invoke, 'login', { proof: { ...proof, mail: 'different' } }),
    { code: 'identity_conflict' },
  );
  await assert.rejects(
    identityIndex(db, invoke, 'login', { proof: { ...proof, google: 'different' } }),
    { code: 'identity_conflict' },
  );
  assert.equal(db.get('mail:different'), undefined);
});
