// A single serial object for each unordered account pair. The canonical
// record is also the read cursor, deduplication ledger and notification lease
// for every approved device. No notification contains text or task input.
import {identifier, requireThat as check} from './paddle.mjs';
import {invoke} from './directory.mjs';

const day=86400000, lifetime=30*day, requestLife=7*day;
const address=uid=>'pf_'+uid;
const foreign=(r,uid)=>r.users.find(x=>x!==uid);
const state=(r,uid)=>r.state==='requested'?(r.from===uid?'outgoing':'incoming'):r.state;
const due=(c,uid)=>c.state==='offered'?c.from!==uid:c.state==='requested' && c.from===uid;
function claims(r,uid) {
  const items=[];
  if (state(r,uid)==='incoming' && !r.claimed) items.push([r,'request']);
  for (const c of r.cards) if (due(c,uid) && !c.claimed) items.push([c,'card']);
  for (const m of r.messages) if (m.from!==uid && !m.read && !m.claimed) items.push([m,'message']);
  return items;
}

function projection(r,uid) {
  const peer=address(foreign(r,uid));
  const base={peer,id:r.id,epoch:r.epochs[uid],cards:[]};
  if (r.state==='removed' || r.state==='blocked' && uid!==r.from) return base;
  const unread=r.messages.filter(m=>m.from!==uid && !m.read).length;
  const pending=r.messages.filter(m=>m.from!==uid && !m.done).length +
    r.cards.filter(c=>due(c,uid)).length + Number(state(r,uid)==='incoming');
  base.summary={peer,id:r.id,state:state(r,uid),updated:r.updated,unread,pending,available:!!claims(r,uid).length};
  for (const c of r.cards) {
    const [own,other]=c.from===uid?[c.card,c.back]:[c.back,c.card];
    if (own) base.cards.push({id:c.id,own,...(c.state==='linked'?{other}:
      c.state==='requested'?{pending:other.key}:{})});
  }
  return base;
}

function expiry(r) {
  return Math.min(
    r.state==='requested'?r.updated+requestLife:Infinity,
    ...r.messages.map(m=>m.at+lifetime), ...r.retired.map(m=>m.at+lifetime),
    ...r.cards.filter(c=>c.state!=='linked').map(c=>c.at+requestLife));
}
function purge(r) {
  r.state='removed';
  r.cards=[]; r.messages=[]; r.retired=[];
}

function thread(r,uid,action) {
  const {peer,before}=action;
  const end=before?r.messages.findIndex(m=>m.id===before):r.messages.length;
  check(end>=0,'not_found',404);
  const messages=r.messages.slice(Math.max(0,end-20),end).map(m=>({
    id:m.id,at:m.at,from:address(m.from),text:m.text,via:m.via,
    ...(m.from===uid && m.sender?{sender:m.sender}:{}),
    read:m.from!==uid && !!m.read,done:m.from!==uid && !!m.done,
    ...(m.reply_to?{reply_to:m.reply_to}:{})
  }));
  const cards=r.cards.map(({id,from,at,state,card,back})=>({id,from:address(from),at,state,card,...(back?{back}:{})}));
  return {peer,state:state(r,uid),id:r.id,messages,more:end>20,cards};
}

function retire(r,m) {
  // Retain only the idempotency key for withdrawn/completed messages.
  r.retired.push({from:m.from,id:m.id,at:m.at,nonce:m.nonce});
  r.messages=r.messages.filter(x=>x!==m);
}

function mutate(r,uid,action,permit,now) {
  const {op,id}=action;
  const self=state(r,uid);
  if (op==='claim') {
    const items=claims(r,uid).slice(0,action.limit).map(([x,kind])=>{
      x.claimed=true;
      return {peer:address(foreign(r,uid)),kind,id:x.id};
    });
    return {items};
  }
  if (op==='request') {
    check(self==='outgoing','conflict',409);
    return {ok:true,id:r.id};
  }
  if (['accept','reject','cancel','remove','block','unblock'].includes(op)) {
    check(id===r.id,'conflict',409);
    const allowed={accept:['incoming'],reject:['incoming'],cancel:['outgoing'],
      block:['incoming','outgoing','friend'],remove:['friend'],unblock:['blocked']};
    check(allowed[op].includes(self),'not_permitted',403);
    if (op==='accept') r.state='friend';
    else {
      purge(r);
      if (op==='block') {r.state='blocked'; r.from=uid}
    }
    r.updated=now;
    return {ok:true,id:r.id};
  }
  check(self==='friend','not_permitted',403);
  if (op==='send') {
    const {nonce,text,reply_to}=action;
    const existing=[...r.messages,...r.retired].find(m=>m.from===uid && m.nonce===nonce);
    if (existing) {
      check(!existing.text || existing.text===text && existing.reply_to===reply_to,'conflict',409);
      return {ok:true,id:existing.id};
    }
    if (reply_to) check(r.messages.some(m=>m.id===reply_to),'not_found',404);
    check(r.retired.length+r.messages.length<1024,'mailbox_full',409);
    if (r.messages.length>=100) {
      const done=r.messages.find(m=>m.done && m.id!==reply_to);
      check(done,'mailbox_full',409);
      retire(r,done);
    }
    const message={id:identifier(),nonce,text,at:now,from:uid,...(reply_to?{reply_to}:{}),
      ...(permit.member?{via:'agent',sender:permit.member.name}:{via:'web'})};
    r.messages.push(message);
    r.updated=now;
    return {ok:true,id:message.id};
  }
  if (['read','done','delete'].includes(op)) {
    const m=r.messages.find(m=>m.id===id);
    check(m,'not_found',404);
    check((m.from===uid)===(op==='delete'),'not_permitted',403);
    if (op==='delete') {retire(r,m);r.updated=now}
    else {m.read=true;if (op==='done') m.done=true}
    return {ok:true,id};
  }
  r.updated=now;
  if (op==='share') {
    check(r.cards.length<16,'limit',409);
    check(!r.cards.some(c=>c.from===uid && c.card.key===permit.card.key && c.state!=='linked'),'conflict',409);
    const card={id:identifier(),from:uid,at:now,state:'offered',card:permit.card};
    r.cards.push(card);
    return {ok:true,id:card.id};
  }
  const c=r.cards.find(c=>c.id===id);
  check(c,'not_found',404);
  if (op==='apply') {
    check(c.from!==uid && c.state==='offered','not_permitted',403);
    c.back=permit.card;
    c.state='requested'; c.at=now; c.claimed=false;
  } else if (op==='confirm') {
    check(c.from===uid && c.state==='requested' &&
      (!permit.member || permit.member.key===c.card.key),'not_permitted',403);
    const same=(a,b)=>a.key===b.key || a.name===b.name;
    check(!same(c.card,c.back) && !r.cards.some(x=>x.state==='linked' &&
      (x.from===c.from?x.card.key===c.card.key&&x.back.key===c.back.key:
        x.card.key===c.back.key&&x.back.key===c.card.key)),'conflict',409);
    c.state='linked'; c.at=now;
  } else {
    check(op==='revoke');
    const selected=c.from===uid?c.card:c.back;
    check(!permit.member || !selected || permit.member.key===selected.key,'not_permitted',403);
    r.cards=r.cards.filter(x=>x!==c);
  }
  return {ok:true,id};
}

export async function mailThread(storage,env,op,input) {
  const {uid,to,action,permit,actor}=input;
  const now=Date.now();
  let r=await storage.get('record');
  const repair=await storage.get('repair');
  if (!r && !repair && op==='refresh') return {ok:true};
  const users=r?.users||repair?.users||[uid,to];
  const owner=(id,method,args)=>invoke(env,'owner',id,'mail/'+method,args);
  const status=await Promise.all(users.map(id=>owner(id,'status',{
    peer:address(users.find(x=>x!==id)),...(id===uid && actor?{actor}:{})
  })));
  const owners=Object.fromEntries(users.map((id,i)=>[id,status[i]]));
  const project=async (row,commit=false)=>{
    const update=id=>({...projection(row,id),...(commit && id===uid?{actor}:{})});
    if (commit && action.op==='confirm') {
      // Detect name, key and permission conflicts on both sides before
      // either directory can expose a new grant to a syncing device.
      await Promise.all(row.users.map(id=>owner(id,'preview',update(id))));
    }
    // Write direction is deterministic. No owner waits for this operation.
    for (const id of row.users) await owner(id,'project',update(id));
  };
  const schedule=async wake=>{
    if (Number.isFinite(wake)) await storage.setAlarm(wake);
    else await storage.deleteAlarm();
  };
  const persist=async (next,commit=false)=>{
    const wake=expiry(next);
    const marker={users:next.users,id:next.id,epochs:next.epochs};
    // A failed second directory write must not leave a permanent unilateral
    // grant. Replay the last committed state on retry or after eviction.
    await storage.transaction(async tx=>{
      await tx.setAlarm(now+30000);
      await tx.put('repair',marker);
    });
    try {await project(next,commit)}
    catch (error) {
      const prev=await storage.get('record')||{...marker,state:'removed'};
      await project(prev);
      await storage.delete('repair');
      throw error;
    }
    if (next.state==='removed') { await storage.deleteAll(); return }
    await storage.transaction(async tx=>{
      await tx.put('record',next);
      await tx.delete('repair');
      if (Number.isFinite(wake)) await tx.setAlarm(wake);
      else await tx.deleteAlarm();
    });
  };
  if (r) {
    // A blocked account cannot restore contact by toggling its own inbox.
    const participants=r.state==='blocked'?[r.from]:users;
    if (participants.some(u=>owners[u].epoch!==r.epochs[u]) ||
        r.state==='requested' && r.updated+requestLife<=now) {
      purge(r);
      await persist(r);
      r=null;
    } else {
      const stale=new Set(status.flatMap(s=>s.dead));
      if (repair || expiry(r)<=now || r.cards.some(c=>stale.has(c.id))) {
        r.messages=r.messages.filter(m=>m.at+lifetime>now);
        r.retired=r.retired.filter(m=>m.at+lifetime>now);
        r.cards=r.cards.filter(c=>!stale.has(c.id) && (c.state==='linked' || c.at+requestLife>now));
        await persist(r);
      } else if (op==='refresh') await schedule(expiry(r));
    }
  } else if (repair) {
    await project({...repair,state:'removed'});
    await storage.deleteAll();
  }
  if (op==='refresh') return {ok:true};
  check(op==='act' && permit.epoch===owners[uid].epoch,'disabled',409);
  if (action.op==='claim' && (!r || r.state==='blocked')) return {items:[]};
  if (r?.state==='blocked') check(r.from===uid,'not_found',404);
  else check(owners[to].epoch,'not_found',404);
  if (!r && action.op==='request') {
    check(!permit.id,'conflict',409);
    r={kind:'thread',users,id:identifier(),from:uid,state:'requested',updated:now,
      epochs:{[uid]:owners[uid].epoch,[to]:owners[to].epoch},cards:[],messages:[],retired:[]};
  }
  check(r,'not_found',404);
  if (action.op!=='request' && action.op!=='claim') check(r.id===permit.id,'conflict',409);
  if (action.op==='thread') return thread(r,uid,action);
  const result=mutate(r,uid,action,permit,now);
  if (!result.items || result.items.length) await persist(r,true);
  return result;
}
