// One balance per account, paid in decimal bytes. Purchases are separate lots.
// A chargeback cannot consume any other lot, even after a new purchase.
import {validBytes,retainedBytes} from './pricing.mjs';
import {requireThat as check, identifier, token, digest, opaque, invoiceRef, allowedKeys as keys} from './paddle.mjs';
const day=86400000;
export const holdLife=48*3600000;
const joinLife=90_000;

export function capacitySchema(db) {
  db.run(`CREATE TABLE IF NOT EXISTS relay_hold(
    id TEXT PRIMARY KEY, account TEXT NOT NULL, permit TEXT NOT NULL, ref TEXT NOT NULL,
    recipient TEXT NOT NULL, bytes INTEGER NOT NULL, state TEXT NOT NULL, created INTEGER NOT NULL,
    expires INTEGER NOT NULL, updated INTEGER NOT NULL, sender_token TEXT, receiver_token TEXT,
    UNIQUE(account,ref));
    CREATE INDEX IF NOT EXISTS relay_by_owner ON relay_hold(account,state,updated);
    CREATE INDEX IF NOT EXISTS relay_by_permit ON relay_hold(permit,state);
    CREATE INDEX IF NOT EXISTS relay_by_time ON relay_hold(created);
    CREATE TABLE IF NOT EXISTS allocation(
      hold TEXT NOT NULL, purchase TEXT NOT NULL, bytes INTEGER NOT NULL, PRIMARY KEY(hold,purchase));
    CREATE INDEX IF NOT EXISTS alloc_by_pack ON allocation(purchase);
    CREATE TABLE IF NOT EXISTS used_reference(
      account TEXT NOT NULL, ref TEXT NOT NULL, PRIMARY KEY(account,ref));
    CREATE TABLE IF NOT EXISTS attempts(
      account TEXT NOT NULL, stamp INTEGER NOT NULL, bytes INTEGER NOT NULL);
    CREATE INDEX IF NOT EXISTS attempts_time ON attempts(stamp);
    CREATE INDEX IF NOT EXISTS attempts_by_account ON attempts(account,stamp);
    CREATE INDEX IF NOT EXISTS hold_state ON relay_hold(state,updated);
  `);
}

// Called before each operation. Expiry never needs a cron job or a browser.
export function expire(db,now) {
  db.run(`UPDATE relay_hold SET state='expired',sender_token=NULL,receiver_token=NULL,updated=?
     WHERE state='held' AND (expires<=? OR (created<=? AND (sender_token IS NOT NULL OR receiver_token IS NOT NULL)))`,now,now,now-joinLife);
  db.run("DELETE FROM attempts WHERE stamp<?",now-day);
  db.run("DELETE FROM allocation WHERE hold IN (SELECT id FROM relay_hold WHERE state IN ('expired','released'))");
  db.run("DELETE FROM relay_hold WHERE state IN ('expired','released') AND updated<?",now-60*day);
  // Retain only a duplicate guard and per-lot totals after the activity window.
  const old=db.all("SELECT id,account,ref FROM relay_hold WHERE state='used' AND updated<? LIMIT 64",now-120*day);
  for(const h of old){
    db.run("INSERT OR IGNORE INTO used_reference VALUES(?,?)",h.account,h.ref);
    for(const r of db.all('SELECT purchase,bytes FROM allocation WHERE hold=?',h.id)){
      db.run('UPDATE purchase SET archived=archived+? WHERE id=?',r.bytes,r.purchase);
    }
    db.run('DELETE FROM allocation WHERE hold=?',h.id);
    db.run('DELETE FROM relay_hold WHERE id=?',h.id);
  }
  db.run('DELETE FROM provider_event WHERE received<?',now-45*day);
}

export function lots(db,uid){
  return db.all(`SELECT p.id,p.bytes,p.amount,p.state,p.refunded,p.archived,
    COALESCE(SUM(CASE WHEN h.state='held' THEN a.bytes ELSE 0 END),0) AS held,
    COALESCE(SUM(CASE WHEN h.state='used' THEN a.bytes ELSE 0 END),0) AS spent
    FROM purchase p LEFT JOIN allocation a ON p.id=a.purchase LEFT JOIN relay_hold h ON a.hold=h.id
    WHERE p.account=? AND (p.paid IS NOT NULL OR p.state='included') GROUP BY p.id ORDER BY COALESCE(p.paid,p.created),p.id`,uid)
    .map(p=>{
      const issued=p.state==='paid'?retainedBytes(p.bytes,p.amount,p.refunded):p.state==='included'?p.bytes:0;
      const spent=p.spent+p.archived;
      return {id:p.id,issued,spent,held:p.held,available:Math.max(0,issued-spent-p.held)};
    });
}

export function totals(db,uid) {
  const out={issued:0,spent:0,held:0,available:0};
  for(const p of lots(db,uid))for(const k of Object.keys(out)){
    out[k]+=p[k];check(Number.isSafeInteger(out[k]) && out[k]>=0,'ledger_range',409);
  }
  return out;
}
export function usage(db,uid,permit){
  return db.one("SELECT COALESCE(SUM(bytes),0) AS amount FROM relay_hold WHERE account=? AND permit=? AND state='held'",uid,permit).amount+
    (db.one('SELECT spent FROM permit_usage WHERE id=? AND account=?',permit,uid)?.spent||0);
}

// Validate the account/device grant BEFORE entering this function. Reserve the whole
// attachment size and split it across the oldest eligible packs atomically.
export async function reserve(db,uid,body,now){
  const {permit,limit,once,recipient,ref,bytes}=body;
  check(keys(body,['permit','limit','once','recipient','ref','bytes']) && typeof once==='boolean' && invoiceRef(permit) &&
    opaque(ref) && validBytes(bytes) && validBytes(limit) && typeof recipient==='string' &&
    /^[a-zA-Z0-9+/]{43}=$/.test(recipient),'invalid_reservation');
  const send=token(),receive=token();
  const [sh,rh]=await Promise.all([digest(send),digest(receive)]);
  return db.tx(()=>{
    const time=Math.max(now,Date.now());
    expire(db,time);
    const prev=db.one('SELECT * FROM relay_hold WHERE account=? AND ref=?',uid,ref);
    check(!prev || prev.bytes===bytes && prev.recipient===recipient,'delivery_mismatch',409);
    check(prev?.state!=='used' && !db.one('SELECT 1 FROM used_reference WHERE account=? AND ref=?',uid,ref),'already_delivered',409);
    check(prev?.state!=='held','already_reserved',409);
    const used=usage(db,uid,permit);
    if(once && used){
      check(!db.one('SELECT 1 FROM permit_usage WHERE id=? AND account=?',permit,uid),'one_shot_used',409);
      check(false,'already_reserved',409);
    }
    check(used+bytes<=limit,'permission_limit',403);
    const list=lots(db,uid);
    check(list.reduce((n,p)=>n+p.available,0)>=bytes,'insufficient_data',409);
    let remaining=bytes;
    const id=identifier(), expires=time+holdLife;
    check(db.one('SELECT COUNT(*) AS n FROM attempts WHERE account=? AND stamp>?',uid,time-3600000).n<120 &&
      db.one('SELECT COUNT(*) AS n FROM attempts WHERE account=?',uid).n<1200,'slow_down',429);
    // Do not turn one reusable reservation into an unlimited transport.
    // A failed attempt costs no balance, but counts against the rolling safety cap.
    const attempted=db.one('SELECT COALESCE(SUM(bytes),0) AS n FROM attempts WHERE account=?',uid).n;
    const issued=list.reduce((n,p)=>n+p.issued,0);
    check(attempted+bytes<=3*issued,'relay_retry_limit',429);
    db.run('INSERT INTO attempts VALUES(?,?,?)',uid,time,bytes);
    if(prev)db.run('DELETE FROM relay_hold WHERE id=?',prev.id);
    db.run("INSERT INTO relay_hold VALUES(?,?,?,?,?,?,'held',?,?,?,?,?)",
      id,uid,permit,ref,recipient,bytes,time,expires,time,sh,rh);
    for(const lot of list){
      const n=Math.min(remaining,lot.available);
      if(n){db.run('INSERT INTO allocation VALUES(?,?,?)',id,lot.id,n);remaining-=n;}
      if(!remaining)break;
    }
    check(remaining===0,'insufficient_data',409);
    return {id,send,receive,expires};
  });
}

export function openSide(db,{id,role,hash},now){
  check(invoiceRef(id) && ['send','receive'].includes(role) && opaque(hash));
  const h=db.one("SELECT * FROM relay_hold WHERE id=? AND state='held'",id);
  const column=role==='send'?'sender_token':'receiver_token';
  check(h && h.created+joinLife>now && h.expires>now && h[column]===hash,'relay_denied',403);
  db.run('UPDATE relay_hold SET '+column+'=NULL WHERE id=?',id);
  return {bytes:h.bytes,expires:h.expires};
}

export function release(db,uid,{id,ref},now){
  check(invoiceRef(id)&&opaque(ref));
  const h=db.one("SELECT state FROM relay_hold WHERE account=? AND id=? AND ref=?",uid,id,ref);
  if(h?.state==='held'){
    db.run("UPDATE relay_hold SET state='released',sender_token=NULL,receiver_token=NULL,updated=? WHERE id=?",now,id);
    db.run("DELETE FROM allocation WHERE hold=?",id);
  }
  return {state:h?.state==='used'?'used':'released'};
}

// Only the actual recipient can attest to saving a file. The signed text contains
// no filenames or content and is domain-separated from identity and message proofs.
export async function saved(db,body){
  const {id,ref,bytes,signature}=body;
  check(keys(body,['id','ref','bytes','signature']) && invoiceRef(id) && opaque(ref) &&
    validBytes(bytes) && typeof signature==='string' && /^[a-zA-Z0-9+/]{86}==$/.test(signature));
  const row=db.one('SELECT recipient,bytes,ref FROM relay_hold WHERE id=?',id);
  check(row && row.recipient && row.ref===ref && row.bytes===bytes,'unknown_delivery',404);
  const decode=s=>Uint8Array.from(atob(s),c=>c.charCodeAt(0));
  const key=await crypto.subtle.importKey('raw',decode(row.recipient),'Ed25519',false,['verify']);
  const statement=['PeerFinch prepaid receipt v1',id,ref,String(bytes)].join('\n');
  check(await crypto.subtle.verify('Ed25519',key,decode(signature),new TextEncoder().encode(statement)),'invalid_receipt',403);
  return db.tx(()=>{
    const now=Date.now();
    expire(db,now);
    const h=db.one('SELECT * FROM relay_hold WHERE id=?',id);
    check(h,'unknown_delivery',404);
    if(h.state!=='held')return {state:h.state};
    check(h.sender_token===null && h.receiver_token===null,'relay_not_open',409);
    db.run("UPDATE relay_hold SET state='used',updated=? WHERE id=?",now,id);
    db.run(`INSERT INTO permit_usage(id,account,spent) VALUES(?,?,?)
      ON CONFLICT(id) DO UPDATE SET spent=spent+excluded.spent`,h.permit,h.account,h.bytes);
    return {state:'used'};
  });
}
