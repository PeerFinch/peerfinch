// Serialize each unordered account pair, including its notification claims.
// Never use the old disable/purge path for a schema change.
import {identifier, requireThat as check, allowedKeys} from './paddle.mjs';
import {invoke} from './directory.mjs';
import {checkFriendOperation} from './mailbox.mjs';

const requestLife=7*86400000, legacyLife=30*86400000;
const address=uid=>'pf_'+uid;
const foreign=(r,uid)=>r.users.find(x=>x!==uid);
const state=(r,uid)=>r.state==='requested'?(r.from===uid?'outgoing':'incoming'):r.state;
const due=(c,uid)=>c.state==='offered'?c.from!==uid:c.state==='requested' && c.from===uid;
function claims(r,uid) {
  const items=[];
  if (state(r,uid)==='incoming' && !r.claimed) items.push([r,'request']);
  for (const c of r.cards) if (due(c,uid) && !c.claimed) items.push([c,'card']);
  return items;
}

function projection(r,uid) {
  const peer=address(foreign(r,uid));
  const base={peer,id:r.id,epoch:r.epochs[uid],cards:[]};
  if (r.state==='removed' || r.state==='blocked' && uid!==r.from) return base;
  const pending=r.cards.filter(c=>due(c,uid)).length + Number(state(r,uid)==='incoming');
  base.summary={peer,id:r.id,state:state(r,uid),updated:r.updated,unread:0,pending,
    contacts_v2:true,available:!!claims(r,uid).length};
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
    ...r.cards.filter(c=>c.state!=='linked').map(c=>c.at+requestLife));
}
function purge(r) {
  r.state='removed';
  r.cards=[];
}

function thread(r,uid,action) {
  const publicCard=({name,key})=>({name,key});
  const cards=r.cards.map(({id,from,at,state,card,back})=>({
    id,from:address(from),at,state,card:publicCard(card),...(back?{back:publicCard(back)}:{})
  }));
  // V1 clients expect an array. No branch reads legacy content.
  return {peer:action.peer,state:state(r,uid),id:r.id,messages:[],more:false,cards};
}

const markerFor=({users,id,epochs})=>({users,id,epochs});
async function schedule(store,wake) {
  if (Number.isFinite(wake)) await store.setAlarm(wake);
  else await store.deleteAlarm();
}

// Only the retention job reads the isolated V1 payload. Neither a migration
// nor a new friendship starts a new clock. A withdrawn entry retains just the
// V1 idempotency metadata it had at withdrawal, with the original send time.
async function retainLegacy(storage,row,now,refresh) {
  const migrate=row && (!row.contacts_v2 || 'messages' in row || 'retired' in row);
  const repair=migrate?markerFor(row):await storage.get('repair');
  const due=await storage.get('legacyDue')??Infinity;
  const next=row?expiry(row):Infinity;
  const fallback=repair || next<=now ? now+30000 : next;
  if (!migrate && due>now) {
    // An earlier card or repair alarm may fail while looking up the owners.
    if (refresh && Number.isFinite(due)) await schedule(storage,Math.min(due,fallback));
    return {legacyDue:due,repair};
  }
  const old=await storage.get('legacyMail');
  const keep=key=>[...(old?.[key]||[]),...(row?.[key]||[])].filter(m=>m.at+legacyLife>now);
  const messages=keep('messages'), retired=keep('retired');
  const wake=Math.min(...messages.map(m=>m.at+legacyLife),...retired.map(m=>m.at+legacyLife));
  if (migrate) {
    // Empty V1 arrays may still leave the last send time on a friend row.
    if (row.state==='friend') row.updated=Math.max(0,...row.cards.map(c=>c.at));
    delete row.messages;
    delete row.retired;
    row.contacts_v2=true;
  }
  // Split the data in one transaction before contacting either directory.
  // A failed owner lookup must not delay expiry or skip the summary rebuild.
  await storage.transaction(async tx=>{
    if (migrate) {
      await tx.put('record',row);
      await tx.put('repair',repair);
    }
    if (Number.isFinite(wake)) {
      await tx.put('legacyMail',{messages,retired});
      await tx.put('legacyDue',wake);
    } else if (old || Number.isFinite(due)) {
      await tx.delete('legacyMail');
      await tx.delete('legacyDue');
    }
    await schedule(tx,Math.min(wake,fallback));
  });
  return {legacyDue:wake,repair};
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
  check(op==='refresh'||op==='contacts');
  if (op==='contacts') {
    checkFriendOperation(action?.op);
    if (action.op==='claim') {
      check(allowedKeys(action,['op','limit']) && Number.isInteger(action.limit) && action.limit>0 && action.limit<=20);
    } else {
      check(!['view','requests'].includes(action.op));
      const keys=['op','peer'];
      if (!['share','thread','request'].includes(action.op)) keys.push('id');
      check(allowedKeys(action,keys) && action.peer===address(to));
    }
  }
  const now=Date.now();
  let r=await storage.get('record');
  let {legacyDue,repair}=await retainLegacy(storage,r,now,op==='refresh');
  if (!r && !repair && op==='refresh') return {ok:true};
  const users=r?.users||repair?.users||[uid,to];
  const owner=(id,method,args)=>invoke(env,'owner',id,'mail/'+method,args);
  const status=await Promise.all(users.map(id=>owner(id,'status',{
    initialize:action?.op==='request' && id===to,
    peer:address(users.find(x=>x!==id)),...(id===uid && actor?{actor}:{})
  })));
  const owners=Object.fromEntries(users.map((id,i)=>[id,status[i]]));
  // A confirmed account deletion can end retention early. A missing epoch
  // alone, a block or an ordinary change in friendship cannot.
  if (Number.isFinite(legacyDue) && status.some(s=>s.removed===true)) {
    await storage.transaction(async tx=>{
      await tx.delete('legacyMail');
      await tx.delete('legacyDue');
    });
    legacyDue=Infinity;
  }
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
  const commitRecord=async next=>storage.transaction(async tx=>{
    const keep=next && next.state!=='removed';
    if (keep) await tx.put('record',next);
    else await tx.delete('record');
    await tx.delete('repair');
    await schedule(tx,Math.min(legacyDue,keep?expiry(next):Infinity));
  });
  const persist=async (next,commit=false)=>{
    const marker=markerFor(next);
    // A failed second directory write must not leave a permanent unilateral
    // grant. Replay the last committed state on retry or after eviction.
    await storage.transaction(async tx=>{
      await tx.setAlarm(Math.min(legacyDue,now+30000));
      await tx.put('repair',marker);
    });
    try {await project(next,commit)}
    catch (error) {
      const prev=await storage.get('record')||{...marker,state:'removed'};
      await project(prev);
      await storage.delete('repair');
      throw error;
    }
    await commitRecord(next);
  };
  if (r) {
    // Only the blocking owner can invalidate a block.
    const participants=r.state==='blocked'?[r.from]:users;
    if (participants.some(u=>owners[u].epoch!==r.epochs[u]) ||
        r.state==='requested' && r.updated+requestLife<=now) {
      purge(r);
      await persist(r);
      r=null;
    } else {
      const stale=new Set(status.flatMap(s=>s.dead));
      if (repair || status.some(s=>s.stale) || expiry(r)<=now || r.cards.some(c=>stale.has(c.id))) {
        r.cards=r.cards.filter(c=>!stale.has(c.id) && (c.state==='linked' || c.at+requestLife>now));
        await persist(r);
      } else if (op==='refresh') await schedule(storage,Math.min(legacyDue,expiry(r)));
    }
  } else if (repair) {
    await project({...repair,state:'removed'});
    await commitRecord(null);
  }
  if (op==='refresh') return {ok:true};
  check(op==='contacts' && permit.epoch===owners[uid].epoch,'disabled',409);
  if (action.op==='claim' && (!r || r.state==='blocked')) return {items:[]};
  if (r?.state==='blocked') check(r.from===uid,'not_found',404);
  else check(owners[to].epoch,'not_found',404);
  if (!r && action.op==='request') {
    check(!permit.id,'conflict',409);
    check(owners[to].accepting!==false,'not_found',404);
    r={kind:'thread',contacts_v2:true,users,id:identifier(),from:uid,state:'requested',updated:now,
      epochs:{[uid]:owners[uid].epoch,[to]:owners[to].epoch},cards:[]};
  }
  check(r,'not_found',404);
  if (action.op!=='request' && action.op!=='claim') check(r.id===permit.id,'conflict',409);
  if (action.op==='thread') return thread(r,uid,action);
  const result=mutate(r,uid,action,permit,now);
  if (!result.items || result.items.length) await persist(r,true);
  return result;
}
