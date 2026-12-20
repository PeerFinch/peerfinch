// An invitation in an isolated workerd pays for real bytes. This suite never
// creates a transaction, grants production access, or invokes a payment API.
import assert from 'node:assert/strict';
import {randomBytes,createHash} from 'node:crypto';
import {writeFileSync,readFileSync,createReadStream,openSync,writeSync,closeSync} from 'node:fs';
import {join} from 'node:path';

export async function prepaid({first,other,a,b,dir,build,code,until,auto}) {
 const api=(page,op,body={})=>page.evaluate(async({op,body})=>{
  if(location.hostname!=='localhost')throw Error('isolated ledger only');
  const r=await fetch('/api/account/'+op,{method:'POST',headers:{'Content-Type':'application/json'},body:JSON.stringify(body)});
  return {...await r.json(),http:r.status};
 },{op,body});
 const balances=()=>api(first,'packs/view');
 const me=await api(first,'view');
 const from=me.agents.find(x=>x.name==='builder').key,to=me.agents.find(x=>x.name==='review').key;
 assert.equal((await balances()).available,0);
 const route=auto?'direct':'relay';
 const origin=new URL(first.url()).origin;
 await first.goto(origin+'/account/?lang=zh#invite='+code);
 await first.waitForSelector('#claim');
 assert.equal(first.url(),origin+'/account/?lang=zh#relay');
 assert.equal(await first.locator('#available').innerText(),'0 GB');
 await first.click('#claim');
 await first.waitForSelector('#allow-pack');
 assert.equal(await first.locator('#available').innerText(),'1 GB');
 assert.equal(await first.locator('#buy-pack').count(),0);
 assert.equal(await first.locator('.pf-order').count(),1);
 await first.locator('.pf-option').last().click();
 assert.match(await first.locator('.pf-review').innerText(),/301 GB/);
 for(const width of [390,1280]){
  await first.setViewportSize({width,height:940});
  assert(await first.evaluate(()=>document.documentElement.scrollWidth<=window.innerWidth));
  if(process.env.PEERFINCH_SCREEN_DIR)await first.screenshot({path:join(process.env.PEERFINCH_SCREEN_DIR,'quota-'+width+'.png'),fullPage:true});
 }
 await first.click('#lang');
 assert.doesNotMatch(await first.locator('body').innerText(),/\p{Script=Han}/u);
 assert.equal((await api(first,'packs/include',{code})).included,1e9);
 assert.equal((await api(other,'packs/include',{code})).error,'claimed');
 assert.equal((await api(other,'packs/view')).available,0);
 const view=await balances();
 assert.equal(view.issued,1e9);
 assert.equal(view.purchases.length,1);
 assert.equal(view.purchases[0].state,'included');
 assert.equal(view.purchases[0].paid,null);
 assert.equal(view.purchases[0].amount,0);
 assert.equal(view.availableForSale,false);
 if(process.argv.includes('--full-pack'))return fullPack({a,b,build,first,from,to,dir,balances,until});
 const grant=async once=>{
   await first.selectOption('#pack-from',from);
   await first.selectOption('#pack-to',to);
   await first.selectOption('#pack-rule',once?'once':'fallback');
   await first.fill('#pack-limit','0.01');
   await first.click('#allow-pack');
   await first.locator('.pf-permit').waitFor();
   await first.locator('#app[aria-busy=false]').waitFor();
   const info=await balances();
   assert.equal(info.permits[0].once,once);
   assert.equal(info.permits[0].limit,10e6);
   await a('account','sync');
 };
 const revoke=async()=>{
   await first.locator('[id^=revoke-]').click();
   await first.waitForSelector('#allow-pack');
   await a('account','sync');
   await until('relay spending revoked',async()=>(await balances()).permits.length===0);
 };
 await grant(auto);
 await a('account','sync');
 const text=await a('as','builder','send','review',{text:'The build is ready.'});
 assert.equal(text.state,'delivered');
 assert.equal(text.route,route);
 assert.equal((await balances()).spent,0);
 await a('as','builder','storage','1');
 // The receiver has not granted space for a streamed attachment yet.
 // The reservation must be released without consuming a one-use permit.
 const blockedName='insufficient-space.bin';
 writeFileSync(join(build.share_directory,blockedName),randomBytes(9_000_000));
 const blocked=await a('as','builder','send','review',{files:[blockedName]});
 assert.equal(blocked.state,'awaiting_storage');
 await until('receiver storage refusal and release',async()=>{
   const bill=await balances();
   return bill.activity.some(x=>x.state==='released')&&bill.held===0;
 });
 const released=await balances();
 assert.deepEqual([released.available,released.spent,released.permits[0].usedOrHeld,released.permits[0].consumed],
                  [1e9,0,0,false]);
 await a('as','builder','cancel',blocked.id);
 console.log('✓ Receiver storage refused 9,000,000 bytes. Reservation released, permission still available');
 await b('as','review','storage','1');
 let total=0;
 for (const size of [206513,9123837]){
  if(auto&&total>0)await grant(true);
  const data=randomBytes(size);
  const name='release-'+size+'.zip';
  writeFileSync(join(build.share_directory,name),data);
  const sent=await a('as','builder','send','review',{files:[name],text:'Release'});
  const bill=await balances();
  assert.equal(sent.state,'delivered',JSON.stringify({state:sent.state,route:sent.route,activity:bill.activity.map(x=>x.state)}));
  assert.equal(sent.route,'prepaid');
  const out=join(dir,name);
  await b('as','review','export',sent.id,name,out);
  assert(readFileSync(out).equals(data));
  total+=size;
  assert.deepEqual([bill.available,bill.spent,bill.held,bill.permits[0].usedOrHeld],[1e9-total,total,0,auto?size:total]);
  assert(!JSON.stringify(bill).includes(sent.id));
  assert(!JSON.stringify(bill).includes(name));
  if(auto){
   assert.equal(bill.permits[0].consumed,true);
   const following=await a('as','builder','send','review',{files:['release-206513.zip'],text:'Back on direct'});
   assert.equal(following.route,'direct');
   assert.equal((await balances()).spent,total);
   await revoke();
  }
 }
 if(!auto)await revoke();
 if(auto)await grant(false);
 const free=await a('as','builder','send','review',{files:['release-206513.zip'],text:'Use the free link'});
 assert.equal(free.state,'delivered');
 assert.equal(free.route,route);
 if(auto)await revoke();
 assert.equal((await balances()).spent,total);
 console.log('✓ One included GB bound to one owner. Real encrypted inline + streamed delivery, exact original bytes, free text and revocation');
}

// Optional full-byte boundary check. Both clients and both Workers are local.
async function fullPack({a,b,build,first,from,to,dir,balances,until}) {
 const n=1_000_000_000;
 await first.selectOption('#pack-from',from);
 await first.selectOption('#pack-to',to);
 await first.selectOption('#pack-rule','once');
 await first.fill('#pack-limit','1');
 await first.click('#allow-pack');
 await first.locator('.pf-permit').waitFor();
 await a('account','sync');
 await a('as','builder','storage','2');
 await b('as','review','storage','2');
 const input=join(build.share_directory,'release.bin');
 const block=randomBytes(1_000_000);
 const hash=createHash('sha256'),out=join(dir,'release-copy.bin');
 const fd=openSync(input,'wx',0o600);
 try{for(let i=0;i<1000;i++){
   block.writeUInt32LE(i);
   assert.equal(writeSync(fd,block),block.length);
   hash.update(block);
 }}finally{closeSync(fd)}
 const start=Date.now();
 console.log('Full pack transfer started, 1,000,000,000 bytes');
 const send=a('as','builder','send','review',{text:'Release',files:['release.bin']});
 const observed=await Promise.race([send.then(()=>false), (async()=>{
   for(let i=0;i<100;i++){
     const bill=await balances();
     if(bill.held===n){assert.equal(bill.available,0);assert.equal(bill.spent,0);return true}
     if(bill.spent===n)return false;
     await new Promise(done=>setTimeout(done,700));
   }
   return false;
 })()]);
 const sent=await send;
 await until('full pack receipt',async()=>{
   const record=(await a('as','builder','history','review')).messages.find(m=>m.id===sent.id);
   return record?.state==='delivered'&&record?.route==='prepaid';
 },600);
 const duration=Date.now()-start;
 await b('as','review','export',sent.id,'release.bin',out);
 const actual=createHash('sha256');
 for await(const chunk of createReadStream(out))actual.update(chunk);
 assert.equal(actual.digest('hex'),hash.digest('hex'));
 const info=await balances();
 assert.deepEqual([info.available,info.held,info.spent,info.issued],[0,0,n,n]);
 assert.equal(info.purchases[0].amount,0);
 assert.equal(info.activity.length,1);
 console.log('✓ Full 1 GB original file and exported SHA-256 match. '+JSON.stringify({duration,observed,used:n,held:info.held,available:info.available}));
}
