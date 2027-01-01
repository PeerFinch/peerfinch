// The example is local. Clipboard text contains only the visible request and guide.
import assert from 'node:assert/strict'
import {existsSync, readFileSync} from 'node:fs'
import {chromium} from 'playwright-core'

const origin = 'https://draft.invalid'
const pathFor = zh => (zh ? '/zh/' : '/guide/') + 'review-a-draft/'
const assets = [pathFor(true), pathFor(false), '/finch.svg', '/base.css', '/guide/guide.css',
  '/guide/staged.css', '/guide/staged.mjs', '/guide/comments.css']
const policy = readFileSync('public/_headers','utf8').match(/Content-Security-Policy: (.+)/)[1]
const executablePath = process.env.CHROME_PATH || [
  '/usr/bin/google-chrome', '/usr/bin/chromium', '/Applications/Google Chrome.app/Contents/MacOS/Google Chrome'
].find(existsSync)
const browser = await chromium.launch({ executablePath })
const errors = []
const guide = 'https://peerfinch.com/draft-comments.md'
try {
  for (const zh of [true,false]) {
    const path = pathFor(zh)
    for (const link of [zh ? 'public/zh/index.html' : 'public/index.html','public/llms.txt','public/sitemap.xml',zh ? 'README.zh-CN.md' : 'README.md']) {
      assert(readFileSync(link,'utf8').includes(path),link)
    }
    for (const [width,height,mode] of [[320,568,'deny'],[390,844,'copy'],[768,1024,'none'],[1280,800,'copy'],[1024,768,'deny']]) {
      const page = await browser.newPage({viewport:{width,height},javaScriptEnabled:mode!=='none',hasTouch:width<800})
      page.on('pageerror',e=>errors.push(e.message))
      await page.route('**/*', route => {
        const req = route.request()
        const u = new URL(req.url())
        if (u.origin === origin && !u.search && req.method() === 'GET' && assets.includes(u.pathname)) {
          return route.fulfill({path:'public'+u.pathname+(u.pathname.endsWith('/')?'index.html':''),
            headers:{'Content-Security-Policy':policy,'Referrer-Policy':'no-referrer'}})
        }
        errors.push(req.url())
        return route.abort()
      })
      await page.addInitScript(mode=>{
        Object.defineProperty(navigator,'clipboard',{value:{async writeText(text) {
          if (mode==='deny') throw Error('Clipboard denied')
          window.copied=text
        }}})
      },mode)
      await page.goto(origin+path)
      assert.equal(await page.locator('nav [hreflang]').getAttribute('href'),pathFor(!zh))
      assert.equal(await page.locator('link[rel=canonical]').getAttribute('href'),'https://peerfinch.com'+path)
      const prompt = page.locator('#check-draft')
      const text = await prompt.textContent()
      assert.equal(text.split('\n').length,2)
      assert.equal(text.split('\n')[1],guide)
      assert.equal(await prompt.locator('a').getAttribute('href'),guide)
      assert.match(text,zh?/先别发群/:/Don’t post/)
      assert.match(text,zh?/批注和回复/:/comments and replies/)
      assert.equal(await page.locator('a[href="https://peerfinch.com/task-draft.md"]').count(),1)
      assert.doesNotMatch(text,/Friday|周五|群号|book club|@|post_id/i)
      const button = page.locator('button[data-prompt]')
      assert.equal(await button.isVisible(),mode!=='none')
      assert(await prompt.isVisible())
      const box = await (mode==='none'?prompt:button).boundingBox()
      assert(box.y+box.height<=height,`${path} ${width} bottom ${box.y+box.height}`)
      if (mode!=='none') {
        await button.click()
        await page.waitForFunction(()=>document.querySelector('[role=status]').textContent)
        if(mode==='copy') assert.equal(await page.evaluate(()=>window.copied),text)
        else assert.equal(await page.evaluate(()=>getSelection().toString().trim()),text)
      }
      const sample = page.locator('figure')
      assert.match(await sample.locator('.fixed').innerText(),zh?/二楼/:/Second floor/)
      assert.match(await sample.locator('.lost').innerText(),zh?/周五 18 点/:/Friday, 6 pm/)
      await sample.locator('summary').press('Enter')
      assert.match(await sample.locator('details[open] p').innerText(),zh?/周五 18 点前报名/:/sign up by Friday at 6 pm/)
      assert.equal(await page.evaluate(()=>document.documentElement.scrollWidth),width,`${width} horizontal scroll`)
      if (process.env.PF_STORY_IMAGES && [320,1280].includes(width)) {
        await page.evaluate(()=>{getSelection().removeAllRanges();document.activeElement.blur();scrollTo(0,0)})
        await page.screenshot({path:process.env.PF_STORY_IMAGES+'/'+(zh?'zh':'en')+width+'.png',fullPage:true})
      }
      await page.close()
    }
  }
  assert.deepEqual(errors,[])
  console.log('✓ Group draft review · two languages, 320px, desktop, copy, manual selection, keyboard and no scripts')
} finally {
  await browser.close()
}
