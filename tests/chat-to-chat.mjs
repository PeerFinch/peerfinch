import assert from 'node:assert/strict'
import { existsSync, readFileSync } from 'node:fs'
import { chromium } from 'playwright-core'

// Keep the two-round invitation distinct from the connected follow-up below.
const story = readFileSync('docs/ask-twice.md', 'utf8')
for (const zh of [false, true]) {
  const readme = readFileSync(zh ? 'README.zh-CN.md' : 'README.md', 'utf8')
  const option = readme.split('<details>').map(block => block.split('</details>')[0])
    .find(block => block.includes('https://peerfinch.com/ask-twice.md'))
  assert(option, 'Missing two-round invitation in the README details')
  const guide = zh ? story.split('## 中文')[1].split('## English')[0] : story.split('## English')[1]
  for (const text of [option, guide]) {
    const [before, prompt] = text.split('```text\n')
    assert(before.includes('https://peerfinch.com/once-here.md') && before.includes('v0.47'))
    assert.match(before, zh ? /首问.*默认关闭/ : /before.*off by default/is)
    const lines = prompt.split('\n```')[0]
    assert.match(lines, /^[^\n]+\nhttps:\/\/peerfinch\.com\/ask-twice\.md$/)
    assert.doesNotMatch(lines, /--keep-here|once-here|找回|enable lookup/)
    assert.match(text, zh ? /回执.*24 小时.*删除/s : /receipt.*24[ -]hour.*delet/is)
  }
  assert.match(guide, zh ? /只留第一行.*不能按答案.*5 分钟.*既没回执.*7 天/s
    : /first per contact.*Answers aren’t searchable.*5 minutes.*No receipt.*seven days/s)
}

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

// The browser dispatches hashchange after navigation. A copy started at
// the new anchor must survive that event. A later navigation must clear it.
async function rapidJump(page) {
  const result = await page.evaluate(async () => {
    const request = document.querySelector('#by-hand-ask')
    const copy = document.querySelector('[data-prompt=by-hand-ask]')
    const status = document.querySelector('#by-hand-status')
    let reject
    let mode = 'deny'
    Object.defineProperty(navigator, 'clipboard', { configurable: true, value: {
      writeText: () => mode === 'deny'
        ? Promise.reject(new DOMException('Denied', 'NotAllowedError'))
        : new Promise((_, fail) => { reject = fail })
    } })
    const jump = hash => new Promise(resolve => {
      window.addEventListener('hashchange', resolve, { once: true })
      location.hash = hash
    })
    const arrived = jump('#by-hand')
    copy.click()
    await arrived
    const valid = !!status.textContent && String(getSelection()) === request.textContent
    await jump('#waiting')
    const clean = !status.textContent && !String(getSelection())
    await jump('#by-hand')
    mode = 'pending'
    copy.click()
    await jump('#start')
    reject(new DOMException('Denied', 'NotAllowedError'))
    await Promise.resolve()
    const stale = !!status.textContent || !!String(getSelection())
    delete navigator.clipboard
    history.replaceState(null, '', location.pathname)
    return {valid, clean, stale}
  })
  assert.deepEqual(result, {valid:true, clean:true, stale:false}, 'Copy must belong to the active section')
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
    [zh ? '/zh/#once' : '/#once', devices, '#by-hand'])
  assert.deepEqual(await page.locator('.example .who').allTextContents(), ['A', 'B', 'A', 'B'])
  assert.match(await page.locator('.example').innerText(), zh ? /甲 → 乙 → 甲.*最后一次搜索/s : /Alice → Bob → Alice.*latest search/s)
  assert.match(await page.locator('#waiting').innerText(), zh
    ? /别重发.*未发送.*手动查收.*草稿.*私下.*同时在线.*已送达.*工具调用/s
    : /Don’t resend.*Not sent.*manual pickup.*draft.*privately.*same time.*Delivered.*tool approval/s)
  assert.match(await page.locator('.ask').innerText(), zh
    ? /双方.*自由收发权限.*发件人名字.*文字预览/s : /both agents.*freely.*text previews.*name/s)
  const invite = page.locator('#follow-up > div:first-child .note')
  assert.equal(await invite.locator('a').getAttribute('href'),
    'https://github.com/PeerFinch/peerfinch/blob/main/docs/ask-twice.md#' + (zh ? '中文' : 'english'))
  assert.match(await invite.innerText(), zh ? /两轮邀请.*原对话 A.*24 小时.*回执.*首问前.*删除/
    : /two-round invitation.*chat A.*24 hours.*receipt.*deleting.*before asking/)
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

  if (js) {
    await rapidToggle(page)
    await rapidJump(page)
  }

  // Check the actual plain text pasted in an isolated browser field. No agent or backend.
  await page.evaluate(() => document.body.append(document.createElement('textarea')))
  const target = page.locator('textarea')
  const patterns = zh ? {
    'keep-two': /只保留我的决定.*验证.*不带两份答复原文.*确认.*项目目录/, 'ask-two': /两个 Agent.*分别.*漏掉/, ask: /本机.*改动.*确认.*发给谁.*等它回复/, connect: /帮我接入 PeerFinch/,
    follow: /改好了.*刚才那位.*风险.*确认.*等它回复/, check: /已送达.*提醒.*别重发/
  } : {
    'keep-two': /my decision.*next check.*Leave out both replies.*approve.*project folder/, 'ask-two': /two agents separately.*plan/, ask: /on this computer.*this change.*Confirm.*recipient.*Wait/, connect: /Connect me to PeerFinch/,
    follow: /fix.*same agent.*risk.*confirm.*Wait/, check: /delivered.*reminder.*Don’t resend/
  }
  async function copy(id, denied = false) {
    const prompt = page.locator('#' + id)
    const button = page.locator('[data-prompt=' + id + ']')
    const guide = { 'keep-two': 'decision', 'ask-two': 'once-two', ask: 'ask', follow: 'ask', connect: 'connect', check: 'answer' }[id]
    const url = 'https://peerfinch.com/' + guide + '.md'
    const text = await prompt.innerText()
    if (id === 'by-hand-notice') {
      assert.equal(text.split('\n').length, 2)
      assert.doesNotMatch(text, /https?:|PeerFinch|\.md\b/i)
      assert.match(text, zh ? /分歧.*隐私.*\n.*冲突.*报名.*逐项.*齐全.*别代发/ : /conflicts.*private.*\n.*register.*one per issue.*settled.*posting/i)
    } else if (id === 'by-hand-ask') {
      assert.equal(text.split('\n').length, 2)
      assert.match(text, zh ? /这次对话.*限制.*隐私.*\n.*反例.*预期.*不用工具/ : /this chat.*constraint.*private.*\n.*counterexample.*expected.*no tools/i)
      assert.doesNotMatch(text, /https?:|PeerFinch|\.md\b/i)
      assert.equal(await prompt.locator('a').count(), 0)
    } else {
      assert.match(text.split('\n')[0], patterns[id])
      assert.deepEqual(text.split('\n').slice(1), [url])
      assert.equal(await prompt.locator('a').getAttribute('href'), url)
      assert.equal(await prompt.locator('a').evaluate(link => link.getClientRects().length), 1)
    }
    assert.equal(await button.isVisible(), js)
    if (js) {
      if (mobile) await button.tap()
      else await button.press('Enter')
      const status = page.locator('#' + await button.getAttribute('aria-describedby'))
      await status.filter({ hasText: denied ? /manually|手动/ : /Copied|已复制/ }).waitFor()
      if (!denied) {
        const expected = id === 'connect' ? /A (and|和) B/ : id === 'by-hand-ask' ? /with your plan|讨论方案/ : /A only|只贴给 A/
        assert.match(await status.innerText(), expected)
      }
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
    const manual = '#by-hand'
    for (const name of ['README' + (zh ? '.zh-CN' : '') + '.md',
         'public/' + (zh ? 'zh' : 'guide') + '/review-staged-changes/index.html']) {
      assert(readFileSync(name, 'utf8').includes(path + manual), name)
    }
    await page.locator('.routes a[href="#by-hand"]').click()
    await page.waitForURL(origin + path + manual)
    assert.equal(await page.locator('nav [hreflang]:visible').getAttribute('href'), (zh ? enPath : zhPath) + '?v=55' + manual)
    const section = page.locator(manual)
    assert.match(await section.innerText(), zh ? /手动转发.*敏感信息.*新开一个对话.*贴回原对话/s : /Copy the question.*private details.*fresh chat.*original chat/s)
    const manualButton = section.locator(js ? '[data-prompt=by-hand-ask]' : '#by-hand-ask')
    await page.waitForFunction(el => el.getBoundingClientRect().bottom <= innerHeight, await manualButton.elementHandle())
    await copy('by-hand-ask', denied)
    await page.evaluate(() => { location.hash = '#notice' })
    await page.waitForURL(origin + path + '#notice')
    const notice = page.locator(js ? '[data-prompt=by-hand-notice]' : '#by-hand-notice')
    await page.waitForFunction(el => el.getBoundingClientRect().top > 0 && el.getBoundingClientRect().bottom <= innerHeight, await notice.elementHandle())
    assert.equal(await page.locator('nav [hreflang]:visible').getAttribute('href'), (zh ? enPath : zhPath) + '?v=55#notice')
    await copy('by-hand-notice', denied)
    const pick = path + '?v=55#two-opinions'
    const readme = readFileSync(zh ? 'README.zh-CN.md' : 'README.md', 'utf8')
    assert(readme.includes('https://peerfinch.com' + pick))
    assert(readme.includes(await page.locator('#ask-two').innerText()))
    await page.evaluate(() => { location.hash = '#two-opinions' })
    await page.waitForURL(origin + path + '#two-opinions')
    const panel = page.locator('#two-opinions')
    const copyTwo = panel.locator(js ? '[data-prompt=ask-two]' : '#ask-two')
    await page.waitForFunction(el => el.getBoundingClientRect().bottom <= innerHeight, await copyTwo.elementHandle())
    assert.match(await panel.innerText(), zh
      ? /确认同一道题.*B 和 C.*对比两份答复.*稳定.*v0\.50.*24 小时.*明文.*删除/s
      : /Approve one question.*B.*C.*Compare both answers.*stable.*v0\.50.*24 hours.*plain text.*delete/s)
    assert.equal(await page.locator('nav [hreflang]:visible').getAttribute('href'), (zh ? enPath : zhPath) + '?v=55#two-opinions')
    await copy('ask-two', denied)
    assert.match(await panel.innerText(), zh ? /提问前.*默认关闭.*7 天.*分别删除/s : /before asking.*off by default.*seven days.*deleted separately/s)
    await copy('keep-two', denied)
    await page.locator('nav a[href="#waiting"]').click()
    await page.waitForURL(origin + path + '#waiting')
    await page.locator('summary').press('Enter')
    await copy('check', denied)
    await page.locator('summary').press('Space')
    assert.equal(await page.locator('#check').isVisible(), false)
    await page.locator('footer a[href="#start"]').click()
  }
  await page.locator('nav [hreflang]:visible').click()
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
      const version = ['/guide/guide.css', '/guide/chats.css', '/guide/chats.mjs'].includes(path) ? '?v=55' : ''
      if (req.method() !== 'GET' || req.url() !== origin + path + version || !files.includes(path)) {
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
  console.log('✓ Chat to chat · offline English and Chinese, setup, ask, follow-up, late answer, manual handoff, two opinions, paste fallback, 320px and no scripts')
} finally {
  await browser.close()
}
