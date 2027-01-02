// Static checks also run without a browser. Exercise the UI offline with local Chromium.
import assert from 'node:assert/strict';
import {existsSync, readFileSync} from 'node:fs';
import test from 'node:test';

const read = file => readFileSync('public' + file, 'utf8').replaceAll('\r\n', '\n');
const path = zh => (zh ? '/zh/' : '/guide/') + 'review-staged-changes/';
const guide = 'https://peerfinch.com/branch.md';
const origin = 'https://branch.invalid';
const executablePath = process.env.CHROME_PATH || [
  '/usr/bin/google-chrome', '/usr/bin/chromium', '/Applications/Google Chrome.app/Contents/MacOS/Google Chrome'
].find(existsSync);

for (const zh of [false, true]) test('Optional branch request in ' + (zh ? 'Chinese' : 'English'), () => {
  const page = read(path(zh) + 'index.html');
  const entry = page.match(/<details id="branch">([\s\S]*?)<\/details>/)?.[1];
  assert(entry && page.indexOf(entry) > page.indexOf('id="ask-patch"'));
  assert.match(entry, zh ? /<summary>已提交.*本地.*main.*分支/ : /<summary>Already committed.*branch.*local.*main/);
  assert.equal(entry.match(/data-prompt=/g)?.length, 1);
  assert.match(entry, /<button type="button"[^>]*data-prompt="ask-branch" aria-describedby="branch-status" hidden>/);
  assert.match(entry, /id="branch-status" role="status"/);
  assert.doesNotMatch(entry, /<(form|input|textarea|select|script)\b|contenteditable|PF[PRA]-/i);
  const [, request, link, label] = entry.match(/id="ask-branch">([^<\n]+)\n<a href="([^"]+)">([^<]+)<\/a><\/p>/);
  assert.equal(link, guide);
  assert.equal(label, guide);
  assert.match(request, zh ? /独立子 Agent.*本地 main.*refs\/heads\/main.*漏测.*只看当前分支已提交.*跳过暂存区和工作区/ :
    /one fresh subagent.*only my branch commits.*local main \(refs\/heads\/main\).*missing test.*Skip staged and working edits/);
  assert.match(request, zh ? /分享前.*确认.*1–4 个文本文件和问题.*这里核对/ :
    /Confirm 1–4 changed text files and the question with me before sharing.*Verify.*here/);
  assert.match(entry, zh ? /现有文件.*不拉取.*任一分支.*不显示旧结论/ :
    /existing files.*common ancestor.*No fetch.*either branch moves.*hides the old verdict/);
  assert.match(entry, zh ? /未签名.*v0\.60\+.*独立的私密会话.*两个模型.*路径和改动.*额度.*24 小时.*明文.*保留记录/ :
    /unsigned.*v0\.60\+.*private subagent.*own session.*Both models.*paths and changes.*quota.*24 hours.*plaintext.*logs/);
});

const assets = [path(false), path(true), '/finch.svg', '/base.css', '/guide/guide.css',
  '/guide/staged.css', '/guide/staged.mjs', path(false) + 'packing.css'];
const policy = read('/_headers').match(/Content-Security-Policy: (.+)/)[1];

async function checkCopy(page, zh, mobile, prompt) {
  const button = page.locator('[data-prompt=ask-branch]');
  const status = page.locator('#branch-status');
  const selected = () => page.evaluate(() => String(getSelection()));
  const copied = zh ? /已复制.*本地 main/ : /Copied.*local main/;
  if (mobile) await button.tap();
  else {
    await page.keyboard.press('Tab');
    assert(await page.locator('#ask-branch a').evaluate(el => el.matches(':focus-visible')));
    await page.keyboard.press('Tab');
    assert(await button.evaluate(el => el.matches(':focus-visible')));
    await page.keyboard.press('Space');
  }
  assert.equal(await page.evaluate(() => window.writes[0].text), prompt);
  await page.evaluate(() => window.writes[0].done());
  assert.match(await status.innerText(), copied);

  // Simulate overlapping writes. A delayed rejection must never select an older
  // prompt, and a delayed success must never undo manual copy for the latest one.
  for (const deny of [true, false]) {
    await page.evaluate(async deny => {
      const click = id => document.querySelector('[data-prompt=' + id + ']').click();
      click('ask-patch');
      click('ask-branch');
      const [prior, current] = window.writes.slice(-2);
      if (deny) current.fail(); else current.done();
      await Promise.resolve();
      if (deny) prior.done(); else prior.fail();
    }, deny);
    assert.match(await status.innerText(), deny ? (zh ? /手动复制/ : /manually/) : copied);
    assert.equal(await selected(), deny ? prompt : '');
    assert.equal(await page.locator('[role=status]:not(:empty)').count(), 1);
  }
  await page.evaluate(() => {
    document.querySelector('[data-prompt=ask-branch]').click();
    document.querySelector('[data-prompt=ask-patch-helper]').click();
    window.writes.at(-1).done();
    window.writes.at(-2).fail();
  });
  assert.equal(await selected(), '');
  assert.equal(await status.textContent(), '');
  assert.match(await page.locator('#helper-status').textContent(), zh ? /核对文件和问题/ : /files and question/);
  await page.evaluate(() => {
    document.querySelector('[data-prompt=ask-branch]').click();
    const summary = document.querySelector('#branch summary');
    summary.click();
    summary.click();
    window.writes.at(-1).done();
  });
  assert.equal(await page.locator('[role=status]:not(:empty)').count(), 0);
  await page.evaluate(() => { delete navigator.clipboard.writeText });
  await button.press('Enter');
  assert.equal(await selected(), prompt);
  await page.locator('#branch summary').press('Space');
  assert.equal(await selected(), '');
  assert.equal(await status.textContent(), '');
}

test('Branch review with keyboard, touch, manual copy and overlapping prompts', {
  skip: !executablePath && 'Set CHROME_PATH to a local Chromium for the offline browser checks'
}, async t => {
  const {chromium} = await import('playwright-core');
  const browser = await chromium.launch({executablePath});
  t.after(() => browser.close());
  const errors = [];
  for (const js of [true, false]) for (const mobile of [false, true]) {
    const page = await browser.newPage({offline: true, serviceWorkers: 'block', javaScriptEnabled: js,
      viewport: mobile ? {width: 320, height: 568} : {width: 1366, height: 768}, isMobile: mobile, hasTouch: mobile});
    page.setDefaultTimeout(5000);
    page.on('pageerror', error => errors.push(error.message));
    await page.route('**/*', route => {
      const request = route.request();
      const {origin: host, pathname, search} = new URL(request.url());
      if (host === origin && !search && request.method() === 'GET' && assets.includes(pathname))
        return route.fulfill({path: 'public' + pathname + (pathname.endsWith('/') ? 'index.html' : ''),
          headers: {'Content-Security-Policy': policy}});
      errors.push(request.url());
      return route.abort();
    });
    if (js) await page.addInitScript(() => {
      window.writes = [];
      Object.defineProperty(navigator, 'clipboard', {value: {
        writeText: text => new Promise((done, fail) => window.writes.push({text, done, fail}))
      }});
    });
    for (const zh of [false, true]) {
      const url = origin + path(zh);
      await page.goto(url);
      const summary = page.locator('#branch summary');
      const request = page.locator('#ask-branch');
      assert(await request.isHidden());
      assert((await summary.boundingBox()).height >= 44);
      if (mobile) await summary.tap();
      else await summary.press('Enter');
      assert(await request.isVisible());
      const prompt = await request.textContent();
      assert.equal(await request.innerText(), prompt);
      assert.equal(await request.evaluate(el => getComputedStyle(el).userSelect), 'all');
      assert.equal(await page.locator('#branch button').isVisible(), js);
      assert.equal(await page.locator('#branch .manual-branch').isVisible(), !js);
      assert(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth));
      if (js) {
        await page.waitForFunction(() => document.querySelector('#branch button').getBoundingClientRect().bottom <= innerHeight);
        await checkCopy(page, zh, mobile, prompt);
        await page.goto(url + '#branch');
        await request.waitFor();
        await page.reload();
        await request.waitFor();
        assert(await page.locator('#branch button').evaluate(el => el.getBoundingClientRect().bottom <= innerHeight));
      } else {
        await request.selectText();
        assert.equal(await page.evaluate(() => String(getSelection())), prompt);
      }
    }
    await page.close();
  }
  assert.deepEqual(errors, []);
});
