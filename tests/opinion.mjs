import assert from 'node:assert/strict'
import { existsSync, readFileSync } from 'node:fs'
import { chromium } from 'playwright-core'

// Serve only the real static files in memory. No development server or network.
const origin = 'https://opinion.invalid'
const english = '/guide/second-opinion/'
const chinese = '/zh/second-opinion/'
const files = [english, chinese, '/base.css', '/guide/guide.css', '/guide/opinion.css', '/guide/opinion.mjs', '/finch.svg']
const policy = readFileSync('public/_headers', 'utf8').match(/Content-Security-Policy: (.+)/)[1]
const executablePath = process.env.CHROME_PATH || [
  '/usr/bin/google-chrome', '/usr/bin/chromium', '/Applications/Google Chrome.app/Contents/MacOS/Google Chrome'
].find(existsSync)
const browser = await chromium.launch({ executablePath })
const errors = []

async function checkDecision(page, zh, js, mobile) {
  const section = page.locator('#tomorrow')
  const guide = 'https://peerfinch.com/decision.md'
  const requests = zh
    ? ['把这次判断留到明天。先让我确认要保存的内容和文件夹。', '找出上次的判断。先问我要新数据，再比较。']
    : ['Save this decision for tomorrow. Let me confirm the text and folder first.', 'Find our last decision. Ask me for the new data, then compare.']
  assert.match(await section.innerText(), zh
    ? /不会自动提醒.*同一台电脑.*私人系统账号.*原项目文件夹.*7 天.*明文.*删除/s
    : /won’t send a reminder.*same computer.*private OS login.*project folder.*7 days.*plain text.*delete/s)
  assert.equal(await section.locator('.step').count(), 2)
  const scope = section.locator('#save-scope')
  assert(await scope.isVisible())
  assert.match(await scope.innerText(), zh ? /不含答复原文.*关闭原对话前/ : /without the exact reply.*Before closing this chat/)
  const path = (zh ? '/zh/' : '/guide/') + 'resume-project/'
  assert.equal(await scope.getByRole('link').getAttribute('href'), path + '#keep-one')
  assert(readFileSync('public' + path + 'index.html', 'utf8').includes('id="keep-one"'))
  assert(await scope.evaluate(p => p.nextElementSibling?.id === 'save-decision'))
  const practice = section.locator('details')
  assert.equal(await practice.locator('p').first().isVisible(), false)
  await practice.locator('summary').press('Enter')
  const sample = await practice.innerText()
  assert.match(sample, zh ? /独立的虚构数据.*不足以判断胜负/s : /second example.*independent synthetic batch.*too small/s)
  assert.deepEqual(sample.match(/\d+\/\d+|\d+(?:\.\d+)?%/g),
    ['90/100', '94/100', '9/100', '6/100', '49.5%', '50%', '70%', '33.3%', '32.4%'])
  assert(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth))
  await practice.locator('summary').press('Space')

  // Paste into a blank local field in headless Chromium, including with scripts disabled.
  await page.evaluate(() => document.body.append(document.createElement('textarea')))
  const target = page.locator('textarea')
  async function paste(expected) {
    await target.fill('')
    await target.press('ControlOrMeta+v')
    assert(await target.inputValue() === expected, 'Pasted prompt must contain exactly the two visible lines')
  }
  for (const [index, request] of requests.entries()) {
    const step = section.locator('.step').nth(index)
    const prompt = step.locator('.review-request')
    const link = prompt.getByRole('link')
    const button = step.locator('button')
    const expected = request + '\n' + guide
    assert.equal(await prompt.innerText(), expected)
    assert.equal(await link.getAttribute('href'), guide)
    assert.equal(await link.evaluate(a => a.getClientRects().length), 1)
    assert.equal(await button.isVisible(), js)
    if (js) {
      if (mobile) await button.tap()
      else await button.press('Enter')
      await step.getByRole('status').filter({ hasText: zh ? '已复制两行' : 'Copied both lines' }).waitFor()
      await paste(expected)
    } else {
      await prompt.selectText()
      await page.keyboard.press('ControlOrMeta+c')
      await paste(expected)
    }
  }
  if (js) {
    await page.evaluate(() => Object.defineProperty(navigator, 'clipboard', { value: {
      async writeText() { throw new DOMException('Denied', 'NotAllowedError') }
    } }))
    for (const [index, request] of requests.entries()) {
      const step = section.locator('.step').nth(index)
      await step.getByRole('button').press('Space')
      await step.getByRole('status').filter({ hasText: zh ? '手动复制' : 'copy them manually' }).waitFor()
      assert.equal(await page.evaluate(() => String(getSelection())), request + '\n' + guide)
      await page.keyboard.press('ControlOrMeta+c')
      await paste(request + '\n' + guide)
      assert(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth))
    }
  }
}

try {
  for (const js of [true, false]) for (const mobile of [true, false]) {
    const page = await browser.newPage({
      javaScriptEnabled: js, permissions: ['clipboard-write'], offline: true, serviceWorkers: 'block', reducedMotion: 'reduce',
      isMobile: mobile, hasTouch: mobile, viewport: { width: mobile ? 320 : 1280, height: 800 }
    })
    page.setDefaultTimeout(5000)
    page.on('pageerror', error => errors.push(error.message))
    page.on('console', message => { if (message.type() === 'error') errors.push(message.text()) })
    await page.route('**/*', route => {
      const request = route.request()
      const { pathname } = new URL(request.url())
      if (request.method() !== 'GET' || request.url() !== origin + pathname || !files.includes(pathname)) {
        errors.push('Unexpected request ' + request.url())
        return route.abort()
      }
      return route.fulfill({
        path: 'public' + pathname + (pathname.endsWith('/') ? 'index.html' : ''),
        headers: { 'Content-Security-Policy': policy }
      })
    })

    await page.goto(origin + english)
    for (const zh of [false, true]) {
      const path = zh ? chinese : english
      assert.equal(page.url(), origin + path)
      assert.equal(await page.locator('html').getAttribute('lang'), zh ? 'zh-Hans' : 'en')
      assert.equal(await page.locator('link[rel=canonical]').getAttribute('href'), 'https://peerfinch.com' + path)
      const ask = page.getByRole('link', { name: zh ? '拿手头的事问一问' : 'Ask about your own work' })
      assert.equal(await ask.getAttribute('href'), zh ? '/zh/#once' : '/#once')
      assert((await ask.boundingBox()).y < page.viewportSize().height)
      assert.match(await page.locator('.intro').innerText(), zh ? /模拟销售数据/ : /SYNTHETIC SALES/)
      assert.deepEqual(await page.locator('tbody td').allTextContents(), [
        '90 / 100 90.0%', '19 / 20 95.0%', '9 / 100 9.0%', '20 / 180 11.1%', '99 / 200 49.5%', '39 / 200 19.5%'
      ])
      const details = page.locator('.exchange details')
      await details.locator('summary').press('Enter')
      assert.match(await details.innerText(), /70% × 9% \+ 30% × 90% = 33.3%/)
      for (const width of mobile ? [390, 320] : [601, 900, 901, 1280]) {
        await page.setViewportSize({ width, height: 800 })
        assert(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth), path + ' overflow at ' + width)
      }

      const slider = page.getByRole('slider', { name: zh ? '两版的手机访客占比' : 'Mobile share for both' })
      const reset = page.getByRole('button', { name: /70%/ })
      assert.equal(await slider.isVisible(), js)
      assert.equal(await reset.isVisible(), js)
      const chart = page.getByRole('figure')
      async function check(share, a, b) {
        const rates = ['49.5%', '19.5%', a, b]
        assert.deepEqual(await chart.locator('strong').allTextContents(), rates)
        assert.deepEqual(await chart.locator('meter').evaluateAll(bars => bars.map(m => m.value)), rates.map(parseFloat))
        assert.deepEqual(await page.getByRole('status').locator('.share').allTextContents(), [share, share])
        if (js) assert.equal(await slider.getAttribute('aria-valuetext'), share)
      }
      await check('70%', '33.3%', '36.3%')
      if (js) {
        await slider.press('Home')
        await check('0%', '90.0%', '95.0%')
        await slider.press('End')
        await check('100%', '9.0%', '11.1%')
        await slider.press('ArrowLeft')
        await check('99%', '9.8%', '12.0%')
        if (mobile) {
          await slider.tap()
          await check('50%', '49.5%', '53.1%')
          await reset.tap()
        } else {
          const samples = await slider.evaluate(input => Array.from({ length: 101 }, (_, share) => {
            input.value = share
            input.dispatchEvent(new Event('input'))
            return [...document.querySelectorAll('meter')].map(bar => bar.value)
          }))
          // Use a common denominator of 180 for B’s device rates to check rounding.
          samples.forEach((values, share) => {
            const desktop = 100 - share
            assert.deepEqual(values, [49.5, 19.5,
              Math.round((90 * desktop + 9 * share) / 10) / 10,
              Math.round((171 * desktop + 20 * share) / 18) / 10
            ], 'mobile share ' + share)
          })
          await reset.press('Enter')
        }
        await check('70%', '33.3%', '36.3%')
      }
      await checkDecision(page, zh, js, mobile)
      await page.locator('nav [hreflang]').click()
      await page.waitForURL(origin + (zh ? english : chinese))
    }
    await page.close()
  }
  assert.deepEqual(errors, [])
  console.log('✓ Second opinion · English, Chinese, 101 traffic mixes, touch, keyboard, decision prompts, manual paste, no scripts and 320px layouts offline')
} finally {
  await browser.close()
}
