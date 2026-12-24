// Only the explicit mailbox routes can reach the shared account inbox. A
// directory sync never uploads local chats and never returns mailbox text.
import {allowedKeys, identifier, requireThat as check} from './paddle.mjs';
import {equalDigest, invoke, uidOK} from './directory.mjs';

const address = uid => 'pf_' + uid;
const pairID = (a,b) => [a,b].sort().join(':');
const minute = 60000;
const validAddress = s => typeof s === 'string' && s.startsWith('pf_') && uidOK(s.slice(3));
const publicSummary = ({peer,state,id,updated,unread,pending}) => ({peer,state,id,updated,unread,pending});
const fields = {
  view:[],enable:[],disable:[],claim:[],request:['peer'],thread:['peer'],
  accept:['peer','id'],reject:['peer','id'],cancel:['peer','id'],remove:['peer','id'],
  block:['peer','id'],unblock:['peer','id'],read:['peer','id'],done:['peer','id'],
  delete:['peer','id'],send:['peer','text','nonce'],share:['peer','key'],
  apply:['peer','id','key'],confirm:['peer','id'],revoke:['peer','id']
};
function validate(input,auth) {
  const {op}=input;
  check(typeof op==='string' && Object.hasOwn(fields,op));
  const keys=['op',...fields[op]];
  if (auth.device) keys.push('agent');
  if (Object.hasOwn(input,'account')) {
    keys.push('account');
    check(input.account===address(auth.uid),'account_changed',409);
  }
  if (op==='thread' && Object.hasOwn(input,'before')) keys.push('before');
  if (op==='send' && Object.hasOwn(input,'reply_to')) keys.push('reply_to');
  check(allowedKeys(input,keys));
  if (keys.includes('peer')) check(validAddress(input.peer) && input.peer!==address(auth.uid));
  for (const k of ['id','nonce','reply_to','before']) if (keys.includes(k)) check(uidOK(input[k]));
  for (const k of ['agent','key']) if (keys.includes(k)) check(typeof input[k]==='string' && input[k].length===44);
  if (op==='send') {
    const {text}=input;
    check(typeof text==='string' && text.trim() && new TextEncoder().encode(text).length<=2000 &&
      !/[\x00-\x08\x0b\x0c\x0e-\x1f\x7f\uD800-\uDFFF]/u.test(text));
  }
  check(op!=='disable' || !auth.device,'not_permitted',403);
  check(op!=='claim' || auth.device,'not_permitted',403);
}

// No owner object holds an input gate while talking to another owner.
// Different devices and both directions choose the same pair serializer.
export async function mailboxAPI(env,auth,data) {
  validate(data,auth);
  const {op,peer,agent,key}=data;
  const {uid}=auth;
  const permit=await invoke(env,'owner',uid,'mail/access',{...auth,op,peer,agent,key});
  if (['view','enable','disable'].includes(op)) return permit;
  const {waiting,...ticket}=permit;
  const run=(to,action)=>invoke(env,'thread',pairID(uid,to),'act',{
    uid,to,permit:ticket,actor:{...auth,agent},action
  });
  if (op!=='claim') return run(peer.slice(3),data);
  const items=[];
  for (const p of waiting) {
    if (items.length===20) break;
    const page=await run(p.slice(3),{op,limit:20-items.length});
    items.push(...page.items);
  }
  return {account:address(uid),items};
}

function overview(uid,box) {
  const peers=(box?.peers||[]).map(publicSummary).sort((a,b)=>b.updated-a.updated);
  return {enabled:!!box,account:address(uid),peers,
    unread:peers.reduce((n,x)=>n+x.unread,0),pending:peers.reduce((n,x)=>n+x.pending,0)};
}

// Count attempts (including unknown target IDs) before opening a pair. Finite
// quotas are per sender, not a shared pool of incoming messages.
function consume(box,op,now) {
  const kind=op==='request'?'requests':op==='send'?'sends':'cards';
  const [window,limit]=kind==='requests'?[60*minute,20]:kind==='sends'?[minute,60]:[minute,12];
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
    check(box.peers.length<64 && (summary.state!=='incoming' ||
      box.peers.filter(p=>p.state==='incoming').length<24),'limit',409);
  }
  const oldSeals=old?.seals||[];
  dropSeals(a,oldSeals.filter(s=>!cards.some(c=>c.id===s.id)));
  const seals=cards.map(c=>sealFor(a,c,oldSeals.find(x=>x.id===c.id)));
  if (old && summary && JSON.stringify(publicSummary(old))===JSON.stringify(publicSummary(summary)) &&
      old.available===summary.available && JSON.stringify(oldSeals)===JSON.stringify(seals)) return false;
  box.peers=box.peers.filter(x=>x!==old);
  if (summary) box.peers.push({...summary,seals});
  return true;
}

// Called only by CloudAccount, under its existing serialization gate.
export function ownerMail(a,op,input) {
  const box=a?.mail;
  const {peer,uid}=input;
  if (input.actor) authorize(a,input.actor);
  if (op==='mail/status') {
    const match=box?.peers.find(x=>x.peer===peer);
    return {result:box?{epoch:box.epoch,dead:(match?.seals||[]).filter(s=>s.dead).map(s=>s.id)}:{}};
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
  let changed=false;
  if (input.op==='enable' && !box) {
    a.mail={epoch:identifier(),peers:[],created:[]};
    changed=true;
  }
  if (input.op==='disable' && box) {
    dropSeals(a,box.peers.flatMap(x=>x.seals));
    delete a.mail;
    changed=true;
  }
  if (['view','enable','disable'].includes(input.op))
    return {result:overview(uid,a.mail),changed,notify:changed};
  check(box,'disabled',409);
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
  if (['request','share','apply','send'].includes(input.op)) {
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
