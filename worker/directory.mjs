import {identityIndex,signInWindow} from './identity.mjs';
import {ledger,relayOn} from './ledger.mjs';
import {validBytes} from './pricing.mjs';
import {allowedKeys} from './paddle.mjs';
import {invalidateCards, ownerMail, reconcile, newRelationships, staleRelationships} from './mailbox.mjs';
import {mailThread} from './mail-thread.mjs';
// One serializable object per account. Separate, expiring objects hold WebAuthn
// challenges and device approvals. Pair objects store requests and cards.
import { verifyAuthenticationResponse, verifyRegistrationResponse } from '@simplewebauthn/server';
import { identifier, requireThat as check, problem } from './paddle.mjs';

export const SESSION_MS = 30 * 60_000;
const utf8 = new TextEncoder();
export const uidOK = x => typeof x === 'string' && /^[0-9a-f]{32}$/.test(x);
export const nameOK = x => typeof x === 'string' && x !== 'me' && /^[a-z][a-z0-9_-]{0,30}$/.test(x);
// Match the client's cleanAlias. The empty string is a signed removal.
export function aliasOK(s,revision) {
  return typeof s==='string' && Number.isSafeInteger(revision) && revision>0 &&
    (s==='' || ([...s].length<=32 && s.normalize('NFC')===s &&
      !/[\u034f\u115f\u1160\u3164\uffa0\p{Variation_Selector}]/u.test(s) &&
      /^[\p{L}\p{Nd}][\p{L}\p{Nd}\p{Mn}\p{Mc}]*(?:[ _·-][\p{L}\p{Nd}][\p{L}\p{Nd}\p{Mn}\p{Mc}]*)*$/u.test(s)));
}
export const equalDigest = (a,b) => typeof a === 'string' && typeof b === 'string' &&
  a.length === 64 && b.length === 64 && crypto.subtle.timingSafeEqual(utf8.encode(a),utf8.encode(b));
const card = ({name,key}) => ({name,key});
function decode(value,size) {
  try {
    const bytes = Uint8Array.from(atob(value),c=>c.charCodeAt(0));
    if (bytes.length === size && btoa(String.fromCharCode(...bytes)) === value) return bytes;
  } catch {}
  throw problem(400,'bad_card');
}
function validateCard({name,key}) {
  check(nameOK(name) && typeof key === 'string' && key.length === 44,'bad_card');
  const bytes = decode(key,32);
  check(bytes.some(x=>x!==0),'bad_card');
  return bytes;
}

export async function invoke(env,kind,id,op,input) {
  const stub = env.ACCOUNTS.get(env.ACCOUNTS.idFromName(kind+':'+id));
  const res = await stub.fetch('https://accounts.internal/'+kind+'/'+op,{method:'POST',body:JSON.stringify(input)});
  const data = await res.json();
  if (!res.ok) throw problem(res.status,data.error);
  // Never mark a response from a V1 owner or pair as card-only during an
  // upgrade. In particular an old claim or thread can contain account mail.
  if (kind==='thread' || kind==='owner' && op.startsWith('mail/') && op!=='mail/clear') {
    check(data?.contacts_v2===true,'sync_required',409);
  }
  if (kind==='owner' && data._mail) {
    // The owner's gate is released before a pair contacts either directory.
    const {peers,token}=data._mail;
    await reconcile(env,id,peers);
    await invoke(env,'owner',id,'mail/clear',{token});
    // Re-read the directory after the one-time rebuild. No old notification
    // bit or withdrawn grant can escape through a first sync after upgrade.
    if (op==='device/sync' && data._mail.resync) {
      const {uid,device,proof,roster}=input;
      return invoke(env,kind,id,'device/roster',{uid,device,proof,roster,conflicts:data.value.conflicts});
    }
    return data.value;
  }
  return data;
}

async function checkPasskey(record,op,input,origin) {
  const response = input.response;
  const opts = {response,expectedOrigin:origin,expectedRPID:new URL(origin).hostname,
    expectedChallenge:input.challenge,requireUserVerification:true};
  try {
    if (op === 'passkey/login') {
      const entry = record.credentials.find(x=>x.credential.id === response.id);
      if (!entry) throw Error();
      const result = await verifyAuthenticationResponse({...opts,credential:entry.credential});
      if (!result.verified) throw Error();
      entry.credential.counter = result.authenticationInfo.newCounter;
    } else {
      const result = await verifyRegistrationResponse({...opts,requireUserPresence:true,supportedAlgorithmIDs:[-7,-257]});
      const cred = result.registrationInfo?.credential;
      if (!result.verified || cred?.id !== response.id || cred.publicKey.length > 2048 ||
          record.credentials.some(x=>x.credential.id === cred.id)) throw Error();
      // Persist only the verified credential, never the original client data.
      record.credentials.push({id:identifier(),created:Date.now(),
        credential:{id:cred.id,publicKey:cred.publicKey,counter:cred.counter}});
    }
  } catch { throw problem(401,'passkey_failed'); }
  check(record.credentials.length <= 8,'limit',409);
}

// Public cards and links stay unchanged. A chosen name is a separate,
// account-scoped display field, never an authorization or a routing key.
const displayCard=({revision,...rest})=>rest;
function dashboard(a,uid) {
  return {uid,created:a.created,hasKey:!!a.keyHash,
    ...(a.login?{email:a.login.email,google:!!a.login.google}:{}),passkeys:a.credentials.map(({id,created})=>({id,created})),
    devices:a.devices.map(({id,label,created})=>({id,label,created})),
    agents:a.agents.map(displayCard),friends:a.friends.map(displayCard),grants:a.grants};
}
function validPair(a,agent,key) {
  const from=a.agents.find(item=>item.enabled && item.key===agent);
  if(!from||agent===key)return false;
  if(a.agents.some(item=>item.enabled && item.key===key && item.device!==from.device))return true;
  return a.friends.some(f=>f.key===key) && a.grants.some(g=>g.agent===agent && g.key===key);
}
function cleanPermits(a) {
  if(a.permits)a.permits=a.permits.filter(p=>validPair(a,p.agent,p.key));
}
function removeDevice(a,device) {
  a.devices = a.devices.filter(x=>x.id !== device);
  a.agents = a.agents.filter(x=>x.device !== device);
  a.grants = a.grants.filter(g=>a.agents.some(x=>x.key === g.agent));
}
function adjust(a,op,data) {
  const lookup = (list,field,value) => {
    const entry = list.find(x=>x[field] === value);
    check(entry,'not_found',404);
    return entry;
  };
  switch (op) {
    case 'device/name': lookup(a.devices,'id',data.id).label = data.label; break;
    case 'device/remove':
      lookup(a.devices,'id',data.id);
      removeDevice(a,data.id);
      break;
    case 'agent/set': {
      const m = lookup(a.agents,'key',data.key);
      m.enabled = data.enabled;
      if (!m.enabled) a.grants = a.grants.filter(g=>g.agent !== m.key);
      break;
    }
    case 'friend/save': {
      validateCard(data);
      const same = a.friends.find(f=>f.name === data.name && f.key === data.key);
      if (same) break;
      check(![...a.friends,...a.agents].some(x=>x.name === data.name || x.key === data.key),'conflict',409);
      check(a.friends.length < 512,'limit',409);
      a.friends.push(card(data));
      break;
    }
    case 'friend/remove':
      lookup(a.friends,'key',data.key);
      a.friends = a.friends.filter(x=>x.key !== data.key);
      a.grants = a.grants.filter(x=>x.key !== data.key);
      break;
    case 'friend/grant': {
      const {key,agent,policy} = data;
      lookup(a.friends,'key',key);
      check(lookup(a.agents,'key',agent).enabled,'disabled',409);
      a.grants = a.grants.filter(g=>g.agent !== agent || g.key !== key);
      if (policy !== 'off') a.grants.push({key,agent,policy});
      check(a.grants.length <= 1024,'limit',409);
      break;
    }
    case 'passkey/remove':
      lookup(a.credentials,'id',data.id);
      check(a.keyHash || a.login || a.credentials.length > 1,'last_key',409);
      a.credentials = a.credentials.filter(x=>x.id !== data.id);
      break;
    default: throw problem(404,'not_found');
  }
}

async function signed(raw,signature,fields) {
  try {
    const key=await crypto.subtle.importKey('raw',raw,'Ed25519',false,['verify']);
    return await crypto.subtle.verify('Ed25519',key,decode(signature,64),utf8.encode(fields.join('\n')));
  } catch {return false}
}

// A saved friend can introduce its name to an authorized agent during
// their encrypted connection. Accept only a statement signed by that friend
// for this particular recipient. A stale grant never blocks device sync.
async function collectNames(a,device,profiles) {
  for (const p of profiles) {
    const to=a.agents.find(x=>x.device===device && x.enabled && x.key===p.agent);
    const from=a.friends.find(x=>x.key===p.key);
    if(!to || !from || (from.revision||0)>=p.revision ||
       !a.grants.some(g=>g.agent===to.key && g.key===from.key)) continue;
    if(!await signed(validateCard(from),p.signature,
      ['PeerFinch contact name v1',from.name,from.key,to.name,to.key,p.revision,p.alias])) continue;
    from.alias=p.alias;
    from.revision=p.revision;
  }
}

// Verify possession before giving a card same-owner privileges. Signatures
// are scoped to the account AND approved device and are never stored.
async function enroll(a,auth) {
  const {uid,device,agents} = auth;
  const names = new Set(), keys = new Set(), conflicts = [];
  for (const c of agents) {
    const raw = validateCard(c);
    check(!names.has(c.name) && !keys.has(c.key),'duplicate');
    names.add(c.name);
    keys.add(c.key);
    const current=a.agents.find(x=>x.key===c.key && x.name===c.name && x.device===device);
    // v1 clients never modify names, including on a mixed-version device.
    const named=Object.hasOwn(c,'alias');
    if(current && (!named || (current.revision||0)>=c.revision)) continue;
    if (!current && [...a.agents,...a.friends].some(x=>x.name === c.name || x.key === c.key)) {
      conflicts.push(c.name);
      continue;
    }
    const statement=named?['PeerFinch enrollment v2',uid,device,c.name,c.key,c.revision,c.alias]:
      ['PeerFinch enrollment v1',uid,device,c.name,c.key];
    check(await signed(raw,c.signature,statement),'bad_proof',403);
    const member=current||{...card(c),device,enabled:true};
    if(named){member.alias=c.alias;member.revision=c.revision}
    if(!current)a.agents.push(member);
  }
  // Only an authenticated device can withdraw its own agents. Keep owner
  // suspensions even if that device stops advertising a suspended identity.
  a.agents = a.agents.filter(x=>x.device !== device || !x.enabled || keys.has(x.key));
  a.grants = a.grants.filter(g=>a.agents.some(x=>x.key === g.agent));
  check(a.agents.length <= 128,'limit',409);
  await collectNames(a,device,auth.profiles||[]);
  return rosterSnapshot(a,auth,conflicts);
}

function rosterSnapshot(a,auth,conflicts) {
  const {uid,device}=auth;
  const mine = new Set(a.agents.filter(x=>x.device === device && x.enabled).map(x=>x.key));
  const enabled=a.agents.filter(x=>x.enabled);
  const aliases=[...a.agents,...a.friends].filter(x=>x.revision)
    .map(({key,alias,revision})=>({key,alias,revision}));
  cleanPermits(a);
  const permits=(a.permits||[]).filter(p=>mine.has(p.agent)).map(({agent,key,id,once})=>({agent,key,id,once:!!once}));
  return {uid,device,conflicts,...(permits.length?{permits}:{}),
    agents:enabled.map(({name,key,device,enabled})=>({name,key,device,enabled})),friends:a.friends.map(card),
    // The read-only roster also includes paused identities. Legacy clients
    // receive only enabled agents on the original authorization path.
    ...(auth.roster && mine.size && a.mail?.peers.some(p=>p.available)?{mailbox:true}:{}),
    ...(auth.roster?{roster:{devices:a.devices.map(({id,label})=>({id,label})),
      paused:a.agents.filter(x=>!x.enabled).map(({name,key,device})=>({name,key,device})),aliases}}:{}),
    grants:a.grants.filter(g=>mine.has(g.agent))};
}

export class CloudAccount {
  constructor(ctx,env) {
    this.ctx = ctx;
    this.storage = ctx.storage;
    this.env = env;
  }
  async fetch(req) {
    const [,kind,...rest] = new URL(req.url).pathname.split('/');
    const op = rest.join('/');
    const watch = kind==='owner' && op==='device/watch';
    const data = watch ? null : await req.json();
    return this.ctx.blockConcurrencyWhile(async()=>{
      try {
        if (kind==='thread') {
          const result=await mailThread(this.storage,this.env,op,data);
          return Response.json({...result,contacts_v2:true});
        }
        if (kind==='signins') {
          const owner=(uid,method,value={})=>invoke(this.env,'owner',uid,method,{...value,uid});
          return Response.json(await identityIndex(this.storage,owner,op,data));
        }
        const record = await this.storage.get('record');
        if (kind==='mailbox'||kind==='mailrate') {
          return Response.json(await signInWindow(this.storage,record,op,data,equalDigest));
        }
        if (watch) {
          const id=req.headers.get('X-Device');
          const d=record?.devices.find(x=>x.id===id);
          check(d && equalDigest(d.proof,req.headers.get('X-Proof')),'device_revoked',401);
          for (const old of this.ctx.getWebSockets(id)) {try{old.close(1000,'replaced')}catch{}}
          const [client,socket]=Object.values(new WebSocketPair());
          this.ctx.acceptWebSocket(socket,[id]);
          return new Response(null,{status:101,webSocket:client});
        }
        const result = kind === 'owner' ? await this.account(record,op,data) :
          await this.temporary(record,kind,op,data);
        return Response.json(result);
      } catch (e) {
        const known = Number.isInteger(e.status) && e.status >= 400 && e.status <= 599 && /^[a-z_]{1,32}$/.test(e.code);
        return Response.json({error:known?e.code:'unavailable'},{status:known?e.status:503});
      }
    });
  }
  // One hibernating invalidation channel per device. No user data, directory
  // updates or commands are sent on it. Fetch fresh data with normal auth.
  webSocketMessage(socket) {try{socket.close(1008,'receive_only')}catch{}}
  webSocketClose(socket) {try{socket.close(1000)}catch{}}
  webSocketError(socket) {try{socket.close(1011)}catch{}}
  notify(record,except) {
    for (const socket of this.ctx.getWebSockets()) {
      try {
        const [id]=this.ctx.getTags(socket);
        if (!record?.devices.some(x=>x.id===id)) socket.close(4003,'revoked');
        else if (except!==id) socket.send('refresh');
      } catch {}
    }
  }
  async alarm() {
    const item = await this.storage.get('record');
    if (item?.kind==='thread' || await this.storage.get('repair') || !item && await this.storage.get('legacyDue')) {
      return this.ctx.blockConcurrencyWhile(()=>mailThread(this.storage,this.env,'refresh',{}));
    }
    const cleanup=await this.storage.get('mailCleanup');
    if (cleanup) {
      await this.storage.setAlarm(Date.now()+60000);
      await reconcile(this.env,cleanup.uid,cleanup.peers);
      await this.clearMail(cleanup.token);
      return;
    }
    if (!item?.expires) return;
    if (item.expires <= Date.now()) await this.storage.deleteAll();
    else if(item.pending) {
      item.pending=item.pending.filter(c=>c.expires>Date.now());
      await this.storage.put('record',item);
      await this.storage.setAlarm(Math.min(item.expires,...item.pending.map(c=>c.expires)));
    } else await this.storage.setAlarm(item.expires);
  }
  async cleanupMail(uid,peers,value,next) {
    const previous=await this.storage.get('mailCleanup');
    const work={uid,peers:[...new Set([...(previous?.peers||[]),...peers])],token:identifier()};
    await this.storage.transaction(async tx=>{
      if (work.peers.length) {
        await tx.setAlarm(Date.now()+30000);
        await tx.put('mailCleanup',work);
      }
      if (next) await tx.put('record',next);
      else await tx.delete('record');
    });
    return work.peers.length?{_mail:work,value}:value;
  }
  async clearMail(token) {
    await this.storage.transaction(async tx=>{
      const row=await tx.get('mailCleanup');
      if (row?.token===token) {
        await tx.delete('mailCleanup');
        await tx.deleteAlarm();
      }
    });
  }
  async temporary(r,kind,op,input) {
    const now = Date.now();
    if ((kind === 'pair' && op === 'start') || (kind === 'challenge' && op === 'issue')) {
      check(!r,'conflict',409);
      const expires = now + (kind === 'pair' || input.oauth ? 600_000 : 150_000);
      await this.storage.setAlarm(expires);
      await this.storage.put('record',{...input,expires});
      return {expires};
    }
    check(r && r.expires > now,'expired',410);
    if (kind === 'challenge' && op === 'consume') {
      await this.storage.deleteAll();
      return r;
    }
    check(kind === 'pair');
    if (op === 'device/poll' || op === 'device/cancel') {
      check(equalDigest(r.proof,input.proof),'expired',410);
      if (op === 'device/cancel') {
        if (r.uid) await invoke(this.env,'owner',r.uid,'device/logout',{device:r.device,proof:r.proof,uid:r.uid})
          .catch(e=>{if(e.status !== 401) throw e});
        await this.storage.deleteAll();
        return {ok:true};
      }
      return r.uid ? {uid:r.uid,device:r.device} : {pending:true,expires:r.expires};
    }
    check(!r.uid,'claimed',409);
    if (op === 'pair/view') return {label:r.label,expires:r.expires};
    check(op === 'pair/approve');
    await invoke(this.env,'owner',input.uid,'attach',{...input,data:{id:r.device,label:r.label,proof:r.proof}});
    await this.storage.put('record',{...r,uid:input.uid});
    return {ok:true};
  }
  async account(a,op,input) {
    const {uid,session,newSession,data} = input;
    const now = Date.now();
    if(op==='identity/state') {
      // Private recovery path for the index. It cannot return an address.
      return {login:a?.login?{mail:a.login.mail,google:a.login.google}:null};
    }
    let changed = true, result, notifyMail=false;
    const oldMail=a?.mail;
    if (op==='mail/clear') {
      await this.clearMail(input.token);
      return {ok:true};
    }
    if (op.startsWith('mail/')) {
      const mail=ownerMail(a,op,input);
      result={...mail.result,contacts_v2:true};
      changed=!!mail.changed;
      notifyMail=mail.notify;
    } else if (newSession) {
      const create = op === 'passkey/create' || op === 'key/create' || op === 'identity/create';
      if (create) {
        check(!a,'conflict',409);
        a = {created:now,mail:newRelationships(),sessions:[],devices:[],credentials:[],agents:[],friends:[],grants:[]};
      }
      if (op==='identity/login'||op==='identity/create') {
        check(create || (a?.login && a.login.mail===input.login.mail &&
          (!a.login.google||a.login.google===input.login.google)),'identity_conflict',409);
        a.login=input.login;
      } else if (op === 'key/create') a.keyHash = input.keyHash;
      else if (op === 'key/login') check(equalDigest(a?.keyHash,input.keyHash),'invalid_key',401);
      else {
        check(a,'passkey_failed',401);
        await checkPasskey(a,op,input,this.env.ACCOUNT_ORIGIN);
      }
      a.sessions = [...a.sessions.filter(x=>x.expires>now).slice(-7),{id:newSession,expires:now+SESSION_MS}];
    } else if (['device/sync','device/roster','device/logout','device/reserve','device/release'].includes(op)) {
      const d = a?.devices.find(x=>x.id === input.device);
      check(d && equalDigest(d.proof,input.proof),'device_revoked',401);
      if (op==='device/roster') {
        // Another tab may have enrolled an agent while reconciliation ran.
        // Re-authorize and read current grants without replaying enrollment.
        check(!staleRelationships(a.mail).length,'sync_required',409);
        return rosterSnapshot(a,input,input.conflicts);
      }
      if(op==='device/reserve'){
        check(allowedKeys(data,['agent','key','permit','ref','bytes']) && validBytes(data.bytes));
        const p=a.permits?.find(x=>x.agent===data.agent && x.key===data.key && x.id===data.permit);
        check(p && validPair(a,p.agent,p.key) && a.agents.some(x=>x.key===p.agent&&x.device===d.id),'not_permitted',403);
        return ledger(this.env,'reserve',uid,{permit:p.id,limit:p.limit,once:!!p.once,recipient:p.key,ref:data.ref,bytes:data.bytes});
      }
      if(op==='device/release'){
        check(allowedKeys(data,['id','ref']));
        return ledger(this.env,'release',uid,data);
      }
      if (op === 'device/logout') {
        removeDevice(a,d.id);
        result = {ok:true};
      } else {
        const before = JSON.stringify([a.agents,a.friends]);
        result = await enroll(a,input);
        changed = before !== JSON.stringify([a.agents,a.friends]);
      }
    } else {
      const active = a?.sessions.find(x=>x.expires > now && equalDigest(x.id,session));
      check(active,'sign_in',401);
      switch (op) {
        case 'authorize': return {ok:true};
        case 'identity/check':
        case 'identity/add':
        case 'identity/remove': {
          check(active.expires-now>=SESSION_MS-10*60_000,'reauthenticate',401);
          if(op==='identity/check')return {ok:true};
          if(op==='identity/remove') {
            check(a.keyHash||a.credentials.length,'last_key',409);
            delete a.login;
          } else {
            check(!a.login||(a.login.mail===input.login.mail &&
              (!a.login.google||a.login.google===input.login.google)),'identity_conflict',409);
            a.login=input.login;
          }
          a.sessions=[active];
          break;
        }
        case 'packs/view':
          check(allowedKeys(data,[]));
          return ledger(this.env,'view',uid,{permits:a.permits||[]});
        case 'packs/include':
        case 'packs/buy':
        case 'packs/cancel':
        case 'packs/checkout':
        case 'packs/link':
        case 'packs/check':
          return ledger(this.env,op.slice(6),uid,data);
        case 'packs/allow': {
          check((allowedKeys(data,['agent','key','limit']) || (allowedKeys(data,['agent','key','limit','once']) && typeof data.once==='boolean')) && validBytes(data.limit));
          check(relayOn(this.env),'relay_unavailable',503);
          check(validPair(a,data.agent,data.key),'not_permitted',403);
          a.permits??=[];
          check(a.permits.length<128,'limit',409);
          check(!a.permits.some(p=>p.agent===data.agent && p.key===data.key),'conflict',409);
          const info=await ledger(this.env,'view',uid,{});
          check(info.available>=data.limit,'insufficient_data',409);
          a.permits.push({id:identifier(),agent:data.agent,key:data.key,limit:data.limit,once:!!data.once});
          result={ok:true};
          break;
        }
        case 'packs/revoke':
          check(allowedKeys(data,['id']) && uidOK(data.id));
          a.permits=(a.permits||[]).filter(x=>x.id!==data.id);
          result={ok:true};
          break;
        case 'exclude': return {credentials:a.credentials.map(x=>({id:x.credential.id}))};
        case 'view': return dashboard(a,uid);
        case 'logout':
          a.sessions = a.sessions.filter(x=>x !== active);
          result = {ok:true};
          break;
        case 'delete':
          if(this.env.LEDGER)await ledger(this.env,'delete',uid,{});
          result=await this.cleanupMail(uid,oldMail?.peers.map(p=>p.peer)||[],{ok:true});
          this.notify(null);
          return result;
        case 'attach':
          check(a.devices.length < 32,'limit',409);
          check(!a.devices.some(x=>x.id === data.id),'conflict',409);
          a.devices.push({...data,created:now});
          result = {ok:true};
          break;
        case 'key/rotate':
          a.keyHash = data.keyHash;
          a.sessions = [active];
          break;
        case 'passkey/add':
          await checkPasskey(a,op,input,this.env.ACCOUNT_ORIGIN);
          break;
        default:
          adjust(a,op,data);
          if (op === 'passkey/remove') a.sessions = [active];
      }
    }
    const stale=op==='device/sync'?staleRelationships(a.mail):[];
    if (changed || stale.length) {
      const cleanup=/^(?:device\/|agent\/|friend\/)/.test(op)?invalidateCards(a,op,data):[];
      cleanup.push(...stale);
      if (a.mail) delete a.mail.sends;
      cleanPermits(a);
      check(utf8.encode(JSON.stringify(a)).length < 360_000,'limit',409);
      if (cleanup.length) {
        result=await this.cleanupMail(uid,cleanup,result||dashboard(a,uid),a);
        if (stale.length) result._mail.resync=true;
      }
      else await this.storage.put('record',a);
      if (notifyMail || /^(?:device\/|agent\/|friend\/|packs\/)/.test(op)) this.notify(a,input.device);
    }
    return result || dashboard(a,uid);
  }
}
