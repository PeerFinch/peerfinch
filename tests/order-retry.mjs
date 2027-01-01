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
      const trial=p.locator('#try');
      const contact=trial.locator('details');
      const summary=contact.locator('summary');
      const connected=contact.locator('a[href$="#connect"]');
      const savedPath=(zh?'/zh/':'/guide/')+'resume-project/#saved-review';
      const saved=trial.locator('a[href$="#saved-review"]');
      assert.equal(await connected.getAttribute('href'),connect);
      assert.equal(await saved.getAttribute('href'),savedPath);
      assert.equal(await connected.isVisible(),false);
      assert.equal(await trial.locator('a[href="/answer.md"]').isVisible(),false);
      assert.equal(await p.locator('.scope a').getAttribute('href'),'https://github.com/PeerFinch/peerfinch/blob/main/docs/order-retry.mjs');
      async function fits(){
        assert(await p.evaluate(()=>document.documentElement.scrollWidth<=innerWidth),path+' overflow at '+p.viewportSize().width);
      }
      for(const width of [1280,360,320]){
        await p.setViewportSize({width,height:760});
        await fits();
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
      const copy=trial.locator('[data-copy="ask"]'),ask=trial.locator('#ask');
      const prompt=await ask.innerText();
      const review='https://peerfinch.com/review.md';
      assert(await ask.isVisible());
      assert.equal(await ask.locator('a').getAttribute('href'),review);
      assert.equal(await ask.locator('a').evaluate(link=>link.getClientRects().length),1,path+' review URL wraps at 320px');
      const [request,guide,...extra]=prompt.split('\n');
      assert.equal(guide,review);
      assert.deepEqual(extra,[]);
      assert.match(request,zh?/PeerFinch.*补哪条测试.*改动和已有测试.*确认的文字.*不读文件.*不跑测试/:/PeerFinch.*which test we missed.*change and existing tests.*text I approve.*Don’t read files or run tests/);
      assert.doesNotMatch(prompt,/answer\.md|connect\.md|reminder|专属提醒/);
      assert.match(await trial.innerText(),zh?/同一台电脑.*私人系统账号.*本机工具.*无需开启后台接收.*未签名/s:/local tools.*same computer.*private login.*without a background service.*unsigned/s);
      const steps=await trial.locator('ol li').allInnerTexts();
      assert.equal(steps.length,3);
      assert.match(steps[0],zh?/两行.*对话 A/:/both lines.*chat \(A\)/);
      assert.match(steps[1],zh?/只把 A 的邀请.*对话 B.*工具请求.*15 分钟内接受.*等.*只回复一次/:/only A’s invitation.*chat B.*tool requests.*Accept within 15 minutes.*wait.*reply once/);
      assert.match(steps[2],zh?/回 A 确认收件人和问题原文.*看 B 的回复/:/Back in A.*approve the recipient and exact question.*Read B’s reply there/);
      assert.match(await trial.innerText(),zh?/先看 B.*工具授权.*A 暂停.*继续这次复核.*原码.*别重发/:/Check B.*tool request.*A paused.*Continue this review.*same code.*don’t resend/);
      assert.equal(await copy.isVisible(),js);
      assert.equal(await p.getByRole('radio').count(),js?2:0);
      if(js){
        await p.getByRole('radio').first().press('ArrowRight');
        await result(false);
        await p.keyboard.press('ArrowLeft');
        await result(true);
      }
      await p.locator('a[href="#try"]').press('Enter');
      await p.waitForURL(url+path+'#try');
      async function tabTo(el){
        await p.keyboard.press('Tab');
        assert(await el.evaluate(node=>document.activeElement===node && node.matches(':focus-visible')));
      }
      await tabTo(ask.locator('a'));
      if(js){
        await tabTo(copy);
        await p.keyboard.press('Enter');
        assert.equal(await p.evaluate(()=>window.copied),prompt);
        const status=p.locator('.request [role=status]');
        assert.equal(await status.innerText(),await copy.getAttribute('data-success'));
        await fits();
      }
      await tabTo(saved);
      await tabTo(summary);
      await p.keyboard.press('Enter');
      assert(await connected.isVisible());
      await fits();
      assert.match(await contact.locator('.review-request').innerText(),zh?/等这条问题的回复.*已送达.*专属提醒.*别重发/:/Wait for the reply to this question.*delivered but unanswered.*reminder.*Don't resend/);
      assert.match(await contact.locator('a[href="/answer.md"]').locator('..').innerText(),
        zh?/v0\.34.*私下.*原对话.*没答过就回一次.*别重发/:/v0\.34.*original receiving chat.*reply once if unanswered.*Don’t resend/);
      await p.keyboard.press('Space');
      assert.equal(await connected.isVisible(),false);
      if(js){
        await p.evaluate(()=>{window.denyCopy=true});
        await copy.press('Space');
        assert.equal(await p.evaluate(()=>String(getSelection())),prompt);
        assert.equal(await p.locator('#copy-status').innerText(),await copy.getAttribute('data-manual'));
        await fits();
      }else{
        // The visible, selectable prompt is sufficient without a clipboard API.
        await ask.selectText();
        assert.equal(await p.evaluate(()=>String(getSelection())),prompt);
      }
      await saved.press('Enter');
      await p.waitForURL(url+savedPath);
      await p.locator('#saved-review').waitFor();
      await p.goto(url+path+'#try');
      await summary.press('Enter');
      await connected.press('Enter');
      await p.waitForURL(url+connect);
      await p.locator('#connect').waitFor();
    }
    await p.goto(url+'/zh/');
    // A one-off invitation and a connected conversation recover in different ways.
    const onceHelp=p.locator('.next-steps details').filter({hasText:'没看到答复怎么办？'});
    await onceHelp.locator('summary').press('Enter');
    assert.match(await onceHelp.innerText(),/新对话.*回原对话.*查一下答复，别重发/s);
    assert(await p.locator('#connected-repeat').isHidden());
    await p.locator('#daily-link').press('Enter');
    await p.waitForURL(url+'/zh/#connect');
    assert(await p.locator('#connected-repeat').isVisible());
    assert(await onceHelp.isHidden());
    const help=p.locator('details').filter({hasText:'没收到回复？'});
    await help.locator('summary').click();
    assert.match(await help.innerText(),/是否送达.*v0\.34.*专属提醒.*私下.*B 的原对话.*别重发/s);
    assert.equal(await help.locator('a').first().getAttribute('href'),'/answer.md');
    await p.close();
  }
  assert.deepEqual(errors,[]);
  console.log('✓ Order retry · both languages, keyboard timing, receipts, writes, one-time review, saved reply and regular contacts, clipboard fallback and 320px layouts with and without scripts');
} finally {
  await browser?.close();
  await close();
}
