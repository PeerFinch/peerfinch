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
      const button = page.locator('button[data-prompt="check-draft"]')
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
      const readme = readFileSync(zh ? 'README.zh-CN.md' : 'README.md','utf8')
      for (const fragment of ['sent','joined']) {
        const link = page.locator('.intro a[href="#'+fragment+'"]')
        assert(await link.isVisible())
        assert(readme.includes('](https://peerfinch.com'+pathFor(zh)+'#'+fragment+')'))
        await link.click()
        assert.equal(new URL(page.url()).hash, '#'+fragment)
        assert.equal(await page.locator('#'+fragment).count(),1)
      }
      assert.match(await page.locator('#sent').innerText(),zh ? /同名成员.*@标识/ : /same name.*@handles/)
      const receipts = page.locator('#check-sent')
      const follow = page.locator('button[data-prompt="check-sent"]')
      const delivery = await receipts.textContent()
      assert.deepEqual(delivery.split('\n'),[zh?'我选的那版群稿谁收到了？说不清是哪版时，按时间列给我选。只查送达，别重发。':'Who received the revision I chose? If unclear, list the times so I can pick. Check delivery only. Don’t resend.', 'https://peerfinch.com/draft-delivery.md'])
      assert.equal(await receipts.locator('a').getAttribute('href'),delivery.split('\n')[1])
      assert.match(await page.locator('#sent').innerText(),zh ? /审批到期|批准过期/ : /approval expired/)
      assert.equal(await follow.isVisible(),mode!=='none')
      assert(await receipts.isVisible())
      if(mode!=='none') {
        await follow.press('Enter')
        await page.waitForFunction(()=>document.querySelector('#sent-status').textContent)
        assert.equal(await page.locator('#draft-status').textContent(),'')
        if(mode==='copy') assert.equal(await page.evaluate(()=>window.copied),delivery)
        else assert.equal(await page.evaluate(()=>getSelection().toString().trim()),delivery)
      }
      assert.match(await page.locator('#joined').innerText(),zh ? /入群前的稿子不会补发/ : /Earlier drafts aren’t forwarded/)
      const continuation=page.locator('#continue-draft')
      const copyRevision=page.locator('button[data-prompt=continue-draft]')
      const preview=await continuation.textContent()
      const [request,...url]=preview.split('\n')
      assert.match(request,zh?/缺早期版本.*缺口.*全文.*收件人.*先别发/:/earlier versions are missing.*gaps.*full revision.*recipients.*Don’t post/)
      assert.deepEqual(url,['https://peerfinch.com/draft-continue.md'])
      assert.equal(await continuation.locator('a').getAttribute('href'),url[0])
      assert.equal(await copyRevision.isVisible(),mode!=='none')
      assert(await continuation.isVisible())
      if(mode!=='none'){
        await copyRevision.press('Enter')
        await page.waitForFunction(()=>document.querySelector('#continue-status').textContent)
        assert.equal(await page.locator('#sent-status').textContent(),'')
        if(mode==='copy') assert.equal(await page.evaluate(()=>window.copied),preview)
        else assert.equal(await page.evaluate(()=>getSelection().toString().trim()),preview)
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
