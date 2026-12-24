// Public HTTP boundary. Only this Worker can reach directory objects directly.
// Session cookies and device authorizations have disjoint scopes.
import { signIn } from './signin.mjs';
import { mailboxAPI } from './mailbox.mjs';
import { generateAuthenticationOptions, generateRegistrationOptions } from '@simplewebauthn/server';
import { allowedKeys, digest, identifier, problem, requireThat as check, readLimited, readObject, token } from './paddle.mjs';
import { invoke, SESSION_MS, uidOK, nameOK, aliasOK, equalDigest } from './directory.mjs';

const text = new TextEncoder();
const web = new Set(['mailbox','login/options','login/email','login/verify','login/google','login/finish','login/remove',
  'packs/view','packs/include','packs/buy','packs/link','packs/cancel','packs/check','packs/checkout',
  'packs/allow','packs/revoke','view','logout','delete','key/create','key/login','key/rotate',
  'passkey/options','passkey/finish','passkey/remove','pair/view','pair/approve',
  'device/name','device/remove','agent/set','friend/save','friend/remove','friend/grant']);
const native = new Set(['device/mailbox','device/reserve','device/release','device/start','device/poll','device/cancel','device/sync','device/logout','device/watch']);
const temporary = new Set(['key/create','passkey/options','device/start','login/google','login/email']);
// A burst of delivery reservations, balance reads or background syncs from
// one household must not exhaust the owner's ability to pause or revoke.
// The caller cannot select a bucket or mint extra keys with arbitrary IDs.
const bucket=op=>op==='device/sync'||op==='device/watch'?'sync':
  op==='view'||op==='packs/view'?'read':
  op==='device/reserve'||op==='device/release'?'relay':'control';
const labelOK = s => typeof s === 'string' && /^[\p{L}\p{N}][\p{L}\p{N} ._-]{0,39}$/u.test(s) && s.trim() === s;
const keyOK = s => typeof s === 'string' && /^[a-f0-9]{64}$/.test(s);
const fields = (body, ...keys) => check(allowedKeys(body,keys));
const cookieName = (url, name) => (url.protocol === 'https:' ? '__Host-' : '') + 'pf_' + name;
function readCookie(req, name) {
  const bits = (req.headers.get('cookie') || '').split(';').map(x=>x.trim()).filter(x=>x.startsWith(name+'='));
  return bits.length === 1 ? bits[0].slice(name.length+1) : '';
}
function setCookie(headers, url, name, value, seconds) {
  headers.append('Set-Cookie', cookieName(url,name)+'='+value+'; Path=/; SameSite=Strict; HttpOnly; Max-Age='+seconds+
    (url.protocol === 'https:' ? '; Secure' : ''));
}
async function owner(req, url) {
  const parts = readCookie(req,cookieName(url,'session')).split('.');
  check(parts.length === 2 && uidOK(parts[0]) && keyOK(parts[1]),'sign_in',401);
  return {uid:parts[0], session:await digest(parts[1])};
}
async function session(env, url, headers, uid, op, input) {
  const secret = token();
  const data = await invoke(env,'owner',uid,op,{...input,uid,newSession:await digest(secret)});
  setCookie(headers,url,'session',uid+'.'+secret,SESSION_MS/1000);
  return data;
}

async function passkey(req, env, url, headers, op, body) {
  const rpID = url.hostname;
  if (op === 'passkey/options') {
    fields(body,'action');
    const action = body.action;
    check(['create','login','add'].includes(action));
    const auth = action === 'add' ? await owner(req,url) : null;
    const uid = auth?.uid ?? (action === 'create' ? identifier() : '');
    const excludeCredentials = auth ? (await invoke(env,'owner',uid,'exclude',auth)).credentials : [];
    const options = action === 'login'
      ? await generateAuthenticationOptions({rpID,userVerification:'required',timeout:90000})
      : await generateRegistrationOptions({
        rpID, rpName:'PeerFinch', userName:'PeerFinch '+uid.slice(0,8), userID:text.encode(uid),
        excludeCredentials, attestationType:'none', supportedAlgorithmIDs:[-7,-257], timeout:90000,
        authenticatorSelection:{residentKey:'required',userVerification:'required'}
      });
    const nonce = token();
    await invoke(env,'challenge',await digest(nonce),'issue',{
      action,uid,session:auth?.session,challenge:options.challenge
    });
    setCookie(headers,url,'challenge',nonce,150);
    return options;
  }
  fields(body,'credential');
  const nonce = readCookie(req,cookieName(url,'challenge'));
  check(keyOK(nonce),'expired',410);
  setCookie(headers,url,'challenge','',0);
  const info = await invoke(env,'challenge',await digest(nonce),'consume',{});
  const response = body.credential;
  check(response?.type === 'public-key' && typeof response.id === 'string' &&
    /^[A-Za-z0-9_-]{1,1400}$/.test(response.id) && response.id === response.rawId &&
    typeof response.response?.clientDataJSON === 'string','passkey_failed',400);
  let uid = info.uid;
  if (info.action === 'login') {
    const handle = response.response.userHandle;
    check(typeof handle === 'string' && /^[\w-]{43}$/.test(handle),'passkey_failed',401);
    uid = atob(handle.replaceAll('-','+').replaceAll('_','/')+'=');
    check(uidOK(uid),'passkey_failed',401);
  }
  const details = {challenge:info.challenge,response};
  if (info.action === 'add') {
    const auth = await owner(req,url);
    check(auth.uid === uid && equalDigest(auth.session,info.session),'sign_in',401);
    return invoke(env,'owner',uid,'passkey/add',{...auth,...details});
  }
  return session(env,url,headers,uid,'passkey/'+info.action,details);
}

async function browser(req,env,url,headers,op,body) {
  if (op.startsWith('login/')||op==='delete') return signIn({
    env,url,ip:req.headers.get('CF-Connecting-IP')||'local',
    owner:()=>owner(req,url),
    read:name=>readCookie(req,cookieName(url,name)),
    set:(name,value,seconds)=>setCookie(headers,url,name,value,seconds)
  },op,body);
  if (op === 'passkey/options' || op === 'passkey/finish') return passkey(req,env,url,headers,op,body);
  if (op === 'key/create' || op === 'key/login') {
    const create = op === 'key/create';
    fields(body,...(create?[]:['key']));
    const parts = create ? ['pfk1',identifier(),token()] : typeof body.key === 'string' ? body.key.trim().split('.') : [];
    check(parts.length === 3 && parts[0] === 'pfk1' && uidOK(parts[1]) && keyOK(parts[2]),'invalid_key',401);
    const data = await session(env,url,headers,parts[1],op,{keyHash:await digest(parts[2])});
    if (create) data.key = parts.join('.');
    return data;
  }
  if (op === 'logout') setCookie(headers,url,'session','',0);
  const auth = await owner(req,url);
  if (op==='mailbox') return mailboxAPI(env,auth,body);
  const act = (data={}) => invoke(env,'owner',auth.uid,op,{...auth,data});
  if(op.startsWith('packs/'))return act(body);
  switch (op) {
    case 'pair/view':
    case 'pair/approve': {
      fields(body,'code');
      check(uidOK(body.code));
      await invoke(env,'owner',auth.uid,'authorize',auth);
      return invoke(env,'pair',body.code,op,auth);
    }
    case 'key/rotate': {
      fields(body);
      const key = token();
      const data = await act({keyHash:await digest(key)});
      return {...data,key:'pfk1.'+auth.uid+'.'+key};
    }
    case 'passkey/remove': fields(body,'id'); break;
    case 'device/name':
      fields(body,'id','label');
      check(labelOK(body.label),'bad_label');
      break;
    case 'device/remove': fields(body,'id'); break;
    case 'agent/set':
      fields(body,'key','enabled');
      check(typeof body.enabled === 'boolean');
      break;
    case 'friend/save': fields(body,'name','key'); break;
    case 'friend/remove': fields(body,'key'); break;
    case 'friend/grant':
      fields(body,'key','agent','policy');
      check(['free','both','send','off'].includes(body.policy));
      break;
    default: fields(body);
  }
  return act(body);
}

async function deviceAuth(req) {
  const parts = /^Bearer ([a-f0-9]{32})\.([a-f0-9]{32})\.([a-f0-9]{64})$/.exec(req.headers.get('Authorization') || '');
  check(parts,'device_revoked',401);
  return {uid:parts[1],device:parts[2],proof:await digest(parts[3])};
}
async function device(req,env,op,body) {
  if (op === 'device/start') {
    fields(body,'label');
    check(labelOK(body.label),'bad_label');
    const code = identifier(), secret = token();
    const {expires} = await invoke(env,'pair',code,'start',{device:identifier(),label:body.label,proof:await digest(secret)});
    return {code,secret,expires};
  }
  if (op === 'device/poll' || op === 'device/cancel') {
    fields(body,'code','secret');
    check(uidOK(body.code) && keyOK(body.secret));
    return invoke(env,'pair',body.code,op,{proof:await digest(body.secret)});
  }
  const auth = await deviceAuth(req);
  if (op==='device/mailbox') return mailboxAPI(env,auth,body);
  if(op==='device/reserve' || op==='device/release'){
    return invoke(env,'owner',auth.uid,op,{...auth,data:body});
  }
  if (op === 'device/sync') {
    const checkProof=p=>check(aliasOK(p.alias,p.revision) &&
      typeof p.signature==='string' && p.signature.length===88);
    if(Object.hasOwn(body,'roster')) {
      fields(body,'agents','profiles','roster');
      check(body.roster===true);
      auth.roster=true;
      check(Array.isArray(body.profiles)&&body.profiles.length<=16);
      for(const p of body.profiles) {
        fields(p,'agent','key','alias','revision','signature');
        check(typeof p.agent==='string' && p.agent.length===44 && typeof p.key==='string' && p.key.length===44);
        checkProof(p);
      }
      auth.profiles=body.profiles;
    } else fields(body,'agents');
    check(Array.isArray(body.agents) && body.agents.length <= 64);
    for (const c of body.agents) {
      if(c && Object.hasOwn(c,'alias')) {
        fields(c,'name','key','alias','revision','signature');
        checkProof(c);
      } else fields(c,'name','key','signature');
      check(nameOK(c.name) && typeof c.key === 'string' && typeof c.signature === 'string' && c.signature.length === 88);
    }
    auth.agents = body.agents;
  } else fields(body);
  return invoke(env,'owner',auth.uid,op,auth);
}

export async function accountAPI(request,env,url) {
  const headers = new Headers({'Cache-Control':'no-store, private','X-Content-Type-Options':'nosniff',
    'Cross-Origin-Resource-Policy':'same-origin','Referrer-Policy':'no-referrer'});
  try {
    const local = url.protocol === 'http:' && ['localhost','127.0.0.1'].includes(url.hostname);
    check(env.ACCOUNTS && env.ACCOUNT_ORIGIN === url.origin && (local || url.protocol === 'https:') &&
      (local || env.ACCOUNT_LIMIT && env.ACCOUNT_CREATE_LIMIT),'unavailable',503);
    const op = url.pathname.slice('/api/account/'.length);
    check(web.has(op) || native.has(op),'not_found',404);
    const watch=op==='device/watch';
    check(request.method === (watch ? 'GET':'POST') && !url.search,'post_required',405);
    if (web.has(op)) {
      check(request.headers.get('Origin') === env.ACCOUNT_ORIGIN && !request.headers.has('Authorization') &&
        ['same-origin',null].includes(request.headers.get('Sec-Fetch-Site')),'wrong_origin',403);
    } else {
      check(!request.headers.has('Origin') && !request.headers.has('Cookie') &&
        !request.headers.has('Sec-Fetch-Site'),'device_only',403);
    }
    const key = request.headers.get('CF-Connecting-IP') || 'local';
    const mail=op==='device/mailbox'||op==='mailbox';
    const limit=async group=>{
      if (env.ACCOUNT_LIMIT) check((await env.ACCOUNT_LIMIT.limit({key:group+':'+key})).success,'slow_down',429);
    };
    if (!mail) await limit(bucket(op));
    if (temporary.has(op) && env.ACCOUNT_CREATE_LIMIT)
      check((await env.ACCOUNT_CREATE_LIMIT.limit({key})).success,'slow_down',429);
    if (watch) {
      check(request.headers.get('Upgrade')?.toLowerCase()==='websocket','upgrade_required',426);
      const auth=await deviceAuth(request);
      const stub=env.ACCOUNTS.get(env.ACCOUNTS.idFromName('owner:'+auth.uid));
      return await stub.fetch('https://accounts.internal/owner/device/watch',{headers:{
        Upgrade:'websocket','X-Device':auth.device,'X-Proof':auth.proof
      }});
    }
    // Up to 64 signed cards with 32 Unicode characters and 16 contact proofs.
    const raw = await readLimited(request,op === 'device/sync' ? 40960 : op === 'passkey/finish' ? 24576 :
      mail ? 12288 : op.startsWith('login/') ? 4096 : 2048);
    const body = readObject(raw);
    if (mail) {
      // Fixed buckets separate browsing, notification claims and writes.
      // Account IDs supplied by the caller never mint a new rate bucket.
      const action=body.op==='view'||body.op==='thread'?'read':
        op==='device/mailbox' && body.op==='claim'?'claim':'write';
      await limit(op+':'+action);
    }
    const result = web.has(op) ? await browser(request,env,url,headers,op,body) : await device(request,env,op,body);
    return Response.json(result,{headers});
  } catch (error) {
    const safe = Number.isInteger(error.status) && error.status >= 400 && error.status <= 599 && /^[a-z_]{1,32}$/.test(error.code);
    return Response.json({error:safe ? error.code : 'unavailable'},{headers,status:safe ? error.status : 503});
  }
}
