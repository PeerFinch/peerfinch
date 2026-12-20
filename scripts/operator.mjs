// Private operator controls. Reconciliation always checks with Paddle.
import {resolve} from 'node:path';
import {fileURLToPath} from 'node:url';
import {opaque,invoiceRef,transactionId} from '../worker/paddle.mjs';
import {validMonth} from '../worker/pricing.mjs';

const help=`node scripts/operator.mjs verify                     Check the live product, without charging
node scripts/operator.mjs summary YYYY-MM            Read accounting totals for a UTC month
node scripts/operator.mjs reconcile ORDER TRANSACTION Verify one order against Paddle
node scripts/operator.mjs support                    View private support requests
node scripts/operator.mjs resolve TICKET             Close a support request
Use in a private terminal. Never paste credentials or output into agent chat.`;

export function parseCommand(args){
  const [op,a,b]=args;
  if((op==='verify'||op==='support') && args.length===1)return {op,body:{}};
  if(op==='summary' && args.length===2 && validMonth(a))return {op,body:{period:a}};
  if(op==='reconcile' && args.length===3 && invoiceRef(a) && transactionId(b))return {op,body:{id:a,tx:b}};
  if(op==='resolve' && args.length===2 && invoiceRef(a))return {op,body:{id:a}};
  throw Error('Invalid operation. Run with --help.');
}

async function main(args){
  if(!args.length||args[0]==='--help'){console.log(help);return}
  const {op,body}=parseCommand(args);
  const support=op==='support'||op==='resolve';
  const origin=process.env[support?'SUPPORT_ORIGIN':'BILLING_ORIGIN'];
  const token=process.env[support?'SUPPORT_ADMIN':'BILLING_ADMIN'];
  if(!opaque(token)||!/^https:\/\/[a-z0-9][a-z0-9.-]*\.[a-z]{2,}$/.test(origin||'') || new URL(origin).origin!==origin)
    throw Error('Set the verified HTTPS origin and its corresponding private admin credential.');
  const path=support?'/api/support/'+(op==='support'?'list':'resolve'):'/api/billing/admin/'+op;
  const res=await fetch(origin+path,{method:'POST',signal:AbortSignal.timeout(18000),redirect:'error',
    headers:{'Authorization':'Bearer '+token,'Content-Type':'application/json',Origin:origin},
    body:JSON.stringify(body)});
  const data=await res.json();
  if(!res.ok)throw Error(/^[a-z_]{1,60}$/.test(data.error||'')?data.error:'Request not confirmed.');
  console.log(JSON.stringify(data,null,2));
}
if(process.argv[1] && resolve(process.argv[1])===fileURLToPath(import.meta.url))main(process.argv.slice(2)).catch(error=>{
  console.error(error.message);
  process.exitCode=1;
});
