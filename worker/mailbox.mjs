// Keep the original URLs so an old client cannot escape the same protocol
// checks. Account relationships carry no message body or invitation note.
import {allowedKeys, identifier, requireThat as check} from './paddle.mjs';
import {equalDigest, invoke, uidOK} from './directory.mjs';

const address = uid => 'pf_' + uid;
const pairID = (a,b) => [a,b].sort().join(':');
const minute = 60000;
const validAddress = s => typeof s === 'string' && s.startsWith('pf_') && uidOK(s.slice(3));
const publicSummary = ({peer,state,id,updated,pending}) => ({peer,state,id,updated,unread:0,pending});
const fields = {
  view:[],requests:['accepting'],claim:[],request:['peer'],thread:['peer'],
  accept:['peer','id'],reject:['peer','id'],cancel:['peer','id'],remove:['peer','id'],
  block:['peer','id'],unblock:['peer','id'],share:['peer','key'],
  apply:['peer','id','key'],confirm:['peer','id'],revoke:['peer','id']
};
const retired = new Set(['enable','disable','read','done','delete','send']);

export function checkFriendOperation(op) {
  check(!retired.has(op),'account_mail_retired',410);
  check(typeof op==='string' && Object.hasOwn(fields,op));
}

function validate(input,auth) {
  const {op}=input;
  checkFriendOperation(op);
  const keys=['op',...fields[op]];
  if (auth.device) keys.push('agent');
  // V2 clients require a round trip so a V1 server rejects their mutations.
  if (Object.hasOwn(input,'contacts_v2')) {
    keys.push('contacts_v2');
    check(input.contacts_v2===true);
  }
  if (Object.hasOwn(input,'account')) {
    keys.push('account');
    check(input.account===address(auth.uid),'account_changed',409);
  }
  check(allowedKeys(input,keys));
  if (keys.includes('peer')) check(validAddress(input.peer) && input.peer!==address(auth.uid));
  if (keys.includes('id')) check(uidOK(input.id));
  for (const k of ['agent','key']) if (keys.includes(k)) check(typeof input[k]==='string' && input[k].length===44);
  check(op!=='claim' || auth.device,'not_permitted',403);
  if (op==='requests') {
    check(!auth.device,'not_permitted',403);
    check(typeof input.accepting==='boolean' && input.account===address(auth.uid));
  }
}

// Only the authenticated owner may switch *new* requests on or off. Existing
// links, blocks, pending requests and card grants use the original epoch.
export async function mailboxAPI(env,auth,data) {
  validate(data,auth);
  const {op,peer,agent,key,accepting}=data;
  const {uid}=auth;
  // Optional rollout restriction. A pilot can only address another pilot.
  // Normal authentication, ownership and card checks still apply. Retired
  // operations have already failed, including when the rollout is paused.
  if (env.ACCOUNT_CARDS_PILOT !== undefined) {
    const allowed=new Set(String(env.ACCOUNT_CARDS_PILOT).split(',').filter(uidOK));
    check(allowed.has(uid) && (!peer || allowed.has(peer.slice(3))),'not_found',404);
  }
  const access=(method=op)=>invoke(env,'owner',uid,'mail/access',{...auth,op:method,peer,agent,key,accepting});
  let permit=await access();
  // No owner lock may be held while visiting another owner's directory.
  if (permit.refresh) {
    await reconcile(env,uid,permit.refresh);
    permit=await access(op==='requests'?'view':op);
    check(!permit.refresh,'sync_required',409);
  }
  if (op==='view'||op==='requests') return permit;
  const {waiting,...ticket}=permit;
  const run=(to,action)=>invoke(env,'thread',pairID(uid,to),'contacts',{
    uid,to,permit:ticket,actor:{...auth,agent},action
  });
  if (op!=='claim') {
    // Route only action-specific fields. Never pass an untrusted request through.
    const action={op};
    for (const k of fields[op]) if (k!=='key') action[k]=data[k];
    return run(peer.slice(3),action);
  }
  const items=[];
  for (const p of waiting) {
    if (items.length===20) break;
    const page=await run(p.slice(3),{op,limit:20-items.length});
    for (const {peer,kind,id} of page.items) {
      check(peer===p && uidOK(id) && ['request','card'].includes(kind),'sync_required',409);
      items.push({peer,kind,id});
    }
  }
  return {account:address(uid),items,contacts_v2:true};
}

function overview(uid,box) {
  const peers=box.peers.map(publicSummary).sort((a,b)=>b.updated-a.updated);
  return {enabled:true,accepting:box.accepting!==false,account:address(uid),peers,
    unread:0,pending:peers.reduce((n,x)=>n+x.pending,0)};
}

export const newRelationships=()=>({epoch:identifier(),peers:[],created:[]});
export const staleRelationships=box=>(box?.peers||[]).filter(p=>!p.contacts_v2).map(p=>p.peer);

// Unknown addresses count toward the sender's quota.
function consume(box,op,now) {
  const kind=op==='request'?'requests':'cards';
  const [window,limit]=kind==='requests'?[60*minute,20]:[minute,12];
  const times=(box[kind]||[]).filter(t=>t>now-window);
  check(times.length<limit,'slow_down',429);
  times.push(now);
  box[kind]=times;
}

function authorize(a,input) {
  if (!input.device) {
    check(a?.sessions.some(x=>x.expires>Date.now() && equalDigest(x.id,input.session)),'sign_in',401);
    return;
  }
  const d=a?.devices.find(x=>x.id===input.device);
  check(d && equalDigest(d.proof,input.proof),'device_revoked',401);
  const member=a.agents.find(x=>x.device===d.id && x.key===input.agent && x.enabled);
  check(member,'not_permitted',403);
  return member;
}

// Track the origin of new directory entries separately. A pre-existing
// grant, local pin, other agent's permission or independently saved card
// never belongs to this exchange and must survive its removal.
function dropSeals(a,seals) {
  for (const s of seals) {
    if (s.auto) a.grants=a.grants.filter(g=>g.agent!==s.key || g.key!==s.other);
  }
  for (const key of a.mail.created) {
    if (!a.grants.some(g=>g.key===key)) a.friends=a.friends.filter(f=>f.key!==key);
  }
  a.mail.created=a.mail.created.filter(key=>a.friends.some(f=>f.key===key));
}

function sealFor(a,card,old) {
  const own=card.own, other=card.other;
  check(a.agents.some(x=>x.enabled && x.key===own.key && x.name===own.name),'disabled',409);
  check(!old?.dead && (!old || old.key===own.key),'conflict',409);
  const seal=old?{...old}:{id:card.id,key:own.key};
  if (!other) {
    if (old?.auto) dropSeals(a,[old]);
    return {id:card.id,key:own.key,...(card.pending?{pending:card.pending}:{})};
  }
  delete seal.pending;
  check(!a.agents.some(x=>x.key===other.key || x.name===other.name),'conflict',409);
  const friend=a.friends.find(x=>x.key===other.key || x.name===other.name);
  check(!friend || friend.key===other.key && friend.name===other.name,'conflict',409);
  if (!friend) {
    check(a.friends.length<512,'limit',409);
    a.friends.push({name:other.name,key:other.key});
    a.mail.created.push(other.key);
  }
  if (!a.grants.some(g=>g.agent===own.key && g.key===other.key)) {
    check(!old?.other,'conflict',409);
    check(a.grants.length<1024,'limit',409);
    a.grants.push({key:other.key,agent:own.key,policy:'both'});
    seal.auto=true;
  }
  seal.other=other.key;
  return seal;
}

function project(a,input) {
  const box=a?.mail;
  const {peer,epoch,summary,cards,id}=input;
  const old=box?.peers.find(x=>x.peer===peer);
  if (!summary && (!old || old.id!==id || box.epoch!==epoch)) return false;
  check(box && box.epoch===epoch,'not_found',404);
  if (!old && summary) {
    check(summary.state!=='incoming'||box.accepting!==false,'not_found',404);
    check(box.peers.length<64 && (summary.state!=='incoming' ||
      box.peers.filter(p=>p.state==='incoming').length<24),'limit',409);
  }
  const oldSeals=old?.seals||[];
  dropSeals(a,oldSeals.filter(s=>!cards.some(c=>c.id===s.id)));
  const seals=cards.map(c=>sealFor(a,c,oldSeals.find(x=>x.id===c.id)));
  if (old?.contacts_v2 && summary && JSON.stringify(publicSummary(old))===JSON.stringify(publicSummary(summary)) &&
      old.available===summary.available && JSON.stringify(oldSeals)===JSON.stringify(seals)) return false;
  box.peers=box.peers.filter(x=>x!==old);
  if (summary) box.peers.push({...summary,seals});
  return true;
}

// Called only by CloudAccount, under its existing serialization gate.
export function ownerMail(a,op,input) {
  let box=a?.mail;
  const {peer,uid}=input;
  if (input.actor) authorize(a,input.actor);
  if (op==='mail/status') {
    // A pre-upgrade account may have no container. Never create an owner
    // for an unknown ID, or replace an existing epoch.
    let changed=false;
    if (a && !box && input.initialize) {
      box=a.mail=newRelationships();
      changed=true;
    }
    const match=box?.peers.find(x=>x.peer===peer);
    return {changed,result:box?{epoch:box.epoch,accepting:box.accepting!==false,stale:!!match && !match.contacts_v2,dead:(match?.seals||[]).filter(s=>s.dead).map(s=>s.id)}:{removed:!a}};
  }
  if (op==='mail/preview') {
    project(structuredClone(a),input);
    return {result:{ok:true}};
  }
  if (op==='mail/project') {
    const changed=project(a,input);
    return {result:{ok:true},changed,notify:changed};
  }
  check(op==='mail/access');
  const member=authorize(a,input);
  checkFriendOperation(input.op);
  let changed=!box;
  if (!box) box=a.mail=newRelationships();
  if (Object.hasOwn(box,'sends')) { delete box.sends; changed=true; }
  if (input.op==='requests') {
    check(!member && typeof input.accepting==='boolean','not_permitted',403);
    box.accepting=input.accepting;
    changed=true;
  }
  if (['view','requests','claim'].includes(input.op)) {
    const refresh=staleRelationships(box);
    if (refresh.length) return {result:{refresh},changed};
    if (input.op!=='claim') return {result:overview(uid,box),changed};
  }
  const permit={epoch:box.epoch,...(member?{member:{name:member.name,key:member.key}}:{})};
  if (input.op==='claim') {
    permit.waiting=box.peers.filter(p=>p.available).map(p=>p.peer);
  } else {
    const row=box.peers.find(p=>p.peer===peer);
    if (input.op!=='request') check(row,'not_found',404);
    permit.id=row?.id;
  }
  if (input.key) {
    const m=a.agents.find(x=>x.key===input.key && x.enabled);
    check(m && (!member || member.key===m.key),'not_permitted',403);
    permit.card={name:m.name,key:m.key};
  }
  if (['request','share','apply'].includes(input.op)) {
    consume(box,input.op,Date.now());
    changed=true;
  }
  return {result:permit,changed};
}

// A normal device/agent/directory change can invalidate both outstanding
// card offers and established links. Never revive a removed key on sync.
export function invalidateCards(a,op,data) {
  const box=a.mail;
  if (!box) return [];
  if (op==='friend/save' || op==='friend/grant' && data.policy!=='off')
    box.created=box.created.filter(key=>key!==data.key);
  const touched=[];
  for (const p of box.peers) {
    for (const s of p.seals) {
      if (op==='friend/grant' && data.agent===s.key && data.key===s.other && data.policy!=='off') {
        s.auto=false;
      }
      // Removing a saved card or explicitly turning a grant off also
      // withdraws an earlier, not-yet-confirmed choice for that pair.
      const withdrawn=s.pending && data?.key===s.pending && (op==='friend/remove' ||
        op==='friend/grant' && data.agent===s.key && data.policy==='off');
      if (withdrawn || !a.agents.some(m=>m.key===s.key && m.enabled) ||
          s.other && !a.grants.some(g=>g.agent===s.key && g.key===s.other)) {
        s.dead=true;
        if (!touched.includes(p.peer)) touched.push(p.peer);
      }
    }
  }
  if (touched.length) dropSeals(a,[]);
  return touched;
}

// Keep cleanup work outside the owner lock. The durable retry queue carries
// only relationship IDs, never messages, cards, tokens or account credentials.
export async function reconcile(env,uid,peers) {
  for (let i=0;i<peers.length;i+=4) {
    await Promise.all(peers.slice(i,i+4).map(peer=> {
      const to=peer.slice(3);
      return invoke(env,'thread',pairID(uid,to),'refresh',{uid,to});
    }));
  }
}
