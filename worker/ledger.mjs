import {admits,cents,ceiling,month,validMonth,MAX_FILE,MAX_CUSTOMERS,settle} from './pricing.mjs';
import {
  allowedKeys as keys, digest,identifier,invoiceRef,opaque,orderPayload,paddleRequest,
  paymentLink,problem,readLimited,readObject,readyForPayments,requireThat as check,
  transactionId,validateTransaction,verifyPaddle
} from './paddle.mjs';

export const reply = (data,status=200)=>Response.json(data,{status,headers:{
  'Content-Type':'application/json','Cache-Control':'no-store','X-Content-Type-Options':'nosniff',
  'Referrer-Policy':'no-referrer'
}});
export const failure = err=>err?.status && err?.code && /^[a-z_]+$/.test(err.code)
  ? reply({error:err.code},err.status) : reply({error:'service_unavailable'},503);
export const pilot = env => env.LEDGER.get(env.LEDGER.idFromName('peerfinch-private-v1'));
const DAY=86_400_000;
const RESERVATION_LIFE=48*60*60*1000;
const LEASE_LIFE=900_000;
const prod = b=>b && readyForPayments(b);
const activeStates="('due','creating','checkout','review','disputed','adjustment_review','canceled')";
const epoch = period => new Date(period+'-01T00:00:00Z').getTime();
const endOf = p=>{ const d=new Date(epoch(p));d.setUTCMonth(d.getUTCMonth()+1);return d.getTime(); };

function secret(request) {
  const auth=request.headers.get('authorization') || '';
  check(/^Bearer [0-9a-f]{64}$/.test(auth),'authentication_required',401);
  return auth.slice(7);
}
function sameSecret(request,key) {
  const got=secret(request);
  const enc=new TextEncoder();
  check(opaque(key) && crypto.subtle.timingSafeEqual(enc.encode(got),enc.encode(key)),'access_denied',403);
}
export async function billingAPI(request,env,url) {
  try {
    const action=url.pathname.slice('/api/billing/'.length);
    // No externally addressable RPC for creating leases or force-setting payment state.
    check(['webhook','owner/connect','owner/grant','owner/pause','owner/status','owner/pay',
      'device/reserve','device/received','device/release','admin/enroll','admin/suspend','admin/close',
      'admin/summary','admin/reconcile','admin/verify','checkout'].includes(action),'no_route',404);
    check(request.method==='POST' && !url.search,'invalid_request');
    check(prod(env) && url.origin===env.BILLING_ORIGIN,'billing_disabled',503);
    if (action==='webhook') {
      const raw=await readLimited(request,256*1024);
      const event=await verifyPaddle(raw,request.headers.get('paddle-signature'),env.PADDLE_WEBHOOK_SECRET);
      const id=event.event_id;
      const type=event.event_type;
      check(/^evt_[a-z0-9]{26}$/.test(id || '') && typeof type==='string');
      if (!['transaction.completed','transaction.canceled','adjustment.created','adjustment.updated'].includes(type))
        return reply({accepted:true});
      const adjustment=type.startsWith('adjustment.');
      const tx=adjustment?event.data?.transaction_id:event.data?.id;
      check(transactionId(tx));
      // Forward only non-content IDs and adjustment metadata to durable storage.
      return pilot(env).fetch('https://ledger/webhook',{method:'POST',body:JSON.stringify({
        id,type,tx,ref:!adjustment && invoiceRef(event.data?.custom_data?.peerfinch_invoice)
          ?event.data.custom_data.peerfinch_invoice:null,
        adjustment:adjustment?event.data?.id:null,action:adjustment?event.data?.action:null,
        status:adjustment?event.data?.status:null,updated:adjustment?event.data?.updated_at:null
      })});
    }
    if (request.headers.has('Origin')) check(request.headers.get('Origin')===url.origin,'origin_denied',403);
    const admin=action.startsWith('admin/');
    if (admin) sameSecret(request,env.BILLING_ADMIN);
    const auth=admin || action==='checkout' ? null : await digest(secret(request));
    const body=readObject(await readLimited(request));
    return pilot(env).fetch('https://ledger/'+action,{method:'POST',body:JSON.stringify({auth,body})});
  } catch(err) {return failure(err);}
}

// A single SQLite-backed Durable Object serializes the small, invite-only pilot.
// Sync storage transactions provide the quota check + reservation boundary.
// External network calls happen only after a durable state transition.
export class PilotLedger {
  constructor(state,env) {
    this.env=env;
    this.storage=state.storage;
    this.sql=state.storage.sql;
    this.sql.exec(`CREATE TABLE IF NOT EXISTS account(
      id TEXT PRIMARY KEY, owner TEXT UNIQUE NOT NULL, device TEXT UNIQUE,
      budget INTEGER NOT NULL DEFAULT 0, rate INTEGER NOT NULL DEFAULT 0, active INTEGER NOT NULL DEFAULT 1);
    CREATE TABLE IF NOT EXISTS allowance(
      sender TEXT NOT NULL, recipient TEXT NOT NULL, per_send INTEGER NOT NULL,
      PRIMARY KEY(sender,recipient));
    CREATE TABLE IF NOT EXISTS lease(
      id TEXT PRIMARY KEY, a TEXT NOT NULL,b TEXT NOT NULL,created INTEGER NOT NULL);
    CREATE INDEX IF NOT EXISTS lease_by_time ON lease(created);
    CREATE TABLE IF NOT EXISTS delivery(
      ref TEXT PRIMARY KEY, sender TEXT NOT NULL, recipient TEXT NOT NULL,
      bytes INTEGER NOT NULL, period TEXT NOT NULL, rate INTEGER NOT NULL,
      state TEXT NOT NULL, expires INTEGER NOT NULL, updated INTEGER NOT NULL);
    CREATE INDEX IF NOT EXISTS usage_by_month ON delivery(period,sender,state);
    CREATE TABLE IF NOT EXISTS settled_ref(ref TEXT PRIMARY KEY);
    CREATE TABLE IF NOT EXISTS invoice(
      id TEXT PRIMARY KEY, account TEXT NOT NULL, period TEXT NOT NULL, bytes INTEGER NOT NULL,
      cap INTEGER NOT NULL, amount INTEGER NOT NULL, state TEXT NOT NULL, tx TEXT UNIQUE,
      created INTEGER NOT NULL, paid INTEGER, fee INTEGER, tax INTEGER, earnings INTEGER,
      UNIQUE(account,period));
    CREATE TABLE IF NOT EXISTS closed(
      period TEXT PRIMARY KEY, cost INTEGER NOT NULL, fee_bps INTEGER NOT NULL, fixed INTEGER NOT NULL,
      gross INTEGER NOT NULL, created INTEGER NOT NULL);
    CREATE TABLE IF NOT EXISTS provider_event(id TEXT PRIMARY KEY, received INTEGER NOT NULL);
    CREATE TABLE IF NOT EXISTS adjustment(id TEXT PRIMARY KEY, tx TEXT NOT NULL, action TEXT NOT NULL, status TEXT NOT NULL, updated INTEGER NOT NULL);
    `);
  }
  run(query,...args) {return this.sql.exec(query,...args);}
  all(query,...args) {return this.run(query,...args).toArray();}
  one(query,...args) {return this.all(query,...args)[0];}
  tx(f){return this.storage.transactionSync(f);}
  expire(now) {
    this.run("UPDATE delivery SET state='expired' WHERE state='reserved' AND expires<=?",now);
    this.run('DELETE FROM lease WHERE created<?',now-DAY*2);
    this.run("DELETE FROM delivery WHERE state IN ('expired','released') AND updated<?",now-DAY*60);
    // Retain only a random delivery reference to prevent an old receipt from
    // becoming a new charge after the contact-level usage record is purged.
    this.run("INSERT OR IGNORE INTO settled_ref SELECT ref FROM delivery WHERE state='confirmed' AND updated<? AND period IN (SELECT period FROM closed)",now-DAY*120);
    this.run("DELETE FROM delivery WHERE state='confirmed' AND updated<? AND period IN (SELECT period FROM closed)",now-DAY*120);
    this.run('DELETE FROM provider_event WHERE received<?',now-DAY*45);
  }
  customer(hash,owner=false) {
    check(opaque(hash),'not_enrolled',403);
    const a=this.one('SELECT * FROM account WHERE '+(owner?'owner':'device')+'=?',hash);
    check(a,'not_enrolled',403);
    // A suspended owner can always review and settle an existing statement.
    if (!owner) check(a.active,'account_suspended',403);
    return a;
  }
  totals(id,period) {
    const lines=this.all("SELECT state,rate, SUM(bytes) AS size FROM delivery WHERE period=? AND sender=? AND state IN ('reserved','confirmed') GROUP BY state,rate",period,id);
    const rates = new Set(lines.map(r=>r.rate));
    check(rates.size<=1,'rate_mismatch',409);
    return {confirmed:lines.find(l=>l.state==='confirmed')?.size||0,
      reserved:lines.find(l=>l.state==='reserved')?.size||0,rate:lines[0]?.rate||0};
  }
  outstanding(id,now) {
    return !!this.one('SELECT id FROM invoice WHERE account=? AND state IN '+activeStates+' LIMIT 1',id) ||
      !!this.one("SELECT 1 FROM delivery WHERE sender=? AND period<? AND state IN ('confirmed','reserved') AND period NOT IN (SELECT period FROM closed) LIMIT 1",id,month(now));
  }
  grant(a,other) {
    return this.one('SELECT per_send FROM allowance WHERE sender=? AND recipient=?',a.id,other.id)?.per_send || 0;
  }
  rate(){return Number(this.env.RELAY_CENTS_PER_GB);}
  maySend(a,b,now) {
    if (!a.budget || !this.grant(a,b) || a.rate!==this.rate()) return false;
    // A full hold must still be resumable. Even with no new spending room,
    // the pair can finish an existing transfer or recover a lost receipt.
    if(this.one("SELECT 1 FROM delivery WHERE sender=? AND recipient=? AND (state='reserved' OR (state='confirmed' AND updated>?)) LIMIT 1",a.id,b.id,now-RESERVATION_LIFE))return true;
    if(this.outstanding(a.id,now))return false;
    const usage=this.totals(a.id,month(now));
    return (!usage.rate || usage.rate===a.rate) && admits(usage.confirmed+usage.reserved+1,a.rate,a.budget);
  }
  lease(data,now) {
    const {left,right}=data;
    check(left && right && opaque(left.auth) && opaque(right.auth),'device_required',403);
    const a=this.customer(left.auth), b=this.customer(right.auth);
    check(a.id!==b.id && left.peer===b.id && right.peer===a.id,'contact_mismatch',403);
    check(this.maySend(a,b,now) || this.maySend(b,a,now),'relay_not_authorized',403);
    const recent=this.one('SELECT COUNT(*) AS n FROM lease WHERE created>? AND (a IN (?,?) OR b IN (?,?))',
      now-3600000,a.id,b.id,a.id,b.id);
    check(recent.n<12,'lease_limit',429);
    const global=this.one('SELECT COUNT(*) AS n FROM lease WHERE created>?',now-DAY);
    check(global.n<Number(this.env.RELAY_LEASES_PER_DAY||100),'daily_limit',429);
    const id=identifier();
    this.run('INSERT INTO lease VALUES(?,?,?,?)',id,a.id,b.id,now);
    return {lease:id,rate:this.rate()};
  }
  device(action,a,data,now) {
    const {lease,ref,bytes}=data;
    check(keys(data,['lease','ref','bytes']) && invoiceRef(lease) && opaque(ref) &&
      Number.isSafeInteger(bytes) && bytes>0 && bytes<=MAX_FILE);
    const pair=this.one('SELECT * FROM lease WHERE id=? AND (a=? OR b=?)',lease,a.id,a.id);
    check(pair,'lease_invalid',403);
    const other=pair.a===a.id?pair.b:pair.a;
    const sending=action!=='received';
    const [sender,recipient]=sending?[a.id,other]:[other,a.id];
    const prev=this.one('SELECT * FROM delivery WHERE ref=?',ref);
    if(!prev)check(!this.one('SELECT 1 FROM settled_ref WHERE ref=?',ref),'already_settled',409);
    if(prev) check(prev.sender===sender && prev.recipient===recipient && prev.bytes===bytes,'delivery_mismatch',409);
    if(action==='received') {
      check(prev,'missing_reservation',409);
      if(prev.state==='confirmed')return {state:'confirmed'};
      check(prev.state==='reserved' && now<prev.expires &&
        !this.one('SELECT period FROM closed WHERE period=?',prev.period),'reservation_expired',409);
      this.run("UPDATE delivery SET state='confirmed',updated=? WHERE ref=?",now,ref);
      return {state:'confirmed'};
    }
    if(action==='release') {
      if(prev?.state==='reserved')this.run("UPDATE delivery SET state='released',updated=? WHERE ref=?",now,ref);
      return {state:prev?.state==='confirmed'?'confirmed':'released'};
    }
    check(pair.created+LEASE_LIFE>now,'lease_expired',409);
    const b=this.one('SELECT * FROM account WHERE id=? AND active=1',recipient);
    check(b,'contact_unavailable',403);
    check(a.budget && a.rate===this.rate() &&
      admits(bytes,a.rate,this.grant(a,b)),'budget_required',403);
    if(prev?.state==='confirmed') return {state:'confirmed'};
    if(prev?.state==='reserved') return {state:'reserved',period:prev.period,rate:prev.rate};
    check(!this.outstanding(a.id,now),'budget_required',403);
    const period=month(now),usage=this.totals(sender,period);
    check(!usage.rate || usage.rate===a.rate,'rate_changed',409);
    check(admits(usage.confirmed+usage.reserved+bytes,a.rate,a.budget),'budget_exceeded',403);
    const limit=this.one("SELECT COUNT(*) AS n FROM delivery WHERE sender=? AND period=? AND state IN ('reserved','confirmed')",sender,period);
    check(limit.n<2000,'delivery_limit',429);
    this.run(`INSERT INTO delivery VALUES(?,?,?,?,?,?,'reserved',?,?)
      ON CONFLICT(ref) DO UPDATE SET state='reserved',period=excluded.period,rate=excluded.rate,expires=excluded.expires,updated=excluded.updated`,
      ref,sender,recipient,bytes,period,a.rate,now+RESERVATION_LIFE,now);
    return {state:'reserved',period,rate:a.rate};
  }
  status(a,now) {
    const period=month(now), usage=this.totals(a.id,period);
    const invoices=this.all('SELECT id,period,bytes,cap,amount,state,paid FROM invoice WHERE account=? ORDER BY period DESC LIMIT 24',a.id);
    return {currency:'USD',account:a.id,active:!!a.active,period,budget:a.budget,rate:a.rate,
      publishedRate:this.rate(),confirmedBytes:usage.confirmed,heldBytes:usage.reserved,
      ceilingCents:ceiling(usage.confirmed+usage.reserved,usage.rate||this.rate()),
      grants:this.all('SELECT recipient,per_send FROM allowance WHERE sender=?',a.id),invoices};
  }
  owner(action,a,data,now) {
    if(action==='status') {check(keys(data,[]));return this.status(a,now);}
    if(action==='pause') {
      check(keys(data,[]));
      this.run('DELETE FROM allowance WHERE sender=?',a.id);
      this.run('UPDATE account SET budget=0 WHERE id=?',a.id);
    } else if(action==='connect') {
      check(keys(data,['id','device']) && data.id===a.id && opaque(data.device) && data.device!==a.owner && a.active,'wrong_device',403);
      // Connecting/replacing a device invalidates existing grants.
      this.run('UPDATE account SET device=?,budget=0 WHERE id=?',data.device,a.id);
      this.run('DELETE FROM allowance WHERE sender=?',a.id);
    } else if(action==='grant') {
      const {recipient,budget,perSend,rate}=data;
      check(keys(data,['recipient','budget','perSend','rate']) && opaque(recipient) && recipient!==a.id &&
        cents(budget) && budget>0 && cents(perSend,budget) && perSend>0 && a.active && a.device);
      check(rate===this.rate(),'rate_not_accepted',409);
      check(this.one('SELECT id FROM account WHERE id=? AND active=1',recipient),'contact_unavailable',403);
      const used=this.totals(a.id,month(now));
      check((!used.rate || used.rate===rate) && (!used.confirmed && !used.reserved ||
        admits(used.confirmed+used.reserved,rate,budget)),'existing_usage',409);
      this.run('UPDATE account SET budget=?,rate=? WHERE id=?',budget,rate,a.id);
      this.run('UPDATE allowance SET per_send=MIN(per_send,?) WHERE sender=?',budget,a.id);
      this.run(`INSERT INTO allowance VALUES(?,?,?) ON CONFLICT(sender,recipient) DO UPDATE SET per_send=excluded.per_send`,a.id,recipient,perSend);
    } else throw problem(400,'invalid_action');
    return this.status(this.customer(a.owner,true),now);
  }

  usage(period) {
    const usage=this.all("SELECT sender AS account,SUM(bytes) AS bytes,rate FROM delivery WHERE state='confirmed' AND period=? GROUP BY sender,rate",period);
    return usage;
  }
  admin(action,body,now) {
    if (action==='enroll') {
      check(keys(body,['id','owner']) && opaque(body.id) && opaque(body.owner) && body.id!==body.owner);
      check(!this.one('SELECT id FROM account WHERE id=? OR owner=?',body.id,body.owner),'already_enrolled',409);
      check(this.one('SELECT COUNT(*) AS n FROM account').n<MAX_CUSTOMERS,'pilot_full',409);
      this.run('INSERT INTO account(id,owner) VALUES(?,?)',body.id,body.owner);
      return {enrolled:body.id};
    }
    if (action==='suspend') {
      check(keys(body,['id']) && opaque(body.id));
      this.run('UPDATE account SET active=0,budget=0,device=NULL WHERE id=?',body.id);
      this.run('DELETE FROM allowance WHERE sender=? OR recipient=?',body.id,body.id);
      return {suspended:body.id};
    }
    const {period}=body;
    check(validMonth(period));
    const pending=this.one("SELECT COUNT(*) AS n FROM delivery WHERE period=? AND state='reserved'",period).n;
    const closed=this.one('SELECT * FROM closed WHERE period=?',period);
    if (action==='summary') {
      check(keys(body,['period']));
      const usage=this.usage(period);
      return {period,pending,closed:closed||null,customers:usage.length,bytes:usage.reduce((n,r)=>n+r.bytes,0),
        invoices:this.all('SELECT id,bytes,cap,amount,state,tx,paid,fee,tax,earnings FROM invoice WHERE period=? ORDER BY created,id',period)};
    }
    check(action==='close' && keys(body,['period','cost','feeBps','fixed','confirm']) &&
      body.confirm==='CLOSE '+period && endOf(period)<=now,'period_open_or_unconfirmed',409);
    check(!closed,'already_closed',409);
    check(!pending,'deliveries_in_flight',409);
    const {cost,feeBps,fixed}=body;
    check(cents(cost,1000000000) && cents(feeBps,9999) && cents(fixed,1000));
    const result=settle(this.usage(period),cost,feeBps,fixed);
    this.run('INSERT INTO closed VALUES(?,?,?,?,?,?)',period,cost,feeBps,fixed,result.gross,now);
    for(const row of result.rows) {
      this.run(`INSERT INTO invoice(id,account,period,bytes,cap,amount,state,created)
        VALUES(?,?,?,?,?,?,?,?)`,identifier(),row.account,period,row.bytes,row.cap,row.amount,row.amount?'due':'waived',now);
    }
    const {rows,...report}=result;
    return {period,...report,invoices:rows.length};
  }
  async pay(owner,body) {
    check(keys(body,['id']) && invoiceRef(body.id));
    const row=this.one('SELECT * FROM invoice WHERE id=? AND account=?',body.id,owner.id);
    check(row,'invoice_not_found',404);
    if(row.state==='checkout')return {url:paymentLink(this.env,row.tx),id:row.id,amount:row.amount};
    check(row.state==='due' && !row.tx && row.amount>0,'invoice_not_payable',409);
    // Paddle has no create-idempotency key. Commit before POST. A timeout or
    // crash leaves this invoice locked for a read-only provider reconciliation.
    this.run("UPDATE invoice SET state='creating' WHERE id=? AND state='due'",row.id);
    await this.storage.sync();
    try {
      const data=await paddleRequest(this.env,'/transactions',orderPayload(row,this.env));
      const id=validateTransaction(data,row,this.env);
      check(['draft','ready'].includes(data.status) && data.checkout?.url===paymentLink(this.env,id),'unexpected_checkout',409);
      this.run("UPDATE invoice SET tx=?,state='checkout' WHERE id=? AND state='creating' AND tx IS NULL",id,row.id);
      const active=this.one('SELECT * FROM invoice WHERE id=?',row.id);
      check(active.state==='checkout' && active.tx===id,'payment_under_review',409);
      return {url:paymentLink(this.env,id),id:row.id,amount:row.amount};
    } catch {
      this.run("UPDATE invoice SET state='review' WHERE id=? AND state='creating'",row.id);
      throw problem(502,'reconcile_before_retry');
    }
  }
  checkout(body) {
    check(keys(body,['tx']) && transactionId(body.tx));
    const row=this.one('SELECT state,amount,period FROM invoice WHERE tx=?',body.tx);
    check(row,'checkout_not_found',404);
    return {...row,currency:'USD',...(row.state==='checkout'?{clientToken:this.env.PADDLE_CLIENT_TOKEN}:{})};
  }
  async reconcile(ref,tx) {
    check(invoiceRef(ref) && transactionId(tx));
    const row=this.one('SELECT * FROM invoice WHERE id=?',ref);
    check(row && (!row.tx || row.tx===tx) && !['due','waived'].includes(row.state),'unmatched_invoice',409);
    const remote=await paddleRequest(this.env,'/transactions/'+tx);
    check(remote.id===tx,'transaction_mismatch',409);
    validateTransaction(remote,row,this.env);
    return this.tx(()=>{
      const current=this.one('SELECT * FROM invoice WHERE id=?',ref);
      check(!current.tx || current.tx===tx,'payment_already_bound',409);
      if(['refunded','disputed','adjustment_review'].includes(current.state)) return {state:current.state};
      if(remote.status==='completed') {
        const t=remote.details.totals;
        const minor=v=>/^\d{1,9}$/.test(v||'')?Number(v):null;
        const paid=Date.parse(remote.payments.find(p=>p.status==='captured').captured_at);
        check(Number.isSafeInteger(paid),'invalid_payment_time',409);
        // Never "re-pay" an adjusted or credited transaction on a delayed event.
        const state=remote.details.adjusted_totals?.grand_total && remote.details.adjusted_totals.grand_total!==String(row.amount)
          ?'adjustment_review':'paid';
        this.run('UPDATE invoice SET state=?,tx=?,paid=?,fee=?,tax=?,earnings=? WHERE id=?',
          state,tx,paid,minor(t.fee),minor(t.tax),minor(t.earnings),ref);
        return {state};
      }
      if(current.state==='paid')return {state:'paid'};
      if(remote.status==='canceled') {
        this.run("UPDATE invoice SET state='canceled',tx=? WHERE id=?",tx,ref);
        return {state:'canceled'};
      }
      if(['ready','draft'].includes(remote.status) && remote.checkout?.url===paymentLink(this.env,tx)) {
        this.run("UPDATE invoice SET state='checkout',tx=? WHERE id=? AND state IN ('review','creating')",tx,ref);
        return {state:'checkout'};
      }
      throw problem(409,'payment_pending');
    });
  }
  async webhook(e,now) {
    if(this.one('SELECT id FROM provider_event WHERE id=?',e.id))return {accepted:true};
    const row=this.one('SELECT * FROM invoice WHERE tx=? OR id=?',e.tx,e.ref);
    if(!row)return {accepted:true}; // An unrelated product on the same merchant account.
    check(!row.tx || row.tx===e.tx,'transaction_mismatch',409);
    if(e.type.startsWith('adjustment.')) {
      check(/^adj_[a-z0-9]{26}$/.test(e.adjustment||'') && /^[a-z_]{2,50}$/.test(e.action||'') &&
        /^[a-z_]{2,50}$/.test(e.status||'') && Number.isSafeInteger(Date.parse(e.updated)));
      this.tx(()=>{
        const updated=Date.parse(e.updated);
        const old=this.one('SELECT * FROM adjustment WHERE id=?',e.adjustment);
        if(old && old.updated>=updated)return;
        this.run(`INSERT INTO adjustment VALUES(?,?,?,?,?) ON CONFLICT(id) DO UPDATE SET
          action=excluded.action,status=excluded.status,updated=excluded.updated`,e.adjustment,e.tx,e.action,e.status,updated);
        const related=this.all('SELECT action,status FROM adjustment WHERE tx=?',e.tx);
        let next='adjustment_review';
        if(related.some(x=>x.action==='chargeback' && x.status==='approved'))next='disputed';
        else if(related.some(x=>x.action==='refund' && x.status==='approved'))next='adjustment_review';
        else if(row.paid && related.every(x=>x.status==='rejected' || x.status==='canceled'))next='paid';
        this.run('UPDATE invoice SET state=? WHERE id=?',next,row.id);
      });
    } else {
      check(e.ref===row.id,'transaction_mismatch',409);
      const seen=await this.reconcile(row.id,e.tx);
      if(e.type==='transaction.completed' && ['creating','checkout'].includes(seen.state))
        throw problem(503,'provider_not_final');
    }
    this.run('INSERT OR IGNORE INTO provider_event VALUES(?,?)',e.id,now);
    return {accepted:true};
  }
  async fetch(request) {
    try {
      const action=new URL(request.url).pathname.slice(1);
      const input=await request.json();
      const {auth,body}=input;
      const now=Date.now();
      if(action==='lease')return reply(this.tx(()=>{this.expire(now);return this.lease(input,now);}));
      if(action==='checkout')return reply(this.checkout(body));
      if(action==='webhook')return reply(await this.webhook(input,now));
      if(action==='owner/pay')return reply(await this.pay(this.customer(auth,true),body));
      if(action==='admin/verify') {
        check(keys(body,[]));
        const data=await paddleRequest(this.env,'/products/'+this.env.PADDLE_PRODUCT_ID);
        check(data?.id===this.env.PADDLE_PRODUCT_ID && data.status==='active','inactive_product',409);
        return reply({provider:'Paddle',liveProduct:true,charged:false});
      }
      if(action==='admin/reconcile') {
        check(keys(body,['id','tx']));
        return reply(await this.reconcile(body.id,body.tx));
      }
      const [kind,op]=action.split('/');
      return reply(this.tx(()=>{
        this.expire(now);
        if(kind==='admin')return this.admin(op,body,now);
        const account=this.customer(auth,kind==='owner');
        if(kind==='device')return this.device(op,account,body,now);
        if(kind==='owner')return this.owner(op,account,body,now);
        throw problem(404,'no_route');
      }));
    }catch(err){return failure(err);}
  }
}
