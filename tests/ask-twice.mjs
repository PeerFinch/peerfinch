import assert from 'node:assert/strict'
import { existsSync, readFileSync } from 'node:fs'
import { chromium } from 'playwright-core'

const origin = 'https://twice.invalid'
const assets = ['/', '/zh/', '/base.css', '/finch.svg', '/site.css', '/site.mjs', '/agent-prompt.mjs',
  '/recordings/en.jpg', '/guide/guide.css', '/guide/staged.mjs', '/zh/home.css']
const policy = readFileSync('public/_headers', 'utf8').match(/Content-Security-Policy: (.+)/)[1]
const executablePath = process.env.CHROME_PATH || [
  '/usr/bin/google-chrome', '/usr/bin/chromium', '/Applications/Google Chrome.app/Contents/MacOS/Google Chrome'
].find(existsSync)
const browser = await chromium.launch({ executablePath })
const errors = []

async function offline(route) {
  const request = route.request()
  const { origin: host, pathname } = new URL(request.url())
  if (host === origin && request.method() === 'GET') {
    if (['/api/config', '/downloads/versions.json'].includes(pathname)) return route.fulfill({ json: {} })
    if (assets.includes(pathname)) return route.fulfill({
      path: 'public' + pathname + (pathname.endsWith('/') ? 'index.html' : ''),
      headers: { 'Content-Security-Policy': policy }
    })
  }
  errors.push('Unexpected request ' + request.url())
  return route.abort()
}

const text = {
  once: ['Ask another agent what I missed.', '问问另一个 Agent，我漏了什么？'],
  twice: ['Get a second opinion. Leave room for one follow-up.', '问问另一个 Agent，我漏了什么？我还想追问一次。']
}
async function exercise(page, path, js, mobile) {
  const zh = path !== '/'
  const staticZh = path === '/zh/'
  const summary = page.locator('#twice-option > summary')
  const prompt = page.locator('#twice-request')
  const status = page.locator('#twice-status')
  const press = el => mobile ? el.tap() : el.press('Enter')
  const fits = async () => assert(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth),
    'Overflow at ' + page.url() + ' ' + page.viewportSize().width)
  const toggle = async open => {
    const url = page.url()
    await press(summary)
    await prompt.waitFor({ state: open ? 'visible' : 'hidden' })
    assert.equal(page.url(), url)
    assert.equal(await page.locator('#twice-option').evaluate(el => el.open), open)
    await fits()
  }
  await page.goto(origin + path)
  assert.equal(await page.locator('html').getAttribute('lang'), zh ? 'zh-Hans' : 'en')
  assert.match(await page.locator('h1').innerText(), zh ? /一起干活/ : /work together/)
  assert.equal(await page.locator('#twice-option').evaluate(el => el.open), false)
  assert(await prompt.isHidden())
  assert(await page.locator('#get-started,[data-prompt=ask-connect]').isHidden())
  assert.equal(await page.locator('#daily-link').getAttribute('href'), '#connect')
  for (const [width, height] of mobile ? [[390,844],[320,568]] : [[1440,920],[1024,600],[768,820]]) {
    await page.setViewportSize({ width, height })
    await fits()
    const box = await page.locator(js ? '#copy-once' : '#once-request').boundingBox()
    assert(box.y >= 0 && box.y + box.height <= height, 'Default action outside first screen')
  }
  // Inspect a real paste in this offline browser, including Ctrl+C from the selected fallback.
  await page.evaluate(() => {
    const field = document.createElement('textarea')
    field.id = 'paste-target'
    document.body.append(field)
  })
  async function copy(kind, chinese = zh, manual = !js) {
    const el = page.locator('#' + kind + '-request')
    const button = page.locator('#copy-' + kind)
    const receipt = page.locator('#' + kind + '-status')
    const guide = 'https://peerfinch.com/' + (kind === 'once' ? 'once' : 'ask-twice') + '.md'
    const expected = text[kind][Number(chinese)] + '\n' + guide
    assert.equal(await el.innerText(), expected)
    assert.equal(await el.locator('a').getAttribute('href'), guide)
    assert.equal(await el.locator('a').evaluate(a => a.getClientRects().length), 1)
    assert.equal(await button.isVisible(), js)
    if (js) {
      await press(button)
      await receipt.filter({ hasText: manual ? /manually|手动/ : /Copied|已复制/ }).waitFor()
      if (kind === 'twice') assert.match(await receipt.innerText(), /A/)
    } else await el.selectText()
    if (manual) {
      assert.equal(await page.evaluate(() => String(getSelection())), expected)
      await page.keyboard.press('ControlOrMeta+c')
    }
    const field = page.locator('#paste-target')
    await field.evaluate(el => { el.value = ''; el.focus({ preventScroll: true }) })
    await page.keyboard.press('ControlOrMeta+v')
    assert.equal(await field.inputValue(), expected)
    await fits()
  }
  await copy('once')
  await toggle(true)
  assert.match(await page.locator('#twice-option').innerText(), zh
    ? /第一问前.*A 确认.*私下.*前台.*60 秒.*看看追问.*原对话.*模型.*24 小时.*本机.*明文.*主动删除/s
    : /Before your first.*Approve each.*privately.*foreground.*60 seconds.*Check my follow-up.*original chats.*models.*24 hours.*plain text.*delete/s)
  if (js && mobile) await page.waitForFunction(() => {
    const box = document.querySelector('#copy-twice').getBoundingClientRect()
    return box.top >= 0 && box.bottom <= innerHeight
  })
  await copy('twice')
  assert.equal(await page.locator('#once-status').textContent(), '')
  await toggle(false)
  await toggle(true)
  assert.equal(await status.textContent(), '')

  if (js) {
    if (!staticZh) {
      await press(page.locator('#lang'))
      assert.equal(await page.locator('html').getAttribute('lang'), zh ? 'en' : 'zh-Hans')
      await copy('twice', !zh)
      await press(page.locator('#lang'))
      assert.equal(await status.textContent(), '')
    }
    // A late rejection must never select a hidden or reopened request.
    await page.evaluate(() => Object.defineProperty(navigator, 'clipboard', { configurable: true, value: {
      writeText: () => new Promise((_, reject) => { window.deny = reject })
    } }))
    await press(page.locator('#copy-twice'))
    await toggle(false)
    await toggle(true)
    await page.evaluate(() => window.deny(new DOMException('Denied', 'NotAllowedError')))
    assert.equal(await page.evaluate(() => String(getSelection())), '')
    assert.equal(await status.textContent(), '')
    await page.evaluate(() => Object.defineProperty(navigator, 'clipboard', { configurable: true,
      value: { writeText: async () => { throw new DOMException('Denied', 'NotAllowedError') } } }))
    await copy('twice', zh, true)
    await press(page.locator('#copy-twice'))
    assert.match(await page.evaluate(() => String(getSelection())), /ask-twice\.md$/)
    await summary.press('Enter')
    await summary.press('Enter')
    assert.equal(await page.evaluate(() => String(getSelection())), '')
    assert.equal(await status.textContent(), '')
    await page.evaluate(() => Object.defineProperty(navigator, 'clipboard', { value: undefined }))
    await copy('once', zh, true)
    assert.equal(await status.textContent(), '')
    await copy('twice', zh, true)
  }
  await press(page.locator('#daily-link'))
  await page.locator('#once-request').waitFor({ state: 'hidden' })
  assert(await summary.isHidden())
  if (staticZh) {
    const review = page.locator('#connect summary')
    await press(review)
    assert(await page.locator('#ask-review').isVisible())
    await press(review)
  }
  await press(page.locator('#back-once'))
  await summary.waitFor()
  assert.equal(await status.textContent(), '')
  if (js) assert(await prompt.isHidden())
  await page.reload()
  assert(await prompt.isHidden())
  assert.equal(await page.locator('#once-status').textContent(), '')
  if (!js || staticZh) {
    await press(page.locator(staticZh ? 'nav [hreflang=en]' : '#lang'))
    await page.waitForURL(origin + (zh ? '/' : '/zh/'))
    assert.equal(await page.locator('html').getAttribute('lang'), zh ? 'en' : 'zh-Hans')
    assert(await prompt.isHidden())
  }
}

// New JS can arrive after the previous HTML. Keep the primary prompt usable
// even if the optional control is missing or only part of it was rendered.
async function copyWithoutFollowUp(path, fixture) {
  const zh = path === '/zh/'
  const page = await browser.newPage({ offline:true, serviceWorkers:'block' })
  page.setDefaultTimeout(2000)
  const failures = []
  page.on('pageerror', error => failures.push(error.message))
  const source = readFileSync('public' + path + 'index.html', 'utf8')
  const section = /<details id="twice-option">[\s\S]*?<\/details>/
  const html = source.replace(section, option => ({
    omitted: '', summary: option.replace(/<summary[\s\S]*?<\/summary>/, ''),
    button: option.replace(/<button[\s\S]*?<\/button>/, '')
  })[fixture])
  assert.notEqual(html, source)
  await page.addInitScript(() => Object.defineProperty(navigator, 'clipboard', { value: {
    writeText: async text => { window.copied = text }
  } }))
  await page.route('**/*', route => {
    if (route.request().url() === origin + path) {
      return route.fulfill({contentType:'text/html', body:html, headers:{'Content-Security-Policy':policy}})
    }
    return offline(route)
  })
  try {
    await page.goto(origin + path)
    if (fixture !== 'omitted') {
      await page.locator('#twice-option').evaluate(panel => new Promise(resolve => {
        panel.addEventListener('toggle',resolve,{once:true})
        panel.open = true
      }))
    }
    assert.deepEqual(failures, [], path + fixture + ' initialization')
    await page.locator('#copy-once').click()
    assert.equal(await page.evaluate(() => window.copied), text.once[+zh] + '\nhttps://peerfinch.com/once.md')
    assert.match(await page.locator('#once-status').textContent(), zh ? /已复制/ : /Copied/)
    assert.deepEqual(failures, [], path + fixture + ' first copy')
  } finally {
    await page.close()
  }
}

try {
  for (const path of ['/zh/','/']) for (const fixture of ['summary','omitted','button']) {
    await copyWithoutFollowUp(path, fixture)
  }
  for (const js of [true, false]) for (const mobile of [true, false]) {
    const page = await browser.newPage({ offline: true, javaScriptEnabled: js, permissions: ['clipboard-write'],
      serviceWorkers: 'block', isMobile: mobile, hasTouch: mobile, reducedMotion: 'reduce' })
    page.setDefaultTimeout(5000)
    page.on('pageerror', error => errors.push(error.message))
    page.on('console', message => { if (message.type() === 'error') errors.push(message.text()) })
    await page.route('**/*', offline)
    for (const path of js ? ['/', '/?lang=zh', '/zh/'] : ['/', '/zh/']) await exercise(page, path, js, mobile)
    await page.close()
  }
  assert.deepEqual(errors, [])
  console.log('✓ Ask twice · optional follow-up, English and Chinese, paste fallback, reopen, 320px and no scripts')
} finally {
  await browser.close()
}
