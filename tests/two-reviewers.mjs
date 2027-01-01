import assert from 'node:assert/strict'
import { chromium } from 'playwright-core'
import { readFileSync, existsSync, mkdirSync } from 'node:fs'

const widths = [[320, 568], [390, 844], [768, 1024], [850, 800], [1366, 768]]
const root = new URL('https://peerfinch.test/')
const policy = readFileSync('public/_headers', 'utf8').match(/Content-Security-Policy: (.+)/)[1]
const paths = ['/guide/two-reviewers/', '/zh/two-reviewers/', '/guide/two-reviewers/review.mjs', '/guide/two-reviewers/review.css', '/finch.svg']
const executablePath = process.env.CHROME_PATH || [
  '/usr/bin/google-chrome', '/usr/bin/chromium', '/Applications/Google Chrome.app/Contents/MacOS/Google Chrome'
].find(existsSync)
const screenshots = process.env.REVIEW_SCREENSHOTS === '1'
if (screenshots) mkdirSync('proof/after', { recursive: true })
const browser = await chromium.launch({executablePath, args: ['--disable-gpu', '--disable-background-networking']})
const errors = []
try {
  for (const javaScriptEnabled of [true, false]) {
    const context = await browser.newContext({ offline: true, serviceWorkers: 'block', javaScriptEnabled })
    await context.route('**/*', route => {
      const url = new URL(route.request().url()), path=url.pathname
      if (url.origin!==root.origin||!paths.includes(path)) {
        errors.push('Unexpected request')
        return route.abort()
      }
      return route.fulfill({
        headers:{'Content-Security-Policy':policy},
        body:readFileSync('public'+path+(path.endsWith('/')?'index.html':'')),
        contentType:path.endsWith('/')?'text/html; charset=utf-8':path.endsWith('.css')?'text/css':path.endsWith('.mjs')?'application/javascript':'image/svg+xml'
      })
    })
    const page = await context.newPage()
    page.setDefaultTimeout(3500)
    page.on('pageerror', error => errors.push(error.message))
    page.on('request', request => {
      if (!request.url().startsWith(root.href)) errors.push('Unexpected request ' + request.url())
    })
    // Capture writes in memory. Never access the user's clipboard.
    await page.addInitScript(() => {
      window.writes = []
      Object.defineProperty(navigator, 'clipboard', { value: { writeText: async text => {
        if (window.blocked) throw new Error('Permission denied')
        window.writes.push(text)
      } } })
    })
    for (const lang of ['guide', 'zh']) {
      const href = new URL(lang + '/two-reviewers/', root).href
      for (const [width, height] of widths) {
        await page.setViewportSize({width, height})
        await page.goto(href)
        assert.equal(await page.locator('link[rel=canonical]').getAttribute('href'), 'https://peerfinch.com/'+lang+'/two-reviewers/')
        const label = [lang, width, javaScriptEnabled].join('/')
        const checkWidth = async () => {
          assert.equal(await page.evaluate(() => document.documentElement.scrollWidth), width, label)
        }
        await checkWidth()
        const check = page.locator('#check-fix')
        const summary = check.locator('summary')
        assert.equal(await check.getAttribute('open'), null)
        assert.equal(await check.locator('.prompt').isVisible(), false)
        assert.equal(await check.locator('a, input, form, textarea').count(), 0)
        if (javaScriptEnabled && screenshots) {
          await page.screenshot({path:'proof/after/'+lang+'-'+width+'.png'})
        }
        assert.equal(await page.locator('fieldset .prompt:visible').count(), 1, label)
        assert.match(await page.locator('.lead').innerText(), /24 hours.*7 days.*tomorrow|24 小时.*7 天.*明天/s)
        assert.match(await page.locator('.next').innerText(), /doesn’t forward files, chat history or the other reply|不转交文件、聊天记录或另一份答复/)
        assert.match(await page.locator('.return').innerText(), /What did we plan to verify|上次准备验证什么/)
        assert.equal(await page.locator('.return a').getAttribute('href'), 'https://peerfinch.com/keep-check.md')
        assert.equal(await page.locator('button:visible').count(), javaScriptEnabled ? 2 : 0, label)
        const last = await page.locator(javaScriptEnabled ? '.plan button' : '.plan [role=status]').boundingBox()
        assert.ok(last.y + last.height <= height, label + ' CTA bottom ' + (last.y + last.height))
        for (const [id, guide] of [['ask', 'helpers'], ['test', 'helpers'], ['compare-staged', 'check-fix'], ['invite', 'once-two']]) {
          if (id === 'test') await page.locator('label[for=release]').click()
          if (id === 'compare-staged') {
            await summary.focus()
            await page.keyboard.press('Enter')
            assert.equal(await page.locator('button:visible').count(), javaScriptEnabled ? 3 : 0, label)
            assert.match(await check.innerText(), /1–4.*relative paths.*before testing.*evidence.*file report|1–4.*相对路径.*测试前.*证据.*文件报告/s)
            assert.match(await check.innerText(), /payment\.py.*unchanged test|payment\.py.*没改过的测试文件/s)
            assert.match(await check.innerText(), /v0\.54.*unchanged test together.*Git index|v0\.54.*没改过的测试文件.*Git 暂存区/s)
            assert.equal(await page.locator('a[href$="/check-before-commit/"]').count(), 1)
            const startCheck = page.locator('#start-check')
            assert.equal(await startCheck.getAttribute('open'), null)
            await startCheck.locator('summary').press('Enter')
            assert.match(await startCheck.innerText(), /Before testing.*separate project note|测试前.*另存一条带文件的进度/s)
            const noteLink = startCheck.locator('a[href="https://peerfinch.com/handoff-local.md"]')
            assert.equal(await noteLink.isVisible(), true)
            await checkWidth()
            await startCheck.locator('summary').press('Enter')
            assert.match(await check.innerText(), /whole set unverified.*can’t prove tests passed|无法核实整组.*不能证明测试通过/s)
            assert.match(await check.locator('.replay').innerText(), /internal offline replay.*16\/16.*4\/16.*scripted.*external|内部离线回放.*16\/16.*4\/16.*脚本.*外部/s)
            assert.equal(page.url(), href)
            const urlLines = await check.locator('.prompt span').evaluate(el => el.getClientRects().length)
            assert.equal(urlLines, 1, label + ' URL wraps')
            if (javaScriptEnabled && screenshots) {
              await summary.blur()
              await check.screenshot({path:'proof/after/'+lang+'-'+width+'-open.png'})
            }
          }
          if (id === 'invite') {
            await summary.click()
            assert.equal(await check.locator('.prompt').isVisible(), false)
            await summary.click()
            assert.equal(await check.locator('.prompt').isVisible(), true)
            await summary.click()
            await page.locator('nav a[href="#manual"]').click()
          }
          const prompt = page.locator('#' + id)
          assert.ok(await prompt.isVisible(), label + ' ' + id)
          const text = await prompt.innerText()
          assert.equal(text, await prompt.textContent(), label)
          assert.equal(text.split('\n').length, 2)
          assert.equal(text.split('\n')[1], 'https://peerfinch.com/' + guide + '.md')
          if (id === 'compare-staged') {
            assert.match(text, /choose a test report.*all files.*approve reading the Git index.*Don’t edit, stage, run tests or send|选一份实测报告.*确认全部文件.*同意读取 Git 暂存区.*别改文件、暂存、跑测试或发送/s)
            assert.doesNotMatch(text, /PF[A-Z]+-|https?:\/\/.*[?#]/)
          } else {
            assert.match(text.split('\n')[0], id === 'invite' ? /two agents|两个 Agent/ : /two fresh subagents|两个独立的子 Agent/)
          }
          if (id === 'test') assert.match(text, /cached separately|分开缓存/)
          await checkWidth()
          if (javaScriptEnabled) {
            const button = page.locator('button[aria-describedby=' + id + ']')
            await button.click()
            assert.equal(await page.evaluate(() => window.writes.at(-1)), text)
            if (id === 'compare-staged') {
              assert.match(await button.locator('+ [role=status]').innerText(), /same project root|同一项目根目录/)
            }
            await page.evaluate(() => { window.blocked = true })
            await button.click()
            assert.equal(await page.evaluate(() => getSelection().toString()), text)
            const status = await button.locator('+ [role=status]').innerText()
            assert.match(status, /Copy failed|未能自动复制/)
            await page.evaluate(() => { window.blocked = false })
          } else {
            await prompt.click()
            assert.equal(await page.evaluate(() => getSelection().toString()), text)
          }
        }
        if (javaScriptEnabled) {
          assert.equal(await page.evaluate(() => window.writes.length), 4)
          await page.locator('label[for=plan]').click()
          assert.equal(await page.locator('.plan [role=status]').innerText(), '')
          await page.locator('.plan button').click()
          assert.match(await page.locator('.plan [role=status]').innerText(), /Copied|已复制/)
          await page.locator('#plan').focus()
          await page.keyboard.press('ArrowRight')
          assert.ok(await page.locator('#test').isVisible())
          assert.equal(await page.locator('.plan [role=status]').textContent(), '')
        }
        await page.locator('nav a[hreflang]').click()
        assert.equal(await page.locator('html').getAttribute('lang'), lang === 'zh' ? 'en' : 'zh-Hans')
      }
    }
    await context.close()
  }
  assert.deepEqual(errors, [])
  console.log('Passed both languages at ' + widths.length + ' widths, with and without JS. All requests were local.')
} finally {
  await browser.close()
}
