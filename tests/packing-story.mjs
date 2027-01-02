// Offline browser checks for the two final states in packing_review.py --recheck.
// Run from the source root with playwright-core and a local Chromium.
import assert from 'node:assert/strict'
import { existsSync, readFileSync } from 'node:fs'
import { chromium } from 'playwright-core'

const origin = 'https://packing.invalid'
const pathFor = zh => (zh ? '/zh/' : '/guide/') + 'review-staged-changes/'
const assets = [pathFor(true), pathFor(false), '/finch.svg', '/base.css', '/guide/guide.css',
  '/guide/staged.css', '/guide/staged.mjs', pathFor(false) + 'packing.css']
const policy = readFileSync('public/_headers', 'utf8').match(/Content-Security-Policy: (.+)/)[1]
const executablePath = process.env.CHROME_PATH || [
  '/usr/bin/google-chrome', '/usr/bin/chromium', '/Applications/Google Chrome.app/Contents/MacOS/Google Chrome'
].find(existsSync)
const browser = await chromium.launch({ executablePath })
const errors = []
async function offline(route) {
  const request = route.request()
  const { origin: host, pathname, search } = new URL(request.url())
  if (host === origin && !search && request.method() === 'GET' && assets.includes(pathname)) {
    return route.fulfill({ path: 'public' + pathname + (pathname.endsWith('/') ? 'index.html' : ''),
      headers: { 'Content-Security-Policy': policy, 'Referrer-Policy': 'no-referrer' } })
  }
  errors.push(request.url())
  return route.abort()
}

async function connectedReview(page, zh, js, mobile) {
  const start = origin + pathFor(zh)
  const direct = start + '#connected-review'
  const panel = page.locator('#connected-review')
  const shortcut = page.locator('#patch a[href="#connected-review"]')
  const press = locator => mobile ? locator.tap() : locator.press('Enter')
  await page.setViewportSize(mobile ? { width: 390, height: 844 } : { width: 1366, height: 768 })
  await page.goto(start)
  assert.equal(await shortcut.count(), 1)
  assert.match(await shortcut.innerText(), zh ? /已接入.*无需粘贴邀请/ : /connected.*without an invite/)
  await press(shortcut)
  await page.waitForURL(direct)
  await panel.locator('#ask-a').waitFor()
  assert(await panel.evaluate(el => el.open && el.getBoundingClientRect().top < innerHeight))
  if (!mobile) assert.equal(await page.evaluate(() => document.activeElement.id), 'connected-review')
  const instructions = await panel.innerText()
  assert.match(instructions, zh ? /各自确认.*文件名不会随问题发送/ : /each chat, confirm.*Filenames stay out/)
  assert.match(instructions, zh ? /v0\.39.*v0\.47.*具名提醒.*不授权.*不代表复核通过/s : /v0\.39.*v0\.47.*named preview.*no permission.*no verdict/s)
  const prompts = [
    ['a', 'A', zh ? /确认复核方、文件和问题/ : /Confirm the reviewer, files and question/],
    ['b', 'B', zh ? /确认提问方、问题和文件.*答复前再问我/ : /Confirm the sender, question and files.*Ask me before replying/],
    ['connected-result', 'A', zh ? /原问题和当前暂存改动.*别重复提问/ : /question and current staged changes.*Don’t resend/]
  ]
  const expected = []
  for (const [role, chat, wording] of prompts) {
    const prompt = panel.locator('#ask-' + role)
    const button = panel.locator('[data-prompt="ask-' + role + '"]')
    const text = await prompt.innerText()
    assert.match(text, /^[^\n]+\nhttps:\/\/peerfinch\.com\/staged\.md$/)
    assert.match(text, wording)
    assert.equal(await button.isVisible(), js)
    if (js) {
      await press(button)
      expected.push(text)
      assert.deepEqual(await page.evaluate(() => window.writes), expected)
      assert.equal(await panel.locator('[role=status]:not(:empty)').count(), 1)
      assert((await panel.locator('#copied-' + role).innerText()).includes(chat))
    } else {
      await prompt.selectText()
      assert.equal(await page.evaluate(() => String(getSelection())), text)
    }
  }
  if (js) {
    await press(panel.locator('summary'))
    assert(await panel.locator('#ask-a').isHidden())
    await press(shortcut) // Same fragment after closing the details by hand.
    await panel.locator('#ask-a').waitFor()
    assert.equal(await panel.locator('[role=status]:not(:empty)').count(), 0)
    await page.evaluate(() => {
      navigator.clipboard.writeText = () => new Promise((_, reject) => { window.failCopy = reject })
    })
    await press(panel.locator('[data-prompt=ask-b]'))
  }
  await page.goBack()
  await page.waitForURL(start)
  if (js) {
    await panel.locator('#ask-a').waitFor({ state: 'hidden' })
    await page.evaluate(() => window.failCopy())
    assert.equal(await page.evaluate(() => String(getSelection())), '')
    assert.equal(await panel.locator('[role=status]:not(:empty)').count(), 0)
  }
  await page.goForward()
  await page.waitForURL(direct)
  await panel.locator('#ask-a').waitFor()
  await page.reload()
  await panel.locator('#ask-a').waitFor()
  assert.equal(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth), true)
  if (js) {
    await page.evaluate(() => { delete navigator.clipboard.writeText })
    await press(panel.locator('[data-prompt=ask-connected-result]'))
    assert.equal(await page.evaluate(() => String(getSelection())), expected[2])
    assert.match(await panel.locator('#copied-connected-result').innerText(), zh ? /手动.*A/ : /manually.*A/)
  }
  await page.goto('about:blank')
}

async function invitedRecheck(page, zh, js, mobile) {
  const path = pathFor(zh) + '#patch-repeat'
  const readme = readFileSync(zh ? 'README.zh-CN.md' : 'README.md', 'utf8')
  assert(readme.includes('](https://peerfinch.com' + path + ')'))
  const direct = origin + path
  const start = origin + pathFor(zh) + '#patch-block'
  const shortcut = page.locator('#patch-block a[href="#patch-repeat"]')
  const panel = page.locator('#patch-repeat')
  const summary = panel.locator('summary')
  const press = locator => mobile ? locator.tap() : locator.press('Enter')
  await page.setViewportSize(mobile ? { width: 320, height: 568 } : { width: 1366, height: 768 })
  await page.goto(start)
  assert.match(await page.locator('#patch-block').innerText(), zh ? /邀请.*原来的两个对话.*B/ : /invite.*original two chats.*same reviewer/)
  await press(shortcut)
  await page.waitForURL(direct)
  if (!mobile) {
    assert.equal(await page.evaluate(() => document.activeElement.id), 'patch-repeat')
    await page.keyboard.press('Tab')
    assert(await summary.evaluate(el => el === document.activeElement))
  }
  const checkPanel = async () => {
    if (!js && !await panel.evaluate(el => el.open)) await press(summary)
    await panel.locator('#ask-recheck').waitFor()
    assert(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth))
  }
  await checkPanel()
  for (const [id, chat] of [['recheck', 'A'], ['recheck-review', 'B'], ['recheck-result', 'A']]) {
    const prompt = panel.locator('#ask-' + id)
    const text = await prompt.innerText()
    assert.equal(text.split('\n')[1], 'https://peerfinch.com/' + (chat === 'B' ? 'recheck-review' : 'recheck') + '.md')
    if (js) {
      await press(panel.locator('[data-prompt="ask-' + id + '"]'))
      assert.equal(await page.evaluate(() => window.writes.at(-1)), text)
      assert((await panel.locator('#copied-' + id).innerText()).includes(chat))
    } else {
      await prompt.selectText()
      assert.equal(await page.evaluate(() => String(getSelection())), text)
    }
  }
  await page.goBack()
  await page.waitForURL(start)
  assert(await shortcut.evaluate(el => el.getBoundingClientRect().top >= 0 && el.getBoundingClientRect().bottom <= innerHeight))
  if (js) await panel.locator('#copied-recheck-result:empty').waitFor({ state: 'attached' })
  await page.goto('about:blank')
  await page.goto(direct) // A fresh visit from the README.
  await checkPanel()
  await page.goto('about:blank')
}

// A cached page has a closed panel, no shortcut and no connected result step.
// A stale button whose status node is absent must not break the next copy.
async function cachedReview(page) {
  await page.goto('about:blank')
  const url = origin + pathFor(false)
  const text = 'Check selected staged changes.\nhttps://peerfinch.com/staged.md'
  await page.route(url, route => route.fulfill({
    contentType: 'text/html', headers: { 'Content-Security-Policy': policy },
    body: '<script type="module" src="/guide/staged.mjs"></script>' +
      '<section id="reviewer"><details id="connected-review"><summary>Connected?</summary>' +
      '<button hidden data-prompt="ask-b" aria-describedby="copied-b">B</button>' +
      '<p id="ask-b">Check the pending review.</p><p id="ask-a">' + text + '</p>' +
      '<button hidden data-prompt="ask-a" aria-describedby="copied-a">A</button>' +
      '<span id="copied-a" role="status"></span></details></section>'
  }), { times: 1 })
  await page.goto(url + '#connected-review')
  assert(await page.locator('#connected-review').evaluate(el => el.open))
  assert(await page.locator('[data-prompt=ask-b]').isHidden())
  await page.locator('[data-prompt=ask-a]').press('Enter')
  assert.deepEqual(await page.evaluate(() => window.writes), [text])
  await page.goto('about:blank')
}

async function exercise(page, zh, js, mobile) {
  const start = origin + pathFor(zh)
  const at = selector => page.locator(selector)
  const press = selector => mobile ? at(selector).tap() : at(selector).press('Enter')
  const fits = async () => assert(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth))
  const first = async selector => assert(await at(selector).evaluate(el => {
    const { left, top, width, height, right, bottom } = el.getBoundingClientRect()
    return width && height && left >= 0 && top >= 0 && right <= innerWidth && bottom <= innerHeight &&
      el.contains(document.elementFromPoint(left + width / 2, top + height / 2))
  }), selector + ' outside view or obscured at ' + page.viewportSize().width + ' on ' + page.url())
  await page.goto(start)
  await page.evaluate(() => document.fonts.ready)
  const copy = '[data-prompt=ask-patch]'
  const prompt = at('#ask-patch')
  const expected = await prompt.innerText()
  assert.match(expected, /^[^\n]+\nhttps:\/\/peerfinch\.com\/patch\.md$/)
  assert.equal(await at(copy).isVisible(), js)
  assert.equal(await at('.manual-copy').isVisible(), !js)
  assert.equal(await prompt.evaluate(el => getComputedStyle(el).userSelect), 'all')
  for (const [width, height] of mobile ? [[390,844],[375,667],[320,568]] : [[1366,768],[1280,680],[1024,600]]) {
    await page.setViewportSize({ width, height })
    await fits()
    await first('#patch a[href="#connected-review"]')
    await first('#ask-patch')
    await first(js ? copy : '.manual-copy')
    if (mobile) await first('.eyebrow a[href="#packing"]')
    else await first('.retrieval')
  }
  if (js) {
    assert.deepEqual(await page.evaluate(() => window.writes), [])
    await press(copy)
    assert.deepEqual(await page.evaluate(() => window.writes), [expected])
    await page.evaluate(() => { delete navigator.clipboard.writeText })
    await press(copy)
    assert.match(await at('#copied-patch').innerText(), zh ? /手动/ : /manually/)
  } else await prompt.selectText()
  assert.equal(await page.evaluate(() => String(getSelection())), expected)
  if (mobile) {
    await press('.eyebrow a[href="#packing"]')
    await page.waitForURL(start + '#packing')
  }
  assert.match(await at('#packing > .note').innerText(), zh
    ? /首页.*首轮.*8 项.*回放脚本.*11 项/
    : /first review.*homepage.*8 checks.*expanded replay script runs 11/)
  const check = async staged => {
    const selected = at(staged ? '#stage-too' : '#work-only')
    assert(await selected.isChecked())
    assert(await at('#' + await selected.getAttribute('aria-describedby')).isVisible())
    assert.equal(await at('.retrieval code:visible').innerText(), staged ? 'changed' : 'pass')
    assert.match(await at('.old-reply span').innerText(), zh ? /通过/ : /Pass/)
    const rows = await at('.check-row:visible').allInnerTexts()
    assert.equal(rows.length, 2)
    assert.match(rows[0], /7\/11/)
    assert.match(rows[1], staged ? /7\/11/ : /11\/11/)
    assert.match(await at('.retrieval').innerText(), staged
      ? zh ? /不返回旧判词和答复/ : /withholds the old verdict and reply/
      : zh ? /只适用于暂存版/ : /covers that version only/)
    await first('.retrieval')
    await fits()
  }
  await check(true)
  if (mobile) await at('[for=work-only]').tap()
  else await at('#stage-too').press('ArrowLeft')
  await check(false)
  if (!mobile) assert.equal(await at('[for=work-only]').evaluate(el => getComputedStyle(el).outlineStyle), 'solid')
  await at('#work-only').press('ArrowRight')
  await check(true)
  if (js) assert.deepEqual(await page.evaluate(() => window.writes), [expected])
  const summary = at('#packing summary')
  await summary.press('Enter')
  assert.match(await at('#packing details code').innerText(), /python3 -I tests\/packing_review\.py --recheck$/)
  assert.equal(await at('#packing details a[href$="/tests/packing_review.py"]').count(), 1)
  await fits()
  await summary.press('Enter')
  if (js) {
    // The failed clipboard write above should still let A copy the reminder.
    await press('[data-prompt=ask-result]')
    const result = await at('#ask-result').innerText()
    assert.match(result, zh ? /先问我.*重新暂存前保存/ : /ask whether to save.*before restaging/)
    assert.equal(await page.evaluate(() => String(getSelection())), result)
    await press('#patch-block a[href="#patch-tomorrow"]')
    await page.waitForURL(start + '#patch-tomorrow')
    await at('#patch-tomorrow[open] #ask-patch-save').waitFor()
    await press('#patch-tomorrow > summary')
  }
  await press('#packing a[href="#patch-compare"]')
  await page.waitForURL(start + '#patch-compare')
  if (!js && !(await at('#patch-compare').evaluate(el => el.open))) await at('#patch-compare summary').press('Enter')
  await at('#ask-patch-compare').waitFor()
  if (js) {
    // Close the target, then follow the same link without changing the hash.
    await press('#patch-compare > summary')
    assert.equal(await at('#patch-compare').evaluate(el => el.open), false)
    await press('#packing a[href="#patch-compare"]')
    assert(await at('#patch-compare').evaluate(el => el.open))
    await at('#ask-patch-compare').waitFor()
    await press('#patch-repeat > summary')
    for (const id of ['patch-nearby', 'patch-tomorrow']) {
      const links = at('#patch-repeat a[href="#' + id + '"]')
      if (mobile) await links.first().tap()
      else await links.first().press('Enter')
      await page.waitForURL(start + '#' + id)
      await at('#' + id + '[open]').waitFor()
      await press('#' + id + ' > summary')
      assert.equal(await at('#' + id).evaluate(el => el.open), false)
      if (mobile) await links.last().tap()
      else await links.last().press('Enter')
      assert(await at('#' + id).evaluate(el => el.open))
    }
  }
  await page.goto(start + '#autosave')
  assert.match(await at('#autosave').innerText(), /draft\.md.*A2.*B1/s)
  assert(await at('#packing').isHidden())
  assert.equal(await at('#reproduce code').textContent(), 'node --test tests/autosave.test.mjs')
  await press('#autosave a[href="#packing"]')
  await page.waitForURL(start + '#packing')
  await at('#packing').waitFor()
  assert(await at('#autosave').isHidden())
  await fits()
}

try {
  for (const js of [true, false]) for (const mobile of [true, false]) {
    const page = await browser.newPage({ offline: true, javaScriptEnabled: js, serviceWorkers: 'block',
      isMobile: mobile, hasTouch: mobile, reducedMotion: 'reduce' })
    page.setDefaultTimeout(5000)
    page.on('pageerror', e => errors.push(e.message))
    await page.route('**/*', offline)
    if (js) await page.addInitScript(() => {
      window.writes = []
      Object.defineProperty(navigator, 'clipboard', { value: { writeText: async text => window.writes.push(text) } })
    })
    for (const zh of [true, false]) {
      await connectedReview(page, zh, js, mobile)
      await invitedRecheck(page, zh, js, mobile)
      await exercise(page, zh, js, mobile)
    }
    if (js && !mobile) await cachedReview(page)
    await page.close()
  }
  assert.deepEqual(errors, [])
  console.log('✓ Staged review · EN/ZH, first screen, connected A/B and result, invited recheck, history, touch, keyboard, both replay states, copy fallback, no JS, cached markup and legacy links')
} finally {
  await browser.close()
}
