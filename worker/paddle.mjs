// The production adapter has exactly one upstream. No local payment-success
// callback, card input, sandbox fallback or user-supplied provider URL.
const encoder = new TextEncoder();
export const transactionId = value => typeof value === 'string' && /^txn_[a-z0-9]{26}$/.test(value);
export const invoiceRef = value => typeof value === 'string' && /^[a-f0-9]{32}$/.test(value);
export const opaque = value => typeof value === 'string' && /^[a-f0-9]{64}$/.test(value);
export const token = () => hex(crypto.getRandomValues(new Uint8Array(32)));
export const hex = bytes => Array.from(bytes, b=>b.toString(16).padStart(2,'0')).join('');
export const digest = async value => hex(new Uint8Array(await crypto.subtle.digest('SHA-256',encoder.encode(value))));
export const identifier = () => crypto.randomUUID().replaceAll('-','');
export const problem = (status, code) => Object.assign(new Error(code), {status, code});
export function requireThat(ok, code = 'invalid_request', status = 400) {
  if (!ok) throw problem(status,code);
}
export function allowedKeys(obj,keys) {
  return !!obj && typeof obj === 'object' && !Array.isArray(obj) &&
    Object.keys(obj).length === keys.length && keys.every(k=>Object.hasOwn(obj,k));
}
export function readyForPayments(env) {
  return env.RELAY_BILLING === 'live' && /^[1-9]\d{0,2}$/.test(env.RELAY_CENTS_PER_GB || '') &&
    /^https:\/\/[a-z0-9][a-z0-9.-]*\.[a-z]{2,}$/.test(env.BILLING_ORIGIN || '') &&
    /^pdl_live_apikey_[A-Za-z0-9_-]{30,}$/.test(env.PADDLE_API_KEY || '') &&
    /^live_[A-Za-z0-9_-]{20,}$/.test(env.PADDLE_CLIENT_TOKEN || '') &&
    /^pro_[a-z0-9]{26}$/.test(env.PADDLE_PRODUCT_ID || '') &&
    (env.PADDLE_WEBHOOK_SECRET || '').length >= 32 && opaque(env.BILLING_ADMIN) &&
    (env.PILOT_ACCESS || '').length >= 32 && new Set([env.BILLING_ADMIN,env.PILOT_ACCESS,
      env.PADDLE_WEBHOOK_SECRET,env.PADDLE_API_KEY,env.PADDLE_CLIENT_TOKEN]).size===5;
}

// Bound the body even if the client didn't give a content length. Do not turn
// payment endpoints into a second inbox, or log raw callbacks and customer PII.
export async function readLimited(request, max=2048) {
  requireThat(request.body && !request.headers.has('content-encoding') &&
    /^application\/json\b/i.test(request.headers.get('content-type') || ''),'json_required',415);
  requireThat(!(Number(request.headers.get('content-length')) > max),'too_large',413);
  const chunks = [];
  let n = 0;
  for await (const bytes of request.body) {
    n += bytes.byteLength;
    requireThat(n<=max,'too_large',413);
    chunks.push(bytes);
  }
  const result = new Uint8Array(n);
  let index = 0;
  for (const part of chunks) {result.set(part,index);index+=part.byteLength;}
  return result;
}
export function readObject(raw) {
  let data;
  try {data=JSON.parse(new TextDecoder('utf-8',{fatal:true}).decode(raw));} catch {throw problem(400,'bad_json');}
  requireThat(data && !Array.isArray(data) && typeof data==='object');
  return data;
}

export async function verifyPaddle(raw, header, secret, now=Date.now()) {
  const pieces = (header || '').split(';');
  const timestamps = pieces.filter(p=>/^ts=\d{10}$/.test(p));
  const macs = pieces.filter(p=>/^h1=[a-f0-9]{64}$/.test(p));
  const ts = timestamps[0]?.slice(3);
  requireThat(secret && timestamps.length===1 && macs.length && macs.length<=4 &&
    Math.abs(Math.floor(now/1000)-Number(ts))<=5,'invalid_signature',401);
  const key = await crypto.subtle.importKey('raw',encoder.encode(secret),{name:'HMAC',hash:'SHA-256'},false,['verify']);
  const prefix = encoder.encode(ts+':');
  const signed = new Uint8Array(prefix.length + raw.length);
  signed.set(prefix);signed.set(raw,prefix.length);
  for (const mac of macs) {
    const signature = Uint8Array.from(mac.slice(3).match(/../g),s=>parseInt(s,16));
    if (await crypto.subtle.verify('HMAC',key,signature,signed)) return readObject(raw);
  }
  throw problem(401,'invalid_signature');
}

export function orderPayload(row, env) {
  requireThat(invoiceRef(row.id) && Number.isSafeInteger(row.amount) && row.amount>=70);
  return {
    collection_mode:'automatic', currency_code:'USD',
    items:[{quantity:1,price:{
      product_id:env.PADDLE_PRODUCT_ID, billing_cycle:null, tax_mode:'internal',
      name:'PeerFinch delivery · '+row.period, description:'PeerFinch monthly delivery usage',
      unit_price:{amount:String(row.amount),currency_code:'USD'}
    }}],
    custom_data:{peerfinch_invoice:row.id},
    checkout:{url:env.BILLING_ORIGIN+'/checkout/'}
  };
}

export async function paddleRequest(env, path, input) {
  requireThat(readyForPayments(env),'billing_unavailable',503);
  requireThat(path==='/transactions' || path==='/products/'+env.PADDLE_PRODUCT_ID ||
    /^\/transactions\/txn_[a-z0-9]{26}$/.test(path),'invalid_provider_path');
  const res=await fetch('https://api.paddle.com'+path,{
    method:input?'POST':'GET',redirect:'manual',signal:AbortSignal.timeout(7000),
    headers:{Authorization:'Bearer '+env.PADDLE_API_KEY,'Content-Type':'application/json','Paddle-Version':'1'},
    ...(input?{body:JSON.stringify(input)}:{})
  });
  if (!res.ok) throw problem(502,'paddle_request_failed');
  const {data}=await res.json();
  requireThat(data && typeof data==='object','provider_response',502);
  return data;
}

// Creating a transaction does not collect funds. It only gives us a checkout
// that the owner must open and complete on the verified website.
export function validateTransaction(data,row,env) {
  const items = data?.items;
  const price = items?.[0]?.price;
  requireThat(transactionId(data?.id) && invoiceRef(row.id) &&
    (!row.tx || data.id===row.tx) && data.custom_data?.peerfinch_invoice===row.id &&
    data.collection_mode==='automatic' && data.currency_code==='USD' && !data.subscription_id &&
    items?.length===1 && items[0].quantity===1 &&
    price?.product_id===env.PADDLE_PRODUCT_ID && price.billing_cycle===null &&
    price.tax_mode==='internal' && price.unit_price?.currency_code==='USD' &&
    price.unit_price?.amount===String(row.amount) && !data.discount_id,
    'transaction_mismatch',409);
  if (data.status==='completed') {
    const totals=data.details?.totals;
    const captured=(data.payments || []).filter(p=>p.status==='captured');
    requireThat(totals?.total===String(row.amount) && totals?.grand_total===String(row.amount) &&
      totals?.currency_code==='USD' && totals?.discount==='0' &&
      captured.length===1 && captured[0].amount===String(row.amount) && captured[0].captured_at,
      'payment_mismatch',409);
  }
  return data.id;
}
export function paymentLink(env,id) {
  requireThat(transactionId(id),'invalid_transaction');
  return env.BILLING_ORIGIN+'/checkout/?_ptxn='+id;
}
