import {failure,reply} from './ledger.mjs';
import {allowedKeys,digest,identifier,invoiceRef,opaque,readLimited,readObject,requireThat as check} from './paddle.mjs';

const categories=['delivery','receipt','refund','privacy','other'];
const day=86400000;
export function supportReady(env,url){
  return !!(env.SUPPORT_ORIGIN && /^https:\/\/[a-z0-9][a-z0-9.-]*\.[a-z]{2,}$/.test(env.SUPPORT_ORIGIN)
    && env.SUPPORT_ORIGIN===url.origin && opaque(env.SUPPORT_ADMIN) && env.SUPPORT_ADMIN!==env.BILLING_ADMIN &&
    env.SUPPORT_ADMIN!==env.PILOT_ACCESS && env.SUPPORT_ADMIN!==env.PADDLE_WEBHOOK_SECRET);
}
export function supportEntry(body){
  check(allowedKeys(body,['email','topic','invoice','consent']) && body.consent===true,'consent_required');
  check(typeof body.email==='string' && body.email.length<=254 &&
    /^[a-z0-9_.+'-]{1,64}@[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?(?:\.[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?)*\.[a-z]{2,63}$/i.test(body.email)
    && !body.email.includes('..'),'invalid_email');
  check(categories.includes(body.topic) && (body.invoice===''||invoiceRef(body.invoice)),'invalid_topic_or_invoice');
  return {email:body.email,topic:body.topic,invoice:body.invoice};
}
export async function supportAPI(request,env,url) {
  try{
    check(supportReady(env,url),'support_disabled',503);
    check(request.method==='POST' && !url.search && request.headers.get('Origin')===url.origin,'origin_denied',403);
    const op=url.pathname.slice('/api/support/'.length);
    check(['request','list','resolve'].includes(op),'no_route',404);
    if(op!=='request'){
      const enc=new TextEncoder();
      const bearer=request.headers.get('Authorization')||'';
      check(/^Bearer [0-9a-f]{64}$/.test(bearer) &&
        crypto.subtle.timingSafeEqual(enc.encode(bearer.slice(7)),enc.encode(env.SUPPORT_ADMIN)),'access_denied',403);
    }
    let data=readObject(await readLimited(request,768));
    if(op==='request'){
      const form=supportEntry(data);
      const scope=Math.floor(Date.now()/day);
      data={...form,source:await digest(env.SUPPORT_ADMIN+'\n'+scope+'\n'+(request.headers.get('CF-Connecting-IP')||'none'))};
    }else if(op==='list')check(allowedKeys(data,[]));
    else check(allowedKeys(data,['id']) && invoiceRef(data.id));
    return env.SUPPORT.get(env.SUPPORT.idFromName('contact-v1')).fetch('https://support/'+op,{
      method:'POST',body:JSON.stringify(data)});
  }catch(e){return failure(e)}
}

// An operator callback request, separate from agent traffic and payment records.
// No free-form messages, card numbers, files, addresses or IPs in this database.
export class ContactDesk {
  constructor(ctx) {
    this.db=ctx.storage;
    this.db.sql.exec(`CREATE TABLE IF NOT EXISTS ticket(
      id TEXT PRIMARY KEY,email TEXT NOT NULL,topic TEXT NOT NULL,invoice TEXT NOT NULL,created INTEGER NOT NULL);
      CREATE TABLE IF NOT EXISTS limit_count(source TEXT PRIMARY KEY,count INTEGER NOT NULL,created INTEGER NOT NULL);`);
  }
  sql(text,...args){return this.db.sql.exec(text,...args).toArray()}
  async cleanup(now){
    this.sql('DELETE FROM ticket WHERE created<=?',now-30*day);
    this.sql('DELETE FROM limit_count WHERE created<=?',now-day);
    const next=this.sql('SELECT MIN(expiry) AS dt FROM (SELECT MIN(created)+? AS expiry FROM ticket UNION ALL SELECT MIN(created)+? FROM limit_count)',30*day,day)[0].dt;
    if(next!==null) {
      const alarm=await this.db.getAlarm();
      if(alarm===null || alarm>next)await this.db.setAlarm(Math.max(now+1000,next));
    }
  }
  async alarm(){await this.cleanup(Date.now())}
  async fetch(request){
    try{
      const op=new URL(request.url).pathname;
      const now=Date.now();
      const {email,invoice,topic,source,id}=await request.json();
      await this.cleanup(now);
      if(op==='/list')return reply({requests:this.sql('SELECT id,email,topic,invoice,created FROM ticket ORDER BY created LIMIT 250')});
      if(op==='/resolve'){
        const known=this.sql('DELETE FROM ticket WHERE id=? RETURNING id',id);
        check(known.length===1,'not_found',404);
        return reply({removed:id});
      }
      check(op==='/request' && opaque(source));
      const ticket=identifier();
      this.db.transactionSync(()=>{
        check(this.sql('SELECT COUNT(*) AS n FROM ticket')[0].n<500,'queue_full',503);
        const count=this.sql('SELECT count FROM limit_count WHERE source=?',source)[0]?.count||0;
        check(count<5,'try_later',429);
        this.sql('INSERT INTO limit_count VALUES(?,1,?) ON CONFLICT(source) DO UPDATE SET count=count+1',source,now);
        this.sql('INSERT INTO ticket VALUES(?,?,?,?,?)',ticket,email,topic,invoice,now);
      });
      await this.cleanup(now);
      return reply({ticket},201);
    }catch(e){return failure(e)}
  }
}
