import assert from 'node:assert/strict'
import { existsSync, readFileSync } from 'node:fs'
import { chromium } from 'playwright-core'

const origin = 'https://twice.invalid'
const assets = ['/', '/zh/', '/once.css', '/once.svg', '/base.css', '/finch.svg', '/site.css', '/site.mjs', '/agent-prompt.mjs',
  '/guide/chat-to-chat/', '/zh/chat-to-chat/', '/guide/chats.css', '/guide/chats.mjs',
  '/guide/resume-project/', '/zh/resume-project/', '/guide/resume.css',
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
  lookup: [' Ask me before saving so I can find replies by question here.', '请先问我是否同意保存，方便在原对话按问题找回答复。'],
  release: ['HTML and JS cache separately. A new button shares Copy’s script. Ask another agent for one test and expected result.',
    '网页和脚本分开缓存。新按钮和复制共用脚本。问另一个 Agent 要一条测试和预期。'],
  once: ['Ask another agent what I missed.', '问问另一个 Agent，我漏了什么？'],
  twice: ['Get a second opinion. Leave room for one follow-up.', '问问另一个 Agent，我漏了什么？我还想追问一次。']
}
async function exercise(page, path, js, mobile) {
  const zh = path !== '/'
  const staticZh = path === '/zh/'
  const options = page.locator('#question-options > summary')
  const lookup = page.locator('#lookup-here')
  const summary = page.locator('#twice-option > summary')
  const note = page.locator('#twice-option #note-link')
  const notePath = chinese => (chinese ? '/zh/' : '/guide/') + 'resume-project/#local'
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
  const single = page.locator('.launch #helpers-link')
  assert(await single.isVisible())
  assert.equal(await single.getAttribute('href'), (zh ? '/zh/' : '/guide/')+'two-reviewers/')
  assert.match(await single.innerText(),zh ? /一个对话.*子 Agent/ : /One chat.*two subagents/)
  assert.equal(await page.locator('#once-request #helpers-link, details #helpers-link').count(),0)
  const proof = page.locator('.release-proof')
  assert(await proof.isVisible())
  assert.deepEqual(await proof.locator('b').allTextContents(), ['A','B'])
  assert.match(await proof.innerText(),zh ? /内部复核.*新按钮.*旧页面.*新脚本.*完整的两行.*修复/s : /release review.*new button.*old page.*new script.*both lines.*fixed/s)
  assert.equal(await proof.locator('#commit-check').getAttribute('href'), (zh ? '/zh/' : '/guide/') + 'check-before-commit/')
  assert.match(await proof.locator('#commit-check').innerText(),zh ? /本地修好了.*暂存/ : /Did I stage the fix I tested/)
  assert.equal(await proof.locator('div a').getAttribute('href'), 'https://github.com/PeerFinch/peerfinch/blob/main/tests/ask-twice.mjs')
  assert.equal(await page.locator('#once-request .release-proof').count(), 0)
  assert.equal(await page.locator('#twice-option').evaluate(el => el.open), false)
  assert(await prompt.isHidden())
  assert(await options.isVisible())
  assert.equal(await page.locator('#question-options').evaluate(panel => panel.open), false)
  assert(await lookup.isHidden())
  assert.equal(await lookup.isChecked(), false)
  assert(await page.locator('#get-started,[data-prompt=ask-connect]').isHidden())
  assert.equal(await page.locator('#daily-link').getAttribute('href'), '#connect')
  const phone = page.locator('.phone-start:visible a')
  const again = page.locator('#once-repeat')
  assert(await again.isVisible())
  if (staticZh) {
    assert(await page.locator('#connected-repeat').isHidden())
    assert(await page.locator('#review-repeat').isHidden())
  } else await press(again.locator('summary'))
  assert.match(await again.innerText(), zh
    ? /只问了一句.*新问题.*新邀请.*私下.*上次.*你选对话.*这次的答复.*原回执/s
    : /single question.*new question.*new invite privately.*original second chat.*choose the chat.*new answer.*original two chats and receipt/s)
  const choiceLink = again.locator('a[href="https://peerfinch.com/reviewer.md"]')
  assert(await choiceLink.isVisible())
  assert.match(await choiceLink.innerText(), zh ? /这个项目下次还找 B/ : /Remember B for this project/)
  if (staticZh) {
    assert.equal(await page.locator('#share-feedback').getAttribute('href'),'https://github.com/PeerFinch/peerfinch/issues/new?template=first-review.yml')
    assert.equal(await page.locator('#feedback-invite .policy-link').getAttribute('href'),'/support/?lang=zh')
  }
  const keep = again.locator('#same-request')
  const keepButton = again.locator('#copy-same')
  const pairText = (zh ? '以后还找刚才那位 Agent。' : 'Keep working with this reviewer.') + '\nhttps://peerfinch.com/same-chat.md'
  assert.equal(await keep.textContent(), pairText)
  assert.match(await again.innerText(), zh ? /24 小时.*原回执核对 B.*文字预览/s : /24 hours.*receipt to check B.*text previews/s)
  if (js) {
    await page.evaluate(() => Object.defineProperty(navigator, 'clipboard', { configurable: true,
      value: { writeText: async value => { window.latestPair = value } }
    }))
    await press(keepButton)
    assert.equal(await page.evaluate(() => window.latestPair), pairText)
    assert.match(await page.locator('#same-status').textContent(), zh ? /只贴给原对话 A/ : /only in the original chat A/)
    await page.evaluate(() => { navigator.clipboard.writeText = async () => { throw Error('blocked') } })
    await press(keepButton)
    assert.equal(await page.evaluate(() => getSelection().toString()), pairText)
    assert.match(await page.locator('#same-status').textContent(), zh ? /手动复制/ : /manually/)
    await page.evaluate(() => { delete navigator.clipboard })
  } else assert(await keepButton.isHidden())
  await fits()
  if (!staticZh) await press(again.locator('summary'))
  await page.evaluate(() => window.scrollTo(0,0))
  for (const [width, height] of mobile ? [[390,844],[360,800],[375,667],[412,915],[320,568]] : [[1440,920],[1024,600],[768,820]]) {
    await page.setViewportSize({ width, height })
    const shortcut=await single.boundingBox()
    assert(shortcut.height>=40 && shortcut.width>0 && shortcut.x>=0 && shortcut.x+shortcut.width<=width)
    assert(shortcut.y>=0 && shortcut.y+shortcut.height<=height,'One chat path outside first screen '+[path,width,height,js,shortcut.y])
    if ((width === 390 || width === 1440) && js) {
      const reply = await proof.locator('p').last().boundingBox()
      assert(reply.y >= 0 && reply.y + reply.height <= height, 'Reviewer reply outside the first screen')
    }
    await fits()
    assert.equal(await phone.count(), mobile ? 2 : 0)
    const manual = page.locator('.ask-by-hand:visible')
    assert.equal(await manual.count(), 1)
    assert.equal(await manual.getAttribute('href'), (zh ? '/zh/' : '/guide/') + 'chat-to-chat/?v=59#by-hand')
    for (const link of await phone.all()) {
      assert(await link.evaluate(el => {
        const { top, bottom, left, width, height } = el.getBoundingClientRect()
        return top >= 0 && bottom <= innerHeight && height >= 44 &&
          el.contains(document.elementFromPoint(left + width / 2, top + height / 2))
      }), 'Phone controls must remain reachable '+[path,width,height,js,JSON.stringify(await link.boundingBox())])
    }
    const box = await page.locator(js ? '#copy-once' : '#once-request').boundingBox()
    assert(box.y >= 0 && box.y + box.height <= height, 'Default action outside first screen')
    const control = await options.boundingBox()
    assert(control.height >= 44 && control.y >= box.y + box.height && control.y + control.height <= height)
    await press(options)
    assert.equal(await lookup.isVisible(), js)
    if (js) {
      for (const selector of ['.empty-chat', '.lookup-choice']) {
        const label = await page.locator(selector).boundingBox()
        assert(label.height >= 44 && label.y >= control.y + control.height - 1)
      }
    } else {
      assert(await page.locator('#question-options .sample-link').isVisible())
    }
    await fits()
    await press(options)
  }
  if (js) {
    await press(options)
    assert.equal(await lookup.getAttribute('aria-controls'), 'once-request twice-request')
    assert.match(await page.locator('.lookup-choice').innerText(), zh
      ? /按问题找回答复.*确认.*仅限原对话.*24 小时.*两边.*v0\.47\+/s
      : /Find replies by question.*ask me first.*Original chat only.*24h.*Both.*v0\.47\+/s)
  }
  // Inspect a real paste in this offline browser, including Ctrl+C from the selected fallback.
  await page.evaluate(() => {
    const field = document.createElement('textarea')
    field.id = 'paste-target'
    document.body.append(field)
  })
  async function copy(kind, chinese = zh, manual = !js, choice = kind) {
    const el = page.locator('#' + kind + '-request')
    const button = page.locator('#copy-' + kind)
    const receipt = page.locator('#' + kind + '-status')
    const guide = 'https://peerfinch.com/' + (kind === 'once' ? 'once' : 'ask-twice') + '.md'
    const suffix = await lookup.isChecked() ? text.lookup[Number(chinese)] : ''
    const follow = kind === 'twice' && choice === 'release'
      ? (chinese ? '我还想追问一次。' : ' Leave room for one follow-up.') : ''
    const expected = text[choice][Number(chinese)] + follow + suffix + '\n' + guide
    if (kind === 'twice') assert.equal(await note.getAttribute('href'), notePath(chinese))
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
  const fresh = page.locator('#new-chat')
  const story = async (showQuestion, chinese = zh) => {
    const evidence = page.locator('.release-result a')
    assert.equal(await page.locator('#mix-link').isVisible(), !showQuestion)
    const opinions = page.locator('#opinion-link')
    assert.equal(await opinions.isVisible(), !showQuestion)
    assert.equal(await opinions.getAttribute('href'), (chinese ? '/zh/' : '/guide/') + 'chat-to-chat/?v=59#two-opinions')
    assert.match(await opinions.textContent(), chinese ? /两个 Agent.*分别/ : /two agents separately/)
    assert.equal(await page.locator('#once-staged').isVisible(), !showQuestion)
    assert.equal(await page.locator('.ship-check').isVisible(), !showQuestion)
    assert.equal(await evidence.isVisible(), showQuestion)
    if (showQuestion) {
      assert.equal(await evidence.getAttribute('href'), 'https://github.com/PeerFinch/peerfinch/blob/main/tests/ask-twice.mjs')
      const proof = await page.locator('.release-result').innerText()
      assert.match(proof, chinese ? /复制失效.*回归测试.*浏览器测试/s : /broke Copy.*fixed.*browser test/s)
      const panel = await page.locator(staticZh ? '#release-example' : '.exchange').innerText()
      assert.match(panel, chinese ? /旧页面.*新脚本/s : /old page.*new script/i)
      assert.doesNotMatch(panel, /49\.5%/)
    }
  }
  await story(false)
  const choose = async checked => {
    if (mobile) await fresh.tap()
    else await fresh.press('Space')
    assert.equal(await fresh.isChecked(), checked)
    await story(checked)
    assert.equal(await page.locator('#once-status').textContent(), '')
    assert.equal(await page.evaluate(() => String(getSelection())), '')
  }
  const chooseLookup = async checked => {
    const url = page.url()
    if (mobile) await lookup.tap()
    else await lookup.press('Space')
    assert.equal(await lookup.isChecked(), checked)
    assert.match(await page.locator('#lookup-example').textContent(), checked
      ? /first line now asks|第一行已加上请求/
      : /To find either answer later|想晚点回来查答复/)
    assert.equal(page.url(), url)
    assert.equal(await status.textContent(), '')
    assert.equal(await page.locator('#once-status').textContent(), '')
    assert.equal(await page.evaluate(() => String(getSelection())), '')
    await fits()
  }
  assert.equal(await fresh.isVisible(), js)
  if (js) {
    assert.equal(await fresh.isChecked(), false)
    assert.equal(await fresh.getAttribute('aria-controls'), 'once-request twice-request')
    await choose(true)
    await copy('once', zh, false, 'release')
    assert.match(await page.locator('#once-status').innerText(), /A.*B.*A/)
    if (!staticZh) {
      await press(page.locator('#lang'))
      await story(true, !zh)
      await copy('once', !zh, false, 'release')
      await press(page.locator('#lang'))
    }
    await choose(false)
    await copy('once')
    await chooseLookup(true)
    await copy('once')
    await choose(true)
    await copy('once', zh, false, 'release')
    await choose(false)
  }
  await toggle(true)
  assert.match(await summary.innerText(), zh ? /找回答复/ : /find the reply/)
  assert.match(await page.locator('#twice-option').innerText(), zh
    ? /第一问发出前.*按问题找回.*24 小时.*预约.*v0\.47.*私密回执.*追问始终需要原回执/s
    : /before you ask.*24 hours.*booking.*v0\.47.*private receipt.*receipt to ask a follow-up/s)
  assert.match(await page.locator('#twice-option').innerText(), zh
    ? /第一问前.*A 确认.*私下.*前台.*60 秒.*看看追问.*原对话.*模型.*24 小时.*本机.*明文.*主动删除/s
    : /Before your first.*Approve each.*privately.*foreground.*60 seconds.*Check my follow-up.*original chats.*models.*24 hours.*plain text.*delete/s)
  assert.match(await page.locator('#twice-option').innerText(), zh
    ? /看看追问.*回 A.*看追问答复/s : /Check my follow-up.*in A.*Show the follow-up reply/s)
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
    // A blank chat needs the release facts in its first question even when
    // the owner chooses the separate two-round guide and optional lookup.
    await choose(true)
    await copy('twice', zh, false, 'release')
    assert.match(await page.locator('#lookup-example').innerText(),
      zh ? /找回关于复制的答复/ : /Find the answer about Copy/)
    if (!staticZh) {
      await press(page.locator('#lang'))
      assert.equal(await page.locator('html').getAttribute('lang'), zh ? 'en' : 'zh-Hans')
      await copy('twice', !zh, false, 'release')
      await press(page.locator('#lang'))
      assert.equal(await status.textContent(), '')
    }
    await chooseLookup(false)
    await copy('twice', zh, false, 'release')
    await choose(false)
    await copy('twice')
    if (!staticZh) {
      await press(page.locator('#lang'))
      await copy('twice', !zh)
      await press(page.locator('#lang'))
    }
    // A late success cannot confirm a different request, even after toggling back.
    await page.evaluate(() => Object.defineProperty(navigator, 'clipboard', { configurable: true, value: {
      writeText: () => new Promise(resolve => { window.finishCopy = resolve })
    } }))
    await press(page.locator('#copy-twice'))
    await chooseLookup(true)
    await chooseLookup(false)
    await page.evaluate(() => window.finishCopy())
    assert.equal(await status.textContent(), '')
    await chooseLookup(true)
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
    await choose(true)
    await copy('once', zh, true, 'release')
    await copy('twice', zh, true, 'release')
    await choose(false)
    assert.equal(await status.textContent(), '')
    await chooseLookup(false)
    await copy('twice', zh, true)
  }
  await press(page.locator('#daily-link'))
  await page.locator('#once-request').waitFor({ state: 'hidden' })
  assert(await summary.isHidden())
  assert.equal(await phone.count(), 0)
  if (staticZh) {
    const review = page.locator('#connect summary')
    await press(review)
    assert(await page.locator('#ask-review').isVisible())
    await press(review)
  }
  // Return to the original chat from daily setup, including without scripts.
  const sameLink = page.locator('#keep-reviewer')
  assert.equal(await sameLink.getAttribute('href'), '#same-reviewer')
  assert.match(await sameLink.innerText(), zh ? /上次回答/ : /chat that answered/)
  await press(sameLink)
  await keep.waitFor()
  assert(await page.locator('#get-started,[data-prompt=ask-connect]').isHidden())
  assert.equal(await keep.textContent(), pairText)
  assert.equal(await page.locator('#same-status').textContent(), '')
  await fits()
  await press(page.locator('#daily-link'))
  await sameLink.waitFor()
  assert(await keep.isHidden())
  await press(page.locator('#back-once'))
  await summary.waitFor()
  assert.equal(await status.textContent(), '')
  if (js) assert(await prompt.isHidden())
  if (js) await chooseLookup(true)
  if (js && !staticZh) {
    // The choice belongs to once and twice only. File transfer keeps its own approval.
    await page.evaluate(() => { location.hash = '#file' })
    await page.locator('#file-mode[aria-pressed=true]').waitFor()
    assert(await lookup.isHidden())
    assert.equal(await page.locator('input[type=file]').count(), 0)
    const a = await page.locator('#prompt-a').textContent(), b = await page.locator('#prompt-b').textContent()
    assert.match(a, zh ? /跟我核对具体文件和配对的收件人/ : /Confirm the exact file and the paired recipient with me/)
    assert.match(b, zh ? /不要打开、导出、执行或转发/ : /Do not open, export, execute or forward/)
    for (const suffix of text.lookup) assert(!a.includes(suffix) && !b.includes(suffix))
    await page.evaluate(() => { location.hash = '#once' })
    await lookup.waitFor()
  }
  await page.reload()
  assert.equal(await lookup.isChecked(), false)
  assert(await prompt.isHidden())
  assert.equal(await page.locator('#once-status').textContent(), '')
  if (!js || staticZh) {
    await press(page.locator(staticZh ? 'nav [hreflang=en]' : '#lang'))
    await page.waitForURL(origin + (zh ? '/' : '/zh/'))
    assert.equal(await page.locator('html').getAttribute('lang'), zh ? 'en' : 'zh-Hans')
    assert(await prompt.isHidden())
  }
  // An answer already on screen can become a note without opting into lookup first.
  await page.goto(origin + path + (path.includes('?') ? '&' : '?') + 'example=private#once')
  await toggle(true)
  assert.equal(await lookup.isChecked(), false)
  assert.match(await note.innerText(), zh ? /已收到答复.*笔记.*明天.*对话/ : /Already have a reply.*note.*tomorrow.*chat/)
  const linkBox = await note.boundingBox()
  assert(linkBox.height >= 44 && linkBox.y + linkBox.height <= (await prompt.boundingBox()).y)
  await press(note)
  await page.waitForURL(origin + notePath(zh))
  await fits()
  assert.match(await page.locator('#local').innerText(), zh
    ? /不会自动保存.*确认.*不附答复原文.*七天.*同一台电脑.*私人系统账号.*原项目文件夹/s
    : /don’t save automatically.*approve.*original reply stays.*same folder.*this computer.*private login.*seven days/s)
  assert.match(await page.locator('#save > .note').innerText(), /T-02.*T-03/s)
  const action = await page.locator(js ? '[data-prompt=ask-save]' : '#ask-save').boundingBox()
  assert(action.y >= 0 && action.y + action.height <= page.viewportSize().height, 'First note action outside the landing screen')
  const captureCopy = () => page.evaluate(() => Object.defineProperty(navigator, 'clipboard', {
    value: { writeText: async value => {
      if (window.deny) throw Error('blocked')
      window.copied = value
    } }
  }))
  if (js) await captureCopy()
  for (const kind of ['save', 'resume']) {
    const el = page.locator('#ask-' + kind)
    const button = page.locator('[data-prompt=ask-' + kind + ']')
    const request = await el.innerText()
    const [line, ...guides] = request.split('\n')
    assert.deepEqual(guides, ['https://peerfinch.com/handoff-local.md'])
    assert.doesNotMatch(line, /example=|T-0[23]|--approved|https?:|PFH-/)
    assert.match(line, zh ? /复测步骤.*预期结果.*别跑测试或改文件/ : /retest.*expect.*No tests or edits/)
    if (kind === 'save') assert.match(line, zh ? /本机.*一条笔记.*问题.*证据.*确认笔记和文件夹再保存/ : /one local.*issue.*evidence.*approve the note and folder first/)
    else assert.match(line, zh ? /先问我.*列出.*文件夹.*选定并确认后再打开/ : /Ask me before listing.*folder.*before opening my choice/)
    assert.equal(await button.isVisible(), js)
    assert.equal(await el.evaluate(node => getComputedStyle(node).userSelect), 'all')
    if (js) {
      await page.evaluate(() => { window.deny = false })
      await press(button)
      assert.equal(await page.evaluate(() => window.copied), request)
      await page.evaluate(() => { window.deny = true })
      await press(button)
      assert.match(await page.locator('#status-' + kind).innerText(), /manually|手动复制/)
    } else await el.selectText()
    assert.equal(await page.evaluate(() => String(getSelection())), request)
    await fits()
  }
  // Follow the public README shortcut, including with scripts turned off.
  const keepPath = notePath(zh).replace('#local', '#keep-one')
  const readme = readFileSync(zh ? 'README.zh-CN.md' : 'README.md', 'utf8')
  assert(readme.includes('https://peerfinch.com' + keepPath))
  assert(readme.includes('https://peerfinch.com/' + (zh ? 'zh' : 'guide') + '/chat-to-chat/#missing-test'))
  assert(readme.includes('https://peerfinch.com/' + (zh ? 'zh' : 'guide') + '/review-staged-changes/#patch'))
  await page.goto(origin + path + '#once')
  const direct = page.locator('#keep-one-link')
  assert(await direct.isVisible())
  assert.match(await direct.innerText(), zh ? /答复.*原话.*决定/ : /reply.*exact.*decision/)
  assert.equal(await direct.getAttribute('href'),keepPath)
  await press(direct)
  await page.waitForURL(origin + keepPath)
  assert.match(await page.locator('#ask-resume').innerText(),zh ? /原话.*答复.*决定/ : /exact reply.*decision/)
  const keepPanel = page.locator('#keep-one')
  assert.equal(await keepPanel.evaluate(el => el.open), js)
  if (!js) await press(keepPanel.locator('summary'))
  assert.match(await keepPanel.innerText(), zh ? /首问时.*会话标识.*摘要.*完整标题/s : /stable ID from the start.*summary.*exact title/s)
  const keepRequest = await page.locator('#ask-keep-one').innerText()
  const [actionLine, ...keepGuide] = keepRequest.split('\n')
  assert.deepEqual(keepGuide, ['https://peerfinch.com/keep-check.md'])
  assert.match(actionLine, zh ? /原话.*决定.*确认.*轮次.*文件夹/ : /exact.*decision.*Confirm.*round.*folder/)
  assert.match(await keepPanel.innerText(), zh ? /24 小时.*v0\.57.*分别删除.*7 天/s : /v0\.57.*24 hours.*seven days.*separately/s)
  if (js) {
    await captureCopy()
    await press(page.locator('[data-prompt=ask-keep-one]'))
    assert.equal(await page.evaluate(() => window.copied), keepRequest)
    await press(keepPanel.locator('summary'))
    assert.equal(await page.locator('#status-keep-one').textContent(), '')
  } else {
    await page.locator('#ask-keep-one').selectText()
    assert.equal(await page.evaluate(() => String(getSelection())), keepRequest)
  }
  await fits()
  // Don't forward the old query string when opening the three-chat guide.
  await page.goto(origin + path + (path.includes('?') ? '&' : '?') + 'example=private#once')
  await press(page.locator('#opinion-link'))
  await page.waitForURL(origin + (zh ? '/zh/' : '/guide/') + 'chat-to-chat/?v=59#two-opinions')
  const two = page.locator('#ask-two')
  assert.equal((await two.innerText()).split('\n')[1], 'https://peerfinch.com/once-two.md')
  await fits()
  if (!mobile) return

  // A long press shares the public home URL only. The other link opens the
  // existing manual handoff, even in a chat that cannot follow a guide URL.
  await page.goto(origin + path + (path.includes('?') ? '&' : '?') + 'example=private#once')
  const guide = (zh ? '/zh/' : '/guide/') + 'resume-project/?v=59'
  assert.equal(await phone.last().getAttribute('href'), 'https://peerfinch.com/' + (zh ? 'zh/' : ''))
  const question = (zh ? '/zh/' : '/guide/') + 'chat-to-chat/?v=59#by-hand'
  assert.equal(await phone.first().getAttribute('href'), question)
  assert.match(await phone.first().innerText(), zh ? /免安装/ : /No install/)
  await press(phone.first())
  await page.waitForURL(origin + question)
  await fits()
  const ask = page.locator('#by-hand-ask')
  const manualText = await ask.textContent()
  assert.equal(manualText.trim().split('\n').length, 2)
  assert.match(manualText, zh ? /关键限制.*去掉隐私.*反例.*预期结果.*不用工具/s : /constraint.*private details.*counterexample.*expected result.*no tools/s)
  assert.doesNotMatch(manualText, /https?:|\.md|example=|PFOQ-/i)
  assert.equal(await ask.evaluate(el => getComputedStyle(el).userSelect), 'all')
  const copyByHand = page.locator('[data-prompt=by-hand-ask]')
  assert.equal(await copyByHand.isVisible(), js)
  if (js) {
    await page.evaluate(() => Object.defineProperty(navigator, 'clipboard', { configurable: true, value: {
      writeText: async text => { window.copied = text }
    } }))
    await press(copyByHand)
    assert.equal(await page.evaluate(() => window.copied), manualText)
    assert.match(await page.locator('#by-hand-status').textContent(), zh ? /讨论方案/ : /with your plan/)
  } else await ask.selectText()
  await press(page.locator('#by-hand a[href="' + guide + '#plain"]'))
  await page.waitForURL(origin + guide + '#plain')
  await fits()
  const plain = page.locator('#ask-plain')
  const button = page.locator('[data-prompt=ask-plain]')
  const request = await plain.innerText()
  assert.match(request, zh ? /只用.*对话.*私密.*不调用工具.*写清目标.*依据.*疑点.*预期结果/s
    : /only this chat.*private details.*no tools.*goal.*evidence.*unknowns.*expected result/s)
  assert.doesNotMatch(request, /https?:|\.md|example=/i)
  assert(await page.locator('#ask-brief').isHidden())
  assert.equal(await button.isVisible(), js)
  assert.equal(await page.locator('#plain .note').isVisible(), !js)
  assert.equal(await plain.evaluate(el => getComputedStyle(el).userSelect), 'all')
  if (js) {
    await page.evaluate(() => Object.defineProperty(navigator, 'clipboard', { configurable: true, value: {
      writeText: async text => { window.copied = text }
    } }))
    await press(button)
    assert.equal(await page.evaluate(() => window.copied), request)
    await page.evaluate(() => Object.defineProperty(navigator, 'clipboard', { value: undefined }))
    await press(button)
  } else await plain.selectText()
  assert.equal(await page.evaluate(() => String(getSelection())), request)
  // The manual route must stay link-free, including after following the header shortcut.
  await press(page.locator('.routes a[href="#plain"]'))
  assert(await plain.isVisible())
  assert(await page.locator('#ask-brief').isHidden())
  assert.equal(await plain.innerText(), request)
  await press(page.locator('.brief-mode[href="#brief"]'))
  assert(await plain.isHidden())
  assert.match(await page.locator('#ask-brief').innerText(), /\nhttps:\/\/peerfinch\.com\/handoff\.md$/)
  assert.match(await page.locator('[data-prompt=ask-brief]').textContent(), /带|链接|guide link/)
  await press(page.locator('.brief-mode[href="#plain"]'))
  assert(await plain.isVisible())
  assert(await page.locator('#ask-brief').isHidden())
  assert.equal(await plain.innerText(), request)
  await fits()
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
  const html = fixture === 'no-choice'
    ? source.replace(/<label class="empty-chat"[^>]*>.*?<\/label>/, '')
    : fixture === 'no-lookup'
    ? source.replace(/<label class="lookup-choice"[^>]*>.*?<\/label>/, '')
    : source.replace(section, option => ({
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
    if (fixture === 'omitted') {
      const options = page.locator('#question-options')
      if (await options.count() && !await options.evaluate(el => el.open)) await options.locator('summary').click()
      await page.locator('#new-chat').check()
      await page.locator('#copy-once').click()
      assert.equal(await page.evaluate(() => window.copied), text.release[+zh] + '\nhttps://peerfinch.com/once.md')
    }
    assert.match(await page.locator('#once-status').textContent(), zh ? /已复制/ : /Copied/)
    assert.deepEqual(failures, [], path + fixture + ' first copy')
  } finally {
    await page.close()
  }
}

try {
  for (const path of ['/zh/','/']) for (const fixture of ['summary','omitted','button','no-choice','no-lookup']) {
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
  console.log('✓ Ask twice · optional lookup by question, empty chat, old HTML, optional follow-up, English and Chinese, paste fallback, reopen, phone handoff, 320px and no scripts')
} finally {
  await browser.close()
}
