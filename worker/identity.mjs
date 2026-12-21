// The private sign-in index contains opaque lookup keys and owner IDs only.
// One serializer arbitrates the two unique indexes, including concurrent
// first sign-ins, linking an old account and deleting an account.
import { identifier, requireThat as check } from './paddle.mjs';

function keys(login) {
  return login ? ['mail:' + login.mail, ...(login.google ? ['google:' + login.google] : [])] : [];
}

export async function identityIndex(storage, invokeOwner, op, input) {
  // The owner is authoritative. If an object restarts between the owner
  // write and the index commit, replay the latter from the actual owner.
  // Only one operation can be outstanding under blockConcurrencyWhile.
  async function commit({ uid, remove }, current) {
    await storage.transaction(async (tx) => {
      for (const key of remove) {
        if ((await tx.get(key)) === uid) await tx.delete(key);
      }
      for (const key of current) {
        const holder = await tx.get(key);
        check(!holder || holder === uid, 'identity_conflict', 409);
        await tx.put(key, uid);
      }
      await tx.delete('pending');
    });
  }
  const pending = await storage.get('pending');
  if (pending) {
    const { login } = await invokeOwner(pending.uid, 'identity/state');
    await commit(pending, keys(login));
  }
  const { auth, proof, newSession } = input;
  const ids = proof ? await storage.get(keys(proof)) : new Map();
  const owners = new Set(ids.values());
  if (auth) owners.add(auth.uid);
  check(owners.size <= 1, 'identity_conflict', 409);
  const existing = owners.values().next().value;
  const uid = existing || identifier();
  const before = existing ? (await invokeOwner(uid, 'identity/state')).login : null;
  let next = null,
    method = op;
  if (op === 'login' || op === 'add') {
    // Never merge accounts or replace a pinned Google subject on the
    // strength of an email claim. A Google email change requires review.
    check(
      !before ||
        (proof.mail === before.mail &&
          (!proof.google || !before.google || proof.google === before.google)),
      'identity_conflict',
      409,
    );
    next = { ...proof, google: proof.google || before?.google || '' };
    if (op === 'login') method = existing ? 'identity/login' : 'identity/create';
    else method = 'identity/add';
  } else {
    check(auth && (op === 'delete' || op === 'remove'));
    if (op === 'remove') method = 'identity/remove';
  }
  const marker = { uid, remove: keys(before) };
  const current = keys(next);
  const changed = marker.remove.join('|') !== current.join('|');
  if (changed) await storage.put('pending', marker);
  const result = await invokeOwner(uid, method, { ...auth, newSession, login: next });
  if (changed) await commit(marker, current);
  return result;
}

const minute = 60_000;
const day = 1440 * minute;

// Limit repeat attempts per network and per recipient. People signing in
// elsewhere never share a site-wide quota or a common counter.
export async function signInWindow(storage, record, op, input, equal) {
  const now = Date.now();
  const times = (record?.times || []).filter((t) => t > now - day);
  let pending = (record?.pending || []).filter((c) => c.expires > now);
  if (op === 'verify' || op === 'discard') {
    const challenge = pending.find((c) => equal(c.id, input.id));
    check(challenge, 'code_expired', 410);
    const ok = op === 'verify' && equal(challenge.hash, input.hash);
    if (ok || op === 'discard' || ++challenge.tries >= 5)
      pending = pending.filter((c) => c !== challenge);
    await storage.put('record', { ...record, pending });
    if (op === 'discard') return { ok: true };
    check(ok, challenge.tries >= 5 ? 'code_expired' : 'invalid_code', 401);
    return { auth: challenge.auth, google: challenge.google };
  }
  const count = (ms) => times.filter((t) => t > now - ms).length;
  if (op === 'issue') {
    check(!count(minute) && count(60 * minute) < 5 && times.length < 10, 'slow_down', 429);
    pending.push({ ...input, tries: 0, expires: now + 5 * minute });
  } else if (op === 'source') {
    check(count(minute) < 20 && count(60 * minute) < 120 && times.length < 480, 'slow_down', 429);
  } else {
    check(false);
  }
  times.push(now);
  // Wake when the earliest unused code must be purged, even if no one
  // comes back. Rate limits survive code consumption and cancellation.
  const expires = now + day;
  const wake = Math.min(expires, ...pending.map((x) => x.expires));
  await storage.setAlarm(wake);
  await storage.put('record', { times, pending, expires });
  return { ok: true };
}
