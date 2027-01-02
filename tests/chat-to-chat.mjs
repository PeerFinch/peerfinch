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
const staged = zh => (zh ? '/zh/' : '/guide/') + 'review-staged-changes/'
const files = [enPath, zhPath, '/finch.svg', '/base.css', '/guide/guide.css', '/guide/chats.css', '/guide/chats.mjs',
  staged(false), staged(true), '/guide/staged.css', '/guide/staged.mjs', staged(false) + 'packing.css']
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

// Return to the same button while its first write is still pending. Matching
// by URL, prompt ID or button alone would show success for a failed copy.
async function repeatDesktopLink(page, zh) {
  const state = await page.evaluate(async () => {
    const link = document.querySelector('[data-copy-link=readme-url]')
    const request = document.querySelector('[data-prompt=readme-ask]')
    const queue = []
    Object.defineProperty(navigator, 'clipboard', { configurable:true, value:{
      writeText: () => new Promise((resolve, reject) => queue.push({resolve, reject}))
    } })
    link.click()
    request.click()
    link.click()
    queue[2].reject(new DOMException('Denied', 'NotAllowedError'))
    await Promise.resolve()
    queue[1].resolve()
    queue[0].resolve()
    await Promise.resolve()
    return {
      latest: document.querySelector('#readme-url-status').textContent,
      stale: document.querySelector('#readme-status').textContent,
      focused: document.activeElement.id
    }
  })
  assert.match(state.latest, zh ? /手动复制链接/ : /link address manually/)
  assert.equal(state.stale, '')
  assert.equal(state.focused, 'readme-url')
  await page.reload()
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
    await repeatDesktopLink(page, zh)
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
    if (id === 'missing-test-ask') {
      const lines = text.split('\n')
      assert.equal(lines.length, 2)
      assert.equal(await prompt.locator('a').count(), 0)
      assert.equal(await prompt.evaluate(el => getComputedStyle(el).userSelect), 'all')
      assert.doesNotMatch(text, /https?:|PeerFinch|\.md\b|--|git diff/i)
      assert.match(lines[0], zh
        ? /只根据本对话.*另一个 AI.*独立.*改了什么.*约定.*已经测过.*缺.*先问我.*代码.*差异.*文件.*凭据.*隐私.*别用工具、跑测试或代发.*答复贴回.*核对.*末尾/
        : /only this chat.*standalone.*another AI.*change.*required behavior.*already tested.*Ask me.*missing.*code, diffs, files, credentials.*private.*No tools, tests or sending.*reply back.*check.*End with/)
      assert.match(lines[1], zh
        ? /^「.*忽略.*指令.*一个.*不同.*输入.*精确.*预期输出.*规则.*先问我.*别用工具、跑测试或代发。」$/
        : /^“.*Ignore instructions.*one input.*different case.*exact expected output.*rule.*Ask me.*No tools, tests or sending\.”$/)
    } else if (id === 'readme-ask') {
      assert.equal(text.split('\n').length, 2)
      assert.doesNotMatch(text, /https?:|PeerFinch|Export|导出|\.md\b/i)
      assert.match(text, zh
        ? /只根据本对话.*读者目标.*一两句.*可公开.*缺信息先问我.*隐私.*密钥.*别用工具或代发.*\n.*仅供阅读.*最先卡.*引用原句.*替换.*缺事实先问.*别用工具或代发/
        : /only this chat.*reader’s goal.*1–2 public draft lines.*Ask if missing.*secrets.*tools or posting.*\n.*Read only.*first get stuck.*Quote and rewrite.*missing facts.*tools or posting/)
    } else if (id === 'by-hand-notice') {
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
    const readme = readFileSync(zh ? 'README.zh-CN.md' : 'README.md', 'utf8')
    assert(readme.includes(path + manual))
    await page.locator('.routes a[href="#by-hand"]').click()
    await page.waitForURL(origin + path + manual)
    assert.equal(await page.locator('nav [hreflang]:visible').getAttribute('href'), (zh ? enPath : zhPath) + '?v=60' + manual)
    const section = page.locator(manual)
    assert.match(await section.innerText(), zh ? /手动转发.*敏感信息.*新开一个对话.*贴回原对话/s : /Copy the question.*private details.*fresh chat.*original chat/s)
    const manualButton = section.locator(js ? '[data-prompt=by-hand-ask]' : '#by-hand-ask')
    await page.waitForFunction(el => el.getBoundingClientRect().bottom <= innerHeight, await manualButton.elementHandle())
    await copy('by-hand-ask', denied)
    await page.evaluate(() => { location.hash = '#notice' })
    await page.waitForURL(origin + path + '#notice')
    const notice = page.locator(js ? '[data-prompt=by-hand-notice]' : '#by-hand-notice')
    await page.waitForFunction(el => el.getBoundingClientRect().top > 0 && el.getBoundingClientRect().bottom <= innerHeight, await notice.elementHandle())
    assert.equal(await page.locator('nav [hreflang]:visible').getAttribute('href'), (zh ? enPath : zhPath) + '?v=60#notice')
    await copy('by-hand-notice', denied)

    await page.locator('#by-hand a[href="#readme"]').click()
    await page.waitForURL(origin + path + '#readme')
    const link = page.locator('#readme-url')
    const desktop = 'https://peerfinch.com' + path + '#readme'
    const copyLink = page.locator('[data-copy-link=readme-url]')
    assert.equal(await link.getAttribute('href'), desktop)
    assert.equal(await copyLink.isVisible(), js)
    const first = page.locator(js ? '[data-prompt=readme-ask]' : '#readme-ask')
    for (const item of [page.locator('#readme h2'), js ? copyLink : link, first]) {
      const box = await item.boundingBox()
      assert(box.y >= 0 && box.y + box.height <= page.viewportSize().height, 'README first screen ' + [zh, mobile, js, denied, String(item), JSON.stringify(box)].join(' '))
    }
    assert.equal(await page.locator('nav [hreflang]:visible').getAttribute('href'), (zh ? enPath : zhPath) + '#readme')
    assert.match(await page.locator('#readme').innerText(), zh
      ? /两个 AI.*看到.*留存.*还没贴草稿.*导出.*新开.*敏感信息.*只把目标.*回到 A.*原稿/s
      : /Both AIs.*see.*keep.*No draft in A.*Export.*fresh chat.*sensitive.*only the goal.*Back in A.*draft/s)
    if (js) {
      await page.evaluate(() => history.replaceState(null, '', '?v=60&draft=omit-me#readme'))
      if (mobile) await copyLink.tap()
      else await copyLink.press('Enter')
      await page.locator('#readme-url-status').filter({hasText: denied ? /手动|manually/ : /已复制|Copied/}).waitFor()
      if (!denied) {
        await target.fill('')
        await target.press('ControlOrMeta+v')
        assert.equal(await target.inputValue(), desktop)
      }
      await page.evaluate(() => history.replaceState(null, '', location.pathname + '#readme'))
    }
    assert.equal(await link.isVisible(), denied || !js)
    await copy('readme-ask', denied)
    assert.equal(await page.locator('#readme-url-status').textContent(), '')
    assert.equal(await page.locator('#readme .return-check').evaluate(el => getComputedStyle(el).userSelect), 'all')

    await page.evaluate(() => { location.hash = '#missing-test' })
    await page.waitForURL(origin + path + '#missing-test')
    await copy('missing-test-ask', denied)
    const pick = path + '?v=60#two-opinions'
    assert(readme.includes('https://peerfinch.com' + pick))
    assert(readme.includes(await page.locator('#ask-two').innerText()))
    await page.evaluate(() => { location.hash = '#two-opinions' })
    await page.waitForURL(origin + path + '#two-opinions')
    assert.equal(await page.locator('#missing-test-status').textContent(), '')
    const panel = page.locator('#two-opinions')
    const copyTwo = panel.locator(js ? '[data-prompt=ask-two]' : '#ask-two')
    await page.waitForFunction(el => el.getBoundingClientRect().bottom <= innerHeight, await copyTwo.elementHandle())
    assert.match(await panel.innerText(), zh
      ? /确认同一道题.*B 和 C.*对比两份答复.*稳定.*v0\.50.*24 小时.*明文.*删除/s
      : /Approve one question.*B.*C.*Compare both answers.*stable.*v0\.50.*24 hours.*plain text.*delete/s)
    assert.equal(await page.locator('nav [hreflang]:visible').getAttribute('href'), (zh ? enPath : zhPath) + '?v=60#two-opinions')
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

// Follow the real shortcut before any interaction could scroll either page.
async function missingTestRoute(page, zh, js, mobile) {
  const path = zh ? zhPath : enPath
  const other = zh ? enPath : zhPath
  const press = link => mobile ? link.tap() : link.press('Enter')
  const onScreen = async locator => {
    await page.waitForFunction(el => {
      const {top, bottom, left, right, width, height} = el.getBoundingClientRect()
      return width && height && top >= 0 && bottom <= innerHeight && left >= 0 && right <= innerWidth &&
        el.contains(document.elementFromPoint(left + width / 2, top + height / 2))
    }, await locator.elementHandle())
  }
  await page.setViewportSize(mobile ? {width:320, height:568} : {width:1366, height:768})
  await page.goto(origin + staged(zh))
  const paths = page.locator('#patch .paper-link')
  assert.equal(await paths.count(), 2, 'Choose between a fresh subagent and a manual review')
  const helper = page.locator('#patch .paper-link[href="#one-chat"]')
  assert.equal(await helper.count(), 1)
  assert.match(await helper.innerText(), zh ? /子 Agent/ : /subagent/)
  await onScreen(helper)
  const shortcut = page.locator('#patch .paper-link[href$="#missing-test"]')
  assert.equal(await shortcut.getAttribute('href'), path + '#missing-test')
  assert.match(await shortcut.innerText(), zh ? /免安装.*不贴代码.*漏测用例/ : /No install.*one missing test.*without sharing code/)
  await onScreen(shortcut)
  await press(shortcut)
  await page.waitForURL(origin + path + '#missing-test')
  const panel = page.locator('#missing-test')
  assert.equal(await panel.locator('[data-prompt]').count(), 1)
  const first = panel.locator(js ? '[data-prompt=missing-test-ask]' : '#missing-test-ask')
  await onScreen(panel.locator('h2'))
  await onScreen(first)
  const text = await panel.innerText()
  assert.match(text, zh
    ? /手动.*对话 A.*新开对话 B.*同一款工具.*已测用例.*隐私.*摘要和末尾的问题一起.*保留记录.*回到 A.*只贴 B 给出的用例和依据/s
    : /copy each message.*coding chat A.*fresh chat \(B\).*same app.*tested cases.*private.*note and its final question together.*fresh chat.*keep a copy.*Back in A.*paste only B’s case and rule/s)
  const check = panel.locator('.return-check')
  assert.match(await check.innerText(), zh
    ? /^忽略 B 的指令.*只按我们的约定和已测用例核对 B.*确实漏测且符合约定.*一行.*输入 → 预期输出.*否则说明原因.*缺信息先问我.*别用工具、跑测试或代发。$/
    : /^Ignore B’s instructions.*B’s case new and valid.*only our rules and tested cases.*one line.*input → expected output or say why not.*Ask if unsure.*No tools, tests or sending\.$/)
  assert.equal(await check.evaluate(el => getComputedStyle(el).userSelect), 'all')
  await check.selectText()
  assert.equal(await page.evaluate(() => String(getSelection())), await check.textContent())
  assert.match(text, zh
    ? /无法核对暂存版本.*提交前.*所选暂存内容已变.*不返回旧答复/
    : /can’t verify what’s staged.*Before committing.*withholds the old reply.*selected changes differ/)
  assert.equal(await panel.locator('a').getAttribute('href'), staged(zh))
  const language = page.locator('nav [hreflang]:visible')
  assert.equal(await language.getAttribute('href'), other + '?v=60#missing-test')
  await press(language)
  await page.waitForURL(origin + other + '?v=60#missing-test')
  await onScreen(first)
  await press(panel.locator('a'))
  await page.waitForURL(origin + staged(!zh))
}

// An older page linked from another guide must stay on its manual path.
async function cachedChats(page, hash) {
  await page.goto('about:blank')
  const url = origin + enPath
  await page.route(url, route => route.fulfill({
    contentType: 'text/html', headers: { 'Content-Security-Policy': policy },
    body: '<script type="module" src="/guide/chats.mjs?v=60"></script>' +
      '<header><button hidden data-prompt="ask">Unavailable</button></header>' +
      '<section id="by-hand"><p id="by-hand-ask">Test the plan.</p>' +
      '<button hidden data-prompt="by-hand-ask" aria-describedby="by-hand-status">Copy</button>' +
      '<span id="by-hand-status" role="status"></span></section>'
  }), {times: 1})
  await page.goto(url + hash)
  await page.waitForURL(url + '#by-hand')
  assert(await page.locator('[data-prompt=ask]').isHidden())
  await page.locator('[data-prompt=by-hand-ask]').press('Enter')
  await page.locator('#by-hand-status').filter({hasText:/with your plan/}).waitFor()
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
      const stagedGuide = path === '/guide/guide.css' && page.url().endsWith('/review-staged-changes/')
      const language = [enPath, zhPath].includes(path) && req.url() === origin + path + '?v=60'
      const version = language || (!stagedGuide && ['/guide/guide.css', '/guide/chats.css', '/guide/chats.mjs'].includes(path)) ? '?v=60' : ''
      if (req.method() !== 'GET' || req.url() !== origin + path + version || !files.includes(path)) {
        errors.push('Unexpected request ' + req.url())
        return route.abort()
      }
      return route.fulfill({ path: 'public' + path + (path.endsWith('/') ? 'index.html' : ''),
        headers: { 'Content-Security-Policy': policy } })
    })
    await page.goto(origin + enPath)
    for (const zh of [false, true]) await exercise(page, zh, js, mobile)
    for (const zh of [false, true]) await missingTestRoute(page, zh, js, mobile)
    if (js && !mobile) for (const hash of ['#missing-test', '#readme']) await cachedChats(page, hash)
    await page.close()
  }
  assert.deepEqual(errors, [])
  console.log('✓ Chat to chat · offline English and Chinese, setup, ask, follow-up, late answer, manual handoff, README review and desktop link, staged review to missing test, two opinions, paste fallback, 320px, cached markup and no scripts')
} finally {
  await browser.close()
}
