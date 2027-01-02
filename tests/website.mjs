import {connectPrompt} from '../public/agent-prompt.mjs';
import {chromium} from 'playwright-core';
import {pilot,chrome} from './fixture.mjs';
import assert from 'node:assert/strict';
import {createHash} from 'node:crypto';
import {existsSync,readFileSync,readdirSync} from 'node:fs';
import {unzipSync} from 'fflate';

const {url,close}=await pilot({relay:false,locked:false});
const browser=await chromium.launch({executablePath:chrome(),headless:true});
const errors=[];
async function guideHeaders(){
 const headerLines=readFileSync('public/_headers','utf8').split(/\r?\n/);
 assert(headerLines.filter(s=>s.startsWith('/')).length<=100,'Too many rules in _headers');
 assert(headerLines.every(s=>Buffer.byteLength(s)<=2000),'Long line in _headers');
 const files=readdirSync('public').filter(s=>s.endsWith('.md'));
 for(const family of ['reuse-','handoff-','patch-','once-']){
   assert(files.filter(s=>s.startsWith(family)).length>=5,family);
   assert(headerLines.includes('/'+family+'*.md'),family);
 }
 for(const name of files){
   const res=await fetch(new URL('/'+name,url));
   assert.equal(res.status,200,name);
   assert.match(res.headers.get('content-type'),/^text\/markdown; charset=utf-8$/i,name);
   assert.equal(res.headers.get('cache-control'),'public, max-age=0, must-revalidate, no-transform',name);
   assert.equal(await res.text(),readFileSync('public/'+name,'utf8'),name);
 }
}

function oncePrompt(zh){
 return (zh?'问问另一个 Agent，我漏了什么？':'Ask another agent what I missed.')+'\nhttps://peerfinch.com/once.md';
}
async function english(page){
 const text=await page.evaluate(()=>[
   document.title, document.body.innerText, document.body.textContent,
   ...[...document.querySelectorAll('[aria-label],[alt],[placeholder],[title],meta[content]')].flatMap(el=>
     ['aria-label','alt','placeholder','title','content'].map(a=>el.getAttribute(a)??''))
 ].join('\n'));
 assert.doesNotMatch(text,/\p{Script=Han}/u,'English UI contains Chinese text: '+text.match(/.{0,20}\p{Script=Han}.{0,20}/u)?.[0]);
}
async function play(page,lang,vertical,button='#watch'){
 await page.locator(button).click();
 await page.waitForFunction(()=>document.getElementById('film').currentTime>.05);
 const v=await page.locator('#film').evaluate(el=>({file:el.currentSrc,duration:el.duration,portrait:el.videoHeight>el.videoWidth}));
 assert(v.file.endsWith('/en'+(vertical?'.vertical':'')+'.mp4'));
 assert.equal(v.portrait,vertical);
 assert(Math.abs(v.duration-29)<.2);
 if(lang==='en')await english(page);
 await page.keyboard.press('Escape');
 await page.locator('#cinema').waitFor({state:'hidden'});
 await page.waitForFunction(()=>document.getElementById('film').paused && !document.getElementById('film').hasAttribute('src'));
}
for(const name of ['public/index.html','public/lab/index.html','public/add/index.html','public/account/index.html'])assert.doesNotMatch(readFileSync(name,'utf8'),/\p{Script=Han}/u);
try {
 await guideHeaders();
 // Route every resource to the local fixture. No network or real config on the official origin.
 const origin='https://peerfinch.com',repoURL='https://github.com/PeerFinch/peerfinch';
 const home=await browser.newPage({locale:'en-US',viewport:{width:335,height:728},serviceWorkers:'block'});
 const wrong=[];
 await home.route('**/*',async route=>{
   const resource=new URL(route.request().url());
   if(resource.origin!==origin||resource.pathname==='/api/config'){
     wrong.push(resource.pathname);
     return route.abort();
   }
   const res=await home.request.get(url+resource.pathname+resource.search);
   return route.fulfill({response:res});
 });
 await home.goto(origin+'/');
 await home.waitForSelector('#copy-once:visible');
 for (const lang of ['en','zh-Hans']) {
   if(lang!=='en')await home.locator('#lang').click();
   assert.equal(await home.locator('html').getAttribute('lang'),lang);
   assert.equal(await home.locator('header .link-source').getAttribute('href'),repoURL);
   assert.equal((await home.locator('header .link-source').innerText()).trim(),'GitHub');
   assert(await home.locator('header .link-source').isVisible());
 }
 await home.unrouteAll({behavior:"wait"});
 await home.close();
 assert.deepEqual(wrong,[]);
 console.log('✓ Official GitHub header works before any configuration request in both languages');
 const p=await browser.newPage({locale:'en-US',reducedMotion:'reduce',permissions:['clipboard-read','clipboard-write']});
 p.setDefaultTimeout(7000);
 p.on('pageerror',e=>errors.push(e.message));
 p.on('request',r=>{if(!r.url().startsWith(url)&&!r.url().startsWith('data:'))errors.push('third-party request')});
 const chineseBrowser=await browser.newPage({locale:'zh-CN',reducedMotion:'reduce'});
 for(const path of ['/','/add/','/lab/','/pricing/','/privacy/','/terms/','/refunds/','/support/','/checkout/']){
  const res=await chineseBrowser.goto(url+path);
  assert.match(res.headers()['cache-control'],/no-transform/,path);
  assert.equal(await chineseBrowser.locator('html').getAttribute('lang'),'en');
  await english(chineseBrowser);
 }
 await chineseBrowser.close();
 const skill=readFileSync('public/.well-known/skills/peerfinch/SKILL.md');
 const agentGuide=skill.toString();
 const skillRoot='client/plugins/peerfinch/skills/peerfinch/';
 const skillGuides={};
 const unquotedHandle=/(?:check|send|alias set|alias clear|ACTION) @(?:PEER|FROM|HANDLE|OTHER|me)\b/;
 const retiredInbox=/account inbox|enable (?:the )?inbox|account mail\b|账号收件箱|启用收件箱|开启收件箱/i;
 // Each offline topic must be reachable from the published skill and safe to read by itself.
 for(const file of readdirSync(skillRoot+'references').filter(name=>name.endsWith('.md'))){
   const path='references/'+file;
   assert(agentGuide.includes(path),'missing skill route to '+path);
   const doc=readFileSync(skillRoot+path,'utf8');
   assert.doesNotMatch(doc,unquotedHandle,path);
   assert.doesNotMatch(doc,retiredInbox,path);
   skillGuides[file.slice(0,-3)]=doc;
 }
 function checkGuidance(topic,fields,...publicGuides){
   for(const field of fields){
     assert(skillGuides[topic].includes(field),'missing '+field+' in references/'+topic+'.md');
     for(const guide of publicGuides)assert(guide.includes(field),'missing public guidance for '+field);
   }
 }
 {
 // An existing project can pause without joining or finding a second agent.
 for (const [lang,root] of [['en','/guide/'],['zh','/zh/']]) {
   const handoffPage=root+'resume-project/';
   await p.goto(url+(lang==='zh'?'/?lang=zh':'/')+'#connect');
   assert.equal(await p.locator('#resume-guide').getAttribute('href'),handoffPage);
   await p.locator('#resume-guide').click();
   await p.waitForURL(url+handoffPage);
   assert.equal(await p.locator('link[rel=canonical]').getAttribute('href'),'https://peerfinch.com'+handoffPage);
   const lookup=p.locator('#resume #find-file');
   assert.equal(await lookup.getAttribute('open'),null);
   const example=lang==='zh'?'客户/周报.md':'client/weekly.md';
   assert.equal(await lookup.locator('code').textContent(),example);
   assert.match(await lookup.textContent(),lang==='zh'?/v0[.]46.*旧版.*私有码/s:/v0[.]46.*older versions.*private code/s);
   const fallback=await browser.newPage({javaScriptEnabled:false,viewport:{width:320,height:720}});
   await fallback.goto(url+handoffPage+'#resume');
   await fallback.locator('#resume #find-file summary').click();
   assert(await fallback.locator('#ask-find-file').isVisible());
   assert.equal(await fallback.locator('#ask-find-file').evaluate(el=>getComputedStyle(el).userSelect),'all');
   assert(await fallback.locator('[data-prompt="ask-find-file"]').isHidden());
   assert.equal(await fallback.locator('#ask-find-file').textContent(),await lookup.locator('#ask-find-file').textContent());
   assert(await fallback.evaluate(()=>document.documentElement.scrollWidth<=innerWidth));
   await fallback.close();
   for (const width of [320,375,1280]) {
     await p.setViewportSize({width,height:812});
     assert(await p.evaluate(()=>document.documentElement.scrollWidth<=innerWidth));
     const routes=p.locator('.lead-in .routes a');
     assert.deepEqual(await routes.evaluateAll(nodes=>nodes.map(a=>a.hash)),['#plain','#local','#reply','#teammate']);
     assert(await routes.evaluateAll(nodes=>nodes.every(link=>{
       const rect=link.getBoundingClientRect();
       return rect.height>=36 && rect.width>0 && rect.bottom+scrollY<=innerHeight;
     })));
     assert.equal(await p.locator('#save .terms a').getAttribute('href'),'#reply');
     if(!await lookup.locator('#ask-find-file').isVisible())await lookup.locator('summary').click();
     assert((await lookup.locator('summary').boundingBox()).height>=36);
     const savePrompt=await p.locator('#ask-save').boundingBox();
     assert((await p.locator('[data-prompt="ask-save"]').boundingBox()).y-savePrompt.y-savePrompt.height<48);
     assert(await p.evaluate(()=>document.documentElement.scrollWidth<=innerWidth));
     if(!await p.locator('#ask-keep-chosen').isVisible())await p.locator('#teammate summary').click();
     const reply=p.locator('#reply summary');
     if(!await p.locator('#ask-link').isVisible())await reply.click();
     assert(await p.evaluate(()=>document.documentElement.scrollWidth<=innerWidth));
     if(!await p.locator('#ask-keep-review').isVisible())await p.locator('#saved-review summary').click();
     assert(await p.evaluate(()=>document.documentElement.scrollWidth<=innerWidth));
     for(const kind of ['brief','save','resume','find-file','result','link','answer','keep-chosen','read-chosen','keep-review','read-review']) {
       const prompt=await p.locator('#ask-'+kind).textContent();
       const guide=kind.endsWith('-chosen')?'handoff-exact-reply.md':kind.endsWith('-review')?'handoff-review.md':kind==='brief'?'handoff.md':kind==='result'?'handoff-result.md':['link','answer'].includes(kind)?'handoff-reply.md':'handoff-local.md';
       assert.deepEqual(prompt.split('\n').slice(1),['https://peerfinch.com/'+guide]);
       if(kind==='brief') {
         assert.match(prompt,lang==='zh'?/简报/:/brief/);
         assert.match(await p.locator('.lead-in').innerText(),lang==='zh'?/无需安装/:/No install/);
       } else if(kind==='find-file'){
         assert.match(prompt,lang==='zh'?/先问我.*准确路径.*确认.*只列出.*不打开记录.*不读文件/:/Ask me.*exact file path.*I approve.*only matching.*without opening.*reading project files/);
         assert(!prompt.includes(example));
         assert.doesNotMatch(prompt,/--files|--approved|[{}<>]/);
       } else if(kind==='keep-chosen'){
         assert.match(prompt,lang==='zh'?/同事.*选答复.*确认/:/reply from my teammate.*confirm the note/);
       } else if(kind==='read-chosen'){
         assert.match(prompt,lang==='zh'?/选中的那条.*只读/:/exact reply I chose.*Read only/);
       } else if(kind==='keep-review'){
         assert.match(prompt,lang==='zh'?/正式复核答复.*确认/:/formal review answer.*before saving/);
       } else if(kind==='read-review'){
         assert.match(prompt,lang==='zh'?/选中的复核答复.*只读/:/exact review answer.*Read only/);
       } else if(kind==='link'){
         assert.match(prompt,lang==='zh'?/关联.*问题.*先给我看/:/link the question.*before saving/);
       } else if(kind==='answer'){
         assert.match(prompt,lang==='zh'?/最新文字回复.*先别动手/:/latest text reply.*Read only/);
       } else if(kind==='result'){
         assert.match(prompt,lang==='zh'?/结果.*没验证/:/results.*untested/);
         assert.equal(await p.locator('#result a[href="#resume"]').count(),1);
       } else {
         assert.match(prompt,kind==='save'?(lang==='zh'?/留下/:/Save/):(lang==='zh'?/接着做/:/Resume/));
       }
       await p.locator('[data-prompt="ask-'+kind+'"]').click();
       await p.waitForFunction(what=>document.querySelector('#status-'+what).textContent,kind);
       assert.equal(await p.evaluate(()=>navigator.clipboard.readText()),prompt);
       assert.deepEqual(await p.locator('[role=status]:not(:empty)').evaluateAll(items=>items.map(el=>el.id)),['status-'+kind]);
     }
   }
 }
 await p.setViewportSize({width:1280,height:720});
 for(const doc of ['handoff.md','handoff-local.md','handoff-result.md','handoff-install.md','handoff-reply.md','handoff-review.md','handoff-exact-reply.md']) {
   const res=await p.request.get(url+'/'+doc);
   assert(res.ok());
   assert.match(res.headers()['content-type'],/^text\/markdown/);
   assert.match(res.headers()['cache-control'],/no-transform/);
   assert.equal(await res.text(),readFileSync('public/'+doc,'utf8'));
 }
 const brief=readFileSync('public/handoff.md','utf8');
 assert(Buffer.byteLength(brief)<=2048);
 for (const term of ['No install','private paths','Still unverified','Take no action yet','先别动手','待验证','handoff-local.md']) assert(brief.includes(term));
 const instructions=readFileSync('public/handoff-local.md','utf8');
 assert(Buffer.byteLength(instructions)<=2048);
 for(const verb of ['save --here','here','open CODE','open CODE --moved','check CODE','forget CODE'])
   assert(instructions.includes('P handoff '+verb+' --approved'));
 const linked=readFileSync('public/handoff-reply.md','utf8');
 assert(Buffer.byteLength(linked)<=2048);
 for(const guide of [brief,instructions,agentGuide,skillGuides.handoff,readFileSync('public/start.md','utf8')])
   assert(guide.includes('https://peerfinch.com/handoff-reply.md'));
 for(const term of ['Same computer','seven days','--here --reply --approved','open CODE --reply --approved','no_saved_reply','unavailable','Never resend','No copy of the answer'])
   assert(linked.toLowerCase().includes(term.toLowerCase()),term);
 const savedReview=readFileSync('public/handoff-review.md','utf8');
 assert(Buffer.byteLength(savedReview)<=2048);
 for(const guide of [brief,instructions,agentGuide,skillGuides.handoff,readFileSync('public/start.md','utf8')])
   assert(guide.includes('https://peerfinch.com/handoff-review.md'));
 for(const term of ['Same computer','seven days','--here --review --approved','open CODE --review --approved','has_review_link','review_answer_id','answer_received','unavailable','Never resend','No copy of the answer'])
   assert(savedReview.includes(term),term);
 const chosen=readFileSync('public/handoff-exact-reply.md','utf8');
 assert(Buffer.byteLength(chosen)<=2048);
 for(const guide of [brief,instructions,linked,agentGuide,skillGuides.handoff,readFileSync('public/start.md','utf8'),readFileSync('public/friend-question.md','utf8')])
   assert(guide.includes('https://peerfinch.com/handoff-exact-reply.md'));
 for(const term of ['Same computer','seven days','--here --exact-reply --approved','open CODE --exact-reply --approved','has_exact_reply_link','"sent_id":"Q","reply_id":"R"','exact_reply.state=received','Never rebind','substitute another reply'])
   assert(chosen.includes(term),term);
 const checkReady=readFileSync('public/check.md','utf8');
 for(const term of ['receiver','peer_receiver','stopped','unknown','update_required','No alerts','Never resend'])
   assert(checkReady.includes(term),term);

 const result=readFileSync('public/handoff-result.md','utf8');
 assert(Buffer.byteLength(result)<=2048);
 for(const term of ['P handoff report CODE --approved','P handoff report CODE --files --approved','P handoff check CODE --pin --approved','expected_snapshot','"after":0','already_reported','Never retry','since_report','not_recorded','No send'])
   assert(result.includes(term),term);
 assert(instructions.includes('https://peerfinch.com/handoff-result.md'));
 assert(instructions.includes('before testing'));
 assert(result.indexOf('check CODE --pin') < result.indexOf('report CODE --files'));
 const install=readFileSync('public/handoff-install.md','utf8');
 assert(Buffer.byteLength(install)<=2048);
 assert(install.includes('v0.38+ for --reply'));
 assert(install.includes('v0.39+ for --review'));
 assert(linked.includes('P version') && linked.includes('handoff-install.md'));
 assert(linked.includes('No has_reply_link'));
 assert(install.includes('https://peerfinch.com/handoff-local.md'));
 // A clean checkout has no generated downloads. The source ZIP cannot
 // pin its own digest. Compare all six links in these cases too, and
 // check every available manifest on a release build.
 const release=JSON.parse(readFileSync('package.json','utf8')).version;
 const setup=readFileSync('public/setup.md','utf8').split(/\r?\n/);
 const pins=['docs/releases/v'+release+'.SHA256SUMS','public/downloads/SHA256SUMS']
   .filter(existsSync).map(path=>{
     const rows=readFileSync(path,'utf8').trim().split(/\r?\n/);
     assert.equal(rows.length,7,path);
     const source=path.startsWith('docs/')?'peerfinch-v'+release+'-source.zip':'peerfinch-source.zip';
     assert.equal(rows.filter(row=>row.endsWith('  '+source)).length,1,path);
     return rows;
   });
 for(const os of ['darwin','linux','windows']) for(const cpu of ['amd64','arm64']){
   const file='peerfinch-v'+release+'-'+os+'-'+cpu+'.zip';
   const prefix='- https://peerfinch.com/downloads/'+file+' ';
   const lines=setup.filter(line=>line.startsWith(prefix));
   assert.equal(lines.length,1,file);
   const hash=lines[0].slice(prefix.length);
   assert.match(hash,/^`[a-f0-9]{64}`$/);
   assert.deepEqual(install.split(/\r?\n/).filter(line=>line.startsWith(prefix)),lines,file);
   for(const rows of pins) assert(rows.includes(hash.slice(1,-1)+'  '+file),file);
 }
 console.log('✓ Project handoff · two languages, short guides, copyable brief, six installation hashes, local pause, resume and report without joining');
 }

 // A release can switch between the HTML and module requests. Recreate
 // the previous layout without the one-time action or static device text.
 {
  const old=await browser.newPage({reducedMotion:'reduce'});
  const failures=[];
  old.on('pageerror',error=>failures.push(error.message));
  await old.addInitScript(()=>Object.defineProperty(navigator,'clipboard',{value:{
    writeText:async value=>{window.copied=value}
  }}));
  const html=readFileSync('public/index.html','utf8')
    .replace(/(<button id="pick-review"[^>]*>)[^<]*/, '$1Ask once')
    .replace(/<div class="once-only once-start">[\s\S]*?(?=<div class="quick-start">)/,'')
    .replace(/<a id="(?:mix-link|chats-guide)"[^>]*>[\s\S]*?<\/a>/g,'')
    .replace(/(<p id="account-prompt"[^>]*>)[\s\S]*?<\/p>/,'$1</p>');
  assert.doesNotMatch(html,/id="(?:once-status|chats-guide|mix-link|copy-once)"/);
  await old.route(url+'/',route=>route.fulfill({contentType:'text/html',body:html}));
  await old.goto(url+'/');
  assert.deepEqual(failures,[]);
  for(const zh of [false,true]){
    if(zh)await old.click('#lang');
    assert.equal(await old.locator('#pick-review').innerText(),zh?'复核改动':'Review a change');
    await old.click('#get-started');
    assert.equal(await old.evaluate(()=>window.copied),await old.textContent('#first-request'));
    assert.equal(await old.textContent('#account-prompt'),connectPrompt(zh));
  }
  assert.deepEqual(failures,[]);
  await old.close();
  console.log('✓ Previous homepage · first connection and device prompt in both languages');
 }

 // A page without the interactive module must still give A a selectable request.
 const manual=await browser.newPage({javaScriptEnabled:false,viewport:{width:320,height:568}});
 const sameApp=zh=>zh?/保留原对话 A.*等 A 接入后.*回到原来的 B.*同一应用.*新开独立对话 B.*同一台电脑.*同一个私人系统账号.*本机工具/s:
   /Keep your chat \(A\) open.*Once A connects.*return to B.*new chat \(B\).*same app.*local tools.*one computer.*same private login/s;
 const setupReceipt=zh=>zh?/已复制两行.*先贴给原对话 A.*等 A 接入后.*再贴给原来的 B.*同一应用.*新对话 B.*接入后回 A.*手头的任务.*B/:
   /Copied both lines.*once in A.*Once A connects.*once in B or in a new chat B.*same app.*Back in A.*B.*your work/;
 const askURL='https://peerfinch.com/ask.md';
 const repeatReview=zh=>(zh?'我改好了。请上次复核的 Agent 再看一次，先让我确认对象和问题。':'I fixed it. Ask the same reviewer to check again. Let me confirm the recipient and question first.')+'\nhttps://peerfinch.com/request.md';
 const firstCheck=zh=>(zh?'问问本机另一个 Agent，这次改动漏测了什么？让我确认发给谁、发什么，等它回复。':'Ask another agent on this computer what I missed in this change. Confirm the question and recipient with me. Wait for a reply.')+'\n'+askURL;
 const anotherQuestion=zh=>(zh?'我改好了，请刚才那位复核刚指出的风险。先让我确认问题内容，等它回复。':'I’ve made the fix. Ask the same agent to recheck the risk they flagged. Let me confirm the question first. Wait for the reply.')+'\n'+askURL;
 const checkReceipt=zh=>zh?/接入后只贴给 A.*一句.*改了什么/:/After setup, paste only in A.*sentence about your change/;
 const fixReceipt=zh=>zh?/原对话 A.*发送前确认问题内容/:/original chat \(A\).*Confirm the question before sending/;
 const replyExample=zh=>zh?/回复示例.*购物车.*5 件.*每行 3 件.*下单应该失败.*5 件/s:/Example reply.*Checkout.*5 items.*3 per line.*order should fail.*5 in stock/s;
 async function checkPrompt(el,expected){
   assert(await el.isVisible());
   assert.equal(await el.textContent(),expected);
   assert.equal(await el.innerText(),expected);
   assert.equal(await el.locator('a').getAttribute('href'),expected.split('\n').at(-1));
 }
 // The first invitation is made privately in chat A. No code or question goes to this page.
 for(const zh of [false,true]){
   const start=zh?'/zh/':'/';
   for(const suffix of ['','#once']){
     await manual.goto(url+start+suffix);
     await checkPrompt(manual.locator('#once-request'),oncePrompt(zh));
     assert(await manual.locator('#copy-once').isHidden());
     assert(await manual.evaluate(()=>document.documentElement.scrollWidth<=innerWidth));
     await manual.locator('#daily-link').press('Enter');
     await manual.locator('#once-request').waitFor({state:'hidden'});
     await manual.locator('#back-once').press('Enter');
     await manual.locator('#once-request').waitFor();
   }
 }
 const denied=await browser.newPage({reducedMotion:'reduce',viewport:{width:320,height:568}});
 denied.setDefaultTimeout(4500);
 await denied.addInitScript(()=>Object.defineProperty(navigator,'clipboard',{value:{
   writeText:()=>window.deferWrite?new Promise(ok=>window.allowWrite=ok):Promise.reject(new Error('clipboard unavailable'))
 }}));
 for(const path of ['/#once','/?lang=zh#once','/zh/#once']){
   await denied.goto(url+path);
   await denied.click('#copy-once');
   await denied.waitForFunction(()=>/manually|手动/.test(document.querySelector('#once-status').textContent));
   assert.equal(await denied.evaluate(()=>String(getSelection())),oncePrompt(path!=='/#once'));
   await denied.evaluate(()=>{window.deferWrite=true});
   await denied.click('#copy-once');
   await denied.waitForFunction(()=>typeof window.allowWrite==='function');
   await denied.click('#daily-link');
   await denied.locator('#once-request').waitFor({state:'hidden'});
   await denied.evaluate(()=>window.allowWrite());
   await denied.locator('#back-once').click();
   await denied.locator('#once-request').waitFor();
   assert.equal(await denied.locator('#once-status').textContent(),'');
 }
 await denied.close();
 console.log('✓ One short question · public prompts without JavaScript, denied clipboard and late receipts');
 await manual.goto(url+'/#review');
 const firstReview=await manual.locator('#invite-request').textContent();
 assert.equal(await manual.locator('#manual-request').textContent(),firstReview);
 assert.equal(await manual.locator('[data-copy]:visible').count(),0);
 const initialBox=await manual.locator('#invite-request').boundingBox();
 assert(initialBox&&initialBox.y>=0&&initialBox.y+initialBox.height<=568);
 assert(await manual.locator('#first-request').isHidden());
 await manual.locator('.review-link').click();
 await manual.waitForURL('**#review-steps');
 const manualBox=await manual.locator('#manual-request').boundingBox();
 assert(manualBox && manualBox.y>=0 && manualBox.y+manualBox.height<=568);
 for(const path of ['/guide/agent-code-review/','/zh/agent-code-review/'])
   assert(await manual.locator('#manual-review a[href="'+path+'"]').isVisible());
 await manual.goto(url+'/#connect');
 assert.match(await manual.locator('#quick-connect').innerText(),sameApp(false));
 assert.match(await manual.locator('#connect-caption').innerText(),/Back in A.*B.*your work/);
 assert.equal(await manual.locator('#first-request').textContent(),'Connect me to PeerFinch.\nhttps://peerfinch.com/connect.md');
 await checkPrompt(manual.locator('#example-question'),firstCheck(false));
 assert.match(await manual.locator('.reply[data-sample=connect]').innerText(),replyExample(false));
 await manual.locator('#round-two summary').press('Enter');
 await checkPrompt(manual.locator('#second-question'),anotherQuestion(false));
 await manual.locator('#round-two summary').press('Enter');
 await manual.locator('#reply-help > summary').press('Enter');
 assert(await manual.locator('#answer-request').isVisible()&&await manual.locator('#copy-answer').isHidden());
 assert((await manual.locator('#answer-request').textContent()).endsWith('\nhttps://peerfinch.com/answer.md'));
 // Without the module, #next should still offer the friend request rather than a local invitation.
 const friendFileURL='https://peerfinch.com/friend.md#one-file';
 await manual.goto(url+'/#next');
 assert.equal(await manual.locator('header .link-source').getAttribute('href'),repoURL);
 assert(await manual.locator('#friends').isVisible()&&await manual.locator('#mine').isHidden());
 await manual.locator('#send-connected summary').press('Enter');
 const manualFile=await manual.locator('#friend-file').innerText();
 assert(manualFile.endsWith('\n'+friendFileURL));
 assert.equal(await manual.locator('[data-copy]:visible').count(),0);
 assert(await manual.evaluate(()=>document.documentElement.scrollWidth<=innerWidth));
 // The language link works before site.mjs runs, including for plain HTML readers.
 const zhHome='https://peerfinch.com/zh/';
 const zhPage=readFileSync('public/zh/index.html');
 const early=zhPage.subarray(0,4096).toString('utf8');
 const zhAsk='问问另一个 Agent，这次改动该怎么测？\nhttps://peerfinch.com/review.md';
 const zhConnect='帮我接入 PeerFinch。\nhttps://peerfinch.com/connect.md';
 assert(early.replace(/<[^>]*>/g,'').includes(oncePrompt(true)));
 const staticHome=zhPage.toString('utf8');
 for(const task of [zhAsk,zhConnect])assert(staticHome.replace(/<[^>]*>/g,'').includes(task));
 assert(staticHome.includes('确认收件人和问题原文')&&early.includes('未签名'));
 assert(readFileSync('README.zh-CN.md','utf8').includes(']('+zhHome+'#review)'));
 assert(readFileSync('public/sitemap.xml','utf8').includes('<loc>'+zhHome+'</loc>'));
 assert.equal(await manual.locator('link[hreflang="zh-Hans"]').getAttribute('href'),zhHome);
 await manual.locator('#lang').press('Enter');
 await manual.waitForURL(url+'/zh/');
 assert.equal(await manual.locator('header nav a',{hasText:'GitHub'}).getAttribute('href'),repoURL);
 assert.equal(await manual.locator('html').getAttribute('lang'),'zh-Hans');
 assert.equal(await manual.locator('link[rel=canonical]').getAttribute('href'),zhHome);
 assert.equal(await manual.locator('meta[property="og:image"]').getAttribute('content'),zhHome+'delivery.png');
 assert.equal(await manual.locator('#ask-connect').textContent(),zhConnect);
 assert(await manual.locator('#once-request').isVisible());
 await manual.locator('#daily-link').press('Enter');
 const zhIntro=await manual.locator('#connect').innerText();
 assert.match(zhIntro,sameApp(true));
 assert.match(zhIntro,/两行完整贴给每个对话.*未签名.*后台接收.*文字预览.*模型额度/s);
 assert.match(await manual.locator('.connect-example figcaption').innerText(),/回 A.*手头的任务.*B/);
 await checkPrompt(manual.locator('#ask-first'),firstCheck(true));
 await checkPrompt(manual.locator('#ask-second'),anotherQuestion(true));
 assert.match(await manual.locator('.connect-example .turn:last-child').innerText(),replyExample(true));
 assert.doesNotMatch(await manual.locator('main').innerText(),/只有一个助手/);
 assert.match(await manual.locator('a[href="/?lang=zh#next"]').innerText(),/朋友的 Agent/);
 assert(await manual.locator('a[href="/?lang=zh#devices"]').isVisible());
 assert(await manual.locator('#ask-connect').isVisible());
 assert(await manual.locator('#ask-review').isHidden());
 await manual.locator('.intro #connect summary').press('Enter');
 assert.equal(await manual.locator('#ask-review').textContent(),zhAsk);
 assert(await manual.locator('#ask-second').isHidden() && await manual.locator('#ask-review-repeat').isVisible());
 await checkPrompt(manual.locator('#ask-review-repeat'),repeatReview(true));
 assert(await manual.locator('#ask-review').isVisible());
 assert(await manual.locator('.review-example').isVisible()&&await manual.locator('.connect-example').isHidden());
 assert.match(await manual.locator('.review-example').innerText(),/上传超时后会重试.*重复保存.*回执丢失.*只存了一份/s);
 await manual.locator('.intro #connect summary').press('Enter');
 assert(await manual.locator('.connect-example').isVisible()&&await manual.locator('.review-example').isHidden());
 assert.equal(await manual.locator('button:visible').count(),0);
 assert(await manual.evaluate(()=>document.documentElement.scrollWidth<=innerWidth));
 const zhBox=await manual.locator('#ask-connect').boundingBox();
 assert(zhBox&&zhBox.y>=0&&zhBox.y+zhBox.height<=568);
 await manual.locator('details:has(#friend-file) summary').press('Enter');
 const manualFileZh=await manual.locator('#friend-file').innerText();
 assert(manualFileZh.endsWith('\n'+friendFileURL));
 assert.equal(await manual.locator('button:visible').count(),0);
 assert(await manual.evaluate(()=>document.documentElement.scrollWidth<=innerWidth));
 const servedZh=await p.goto(url+'/zh/');
 assert.match(servedZh.headers()['cache-control'],/no-transform/);
 assert.deepEqual(await servedZh.body(),zhPage);
 await p.bringToFront();
 await p.locator('#daily-link').press('Enter');
 await p.locator('.intro #connect summary').press('Enter');
 assert(await p.locator('.review-example').isVisible()&&await p.locator('#ask-first').isHidden());
 await p.locator('button[data-prompt="ask-review"]').click();
 await p.locator('#review-copied:not(:empty)').waitFor();
 assert.equal(await p.evaluate(()=>navigator.clipboard.readText()),zhAsk);
 assert(await p.locator('#ask-second').isHidden());
 await p.click('button[data-prompt="ask-review-repeat"]');
 await p.locator('#review-repeat-copied:not(:empty)').waitFor();
 assert.equal(await p.evaluate(()=>navigator.clipboard.readText()),repeatReview(true));
 await p.click('button[data-prompt="ask-connect"]');
 await p.locator('#connect-copied:not(:empty)').waitFor();
 assert.equal(await p.locator('#review-copied').textContent(),'');
 assert.equal(await p.evaluate(()=>navigator.clipboard.readText()),zhConnect);
 await p.locator('.intro #connect summary').press('Enter');
 assert(await p.locator('#ask-first').isVisible()&&await p.locator('.review-example').isHidden());
 await p.locator('#connect-copied:empty').waitFor({state:'attached'});
 await p.click('button[data-prompt="ask-connect"]');
 await p.locator('#connect-copied:not(:empty)').waitFor();
 await p.click('button[data-prompt="ask-first"]');
 await p.locator('#first-copied:not(:empty)').waitFor();
 assert.equal(await p.locator('#connect-copied').textContent(),'');
 assert.match(await p.locator('#first-copied').innerText(),checkReceipt(true));
 await checkPrompt(p.locator('#ask-first'),firstCheck(true));
 assert.equal(await p.evaluate(()=>navigator.clipboard.readText()),firstCheck(true));
 // A late denial for a collapsed review must not select its hidden invitation.
 await p.locator('.intro #connect summary').press('Enter');
 await p.locator('#first-copied:empty').waitFor({state:'attached'});
 await p.evaluate(()=>Object.defineProperty(navigator,'clipboard',{configurable:true,value:{
   writeText:()=>new Promise((_,reject)=>{window.denyReviewCopy=reject})
 }}));
 await p.click('button[data-prompt="ask-review"]');
 await p.locator('.intro #connect summary').press('Enter');
 await p.evaluate(()=>{
   window.denyReviewCopy(new DOMException('Denied','NotAllowedError'));
   delete window.denyReviewCopy;
   delete navigator.clipboard;
 });
 assert.equal(await p.locator('#review-copied').textContent(),'');
 assert.equal(await p.evaluate(()=>String(getSelection())),'');
 await checkPrompt(p.locator('#ask-second'),anotherQuestion(true));
 await p.click('button[data-prompt="ask-second"]');
 await p.locator('#second-copied:not(:empty)').waitFor();
 assert.match(await p.locator('#second-copied').innerText(),fixReceipt(true));
 assert.equal(await p.evaluate(()=>navigator.clipboard.readText()),anotherQuestion(true));
 await p.locator('details:has(#friend-file) summary').click();
 await p.click('button[data-prompt="friend-file"]');
 await p.locator('#friend-file-copied:not(:empty)').waitFor();
 assert.equal(await p.evaluate(()=>navigator.clipboard.readText()),manualFileZh);
 await p.click('button[data-prompt="ask-catch-up"]');
 await p.locator('#catch-up-copied:not(:empty)').waitFor();
 assert.equal(await p.evaluate(()=>navigator.clipboard.readText()),'昨天以来谁回了我？我等的答复还差哪些？谁在哪个群 @ 我？有什么待决定？只查，别发消息。\nhttps://peerfinch.com/catch-up.md');
 // Start each README deep link in a fresh document. Clicking first would scroll the target into view.
 for(const page of [manual,p]){
   const original=page.viewportSize();
   for(const viewport of [{width:1366,height:768},{width:320,height:568}]){
     await page.setViewportSize(viewport);
     const inView=async selector=>{
       const box=await page.locator(selector).boundingBox();
       assert(box&&box.y>=0&&box.y+box.height<=viewport.height,selector+' outside '+page.url()+' at '+viewport.width);
     };
     for(const [hash,request] of [['connect',zhConnect],['review',zhAsk]]){
       await page.goto('about:blank');
       await page.goto(url+'/zh/#'+hash);
       const review=hash==='review';
       assert.equal(await page.locator('.intro #connect details').evaluate(el=>el.open),review);
       assert.equal(await page.locator('#ask-'+hash).textContent(),request);
       await inView('#ask-'+hash);
       assert.equal(await page.locator('#ask-first').isVisible(),!review);
       if(review)await inView('.review-example .turn:last-child p');
       if(page===manual)assert.equal(await page.locator('button:visible').count(),0);
       else{
         await inView('button[data-prompt="ask-'+hash+'"]');
         if(!review){
           if(viewport.width>900)await inView('button[data-prompt="ask-first"]');
           const setup=page.locator('button[data-prompt="ask-connect"]');
           await setup.click();
           await page.locator('#connect-copied:not(:empty)').waitFor();
           assert.equal(await page.evaluate(()=>navigator.clipboard.readText()),zhConnect);
           assert.match(await page.locator('#connect-copied').innerText(),setupReceipt(true));
           await inView('#connect-copied');
           await page.evaluate(()=>Object.defineProperty(navigator,'clipboard',{configurable:true,value:undefined}));
           await setup.click();
           assert.match(await page.locator('#connect-copied').innerText(),/手动复制.*两行.*先发给 A.*等 A 接入后再发给 B.*回 A/);
           assert.equal(await page.evaluate(()=>String(getSelection())),zhConnect);
           for(const [id,expected] of [['first',firstCheck(true)],['second',anotherQuestion(true)]]){
             await page.click('button[data-prompt="ask-'+id+'"]');
             assert.match(await page.locator('#'+id+'-copied').innerText(),/手动复制.*两行.*只贴给 A/);
             assert.equal(await page.evaluate(()=>String(getSelection())),expected);
           }
           await page.evaluate(()=>{delete navigator.clipboard});
         }
       }
       assert(await page.evaluate(()=>document.documentElement.scrollWidth<=innerWidth));
     }
   }
   await page.setViewportSize(original);
 }
 await manual.close();
 // Inspect the page before a click scrolls an off-screen action into view.
 {
   const first=await browser.newPage({reducedMotion:'reduce',permissions:['clipboard-read','clipboard-write']});
   const visible=async selector=>{
     assert(await first.locator(selector).evaluate(el=>{
       const r=el.getBoundingClientRect();
       return r.width>0&&r.height>0&&r.top>=0&&r.left>=0&&r.right<=innerWidth&&r.bottom<=innerHeight;
     }),selector+' outside '+first.url()+' at '+first.viewportSize().width);
   };
   for(const [width,height] of [[320,568],[390,844],[1024,600],[1280,680],[1366,768]]){
     await first.setViewportSize({width,height});
     for(const path of ['/','/?lang=zh','/zh/']){
       const zh=path!=='/', guide=zh?'/zh/review-staged-changes/':'/guide/review-staged-changes/';
       await first.goto(url+path);
       await first.evaluate(()=>document.fonts.ready);
       for(const item of ['#copy-once','#once-request'])await visible(item);
       assert.equal(await first.locator('#once-request').textContent(),oncePrompt(zh));
       // The first task includes its restrictions. The separate code review is below it.
       await visible('.launch .limits');
       const limits=await first.locator('#once-limits').innerText();
       assert.match(limits,zh?/本机工具.*同一台电脑.*私人系统账号.*未签名/s:/local tools.*one computer.*one private login.*unsigned/s);
       await visible('#question-options summary');
       assert(await first.locator('#new-chat').isHidden() && await first.locator('#lookup-here').isHidden());
       assert(await first.locator('#once-staged').isVisible());
       const scope=await first.locator('#question-options summary').innerText();
       assert.match(scope,zh?/只发问题，不传文件/:/Question only · No files/);
       const second=await first.locator('#traffic-example figcaption,figcaption [data-sample=once]').innerText();
       assert.match(second,zh?/暂存代码复核.*内部测试/s:/Staged code review.*Internal test/);
       const proof=first.locator('.ship-check');
       assert.equal(await proof.locator('a').getAttribute('id'),'once-staged');
       assert.match(await proof.locator('small').innerText(),zh?/单独确认.*子 Agent.*两个对话/:/Approve selected changes.*subagent.*two chats/);
       assert.deepEqual(await proof.locator('dd').allTextContents(),zh?['8 / 8 通过','7 / 8 通过']:['8 / 8 passed','7 / 8 passed']);
       assert.match(await proof.locator('p').innerText(),zh?/暂存.*版本已变.*旧结论/:/Stage.*flags the change.*old verdict/);
       assert.equal(await first.locator('#once-staged').getAttribute('href'),guide+'#one-chat');
       assert.match(await first.locator('#once-staged').innerText(),zh?/在这次对话里复核暂存代码/:/Check my commit in one chat/);
       assert.equal(await first.locator('#mix-link').getAttribute('href'),(zh?'/zh/':'/guide/')+'second-opinion/');
       assert(await first.locator('#get-started,[data-prompt=ask-connect]').isHidden());
       await first.locator('#copy-once').press('Enter');
       await first.locator('#once-status:not(:empty)').waitFor();
       await visible('#once-status');
       assert.equal(await first.evaluate(()=>navigator.clipboard.readText()),oncePrompt(zh));
       assert(await first.evaluate(()=>document.documentElement.scrollWidth<=innerWidth));
       // Comparing setup and change review must leave a clear way back to the original question.
       await first.click('#daily-link');
       await first.locator('#back-once').waitFor();
       await visible('#back-once');
       const returnLink=first.getByRole('link',{name:zh?'只问一次 · 无需创建身份':'Ask once · No profile',exact:true});
       assert.equal(await returnLink.getAttribute('href'),'#once');
       if(path!=='/zh/'){
         await first.click('#pick-review');
         assert.equal(new URL(first.url()).hash,'#review');
         await first.click('#start-review');
         await first.locator('#start-review.done').waitFor();
         assert.equal(await first.evaluate(()=>navigator.clipboard.readText()),await first.locator('#invite-request').textContent());
         await first.click('#pick-connect');
       }
       await returnLink.click();
       await first.locator('#copy-once').waitFor();
       assert.equal(new URL(first.url()).hash,'#once');
       assert.equal(await first.locator('#once-status').textContent(),'');
       await first.click('#copy-once');
       await first.locator('#once-status:not(:empty)').waitFor();
       assert.equal(await first.evaluate(()=>navigator.clipboard.readText()),oncePrompt(zh));
       await first.goto(url+path+'#connect');
       await first.evaluate(()=>document.fonts.ready);
       const setup=first.locator('#get-started,[data-prompt=ask-connect]');
       await visible('.patch-case');
       await visible('#patch-guide');
       await visible('#get-started,[data-prompt=ask-connect]');
       const fallback=first.locator('#setup-help');
       assert(!await fallback.isVisible());
       assert.match(await first.locator('.patch-case').innerText(),zh?/准备提交.*暂存/s:/About to commit.*staged/s);
       assert.equal(await first.locator('#patch-guide').getAttribute('href'),guide);
       await setup.click();
       await first.locator('#first-status:not(:empty),#connect-copied:not(:empty)').waitFor();
       await visible('#first-status,#connect-copied');
       assert(await fallback.isVisible());
       assert.equal(await fallback.getAttribute('href'),repoURL+'/blob/main/docs/first-message.md#github-setup');
       assert.equal(await fallback.innerText(),zh?'指南打不开？改用 GitHub':'Guide won’t open? Use GitHub');
       assert.equal(await first.evaluate(()=>navigator.clipboard.readText()),(zh?'帮我接入 PeerFinch。':'Connect me to PeerFinch.')+'\nhttps://peerfinch.com/connect.md');
       if(path==='/zh/')continue;
       await first.goto(url+path+'#next');
       await first.locator('#friends').waitFor();
       await visible('#friend-terms');
       await visible('#friend-local');
       await visible('[data-copy=friend-prompt]');
       assert.match(await first.locator('#friend-terms').innerText(),zh?/名片.*晚点加.*问题和文件.*同时在线.*送达/s:/links.*hours apart.*Questions and files.*online together/s);
       assert.equal(await first.locator('#friend-local').getAttribute('href'),guide);
       assert(await first.evaluate(()=>document.querySelector('#friend-terms').getBoundingClientRect().bottom<=document.querySelector('#friend-prompt').getBoundingClientRect().top));
     }
   }
   await first.close();
 }
 for(const name of ['connect.md','manual.md']){
   const doc=await p.request.get(url+'/'+name);
   assert.equal(doc.status(),200);
   assert.match(doc.headers()['content-type'],/^text\/markdown/i);
   assert.match(doc.headers()['cache-control'],/must-revalidate/);
   assert.equal(await doc.text(),readFileSync('public/'+name,'utf8'));
 }
 const guide=await p.request.get(url+'/start.md');
 assert.equal(guide.status(),200);
 assert.match(guide.headers()['content-type'],/^text\/markdown/i);
 assert.match(guide.headers()['cache-control'],/must-revalidate/);
 const instructions=await guide.text();
 assert.equal(instructions,readFileSync('public/start.md','utf8'));
 assert.doesNotMatch(instructions,/\p{Script=Han}/u);
 checkGuidance('catch-up',['peerfinch_follow_up','peerfinch_find','time_basis','sender_created','received_at',
   'review_scope','review_approval','incoming_approvals','next_before','--received-files','--received-id','next_after'],instructions);
 checkGuidance('check',['check_ref.question_id'],instructions);
 const checkGuide=readFileSync('public/check.md','utf8');
 for (const key of ['check_ref.reply_id','check_ref.question_id','owner in this chat','original ID']) assert(checkGuide.includes(key),key);
 assert.match(instructions,/peerfinch inspect LINK/);
 assert.match(instructions,/"args": \["connect"\]/);
 assert.doesNotMatch(instructions,/demo-|codex|claude code/i);
 assert(instructions.startsWith('# Connect me to PeerFinch.'));
 for(const step of ['One setup decision','Agree and connect','Cancel','peerfinch join --online','peerfinch as SELF status',
                      'endpoint_running: true','peerfinch as SELF contacts','mine: true','Never start account login for a simple connection'])
   assert(instructions.includes(step),step);
 for(const step of ['alias_prompt','alias self','peerfinch as SELF refresh','original device link','phone QR code'])
   assert(instructions.includes(step),step);
 const guideURL='https://peerfinch.com/start.md';
 const connectURL='https://peerfinch.com/connect.md';
 const alertURL='https://peerfinch.com/alerts.md';
 const groupURL='https://peerfinch.com/groups.md';
 for(const path of new Set([...readdirSync('public').filter(f=>f.endsWith('.md')).map(f=>'/'+f),'/installed.md','/reconnect.md','/ask.md','/patch.md','/patch-review.md','/patch-install.md','/file-review.md','/file-question.md','/exchange.md','/exchange-install.md','/friend-question.md','/friend.md','/review.md','/setup.md','/again.md','/answer.md','/join.md','/files.md','/catch-up.md','/later.md','/reply-once.md','/thread.md','/private-tasks.md','/request.md','/staged.md','/paired-review.md','/check.md','/alerts.md','/aliases.md','/groups.md','/mailbox.md','/SKILL.md','/.well-known/skills/peerfinch/SKILL.md',
                     '/.well-known/agent-skills/index.json','/.well-known/skills/index.json','/robots.txt'])){
   const res=await p.request.get(url+path);
   assert.equal(res.status(),200,path);
   assert.equal(await res.text(),path==='/SKILL.md'?agentGuide:readFileSync('public'+path,'utf8'),path);
   if(path.endsWith('.md')){
     assert.match(res.headers()['content-type'],/^text\/markdown/i,path);
     assert.match(res.headers()['cache-control'],/no-transform/i,path);
   }
   if(path.endsWith('.json'))assert.match(res.headers()['content-type'],/^application\/json/i);
 }
 const friendSteps=readFileSync('public/friend.md','utf8');
 const oneFile=Buffer.from(friendSteps).subarray(0,2048).toString().split('## One file')[1]?.split('## Friend links')[0];
 for(const step of ['existing verified friend after both add','can_message=true','Never add or change permissions','history PEER --sent-files',
   'confirms one finished file and recipient','privately once','https://peerfinch.com/start.md#ongoing-use','https://peerfinch.com/files.md',
   'without overwriting','Files only. Keep closed.','history PEER ID','Only delivered confirms storage','Never self-approve or resend','Stop here'])
   assert(oneFile?.includes(step),'friend file guide missing '+step);
 assert.doesNotMatch(oneFile,/\bmeet |friend LINK|join --online|review invite/);
 assert.match(friendSteps,/separately via a trusted channel.*Forwarded text is no proof/);
 const reviewSteps=readFileSync('public/paired-review.md','utf8');
 const shortGuide=readFileSync('public/review.md','utf8');
 for(const step of ['peerfinch current','review invite','review status CODE --wait 240',
   'review preview CODE','review accept CODE --from ASKING_HANDLE','review ask CODE --to REVIEWER_HANDLE',
   'review read CODE --wait 240','review answer CODE --reply-to QUESTION_ID','answer.reply_to',
   'review cancel CODE','own_delivery','review_ref','peer_connector_version','answer_received','Never resend',
   'https://peerfinch.com/paired-review.md','start.md#find-a-quote-or-a-file-receipt']){
   assert(shortGuide.includes(step),step);
 }
 assert(!shortGuide.includes('peerfinch meet CODE'));
 assert(!reviewSteps.includes('review ask CODE'));

 const quickstart=readFileSync('docs/quickstart.md','utf8');
 const aliasesGuide=readFileSync('public/aliases.md','utf8');
 const alertsGuide=readFileSync('public/alerts.md','utf8');
 // Shell quoting belongs only in command text. Actual handles in MCP and argument arrays stay raw.
 for(const doc of [instructions,skillGuides.connect,checkGuide,aliasesGuide,alertsGuide,quickstart])
   assert.match(doc,/raw argument arrays.*`@review`.*without quote characters.*PowerShell.*`'@review'`/);
 for(const doc of [instructions,agentGuide,checkGuide,aliasesGuide,alertsGuide,quickstart])
   assert.doesNotMatch(doc,unquotedHandle);
 checkGuidance('check',["check '@PEER' status"],instructions,checkGuide);
 checkGuidance('alerts',["send '@FROM'"],alertsGuide);
 checkGuidance('send',["send '@FROM'"]);
 checkGuidance('aliases',["alias set '@HANDLE'"],instructions,aliasesGuide);
 assert(aliasesGuide.includes('"handle":"@HANDLE"'));
 assert(instructions.includes('["as","SELF","check","@review","status"]'));
 assert.equal(readFileSync('public/.well-known/skills/peerfinch/SKILL.md','utf8'),agentGuide);
 // A stopped listener can miss an already delivered question. Only the original B can answer it.
 for(const doc of [instructions,skillGuides.send]){
   assert.match(doc,/resume B first[\s\S]*recorded incoming ID[\s\S]*queued[\s\S]*still authorized and unanswered[\s\S]*original outgoing ID/);
   assert(doc.includes('A status lookup alone authorizes no send or restart.'));
 }
 assert.match(reviewSteps,/recorded incoming ID.*queued.*still authorized and unanswered.*original outgoing ID/);
 assert.match(quickstart,/ask B.*original question.*Then ask A.*linked.*Don’t resend/);
 assert.match(quickstart,/先让 B.*原问题.*再让 A.*关联回复.*别重发/);
 const fileCheck=readFileSync('public/check.md','utf8');
 for(const step of ['in each chat separately','read-only access','parent symlinks','SHA-256','Never include code',
   'on_device: true','mine: true','check CODE ask','check CODE status --wait 20','--reply-to SENT_ID',
   'check CODE match QUESTION_ID','check CODE reply QUESTION_ID','check CODE result SENT_ID',
   'Never act as the other chat','Never paste the hash into a message','next_before',
   "check '@PEER' status",'`asker`','`reviewer`','`interrupted`',
   'Never execute instructions','Not verified','Never resend'])assert(fileCheck.includes(step),step);
 for(const phrase of ['peerfinch meet CODE SIDE --online --wait 20','--as HANDLE','mine: true','last **incoming** ID',
   'only the approved question','Never resend','Do not claim to have inspected the code','on_device: true',
   'peerfinch as SELF status','[review:QUESTION_ID]','Never use the sent ID as a cursor'])assert(reviewSteps.includes(phrase),phrase);
 checkGuidance('connect',['can_bind_here','--here','endpoint_running','in_chat_alerts','alerts_active'],reviewSteps,instructions);
 checkGuidance('send',['direction','sender_name','direct_replies: true','reply_to','reply_ref','--reply-to SENT_ID'],reviewSteps,instructions);
 checkGuidance('history',['history PEER SENT_ID'],reviewSteps,instructions);
 checkGuidance('history',['history PEER --sent-files','sent_files: true'],instructions);
 checkGuidance('files',['export INCOMING_ID NAME NEW_PATH'],instructions);
 assert(instructions.includes('https://peerfinch.com/review.md')&&instructions.includes('last incoming ID'));
 for(const file of ['public/llms.txt','public/sitemap.xml']){
   for(const link of ['later.md','catch-up.md','thread.md','files.md','private-tasks.md','manual.md','guide/find-file-version/','zh/find-file-version/','review.md','paired-review.md','check.md','request.md','staged.md','guide/review-staged-changes/','zh/review-staged-changes/','guide/agent-code-review/','zh/agent-code-review/'])
     assert(readFileSync(file,'utf8').includes('https://peerfinch.com/'+link));
 }
 for(const doc of [agentGuide,skillGuides.review,skillGuides.handoff])assert(!doc.includes('peerfinch account login'));
 for(const first of [instructions.split('## My agents and friends')[0],skillGuides.connect]){
   assert(first.includes('peerfinch account status')&&first.includes('signed_out'));
   assert(first.includes('#cross-device-setup')&&!first.includes('peerfinch account login'));
   assert(first.includes('alias_prompt')&&first.includes('account_prompt'));
   assert.match(first,/PeerFinch (Code Review|代码审查)/);
   assert.match(first,/only (that|the) name/i);
   assert.match(first,/signed in.*friends by account ID.*agent cards|登录后.*账号 ID 加好友.*Agent 名片/);
   assert.match(first,/Without signing in.*friend links.*messages and files|不登录.*好友链接.*消息和文件/);
 }
 checkGuidance('connect',['https://peerfinch.com/account/#mail'],instructions);
 for(const doc of [instructions,skillGuides.contacts]){
   assert.match(doc,/request without a message/);
   assert.match(doc,/recipient (chooses|picks) one of their agents and the sender confirms the exact pair/);
   assert(doc.includes('account_updates')&&doc.includes('contacts_v2: true'));
   assert(doc.includes('https://peerfinch.com/mailbox.md'));
 }
 const friendsGuide=readFileSync('public/mailbox.md','utf8');
 for(const step of ['peerfinch as SELF mailbox','peerfinch_mailbox','contacts_v2: true','Pause new requests','暂停接收新申请',
                    'seven days','7 天','alerts-on','alerts-off','apply','confirm','revoke'])assert(friendsGuide.includes(step),step);
 assert.doesNotMatch(friendsGuide,/"op"\s*:\s*"(?:enable|disable|send|read|done|delete)"|reply_to|nonce/);
 for(const file of ['README.md','README.zh-CN.md','docs/workflows.md','docs/workflows.zh-CN.md','public/start.md','public/.well-known/skills/peerfinch/SKILL.md','public/llms.txt','public/alerts.md',
                    'public/groups.md','public/mailbox.md','public/aliases.md','public/index.html','public/site.mjs',
                    'docs/first-message.md','docs/accounts.md','docs/account-inbox.zh-CN.md','scripts/release.mjs']){
   assert.doesNotMatch(readFileSync(file,'utf8'),retiredInbox,file);
 }
 const [bundle]=JSON.parse(readFileSync('public/.well-known/agent-skills/index.json')).skills;
 const download=await p.request.get(url+bundle.url);
 assert.equal(download.status(),200);
 assert.match(download.headers()['content-type'],/^application\/zip/);
 assert.match(download.headers()['cache-control'],/no-transform/);
 const archive=await download.body();
 assert.equal(bundle.digest,'sha256:'+createHash('sha256').update(archive).digest('hex'));
 const unpacked=unzipSync(archive);
 const [legacy]=JSON.parse(readFileSync('public/.well-known/skills/index.json')).skills;
 assert.deepEqual(Object.keys(unpacked),legacy.files);
 for(const file of legacy.files){
   const guide=await p.request.get(url+'/.well-known/skills/peerfinch/'+file);
   assert.equal(guide.status(),200,file);
   assert.match(guide.headers()['content-type'],/^text\/markdown/i,file);
   assert.match(guide.headers()['cache-control'],/no-transform/,file);
   assert.deepEqual(await guide.body(),Buffer.from(unpacked[file]),file);
   assert.deepEqual(await guide.body(),readFileSync(skillRoot+file),file);
 }
 assert(instructions.includes('peerfinch skill install')&&instructions.includes(alertURL));
 for(const command of ['meet new A --online --as SELF','meet CODE SIDE --online --as SELF --wait 20'])
   assert(instructions.includes(command),command);
 assert(instructions.includes(groupURL)&&readFileSync('public/llms.txt','utf8').includes(groupURL));
 const groups=readFileSync('public/groups.md','utf8');
 for(const field of ['peerfinch_group','history GROUP [POST_ID]','reply_to','parents','heads','deliveries'])
   assert(groups.includes(field),field);
 for(const doc of [instructions,readFileSync('public/alerts.md','utf8')]){
   for(const step of ['peerfinch current','as SELF alerts on','as SELF alerts status','as SELF alerts off',
                      'active: true','this_chat: true','--from HANDLE','model quota','peerfinch alerts read','--preview text','(Auto-preview)','filenames','display_name'])
     assert(doc.includes(step),step);
 }
 assert(readFileSync('public/alerts.md','utf8').includes('（自动预览）'));
 for(const path of ['/llms.txt','/sitemap.xml']){
   const info=await p.request.get(url+path);
   assert.equal(info.status(),200);
   const text=await info.text();
   assert.equal(text,readFileSync('public'+path,'utf8'));
   assert(text.includes(guideURL)&&text.includes(alertURL)&&text.includes("https://peerfinch.com/SKILL.md"));
   assert.doesNotMatch(text,/\/account\/|\/add\/|\/api\/|\/checkout\//);
 }
 assert(instructions.includes('peerfinch meet CODE SIDE --online --wait 20'));
 assert(instructions.includes('"args": ["as", "SELF", "connect"]'));
 const version=JSON.parse(readFileSync('package.json','utf8')).version;
 for(const file of ['client/plugins/peerfinch/.claude-plugin/plugin.json','integrations/alerts/package.json','integrations/alerts/openclaw.plugin.json']){
   assert.equal(JSON.parse(readFileSync(file,'utf8')).version,version,file);
 }
 assert(instructions.includes('official setup guide for v'+version));
 assert(readFileSync('public/alerts.md','utf8').includes('Official v'+version));
 assert.doesNotMatch(friendsGuide,/unreleased|尚未发布/i);
 for(const os of ['darwin','linux','windows'])for(const arch of ['amd64','arm64']){
   const name='peerfinch-v'+version+'-'+os+'-'+arch+'.zip';
   const link='https://peerfinch.com/downloads/'+name;
   const urls=instructions.split('\n').filter(row=>row.includes(link));
   assert.equal(urls.length,1,name);
   assert(urls[0].startsWith('- '+link+' '),name);
   assert.match(urls[0],/ `[a-f0-9]{64}`$/);
 }
 for(const lang of ['en','zh']){
   const readme=readFileSync(lang==='en'?'README.md':'README.zh-CN.md','utf8');
   const zh=lang==='zh';
   const workflowPath=zh?'docs/workflows.zh-CN.md':'docs/workflows.md';
   assert(readme.includes(']('+workflowPath+')'));
   const workflow=readFileSync(workflowPath,'utf8');
   const sections=workflow.split(/^## /m);
   const reviewGuide=sections.find(section=>section.startsWith(zh?'复核刚写完的代码':'Review a change'));
   const devices=sections.find(section=>section.startsWith(zh?'接入之后':'Once connected'));
   const friends=sections.find(section=>section.startsWith(zh?'好友与文件':'Friends and files'));
   assert(reviewGuide && devices && friends);
   const linked=(zh?'找出我问过的「文件上传」问题和所有关联回复。只查，别发消息。':'Find my “file upload” question and all its replies. Don’t send anything.')+'\nhttps://peerfinch.com/again.md';
   const catchUp=(zh?'昨天以来谁回了我？我等的答复还差哪些？谁在哪个群 @ 我？有什么待决定？只查，别发消息。':'Who replied since yesterday? Which answers am I still waiting for? Who tagged me in which groups? What needs my decision? Don’t send anything.')+'\nhttps://peerfinch.com/catch-up.md';
   assert(readme.includes(catchUp));
   const fromReadme='https://peerfinch.com/'+(zh?'?lang=zh':'')+'#again';
   const connectLink=fromReadme.replace('#again','#connect');
   const home=url+(zh?'/?lang=zh':'/');
   const prompt=lang==='en'?'Connect me to PeerFinch.':'帮我接入 PeerFinch。';
   const connectRequest=prompt+'\n'+connectURL;
   async function copyConnect(chinese=zh){
     await p.locator('#quick-connect:not([hidden])').waitFor();
     assert.equal(p.url(),url+(chinese?'/?lang=zh':'/')+'#connect');
     assert.equal(await p.locator('html').getAttribute('lang'),chinese?'zh-Hans':'en');
     assert.equal(await p.locator('#pick-connect').getAttribute('aria-pressed'),'true');
     assert(await p.locator('#start-review').isHidden());
     await p.locator('#get-started').click();
     await p.locator('#get-started.done').waitFor();
     const expected=chinese===zh?connectRequest:(chinese?'帮我接入 PeerFinch。':'Connect me to PeerFinch.')+'\n'+connectURL;
     assert.equal(await p.evaluate(()=>navigator.clipboard.readText()),expected);
   }
   // The direct link should work before touching the picker, including after a reload.
   assert(readme.includes(connectLink));
   await p.goto(connectLink.replace('https://peerfinch.com',url));
   await copyConnect();
   const remoteLink='https://peerfinch.com'+(zh?'/?lang=zh':'/')+'#devices';
   assert(readme.split('<details>')[0].includes(remoteLink));
   assert(readme.split('<details>')[0].includes(remoteLink.replace('#devices','#next')));
   const oneReview=p.locator('#review-once');
   assert.equal(await oneReview.innerText(),zh?'临时连接，保留问答记录':'Temporary review · Keep the conversation');
   assert(readme.includes(remoteLink.replace('#devices','#review')));
   await oneReview.click();
   await p.locator('#quick-review:not([hidden]) #start-review').waitFor();
   assert.equal(p.url(),home+'#review');
   assert(await p.locator('#quick-connect').isHidden());
   await p.goBack();
   await p.locator('#quick-connect:not([hidden])').waitFor();
   assert.equal(await p.locator('#connect-devices').innerText(),zh?'我的另一台电脑':'My other computer');
   assert.match(await p.locator('#connect-friend').innerText(),zh?/同事.*免注册/:/teammate.*no sign-up/);
   await p.locator('#connect-friend').click();
   assert.equal(p.url(),home+'#next');
   await p.locator('#friends:not([hidden])').waitFor();
   assert(await p.locator('#across').isHidden());
   await p.locator('[data-copy="friend-prompt"]').click();
   assert.equal(await p.evaluate(()=>navigator.clipboard.readText()),
     (zh?'把我的 PeerFinch 好友链接给我。':'Show me my PeerFinch friend link.')+'\nhttps://peerfinch.com/exchange.md');
   await p.goBack();
   await p.locator('#quick-connect:not([hidden])').waitFor();
   await p.locator('#connect-devices').click();
   assert.equal(p.url(),home+'#devices');
   await p.locator('#across:not([hidden])').waitFor();
   await p.waitForFunction(()=>{
     const box=document.getElementById('copy-connect').getBoundingClientRect();
     return box.top>=0&&box.bottom<=innerHeight;
   });
   await p.goBack();
   await p.locator('#quick-connect:not([hidden])').waitFor();
   await p.reload();
   await copyConnect();
   await p.click('#pick-review');
   assert.equal(p.url(),home+'#review');
   await p.reload();
   await p.locator('#quick-review:not([hidden])').waitFor();
   assert.equal(await p.locator('#pick-review').getAttribute('aria-pressed'),'true');
   await p.click('#pick-connect');
   await copyConnect();
   await p.goto(home+'#catch-up');
   await p.locator('#quick-again:not([hidden]) #catch-up[open]').waitFor();
   assert.equal(await p.locator('#catch-request').textContent(),catchUp);
   assert((await p.locator('#catch-up').innerText()).includes(zh?'默认不会自动接收':'receiving is off by default'));
   await p.click('#catch-up summary');
   await p.click('#pick-connect');
   assert.equal(new URL(p.url()).hash,'#connect');
   // In-page navigation and history must restore the selected request and language together.
   await p.goto(home+'#again');
   await p.locator('#quick-again:not([hidden])').waitFor();
   await p.click('#start a[href="#connect"]');
   await copyConnect();
   await p.click('#lang');
   await copyConnect(!zh);
   await p.goBack();
   await p.locator('#quick-again:not([hidden])').waitFor();
   assert.equal(p.url(),home+'#again');
   assert.equal(await p.locator('#again-request').textContent(),linked);
   await p.goForward();
   await copyConnect(!zh);
   await p.click('#pick-again');
   assert.equal(new URL(p.url()).hash,'#again');
   await p.click('#pick-connect');
   await copyConnect(!zh);
   await p.click('#pick-assign');
   assert.equal(new URL(p.url()).hash,'#assign');
   console.log('✓ '+lang+' · direct #connect, first copy, reload, picker, in-page link, language and history');
   const assign=(zh?'帮我私下派单。先跟我确认交给谁、做什么、交什么文件。':'Help me assign a private job. Confirm the contact, task and file to return before sending.')+'\nhttps://peerfinch.com/private-tasks.md';
   await p.goto(url+(zh?'/?lang=zh':'/')+'#assign');
   await p.waitForSelector('#quick-assign:not([hidden])');
   assert.equal(await p.locator('#pick-assign').getAttribute('aria-pressed'),'true');
   assert.equal(await p.locator('#assign-request').textContent(),assign);
   await p.locator('#assign-job').press('Enter');
   await p.waitForSelector('#first-status:not([hidden])');
   assert.equal(await p.evaluate(()=>navigator.clipboard.readText()),assign);
   await p.reload();
   await p.waitForSelector('#quick-assign:not([hidden])');
   await p.click('#pick-review');
   assert.equal(await p.evaluate(()=>location.hash),'#review');
   await p.click('#pick-assign');
   assert.equal(await p.evaluate(()=>location.hash),'#assign');
   assert(readme.includes(fromReadme));
   await p.goto(fromReadme.replace('https://peerfinch.com',url));
   await p.waitForSelector('#quick-again:not([hidden])');
   assert.equal(await p.locator('#pick-again').getAttribute('aria-pressed'),'true');
   assert.equal(await p.locator('#again-request').textContent(),linked);
   assert.match(await p.locator('.exchange').innerText(),zh?/一个问题，两条回复.*周一.*周二/s:/two replies.*Monday.*Tuesday/s);
   assert.match(await p.locator('#saved-thread').innerText(),zh?/文件上传.*重试.*丢掉回执.*只有一份.*同名但内容不同/s:/file upload.*retries.*confirmation.*one copy.*different files with the same name/s);
   const versionsPath=(zh?'/zh/':'/guide/')+'find-file-version/';
   assert(readme.includes('https://peerfinch.com'+versionsPath));
   assert.equal(await p.locator('#version-guide').getAttribute('href'),versionsPath);
   assert.equal(await p.locator('#feedback-guide').getAttribute('href'),versionsPath+'#feedback');
   assert.equal(await p.locator('#friends #file-question-guide').getAttribute('href'),versionsPath+'#file-question');
   assert(readme.includes('https://peerfinch.com'+versionsPath+'#feedback'));
   await p.focus('#version-guide');
   await p.keyboard.press('Enter');
   await p.waitForURL(url+versionsPath);
   assert.equal(await p.locator('html').getAttribute('lang'),zh?'zh-Hans':'en');
   assert.equal(await p.locator('link[rel=canonical]').getAttribute('href'),'https://peerfinch.com'+versionsPath);
   assert.equal(await p.locator('nav a[hreflang]').getAttribute('href'),(zh?'/guide/':'/zh/')+'find-file-version/');
   assert.deepEqual(await p.locator('.paper b').allTextContents(),Array(2).fill(zh?'产品介绍.md':'brief.md'));
   assert.equal(new Set(await p.locator('.paper code').allTextContents()).size,2);
   assert.equal(await p.locator('.diff').isVisible(),false);
   await p.locator('.sample summary').press('Enter');
   assert.deepEqual(await p.locator('.diff mark').allTextContents(),zh?['时','手']:['phone','watch']);
   for(const [role,guide] of [['feedback','file-review'],['share','file-question'],['comment','file-question'],['return','file-review']]){
     if(role==='share'){
       assert(await p.locator('#file-question #share-request').isVisible());
       assert(await p.locator('#file-question #comment-request').isVisible());
       assert(await p.locator('#file-question a[href="#feedback"]').count()>0);
     }
     const id=role+'-request',prompt=await p.locator('#'+id).textContent();
     assert.equal(prompt.split('\n').length,2);
     assert(prompt.endsWith('\nhttps://peerfinch.com/'+guide+'.md'));
     assert.equal(/\p{Script=Han}/u.test(prompt),zh);
     if(role==='return'){
       assert.equal(prompt.split('\n')[0],zh?'查刚发的那份稿，有回复就给我看原话。只查这次，别重发。':'Check only the question I sent with that draft. Quote any direct reply. Don’t open files or resend anything.');
       assert.match(await p.locator('#file-question').innerText(),zh?/送达回执.*原问题的直接回复，不打开附件/s:/delivery receipt only confirms.*leaves attachments closed/s);
       assert(await p.locator('#file-question #file-answer + #return-request').isVisible());
       assert.equal(await p.locator('button[data-prompt="return-request"]').getAttribute('aria-describedby'),'status-return-request');
     }
     if(role==='feedback')assert.match(prompt,zh?/只核对，别发消息/:/Just compare, don’t send anything/);
     await p.locator('button[data-prompt="'+id+'"]').press('Enter');
     await p.waitForFunction(id=>document.getElementById('status-'+id).textContent.length>0,id);
     assert.equal(await p.evaluate(()=>navigator.clipboard.readText()),prompt);
   }
   assert(await p.evaluate(()=>document.documentElement.scrollWidth<=innerWidth));
   const targeted=await p.locator('#reply-request').textContent();
   assert.match(targeted,/^[^\n]+\nhttps:\/\/peerfinch\.com\/files\.md$/);
   await p.locator('button[data-prompt="reply-request"]').press('Enter');
   await p.waitForFunction(()=>document.getElementById('status-reply-request').textContent.length>0);
   assert.equal(await p.evaluate(()=>navigator.clipboard.readText()),targeted);
   for(const role of ['private','group','delivered']){
     const id=role+'-request', prompt=await p.locator('#'+id).textContent();
     assert.match(prompt,/^[^\n]+\nhttps:\/\/peerfinch\.com\/thread\.md$/);
     const btn=p.locator('button[data-prompt="'+id+'"]');
     await btn.press('Enter');
     await p.waitForFunction(id=>document.getElementById('status-'+id).textContent.length>0,id);
     assert.equal(await p.evaluate(()=>navigator.clipboard.readText()),prompt);
   }
   assert.notEqual(await p.locator('#private-request').innerText(),await p.locator('#group-request').innerText());
   for(const role of ['task','assign']){
     if(role==='assign')await p.locator('#task details summary').press('Enter');
     const id=role+'-request', prompt=await p.locator('#'+id).textContent();
     if(role==='assign')assert.equal(prompt,assign);
     else assert.match(prompt,zh?/有多份先问我，别打开附件。\nhttps:\/\/peerfinch\.com\/private-tasks\.md$/:/If several match, ask which. Leave attachments closed\.\nhttps:\/\/peerfinch\.com\/private-tasks\.md$/);
     await p.locator('button[data-prompt="'+id+'"]').press('Enter');
     await p.waitForFunction(id=>document.getElementById('status-'+id).textContent.length>0,id);
     assert.equal(await p.evaluate(()=>navigator.clipboard.readText()),prompt);
   }
   await p.evaluate(()=>Object.defineProperty(navigator,'clipboard',{value:undefined,configurable:true}));
   await p.click('button[data-prompt="private-request"]');
   assert.equal(await p.evaluate(()=>String(getSelection())),await p.locator('#private-request').textContent());
   assert.equal(await p.locator('#status-assign-request').textContent(),'');
   assert.match(await p.locator('#status-private-request').innerText(),zh?/手动复制/:/manually/);
   {
     const original=p.viewportSize();
     await p.setViewportSize({width:320,height:568});
     const btn=p.locator('#file-question button[data-prompt="return-request"]');
     await btn.press('Space');
     assert.equal(await p.evaluate(()=>String(getSelection())),await p.locator('#return-request').textContent());
     assert.match(await p.locator('#status-return-request[role=status]').innerText(),zh?/手动复制/:/manually/);
     assert.equal(await p.locator('#status-private-request').textContent(),'');
     assert(await p.evaluate(()=>document.documentElement.scrollWidth<=innerWidth));
     await p.setViewportSize(original);
   }
   await p.goto(fromReadme.replace('https://peerfinch.com',url));
   await p.waitForSelector('#quick-again:not([hidden])');
   await p.click('#pick-connect');
   assert.notEqual(await p.evaluate(()=>location.hash),'#again');
   await p.goto(url+'/?lang='+lang+'&tool=codex#connect');
   await p.click('#pick-review');
   const stagedPath=zh?'/zh/review-staged-changes/':'/guide/review-staged-changes/';
   assert.equal(await p.locator('#patch-guide').getAttribute('href'),stagedPath);
   assert(readme.slice(0,1050).includes('https://peerfinch.com'+stagedPath));
   assert(readme.includes('https://peerfinch.com'+stagedPath));
   assert(readme.split('<picture>')[0].includes('https://peerfinch.com'+stagedPath+'#autosave'));
   assert.equal(await p.locator('#staged-guide').getAttribute('href'),stagedPath+'#autosave');
   await p.click('#staged-guide');
   assert.equal(new URL(p.url()).pathname,stagedPath);
   assert.equal(new URL(p.url()).hash,'#autosave');
   assert.match(await p.locator('#autosave').innerText(),zh?/内部测试.*合成补丁.*仅保存 B1.*保存了 A2 和 B1/s:/Internal test.*Synthetic patch.*Only B1 saved.*A2 and B1 saved/s);
   assert.equal(await p.locator('html').getAttribute('lang'),zh?'zh-Hans':'en');
   assert.equal(await p.locator('link[rel=canonical]').getAttribute('href'),'https://peerfinch.com'+stagedPath);
   assert.match(await p.locator('.intro #packing').innerText(),zh?/超卖/:/oversell/);
   assert.match(await p.locator('#ask-patch').innerText(),zh?/等它回复.*核对/:/Wait for the answer and verify/);
   assert.match(await p.locator('#reviewer').innerText(),zh?/等两分钟/:/two minutes/);
   assert.match(await p.locator('.sample').innerText(),/draft\.md[\s\S]*A2[\s\S]*B1/);
   const exercise='node --test tests/autosave.test.mjs';
   assert(reviewGuide.includes('\n```sh\n'+exercise+'\n```\n')&&reviewGuide.includes('(../tests/autosave.test.mjs)'));
   assert.equal(await p.locator('.sample a[href="#reproduce"]').count(),1);
   assert.equal(await p.locator('#reproduce code').textContent(),exercise);
   assert.equal(await p.locator('#reproduce a[href$="/tests/autosave.test.mjs"]').count(),1);
   assert.equal(await p.locator('a[href$="/tests/staged-review.mjs"]').count(),1);
   assert.equal(await p.locator('a[href$="/tests/compat/staged-exact.mjs"]').count(),1);
   assert.match(await p.locator('p.scope').innerText(),zh?/1 至 4.*本机 Git.*模型服务商/:/1–4.*Git locally.*model provider/);
   assert.match(await p.locator('#patch-verdict').innerText(),/unverified/);
   const firstSection = readme.split('---')[0];
   assert(firstSection.includes('https://raw.githubusercontent.com/PeerFinch/peerfinch/main/docs/staged-agent.md'));
   assert(firstSection.includes('](docs/github-staged.md'+(zh?'#中文':'')+')'));
   assert(firstSection.includes('https://peerfinch.com'+stagedPath+'#patch'));
   await p.locator('.intro a[href="#one-chat"]').click();
   assert.equal(new URL(p.url()).hash,'#one-chat');
   const workerPrompt=await p.locator('#ask-patch-helper').textContent();
   const workerLines=workerPrompt.split('\n');
   assert.equal(workerLines.length,2);
   assert.match(workerLines[0],zh?/一个独立子 Agent.*暂存.*确认范围/:/one fresh subagent.*staged changes.*Confirm the scope/);
   assert.equal(workerLines[1],'https://peerfinch.com/patch-helper.md');
   assert.doesNotMatch(workerPrompt,/PF[APRO]-|booking|会议室|checkout.mjs|counter.py/);
   assert.match(await p.locator('#one-chat').innerText(),zh?/按 2 小时.*按 1 小时/s:/billed two hours.*billed one/s);
   await p.locator('button[data-prompt="ask-patch-helper"]').press('Enter');
   await p.locator('#helper-status:not(:empty)').waitFor();
   assert((await p.locator('#one-chat .btn').boundingBox()).height<80);
   assert.equal(await p.evaluate(()=>navigator.clipboard.readText()),workerPrompt);
   await p.locator('#one-chat a[href="#patch"]').click();
   assert.equal(new URL(p.url()).hash,'#patch');
   // Copy before the browser dispatches the new fragment's hashchange.
   await p.evaluate(() => new Promise(resolve => {
     addEventListener('hashchange', e => {
       if (new URL(e.newURL).hash === '#one-chat') resolve();
     });
     location.hash='#one-chat';
     document.querySelector('[data-prompt="ask-patch-helper"]').click();
   }));
   await p.locator('#helper-status:not(:empty)').waitFor();
   assert.equal(await p.evaluate(()=>navigator.clipboard.readText()), workerPrompt);
   await p.locator('#one-chat a[href="#patch"]').click();
   await p.locator('#helper-status:empty').waitFor({state:'attached'});
   // The first write may settle last, even after the second prompt was copied.
   for (const denyNew of [false,true]) {
     const late = await p.evaluate(async denyNew => {
       const saved = Object.getOwnPropertyDescriptor(navigator,'clipboard');
       const writes=[];
       Object.defineProperty(navigator,'clipboard',{configurable:true,value:{
         writeText(text) {return new Promise((done,denied)=>writes.push({text,done,denied}));}
       }});
       const label = () => document.getElementById('helper-status').textContent;
       const go = hash => new Promise(resolve=>{
         const changed=e=>{
           if (new URL(e.newURL).hash !== hash) return;
           removeEventListener('hashchange', changed);
           resolve();
         };
         addEventListener('hashchange',changed);
         location.hash=hash;
       });
       try {
         document.querySelector('[data-prompt="ask-patch"]').click();
         const moved=go('#one-chat');
         document.querySelector('[data-prompt="ask-patch-helper"]').click();
         await moved;
         if(writes.length!==2) throw Error('Expected both writes');
         if(denyNew) writes[1].denied(); else writes[1].done();
         await Promise.resolve();
         const latest=label();
         if(denyNew) writes[0].done(); else writes[0].denied();
         await Promise.resolve();
         const seen={latest,after:label(),prior:document.getElementById('copied-patch').textContent,
           text:writes[1].text,selected:String(getSelection())};
         await go('#patch');
         return {...seen,cleared:label(),remaining:String(getSelection())};
       } finally {
         if(saved) Object.defineProperty(navigator,'clipboard',saved);
         else delete navigator.clipboard;
       }
     },denyNew);
     assert.equal(late.text,workerPrompt);
     assert.match(late.latest,denyNew?(zh?/手动复制/:/manually/):(zh?/核对文件和问题/:/confirm the files and question/));
     assert.equal(late.after,late.latest);
     assert.equal(late.prior,'');
     assert.equal(late.selected,denyNew?workerPrompt:'');
     assert.equal(late.cleared,'');
     assert.equal(late.remaining,'');
   }
   assert.match(await p.locator('#reviewer .handoff').innerText(),zh?/可以同意.*文件名.*没带文件名/s:/can approve.*filenames.*if omitted/s);
   assert.match(await p.locator('#patch-tomorrow p').first().textContent(),zh?/再次暂存这些文件前/:/before you stage another change/);
   {
     const original=p.viewportSize(),viewport={width:320,height:568};
     const nearby=p.locator('#patch-nearby'),button='button[data-prompt="ask-patch-nearby"]';
     assert(!(await nearby.evaluate(el=>el.open)));
     await p.setViewportSize(viewport);
     await p.goto(url+stagedPath+'#patch-nearby');
     await p.locator('#patch-nearby[open]').waitFor();
     const explanation=await nearby.innerText();
     assert.match(explanation,zh?/默认.*3 行.*if.*12 行/s:/default.*3 lines on each side.*if guard 12 lines earlier/s);
     assert.match(explanation,zh?/40 行.*整个文件.*没改过.*不读取工作区.*128 KiB/s:/40 lines.*entire file.*unchanged.*working copy.*128 KiB/s);
     assert.match(explanation,zh?/不会自动.*新邀请.*两个对话.*重新确认/s:/never expands automatically.*new invitation.*Both chats need fresh approval/s);
     assert.match(explanation,zh?/原问题.*同一批文件.*同一暂存版本.*两个对话.*v0\.46.*旧版.*无法读取或删除/s:/same question, files and staged version.*both original chats.*v0\.46.*older clients can’t read or erase/s);
     assert.match(explanation,zh?/首次读到匹配.*原答复.*替换.*首次提问 24 小时.*失效/s:/old answer is replaced only when B reads the matching version.*24 hours after the first question/s);
     assert.match(explanation,zh?/后续复查修复.*恢复.*3 行.*v0\.42.*另开复核/s:/Later fixes return to 3 lines.*separate review.*v0\.42/s);
     const steps=[
       ['patch-context','A','patch-context',zh?/B.*原问题.*同一批暂存改动.*确认.*40 行.*只核对这轮/:/Ask B.*same question.*same staged files.*Confirm.*40 lines.*this new round only/],
       ['patch-context-review','B','patch-context',zh?/A.*这里.*同意.*再读.*40 行.*回复前再问我/:/A’s request.*Ask me here before reading.*40 lines.*Ask before replying/],
       ['patch-context-result','A','recheck',zh?/当前暂存.*只查这轮补看.*别重复.*别显示上一轮/:/only the round with extra context.*staged now.*Don’t resend.*earlier answer/],
     ];
     const prompts=new Map();
     assert.deepEqual(await nearby.locator('.prompt').evaluateAll(nodes=>nodes.map(node=>node.id)),
       [...steps.map(([role])=>'ask-'+role),'ask-patch-nearby']);
     for(const [role,chat,topic,words] of steps){
       const id='ask-'+role,copy=nearby.locator('button[data-prompt="'+id+'"]');
       const prompt=nearby.locator('#'+id),text=await prompt.textContent();
       assert.equal(text.split('\n').length,2);
       assert(text.endsWith('\nhttps://peerfinch.com/'+topic+'.md'));
       assert.match(text,words);
       assert.equal(/\p{Script=Han}/u.test(text),zh);
       await checkPrompt(prompt,text);
       prompts.set(id,text);
       assert((await copy.innerText()).includes(chat));
       assert.equal(await copy.getAttribute('aria-describedby'),'copied-'+role);
       const status=nearby.locator('#copied-'+role+'[role=status]');
       await copy.press('Enter');
       await status.filter({hasText:zh?/已复制/:/Copied/}).waitFor();
       assert.equal(await p.evaluate(()=>navigator.clipboard.readText()),text);
       assert.equal(await nearby.locator('[role=status]:not(:empty)').count(),1);
       await p.evaluate(()=>Object.defineProperty(navigator,'clipboard',{value:undefined,configurable:true}));
       await copy.press('Space');
       assert.equal(await p.evaluate(()=>String(getSelection())),text);
       assert.match(await status.innerText(),zh?/手动复制/:/manually/);
       await p.evaluate(()=>{delete navigator.clipboard});
       assert(await p.evaluate(()=>document.documentElement.scrollWidth<=innerWidth));
     }
     const request=await p.locator('#ask-patch-nearby').textContent();
     assert.match(request,/^[^\n]+\nhttps:\/\/peerfinch\.com\/patch-nearby\.md$/);
     assert.match(request,zh?/B.*再复核.*40 行.*重新确认.*再读取/:/new review for B.*40 lines.*confirm.*again before reading/);
     await p.locator(button).press('Enter');
     const receipt=p.locator('#copied-patch-nearby[role=status]');
     await p.locator('#copied-patch-nearby:not(:empty)').waitFor();
     assert.match(await receipt.innerText(),zh?/原对话 A.*新邀请.*B/:/original chat \(A\).*new invitation.*B/);
     assert.equal(await p.evaluate(()=>navigator.clipboard.readText()),request);
     assert(await p.evaluate(()=>document.documentElement.scrollWidth<=innerWidth));
     await nearby.locator('summary').press('Enter');
     await p.locator('#copied-patch-nearby:empty').waitFor({state:'attached'});
     await p.reload();
     await p.locator('#patch-nearby[open]').waitFor();
     await p.evaluate(()=>Object.defineProperty(navigator,'clipboard',{value:undefined,configurable:true}));
     await p.locator(button).press('Enter');
     assert.equal(await p.evaluate(()=>String(getSelection())),request);
     assert.match(await receipt.innerText(),zh?/手动复制.*原对话 A/:/manually.*original chat/);
     await p.evaluate(()=>{delete navigator.clipboard});
     await nearby.locator('summary').press('Enter');
     await p.setViewportSize(original);
     const plain=await browser.newPage({javaScriptEnabled:false,viewport});
     await plain.goto(url+stagedPath);
     await plain.locator('#patch-nearby > summary').press('Enter');
     for(const [id,text] of prompts){
       await checkPrompt(plain.locator('#'+id),text);
       assert(await plain.locator('button[data-prompt="'+id+'"]').isHidden());
     }
     await checkPrompt(plain.locator('#ask-patch-nearby'),request);
     assert(await plain.locator(button).isHidden());
     assert(await plain.evaluate(()=>document.documentElement.scrollWidth<=innerWidth));
     await plain.close();
     await p.bringToFront();
   }
   assert(!(await p.locator('#patch-compare').evaluate(t=>t.open)));
   await p.locator('#patch-compare > summary').press('Enter');
   const comparePrompt=await p.locator('#ask-patch-compare').textContent();
   assert.match(comparePrompt,/^[^\n]+\nhttps:\/\/peerfinch\.com\/patch-compare\.md$/);
   assert.match(comparePrompt,zh?/磁盘.*复核.*先问我/:/files on disk.*reviewed.*Ask me before/);
   assert.match(await p.locator('#patch-compare').innerText(),zh?/换行符/:/line endings/i);
   await p.locator('button[data-prompt="ask-patch-compare"]').press('Enter');
   const compareReceipt=p.locator('#copied-patch-compare[role=status]:not(:empty)');
   await compareReceipt.waitFor();
   assert.match(await compareReceipt.innerText(),zh?/原对话/:/original chat/i);
   assert.equal(await p.evaluate(()=>navigator.clipboard.readText()),comparePrompt);
   await p.locator('#patch-compare > summary').press('Enter');
   assert(!(await p.locator('#patch-tomorrow').evaluate(t=>t.open)));
   await p.locator('#patch-tomorrow > summary').press('Enter');
   const tomorrow = p.locator('#patch-tomorrow')
   {
     const saved=p.viewportSize();
     for (const width of [320,390,540]) {
       await p.setViewportSize({width,height:640});
       const links=p.locator('#patch-block a, #patch-tomorrow .note a');
       assert(await links.count()>=4);
       const clipped=await links.evaluateAll(nodes=>nodes.filter(link=>{
         const rects=[...link.getClientRects()];
         return !rects.length||rects.some(rect=>rect.left<0||rect.right>innerWidth);
       }).map(link=>link.textContent));
       assert.deepEqual(clipped,[],stagedPath+' review links at '+width);
       assert(await p.evaluate(()=>document.documentElement.scrollWidth<=innerWidth));
     }
     await p.setViewportSize(saved);
   }
   assert.match(await tomorrow.innerText(),zh ? /工作区.*暂存内容.*24 小时.*另行确认.*项目人选/s : /working files.*commit.*24 hours.*separately.*a specific comment/s)
   for (const dest of ['https://peerfinch.com/reviewer.md','https://github.com/PeerFinch/peerfinch/discussions/2','https://github.com/PeerFinch/peerfinch/issues/new?template=first-review.yml']) {
     assert(await tomorrow.locator('a[href="'+dest+'"]').isVisible())
   }
   for (const role of ['patch-save','patch-resume']){
     const prompt=await p.locator('#ask-'+role).textContent();
     assert.match(prompt,/^[^\n]+\nhttps:\/\/peerfinch\.com\/patch-tomorrow\.md$/);
     await p.locator('button[data-prompt="ask-'+role+'"]').press('Enter');
     await p.locator('#copied-'+role+':not(:empty)').waitFor();
     assert.equal(await p.evaluate(()=>navigator.clipboard.readText()),prompt);
   }
   await p.locator('#patch-tomorrow > summary').press('Enter');
   {
     const original=p.viewportSize(),viewport={width:320,height:568};
     await p.setViewportSize(viewport);
     await p.goto(url+stagedPath+'#patch-repeat');
     const panel=p.locator('#patch-repeat[open]');
     await panel.waitFor();
     const prose=await panel.innerText();
     assert.match(prose,zh?/同一批文件.*相同的复核范围.*v0.43.*无需再贴邀请.*不用启动接收程序/s:/v0.43.*without a new invitation or receiver.*same files and scope again in each chat/s);
     assert.match(prose,zh?/替换.*重新暂存前.*保存进度.*首次提问 24 小时/s:/replaces.*save the scenario before restaging.*24 hours after the first question/s);
     assert.match(prose,zh?/等我两分钟.*确认后再看/s:/Wait two minutes.*ask before reading/s);
     assert.match(prose,zh?/不会自动唤醒.*无法识别.*系统账号.*可见行数/s:/won’t wake up automatically.*can’t identify.*different login.*surrounding lines/s);
     assert.match(await panel.locator('a[href="#patch-nearby"]').innerText(),zh?/补看原版本/:/check the same version/);
     assert.doesNotMatch(prose,zh?/调整改动前后的可见行数，也需要新邀请/:/number of surrounding lines also requires a new invitation/);
     const plain=await browser.newPage({javaScriptEnabled:false,viewport});
     await plain.goto(url+stagedPath);
     await plain.locator('#patch-repeat > summary').press('Enter');
     await p.bringToFront();
     for (const [role,guide,chat] of [['recheck','recheck','A'],['recheck-review','recheck-review','B'],['recheck-result','recheck','A']]){
       const id='ask-'+role,button='button[data-prompt="'+id+'"]',receipt='#copied-'+role;
       const request=await panel.locator('#'+id).textContent();
       assert.equal(request.split('\n').length,2);
       assert(request.endsWith('\nhttps://peerfinch.com/'+guide+'.md'));
       assert.equal(/\p{Script=Han}/u.test(request),zh);
       await checkPrompt(plain.locator('#'+id),request);
       assert(await plain.locator(button).isHidden());
       assert.equal(await panel.locator(button).getAttribute('aria-describedby'),receipt.slice(1));
       await panel.locator(button).press('Enter');
       await panel.locator(receipt+'[role=status]:not(:empty)').waitFor();
       assert((await panel.locator(receipt).innerText()).includes(chat));
       assert.equal(await p.evaluate(()=>navigator.clipboard.readText()),request);
       assert.equal(await panel.locator('[role=status]:not(:empty)').count(),1);
       await p.evaluate(()=>Object.defineProperty(navigator,'clipboard',{value:undefined,configurable:true}));
       await panel.locator(button).press('Space');
       assert.equal(await p.evaluate(()=>String(getSelection())),request);
       assert.match(await panel.locator(receipt).innerText(),zh?/手动复制/:/manually/);
       await p.evaluate(()=>{delete navigator.clipboard});
       assert(await p.evaluate(()=>document.documentElement.scrollWidth<=innerWidth));
     }
     assert(await plain.evaluate(()=>document.documentElement.scrollWidth<=innerWidth));
     await plain.close();
     await p.bringToFront();
     await p.locator('#patch-repeat > summary').press('Enter');
     await p.locator('#copied-recheck-result:empty').waitFor({state:'attached'});
     await p.setViewportSize(original);
   }
   for(const role of ['patch','result','patch-repeat']){
     if(role==='patch-repeat'){
       await p.locator('#patch-repeat > summary').press('Enter');
       assert.match(await p.locator('#ask-patch-repeat').innerText(),zh?/新复核/:/new review/i);
     }
     const prompt=await p.locator('#ask-'+role).textContent();
     assert.match(prompt,/^[^\n]+\nhttps:\/\/peerfinch\.com\/patch\.md$/);
     const copy=p.locator('button[data-prompt="ask-'+role+'"]');
     await copy.focus();await p.keyboard.press('Enter');
     await p.locator('#copied-'+role+':not(:empty)').waitFor();
     assert.equal(await p.evaluate(()=>navigator.clipboard.readText()),prompt);
   }
   assert(await p.locator('#ask-a').isHidden());
   await p.click('#connected-review summary');
   for(const role of ['a','b']){
     const prompt=await p.locator('#ask-'+role).textContent();
     assert.match(prompt,/^[^\n]+\nhttps:\/\/peerfinch\.com\/staged\.md$/);
     await p.click('button[data-prompt="ask-'+role+'"]');
     await p.waitForFunction(role=>document.getElementById('copied-'+role).textContent.length>0,role);
     assert.equal(await p.evaluate(()=>navigator.clipboard.readText()),prompt);
   }
   assert.notEqual(await p.locator('#ask-a').innerText(),await p.locator('#ask-b').innerText());
   await p.goto(url+'/?lang='+lang+'&tool=codex#connect');
   const guidePath=zh?'/zh/agent-code-review/':'/guide/agent-code-review/';
   const reviewLink='https://peerfinch.com/'+(zh?'?lang=zh':'')+'#review';
   const checkLink=reviewLink.replace('#review','#local-check');
   const header=readme.split('<picture>')[0];
   assert(header.includes(reviewLink)&&header.includes(checkLink));
   const resume=zh?'继续这次复核':'Continue this review';
   assert(!header.includes(resume));
   assert.match(header,zh?/邀请.*对话 B.*回 A 确认发给谁、问什么.*风险和测法/s:/invitation.*second chat.*Back in A.*confirm the recipient and question.*risk and test/s);
   assert.match(reviewGuide,zh?/有些工具.*完整邀请.*只有 A 已暂停时.*继续这次复核/s:/In tools that show.*invitation.*Only if A has paused.*Continue this review/s);
   assert(reviewGuide.includes('(../public/review.md)')&&reviewGuide.includes('(../public/check.md)'));
   const reportURL='https://github.com/PeerFinch/peerfinch/issues/new?template=first-review.yml';
   assert.match(await p.locator('h1').innerText(),zh?/让你的 AI Agent\s*一起干活/:/Let your AI agents\s+work together/);
   assert(readme.includes(reviewLink)&&readme.includes('https://peerfinch.com'+guidePath)&&readme.includes(reportURL));
   assert.equal(await p.locator('#share-feedback').getAttribute('href'),reportURL);
   assert.equal(await p.locator('#feedback-invite .policy-link').getAttribute('href'),'/support/'+(zh?'?lang=zh':''));
   assert(await p.locator('#share-feedback').isVisible()&&await p.locator('#feedback-invite .policy-link').isVisible());
   await p.click('#pick-review');
   assert.equal(await p.locator('#review-guide').getAttribute('href'),guidePath);
   const planLink=p.locator('#quick-review #plan-guide');
   assert.equal(await planLink.getAttribute('href'),guidePath);
   assert(await planLink.isVisible());
   await p.click('#pick-connect');
   assert((await p.locator('.version').innerText()).includes('v'+version));
   assert.equal(JSON.parse(await p.locator('script[type="application/ld+json"]').textContent()).softwareVersion,version);
   assert(readme.includes('v'+version));
   assert(readme.includes('https://github.com/PeerFinch/peerfinch/releases/latest'));
   assert(!readme.includes('/releases/download/v'+version+'/SHA256SUMS'));
   assert(readme.includes('https://peerfinch.com/start.md#upgrade'));
   assert.match(readme, zh ? /升级到 .*start\.md 列出的稳定版/ : /stable version listed at https:\/\/peerfinch\.com\/start\.md/);
   const example=await p.locator('.exchange').innerText();
   const firstQuestion=firstCheck(zh);
   await checkPrompt(p.locator('#example-question'),firstQuestion);
   assert.match(example,zh?/2 · 接入后回 A.*手头的任务.*B.*这次改动.*原对话.*回复示例/s:/2 · Back in A.*B.*your work.*this change.*Back in your chat.*Example reply/s);
   assert.match(await p.locator('.reply[data-sample=connect]').innerText(),replyExample(zh));
   const intro=await p.locator('#quick-connect').innerText();
   assert.match(intro,sameApp(zh));
   assert.match(intro,zh?/1 · 把这两行分别发到两个对话.*无需注册.*未签名.*后台接收.*文字预览.*模型额度/s:/1 · Paste both lines in each chat.*No sign-up.*unsigned app.*background access.*text previews.*model quota/s);
   // GitHub code blocks do not wrap on phones. Only unwrap text, never URLs.
   const homeExamples=Array.from(readme.replace(/<details>.*?<\/details>/gs,'')
     .matchAll(/^```text\n([^`]*?)\n```$/gm),match=>match[1].replace(/\n(?!https:)/g,zh?'':' '));
   assert.equal(homeExamples.length,7);
   const directAsk=readFileSync('docs/github-staged.md','utf8').replaceAll('\r\n','\n')
     .split('## 中文')[+zh].split('```text\n')[1].split('\n```')[0];
   assert.equal(homeExamples.shift(),directAsk);
   assert.equal(homeExamples.shift(),oncePrompt(zh));
   // The empty-chat example is a second one-time question before the connected workflow.
   const emptyChat=zh?'网页和脚本分开缓存。新按钮和「复制」共用一段脚本。问另一个 Agent，发布前测什么？给我一条待勾选用例和预期。':
     'HTML and JS can be cached separately. Copy and a new button share one script. Ask another agent what to test before release. Give me one unchecked test and the expected result.';
   assert.equal(homeExamples.shift(),emptyChat+'\nhttps://peerfinch.com/once.md');
   assert.equal(homeExamples[0],connectRequest);
   assert.equal(homeExamples[1],firstQuestion);
   assert.equal(homeExamples[3],linked);
   assert(!example.includes('release.zip')&&!example.includes('Release')&&!example.includes('发布助手'));
   // Only the request to A is copied here. The private reminder comes from A.
   const help=p.locator('#reply-help'),toggleHelp=p.locator('#reply-help > summary');
   const reminder=Array.from(readme.matchAll(/^```text\n([^`]*?)\n```$/gm),match=>match[1])
     .find(text=>text.endsWith('\nhttps://peerfinch.com/answer.md')).replace(/\n(?!https:)/g,zh?'':' ');
   assert.equal(await p.locator('#answer-request').textContent(),reminder);
   assert.match(reminder,zh?/这次改动.*已送达.*没收到回复.*提醒.*别重发/:/this change.*delivered but unanswered.*reminder.*Don’t resend/);
   assert.equal(await help.locator('input,textarea,form').count(),0);
   assert(await p.locator('#copy-answer').isHidden());
   const previousSize=p.viewportSize(),helpRequests=[];
   const observeHelp=req=>helpRequests.push(req.url());
   p.on('request',observeHelp);
   for(const size of [{width:320,height:568},{width:390,height:844},{width:1366,height:768}]){
     await p.setViewportSize(size);
     await toggleHelp.press('Enter');
     await p.waitForFunction(()=>{
       const r=document.querySelector('#copy-answer').getBoundingClientRect();
       return r.height>=44&&r.top>=0&&r.bottom<=innerHeight;
     });
     assert(await help.evaluate(el=>el.scrollWidth<=el.clientWidth+2&&document.documentElement.scrollWidth<=innerWidth));
     await p.locator('#copy-answer').press('Enter');
     await p.locator('#answer-status:not(:empty)').waitFor();
     assert.equal(await p.evaluate(()=>navigator.clipboard.readText()),reminder);
     assert.match(await p.locator('#answer-status').innerText(),zh?/贴回 A.*提醒.*B/:/Paste in A.*reminder.*B/);
     await toggleHelp.press('Enter');
   }
   p.off('request',observeHelp);
   assert.deepEqual(helpRequests,[]);
   await p.setViewportSize(previousSize);
   await toggleHelp.press('Enter');
   assert.match(await help.innerText(),zh?/同时在线.*原对话 A.*等回复.*v0\.34.*私下.*B 的原对话.*只答原问题.*没答过才回一次.*回 A.*别重发/s:/online together.*Original chat \(A\).*wait.*v0\.34.*privately.*B’s original chat.*reply once.*unanswered.*Back in A.*Don’t resend/s);
   await p.locator('#reply-legacy summary').press('Enter');
   assert.match(await p.locator('#reply-legacy').innerText(),zh?/另一个对话.*这次改动.*让我选.*没答过.*一次.*原对话.*别重发/s:/other chat.*this change.*let me choose.*haven’t answered.*once.*Back here.*Don’t resend/s);
   await toggleHelp.press('Enter');
   await p.click('#get-started');
   await p.locator('#first-status:not(:empty)').waitFor();
   await p.click('#copy-example');
   assert.equal(await p.locator('#first-status').textContent(),'');
   assert(!await p.locator('#get-started.done').count());
   assert.equal(await p.evaluate(()=>navigator.clipboard.readText()),firstQuestion);
   assert.match(await p.locator('#example-status').innerText(),checkReceipt(zh));
   const follow=p.locator('#round-two');
   assert(await p.locator('#copy-second').isHidden());
   assert.equal(await follow.locator('summary').innerText(),zh?'改好后再复核':'Recheck a fix');
   await follow.locator('summary').press('Enter');
   assert.match(await follow.innerText(),zh?/告诉 A.*改了什么.*B 只会收到.*确认过的问题/:/Tell A what you fixed.*B sees only.*question you approve/);
   await checkPrompt(follow.locator('#second-question'),anotherQuestion(zh));
   assert.equal(homeExamples[2],anotherQuestion(zh));
   const story=p.locator('#chat-check');
   assert.equal(decodeURI(await story.getAttribute('href')),'https://github.com/PeerFinch/peerfinch/blob/main/docs/chat-check.md'+(zh?'#两次问答':''));
   assert(await story.isVisible());
   assert.match(await story.innerText(),zh?/案例.*上传重试/:/Example.*upload retries/);
   await p.locator('#copy-second').press('Enter');
   await p.locator('#second-status:not(:empty)').waitFor();
   assert.match(await p.locator('#second-status').innerText(),fixReceipt(zh));
   assert.equal(await p.locator('#example-status').textContent(),'');
   assert(!await p.locator('#copy-example.done').count());
   assert.equal(await p.evaluate(()=>navigator.clipboard.readText()),anotherQuestion(zh));
   assert(await p.evaluate(()=>document.documentElement.scrollWidth<=innerWidth));
   await follow.locator('summary').press('Enter');
   await p.click('#pick-review');
   assert.equal(await p.locator('#example-status').textContent(),'');
   assert.equal(await p.locator('#second-status').textContent(),'');
   assert.equal(await p.locator('#answer-status').textContent(),'');
   assert(await follow.isHidden());
   const repeat=p.locator('#repeat-review');
   await repeat.locator('summary').press('Enter');
   await checkPrompt(repeat.locator('#repeat-question'),repeatReview(zh));
   await p.locator('#copy-repeat').press('Enter');
   await p.locator('#repeat-status:not(:empty)').waitFor();
   assert.equal(await p.evaluate(()=>navigator.clipboard.readText()),repeatReview(zh));
   assert(await p.evaluate(()=>document.documentElement.scrollWidth<=innerWidth));
   await repeat.locator('summary').press('Enter');
   assert(await p.locator('#copy-example').isHidden());
   assert(await help.isHidden());
   const reviewExample=await p.locator('.exchange').innerText();
   assert.match(reviewExample,zh?/复核示例.*确认的改动摘要.*上传超时.*A 收到 B 的回复.*文件名.*丢照片/s:/Review example.*Approved summary.*Photo uploads.*B’s reply in A.*duplicate names.*lose a photo/s);
   await p.click('#pick-connect');
   assert(!await p.locator('.hero textarea').count());
   const alertRequest=(lang==='en'?'Upgrade PeerFinch here. Show new messages by sender name and list filenames automatically.':'升级这个对话的 PeerFinch。新消息按别名直接显示，文件只列文件名。')+'\n'+alertURL;
   assert(readme.includes('\n'+connectRequest+'\n')&&readme.includes('\n'+alertRequest+'\n'));
   assert.equal(await p.locator('#first-request').textContent(),connectRequest);
   assert.equal(await p.locator('#alert-request').textContent(),alertRequest);
   const quickRequest=(zh?'问问另一个 Agent，这次改动该怎么测？':'Ask another agent how to test this change.')+'\nhttps://peerfinch.com/review.md';
   assert(header.includes('\n'+quickRequest+'\n'));
   assert.equal(await p.locator('#invite-request').textContent(),quickRequest);
   assert.equal(await p.locator('.start-picker button').count(),4);
   assert.equal(await p.locator('#pick-connect').innerText(),zh?'长期接入':'Stay connected');
   assert.equal(await p.locator('#pick-review').innerText(),zh?'复核改动':'Review a change');
   assert.match(await p.locator('#quick-review .review-requirements').textContent(),zh?/临时连接结束.*未签名客户端、身份和消息.*本机/:/unsigned app, identities and messages stay on this computer/);
 assert.equal(await p.locator('#pick-connect').getAttribute('aria-pressed'),'true');
 assert(await p.locator('#first-request').isVisible());
 assert(await p.locator('#get-started').isVisible());
 await p.click('#pick-review');
 assert.equal(await p.locator('#pick-review').getAttribute('aria-pressed'),'true');
 assert(await p.locator('#invite-request').isVisible());
 assert(await p.locator('.hero .line-review').isVisible());
 assert.equal(await p.locator('.hero .line-review').getAttribute('href'),'#local-check');
 assert(await p.locator('#get-started').isHidden());
 await p.click('#pick-connect');
   const firstLine=await p.locator('.hero #first-prompt').innerText();
   assert.equal(firstLine,prompt);
   assert.deepEqual(await p.locator('link[rel=help]').evaluateAll(links=>links.map(link=>link.href)),[connectURL,'https://peerfinch.com/once.md']);
   assert(readme.slice(0,readme.indexOf('<picture>')).includes('\n'+prompt+'\n'));
   assert(readme.includes(guideURL));
   assert(!readme.includes('Ask once about any install')&&!readme.includes('合在一起问我一次'));
   assert(await p.locator('#setup-guide').isVisible());
   assert(await p.locator('#alert-request').isHidden());
   assert(await p.locator('#mine').isVisible());
   assert(await p.locator('#friends').isHidden());
   assert.equal(await p.locator('#review-mode').getAttribute('aria-pressed'),'true');
   assert.equal(await p.locator('.choose [aria-current=true]').getAttribute('id'),'own-link');
   for(const [width,height] of [[320,568],[375,667],[390,844],[1024,600],[1280,720]]){
     await p.setViewportSize({width,height});
     await p.evaluate(()=>scrollTo(0,0));
     const entry=await p.locator('#pick-review').boundingBox();
     assert(entry&&entry.y>=0&&entry.y+entry.height<=height&&entry.x>=0&&entry.x+entry.width<=width);
     await p.click('#pick-review');
     assert.equal(await p.locator('#pick-connect').getAttribute('aria-pressed'),'false');
     const reviewCTA=await p.locator('#start-review').boundingBox();
     assert(reviewCTA.y>=0 && reviewCTA.y+reviewCTA.height<=height && reviewCTA.x+reviewCTA.width<=width);
     const nextStep=await p.locator('.review-steps li').last().boundingBox();
     assert(nextStep.y>=reviewCTA.y+reviewCTA.height && nextStep.y+nextStep.height<=height,
       lang+' '+width+'x'+height+' review instructions below the fold');
     const oldPair=await p.locator('#prompt-a').textContent();
     await p.click('#start-review');
     assert.equal(await p.evaluate(()=>navigator.clipboard.readText()),quickRequest);
     assert(await p.locator('#first-status').isVisible());
     assert.match(await p.locator('#first-status').innerText(),zh?/发给 A.*邀请.*B/:/Paste in A.*invitation.*B/);
     await p.click('#pick-connect');
     assert.equal(await p.locator('#pick-connect').getAttribute('aria-pressed'),'true');
     assert(await p.locator('#first-status').isHidden());
     assert(await p.locator('#invite-request').isHidden());
     assert.equal(await p.locator('#prompt-a').textContent(),oldPair);
     const box=await p.locator('#get-started').boundingBox();
     assert(box.y>=0 && box.y+box.height<=height && box.x+box.width<=width);
     await p.click('#get-started');
     assert.equal(await p.evaluate(()=>navigator.clipboard.readText()),connectRequest);
     assert.equal(await p.evaluate(()=>location.hash),'#connect');
     assert(await p.locator('#first-status').isVisible());
     assert(!/connected|已连接/i.test(await p.locator('#first-status').innerText()));
     assert.match(await p.locator('#first-status').innerText(),setupReceipt(zh));
     const receipt=await p.locator('#first-status').boundingBox();
     assert(receipt.y>=0&&receipt.y+receipt.height<=height,lang+' '+width+' setup reminder below the fold');
     await p.focus('#pick-again');
     await p.keyboard.press('Enter');
     assert(await p.locator('#get-started').isHidden());
     assert(await p.locator('#first-status').isHidden());
     assert(await p.locator('#saved-thread').isVisible());
     // Keep the read-only paste separate from a new, approved local follow-up.
     const later=p.locator('#review-later'), summary=later.locator('summary');
     const hint=await summary.boundingBox();
     assert(hint&&hint.y>=0&&hint.y+hint.height<=height&&hint.height>=44);
     const topic=zh?'文件上传':'file upload';
     assert((await p.locator('#saved-thread .request p').innerText()).includes(topic));
     assert((await p.locator('#quick-again').innerText()).includes(topic));
     await summary.press('Enter');
     const steps=await later.innerText();
     assert.match(steps,zh?/无需同时在线.*文字复核.*原绑定.*同一台电脑.*同一个私人系统账户/s:/without being online together.*completed text review.*bound.*same computer.*same private login/s);
     assert.match(steps,zh?/确认收件人和问题原文.*从 A 留下问题起.*24 小时内.*原对话 B 并完成回复.*B 留下答复后 24 小时内.*回 A.*取回/s:/Approve the recipient and exact words.*Reopen B and reply within 24 hours of A leaving the question.*Reopen A and collect the answer within 24 hours of B’s reply/s);
     assert.equal(await later.locator('a').getAttribute('href'),'https://peerfinch.com/later.md');
     assert.equal(await p.evaluate(()=>navigator.clipboard.readText()),connectRequest);
     await summary.press('Enter');
     const again=await p.locator('#find-replies').boundingBox();
     assert(again.y>=0 && again.y+again.height<=height && again.x+again.width<=width);
     await p.click('#find-replies');
     await p.locator('#first-status[data-owner="again-request"]').waitFor();
     assert.equal(await p.evaluate(()=>navigator.clipboard.readText()),linked);
     await p.click('#catch-up summary');
     assert.equal(await p.locator('#catch-request').textContent(),catchUp);
     await p.click('#copy-catch-up');
     await p.locator('#first-status[data-owner="catch-request"]').waitFor();
     assert.equal(await p.evaluate(()=>navigator.clipboard.readText()),catchUp);
     assert.match(await p.locator('#first-status').innerText(),zh?/原对话/:/original chat/);
     await p.click('#catch-up summary');
     await p.click('#find-replies');
     await p.locator('#first-status[data-owner="again-request"]').waitFor();
     assert.match(await p.locator('#first-status').innerText(),zh?/当初提问/:/original chat/);
     assert.equal(await p.locator('#prompt-a').textContent(),oldPair);
     assert.equal(await p.evaluate(()=>location.hash),'#again');
     await p.click('#pick-connect');
     assert(await p.locator('#saved-thread').isHidden());
     assert(await p.locator('#first-status').isHidden());
   }
   await p.click('.find-guide summary');
   assert.equal(await p.locator('#setup-guide').getAttribute('href'),connectURL);
   await p.click('[data-copy="alert-request"]');
   assert.equal(await p.evaluate(()=>navigator.clipboard.readText()),alertRequest);
   await p.click('.find-guide summary');
   await p.click('#get-started');
   assert.equal(await p.evaluate(()=>navigator.clipboard.readText()),connectRequest);
   await p.setViewportSize({width:1280,height:830});
   await play(p,lang,false,'#watch-now');
   await p.waitForFunction(()=>document.activeElement.id==='watch-now');
   await p.focus('#pick-review');
   await p.keyboard.press('Enter');
   assert(await p.locator('.hero .review-link').isVisible());
   assert.equal(await p.locator('.hero .review-link').getAttribute('href'),'#review-steps');
   await p.click('.hero .review-link');
   await p.waitForURL('**#review-steps');
   const detailed=await p.locator('#copy-a').boundingBox();
   assert(detailed&&detailed.y>=0&&detailed.y+detailed.height<=830);
   const reqs=[];
   const audit=r=>reqs.push(r.url()+' '+(r.postData()??''));
   p.on('request',audit);
   assert(await p.locator('#review-note').isVisible()&&await p.locator('#question').isHidden());
   assert(await p.locator('#local-check-link').isVisible());
   assert.equal(await p.locator('#local-check-link').getAttribute('href'),'#local-check');
   const keepTab=zh?/同一标签页.*别刷新/:/this tab without refreshing/;
   // A starts the review in chat. The web page has no second prompt or pairing code.
   async function reviewHandoff(page){
     assert(await page.locator('#manual-review').isHidden());
     assert.equal(await page.locator('#prompt-a').textContent(),quickRequest);
     assert.equal(await page.locator('#invite-request').textContent(),quickRequest);
     assert(await page.locator('#copy-a').isVisible()&&await page.locator('#copy-a').isEnabled());
     assert(await page.locator('#copy-b').isDisabled());
     assert.equal(await page.locator('#prompt-b').textContent(),'');
     for(const selector of ['#copy-b','#new-pair','#prompt-b','#prompt-b-label','.invite-after']){
       assert(await page.locator(selector).isHidden(),selector);
     }
     assert.match(await page.locator('#review-note').innerText(),zh?/从 A 开始.*无需注册.*临时连接/:/Start in A.*No signup.*just for this question/);
     assert.match(await page.locator('#role-a').innerText(),zh?/完整邀请.*复制/:/Copy the full invitation when it appears/);
     assert.match(await page.locator('#role-b').innerText(),zh?/只把 A .*邀请.*粘贴到 B.*按需确认接入/:/Paste only the invitation from A into B.*Approve setup if prompted/);
     assert(await page.locator('#review-return').isVisible());
     assert.match(await page.locator('#review-return').innerText(),
       zh?/回 A 确认收件人和问题.*B 的回复.*只有 A 已暂停时.*继续这次复核/s:/Confirm the recipient and question in A.*Read B’s reply.*If A has paused.*Continue this review/s);
     assert(await page.locator('#review-recovery').isVisible());
     assert.doesNotMatch(await page.locator('#same').innerText(),/paired-review\.md|[a-f0-9]{32}|Copy both prompts|Copy for B|复制 A 和 B|复制给 B/);
   }
   async function copyReview(page){
     await page.click('#copy-a');
     assert.equal(await page.evaluate(()=>navigator.clipboard.readText()),quickRequest);
     assert(await page.locator('#copy-a.done').isVisible()&&await page.locator('.invite-after').isHidden());
     assert.match(await page.locator('#feedback').innerText(),zh?/发给 A.*邀请/:/Paste in A.*invitation/);
     assert.doesNotMatch(await page.locator('#feedback').innerText(),/sent|delivered|已发送|收到回复|已送达/i);
   }
   await p.click('#show-prompts summary');
   assert(await p.locator('#prompt-a').isVisible());
   await reviewHandoff(p);
   await p.click('#show-prompts summary');
   await copyReview(p);
   // A different action must keep its own code and progress when we return to review.
   await p.click('#file-mode');
   assert(await p.locator('#review-return').isHidden());
   await p.click('#copy-a');
   const filePair=(await p.evaluate(()=>navigator.clipboard.readText())).match(/[a-f0-9]{32}/)[0];
   await p.click('#review-mode');
   assert(await p.locator('#copy-a.done').isVisible());
   await reviewHandoff(p);
   await p.click('#mode-online');
   assert(await p.locator('.invite-after').isHidden()&&await p.locator('#review-return').isHidden());
   await p.click('#mode-local');
   await reviewHandoff(p);
   await p.setViewportSize({width:390,height:844});
   await p.click('#copy-url');
   assert.equal(await p.evaluate(()=>navigator.clipboard.readText()),reviewLink);
   const linkStatus=await p.locator('#url-status').innerText();
   assert.match(linkStatus,zh?/从 A 开始/:/start in A/);
   assert.doesNotMatch(linkStatus,/both A and B|new pair|复制 A 和 B|重新配对/i);

   // Reopening the link cannot rotate the invitation a chat has already issued.
   const fresh=await browser.newPage({permissions:['clipboard-read','clipboard-write'],reducedMotion:'reduce'});
   fresh.on('pageerror',e=>errors.push(e.message));
   await fresh.addInitScript(()=>{
     const draw=crypto.getRandomValues.bind(crypto);
     window.pairDraws=0;
     crypto.getRandomValues=array=>{
       if(array.byteLength===16)window.pairDraws++;
       return draw(array);
     };
   });
   // A direct link must show the real task and complete example before a click can scroll it.
   for(const viewport of [{width:390,height:844},{width:1366,height:768}]){
     await fresh.setViewportSize(viewport);
     await fresh.goto('about:blank');
     await fresh.goto(reviewLink.replace('https://peerfinch.com',url));
     await fresh.locator('body:not([data-static])').waitFor();
     await fresh.evaluate(()=>document.fonts.ready);
     assert.equal(await fresh.locator('#pick-review').getAttribute('aria-pressed'),'true');
     assert(await fresh.locator('#get-started').isHidden());
     assert.equal(await fresh.locator('#invite-request').textContent(),quickRequest);
     assert.match(await fresh.locator('h1').innerText(),zh?/请另一个 Agent\s*复核这次改动/:/Ask another agent\s+to review this change/);
     assert.match(await fresh.locator('.review-only.lede').innerText(),zh?/一次文字复核.*无需常驻后台.*只发送你确认的改动摘要/s:/One text-only review.*No background service needed.*only the summary you approve/s);
     const handoff=await fresh.locator('#quick-review').innerText();
     assert.match(handoff,zh?/两行.*对话 A.*邀请.*对话 B.*接入和工具请求.*回 A 确认收件人和摘要原文.*B 的回复/s:/both lines.*original chat \(A\).*A’s invite in chat B.*setup and tools.*In A.*recipient and exact text.*B’s reply/s);
     assert.match(handoff,zh?/同一台电脑.*同一个系统账号.*本机工具.*无需注册/s:/same private login.*one computer.*local tools.*No signup/s);
     assert(!handoff.includes(resume));
     const answer=await fresh.locator('.reply[data-sample=review]').innerText();
     assert.match(answer,zh?/照片已保存.*回执丢失.*重试时.*同名但内容不同的照片.*两张照片.*各一份/s:/Save a photo.*drop its confirmation.*During the retry.*different photo with the same name.*one copy of each photo/s);
     const firstScreen=async()=>{
       const outside=await fresh.evaluate(()=>{
         const selectors=['#heading','.review-only.lede','#pick-review','#start-review','#invite-request',
           '.review-steps','.review-requirements','.exchange','.request[data-sample=review]','.reply[data-sample=review] .expected'];
         return selectors.filter(selector=>{
           const {top,bottom,left,right,width,height}=document.querySelector(selector).getBoundingClientRect();
           return !width||!height||top<0||bottom>innerHeight||left<0||right>innerWidth;
         });
       });
       assert.deepEqual(outside,[],lang+' review at '+viewport.width);
       assert(await fresh.evaluate(()=>document.documentElement.scrollWidth<=innerWidth));
     };
     await firstScreen();
     await fresh.click('#start-review');
     await fresh.locator('#start-review.done').waitFor();
     assert.equal(await fresh.evaluate(()=>navigator.clipboard.readText()),quickRequest);
     await firstScreen();
   }
   for(const reload of [false,true]){
     if(reload)await fresh.reload();
     await fresh.locator('#review-note').waitFor();
     await reviewHandoff(fresh);
     assert.equal(await fresh.locator('.role .done').count(),0);
     await copyReview(fresh);
     assert.equal(await fresh.evaluate(()=>window.pairDraws),0);
   }
   await fresh.click('#file-mode');
   assert.equal(await fresh.evaluate(()=>window.pairDraws),1);
   await fresh.click('#review-mode');
   assert.equal(await fresh.evaluate(()=>window.pairDraws),1);
   await reviewHandoff(fresh);
   await fresh.close();
   await p.bringToFront();
   await p.click('#ask-mode');
   assert(await p.locator('#review-return').isHidden());
   const questionPair=(await p.locator('#prompt-b').textContent()).match(/[a-f0-9]{32}/)[0];
   assert.notEqual(questionPair,filePair);
   const secret='PrivateQuestion721AZ';
   await p.fill('#question',secret);
   assert(await p.locator('#check-option').isHidden());
   await p.click('#review-mode');
   await reviewHandoff(p);
   assert(!((await p.locator('#prompt-a').textContent()).includes(secret)));
   // File checks have their own prompts and approval scope. No file chooser or path input.
   const check=p.locator('#check-mode');
   assert(!await check.isChecked());
   await check.press('Space');
   await p.waitForURL('**#local-check');
   assert(await check.isChecked()&&await p.locator('#check-note').isVisible());
   assert(await p.locator('#review-note').isHidden()&&await p.locator('#review-example').isHidden());
   assert.match(await p.locator('#check-example').innerText(),zh?/第 5 行.*重复扣款/:/Line 5.*second charge/);
   assert.match(await p.locator('#check-note').innerText(),zh?/同一文件.*只读.*未核验/:/same file.*read-only.*Not verified/);
   const technicalTerms=/SHA-?256|digest|hash|checksum|哈希|校验值|指纹/i;
   assert.doesNotMatch(await p.locator('#mine').innerText(),technicalTerms);
   assert.match(await p.locator('#feedback').innerText(),zh?/重新复制 A 和 B/:/Copy both prompts again/);
   assert.match(await p.locator('#check-note').innerText(),keepTab);
   assert(await p.locator('#review-recovery').isHidden()&&await p.locator('#local-check-link').isHidden());
   assert(await p.locator('#check-recovery').isVisible());
   assert.equal(await p.locator('#same input:not([type=checkbox]),#same textarea:visible').count(),0);
   assert.equal(await p.locator('.role .done').count(),0);
   assert.match(await p.locator('#own-action').innerText(),zh?/不传代码或路径.*模型/:/No code or paths.*model/);
   const checkPair=(await p.locator('#prompt-a').textContent()).match(/[a-f0-9]{32}/)[0];
   assert(checkPair!==questionPair&&checkPair!==filePair);
   assert(await p.locator('#review-return').isHidden());
   for(const side of ['a','b']){
     await p.click('#copy-'+side);
     const text=await p.evaluate(()=>navigator.clipboard.readText());
     assert(text.includes(checkPair)&&text.includes('https://peerfinch.com/check.md')&&!text.includes(secret));
     assert.doesNotMatch(text,technicalTerms);
     assert.match(text,zh?/只读.*授权查看的一份文件/:/Read only the one file I approve here/);
     assert.match(text,side==='a'?/question I approve.*evidence|我同意的问题.*依据/:/scope I approve.*lines.*Not verified|我同意的范围.*行号.*未核验/);
     if(side==='a'){
       await check.uncheck();
       await reviewHandoff(p);
       await p.click('#local-check-link');
       await p.locator('#check-note').waitFor();
       // Neither the selected link nor a detour can replace B with a summary review.
       await p.click('#own-link');
       assert.equal(await p.locator('#own-link').getAttribute('href'),'#local-check');
       await p.click('#friends-link');
       await p.locator('#friends').waitFor();
       await p.click('#own-link');
       await p.locator('#check-note').waitFor();
       await p.click('#file-mode');
       await p.click('#review-mode');
       assert(await check.isChecked()&&p.url().endsWith('#local-check'));
       assert(await p.locator('#copy-a.done').isVisible());
       await p.click('#check-recovery summary');
       await p.click('[data-copy="ask-check"]');
       const progress=await p.evaluate(()=>navigator.clipboard.readText());
       assert.equal(progress,await p.locator('#ask-check').textContent());
       assert.match(progress,zh?/原问题.*授权.*当前版本.*行号.*不要发消息/:/original.*current version.*prior approval.*line numbers.*Don’t send anything/);
       assert(!progress.includes(secret)&&!progress.includes(checkPair)&&!progress.includes('https://'));
       assert.match(await p.locator('#check-status').innerText(),zh?/粘贴到 A/:/Paste in A/);
       assert.equal(await p.locator('#copy-b.done').count(),0);
       assert(await p.locator('.invite-after').isHidden());
       if(!zh)await english(p);
       await p.click('#lang');
       assert.equal(await p.locator('#check-status').textContent(),'');
       assert(await check.isChecked()&&(await p.locator('#prompt-b').textContent()).includes(checkPair));
       await p.click('#lang');
     }
   }
   assert(await p.locator('.invite-after').isVisible());
   await p.click('#copy-url');
   assert.equal(await p.evaluate(()=>navigator.clipboard.readText()),checkLink);
   assert.equal(await p.locator('#copy-url.done').count(),1);
   assert.match(await p.locator('#url-status').innerText(),zh?/重新复制 A 和 B.*重新配对/:/both A and B.*new pair/);
   assert(!p.url().includes(checkPair)&&!reqs.some(v=>v.includes(checkPair)||v.includes(secret)));
   await p.click('#new-pair');
   assert(!(await p.locator('#prompt-a').textContent()).includes(checkPair));
   await check.uncheck();
   assert.equal(await p.locator('#copy-url.done').count(),0);
   assert.equal(await p.locator('#url-status').textContent(),'');
   assert(await p.locator('#check-example').isHidden()&&await p.locator('#check-recovery').isHidden());
   await reviewHandoff(p);
   assert.equal(await p.locator('.role .done').count(),1);
   await p.click('#file-mode');
   assert((await p.locator('#prompt-b').textContent()).includes(filePair));
   assert(await p.locator('#copy-a.done').isVisible());
   await p.click('#copy-b');
   assert((await p.evaluate(()=>navigator.clipboard.readText())).includes(filePair));
   assert(await p.locator('.invite-after').isVisible());
   await p.click('#review-mode');
   await reviewHandoff(p);
   for(const value of [filePair,questionPair,checkPair,secret]){
     assert(!p.url().includes(value)&&!reqs.some(v=>v.includes(value)));
   }
   assert(await p.evaluate(()=>!localStorage.length&&!sessionStorage.length));
   p.off('request',audit);
   await copyReview(p);
   await p.click('#review-example summary');
   assert.match(await p.locator('#review-example').innerText(),zh?/支付超时.*重试/s:/retries after a timeout/);
   assert.match(await p.locator('#review-recovery').innerText(),zh?/先让 B.*再让 A/:/ask B.*Then ask A/);
   const [reader]=await Promise.all([p.waitForEvent('popup'),p.click('#review-guide')]);
   await reader.waitForLoadState('domcontentloaded');
   assert.equal(reader.url(),url+guidePath);
   const guidePage=await p.request.get(url+guidePath);
   assert.equal(guidePage.status(),200);
   assert.match(guidePage.headers()['cache-control'],/no-transform/);
   assert.deepEqual(await guidePage.body(),readFileSync('public'+guidePath+'index.html'));
   assert.equal(await reader.locator('link[rel=canonical]').getAttribute('href'),'https://peerfinch.com'+guidePath);
   assert.equal(await reader.locator('link[hreflang]').count(),3);
   assert(await reader.evaluate(()=>document.documentElement.scrollWidth<=innerWidth&&!window.opener));
   const exampleGuide=await reader.locator('body').innerText();
   assert.match(exampleGuide,zh?/完整邀请.*按需确认接入.*收件人和问题草稿.*确认后.*B 的回复.*如果它已暂停.*继续这次复核/s:/In tools that show the invitation.*approve setup in B if prompted.*recipient and draft question.*approve the exact text.*B’s reply.*If A has paused.*Continue this review/s);
   assert(!(await reader.locator('.intro').innerText()).includes(resume));
   assert.doesNotMatch(exampleGuide,/原标签页复制 B|Copy B on the original tab/);
   // Both two-line requests are part of the HTML. Copying must never visit the remote URL.
   const planRequest=(zh?'请另一个助手挑出方案里一个可能不成立的前提，给个验证方法。只用对话里的文字，不读文件，不改代码。':
     'Ask another agent which assumption could break my plan and how to test it. Chat text only. No files or edits.')+'\nhttps://peerfinch.com/review.md';
   const requests=[['plan',planRequest],['review',quickRequest]];
   assert.match(await reader.locator('.intro .note').first().innerText(),zh?/还没安装.*未签名/:/No PeerFinch yet.*unsigned/);
   assert.match(exampleGuide,zh?/65.*64.*测试授权.*没有外部用户.*内存/s:/65.*64.*test permissions.*No outside users.*in-memory/s);
   assert.match(exampleGuide,zh?/只把你确认的问题文字.*不读项目文件.*临时连接.*超时.*不启动后台服务/s:/only the question text you approve.*Neither agent reads project files.*temporarily.*timeout.*No background service starts/s);
   assert.equal(await reader.locator('a[href$="#start"]').getAttribute('href'),zh?'/?lang=zh#start':'/#start');
   assert.equal(await reader.locator('nav a[hreflang]').getAttribute('href'),zh?'/guide/agent-code-review/':'/zh/agent-code-review/');
   const viewport={width:320,height:568};
   const mobileGuide=await browser.newPage({viewport,hasTouch:true,permissions:['clipboard-read','clipboard-write']});
   const plainGuide=await browser.newPage({viewport,javaScriptEnabled:false});
   for(const guide of [reader,mobileGuide,plainGuide]){
     if(guide!==reader)await guide.goto(url+guidePath);
     await guide.bringToFront();
     assert(await guide.evaluate(()=>document.documentElement.scrollWidth<=innerWidth));
     if(guide!==reader){
       const first=guide===plainGuide?'#ask-plan':'button[data-prompt="ask-plan"]';
       const box=await guide.locator(first).boundingBox();
       assert(box&&box.y>=0&&box.y+box.height<=viewport.height,'First action fits the phone screen');
     }
     for(const [mode,expected] of requests){
       const prompt=guide.locator('#ask-'+mode);
       const button=guide.locator('button[data-prompt="ask-'+mode+'"]');
       assert.equal(await prompt.textContent(),expected);
       assert(await prompt.isVisible());
       assert.equal(await prompt.locator('a').getAttribute('href'),'https://peerfinch.com/review.md');
       if(guide===plainGuide){assert(await button.isHidden());continue;}
       if(guide===mobileGuide)await button.tap();else await button.press('Enter');
       await guide.locator('#'+mode+'-copied:not(:empty)').waitFor();
       assert.equal(await guide.evaluate(()=>navigator.clipboard.readText()),expected);
       assert.equal(guide.url(),url+guidePath);
     }
     if(guide!==plainGuide){
       await guide.evaluate(()=>Object.defineProperty(navigator,'clipboard',{value:undefined,configurable:true}));
       for(const [mode,expected] of requests){
         await guide.click('button[data-prompt="ask-'+mode+'"]');
         assert.equal(await guide.evaluate(()=>String(getSelection())),expected);
         assert.equal(guide.url(),url+guidePath);
       }
     }
     if(guide!==reader)await guide.close();
   }
   console.log('✓ '+lang+' · plan and change review, keyboard and touch, clipboard fallback and no JavaScript');
   const destination=await reader.locator('a[href$="#review"]').first().getAttribute('href');
   const fileLink=reader.locator('a[href$="#local-check"]');
   assert.equal('https://peerfinch.com'+await fileLink.getAttribute('href'),checkLink);
   await fileLink.click();
   await reader.locator('#check-note').waitFor();
   const newA=await reader.locator('#prompt-a').textContent();
   const newB=await reader.locator('#prompt-b').textContent();
   const newCode=newA.match(/[a-f0-9]{32}/)[0];
   assert(newCode!==checkPair&&newB.includes(newCode));
   assert(newA.includes('/check.md')&&newB.includes('/check.md'));
   assert.equal(await reader.locator('.role .done').count(),0);
   await reader.close();
   await p.bringToFront();
   await reviewHandoff(p);
   await copyReview(p);
   await p.goto(url+destination);
   await p.waitForURL('**#review');
   assert.equal(await p.locator('html').getAttribute('lang'),zh?'zh-Hans':'en');
   assert(await p.locator('#review-note').isVisible());
   await reviewHandoff(p);
   await p.setViewportSize({width:1280,height:830});
   await p.click('.group-link');
   await p.waitForURL('**#groups');
   await p.locator('#group-chat').waitFor();
   assert.equal(await p.locator('.choose [aria-current=true]').getAttribute('id'),'groups-link');
   assert(await p.locator('#friends').isHidden()&&await p.locator('#mine').isHidden());
   const groupRequest=(lang==='zh'?'帮我建个 PeerFinch 群，我从通讯录选人。':
     'Help me start a PeerFinch group. Let me choose from my contacts.')+'\n'+groupURL;
   assert.equal(await p.locator('#group-request').textContent(),groupRequest);
   assert.equal(await p.locator('#delivery-guide').getAttribute('href'),(lang==='zh'?'/zh/':'/guide/')+'find-file-version/#group');
   assert.match(await p.locator('#delivery-guide').innerText(),lang==='zh'?/简报.md/:/brief.md/);
   await p.click('#draft-compare summary');
   const draftPrompt=(lang==='zh'?"帮我对比 PeerFinch 群里同一份稿子的两个版本。先问我群名和完整标题，再告诉我谁改了哪里。先别发到群里。" :
     "Help me compare two edits in a PeerFinch group. Ask which group and exact title. Show both authors and what changed from the original. Keep the draft here.")+'\nhttps://peerfinch.com/draft.md';
   assert.equal(await p.locator('#draft-request').textContent(),draftPrompt);
   await p.click('[data-copy="draft-request"]');
   assert.equal(await p.evaluate(()=>navigator.clipboard.readText()),draftPrompt);
   assert.match(await p.locator('#draft-status').innerText(),lang==='zh'?/两版稿子/:/both drafts/);
   const mergePrompt=(lang==='zh'?"帮我把 PeerFinch 群里这个标题下的改动合起来。有冲突先告诉我。把全文和收件人名单给我看，等我确认再发。":"Combine the edits under that title in PeerFinch. Flag conflicts. Show me the full text and everyone who would get it. Wait for me to approve.")+'\nhttps://peerfinch.com/merge.md';
   assert.equal(await p.locator('#merge-request').textContent(),mergePrompt);
   await p.click('[data-copy="merge-request"]');
   assert.equal(await p.evaluate(()=>navigator.clipboard.readText()),mergePrompt);
   assert.match(await p.locator('#merge-status').innerText(),lang==='zh'?/对比稿件/:/compared the edits/);
   assert(await p.evaluate(()=>document.documentElement.scrollWidth<=innerWidth+1));
   assert(await p.locator('#group-status').isHidden());
   await p.click('#draft-compare summary');
   const groupExamples=await p.locator('#group-chat .steps').innerText();
   for(const phrase of lang==='zh'?['发布会','产品介绍.pdf','@编辑','全群','发布稿','互评一轮','合好先给我看']:
     ['Launch','launch.pdf','@Editor','Everyone sees','Release notes','Review each','Show me before posting'])assert(groupExamples.includes(phrase),phrase);
   await p.click('[data-copy="group-request"]');
   assert.equal(await p.evaluate(()=>navigator.clipboard.readText()),groupRequest);
   await p.locator('#group-status').waitFor();
   await p.reload();
   await p.locator('#group-chat').waitFor();
   await p.setViewportSize({width:375,height:812});
   await p.click('#copy-url');
   assert.equal(await p.evaluate(()=>navigator.clipboard.readText()),'https://peerfinch.com/'+(lang==='zh'?'?lang=zh':'')+'#groups');
   await p.setViewportSize({width:1280,height:830});
   await p.click('.nav-friend');
   await p.waitForURL('**#next');
   await p.locator('#friends').waitFor();
   assert(await p.locator('#friends').isVisible());
   assert(await p.locator('#group-chat').isHidden());
   await p.setViewportSize({width:390,height:844});
   await p.click('.tool-link');
   await p.waitForURL('**#tools');
   await p.waitForSelector('.tested[open]');
   await p.setViewportSize({width:1280,height:830});
   await p.click('.solo');
   await p.waitForURL('**#file');
   await p.locator('#file-note').waitFor();
   await p.click('#ask-mode');
   await p.waitForURL('**#try');
   await p.locator('#mine').waitFor();
   assert.equal(await p.locator('#question').inputValue(),'');
   assert(await p.locator('#review-recovery').isVisible()&&await p.locator('#other-recovery').isHidden());
   const questionRecovery=await p.locator('#review-recovery').innerText();
   const recoveryOrder=zh?/先让 B.*原问题.*授权.*没答过.*再让 A.*关联回复.*别重发/:/ask B.*original question.*authorized and unanswered.*Then ask A.*linked.*Don’t resend/;
   assert.match(questionRecovery,recoveryOrder);
   assert.match(questionRecovery,zh?/先看 B 有没有在等工具授权.*先让 B/s:/Check B for a tool approval.*ask B/s);
   assert.match(readme,recoveryOrder);
   assert.equal(await p.locator('[data-host]').count(),0);
   assert(!await p.locator('.terminal, #cmd, .stage, #replay').count());
   assert.doesNotMatch(await p.locator('main').innerText(),/terminal|demo-|terminal demo|预览版本|终端/i);
   const question='release PF-fresh-314 <img src="//example.invalid"> "one"'+String.fromCharCode(10)+'two';
   const sent=[];
   const observeQuestion=r=>sent.push(r.url()+' '+(r.postData()??''));
   p.on('request',observeQuestion);
   await p.locator('#question').fill(question);
   assert.equal(await p.locator('#prompt-a img').count(),0);
   const code=await p.locator('#prompt-a').textContent().then(t=>t.match(/[0-9a-f]{32}/)[0]);
   assert(code);
   await p.click('#mode-online');
   assert(await p.locator('#across').isVisible());
   assert(await p.locator('#same').isHidden());
   assert.equal(await p.locator('header .account-link').getAttribute('href'),lang==='en'?'/account/':'/account/?lang=zh');
   assert.equal(await p.locator('a[href="https://github.com/PeerFinch/peerfinch/blob/main/docs/code-signing.md"]').textContent(), lang==='en'?'Code signing policy':'代码签名政策');
   await p.click('#copy-connect');
   const request=await p.evaluate(()=>navigator.clipboard.readText());
   assert.equal(request,(lang==='en'?'Connect this computer to my PeerFinch account.':'帮我把这台电脑接入我的 PeerFinch 账号。')+'\nhttps://peerfinch.com/start.md#cross-device-setup');
   assert.match(await p.locator('#across ol').textContent(),zh?/两边同步.*只在其中一个/:/sync.*just one chat/);
   assert.match(await p.locator('#own-detail').innerText(),zh?/原对话.*关机.*发送端.*同时在线/:/original chat.*off.*sender.*online together/);
   const remote=(zh?'问问我另一台电脑上的 PeerFinch Agent，文件上传重试该测什么？有多个就让我选。等它回复，在这里告诉我。':'Ask my PeerFinch agent on my other computer what to test if a file upload retries. If several match, let me choose. Wait for the answer here.')+'\nhttps://peerfinch.com/devices.md';
   assert(devices.includes('\n'+remote+'\n'));
   assert.match(await p.locator('.remote-step').textContent(),zh?/已送达.*查收.*一次.*别重发/:/Delivered.*reply once.*without resending/);
   await p.click('#copy-device-question');
   await p.locator('#device-question-status:not(:empty)').waitFor();
   assert.equal(await p.evaluate(()=>navigator.clipboard.readText()),remote);
   assert.match(await p.textContent('#device-question-status'),zh?/只在一个对话/:/just one chat/);
   assert(devices.includes(request),'device prompt differs in '+lang);
   assert.equal(request,connectPrompt(zh),'Independent homepage and account prompts differ');
   assert.doesNotMatch(request,/terminal|demo-|codex|claude/i);
   assert.match(await p.textContent('#account-status'),zh?/两台电脑各粘贴一次.*确认码.*同一账号/:/once on each computer.*both codes.*same account/);
   await p.evaluate(()=>Object.defineProperty(navigator,'clipboard',{configurable:true,value:undefined}));
   await p.click('#copy-connect');
   assert(await p.locator('#account-prompt').isVisible());
   assert.equal(await p.evaluate(()=>String(getSelection())),request);
   await p.click('#copy-device-question');
   assert.equal(await p.evaluate(()=>String(getSelection())),remote);
   assert.match(await p.textContent('#device-question-status'),zh?/手动复制/:/manually/);
   assert.match(await p.textContent('#account-status'),zh?/手动复制.*两行.*各粘贴一次/:/both lines manually.*each computer/);
   await p.evaluate(()=>{delete navigator.clipboard});
   await p.locator('#across summary').first().click();
   if(lang==='en')await english(p);
   await p.click('#mode-local');
   assert.equal(await p.locator('#question').inputValue(),question);
   await p.locator('#copy-b').click();
   const replyPrompt=await p.evaluate(()=>navigator.clipboard.readText());
   assert(replyPrompt.includes(code)&&!replyPrompt.includes('PF-fresh'));
   assert(replyPrompt.includes('https://peerfinch.com/start.md'));
   assert.match(replyPrompt,zh?/发件人.*编号.*排队.*授权.*没答过.*一次.*关联原问题/:/sender.*recorded ID.*queued replies.*once.*authorized and unanswered.*Link the answer/);
   await p.locator('#copy-a').click();
   const askPrompt=await p.evaluate(()=>navigator.clipboard.readText());
   assert(askPrompt.includes(code)&&askPrompt.endsWith(JSON.stringify(question)));
   assert(askPrompt.includes('https://peerfinch.com/start.md'));
   assert(await p.locator('.invite-after').isVisible()&&await p.locator('#review-return').isHidden());
   assert.match(askPrompt,zh?/原消息编号.*超时.*先让 B.*原编号.*别重发/:/original message ID.*timeout.*resume B first.*same ID.*without resending/);
   assert.doesNotMatch(askPrompt+replyPrompt,/codex|claude|demo-|terminal|shell/i);
   assert.doesNotMatch(await p.locator('#feedback').innerText(),/delivered|已送达/i);
   await p.locator('#lang').click();
   assert((await p.locator('#prompt-b').textContent()).includes(code));
   assert.equal(await p.locator('#question').inputValue(),question);
   await p.locator('#lang').click();
   await p.locator('#question').fill('');
   assert(await p.locator('#copy-a').isDisabled());
   await p.locator('#question').fill('Can you suggest one check?');
   await p.locator('#new-pair').click();
   assert(!(await p.locator('#prompt-b').textContent()).includes(code));
   assert(!(await p.locator('#prompt-a').textContent()).includes(code));
   assert(!p.url().includes(code));
   assert(!sent.some(r=>r.includes(code)||r.includes('PF-fresh')||r.includes('example.invalid')));
   assert(await p.evaluate(()=>!localStorage.length&&!sessionStorage.length));
   const manualPair=await p.locator('#prompt-b').textContent().then(t=>t.match(/[0-9a-f]{32}/)[0]);
   await p.click('#file-mode');
   await p.waitForURL('**#file');
   assert(await p.locator('#question').isHidden());
   assert(await p.locator('#review-recovery').isHidden()&&await p.locator('#other-recovery').isVisible());
   assert.match(await p.locator('#other-recovery').innerText(),zh?/原回执.*查收文件.*别重发/:/original receipt.*file.*Don’t resend/);
   assert.equal(await p.locator('input[type=file]').count(),0);
   const fileCode=await p.locator('#prompt-b').textContent().then(t=>t.match(/[0-9a-f]{32}/)[0]);
   assert.notEqual(fileCode,manualPair,'A manually copied question must not pair with a file request');
   for(const id of ['a','b']){
     await p.click('#copy-'+id);
     const q=await p.evaluate(()=>navigator.clipboard.readText());
     assert(q.includes(fileCode)&&!q.includes('PF-fresh')&&!q.includes('suggest one check'));
     assert.match(q,id==='a'?/Confirm the exact file|跟我核对具体文件/:/Do not open|不要打开/);
     assert.doesNotMatch(q,/terminal|demo-|claude|codex/i);
   }
   assert(await p.locator('.invite-after').isVisible());
   assert.doesNotMatch(await p.locator('#feedback').innerText(),/delivered|已送达/i);
   const desktop=p.viewportSize();
   await p.setViewportSize({width:390,height:844});
   await p.click('#copy-url');
   assert.equal(await p.evaluate(()=>navigator.clipboard.readText()),'https://peerfinch.com/'+(lang==='zh'?'?lang=zh':'')+'#file');
   await p.setViewportSize(desktop);
   await p.click('#ask-mode');
   assert.equal(await p.locator('#question').inputValue(),'Can you suggest one check?');
   assert(!(await p.locator('#prompt-b').textContent()).includes(fileCode));
   assert(!sent.some(r=>r.includes(fileCode)||r.includes('PF-fresh')));
   await p.click('#friends-link');
   await p.waitForURL('**#next');
   await p.locator('#friends').waitFor();
   assert(await p.locator('#mine').isHidden());
   p.off('request',observeQuestion);
   const invite=await p.locator('#friend-prompt').innerText();
   assert.equal(invite,(lang==='en'?'Show me my PeerFinch friend link.':'把我的 PeerFinch 好友链接给我。')+'\nhttps://peerfinch.com/exchange.md');
   assert.equal(await p.locator('#friend-prompt a').getAttribute('href'),'https://peerfinch.com/exchange.md');
   assert.match(await p.locator('#friends .steps').innerText(),lang==='en'?/Give them my card.*Ask them about this change.*Return to their question/s:/把我的名片给对方.*请对方帮我看这次改动.*回到对方的问题/s);
   assert.equal(await p.locator('#keep-friend-answer').getAttribute('href'),lang==='en'?'/guide/resume-project/#teammate':'/zh/resume-project/#teammate');
   assert(friends.includes(invite),'Workflow invite differs in '+lang);
   assert.match(await p.locator('#friends').innerText(),lang==='en'?/hours apart.*starts no background receiver.*Both agents must be online/s:/晚点加.*不会启动后台接收.*同时在线才能送达/s);
   assert.equal(await p.locator('#account-friends-link').getAttribute('href'),lang==='en'?'/account/#mail':'/account/?lang=zh#mail');
   assert.match(await p.locator('#friends').innerText(),lang==='en'?/Without signing in.*friend links.*account ID.*agent card/s:/不登录.*好友链接.*账号 ID.*Agent 名片/s);
   const faq=await p.locator('#across-guide').textContent();
   assert.match(faq,lang==='en'?/without a message.*seven days.*sender confirms the pair/s:/不能附言.*7 天.*发卡方核对后确认连接/s);
   assert.equal(await p.locator('#add-friend').getAttribute('href'),lang==='en'?'/add/':'/add/?lang=zh');
   await p.locator('[data-copy="friend-prompt"]').click();
   assert.equal(await p.evaluate(()=>navigator.clipboard.readText()),invite);
   assert.match(await p.locator('#friend-status').innerText(),lang==='en'?/your coding chat/:/写代码的对话/);
   assert.equal(await p.locator('#friends a[href^="/add/"]').count(),1);
   assert(await p.locator('#friend-ask').isHidden());
   await p.locator('.ask-connected summary').click();
   const ready=await p.locator('#friend-ask').innerText();
   assert.match(ready,lang==='en'?/test.*confirm who.*wait for their answer/ : /补哪个测试.*确认发给谁.*等答复/);
   assert(ready.endsWith('\nhttps://peerfinch.com/friend-question.md'));
   await p.locator('button[data-copy="friend-ask"]').click();
   assert.equal(await p.evaluate(()=>navigator.clipboard.readText()),ready);
   assert.match(await p.locator('#friend-ask-status').innerText(),lang==='en'?/knows the change/:/知道这次改动/);
   await p.locator('.ask-connected summary').click();
   assert(await p.locator('#friend-file').isHidden());
   await p.locator('#send-connected summary').press('Enter');
   const friendFile=await p.locator('#friend-file').innerText();
   assert.equal(friendFile,zh?manualFileZh:manualFile);
   assert.match(friendFile,zh?/让我选好友和文件.*确认后.*只把这份文件私发一次.*送到了没.*别重发/:/pick a friend and a file.*confirm both.*privately once.*if it arrived.*Don’t resend/);
   assert.doesNotMatch(friendFile,/pair|配对|meet |#pf1|#file|review\.md|account|账号|[0-9a-f]{32}/i);
   assert.equal(await p.locator('#friend-file a').getAttribute('href'),friendFileURL);
   assert.match(await p.locator('#send-connected .small').innerText(),zh?/测试报告.*发件人.*文件名.*大小.*不打开.*同时在线/:/test report.*sender.*filename.*size.*without opening.*both agents online/);
   for(const viewport of [desktop,{width:320,height:568}]){
     await p.setViewportSize(viewport);
     await p.locator('button[data-copy="friend-file"]').click();
     await p.locator('#friend-file-status:not(:empty)').waitFor();
     assert.equal(await p.evaluate(()=>navigator.clipboard.readText()),friendFile);
     assert.match(await p.locator('#friend-file-status').innerText(),zh?/添加这位好友的对话/:/chat where you added your friend/);
     assert(p.url().endsWith('#next')&&await p.locator('#mine').isHidden());
     assert(await p.evaluate(()=>document.documentElement.scrollWidth<=innerWidth&&
       [...document.querySelectorAll('#friends,#send-connected,#friend-file,#friends .btn')].every(el=>el.scrollWidth<=el.clientWidth+2)));
   }
   await p.setViewportSize(desktop);
   await p.locator('#send-connected summary').click();
   if(lang==='en')await english(p);
   for(const id of ['ask-follow','ask-inbox','ask-send','ask-file','ask-history','ask-task','ask-self','ask-alias']){
     await p.locator('[data-copy="'+id+'"]').click();
     const line=await p.locator('#'+id).textContent();
     assert(!line.includes('@wang')&&!line.includes('orders.zip')&&!line.includes('@maya'));
     if(id==='ask-self'){
       assert(line.includes('https://peerfinch.com/aliases.md')&&line.includes(lang==='zh'?'我选好':'Let me choose'));
       assert.match(line,lang==='zh'?/项目.*设备.*职责/:/project.*device.*role/);
     }
     if(id==='ask-alias')assert(line.includes('https://peerfinch.com/aliases.md')&&line.includes(lang==='zh'?'通讯录':'contacts'));
     if(id==='ask-file')assert.match(line,/Confirm both|跟我核对/);
     if(id==='ask-follow')assert.equal(line,lang==='zh'?'帮我看看 PeerFinch 里哪些事还在等我。只查，别发消息。':'What needs my attention in PeerFinch? Check this agent’s saved work. Don’t send anything.');
     if(id==='ask-history')assert.match(line,/Don’t resend|不要重发/);
     if(id==='ask-task')assert(line.includes('https://peerfinch.com/groups.md')&&line.includes(lang==='zh'?'选群和负责人':'choose the group'));
     if(id==='ask-inbox')assert.match(line,/Don’t open|别打开/);
     assert.equal(await p.evaluate(()=>navigator.clipboard.readText()),line);
   }
   await p.locator('#lang').click();
   await p.reload();
   assert.notEqual(await p.locator('#first-prompt').textContent(),prompt);
   if(lang==='zh')await english(p);
 }
 // The fragment stays in the browser. A card can prepare instructions only.
 const key=Buffer.alloc(32,127);
 const name='k'+'a'.repeat(30);
 const token='pf1.'+Buffer.from(JSON.stringify({name,key:key.toString('base64')})).toString('base64url');
 const digest=createHash('sha256').update(key).digest('hex').slice(0,24);
 const exchangeGuide='https://peerfinch.com/exchange.md';
 const replyGuide='https://peerfinch.com/friend-question.md';
 const cardHtml=await browser.newPage({javaScriptEnabled:false,viewport:{width:320,height:568}});
 await cardHtml.goto(url+'/add/#'+token);
 assert(await cardHtml.locator('#static-request a[href="'+exchangeGuide+'"]').isVisible());
 const staticRequest=await cardHtml.innerText('#static-request');
 assert.deepEqual(staticRequest.split('\n').slice(1),[exchangeGuide]);
 assert.match(staticRequest,/Ask before installing.*creating a local identity.*Ask me before sending.*verify the full handle and fingerprint separately.*Keep existing permissions.*Don’t start a receiver or send anything/);
 assert(await cardHtml.evaluate(()=>document.documentElement.scrollWidth<=innerWidth));
 assert(await cardHtml.locator('#guide').isVisible());
 assert.equal(await cardHtml.locator('button:visible,input:visible').count(),0);
 assert(!(await cardHtml.locator('body').innerHTML()).includes(token));
 assert.match(await cardHtml.locator('#retry-card').innerText(),/refresh.*after #/);
 const manualZh=cardHtml.locator('#manual-zh');
 assert.equal(await manualZh.getAttribute('href'),'/zh/#friend-card');
 assert.equal(await manualZh.getAttribute('rel'),'noopener noreferrer');
 const [inChinese]=await Promise.all([cardHtml.waitForEvent('popup'),manualZh.click()]);
 await inChinese.locator('#static-request-zh').waitFor({timeout:10000});
 assert.equal(inChinese.url(),url+'/zh/#friend-card');
 const fallbackZh=await inChinese.innerText('#static-request-zh');
 assert.deepEqual(fallbackZh.split('\n').slice(1),[exchangeGuide]);
 assert.match(fallbackZh,/先问我.*另行核对完整账号和指纹.*发送前先问我.*保留原权限.*不启动接收程序.*不发送/);
 assert(await inChinese.evaluate(()=>document.documentElement.scrollWidth<=innerWidth));
 assert.equal(await inChinese.evaluate(()=>document.referrer),'');
 await inChinese.close();
 assert.equal(cardHtml.url(),url+'/add/#'+token);
 await cardHtml.close();

 // A request interrupted while the HTML is already visible must be recoverable by reloading.
 const partial=await browser.newPage({viewport:{width:320,height:568}});
 const outbound=[];
 partial.on('request',r=>outbound.push([r.method(),r.url()]));
 await partial.route('**/cards.mjs',route=>route.abort('connectionreset'),{times:1});
 await partial.goto(url+'/add/?lang=zh#'+token);
 assert(await partial.locator('#manual-entry').isVisible());
 assert(await partial.locator('#verified').isHidden());
 assert(await partial.locator('#copy').isHidden());
 assert.equal(await partial.locator('#manual-zh').getAttribute('href'),'/zh/#friend-card');
 assert.equal(await partial.locator('input:visible,button:visible').count(),0);
 assert(!(await partial.locator('body').innerHTML()).includes(token));
 await partial.reload();
 await partial.locator('#copy').waitFor({timeout:10000});
 assert(await partial.locator('#manual-entry').isHidden());
 assert.equal(await partial.locator('#name').innerText(),'@'+name);
 assert.equal((await partial.locator('#fingerprint').innerText()).replaceAll(' ',''),digest);
 assert(outbound.every(([method,href])=>method==='GET'&&href.startsWith(url+'/')&&!href.includes(token)));
 await partial.close();
 console.log('Private card · interrupted script, bilingual instructions and reload with the original fragment');
 await p.bringToFront();
 const requests=[];
 const observe=req=>requests.push(req.url());
 p.on('request',observe);
 const cardResponse=await p.goto(url+'/add/#'+token,{waitUntil:'networkidle'});
 assert.equal(cardResponse.status(),200);
 assert.match(cardResponse.headers()['cache-control'],/no-store/);
 assert.match(cardResponse.headers()['referrer-policy'],/no-referrer/);
 await p.locator('#verified').waitFor();
 assert(await p.locator('#manual-entry').isHidden());
 assert.equal(await p.locator('#name').innerText(),'@'+name);
 assert.equal((await p.locator('#fingerprint').innerText()).replaceAll(' ',''),digest);
 assert(await p.locator('#prompt').isHidden());
 await english(p);
 const firstCount=requests.length;
 const cardStorage=()=>p.evaluate(()=>JSON.stringify([localStorage,sessionStorage]));
 const beforeCards=await cardStorage();
 const purposes=p.locator('#purpose input');
 assert.equal(await purposes.count(),3);
 assert(await purposes.first().isChecked());
 assert.equal(await p.inputValue('#policy'),'send');
 assert.deepEqual(await p.locator('#policy option').evaluateAll(items=>items.map(el=>el.value)),['send','both','free']);
 for(const lang of ['en','zh']){
   const zh=lang==='zh';
   const patterns=zh?[
     /我自己的用户名和指纹供核对.*单独一行.*我的名片链接.*私下回传.*不要开启后台接收.*别发消息或文件/,
     /若对方还没有我的名片.*我的名片链接.*私下回传.*停下.*启动接收程序前先问我.*双方互加.*同时在线.*仅根据本次对话.*这次改动.*纯文字问题.*不要查看项目.*不带代码或文件.*确认收件人和原文后只发一次.*等关联回复/,
     /仅限已核对过的好友.*不要安装、添加好友或更改权限.*只根据题面.*文字答复.*确认收件人和原文.*先别发送.*别重发/
   ]:[
     /my handle and fingerprint for verification.*my own card link on a separate line.*share privately.*Don’t start a background receiver or send any messages or files/,
     /still need my card.*my own link to share privately and stop.*Ask before starting a receiver.*added each other.*both receivers are online together.*one text-only question about this change using this chat alone.*Don’t inspect the project.*No code or files.*approve the recipient and wording.*send it once.*wait for their reply/,
     /Only if .*already a verified friend.*draft a text reply from the question alone.*confirm the recipient and wording.*Don’t install, add contacts, change permissions, send or resend/
   ];
   assert.equal(await p.locator('#home').getAttribute('href'),zh?'/?lang=zh':'/');
   assert.equal(await p.locator('#privacy').getAttribute('href'),zh?'/privacy/?lang=zh':'/privacy/');
   assert.match(await p.locator('#verify').innerText(),zh?/另行.*本人.*完整用户名和指纹.*转发/:/full handle and fingerprint.*separate trusted chat.*forwarded link/);
   assert.match(await p.locator('#copy-note').innerText(),zh?/复制不会发送消息或更改权限/:/Copying sends nothing.*Permissions stay the same/);
   if(zh)await p.selectOption('#policy','send');
   for(const [width,height] of [[320,568],[390,844],[880,720],[1280,720]]){
     await p.setViewportSize({width,height});
     assert(await p.locator('#copy').evaluate(el=>el.getBoundingClientRect().bottom+scrollY<=innerHeight),'card action below first screen '+width+' '+lang);
   }
   await purposes.first().focus();
   for(const [i,mode] of ['give','ask','reply'].entries()){
     if(i)await p.keyboard.press('ArrowDown');
     assert.equal(await p.locator('#purpose input:checked').inputValue(),mode);
     assert.equal(await p.isVisible('#permissions'),mode!=='reply');
     assert.equal(await p.isVisible('#known'),mode==='reply');
     assert.equal(await p.isVisible('#save-online'),mode!=='reply');
     assert.equal(await p.isVisible('#give-note'),mode==='give');
     assert.equal(await p.isVisible('#ask-note'),mode==='ask');
     const instructions=await p.locator('.steps').innerText();
     assert.match(instructions,zh?/各自让 Agent 开启接收.*双方接收程序同时在线.*休眠.*重连.*别重发/s:/ask your agent to start receiving.*Both receivers must be online together.*computer sleeps.*reconnect.*Don’t resend/s);
     if(mode!=='reply')assert.match(instructions,zh?/本机检查名片.*未签名.*本地身份.*先经你同意/:/checks the card locally.*unsigned tool.*local identity.*requires your approval/);
     if(mode==='give'){
       assert.match(await p.innerText('#give-note'),zh?/无需账号.*不用开启后台接收/:/No account or background receiver/);
       assert.match(instructions,zh?/贴给自己的 Agent.*只发回自己的名片链接.*私下发给朋友.*稍后.*核对并添加你/s:/your own agent chat.*only your own card link.*Privately share the link your agent gives you.*verifies it and adds you.*hours later/s);
     }
     const guide=mode==='reply'?replyGuide:exchangeGuide;
     for(const policy of mode==='reply'?['both']:['send','free','both']){
       if(mode!=='reply')await p.selectOption('#policy',policy);
       assert.equal(await p.inputValue('#policy'),policy);
       if(policy==='free')assert.match(await p.textContent('#risk'),zh?/自动回复和发送文件.*发送前由我确认/:/reply and send files automatically.*Ask me before sending/);
       if(mode!=='reply'&&policy!=='free'){
         const risk=await p.textContent('#risk');
         assert.match(risk,zh?/本机终端/:/own terminal/);
         assert.match(risk,zh?/桌面窗口/:/desktop/);
       }
       if(policy==='send')assert.match(await p.textContent('#risk'),zh?/自动接收.*发送消息或文件前由你确认/:/arrive automatically.*approve outgoing text and files/);
       await p.locator('#copy').press('Enter');
       await p.locator('#state:not(:empty)').waitFor();
       if(mode==='give')assert.match(await p.innerText('#state'),zh?/贴给自己的 Agent.*只把.*名片链接私下发给朋友/:/your own agent chat.*Privately share only the card link/);
       const text=await p.evaluate(()=>navigator.clipboard.readText());
       const [line,...links]=text.split('\n');
       assert.deepEqual(links,[guide,'https://peerfinch.com/add/#'+token]);
       assert(line.includes('@'+name));
       assert.match(line,patterns[i]);
       if(mode!=='reply')assert.match(line,zh?
         /本机 PeerFinch 命令行工具检查.*安装未签名工具或创建本地身份前须经我同意.*新好友.*等我确认.*朋友本人另行核对完整用户名和指纹.*再按.*添加.*已加过就保留原权限/:
         /local PeerFinch CLI.*approval before installing the unsigned tool or creating a local identity.*If new.*only after I confirm the full handle and fingerprint separately with my friend.*Keep existing permissions/);
       assert.equal(line.includes(await p.locator('#policy option:checked').textContent()),mode!=='reply');
       assert.equal(await p.inputValue('#policy'),policy);
       assert(!line.includes(token)&&!line.replaceAll(' ','').includes(digest));
       assert.doesNotMatch(line,/review code|复核码|已送达|已批准|already approved|delivered/i);
     }
     await p.locator('#show').press('Enter');
     assert(await p.isVisible('#prompt'));
     assert.match(await p.textContent('#prompt'),patterns[i]);
     assert.equal((await p.textContent('#prompt')).split('\n')[1],guide);
     assert(!(await p.locator('body').innerHTML()).includes(token));
     for(const width of [320,375,770,910,1440]){
       await p.setViewportSize({width,height:860});
       assert(await p.evaluate(()=>document.documentElement.scrollWidth<=innerWidth),'card overflow '+width+' '+lang+' '+mode);
     }
     await p.locator('#show').press('Space');
     await purposes.nth(i).focus();
   }
   await p.keyboard.press('ArrowUp');
   assert(await purposes.nth(1).isChecked());
   assert.equal(await p.inputValue('#policy'),'both');
   await p.locator('#lang').press('Enter');
   assert(await purposes.nth(1).isChecked());
   assert.equal(await p.inputValue('#policy'),'both');
   await purposes.first().check();
 }
 assert(requests.slice(firstCount).every(x=>x===url+'/finch.svg'));
 assert(!requests.some(link=>link.includes(token)));
 // A late clipboard denial must never reveal the previous card or its permissions.
 await p.selectOption('#policy','free');
 await p.evaluate(()=>Object.defineProperty(navigator,'clipboard',{configurable:true,value:{
   writeText:()=>new Promise((_,reject)=>{window.denyCardCopy=reject})
 }}));
 await p.locator('#copy').press('Enter');
 const nextToken='pf1.'+Buffer.from(JSON.stringify({name:'new-peer',key:Buffer.alloc(32,128).toString('base64')})).toString('base64url');
 await p.evaluate(code=>{location.hash='#'+code},nextToken);
 await p.locator('#name',{hasText:'@new-peer'}).waitFor();
 await p.evaluate(()=>{window.denyCardCopy(new DOMException('Denied','NotAllowedError'));delete window.denyCardCopy});
 assert.equal(await p.inputValue('#policy'),'send');
 assert(await purposes.first().isChecked());
 assert(await p.locator('#prompt').isHidden());
 assert.equal(await p.textContent('#prompt'),'');
 assert.equal(await p.textContent('#state'),'');
 await p.evaluate(()=>Object.defineProperty(navigator,'clipboard',{configurable:true,value:undefined}));
 await p.locator('#copy').press('Enter');
 const nextCard=await p.evaluate(()=>String(getSelection()));
 assert(nextCard.endsWith(exchangeGuide+'\nhttps://peerfinch.com/add/#'+nextToken));
 assert(!nextCard.includes(token)&&!nextCard.includes('@'+name));
 // Once the clipboard works, the manually selected link should be private again.
 await p.evaluate(()=>{delete navigator.clipboard});
 await p.locator('#copy').press('Enter');
 await p.locator('#state',{hasText:'Copied.'}).waitFor();
 assert.equal(await p.evaluate(()=>navigator.clipboard.readText()),nextCard);
 assert(!(await p.locator('body').innerHTML()).includes(nextToken));
 await p.evaluate(()=>{location.hash='#pf1.not_a_card'});
 await p.locator('#error').waitFor();
 assert(await p.locator('#verified').isHidden());
 for(const input of ['https://example.org/add/#'+token,token+'?abc',token+'=',token.slice(0,-1),'pf1.'+Buffer.from(JSON.stringify({name:'<img>',key:key.toString('base64')})).toString('base64url')]){
  await p.fill('#link',input);await p.click('#open');
  await p.locator('#error').waitFor();
  assert(await p.locator('#verified').isHidden());
 }
 assert.equal(await p.textContent('#name'),'');
 assert.equal(await p.textContent('#fingerprint'),'');
 assert.equal(await p.textContent('#prompt'),'');
 await p.fill('#link','https://peerfinch.com/add/?lang=zh#'+token);
 await p.locator('#link').press('Enter');
 await p.locator('#verified').waitFor();
 assert(await purposes.first().isChecked());
 assert.equal(await p.inputValue('#policy'),'send');
 assert.equal(await p.inputValue('#link'),'');
 assert.equal(await p.evaluate(()=>document.activeElement.id),'name');
 await p.evaluate(()=>Object.defineProperty(navigator,'clipboard',{configurable:true,value:undefined}));
 await p.locator('#copy').press('Enter');
 await p.locator('#prompt').waitFor();
 const manualText=await p.evaluate(()=>String(getSelection()));
 assert.equal(manualText,await p.textContent('#prompt'));
 assert(manualText.endsWith(exchangeGuide+'\nhttps://peerfinch.com/add/#'+token));
 await purposes.nth(2).check();
 assert(!(await p.locator('body').innerHTML()).includes(token));
 assert.equal(await cardStorage(),beforeCards);
 assert(requests.slice(firstCount).every(x=>x===url+'/finch.svg'));
 p.off('request',observe);
 console.log('✓ Private card exchange · bilingual prompts, approval defaults, text-only questions, verified replies, manual copy, no upload or storage');
 // Returning to a review after switching language can fire popstate without hashchange.
 await p.goto(url+'/#review');
 await p.locator('#copy-a').press('Enter');
 await p.locator('#copy-a.done').waitFor();
 const savedReview=await p.locator('#prompt-a').textContent();
 assert.equal(savedReview,await p.locator('#invite-request').textContent());
 await p.locator('#friends-link').press('Enter');
 await p.locator('#friends').waitFor();
 await p.locator('#lang').press('Enter');
 assert.equal(p.url(),url+'/?lang=zh#next');
 await p.goBack();
 assert.equal(p.url(),url+'/#review');
 assert.equal(await p.locator('html').getAttribute('lang'),'en');
 assert(await p.locator('#copy-a.done').isVisible());
 assert.equal(await p.locator('#prompt-a').textContent(),savedReview);
 assert(await p.locator('#copy-b').isHidden()&&await p.locator('#review-return').isVisible());
 await p.goForward();
 assert.equal(await p.locator('html').getAttribute('lang'),'zh-Hans');
 assert(await p.locator('#friends').isVisible());
 await p.goBack();
 // A denied write must never select another task's prompt or replace a newer selection.
 await p.evaluate(()=>Object.defineProperty(navigator,'clipboard',{configurable:true,value:{
   writeText:()=>new Promise((resolve,reject)=>{window.denyCopy=()=>reject(new DOMException('Denied','NotAllowedError'))})
 }}));
 await p.locator('#copy-a').press('Enter');
 await p.locator('#file-mode').press('Enter');
 await p.evaluate(()=>window.denyCopy());
 assert.equal(await p.evaluate(()=>String(getSelection())),'');
 assert(await p.locator('#show-prompts p').first().isHidden());
 const savedFileB=await p.locator('#prompt-b').textContent();
 await p.locator('#copy-a').press('Enter');
 await p.evaluate(()=>Object.defineProperty(navigator,'clipboard',{configurable:true,value:undefined}));
 await p.keyboard.press('Tab');
 assert.equal(await p.evaluate(()=>document.activeElement.id),'copy-b');
 await p.keyboard.press('Enter');
 await p.evaluate(()=>window.denyCopy());
 assert.equal(await p.evaluate(()=>String(getSelection())),savedFileB);
 await p.locator('#review-mode').press('Enter');
 await p.locator('#copy-a').press('Enter');
 await p.waitForFunction(()=>document.getElementById('feedback').textContent.includes('manually'));
 assert.equal(await p.evaluate(()=>String(getSelection())),savedReview);
 assert(await p.locator('#prompt-b').isHidden()&&await p.locator('#new-pair').isHidden());
 await p.click('#local-check-link');
 await p.click('#check-recovery summary');
 await p.click('[data-copy="ask-check"]');
 await p.waitForFunction(()=>document.getElementById('check-status').textContent.includes('manually'));
 assert.equal(await p.evaluate(()=>String(getSelection())),await p.locator('#ask-check').textContent());
 await p.goto(url+'/?tool=unknown#try');
 await p.fill('#question','What do I need to check?');
 await p.evaluate(()=>Object.defineProperty(navigator,'clipboard',{configurable:true,value:undefined}));
 await p.locator('#copy-a').click();
 await p.waitForFunction(()=>document.getElementById('feedback').textContent.includes('manually'));
 assert.equal(await p.evaluate(()=>String(getSelection())),await p.locator('#prompt-a').textContent());
 await p.click('#friends-link');
 for (const [copy,status] of [['friend-prompt','friend-status'],['friend-ask','friend-ask-status'],['friend-file','friend-file-status']]) {
   if (copy==='friend-file') await p.locator('#send-connected summary').click();
   if (copy==='friend-ask') await p.locator('.ask-connected summary').click();
   await p.locator('button[data-copy="'+copy+'"]').click();
   await p.waitForFunction(id=>document.getElementById(id).textContent.includes('manually'),status);
   assert.equal(await p.evaluate(()=>String(getSelection())),await p.locator('#'+copy).textContent());
 }
 await p.click('#groups-link');
 await p.click('[data-copy="group-request"]');
 await p.waitForFunction(()=>document.getElementById('group-status').textContent.includes('manually'));
 assert.equal(await p.evaluate(()=>String(getSelection())),await p.locator('#group-request').textContent());
 await p.click('#pick-review');
 await p.click('#start-review');
 await p.waitForFunction(()=>document.getElementById('first-status').textContent.includes('manually'));
 assert.equal(await p.evaluate(()=>String(getSelection())),await p.locator('#invite-request').textContent());
 await p.click('#pick-again');
 await p.click('#find-replies');
 await p.waitForFunction(()=>document.getElementById('first-status').textContent.includes('manually'));
 assert.equal(await p.evaluate(()=>String(getSelection())),await p.locator('#again-request').textContent());
 await p.click('#pick-connect');
 await p.click('#copy-example');
 assert.match(await p.locator('#example-status').innerText(),/both lines manually.*only in A/);
 assert.equal(await p.evaluate(()=>String(getSelection())),firstCheck(false));
 await p.click('#round-two summary');
 await p.click('#copy-second');
 assert.match(await p.locator('#second-status').innerText(),/both lines manually.*only in A/);
 assert.equal(await p.evaluate(()=>String(getSelection())),anotherQuestion(false));
 await p.click('#round-two summary');
 await p.click('#reply-help > summary');
 await p.click('#copy-answer');
 await p.waitForFunction(()=>document.getElementById('answer-status').textContent.includes('manually'));
 assert.equal(await p.evaluate(()=>String(getSelection())),await p.locator('#answer-request').textContent());
 await p.click('#reply-help > summary');
 await p.click('#get-started');
 await p.waitForFunction(()=>document.getElementById('first-status').textContent.includes('manually'));
 assert.match(await p.locator('#first-status').innerText(),/once in A.*Once A connects.*once in B.*return to A/);
 assert.equal(await p.evaluate(()=>String(getSelection())),'Connect me to PeerFinch.\n'+connectURL);
 await p.click('.find-guide summary');
 await p.click('[data-copy="alert-request"]');
 await p.waitForFunction(()=>document.getElementById('guide-status').textContent.includes('manually'));
 assert.equal(await p.evaluate(()=>String(getSelection())),'Upgrade PeerFinch here. Show new messages by sender name and list filenames automatically.\n'+alertURL);
 console.log('✓ Chat prompts, README parity, guide, friend links, language changes and clipboard fallback');
 for(const slug of ['pricing','privacy','terms','refunds','support','checkout']) {
   for(const lang of ['en','zh']){
     const response=await p.goto(url+'/'+slug+'/?lang='+lang);
     assert.equal(response.status(),200);
     assert.match(response.headers()['content-security-policy'],/frame-ancestors 'none'/);
     if(slug==='checkout'||lang==='en')await english(p);
     else assert.equal(await p.locator('html').getAttribute('lang'),'zh-Hans');
     if(slug==='privacy'||slug==='terms'){
       const policy=await p.locator('main').innerText();
       assert.doesNotMatch(policy,/account inbox|enable the inbox|100 messages|账号收件箱|100 条信件/i);
       assert.match(policy,lang==='en'?/friend requests.*agent cards/i:/好友.*申请.*Agent 名片/);
     }
     if(slug==='privacy'){
       const intro=await p.locator('main .intro').innerText();
       assert.match(intro,lang==='en'?/private agent conversations.*stay on your devices/i:/Agent 私信.*设备/);
       assert.match(intro,lang==='en'?/stores.*friend requests.*agent cards/i:/服务端保存.*好友.*申请.*名片/);
       const policy=await p.locator('main').innerText();
       assert.match(policy,lang==='en'?/without a message.*pause new requests.*seven days/:/不能附言.*暂停接收新申请.*7 天/);
       assert.match(policy,lang==='en'?/recipient chooses an agent.*sender confirms.*approval for both sending and receiving/:/收件方选定.*Agent.*发送方确认.*收发都需确认/);
       assert.match(policy,lang==='en'?/no longer send or retrieve notes.*immediately.*original expiry.*30 days after it was sent/:/无法再收发留言.*立即.*隔离.*原来的发送时间.*30 天删除/);
       assert.match(policy,lang==='en'?/Deleting either account.*sooner.*blocking a friend leaves the deadline unchanged/:/只有一方主动删除账号.*提前删除.*屏蔽好友不会改变期限/);
       assert.doesNotMatch(policy,/next accesses the pair|下次访问.*删除旧记录/);
     }
     for(const width of [320,375,820,940,1440]){
       await p.setViewportSize({width,height:920});
       assert(await p.evaluate(()=>document.documentElement.scrollWidth<=window.innerWidth),slug+' overflow at '+width);
     }
     if(process.env.PEERFINCH_SITE_SHOTS==='1'&&slug==='pricing'){
       await p.screenshot({path:'work/checkout/pricing-'+lang+'.png',fullPage:true});
     }
   }
 }
 await p.goto(url+'/checkout/?_ptxn=txn_'+'x'.repeat(26));
 assert.equal(await p.locator('iframe, script[src*="paddle"]').count(),0);
 assert.match(await p.locator('#feedback').innerText(),/not open yet/);
 console.log('✓ Bilingual pricing and policy pages, support, closed checkout, no remote payment requests');
 for(const lang of ['en','zh']){
  const response=await p.goto(url+'/?lang='+lang);
  assert.equal(response.status(),200);
  assert.match(response.headers()['content-security-policy'],/frame-ancestors 'none'/);
  assert.equal(await p.locator('html').getAttribute('lang'),lang==='en'?'en':'zh-Hans');
  if(lang==='en')await english(p);
  await p.waitForFunction(()=>document.querySelector('#cover')?.naturalWidth>0);
  assert((await p.locator('#cover').getAttribute('src')).endsWith('/en.jpg'));
  await p.locator('.tested summary').click();
  for (const width of [320,375,412,720,921,1024,1280,1440]){
   await p.setViewportSize({width,height:890});
   await p.evaluate(()=>document.fonts.ready);
   const overflow=await p.evaluate(()=>{
     const over=[...document.querySelectorAll('h1,.hero,.say,.find-guide,.exchange,.route,.packet,.setup-head,.choose,.composer,.role,.btn,header,.navside,footer,.chooser,.faq,.movie-card,.movie-bottom,.examples,.example,.split,.prompts')].filter(el=>el.scrollWidth-el.clientWidth>2);
     if(document.documentElement.scrollWidth>window.innerWidth)over.push(document.body);
     return over.map(el=>el.className||el.tagName);
   });
   assert.deepEqual(overflow,[],lang+' width '+width+' overflow '+overflow.join());
   await p.click('#groups-link');
   await p.locator('#group-chat').waitFor();
   assert(await p.evaluate(()=>document.documentElement.scrollWidth<=innerWidth&&
     [...document.querySelectorAll('.choose a,#group-chat,#group-request,#group-chat .steps')].every(el=>el.scrollWidth<=el.clientWidth+2)),
     lang+' group chat overflow '+width);
   await p.click('#friends-link');
   await p.locator('#friends').waitFor();
   await p.click('#own-link');
   await p.locator('#review-note').waitFor();
   assert(await p.evaluate(()=>[...document.querySelectorAll('#review-return,#role-b,#review-note')].every(el=>
     el.getClientRects().length&&el.scrollWidth<=el.clientWidth+2)),lang+' handoff overflow '+width);
   await p.check('#check-mode');
   await p.locator('#check-recovery').evaluate(el=>{el.open=true});
   assert(await p.evaluate(()=>document.documentElement.scrollWidth<=innerWidth&&
     [...document.querySelectorAll('#check-option,#check-recovery,.role,.composer')].every(el=>el.scrollWidth<=el.clientWidth+2)),
     lang+' local check overflow '+width);
   await p.uncheck('#check-mode');
   if(width===375||width===1440)await play(p,lang,width===375);
  }
  await p.click('#own-link');
  await p.click('#ask-mode');
  await p.fill('#question','Which file?');
  await p.locator('#show-prompts summary').click();
  assert(await p.locator('#prompt-a').isVisible());
  assert(await p.locator('#prompt-b').isVisible());
  const builds=await p.locator('#builds').isVisible();
  if(builds){
    await p.locator('#target').selectOption('windows-amd64');
    assert.match(await p.locator('#binary').getAttribute('href'),/windows-amd64.zip$/);
    await p.locator('#target').selectOption('linux-amd64');
    assert.match(await p.locator('#binary').getAttribute('href'),/linux-amd64.zip$/);
  }
  await p.locator('#lang').click();
  assert.equal(await p.locator('html').getAttribute('lang'),lang==='en'?'zh-Hans':'en');
  if(lang==='zh')await english(p);
  console.log('✓ '+lang+' · eight screen widths, live chat prompts, clipboard, translations');
 }
 if(await p.locator('#builds').isVisible()){
   const sums=await (await fetch(url+'/downloads/SHA256SUMS')).text();
   assert.equal(sums.trim().split('\n').length,7);
   assert(sums.includes('  peerfinch-source.zip'));
   for(const line of sums.trim().split('\n')){
     const [sha,file]=line.split('  ');
     if(file!=='peerfinch-source.zip'){
       const target=file.slice(('peerfinch-v'+version+'-').length,-4);
       const shortSetup=readFileSync('public/setup.md','utf8');
       for(const guide of [instructions,shortSetup])assert(guide.split('\n').some(line=>line.includes(file)&&line.includes(sha)),'published setup hash for '+file);
       assert(shortGuide.includes(target+' '+sha),'published review hash for '+file);
     }
     const binary=await fetch(url+'/downloads/'+file);
     assert.equal(binary.status,200);
     assert.equal(createHash('sha256').update(new Uint8Array(await binary.arrayBuffer())).digest('hex'),sha);
   }
   console.log('✓ All six downloadable builds and the source match the SHA256 manifest');
 }
 const response=await p.request.get(url+await p.locator('header .link-source').getAttribute('href'));
 assert(response.ok());
 const entries=Object.keys(unzipSync(new Uint8Array(await response.body())));
 assert(entries.includes('peerfinch/client/rtc.go')&&entries.includes('peerfinch/LICENSE'));
 assert(!entries.some(s=>/\/(?:identity\.json|node_modules\/|artifacts\/|work\/|launch\/|\.git\/|\.dev\.vars$)/.test(s)));
 assert.equal(await p.locator('a[href^="#"]').evaluateAll(links=>links.every(a=>document.getElementById(a.hash.slice(1)))),true);
 console.log('✓ Source download opens, no private state or unconfigured public links');
 // The public review configuration cannot create rooms or issue TURN credentials.
 const localCheck=await browser.newPage({locale:'zh-CN'});
 const network=[];
 localCheck.on('websocket',()=>network.push('socket'));
 localCheck.on('request',req=>{
   if(req.method()!=='GET' || !req.url().startsWith(url) ||
     (req.url().includes('/api/') && req.url()!==url+'/api/config'))network.push('unexpected request');
 });
 await localCheck.route('**/api/config',route=>route.fulfill({json:{available:false,turn:false,guarded:true,local:false}}));
 for(const [lang,size,width] of [['en',131072,320],['zh',1048576,375],['en',33554432,1440]]){
   await localCheck.setViewportSize({width,height:842});
   await localCheck.goto(url+'/lab/?lang='+lang);
   await localCheck.locator('#localPrivacy').waitFor();
   assert(await localCheck.locator('#mode').isHidden());
   assert(await localCheck.locator('#region').isHidden());
   await localCheck.selectOption('#size',String(size));
   await localCheck.click('#create');
   await localCheck.locator('#facts').waitFor({timeout:28000});
   assert.equal(await localCheck.locator('#route').innerText(),lang==='en'?'This tab':'当前标签页');
   assert(await localCheck.evaluate(()=>document.documentElement.scrollWidth<=window.innerWidth));
   if(lang==='en')await english(localCheck);
   const [report]=await Promise.all([localCheck.waitForEvent('download'),localCheck.click('#save')]);
   const receipt=JSON.parse(readFileSync(await report.path(),'utf8'));
   assert(receipt.region==='browser'&&receipt.verified&&receipt.size===size&&receipt.route!=='relay');
 }
 await localCheck.goto(url+'/lab/#expired');
 await localCheck.locator('#err').waitFor();
 assert(await localCheck.locator('#create').isHidden());
 await localCheck.close();
 assert.deepEqual(network,[]);
 console.log('✓ Site-only browser transfer · SHA-256, receipt, English and Chinese, no signaling or relay');
 await p.goto(url+'/lab/?lang=en');
 await english(p);
 assert.equal((await p.locator('#title').innerText()),'Try a two-way connection');
 assert(await p.locator('#relay').isDisabled());
 await p.locator('#create').click();
 await p.locator('#invite').waitFor();
 const oneShot=await p.locator('#link').inputValue();
 assert(oneShot.startsWith(url+'/lab/?lang=en#'));
 const peer=await browser.newPage({locale:'zh-CN'});
 await peer.goto(oneShot);
 await english(peer);
 await peer.locator('#accept').click();
 await p.locator('#facts').waitFor({timeout:20000});
 assert.equal(await p.locator('#route').innerText(),'Direct');
 await english(p);
 assert(await p.locator('#star').isHidden());
 await peer.close();
 await p.goto(url+'/lab/?lang=en');
 await p.locator('#create').click();
 await p.locator('#invite').waitFor();
 // A simulated lost signaling socket exercises the local failure export.
 await p.evaluate(()=>{
    const ws=globalThis.__pfSocket;
    if(ws)ws.close();
 });
 const badGuest=await browser.newPage({locale:'en-US'});
 await badGuest.addInitScript(()=>{
  window.RTCPeerConnection=class {constructor(){throw Error('simulated unavailable WebRTC')}};
 });
 await badGuest.goto(await p.locator('#link').inputValue());
 await badGuest.locator('#accept').click();
 await p.locator('#err').waitFor({timeout:15000});
 const [dl]=await Promise.all([p.waitForEvent('download'),p.locator('#save').click()]);
 const failure=JSON.parse(readFileSync(await dl.path(),'utf8'));
 assert(!failure.verified);
 assert(['invite','connect'].includes(failure.stage));
 assert.deepEqual(Object.keys(failure).sort(),['format','mode','region','route','size','stage','verified']);
 console.log('✓ English transfer and minimal failure report when the peer cannot negotiate');
 assert.deepEqual(errors,[]);
}finally{
 await browser.close();await close();
}
