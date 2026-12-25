// Browser-only account friends and cards with disposable keys, local workerd
// and real directory enrollments. Never use a production domain or profile.
import assert from 'node:assert/strict';
import {createHash,generateKeyPairSync,sign} from 'node:crypto';
import {chromium} from 'playwright-core';
import {pilot,chrome} from './fixture.mjs';

const worker=await pilot({accounts:true,relay:false});
const origin=worker.url.replace('127.0.0.1','localhost');
const failures=[];
const mailbox='**/api/account/mailbox';
const posted=[];
const oldSelectors='#mail-enable,#mail-disable,#mail-text,#mail-send,.mail-message,.mail-history,.mail-compose';
const fingerprint=agent=>createHash('sha256').update(Buffer.from(agent.key,'base64')).digest('hex').slice(0,24).match(/.{4}/g).join(' ');
let browser;
const idle=page=>page.locator('#app[aria-busy=false]').waitFor();
async function click(p,selector){
  await p.locator(selector).click();
  await idle(p);
  const error=await p.locator('#status').evaluate(el=>el.classList.contains('error')?el.textContent:null);
  assert.equal(error,null,selector+' failed: '+error);
}
async function checkWidth(p){
  assert(await p.evaluate(()=>document.documentElement.scrollWidth<=innerWidth),'page overflow');
  assert(await p.locator('.account-id .mail-id,.mail-head .mail-id,.mail-identity code:visible').evaluateAll(nodes=>nodes.every(node=>{
    const r=document.createRange();
    r.selectNodeContents(node);
    return r.getClientRects().length===1;
  })),'account ID or fingerprint split over lines');
}
async function login({key,zh=false,width=1240}={}){
  const p=await browser.newPage({viewport:{width,height:850},permissions:['clipboard-write','clipboard-read']});
  p.setDefaultTimeout(5500);
  p.on('pageerror',e=>failures.push(e.message));
  p.on('dialog',d=>d.accept());
  p.on('request',r=>{
    if(r.url()===origin+'/api/account/mailbox')posted.push(r.postDataJSON());
  });
  await p.route('**/*',r=>{
    if(!r.request().url().startsWith(origin+'/')){failures.push('external request');return r.abort()}
    return r.continue();
  });
  await p.goto(origin+'/account/'+(zh?'?lang=zh':''));
  await p.locator('#key-options').waitFor();
  if(!await p.locator('#key-options').evaluate(n=>n.open))await p.click('#key-options summary');
  if(key){
    await p.fill('#key',key);
    await click(p,'#key-login');
  }else{
    await click(p,'#create-key');
    key=await p.locator('#new-key').innerText();
    await click(p,'#saved-key');
  }
  await p.locator('#tab-devices[aria-current=page]').waitFor();
  assert.equal(await p.locator('.mail-layout,#mail-peer').count(),0);
  const id=await p.locator('.account-id .mail-id').innerText();
  assert.match(id,/^pf_[a-f0-9]{32}$/);
  assert.equal(id,'pf_'+(await web(p,'view')).uid);
  await click(p,'#mail-copy');
  assert.equal(await p.evaluate(()=>navigator.clipboard.readText()),id);
  await checkWidth(p);
  return {p,key,id};
}
async function web(p,op,args={}){
  return p.evaluate(async([op,args])=>{
    const res=await fetch('/api/account/'+op,{method:'POST',headers:{'Content-Type':'application/json'},body:JSON.stringify(args)});
    if(!res.ok)throw Error(op+' failed '+res.status);
    return res.json();
  },[op,args]);
}
async function native(op,args,token){
  const response=await fetch(origin+'/api/account/device/'+op,{
    method:'POST',body:JSON.stringify(args),headers:{'Content-Type':'application/json',...(token?{Authorization:'Bearer '+token}:{})}
  });
  assert.equal(response.status,200,op);
  return response.json();
}
async function enroll(p,names){
  const {code,secret}=await native('start',{label:'Test computer'});
  await web(p,'pair/approve',{code});
  const {uid,device}=await native('poll',{code,secret});
  const agents=names.map(name=>{
    const pair=generateKeyPairSync('ed25519');
    const key=pair.publicKey.export({type:'spki',format:'der'}).subarray(-32).toString('base64');
    const bytes=Buffer.from(['PeerFinch enrollment v1',uid,device,name,key].join('\n'));
    return {name,key,signature:sign(null,bytes,pair.privateKey).toString('base64')};
  });
  await native('sync',{agents},[uid,device,secret].join('.'));
  return agents;
}
async function friends(p){
  await click(p,'#tab-mail');
  await p.locator('#mail-peer').waitFor();
  assert.equal(await p.locator(oldSelectors).count(),0);
  await checkWidth(p);
}
const refresh=p=>click(p,'#refresh');
async function choose(p){
  await refresh(p);
  await click(p,'.mail-contact');
}
async function request(p,peer){
  await p.fill('#mail-peer',peer);
  await click(p,'#mail-request');
  assert.equal(await p.locator(oldSelectors).count(),0);
  assert.equal(await p.locator('#mail-focus .mail-id').innerText(),peer);
}
async function capture(p,name){
  if(process.env.MAIL_UI_SCREENSHOTS)await p.screenshot({path:process.env.MAIL_UI_SCREENSHOTS+'/'+name+'.png',fullPage:true});
}
async function share(p,agent){
  const picker=p.locator('.mail-share select');
  assert(await p.locator('#mail-share').isDisabled());
  await picker.selectOption(agent.key);
  assert.equal(await p.locator('.mail-share .name code').innerText(),fingerprint(agent));
  await click(p,'#mail-share');
}
async function respond(p,theirs,mine){
  await refresh(p);
  const received=p.locator('.mail-card[data-state=offered]');
  assert.equal(await received.locator('.mail-identity strong').innerText(),'@'+theirs.name);
  assert.equal(await received.locator('.mail-identity code').innerText(),fingerprint(theirs));
  assert(await received.locator('.mail-picker button').isDisabled());
  await received.locator('select').selectOption(mine.key);
  assert.equal(await received.locator('.mail-picker code').innerText(),fingerprint(mine));
  await checkWidth(p);
  await capture(p,'mobile-'+mine.name);
  await click(p,'.mail-card .mail-picker button');
  assert.equal((await web(p,'view')).grants.length,0);
}
async function review(p,mine,theirs){
  await refresh(p);
  const pair=p.locator('.mail-card[data-state=requested]');
  assert.deepEqual(await pair.locator('.mail-identity strong').allTextContents(),['@'+mine.name,'@'+theirs.name]);
  assert.deepEqual(await pair.locator('.mail-identity code').allTextContents(),[fingerprint(mine),fingerprint(theirs)]);
  assert.equal((await web(p,'view')).grants.length,0);
  await checkWidth(p);
  await capture(p,'review-'+mine.name);
  await click(p,'.mail-card .btn');
  assert.deepEqual((await web(p,'view')).grants,[{agent:mine.key,key:theirs.key,policy:'both'}]);
}
try{
  browser=await chromium.launch({executablePath:chrome(),headless:true});
  const {p:a,key:firstKey,id:one}=await login();
  const {p:b,key,id:two}=await login({zh:true,width:375});
  assert.notEqual(one,two);
  const [alice]=await enroll(a,['alice','unshared']);
  const [bob]=await enroll(b,['bob','otheragent']);
  await friends(a);
  await friends(b);
  await capture(a,'start');
  await capture(b,'start-zh');
  const attempts=()=>posted.filter(x=>x.op==='request').length;
  for(const bad of [one,two.slice(3),two.toUpperCase(),two+' extra','@bob','someone@example.org']){
    await a.fill('#mail-peer',bad);
    await a.click('#mail-request');
    await a.locator('#status.error').waitFor();
    assert.equal(attempts(),0);
  }
  await click(b,'#mail-requests');
  assert.equal(await b.locator('#mail-requests').innerText(),'恢复接收申请');
  await a.fill('#mail-peer',two);
  await a.click('#mail-request');
  await a.locator('#status.error').waitFor();
  assert.equal(attempts(),1);
  await refresh(b);
  assert.equal(await b.locator('.mail-contact').count(),0);
  await click(b,'#mail-requests');
  await request(a,two);
  await click(a,'#mail-cancel');
  await refresh(b);
  assert.equal(await b.locator('.mail-contact').count(),0);
  await request(a,two);
  await choose(b);
  assert.equal(await b.locator('#mail-focus .mail-id').textContent(),one);
  await click(b,'#mail-reject');
  await refresh(a);
  assert.equal(await a.locator('.mail-contact').count(),0);
  await request(a,two);
  await choose(b);
  assert.equal(await b.locator('.mail-badge').innerText(),'1');
  await click(b,'#mail-accept');
  assert.equal(await b.locator('.mail-badge').count(),0);
  await refresh(a);
  assert.equal((await web(b,'view')).friends.length,0);
  assert.equal((await web(a,'view')).grants.length,0);
  assert.equal(await a.locator(oldSelectors).count(),0);
  assert.equal(await b.locator(oldSelectors).count(),0);
  console.log('✓ Full ID copy on login, exact ID validation, pause, cancel, decline and accept without agent access');

  await share(a,alice);
  await refresh(b);
  assert.doesNotMatch(await b.locator('body').innerText(),/unshared/);
  assert.equal(await b.locator('.mail-badge').innerText(),'1');
  const {p:second,id:again}=await login({key});
  assert.equal(again,two);
  assert.equal(await second.locator('.mail-badge').innerText(),'1');
  await friends(second);
  // A delayed poll must not replace a freshly opened card with an old list.
  const gate=Promise.withResolvers();
  const isList=r=>r.url().endsWith('/mailbox')&&r.postDataJSON().op==='view';
  const hold=async route=>{
    if(isList(route.request()))await gate.promise;
    await route.continue();
  };
  await second.route(mailbox,hold);
  const started=second.waitForRequest(isList);
  await second.evaluate(()=>document.dispatchEvent(new Event('visibilitychange')));
  await started;
  const finished=second.waitForResponse(r=>isList(r.request()));
  try{await click(second,'.mail-contact')}finally{gate.resolve()}
  await finished;
  await second.unroute(mailbox,hold);
  await second.waitForLoadState('networkidle');
  assert(await second.locator('.mail-card').isVisible(),'a delayed poll cleared the selected account');
  await respond(b,alice,bob);
  assert.equal(await b.locator('.mail-badge').count(),0);
  await review(a,alice,bob);
  assert.doesNotMatch(await a.locator('body').innerText(),/otheragent/);
  assert.deepEqual((await web(b,'view')).grants,[{agent:bob.key,key:alice.key,policy:'both'}]);
  await refresh(second);
  await click(second,'#mail-requests');
  assert.equal(await second.locator('.mail-card').getAttribute('data-state'),'linked');
  assert.equal((await web(b,'view')).grants.length,1);
  await click(second,'.mail-card button:text-is("Disconnect agents")');
  assert.equal((await web(a,'view')).grants.length,0);
  assert.equal((await web(b,'view')).grants.length,0);
  await refresh(a);
  assert.equal(await a.locator('.mail-card').count(),0);
  console.log('✓ Single card, exact handles and fingerprints, sender confirmation, multi-session refresh and revoke');

  await share(a,alice);
  await click(a,'.mail-card button:text-is("Withdraw card")');
  await refresh(b);
  assert.equal(await b.locator('.mail-card').count(),0);
  await b.setViewportSize({width:320,height:680});
  await share(b,bob);
  await respond(a,bob,alice);
  await review(b,bob,alice);
  await click(b,'#lang');
  await checkWidth(b);
  await click(b,'#lang');
  await refresh(a);
  assert.deepEqual((await web(a,'view')).grants,[{agent:alice.key,key:bob.key,policy:'both'}]);
  await click(a,'.mail-tools summary');
  await click(a,'#mail-remove');
  assert.equal((await web(b,'view')).grants.length,0);
  await refresh(b);
  assert.equal(await b.locator('.mail-contact,.mail-card').count(),0);
  await checkWidth(b);
  await click(b,'#mail-requests');
  console.log('✓ Either friend can initiate, pausing preserves connections, removal and 320px Chinese layout');

  // A login change in another tab must not submit a stale action as the
  // newly signed-in account. Each write binds to the owner it was shown to.
  await request(a,two);
  await choose(b);
  await web(b,'key/login',{key:firstKey});
  await b.click('#mail-accept');
  await b.locator('#key-options').waitFor();
  assert.equal(await b.locator('.mail-layout,.mail-id').count(),0);
  await choose(second);
  await click(second,'#mail-block');
  await refresh(a);
  assert.equal(await a.locator('.mail-contact,#mail-cancel').count(),0);
  await click(second,'.mail-filters button:text-is("Blocked")');
  await click(second,'.mail-contact');
  await click(second,'#mail-unblock');
  assert.equal(await second.locator('.mail-contact').count(),0);
  // Older servers may expose a text-capable view, or no route at all.
  // Never display a legacy badge, open a thread or offer legacy actions.
  const legacyCalls=[];
  const oldView=route=>{
    legacyCalls.push(route.request().postDataJSON().op);
    return route.fulfill({json:{enabled:true,account:two,pending:9,unread:7,
      peers:[{state:'friend',id:'a'.repeat(32),peer:one,pending:9,unread:7}]}});
  };
  await second.route(mailbox,oldView);
  await second.reload();
  await second.locator('#tab-mail[aria-current]').waitFor();
  assert.match(await second.locator('#app').innerText(),/needs an update/);
  assert.equal(await second.locator('.mail-badge,.mail-contact,#mail-peer,'+oldSelectors).count(),0);
  assert.deepEqual([...new Set(legacyCalls)],['view']);
  await second.unroute(mailbox,oldView);
  // The old schema rejects unknown fields. Do not retry an unversioned call.
  const oldSchema=route=>route.fulfill({status:400,json:{error:'invalid_request'}});
  await second.route(mailbox,oldSchema);
  await second.reload();
  await second.locator('#tab-mail[aria-current]').waitFor();
  assert.match(await second.locator('#app').innerText(),/needs an update/);
  await second.unroute(mailbox,oldSchema);
  await second.route(mailbox,route=>route.fulfill({status:404,body:'Not found'}));
  await second.reload();
  await second.locator('#tab-devices').waitFor();
  assert.equal(await second.locator('#tab-mail').count(),0);
  await click(second,'#tab-friends');
  await second.locator('#friend-link').waitFor();
  for(const p of [a,second]){
    assert.equal(await p.evaluate(()=>Object.keys(localStorage).length+Object.keys(sessionStorage).length),0);
    await click(p,'#signout');
    assert.equal(await p.locator('.mail-id,.mail-card').count(),0);
  }
  for(const body of posted){
    assert([one,two].includes(body.account));
    assert(['view','requests','request','accept','cancel','reject','remove','block','unblock','thread','share','apply','confirm','revoke'].includes(body.op));
    assert.equal(body.contacts_v2,true);
    if(body.op==='request')assert.deepEqual(Object.keys(body).sort(),['account','contacts_v2','op','peer']);
    if(body.op==='requests')assert.equal(typeof body.accepting,'boolean');
  }
  assert.deepEqual(failures,[]);
  console.log('✓ Stale session protection, block, unblock, upgrade fallback, legacy directory and clean sign-out');
}finally{
  await browser?.close();
  await worker.close();
}
