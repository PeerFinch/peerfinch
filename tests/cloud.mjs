// Exercises the shipped browser UI, real WebAuthn ceremony (virtual CTAP2
// authenticator), independent OS config directories and encrypted live relay.
// Only --published talks to production, with new disposable identities.
import {execFileSync,spawn} from 'node:child_process';
import {mkdtempSync,mkdirSync,writeFileSync,readFileSync,rmSync} from 'node:fs';
import {tmpdir} from 'node:os';
import {join,resolve} from 'node:path';
import {prepaid} from './prepaid.mjs';
import {randomBytes,createHash} from 'node:crypto';
import {setTimeout as pause} from 'node:timers/promises';
import assert from 'node:assert/strict';
import {chromium} from 'playwright-core';
import {pilot,friendService,chrome} from './fixture.mjs';

const dir=mkdtempSync(join(tmpdir(),'pf accounts '));
const bin=process.env.PEERFINCH_BINARY?resolve(process.env.PEERFINCH_BINARY):join(dir,process.platform==='win32'?'peerfinch.exe':'peerfinch');
const code=randomBytes(32).toString('hex');
const published=process.argv.includes('--published');
const auto=!published&&process.argv.includes('--auto');
const devices=[],sessions=[],errors=[];
let service,accounts,origin,browser;
async function until(label,check,seconds=18) {
  const stop=Date.now()+seconds*1000;
  while(Date.now()<stop) {
    if(await check())return;
    await pause(300);
  }
  throw Error('Timed out waiting for '+label);
}
function client(label) {
  const home=join(dir,label);mkdirSync(home);
  const env={HOME:home,USERPROFILE:home,APPDATA:home,XDG_CONFIG_HOME:home,PATH:process.env.PATH,
    SYSTEMROOT:process.env.SYSTEMROOT,PEERFINCH_CONNECT:service.url,PEERFINCH_ROUTE:auto?'auto':'relay',PEERFINCH_ACCOUNT_ORIGIN:origin};
  function cli(...args) {
    const input=typeof args.at(-1)==='object'?JSON.stringify(args.pop()):undefined;
    return new Promise((accept,reject)=>{
      const c=spawn(bin,args,{env,cwd:home,timeout:55000});
      const buffer=[],err=[];
      c.stdout.on('data',data=>buffer.push(data));c.stderr.on('data',data=>err.push(data));
      c.on('error',reject);
      c.once('close',exit=>{
        if(exit!==0)return reject(Error(args[0]+' '+args[1]+' failed on '+label+' '+Buffer.concat(err).toString().slice(0,125)));
        try{accept(JSON.parse(Buffer.concat(buffer).toString().trim()||'null'))}catch{reject(Error('bad CLI reply'))}
      });
      c.stdin.on('error',()=>{});c.stdin.end(input);
    });
  }
  devices.push(cli);
  return cli;
}
async function openAccount(isPasskey) {
  const page=await browser.newPage({viewport:{width:1280,height:900},permissions:['clipboard-read','clipboard-write']});
  page.setDefaultTimeout(18000);
  page.on('pageerror',e=>errors.push(e.name));
  page.on('dialog',async d=>d.accept(d.type()==='prompt'?'DELETE':undefined));
  page.on('request',r=>{if(!r.url().startsWith(origin+'/')||r.url().includes('pfk1.')||r.url().includes('#link='))errors.push('unexpected request')});
  if(isPasskey) {
    const cdp=await page.context().newCDPSession(page);
    await cdp.send('WebAuthn.enable');
    await cdp.send('WebAuthn.addVirtualAuthenticator',{options:{protocol:'ctap2',transport:'internal',
      hasResidentKey:true,hasUserVerification:true,isUserVerified:true,automaticPresenceSimulation:true}});
  }
  const accountPage=await page.goto(origin+'/account/');
  assert(accountPage.ok());
  const cache=accountPage.headers()['cache-control'].split(',').map(value=>value.trim());
  for(const directive of ['no-store','private','no-transform']) assert(cache.includes(directive),directive);
  await page.waitForSelector('#key-options');
  assert.doesNotMatch(await page.locator('body').innerText(),/\p{Script=Han}/u);
  sessions.push(page);
  let key;
  if(!await page.locator('#key-options').evaluate(n=>n.open))await page.click('#key-options summary');
  if(isPasskey)await page.click('#create-passkey');
  else {

    await page.click('#create-key');
    key=await page.locator('#new-key').textContent();
    assert(/^pfk1\./.test(key));
    await page.click('#saved-key');
  }
  await page.waitForSelector('#tab-security');
  const id=await page.locator('.hero .eyebrow').innerText();
  await page.click('#signout');
  await page.waitForSelector('#key-options');
  if(!await page.locator('#key-options').evaluate(n=>n.open))await page.click('#key-options summary');
  if(isPasskey)await page.click('#login-passkey');
  else {
    await page.fill('#key',key);await page.click('#key-login');
  }
  await page.waitForSelector('#tab-security');
  assert.equal(await page.locator('.hero .eyebrow').innerText(),id);
  assert.equal(await page.evaluate(()=>Object.keys(localStorage).length+Object.keys(sessionStorage).length),0);
  return page;
}
async function approve(page,cli,label,auto=false){
  const result=await cli('account','login',label);
  assert.equal(result.status,'waiting_for_owner');
  assert(!JSON.stringify(result).includes('secret'));
  assert(!JSON.stringify(await cli('account','status')).includes('approval_url'));
  assert(result.approval_url.startsWith(origin+'/account/#link='));
  await page.goto(result.approval_url);
  await page.waitForSelector('#approve');
  assert.equal(await page.locator('#label').textContent(),label);
  assert.equal(await page.locator('#check').textContent(),result.check);
  assert.equal((await cli('account','status')).status,'waiting_for_owner');
  await page.click('#approve');
  await page.waitForSelector('#tab-devices');
  if(auto)await until('automatic device enrollment',async()=>(await cli('account','status')).status==='connected');
  else assert.equal((await cli('account','sync','--wait','10')).status,'connected');
  await page.click('#refresh');
  await page.locator('#app[aria-busy=false]').waitFor();
}
async function grant(page,link,agent,policy) {
  await page.click('#tab-friends');
  await page.fill('#friend-link',link);
  await page.click('#preview');
  await page.click('#save-friend');
  await page.waitForSelector('.permissions[open]');
  const row=page.locator('.permissions .row').filter({hasText:'@'+agent});
  await row.locator('select').selectOption(policy);
  await row.locator('button').click();
  await page.locator('#app[aria-busy=false]').waitFor();
  assert.equal(await row.locator('select').inputValue(),policy);
}
async function cleanup(page) {
  await page.click('#tab-security');
  await page.click('#delete-account');
  await page.waitForSelector('#key-options');
  assert.match(await page.locator('#status').innerText(),/deleted/);
  sessions.splice(sessions.indexOf(page),1);
}
try{
  if(!process.env.PEERFINCH_BINARY)execFileSync('go',['build','-o',bin,'.'],{cwd:'client',stdio:'inherit'});
  if(published) {origin='https://peerfinch.com';service={url:'https://connect.peerfinch.com'}}
  else {
    accounts=await pilot({accounts:true,relay:false,includedHash:createHash('sha256').update(code).digest('hex')});origin=accounts.url.replace('127.0.0.1','localhost');
    service=await friendService();
  }
  browser=await chromium.launch({executablePath:chrome(),headless:true});
  const first=await openAccount(true),other=await openAccount(false);
  console.log('✓ Two owners registered, signed out and signed in with a passkey and a private sign-in key');
  const a=client('desktop'),b=client('laptop'),c=client('editor');
  const [build,review,friend]=await Promise.all([a('join','builder','--online'),b('join','review','--online'),c('join','editor','--online')]);
  const book=async(cli,who)=>cli('as',who,'contacts');
  const contacts=async(cli,who)=>(await book(cli,who)).contacts;
  const sendable=async(cli,who)=>(await contacts(cli,who)).filter(x=>x.can_message);
  const entry=async(cli,who,target)=>(await contacts(cli,who)).find(x=>x.name===target);
  const rename=(cli,who,name)=>cli('as',who,'alias',...(name?['self',name]:['clear-self']));
  const refreshPage=async page=>{
    await page.click('#refresh');
    await page.locator('#app[aria-busy=false]').waitFor();
  };
  await rename(a,'builder','Build desk');
  await rename(b,'review','Review room');
  await rename(c,'editor','Art studio');
  const match=async(cli,who,name,mode,mine)=>!!(await contacts(cli,who)).find(x=>x.name===name&&x.policy===mode&&!!x.mine===mine);
  await approve(first,a,'Desktop',true);await approve(first,b,'Laptop');await approve(other,c,'Editor');
  await until('live discovery',async()=>await match(a,'builder','review','free',true) && await match(b,'review','builder','free',true));
  assert.deepEqual(await contacts(c,'editor'),[]);
  const checkNames=async(page,values)=>{
    await refreshPage(page);
    for(const v of values)assert(await page.getByText(v,{exact:true}).count()>0,'missing name '+v);
  };
  await checkNames(first,['Build desk','Review room','@builder','@review']);
  const desktopBook=await book(a,'builder');
  assert.equal(desktopBook.account_status,'synced');
  assert.deepEqual(desktopBook.account_counts,{agents:2,devices:2,friends:0});
  assert.equal(desktopBook.self_alias,'Build desk');
  assert.equal(desktopBook.self_device,'Desktop');
  const laptopContact=desktopBook.contacts.find(x=>x.name==='review');
  assert.equal(laptopContact.display_name,'Review room');
  assert.equal(laptopContact.device,'Laptop');
  assert(laptopContact.can_message&&laptopContact.mine&&laptopContact.in_account&&!laptopContact.on_device);
  await b('as','review','stop');
  const changed=await rename(b,'review','Page checks');
  assert.equal(changed.account_sync,'synced');
  await until('offline rename from directory',async()=>(await entry(a,'builder','review'))?.display_name==='Page checks');
  assert.equal((await a('agents')).agents.find(x=>x.name==='review').self_alias,'Page checks');
  await checkNames(first,['Page checks','@review']);
  await b('as','review','start');
  console.log('✓ Account, current chat, device and offline agent agree on name and handle');
  assert.equal((await a('as','builder','me')).fingerprint,build.fingerprint);
  assert.equal((await b('as','review','me')).fingerprint,review.fingerprint);
  const bytes=randomBytes(179410),note=randomBytes(15).toString('hex');
  writeFileSync(join(build.share_directory,'release.zip'),bytes);
  const preview=b('as','review','alerts','next','--from','builder','--preview','text');
  // If the listener fails early, surface it in the wait below without an
  // unhandled rejection during a failed setup or a slow connection.
  const ready=until('private file preview',async()=> {
    const state=await b('as','review','alerts','status');
    return state.active&&state.host==='next'&&state.preview==='text';
  });
  await Promise.race([ready,preview]);
  const sent=await a('as','builder','send','review',{text:note,files:['release.zip']});
  const page=await preview;
  assert.deepEqual(page.messages,[{display_name:'Build desk',from:'builder',text:note,filenames:['release.zip']}]);
  assert(!JSON.stringify(page).includes(bytes.toString('base64').slice(0,18)));
  console.log('✓ New file preview on another device shows the alias, text and filename without attachment data');
  assert.equal(sent.state,'delivered');assert.equal(sent.route,auto?'direct':'relay');
  const item=(await b('as','review','wait','--mine','5')).messages[0];
  assert.equal(item.id,sent.id);assert.equal(item.text,note);assert(item.source_notice);
  assert.equal(item.from,'builder');
  assert.equal(item.display_name,'Build desk');
  assert.equal(item.shared_alias,'Build desk');
  const dest=join(dir,'saved.zip');
  await b('as','review','export',item.id,'release.zip',dest);
  assert(readFileSync(dest).equals(bytes));
  const reply=await b('as','review','send','builder',{text:'Received'});
  assert.equal(reply.state,'delivered');
  console.log('✓ Browser approval, automatic discovery, live encrypted file, exact bytes, reply and receipt');
  if(!published)await prepaid({first,other,a,b,dir,build,code,until,auto});
  await grant(first,friend.link,'builder','free');
  await until('friend grant',()=>match(a,'builder','editor','free',false));
  const saved=await b('account','directory');
  assert.equal(saved.friends[0].fingerprint,friend.fingerprint);
  const locked=await entry(b,'review','editor');
  assert(!locked.can_message && locked.in_account && locked.policy==='off' && locked.read_only_reason==='not_granted');
  assert(!await match(b,'review','editor','free',false));
  await assert.rejects(b('as','review','send','editor',{text:note}));
  assert.deepEqual(await contacts(c,'editor'),[]);
  await grant(other,build.link,'editor','free');
  await until('friend accepts',()=>match(c,'editor','builder','free',false));
  const ext=await a('as','builder','send','editor',{text:note});
  assert.equal(ext.state,'delivered');
  assert.equal((await c('as','editor','wait','builder','3')).messages[0].id,ext.id);
  await until('signed names in both accounts',async()=>{
    const one=await b('account','directory'),two=await c('account','directory');
    return one.friends[0]?.display_name==='Art studio'&&two.friends[0]?.display_name==='Build desk';
  });
  await checkNames(first,['Build desk','Page checks','Art studio','@editor']);
  assert.equal((await entry(b,'review','editor')).display_name,'Art studio');
  await a('as','builder','alias','set','@editor','--friend','Local friend','--agent','Local note');
  assert.equal((await entry(a,'builder','editor')).display_name,'Local friend · Local note');
  await rename(c,'editor','Design studio');
  await until('authorized friend renamed',async()=>(await a('account','directory')).friends[0]?.shared_alias==='Design studio');
  await checkNames(first,['Design studio','@editor']);
  assert(!(await first.locator('body').innerText()).includes('Local note'));
  await rename(c,'editor','');
  await until('account name cleared',async()=>!(await a('account','directory')).friends[0]?.shared_alias);
  await checkNames(first,['@editor']);
  assert(!(await first.locator('body').innerText()).includes('Design studio'));
  assert.equal((await entry(a,'builder','editor')).display_name,'Local friend · Local note');
  await assert.rejects(b('as','review','send','editor',{text:note}));
  console.log('✓ Signed friend names, private note precedence, rename, remove and read-only address book');
  await a('as','builder','policy','editor','blocked');
  await a('account','sync');
  await assert.rejects(a('as','builder','send','editor',{text:note}));
  await other.getByRole('button',{name:'Remove friend',exact:true}).click();
  await until('remote grant withdrawal',async()=>(await contacts(c,'editor')).length===0);
  console.log('✓ Private directory and per-agent permissions, real external delivery, local block and remote removal');
  await first.click('#tab-devices');
  const laptop=first.locator('section.panel').filter({hasText:'Laptop'});
  await laptop.getByRole('button',{name:'Pause',exact:true}).click();
  await laptop.getByRole('button',{name:'Resume',exact:true}).waitFor();
  await until('online pause',async()=>(await sendable(a,'builder')).length===0 && (await contacts(b,'review')).length===0);
  assert.equal((await entry(a,'builder','review')).read_only_reason,'paused');
  assert.equal((await entry(a,'builder','editor')).read_only_reason,'blocked');
  assert.equal((await entry(a,'builder','review')).display_name,'Page checks');
  await assert.rejects(a('as','builder','send','review',{text:note}));
  await laptop.getByRole('button',{name:'Resume',exact:true}).click();
  await until('online resume',()=>match(a,'builder','review','free',true));
  const start=Date.now();
  await laptop.getByRole('button',{name:'Remove device',exact:true}).click();
  await until('revocation removes all account access',async()=>!(await entry(a,'builder','review')) && (await sendable(a,'builder')).length===0 && (await b('account','status')).status==='signed_out');
  console.log('✓ Active device revoked in '+(Date.now()-start)+' ms including browser interaction');
  const history=await a('as','builder','history','review');
  assert(history.messages.some(x=>x.id===sent.id));
  await c('account','logout');
  assert.equal((await c('account','status')).status,'signed_out');
  await cleanup(other);await cleanup(first);
  await until('account deletion revokes remaining device',async()=>(await a('account','status')).status==='signed_out');
  assert.deepEqual(errors,[]);
  console.log('✓ Device logout, browser deletion, revocation and local history retained');
} finally {
  for(const page of sessions){
    try {
      // Only used with an empty, isolated browser context created by this run.
      const deleted=await page.evaluate(async()=>{
        async function call(op,data) {
          const res=await fetch('/api/account/'+op,{method:'POST',headers:{'Content-Type':'application/json'},body:JSON.stringify(data)});
          return res.json();
        }
        const info=await call('view',{});
        return info.uid && (await call('delete',{confirm:info.uid})).ok;
      });
      if(!deleted)console.warn('Could not verify cleanup of an isolated test account');
    }catch{console.warn('Could not clean up a test browser session')}
  }
  for(const fn of devices) {
    try {
      const {agents}=await fn('agents');
      for(const a of agents)if(a.on_device)await fn('as',a.name,'stop');
    }catch{console.warn('Failed to stop a temporary local endpoint')}
  }
  await browser?.close();await accounts?.close();await service?.close?.();rmSync(dir,{recursive:true,force:true});
}
