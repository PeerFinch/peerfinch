import assert from 'node:assert/strict'
import { existsSync, readFileSync } from 'node:fs'
import { chromium } from 'playwright-core'

const origin = 'https://chats.invalid'
const enPath = '/guide/chat-to-chat/'
const zhPath = '/zh/chat-to-chat/'
const files = [enPath, zhPath, '/finch.svg', '/base.css', '/guide/guide.css', '/guide/chats.css', '/guide/chats.mjs']
const policy = readFileSync('public/_headers', 'utf8').match(/Content-Security-Policy: (.+)/)[1]
const executablePath = process.env.CHROME_PATH || [
  '/usr/bin/google-chrome', '/usr/bin/chromium', '/Applications/Google Chrome.app/Contents/MacOS/Google Chrome'
].find(existsSync)
const browser = await chromium.launch({ executablePath })
const errors = []

// A native details toggle event can arrive AFTER the new click. Simulate both
// halves in one task so the test does not depend on CPU speed or the browser.
async function rapidToggle(page) {
  const result = await page.evaluate(async () => {
    const prompt = document.querySelector('#check')
    const panel = prompt.closest('details')
    const button = document.querySelector('[data-prompt=check]')
    const status = document.querySelector('#check-status')
    const toggle = () => new Promise(resolve => panel.addEventListener('toggle', resolve, {once:true}))
    const deny = () => Promise.reject(new DOMException('Denied', 'NotAllowedError'))
    let write = deny
    Object.defineProperty(navigator, 'clipboard', {
      configurable: true, value: {writeText: text => write(text)}
    })
    let toggled=toggle()
    panel.open = true
    button.click()
    await toggled
    const valid = status.textContent !== '' && String(getSelection()) === prompt.textContent
    toggled = toggle()
    panel.open = false
    panel.open = true
    await toggled
    const clean = status.textContent === '' && String(getSelection()) === ''
    let reject
    write = () => new Promise((_, fail) => {reject = fail})
    button.click()
    toggled = toggle()
    panel.open = false
    panel.open = true
    reject(new DOMException('Denied','NotAllowedError'))
    await toggled
    const stale = status.textContent !== '' || String(getSelection()) !== ''
    toggled=toggle()
    panel.open=false
    await toggled
    delete navigator.clipboard
    return {valid,clean,stale}
  })
  assert.deepEqual(result,{valid:true,clean:true,stale:false},'An older details toggle interfered with copying')
}

async function exercise(page, zh, js, mobile) {
  const path = zh ? zhPath : enPath
  assert.equal(page.url(), origin + path)
  assert.equal(await page.locator('html').getAttribute('lang'), zh ? 'zh-Hans' : 'en')
  assert.equal(await page.locator('link[rel=canonical]').getAttribute('href'), 'https://peerfinch.com' + path)
  assert.match(await page.title(), /Claude Code.*Codex.*PeerFinch/)
  assert.match(await page.locator('.context').innerText(), zh
    ? /Claude Code.*Codex.*同一款工具.*同一个私人系统账号.*本机工具/s
    : /Claude Code.*Codex.*same app.*local tools.*private OS login/s)
  const devices = js ? (zh ? '/?lang=zh#devices' : '/#devices') : '/devices.md'
  assert.deepEqual(await page.locator('.routes a:visible').evaluateAll(links => links.map(link => link.getAttribute('href'))),
    [zh ? '/zh/#once' : '/#once', devices])
  assert.deepEqual(await page.locator('.example .who').allTextContents(), ['A', 'B', 'A', 'B'])
  assert.match(await page.locator('.example').innerText(), zh ? /甲 → 乙 → 甲.*最后一次搜索/s : /Alice → Bob → Alice.*latest search/s)
  assert.match(await page.locator('#waiting').innerText(), zh
    ? /别重发.*未发送.*手动查收.*草稿.*私下.*同时在线.*已送达.*工具调用/s
    : /Don’t resend.*Not sent.*manual pickup.*draft.*privately.*same time.*Delivered.*tool approval/s)
  assert.match(await page.locator('.ask').innerText(), zh
    ? /双方.*自由收发权限.*发件人名字.*文字预览/s : /both agents.*freely.*text previews.*name/s)
  const radio = page.getByRole('radio')
  assert(await radio.first().isChecked())
  assert.equal(await page.locator('#connect').isVisible(), false)
  const setup = async () => mobile ? page.locator('label[for=setup]').tap() : radio.first().press('ArrowRight')
  const ready = async () => mobile ? page.locator('label[for=ready]').tap() : radio.last().press('ArrowLeft')
  const fits = async () => assert(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth),
    path + ' overflow at ' + page.viewportSize().width)
  for (const width of mobile ? [390, 320] : [601, 768, 900, 901, 1440]) {
    const height = width === 320 ? 568 : 800
    await page.setViewportSize({ width, height })
    await fits()
    const box = await page.locator(js ? '[data-prompt=ask]' : '#ask').boundingBox()
    assert(box.y + box.height <= height, path + ' first request below the fold at ' + width)
  }

  if (js) await rapidToggle(page)

  // Check the actual plain text pasted in an isolated browser field. No agent or backend.
  await page.evaluate(() => document.body.append(document.createElement('textarea')))
  const target = page.locator('textarea')
  const patterns = zh ? {
    ask: /本机.*改动.*确认.*发给谁.*等它回复/, connect: /帮我接入 PeerFinch/,
    follow: /改好了.*刚才那位.*风险.*确认.*等它回复/, check: /已送达.*提醒.*别重发/
  } : {
    ask: /on this computer.*this change.*Confirm.*recipient.*Wait/, connect: /Connect me to PeerFinch/,
    follow: /fix.*same agent.*risk.*confirm.*Wait/, check: /delivered.*reminder.*Don’t resend/
  }
  async function copy(id, denied = false) {
    const prompt = page.locator('#' + id)
    const button = page.locator('[data-prompt=' + id + ']')
    const guide = { ask: 'ask', follow: 'ask', connect: 'connect', check: 'answer' }[id]
    const url = 'https://peerfinch.com/' + guide + '.md'
    const text = await prompt.innerText()
    assert.match(text.split('\n')[0], patterns[id])
    assert.deepEqual(text.split('\n').slice(1), [url])
    assert.equal(await prompt.locator('a').getAttribute('href'), url)
    assert.equal(await prompt.locator('a').evaluate(link => link.getClientRects().length), 1)
    assert.equal(await button.isVisible(), js)
    if (js) {
      if (mobile) await button.tap()
      else await button.press('Enter')
      const status = page.locator('#' + id + '-status')
      await status.filter({ hasText: denied ? /manually|手动/ : /Copied|已复制/ }).waitFor()
      if (!denied) assert.match(await status.innerText(), id === 'connect' ? /A (and|和) B/ : /A only|只贴给 A/)
    } else await prompt.selectText()
    if (denied || !js) {
      assert.equal(await page.evaluate(() => String(getSelection())), text)
      await page.keyboard.press('ControlOrMeta+c')
    }
    await target.fill('')
    await target.press('ControlOrMeta+v')
    assert(await target.inputValue() === text, 'Wrong pasted text for ' + id)
    await fits()
  }

  for (const denied of js ? [false, true] : [false]) {
    if (denied) await page.evaluate(() => Object.defineProperty(navigator, 'clipboard', { value: {
      async writeText() { throw new DOMException('Denied', 'NotAllowedError') }
    } }))
    await copy('ask', denied)
    await setup()
    assert(await radio.last().isChecked())
    assert.equal(await page.locator('#ask').isVisible(), false)
    assert.equal(await page.locator('#ask-status').textContent(), '')
    assert.match(await page.locator('.connect').innerText(), zh
      ? /未签名.*后台.*模型.*额度.*自动回复.*已有自由收发权限.*发件人名字.*文字预览/s
      : /unsigned.*background.*model.*quota.*automatic replies.*permission.*freely.*text previews.*sender names/s)
    await copy('connect', denied)
    await ready()
    await copy('follow', denied)
    await page.locator('nav a[href="#waiting"]').click()
    await page.waitForURL(origin + path + '#waiting')
    await page.locator('summary').press('Enter')
    await copy('check', denied)
    await page.locator('summary').press('Space')
    assert.equal(await page.locator('#check').isVisible(), false)
    await page.locator('footer a[href="#start"]').click()
  }
  await page.locator('nav [hreflang]').click()
  await page.waitForURL(origin + (zh ? enPath : zhPath))
}

try {
  for (const js of [true, false]) for (const mobile of [true, false]) {
    const page = await browser.newPage({
      offline: true, javaScriptEnabled: js, permissions: ['clipboard-write'], serviceWorkers: 'block',
      isMobile: mobile, hasTouch: mobile, reducedMotion: 'reduce'
    })
    page.setDefaultTimeout(5000)
    page.on('pageerror', error => errors.push(error.message))
    page.on('console', message => { if (message.type() === 'error') errors.push(message.text()) })
    await page.route('**/*', route => {
      const req = route.request()
      const path = new URL(req.url()).pathname
      if (req.method() !== 'GET' || req.url() !== origin + path || !files.includes(path)) {
        errors.push('Unexpected request ' + req.url())
        return route.abort()
      }
      return route.fulfill({ path: 'public' + path + (path.endsWith('/') ? 'index.html' : ''),
        headers: { 'Content-Security-Policy': policy } })
    })
    await page.goto(origin + enPath)
    for (const zh of [false, true]) await exercise(page, zh, js, mobile)
    await page.close()
  }
  assert.deepEqual(errors, [])
  console.log('✓ Chat to chat · offline English and Chinese, setup, ask, follow-up, late answer, paste fallback, 320px and no scripts')
} finally {
  await browser.close()
}
