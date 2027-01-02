import assert from 'node:assert/strict'
import { readFileSync, existsSync } from 'node:fs'
import { chromium } from 'playwright-core'

const root = new URL('https://peerfinch.test')
const headers = readFileSync('public/_headers','utf8')
const csp = headers.match(/Content-Security-Policy: (.+)/)[1]
const files = ['/guide/check-before-commit/', '/zh/check-before-commit/', '/guide/two-reviewers/review.css',
  '/guide/two-reviewers/review.mjs', '/guide/check-before-commit/compare.css','/finch.svg']
const executablePath = process.env.CHROME_PATH || [
  '/usr/bin/google-chrome','/usr/bin/chromium','/Applications/Google Chrome.app/Contents/MacOS/Google Chrome'
].find(existsSync)
const browser = await chromium.launch({ executablePath, args:['--disable-background-networking'] })
const errors = []
const viewports = [[320,568],[390,844],[768,1024],[850,800],[1024,600],[1366,768]]

try {
  for (const javaScriptEnabled of [true,false]) {
    const ctx = await browser.newContext({javaScriptEnabled, offline:true, serviceWorkers:'block'})
    await ctx.route('**/*',route=>{
      const req = route.request()
      const url = new URL(req.url())
      const path = url.pathname
      if (req.method() !== 'GET' || url.origin !== root.origin || url.search || !files.includes(path)) {
        errors.push('unexpected request for ' + path)
        return route.abort()
      }
      return route.fulfill({
        headers:{'content-security-policy':csp},
        body:readFileSync('public' + path + (path.endsWith('/') ? 'index.html' : '')),
        contentType:path.endsWith('/') ? 'text/html; charset=utf-8' : path.endsWith('.mjs')
          ? 'application/javascript' : path.endsWith('.css') ? 'text/css' : 'image/svg+xml'
      })
    })
    const page = await ctx.newPage()
    page.on('pageerror', e=>errors.push(e.message))
    page.setDefaultTimeout(4500)
    await page.addInitScript(()=>{
      window.copies = []
      Object.defineProperty(navigator,'clipboard',{value:{writeText:async line=>{
        if(window.deny) throw Error('No clipboard')
        if(window.wait) await new Promise(finish=>{ window.done = finish })
        window.copies.push(line)
      }}})
    })

    for (const path of files.slice(0,2)) {
      const zh = path.startsWith('/zh/')
      const href = new URL(path,root).href
      for(const [width,height] of viewports){
        const info = [path,width,height,javaScriptEnabled].join(' ')
        await page.setViewportSize({width,height})
        await page.goto(href)
        const bound = async()=>assert.ok(await page.evaluate(()=>
          document.documentElement.scrollWidth === innerWidth &&
          [...document.querySelectorAll('button, label, .slip, .prompt')].every(node=>{
            const r=node.getBoundingClientRect()
            return !r.width || (r.x>=0 && r.right<=innerWidth && node.scrollWidth<=node.clientWidth+1)
          })
        ),info+' width')
        await bound()
        assert.equal(await page.locator('link[rel="canonical"]').getAttribute('href'), href.replace('.test','.com'))
        assert.equal(await page.locator('nav [hreflang]').getAttribute('href'),files[zh?0:1])
        assert.match(await page.locator('.limits').innerText(), /v0\.54\+/)
        const note = page.locator('.limits a[href$="#local"]')
        assert.equal(await note.getAttribute('href'), (zh ? '/zh/' : '/guide/') + 'resume-project/#local')
        assert.match(await note.innerText(), zh ? /明天.*对话.*复测.*一个问题/ : /Retest tomorrow.*one bug.*new chat/)
        const link = await note.boundingBox()
        assert.ok(link.height >= 44 && link.x >= 0 && link.x + link.width <= width &&
          link.y + link.height <= (await page.locator('a[href="#remember"]').boundingBox()).y, info+' handoff link')
        assert.equal(await page.locator('button:visible').count(),javaScriptEnabled?2:0,info)
        const first = await page.locator(javaScriptEnabled?'.plan button':'.plan [role=status]').boundingBox()
        assert.ok(first.y>=0 && first.y+first.height<=height,info+' initial action at '+(first.y+first.height))
        assert.ok(await page.locator('#fixed').isChecked())
        assert.ok(await page.locator('#plan').isChecked())
        const preview = page.locator('.receipt:visible')
        assert.deepEqual(await preview.locator('.code').allInnerTexts(), ['T-03','T-02'])
        assert.match(await preview.innerText(),/3\/3[\s\S]*2\/3/)
        await page.locator('label[for=staged]').click()
        assert.deepEqual(await preview.locator('.code').allInnerTexts(), ['T-03','T-03'])
        assert.equal((await preview.innerText()).match(/3\/3/g)?.length,2)
        await bound()
        await page.locator('label[for=fixed]').click()

        for (const [id,name] of [['disk','before-commit'],['compare-staged','check-fix'],['track','test-record']]) {
          if (id === 'compare-staged') {
            await page.locator('#plan').focus()
            await page.keyboard.press('ArrowRight')
            assert.ok(await page.locator('#release').isChecked())
            assert.equal(await page.locator('#disk').isVisible(),false)
          }
          if (id === 'track') await page.locator('a[href="#remember"]').click()
          const prompt = page.locator('#'+id)
          assert.ok(await prompt.isVisible(),info+' '+id)
          const text = await prompt.innerText()
          const lines = text.split('\n')
          assert.equal(lines.length,2)
          assert.equal(lines[1],'https://peerfinch.com/'+name+'.md')
          assert.doesNotMatch(lines[0],/https?:|PFO|PFP-|T-03|handler\.py|<|>/)
          assert.match(lines[0], /confirm|let me pick|确认|先让我/i)
          if(id === 'compare-staged') assert.match(lines[0], /record.*index.*disk|记录.*暂存区.*磁盘/)
          if(id === 'track') assert.match(lines[0], /wait for approval|等我同意/)
          await bound()
          if(!javaScriptEnabled) continue
          const button = page.locator('button[aria-describedby="'+id+'"]')
          await button.click()
          assert.equal(await page.evaluate(()=>window.copies.at(-1)), text)
          const msg = page.locator('.draft:has(#'+id+') [role=status]')
          assert.match(await msg.innerText(), /已复制|Copied/)
          await page.evaluate(()=>{window.deny=true})
          await button.click()
          assert.match(await msg.innerText(),/手动|by hand/)
          assert.equal(await page.evaluate(()=>window.getSelection().toString()),text)
          await page.evaluate(()=>{window.deny=false})
        }

        await page.locator('details summary').press('Enter')
        const help = await page.locator('details').innerText()
        assert.match(help,/8 MiB.*128 KiB/s)
        assert.match(help,/handler\.py.*original files|handler\.py.*全部文件/s)
        assert.match(help,/line endings.*CRLF.*LF|换行符.*CRLF.*LF/i)
        await bound()
        if (javaScriptEnabled) {
          assert.equal(await page.evaluate(()=>window.copies.length),3)
          assert.deepEqual(await page.evaluate(()=>[localStorage.length,sessionStorage.length]),[0,0])
          await page.evaluate(()=>{window.wait=true})
          await page.locator('.release button').click()
          await page.waitForFunction(()=>typeof window.done==='function')
          await page.locator('label[for=plan]').click()
          await page.evaluate(()=>window.done())
          await page.waitForFunction(()=>window.copies.length===4)
          assert.deepEqual(await page.locator('[role=status]').allInnerTexts(),['','',''])
        }
      }
    }
    await ctx.close()
  }
  assert.deepEqual(errors,[])
  console.log('PASS Before committing: two languages, six widths, with and without scripts, three precise copy actions and both snapshots.')
} finally {await browser.close()}
