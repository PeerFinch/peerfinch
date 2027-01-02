import assert from 'node:assert/strict';
import {existsSync, readFileSync} from 'node:fs';
import test, {after} from 'node:test';
import {chromium} from 'playwright-core';

const guide = 'https://peerfinch.com/draft-resume.md';
const origin = 'https://draft.invalid';
const policy = readFileSync('public/_headers', 'utf8').match(/Content-Security-Policy: (.+)/)[1];
const assets = ['/base.css', '/finch.svg', '/guide/guide.css', '/guide/staged.css', '/guide/comments.css', '/guide/staged.mjs'];
const executablePath = process.env.CHROME_PATH || [
  '/usr/bin/google-chrome', '/usr/bin/chromium', '/Applications/Google Chrome.app/Contents/MacOS/Google Chrome',
  chromium.executablePath(),
].find(existsSync);
const browserTest = {skip: !executablePath && 'Set CHROME_PATH to run the offline browser tests'};
let browser;
after(async () => browser?.close());

// Only serve the guide page and its static assets from this checkout. All
// clipboard operations stay in the page and can finish in any order.
async function openPage(t, path, {mobile = false, scripts = true, fragment = '#resume'} = {}) {
  browser ??= await chromium.launch({executablePath, args: ['--host-resolver-rules=MAP * ~NOTFOUND']});
  const page = await browser.newPage({
    offline: true, serviceWorkers: 'block', javaScriptEnabled: scripts, hasTouch: mobile,
    viewport: mobile ? {width: 320, height: 568} : {width: 1280, height: 800},
  });
  const errors = [];
  t.after(async () => {
    await page.close();
    assert.deepEqual(errors, []);
  });
  page.on('pageerror', e => errors.push(e.message));
  await page.route('**/*', route => {
    const request = route.request();
    const url = new URL(request.url());
    if (request.method() !== 'GET' || url.origin !== origin || url.search || ![path, ...assets].includes(url.pathname)) {
      errors.push(request.url());
      return route.abort();
    }
    return route.fulfill({
      path: 'public' + url.pathname + (url.pathname === path ? 'index.html' : ''),
      headers: {'Content-Security-Policy': policy, 'Referrer-Policy': 'no-referrer'},
    });
  });
  await page.addInitScript(() => {
    window.writes = [];
    Object.defineProperty(navigator, 'clipboard', {value: {
      writeText: text => new Promise((resolve, reject) => window.writes.push({text, resolve, reject})),
    }});
  });
  await page.goto(origin + path + fragment);
  return page;
}

async function inView(locator) {
  assert(await locator.evaluate(el => {
    const box = el.getBoundingClientRect();
    return box.height > 0 && box.top >= -1 && box.bottom <= innerHeight && document.documentElement.scrollWidth <= innerWidth;
  }), String(locator));
}

for (const zh of [false, true]) {
  const path = (zh ? '/zh/' : '/guide/') + 'review-a-draft/';
  const question = zh ? '继续昨天《周末读书会》这篇稿，先告诉我卡在哪，别发群。'
    : 'Let’s pick up yesterday’s “Weekend book club” draft. First tell me what’s blocking us. Don’t send anything.';
  const prompt = question + '\n' + guide;
  test(path + ' gives one private progress request, separate from review, delivery and revision', () => {
    const html = readFileSync('public' + path + 'index.html', 'utf8').replaceAll('\r\n', '\n');
    assert.equal(html.match(/href="#resume"/g)?.length, 1);
    assert.equal(html.match(/id="resume"/g)?.length, 1);
    const section = html.match(/<section id="resume"[^>]*>([\s\S]*?)<\/section>/)[1];
    assert.equal(section.match(/data-prompt=/g)?.length, 1);
    assert(section.includes(question + '\n<a href="' + guide + '">' + guide + '</a>'));
    assert.match(section, zh ? /原对话.*完整稿名.*群名/ : /original chat.*exact draft title.*group name/);
    assert.match(section, zh ? /两版.*作者和时间.*回复条数.*无法判断.*采纳/ : /current versions.*author and time.*Reply counts.*don’t prove approval/);
    assert.match(section, zh ? /v0\.61\+.*只查.*本地记录.*历史版本不全.*没确认送达.*不读正文.*不打开文件.*不发消息/
      : /v0\.61\+.*Local records only.*missing history.*unconfirmed delivery.*skips message text.*opens no files.*sends nothing/);
    for (const id of ['check-draft', 'check-sent', 'continue-draft']) assert(html.includes('data-prompt="' + id + '"'));
  });

  test(path + '#resume works directly without scripts on a narrow phone', browserTest, async t => {
    const page = await openPage(t, path, {mobile: true, scripts: false});
    const request = page.locator('#resume .prompt');
    await inView(request);
    assert.equal(await request.textContent(), prompt);
    assert.equal(await request.locator('a').getAttribute('href'), guide);
    assert.equal(await request.evaluate(el => getComputedStyle(el).userSelect), 'all');
    assert(await page.locator('#resume button').isHidden());
    await page.locator('.intro a[href="#resume"]').press('Enter');
    await inView(request);
  });

  test(path + ' touch navigation and manual copying select just the two visible lines', browserTest, async t => {
    const page = await openPage(t, path, {mobile: true, fragment: ''});
    const link = page.locator('.intro a[href="#resume"]');
    const button = page.locator('#resume button');
    await inView(link);
    assert((await link.boundingBox()).height >= 44);
    await link.tap();
    assert.equal(new URL(page.url()).hash, '#resume');
    await inView(button);
    assert((await button.boundingBox()).height >= 44);
    await button.tap();
    assert.deepEqual(await page.evaluate(() => window.writes.map(w => w.text)), [prompt]);
    await page.evaluate(() => window.writes[0].reject());
    assert.equal(await page.evaluate(() => getSelection().toString()), prompt);
    assert.match(await page.locator('#resume [role=status]').textContent(), zh ? /手动复制/ : /manually/);
  });

  test(path + ' keyboard copy ignores delayed successes and failures from other requests', browserTest, async t => {
    const page = await openPage(t, path);
    assert.equal(await page.evaluate(() => document.activeElement.id), 'resume');
    await page.keyboard.press('Tab');
    assert.equal(await page.evaluate(() => document.activeElement.href), guide);
    await page.keyboard.press('Tab');
    assert.equal(await page.evaluate(() => document.activeElement.getAttribute('aria-describedby')), 'resume-status');
    await page.keyboard.press('Enter');
    await page.locator('#sent button').press('Space');
    await page.evaluate(() => window.writes[1].reject());
    await page.evaluate(() => window.writes[0].resolve());
    assert.equal(await page.locator('#resume-status').textContent(), '');
    assert.equal(await page.evaluate(() => getSelection().toString()), await page.locator('#check-sent').textContent());

    await page.locator('#joined button').press('Enter');
    await page.locator('#resume button').press('Enter');
    await page.evaluate(() => window.writes[3].resolve());
    await page.evaluate(() => window.writes[2].reject());
    assert.equal(await page.evaluate(() => window.writes[3].text), prompt);
    assert.equal(await page.evaluate(() => getSelection().toString()), '');
    assert.deepEqual(await page.locator('[role=status]:not(:empty)').evaluateAll(els => els.map(el => el.id)), ['resume-status']);
    assert.match(await page.locator('#resume-status').textContent(), zh ? /已复制/ : /Copied/);
  });
}
