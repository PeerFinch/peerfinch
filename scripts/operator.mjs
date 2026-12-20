// Owner terminal only. No test gateway, "mark paid", or card entry here.
import {randomBytes,createHash} from 'node:crypto';
import {closeSync,fstatSync,fsyncSync,lstatSync,mkdirSync,openSync,realpathSync,writeFileSync} from 'node:fs';
import {join,isAbsolute,relative,resolve,sep} from 'node:path';
import {homedir} from 'node:os';
import {fileURLToPath} from 'node:url';
import {opaque,invoiceRef,transactionId} from '../worker/paddle.mjs';
import {validMonth,cents} from '../worker/pricing.mjs';

const help=`PeerFinch · private operator terminal
Set BILLING_ORIGIN to the verified HTTPS origin. Inject BILLING_ADMIN through a secret manager.
  node scripts/operator.mjs verify
  node scripts/operator.mjs enroll PROFILE_ID
  node scripts/operator.mjs suspend PROFILE_ID
  node scripts/operator.mjs summary YYYY-MM
  node scripts/operator.mjs close YYYY-MM COST_CENTS FEE_BPS FIXED_CENTS "CLOSE YYYY-MM"
  node scripts/operator.mjs reconcile INVOICE_ID PADDLE_TRANSACTION_ID
  node scripts/operator.mjs support
  node scripts/operator.mjs resolve TICKET_ID
Verify only reads the live product. Close uses actual costs for an ended UTC month.
Reconcile fetches the provider record. No operation can mark an invoice paid by hand.
Support uses SUPPORT_ADMIN and SUPPORT_ORIGIN. Open support cases contain private contact data.`;

export function writePermit(origin,id,root=join(homedir(),'.peerfinch-secrets')) {
  if(!opaque(id))throw Error('Invalid profile');
  mkdirSync(root,{mode:0o700,recursive:true});
  const dir=lstatSync(root);
  const project=realpathSync(fileURLToPath(new URL('../',import.meta.url)));
  const rel=relative(project,realpathSync(root));
  if(!dir.isDirectory()||(!isAbsolute(rel)&&rel!=='..'&&!rel.startsWith('..'+sep)) ||
     (process.platform!=='win32' && ((dir.mode&0o077)!==0 || dir.uid!==process.getuid())))
    throw Error('Use a private home directory outside the project');
  const path=join(root,'owner-access-'+id+'.txt');
  const key=randomBytes(32).toString('hex');
  const fd=openSync(path,'wx',0o600);
  try{
    if(!fstatSync(fd).isFile())throw Error('Not a regular file');
    writeFileSync(fd,JSON.stringify({origin,key})+'\n',{encoding:'utf8'});
    fsyncSync(fd);
  }finally{closeSync(fd)}
  return {path,owner:createHash('sha256').update(key,'utf8').digest('hex')};
}

export function parseCommand(args){
  const [op,a,b,c,d,confirm]=args;
  if((op==='verify'||op==='support') && args.length===1)return {op,body:{}};
  if((op==='enroll'||op==='suspend') && args.length===2 && opaque(a))return {op,body:{id:a}};
  if(op==='summary'&&args.length===2&&validMonth(a))return {op,body:{period:a}};
  if(op==='reconcile'&&args.length===3&&invoiceRef(a)&&transactionId(b))return {op,body:{id:a,tx:b}};
  if(op==='resolve'&&args.length===2&&invoiceRef(a))return {op,body:{id:a}};
  if(op==='close'&&args.length===6 && validMonth(a) && [b,c,d].every(s=>/^(0|[1-9]\d{0,9})$/.test(s)) &&
    cents(+b,1e9)&&cents(+c,9999)&&cents(+d,1000)&& confirm==='CLOSE '+a)
    return {op,body:{period:a,cost:+b,feeBps:+c,fixed:+d,confirm}};
  throw Error('Invalid operation or amount. Run with --help.');
}

async function main(args){
  if(!args.length||args[0]==='--help'){console.log(help);return}
  const {op,body}=parseCommand(args);
  const support=op==='support'||op==='resolve';
  const origin=process.env[support?'SUPPORT_ORIGIN':'BILLING_ORIGIN'];
  const token=process.env[support?'SUPPORT_ADMIN':'BILLING_ADMIN'];
  if(!opaque(token)||!/^https:\/\/[a-z0-9][a-z0-9.-]*\.[a-z]{2,}$/.test(origin||'') || new URL(origin).origin!==origin)
    throw Error('Set the verified HTTPS origin and its corresponding private admin credential.');
  if(op==='enroll'){
    const {owner,path}=writePermit(origin,body.id);
    body.owner=owner;
    console.error('Private permit written at '+path+'. Do not send it in chat. Keep it if confirmation fails.');
  }
  const path=support?'/api/support/'+(op==='support'?'list':'resolve'):'/api/billing/admin/'+op;
  const res=await fetch(origin+path,{method:'POST',signal:AbortSignal.timeout(18000),redirect:'error',
    headers:{'Authorization':'Bearer '+token,'Content-Type':'application/json',Origin:origin},
    body:JSON.stringify(body)});
  const data=await res.json();
  if(!res.ok)throw Error(/^[a-z_]{1,60}$/.test(data.error||'')?data.error:'Request not confirmed.');
  console.log(JSON.stringify(data,null,2));
}
if(process.argv[1] && resolve(process.argv[1])===fileURLToPath(import.meta.url))main(process.argv.slice(2)).catch(error=>{
  console.error(error?.code==='EEXIST'?'An owner permit already exists. Refusing to overwrite.':error.message);
  process.exitCode=1;
});
