// Browser-only end-to-end account mail with disposable keys, local workerd
// and real directory enrollments. Never use a production domain or profile.
import assert from 'node:assert/strict';
import {generateKeyPairSync,randomUUID,sign} from 'node:crypto';
import {chromium} from 'playwright-core';
import {pilot,chrome} from './fixture.mjs';

const worker=await pilot({accounts:true,relay:false});
const origin=worker.url.replace('127.0.0.1','localhost');
const failures=[];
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
}
async function login({key,zh=false,width=1240}={}){
  const p=await browser.newPage({viewport:{width,height:850},permissions:['clipboard-write','clipboard-read']});
  p.setDefaultTimeout(5500);
  p.on('pageerror',e=>failures.push(e.message));
  p.on('dialog',d=>d.accept());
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
  await checkWidth(p);
  return {p,key};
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
async function enable(p){
  await click(p,'#tab-mail');
  assert.equal(await p.locator('#mail-text').count(),0);
  await click(p,'#mail-enable');
  const id=await p.locator('.mail-address .mail-id').textContent();
  assert.match(id,/^pf_[a-f0-9]{32}$/);
  await checkWidth(p);
  return id;
}
const refresh=p=>click(p,'#refresh');
async function choose(p){
  await refresh(p);
  await click(p,'.mail-contact');
}
async function request(p,peer){
  await p.fill('#mail-peer',peer);
  await click(p,'#mail-request');
  assert.equal(await p.locator('#mail-text').count(),0);
}
async function capture(p,name){
  if(process.env.MAIL_UI_SCREENSHOTS)await p.screenshot({path:process.env.MAIL_UI_SCREENSHOTS+'/'+name+'.png',fullPage:true});
}
try{
  browser=await chromium.launch({executablePath:chrome(),headless:true});
  const {p:a,key:firstKey}=await login();
  const {p:b,key}=await login({zh:true,width:375});
  const [alice]=await enroll(a,['alice','unshared']);
  const [bob]=await enroll(b,['bob','otheragent']);
  const one=await enable(a),two=await enable(b);
  assert.notEqual(one,two);
  await capture(a,'start');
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
  await click(b,'#mail-accept');
  await refresh(a);
  await a.locator('#mail-text').waitFor();
  assert.equal((await web(b,'view')).friends.length,0);
  assert.equal((await web(a,'view')).grants.length,0);
  console.log('✓ Bilingual opt-in, one public ID exchange, cancellation, refusal and approval without agent access');

  const unsafe='<img src=x onerror=alert(1)>\n私人信件';
  await a.fill('#mail-text','文'.repeat(667));
  assert(await a.locator('#mail-send').isDisabled());
  await a.fill('#mail-text',unsafe);
  await click(a,'#mail-send');
  await refresh(b);
  assert.equal(await b.locator('.mail-message p').innerText(),unsafe);
  assert.equal(await b.locator('.mail-message img').count(),0);
  assert.equal(await b.locator('.mail-badge').innerText(),'1');
  await checkWidth(b);
  const {p:second}=await login({key});
  assert.equal(await second.locator('.mail-badge').innerText(),'1');
  await click(second,'#tab-mail');
  // Delay a list poll until after the user has opened a conversation.
  // The poll must not replace that selection with its older list snapshot.
  const gate=Promise.withResolvers();
  const mailbox='**/api/account/mailbox';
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
  assert(await second.locator('#mail-text').isVisible(),'a delayed poll cleared the newly selected account');
  await click(second,'.mail-message button:text-is("Mark read")');
  await refresh(b);
  assert.equal(await b.locator('.mail-message .tag').innerText(),'待处理');
  await click(b,'.mail-message button:text-is("标为已处理")');
  await refresh(second);
  assert.equal(await second.locator('.mail-message .tag').innerText(),'Done');
  assert.equal(await second.locator('.mail-badge').count(),0);
  await click(b,'.mail-message button:text-is("回复")');
  await b.fill('#mail-text','已看到');
  await click(b,'#mail-send');
  await refresh(a);
  assert.equal(await a.locator('blockquote').innerText(),unsafe);
  await click(b,'.mail-message.mine button');
  await refresh(a);
  assert.equal(await a.locator('blockquote').count(),0);
  assert.equal(await a.locator('.mail-message.mine .tag').count(),0);
  console.log('✓ Plain text, byte limit, independent read and done across sessions, reply and withdrawal');

  await click(a,'.mail-share summary');
  const picker=a.locator('.mail-share select');
  assert(await a.locator('#mail-share').isDisabled());
  await picker.selectOption(alice.key);
  await click(a,'#mail-share');
  await refresh(b);
  await checkWidth(b);
  const received=b.locator('.mail-card');
  assert.match(await received.innerText(),/@alice/);
  assert.doesNotMatch(await b.locator('body').innerText(),/unshared/);
  await received.locator('select').selectOption(bob.key);
  await capture(b,'mobile');
  await click(b,'.mail-card .mail-picker button');
  assert.equal((await web(a,'view')).grants.length,0);
  assert.equal((await web(b,'view')).grants.length,0);
  await refresh(a);
  assert.doesNotMatch(await a.locator('body').innerText(),/otheragent/);
  await capture(a,'review');
  await click(a,'.mail-card button:text-is("Confirm this pair")');
  assert.deepEqual((await web(a,'view')).grants,[{agent:alice.key,key:bob.key,policy:'both'}]);
  assert.deepEqual((await web(b,'view')).grants,[{agent:bob.key,key:alice.key,policy:'both'}]);
  await refresh(second);
  await click(second,'.mail-card button:text-is("Disconnect agents")');
  assert.equal((await web(a,'view')).grants.length,0);
  assert.equal((await web(b,'view')).grants.length,0);
  await refresh(a);
  assert.equal(await a.locator('.mail-card').count(),0);
  assert.equal(await a.locator('.mail-message').count(),1);
  console.log('✓ Single disclosed card, two exact agents, explicit confirmation, paired permission revocation');

  // Use the local service to fill a page. Replies on older pages must be
  // addressed to the same account and return to the newest page.
  for(let i=0;i<20;i++)await web(a,'mailbox',{
    account:one,op:'send',peer:two,text:'batch '+i,nonce:randomUUID().replaceAll('-','')
  });
  await refresh(second);
  assert.equal(await second.locator('.mail-message').count(),20);
  await click(second,'#mail-older');
  assert.equal(await second.locator('.mail-message p').innerText(),unsafe);
  await click(second,'#mail-latest');
  assert.equal(await second.locator('.mail-message p').first().innerText(),'batch 19');
  await click(second,'#mail-older');
  await click(second,'.mail-message button:text-is("Reply")');
  await second.fill('#mail-text','Reply to first message');
  await click(second,'#mail-send');
  assert.equal(await second.locator('#mail-latest').count(),0);
  assert.equal(await second.locator('.mail-message').count(),20);
  assert.equal(await second.locator('.mail-message p').first().innerText(),'Reply to first message');
  await b.setViewportSize({width:320,height:680});
  await refresh(b);
  await checkWidth(b);
  console.log('✓ Older messages, reply across pages and a 320px mobile screen');

  // A login change in another tab must not submit a stale form as the
  // newly signed-in account. The server checks the account on each write.
  await web(b,'key/login',{key:firstKey});
  await b.fill('#mail-text','This draft must stay in the original account');
  await b.click('#mail-send');
  await b.locator('#key-options').waitFor();
  assert.equal(await b.locator('.mail-layout').count(),0);
  await click(a,'.mail-tools summary');
  await click(a,'#mail-block');
  await refresh(second);
  assert.equal(await second.locator('#mail-text,.mail-contact').count(),0);
  await click(a,'.mail-filters button:text-is("Blocked")');
  await click(a,'.mail-contact');
  await click(a,'#mail-unblock');
  assert.equal(await a.locator('.mail-contact').count(),0);
  await click(a,'.mail-settings summary');
  await click(a,'#mail-disable');
  await a.locator('#mail-enable').waitFor();
  // A previous deployment can return 404 for the new feature. The original
  // directory, device and security pages must still load independently.
  await second.route('**/api/account/mailbox',route=>route.fulfill({status:404,json:{error:'not_found'}}));
  await second.reload();
  await second.locator('#tab-devices').waitFor();
  assert.equal(await second.locator('#tab-mail').count(),0);
  await click(second,'#tab-friends');
  await second.locator('#friend-link').waitFor();
  for(const p of [a,second]){
    assert.equal(await p.evaluate(()=>Object.keys(localStorage).length+Object.keys(sessionStorage).length),0);
    await click(p,'#signout');
    assert.equal(await p.locator('.mail-id,.mail-message,.mail-card').count(),0);
  }
  assert.deepEqual(failures,[]);
  console.log('✓ Account block, unblock, opt-out, stale session protection, legacy directory and clean sign-out');
}finally{
  await browser?.close();
  await worker.close();
}
