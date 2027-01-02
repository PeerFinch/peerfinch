// Launch a private headless browser, fulfill every request from public/ and
// stop one resource at a time. Run from the source tree with playwright-core.
import assert from 'node:assert/strict';
import {existsSync,readFileSync} from 'node:fs';
import {chromium} from 'playwright-core';
import {connectPrompt} from '../public/agent-prompt.mjs';

const origin='https://resilience.invalid';
const assets=new Set(['/','/zh/','/site.mjs','/once.css','/once.svg','/base.css','/site.css','/finch.svg',
  '/recordings/en.jpg','/guide/staged.mjs','/guide/guide.css','/zh/home.css']);
const policy=readFileSync('public/_headers','utf8').match(/Content-Security-Policy: (.+)/)[1];
const executablePath=process.env.CHROME_PATH||['/usr/bin/google-chrome','/usr/bin/chromium',
  '/Applications/Google Chrome.app/Contents/MacOS/Google Chrome'].find(existsSync);
const browser=await chromium.launch({executablePath,args:['--host-resolver-rules=MAP * ~NOTFOUND','--ozone-platform=headless']});
const errors=[];
const page=await browser.newPage({offline:true,serviceWorkers:'block',viewport:{width:320,height:568},
  isMobile:true,hasTouch:true,permissions:['clipboard-write'],reducedMotion:'reduce'});
page.setDefaultTimeout(5000);
page.on('pageerror',error=>errors.push(String(error)));
let blocked,release,gate,seen,freshLabel=false;
await page.route('**/*',async route=>{
  const request=route.request(),u=new URL(request.url());
  if (request.method()==='GET'&&u.origin===origin) {
    if (['/api/config','/downloads/versions.json'].includes(u.pathname)) return route.fulfill({json:{}});
    if (assets.has(u.pathname)) {
      // The logo and favicon share a URL. Interrupt the first request only.
      if (blocked===u.pathname&&(blocked!=='/finch.svg'||!seen)) {
        seen++;
        if(gate)await gate;
        else return route.abort('internetdisconnected');
      }
      if (freshLabel && u.pathname==='/') {
        const body=readFileSync('public/index.html','utf8').replace('Who replied since yesterday?', 'Newer prompt: who replied?');
        return route.fulfill({body,contentType:'text/html',headers:{'Content-Security-Policy':policy}});
      }
      return route.fulfill({path:'public'+u.pathname+(u.pathname.endsWith('/')?'index.html':''),
        headers:{'Content-Security-Policy':policy,'Referrer-Policy':'no-referrer'}});
    }
  }
  errors.push('Unexpected request '+request.url());
  return route.abort();
});
const controls={
  once:['#once-request','#copy-once','Ask another agent what I missed.','问问另一个 Agent，我漏了什么？'],
  connect:['#first-request','#get-started','Connect me to PeerFinch.','帮我接入 PeerFinch。'],
  review:['#invite-request','#start-review','Ask another agent how to test this change.','问问另一个 Agent，这次改动该怎么测？']
};
const promptFor=(task,zh)=>controls[task][zh?3:2]+'\nhttps://peerfinch.com/'+task+'.md';
async function visit(path,failure,hold=false){
  await page.goto('about:blank');
  blocked=failure;
  seen=0;
  gate=hold?new Promise(r=>release=r):null;
  await page.goto(origin+path,{waitUntil:hold?'commit':'load'});
  if(!hold)assert.equal(seen,failure===null?0:1,'Expected one failed request for '+failure);
}
async function first(selector){
  const box=await page.locator(selector).boundingBox(),view=page.viewportSize();
  assert(box&&box.x>=0&&box.y>=0&&box.x+box.width<=view.width+.5&&box.y+box.height<=view.height+.5,
    [page.url(),blocked,selector,'outside viewport',JSON.stringify(box)].join(' '));
}
async function paste(expected,manual=false){
  if(manual){
    assert.equal(await page.evaluate(()=>String(getSelection())),expected);
    await page.keyboard.press('ControlOrMeta+c');
  }
  await page.evaluate(()=>{
    const field=document.createElement('textarea');
    field.id='paste-destination';
    document.body.append(field);
    field.focus({preventScroll:true});
  });
  await page.keyboard.press('ControlOrMeta+v');
  const field=page.locator('#paste-destination');
  assert.equal(await field.inputValue(),expected);
  await field.evaluate(field=>field.remove());
}
async function verify(task,zh,canonical,manual=false){
  const [prompt,button]=canonical&&task!=='once'?['#ask-'+task,'[data-prompt=ask-'+task+']']:controls[task];
  const expected=promptFor(task,zh);
  assert.equal(await page.locator('html').getAttribute('lang'),zh?'zh-Hans':'en');
  assert(await page.evaluate(()=>document.documentElement.scrollWidth<=innerWidth));
  // Do not let an action auto-scroll before checking the first visible task.
  await first(prompt);
  assert.equal(await page.locator(prompt).innerText(),expected);
  assert.equal(await page.locator(button).isVisible(),!manual);
  for (const [kind,[other]] of Object.entries(controls)) {
    if(kind!==task&&!canonical)assert(await page.locator(other).isHidden(),kind+' on '+page.url()+' without '+blocked);
  }
  if(canonical&&task!=='once')assert(await page.locator('#once-request').isHidden());
  if(canonical&&task==='once')assert(await page.locator('#ask-connect').isHidden());
  const lookup=page.locator('#lookup-here');
  assert(await lookup.isHidden());
  assert.equal(await lookup.isChecked(),false);
  if(manual){
    await page.locator(prompt).selectText();
    await paste(expected,true);
  }else{
    await first(button);
    const status=task==='once'?'#once-status':canonical?'#'+task+'-copied':'#first-status';
    await page.evaluate(()=>navigator.clipboard.writeText(''));
    await page.locator(button).tap();
    await page.locator(status+':not(:empty)').waitFor();
    await paste(expected);
    await page.evaluate(()=>Object.defineProperty(navigator,'clipboard',{configurable:true,value:undefined}));
    await page.locator(button).tap();
    await page.locator(status).filter({hasText:/manually|手动/}).waitFor();
    await paste(expected,true);
    if(task==='once'){
      await page.locator('#question-options summary').tap();
      assert(await lookup.isVisible());
      await lookup.tap();
      const extra=zh?'请先问我是否同意保存，方便在原对话按问题找回答复。':' Ask me before saving so I can find replies by question here.';
      const selected=expected.replace('\n',extra+'\n');
      assert.equal(await page.locator(status).textContent(),'');
      assert.equal(await page.locator(prompt).innerText(),selected);
      await page.locator(button).tap();
      await page.locator(status).filter({hasText:/manually|手动/}).waitFor();
      await paste(selected,true);
    }
    await page.evaluate(()=>{delete navigator.clipboard});
  }
}
try{
  if(process.argv.includes('--hold-main')){
    // While the first module itself is pending, the browser can already
    // apply :target. The user may select text without waiting for script.
    for(const prefix of ['/','/?lang=zh','/zh/'])for(const task of ['once','connect','review']){
      const canonical=prefix==='/zh/';
      const path=prefix+'#'+task;
      await visit(path,canonical?'/guide/staged.mjs':'/site.mjs',true);
      await page.waitForLoadState('domcontentloaded');
      await page.waitForFunction(()=>performance.getEntriesByName('first-contentful-paint').length>0);
      if(!canonical)await first('.quick-label a[href="/zh/#'+task+'"]');
      await verify(task,canonical,canonical,true);
      assert.equal(seen,1);
      // Hold a native selection as the delayed module takes over.
      if(task==='once')await page.locator('#once-request').selectText();
      release();
      await page.waitForLoadState('load');
      const button=canonical&&task!=='once'?'[data-prompt=ask-'+task+']':controls[task][1];
      await page.locator(button).waitFor();
      assert.equal(page.url(),origin+path);
      assert.equal(await page.locator('html').getAttribute('lang'),prefix==='/'?'en':'zh-Hans');
      if(task==='once')assert.equal(await page.evaluate(()=>String(getSelection())),
        prefix==='/?lang=zh'?'':promptFor(task,canonical));
    }
    for(const file of ['/base.css','/site.css']){
      await visit('/?lang=zh#connect',file,true);
      await page.locator('body:not([data-static])').waitFor({state:'attached'});
      assert.equal(seen,1);
      release();
      await page.waitForLoadState('load');
      await page.waitForFunction(()=>performance.getEntriesByName('first-contentful-paint').length>0);
      assert.equal(await page.locator('body').getAttribute('data-plain'),null);
      await verify('connect',true,false);
    }
    assert.deepEqual(errors,[]);
    console.log('✓ Pending home modules preserve all three static intents. A late stylesheet restores the regular layout.');
  }
  let count=0;
  for(const prefix of ['/','/?lang=zh','/zh/']){
    const canonical=prefix==='/zh/';
    for(const hash of ['','#once','#review','#connect']){
      const task=hash.slice(1)||'once';
      const files=canonical?['/guide/staged.mjs','/guide/guide.css','/zh/home.css','/base.css','/finch.svg']:
        ['/site.mjs',null,'/site.css','/base.css','/finch.svg','/recordings/en.jpg'];
      if(task==='once')files.push('/once.css');
      for(const failure of files){
        const path=prefix+hash;
        await visit(path,failure);
        const manual=failure==='/site.mjs'||failure==='/guide/staged.mjs';
        const chinese=canonical||(prefix!=='/'&&failure!=='/site.mjs');
        const link='.quick-label a[href="/zh/#'+task+'"]';
        if(failure==='/site.mjs')await first(link);
        await verify(task,chinese,canonical,manual);
        assert.equal(page.url(),origin+path);
        if(failure==='/site.mjs'){
          await page.locator(link).tap();
          await page.waitForURL(origin+'/zh/#'+task);
          await verify(task,true,true);
        }
        assert.deepEqual(errors,[]);
        count++;
      }
    }
  }
  console.log('✓ '+count+' offline cases with zero or one interrupted resource, real paste and denied clipboard at 320×568');
  await visit('/?lang=zh#catch-up','/site.mjs');
  const morning=page.locator('#catch-up');
  await morning.locator('summary').tap();
  assert(await morning.locator('#catch-request').isVisible());
  assert(await morning.locator('#copy-catch-up').isHidden());
  await morning.locator('a[href="/zh/#catch-up"]').tap();
  await page.waitForURL(origin+'/zh/#catch-up');
  assert(await page.locator('#ask-catch-up').isVisible());
  freshLabel=true;
  await visit('/?lang=zh#catch-up',null);
  const backup=morning.locator('a[href="/zh/#catch-up"]');
  assert(await backup.isVisible());
  assert(await morning.locator('#copy-catch-up').isHidden());
  await page.locator('#lang').tap();
  assert(await backup.isHidden());
  assert(await morning.locator('#copy-catch-up').isVisible());
  assert.match(await morning.locator('#catch-request').innerText(),/Newer prompt/);
  freshLabel=false;
  console.log('✓ Morning links work without scripts and new prompts offer a Chinese fallback with an older script.');
  // Keep the fixed device request identical to the account page, without a
  // network dependency on agent-prompt.mjs, even if one stylesheet is missing.
  for(const file of [null,'/site.css','/base.css']){
    await visit('/?lang=zh#devices',file);
    for(const zh of [true,false]){
      const expected=connectPrompt(zh),request=page.locator('#account-prompt');
      assert.equal(await request.textContent(),expected);
      assert.equal(await request.locator('a').getAttribute('href'),expected.split('\n')[1]);
      await page.evaluate(()=>navigator.clipboard.writeText(''));
      await page.locator('#copy-connect').tap();
      await page.locator('#account-status:not(:empty)').waitFor();
      await paste(expected);
      await page.evaluate(()=>Object.defineProperty(navigator,'clipboard',{configurable:true,value:undefined}));
      await page.locator('#copy-connect').tap();
      await page.locator('#account-status').filter({hasText:/manually|手动/}).waitFor();
      assert.equal(await request.innerText(),expected);
      await paste(expected,true);
      await page.evaluate(()=>{delete navigator.clipboard});
      await page.locator('#lang').tap();
    }
  }
  assert.deepEqual(errors,[]);
  console.log('✓ No homepage request for agent-prompt.mjs. Both languages match the account prompt on copy and manual paste.');
}finally{
  release?.();
  await browser.close();
}
