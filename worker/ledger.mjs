import {GB,PACKS,PRICE_VERSION,findPack,validMonth} from './pricing.mjs';
import {capacitySchema,expire,totals,usage,reserve,release,saved,openSide} from './capacity.mjs';
import {allowedKeys as keys,digest,identifier,invoiceRef,opaque,orderPayload,paddleRequest,paymentLink,
  problem,readLimited,readObject,readyForPayments,providerReady,requireThat as check,
  transactionId,validateTransaction,verifyPaddle} from './paddle.mjs';

export const reply=(body,status=200)=>Response.json(body,{status,headers:{
  'Cache-Control':'no-store, private','X-Content-Type-Options':'nosniff','Referrer-Policy':'no-referrer'
}});
export const failure=e=>e?.status && /^[a-z_]+$/.test(e.code)?
  reply({error:e.code},e.status):reply({error:'service_unavailable'},503);
const pilot=env=>env.LEDGER.get(env.LEDGER.idFromName('peerfinch-prepaid-v1'));
export const relayOn=env=>!!env.LEDGER && !!env.ROOMS && env.PACK_SERVICE==='enabled';
const epoch=period=>Date.parse(period+'-01T00:00:00Z');
const openStates="('creating','checkout','review','canceling')";
const product='PeerFinch prepaid file relay';
const enc=new TextEncoder();

// This interface is reachable only through a Worker binding. Browser owners,
// enrolled devices, the data path, and Paddle each get distinct operations.
export async function ledger(env,action,uid,body={}) {
  check(env.LEDGER,'billing_unavailable',503);
  const res=await pilot(env).fetch('https://ledger/'+action,{method:'POST',body:JSON.stringify({uid,body})});
  const data=await res.json();
  if(!res.ok)throw problem(res.status,data.error);
  return data;
}
export async function billingAPI(request,env,url) {
  try {
    const action=url.pathname.slice('/api/billing/'.length);
    check(['webhook','received','admin/verify','admin/reconcile','admin/summary'].includes(action),'no_route',404);
    check(request.method==='POST' && !url.search,'invalid_request');
    if(action==='received') {
      check(url.origin===env.ACCOUNT_ORIGIN && !request.headers.has('Cookie') && !request.headers.has('Origin'),'device_only',403);
      if(env.ACCOUNT_LIMIT)check((await env.ACCOUNT_LIMIT.limit({key:'save:'+request.headers.get('CF-Connecting-IP')})).success,'slow_down',429);
      return reply(await ledger(env,'saved',null,readObject(await readLimited(request))));
    }
    check(providerReady(env) && url.origin===env.BILLING_ORIGIN,'billing_disabled',503);
    if(action==='webhook'){
      const raw=await readLimited(request,256*1024);
      const e=await verifyPaddle(raw,request.headers.get('paddle-signature'),env.PADDLE_WEBHOOK_SECRET);
      const type=e.event_type,id=e.event_id;
      check(/^evt_[a-z0-9]{26}$/.test(id||'') && typeof type==='string');
      if(!['transaction.completed','transaction.canceled','adjustment.created','adjustment.updated'].includes(type))
        return reply({accepted:true});
      const adj=type.startsWith('adjustment.');
      const tx=adj?e.data?.transaction_id:e.data?.id;
      const ref=e.data?.custom_data?.peerfinch_order;
      check(transactionId(tx));
      // Discard customer details, receipts, IP addresses and raw request bytes.
      return reply(await ledger(env,'webhook',null,{id,type,tx,
        ref:!adj && invoiceRef(ref)?ref:null,adjustment:adj?e.data?.id:null,
        updated:adj?e.data?.updated_at:null,status:adj?e.data?.status:null}));
    }
    const auth=request.headers.get('Authorization')||'';
    check(!request.headers.has('Cookie') && /^Bearer [a-f0-9]{64}$/.test(auth) &&
      crypto.subtle.timingSafeEqual(enc.encode(auth.slice(7)),enc.encode(env.BILLING_ADMIN)),'access_denied',403);
    return reply(await ledger(env,action,null,readObject(await readLimited(request))));
  } catch(e) {return failure(e)}
}

// Existing deployments retain the class binding. A new object name and new
// tables isolate this ledger completely from the former unused pilot schema.
export class PilotLedger {
  constructor(state,env) {
    this.env=env;
    this.storage=state.storage;
    this.sql=state.storage.sql;
    this.run(`CREATE TABLE IF NOT EXISTS purchase(
      id TEXT PRIMARY KEY, account TEXT NOT NULL, request TEXT NOT NULL, sku TEXT NOT NULL, version TEXT NOT NULL,
      bytes INTEGER NOT NULL, amount INTEGER NOT NULL, state TEXT NOT NULL, tx TEXT UNIQUE,
      created INTEGER NOT NULL, updated INTEGER NOT NULL, paid INTEGER, fee INTEGER, tax INTEGER, earnings INTEGER,
      refunded INTEGER NOT NULL DEFAULT 0, archived INTEGER NOT NULL DEFAULT 0, revision INTEGER NOT NULL DEFAULT 0,
      UNIQUE(account,request));
    CREATE INDEX IF NOT EXISTS purchase_owner ON purchase(account,state,created);
    CREATE UNIQUE INDEX IF NOT EXISTS one_checkout ON purchase(account) WHERE state IN `+openStates+`;
    CREATE TABLE IF NOT EXISTS provider_event(id TEXT PRIMARY KEY,received INTEGER NOT NULL);
    CREATE TABLE IF NOT EXISTS permit_usage(id TEXT PRIMARY KEY,account TEXT NOT NULL,spent INTEGER NOT NULL);`);
    capacitySchema(this);
  }
  run(sql,...args){return this.sql.exec(sql,...args)}
  all(sql,...args){return this.run(sql,...args).toArray()}
  one(sql,...args){return this.all(sql,...args)[0]}
  tx(fn){return this.storage.transactionSync(fn)}
  status(uid,permits) {
    const purchases=this.all(`SELECT id,sku,bytes,amount,refunded,state,created,paid FROM purchase
      WHERE account=? ORDER BY created DESC LIMIT 40`,uid);
    const activity=this.all(`SELECT id,bytes,state,created,updated,expires FROM relay_hold
      WHERE account=? ORDER BY updated DESC LIMIT 60`,uid);
    return {model:'prepaid',currency:'USD',availableForSale:readyForPayments(this.env),service:relayOn(this.env),
      packs:PACKS, ...totals(this,uid),purchases,activity,
      permits:permits.map(p=>({...p,usedOrHeld:usage(this,uid,p.id),consumed:!!p.once && !!this.one('SELECT 1 FROM permit_usage WHERE id=? AND account=?',p.id,uid)}))};
  }
  async verify() {
    const env=this.env;
    const p=await paddleRequest(env,'/products/'+env.PADDLE_PRODUCT_ID);
    check(p.id===env.PADDLE_PRODUCT_ID && p.status==='active' && p.name===product,'product_not_ready',409);
    return {provider:'Paddle',liveProduct:true,sales:readyForPayments(env),charged:false};
  }
  async purchase(uid,body){
    const {sku,version,amount,request}=body;
    check(keys(body,['sku','amount','version','request']) && invoiceRef(request),'invalid_order');
    check(readyForPayments(this.env),'sales_closed',503);
    const pack=findPack(sku);
    check(pack && amount===pack.amount && version===PRICE_VERSION,'price_changed',409);
    const row=this.tx(()=>{
      const old=this.one('SELECT * FROM purchase WHERE account=? AND request=?',uid,request);
      if(old){
        check(old.sku===sku && old.amount===amount && old.version===version,'order_conflict',409);
        return old;
      }
      check(!this.one('SELECT id FROM purchase WHERE account=? AND state IN '+openStates,uid),'order_pending',409);
      const now=Date.now();
      check(this.one("SELECT count(*) AS n FROM purchase WHERE account=? AND created>?",uid,now-3600000).n<12,'slow_down',429);
      const id=identifier();
      this.run(`INSERT INTO purchase(id,account,request,sku,version,bytes,amount,state,created,updated)
        VALUES(?,?,?,?,?,?,?,'creating',?,?)`,id,uid,request,sku,version,pack.bytes,amount,now,now);
      return {id,sku,version,bytes:pack.bytes,amount,fresh:true};
    });
    if(!row.fresh)return this.link(uid,row.id);
    await this.storage.sync();
    let posted=false;
    try {
      await this.verify();
      const input=orderPayload(row,this.env);
      // Persist the request key BEFORE the only POST. An ambiguous outage
      // must be reconciled, never retried as a new transaction.
      posted=true;
      const remote=await paddleRequest(this.env,'/transactions',input);
      const tx=validateTransaction(remote,row,this.env);
      check(['draft','ready'].includes(remote.status)&&remote.checkout?.url===paymentLink(this.env,tx),'unexpected_checkout',409);
      this.run("UPDATE purchase SET state='checkout',tx=?,updated=? WHERE id=? AND state='creating' AND tx IS NULL",tx,Date.now(),row.id);
      return this.link(uid,row.id);
    } catch {
      this.run("UPDATE purchase SET state=?,updated=? WHERE id=? AND state='creating'",posted?'review':'canceled',Date.now(),row.id);
      throw problem(502,posted?'reconcile_before_retry':'product_not_ready');
    }
  }
  link(uid,id) {
    check(invoiceRef(id));
    const row=this.one('SELECT * FROM purchase WHERE account=? AND id=?',uid,id);
    check(row,'order_not_found',404);
    check(row.state==='checkout' && readyForPayments(this.env),'order_pending',409);
    return {url:paymentLink(this.env,row.tx),id,amount:row.amount,bytes:row.bytes};
  }
  checkout(uid,body) {
    check(keys(body,['tx']) && transactionId(body.tx));
    const row=this.one('SELECT id,state,amount,bytes FROM purchase WHERE tx=? AND account=?',body.tx,uid);
    check(row,'order_not_found',404);
    check(row.state!=='checkout'||readyForPayments(this.env),'sales_closed',503);
    return {...row,currency:'USD',...(row.state==='checkout'?{clientToken:this.env.PADDLE_CLIENT_TOKEN}:{})};
  }
  async cancel(uid,body) {
    check(keys(body,['id']) && invoiceRef(body.id));
    const row=this.one("SELECT * FROM purchase WHERE account=? AND id=? AND state='checkout'",uid,body.id);
    check(row && transactionId(row.tx),'order_pending',409);
    this.run("UPDATE purchase SET state='canceling',revision=revision+1 WHERE id=?",row.id);
    // Verify with a fresh GET, including when the cancellation raced a capture.
    try{await paddleRequest(this.env,'/transactions/'+row.tx,{status:'canceled'})}catch{}
    return this.reconcile(row.id,row.tx);
  }
  async reconcile(id,tx,event) {
    check(invoiceRef(id) && transactionId(tx));
    const row=this.one('SELECT * FROM purchase WHERE id=?',id);
    check(row && row.amount>0 && (!row.tx || row.tx===tx),'unmatched_order',409);
    const remote=await paddleRequest(this.env,'/transactions/'+tx);
    check(remote.id===tx,'transaction_mismatch',409);
    validateTransaction(remote,row,this.env);
    const updated=Date.now();
    return this.tx(()=>{
      const cur=this.one('SELECT * FROM purchase WHERE id=?',id);
      check(cur && (!cur.tx || cur.tx===tx) && cur.revision===row.revision,'recheck_required',503);
      const setState=state=>{
        this.run('UPDATE purchase SET state=?,tx=?,updated=?,revision=revision+1 WHERE id=?',state,tx,updated,id);
        return {state};
      };
      if(remote.status==='completed'){
        const t=remote.details.totals;
        const minor=v=>typeof v==='string' && /^\d{1,9}$/.test(v)?Number(v):null;
        const paid=Date.parse(remote.payments.find(p=>p.status==='captured').captured_at);
        check(Number.isSafeInteger(paid),'invalid_payment_time',409);
        const changes=remote.adjustments??[];
        check(Array.isArray(changes),'invalid_adjustments',409);
        if(event?.adjustment)check(changes.some(a=>a.id===event.adjustment &&
          (a.status===event.status || Date.parse(a.updated_at)>Date.parse(event.updated))),'adjustment_pending',503);
        const adjusted=minor(remote.details.adjusted_totals?.grand_total);
        const disputed=changes.some(a=>a.action==='chargeback' && a.status==='approved') &&
          !changes.some(a=>a.action==='chargeback_reverse' && a.status==='approved');
        const uncertain=changes.some(a=>!['approved','rejected','canceled'].includes(a.status)) ||
          (changes.some(a=>a.status==='approved') && adjusted===null) ||
          (adjusted!==null && adjusted>row.amount);
        const refunded=adjusted===null?0:Math.max(0,row.amount-adjusted);
        const state=disputed?'disputed':uncertain?'adjustment_review':
          refunded===row.amount?'refunded':'paid';
        // A delayed completion must never re-credit a reversed or refunded pack.
        if(cur.refunded>refunded || (cur.state==='disputed' && !disputed &&
          !changes.some(a=>a.action==='chargeback_reverse'&&a.status==='approved')))
          return {state:cur.state};
        this.run('UPDATE purchase SET paid=?,fee=?,tax=?,earnings=?,refunded=? WHERE id=?',
          paid,minor(t.fee),minor(t.tax),minor(t.earnings),refunded,id);
        return setState(state);
      }
      check(!event || event.type!=='transaction.completed','provider_not_final',503);
      if(cur.paid!==null || cur.state==='canceled')return {state:cur.state};
      if(remote.status==='canceled')return setState('canceled');
      check(!event || event.type!=='transaction.canceled','provider_not_final',503);
      if(['ready','draft'].includes(remote.status) && remote.checkout?.url===paymentLink(this.env,tx))return setState('checkout');
      throw problem(409,'payment_pending');
    });
  }
  async webhook(e) {
    if(this.one('SELECT 1 FROM provider_event WHERE id=?',e.id))return {accepted:true};
    const row=this.one('SELECT * FROM purchase WHERE tx=? OR id=?',e.tx,e.ref);
    if(!row)return {accepted:true};
    check((!row.tx || row.tx===e.tx) && (e.adjustment || row.id===e.ref),'transaction_mismatch',409);
    if(e.type.startsWith('adjustment.')){
      check(/^adj_[a-z0-9]{26}$/.test(e.adjustment||'') && Number.isSafeInteger(Date.parse(e.updated)),'invalid_adjustment');
      // Freeze only the affected lot while a pending refund is verified.
      this.run("UPDATE purchase SET state='adjustment_review',revision=revision+1 WHERE id=? AND state='paid'",row.id);
    }
    await this.reconcile(row.id,e.tx,e);
    this.run('INSERT OR IGNORE INTO provider_event VALUES(?,?)',e.id,Date.now());
    return {accepted:true};
  }
  summary({period}){
    check(validMonth(period));
    const start=epoch(period),end=new Date(start);
    end.setUTCMonth(end.getUTCMonth()+1);
    // Read-only reporting. This endpoint never creates an order or a user bill.
    return {period,orders:this.all(`SELECT id,sku,state,amount,refunded,fee,tax,earnings,paid FROM purchase
        WHERE paid>=? AND paid<? AND amount>0 ORDER BY paid`,start,end.getTime()),
      deliveries:this.all(`SELECT state,COUNT(*) AS count,SUM(bytes) AS bytes FROM relay_hold
        WHERE updated>=? AND updated<? GROUP BY state`,start,end.getTime())};
  }
  async handle(action,uid,body) {
    const now=Date.now();
    check(!uid || invoiceRef(uid));
    // Optional, one owner-only service entitlement. No monetary credit, no
    // payment state or synthetic receipt. Off unless a private hash is bound.
    if(action==='include'){
      const expected=this.env.PACK_INVITATION_HASH;
      check(relayOn(this.env) && opaque(expected) && invoiceRef(uid) &&
        keys(body,['code']) && opaque(body.code),'unavailable',404);
      const hash=await digest(body.code);
      check(crypto.subtle.timingSafeEqual(enc.encode(hash),enc.encode(expected)),'invalid_invite',403);
      return this.tx(()=>{
        const used=this.one("SELECT account FROM purchase WHERE sku='included-1' AND request=?",hash);
        if(used){check(used.account===uid,'claimed',409);return {included:GB}}
        this.run(`INSERT INTO purchase(id,account,request,sku,version,bytes,amount,state,created,updated,paid)
          VALUES(?,?,?,'included-1','included-1',?,0,'included',?,?,NULL)`,identifier(),uid,hash,GB,now,now);
        return {included:GB};
      });
    }
    if(action==='buy')return this.purchase(uid,body);
    if(action==='link'){check(keys(body,['id']));return this.link(uid,body.id)}
    if(action==='checkout')return this.checkout(uid,body);
    if(action==='cancel')return this.cancel(uid,body);
    if(action==='check'){
      check(keys(body,['id']) && invoiceRef(body.id));
      const row=this.one('SELECT tx,updated,state FROM purchase WHERE id=? AND account=?',body.id,uid);
      check(row && transactionId(row.tx),'order_not_found',404);
      if(row.updated+5000>now)return {state:row.state};
      this.run('UPDATE purchase SET updated=? WHERE id=?',now,body.id);
      return this.reconcile(body.id,row.tx);
    }
    if(action==='webhook')return this.webhook(body);
    if(action==='admin/verify'){check(keys(body,[]));return this.verify()}
    if(action==='admin/reconcile'){check(keys(body,['id','tx']));return this.reconcile(body.id,body.tx)}
    if(action==='admin/summary'){check(keys(body,['period']));return this.summary(body)}
    if(action==='saved')return saved(this,body);
    if(action==='reserve'){
      check(relayOn(this.env),'relay_unavailable',503);
      return reserve(this,uid,body,now);
    }
    if(action==='release'){
      check(keys(body,['id','ref']) && invoiceRef(body.id) && opaque(body.ref));
      const row=this.one("SELECT id,state,sender_token,receiver_token FROM relay_hold WHERE account=? AND id=? AND ref=?",uid,body.id,body.ref);
      if(row?.state==='held' && (!row.sender_token || !row.receiver_token)){
        // Close any live pipe before making its capacity reusable. A racing
        // signed receipt may win. release() never reverses a completed save.
        const room=this.env.ROOMS.get(this.env.ROOMS.idFromName('prepaid:'+row.id));
        const response=await room.fetch('https://internal/pack/stop',{method:'POST'});
        check(response.ok,'relay_unavailable',503);
      }
    }
    return this.tx(()=>{
      expire(this,now);
      if(action==='open'){
        check(relayOn(this.env),'relay_unavailable',503);
        return openSide(this,body,now);
      }
      if(action==='release')return release(this,uid,body,now);
      if(action==='view')return this.status(uid,body.permits||[]);
      if(action==='delete'){
        check(!this.one("SELECT 1 FROM purchase WHERE account=? AND state IN "+openStates,uid) &&
          !totals(this,uid).held,'pending_activity',409);
        this.run("UPDATE relay_hold SET recipient='' WHERE account=?",uid);
        this.run("DELETE FROM attempts WHERE account=?",uid);
        this.run("DELETE FROM permit_usage WHERE account=?",uid);
        return {ok:true};
      }
      throw problem(404,'no_route');
    });
  }
  async fetch(request) {
    try {
      const action=new URL(request.url).pathname.slice(1);
      const {uid,body}=await request.json();
      return reply(await this.handle(action,uid,body));
    }catch(e){return failure(e)}
  }
}
