import assert from 'node:assert/strict';
import {chromium} from 'playwright-core';
import {pilot,chrome} from './fixture.mjs';

const {url,close}=await pilot({relay:false,locked:false});
const errors=[];
let browser;
try {
  browser=await chromium.launch({executablePath:chrome(),headless:true});
  for(const js of [true,false]){
    const p=await browser.newPage({javaScriptEnabled:js,reducedMotion:'reduce',serviceWorkers:'block'});
    p.setDefaultTimeout(7000);
    p.on('pageerror',e=>errors.push(e.message));
    await p.route('**/*',route=>{
      const request=route.request();
      if(request.method()==='GET'&&new URL(request.url()).origin===url)return route.continue();
      errors.push('Unexpected request '+request.url());
      return route.abort();
    });
    // Exercise both clipboard paths without touching the system clipboard.
    if(js)await p.addInitScript(()=>Object.defineProperty(navigator,'clipboard',{value:{
      async writeText(text){
        if(window.denyCopy)throw new DOMException('Denied','NotAllowedError');
        window.copied=text;
      }
    }}));
    for(const zh of [false,true]){
      const path=(zh?'/zh/':'/guide/')+'order-retry/';
      const connect=zh?'/?lang=zh#connect':'/#connect';
      assert.equal((await p.goto(url+path)).status(),200);
      assert.equal(await p.locator('html').getAttribute('lang'),zh?'zh-Hans':'en');
      assert.equal(await p.locator('link[rel=canonical]').getAttribute('href'),'https://peerfinch.com'+path);
      assert.equal(await p.locator('nav [hreflang]').getAttribute('href'),zh?'/guide/order-retry/':'/zh/order-retry/');
      assert.equal(await p.locator('#try a[href$="#connect"]').getAttribute('href'),connect);
      assert.equal(await p.locator('.scope a').getAttribute('href'),'https://github.com/PeerFinch/peerfinch/blob/main/docs/order-retry.mjs');
      for(const width of [1280,320,360]){
        await p.setViewportSize({width,height:760});
        assert(await p.evaluate(()=>document.documentElement.scrollWidth<=innerWidth),path+' overflow at '+width);
      }
      const numbers=selector=>p.locator(selector).evaluateAll(cells=>cells.map(el=>el.innerText.match(/\d+/g)?.map(Number)));
      assert.deepEqual(await numbers('tbody td'),[[1],[1],[2],[1],[1,1],[1,2]]);
      async function result(overlap){
        assert.deepEqual(await numbers('.plot strong'),[[1],[1]]);
        assert.deepEqual(await numbers('.counts strong'),[[overlap?2:1],[1]]);
        const [first,retry]=await p.locator('.track span').evaluateAll(bars=>bars.map(el=>el.getBoundingClientRect()));
        assert.equal(retry.left<first.right,overlap);
      }
      await result(true);
      const copy=p.locator('[data-copy="ask"]'),prompt=await p.locator('#ask').innerText();
      assert.match(prompt,/PeerFinch/);
      assert.match(prompt,zh?/等这条问题的回复.*已送达.*专属提醒.*别重发/:/Wait for the reply to this question.*delivered but unanswered.*reminder.*Don't resend/);
      assert.match(await p.locator('#try a[href="/answer.md"]').locator('..').innerText(),
        zh?/私下.*原对话.*没答过就回一次.*别重发/:/original receiving chat.*reply once if unanswered.*Don’t resend/);
      assert.equal(await copy.isVisible(),js);
      assert.equal(await p.getByRole('radio').count(),js?2:0);
      if(js){
        await p.getByRole('radio').first().press('ArrowRight');
        await result(false);
        await p.keyboard.press('ArrowLeft');
        await result(true);
        await p.locator('a[href="#try"]').press('Enter');
        assert.equal(p.url(),url+path+'#try');
        await copy.press('Enter');
        assert.equal(await p.evaluate(()=>window.copied),prompt);
        const status=p.locator('.request [role=status]');
        assert.equal(await status.innerText(),await copy.getAttribute('data-success'));
        await p.evaluate(()=>{window.denyCopy=true});
        await copy.press('Enter');
        assert.equal(await p.evaluate(()=>String(getSelection())),prompt);
        assert.equal(await status.innerText(),await copy.getAttribute('data-manual'));
      }
      await p.locator('#try a[href$="#connect"]').click();
      await p.waitForURL(url+connect);
      await p.locator('#connect').waitFor();
    }
    await p.goto(url+'/zh/');
    const help=p.locator('details').filter({hasText:'没收到回复？'});
    await help.locator('summary').click();
    assert.match(await help.innerText(),/是否送达.*v0\.34.*专属提醒.*私下.*B 的原对话.*别重发/s);
    assert.equal(await help.locator('a').first().getAttribute('href'),'/answer.md');
    await p.close();
  }
  assert.deepEqual(errors,[]);
  console.log('✓ Order retry · both languages, keyboard timing, receipts, writes, copy fallback and narrow layouts with and without scripts');
} finally {
  await browser?.close();
  await close();
}
