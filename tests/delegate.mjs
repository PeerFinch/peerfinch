// Check both public routes without contacting the production website or a real clipboard.
import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import { chromium } from 'playwright-core'
import { chrome } from './fixture.mjs'

const root = new URL('https://peerfinch.test/')
const paths = ['/guide/delegate/','/zh/delegate/']
const files = new Set([...paths,'/guide/two-reviewers/review.css','/guide/two-reviewers/review.mjs','/finch.svg'])
const csp = readFileSync('public/_headers','utf8').match(/Content-Security-Policy: (.+)/)[1]
const browser = await chromium.launch({ executablePath:chrome() })
const issues = []
try {
  for(const js of [false,true]){
    const ctx = await browser.newContext({javaScriptEnabled:js,offline:true,serviceWorkers:'block'})
    await ctx.route('**/*', route=>{
      const u = new URL(route.request().url())
      if(u.origin!==root.origin || u.search || !files.has(u.pathname) || route.request().method()!=='GET'){
        issues.push('request outside fixture '+u.pathname)
        return route.abort()
      }
      return route.fulfill({
        headers:{'Content-Security-Policy':csp},
        path:'public'+u.pathname+(u.pathname.endsWith('/')?'index.html':''),
        contentType:u.pathname.endsWith('.mjs')?'application/javascript':undefined
      })
    })
    const page = await ctx.newPage()
    page.on('pageerror',e=>issues.push(e.message))
    page.setDefaultTimeout(5500)
    await page.addInitScript(()=>{
      window.copied = []
      Object.defineProperty(navigator,'clipboard',{value:{async writeText(value){
        if(window.deny) throw Error('Denied')
        window.copied.push(value)
      }}})
    })
    for(const path of paths){
      const zh = path.startsWith('/zh/')
      const url = new URL(path,root)
      const built = readFileSync('public/'+(zh?'zh/':'')+'index.html','utf8')
      assert.match(built,new RegExp('id="job-link"[^>]*href="'+path+'"'))
      assert(readFileSync(zh?'README.zh-CN.md':'README.md','utf8').includes('https://peerfinch.com'+path))
      assert(readFileSync('public/sitemap.xml','utf8').includes('https://peerfinch.com'+path))
      for(const [width,height] of [[320,568],[390,844],[768,1024],[850,760],[1024,660],[1366,768]]){
        const info = [path,width,js].join(' ')
        await page.setViewportSize({width,height})
        await page.goto(url.href)
        assert.equal(await page.locator('link[rel=canonical]').getAttribute('href'),url.href.replace('.test','.com'))
        assert.equal(await page.locator('nav [hreflang]').getAttribute('href'),paths[zh?0:1])
        assert.equal(await page.locator('nav a').first().getAttribute('href'),zh?'/?lang=zh#devices':'/#devices')
        assert.equal(await page.locator('.limits a[href$="#notice"]').getAttribute('href'),(zh?'/zh/':'/guide/')+'chat-to-chat/#notice')
        assert.equal(await page.locator('button:visible').count(),js?3:0,info)
        assert(await page.locator('#plan').isChecked(),info)
        const first=await page.locator(js?'.plan button':'.plan [role=status]').boundingBox()
        assert(first.y>=0 && first.y+first.height<=height,info+' CTA bottom '+(first.y+first.height))
        assert.equal(await page.locator('.next h2').count(),3)
        const check=async()=>assert.ok(await page.evaluate(()=>innerWidth===document.documentElement.scrollWidth &&
          [...document.querySelectorAll('a,label,button,.prompt')].every(el=>{
            const r=el.getBoundingClientRect()
            return !r.width || r.x>=0 && r.right<=innerWidth && el.scrollWidth<=el.clientWidth+1
          })),info+' page width')
        assert.equal(await page.locator('a[href="#editor"]').count(),1)
        const guide = readFileSync('public/private-draft.md','utf8')
        assert(Buffer.byteLength(guide.replaceAll('\n','\r\n'))<=4096)
        assert(guide.includes('P as SELF task --draft list --approved'))
        assert(guide.includes('save --approved')&&guide.includes('open --approved'))
        for(const id of ['assign','receipt','leaving-soon','save-draft','find-draft']){
          const editor=id.endsWith('-draft')
          if(id==='save-draft'){
            await page.locator('a[href="#editor"]').click()
            assert(page.url().endsWith('#editor'))
            assert(await page.locator('#keep').isChecked())
            assert.equal(await page.locator('#find-draft').isVisible(),false)
            const hint=await page.locator('#editor .draft-hint:visible').innerText()
            assert.match(hint,/7 (天|days)/)
            assert.match(hint,/明文|Plaintext/)
            const box=await page.locator(js?'#editor .keep button':'#editor .keep [role=status]').boundingBox()
            assert(box.y>=0 && box.y+box.height<=height,info+' draft CTA bottom '+(box.y+box.height))
          }
          if(id==='find-draft'){
            await page.locator('#keep').focus()
            await page.keyboard.press('ArrowRight')
            assert(await page.locator('#find').isChecked(),info)
            assert.equal(await page.locator('#save-draft').isVisible(),false)
            assert.match(await page.locator('#editor .draft-hint:visible').innerText(),/模型|model/)
            assert(await page.locator('#release').isChecked())
          }
          if(id==='receipt'){
            await page.locator('#plan').focus()
            await page.keyboard.press('ArrowRight')
            assert.ok(await page.locator('#release').isChecked(),info)
            assert.equal(await page.locator('#assign').isVisible(),false)
            assert.equal(await page.locator('.plan-tip').isVisible(),false)
          }
          await check()
          const prompt=page.locator('#'+id)
          assert(await prompt.isVisible(),info)
          const text=await prompt.innerText()
          const lines=text.split('\n')
          assert.equal(lines.length,2)
          assert.equal(lines[1],'https://peerfinch.com/'+(editor?'private-draft':id==='assign'?'private-tasks':'task-receipt')+'.md')
          if(id==='assign') {
            assert.match(lines[0],/confirm the recipient and brief|确认发给谁、发什么/)
            assert.match(lines[0],/No publishing|别代发/)
            assert.match(await page.locator('.plan-tip').innerText(),/which version|以哪版为准/)
            assert.equal(await page.locator('.limits a[href$="#next"]').count(),1)
          }
          else if(editor){
            assert.match(lines[0],/别发送|Don’t send/)
            if(id==='find-draft')assert.match(lines[0],/让我选|let me choose/)
            else assert.match(lines[0],/本机|this device/)
          }
          else assert.match(lines[0],/别重发|Don’t resend|Do not resend/)
          if(id==='leaving-soon'){
            assert.match(lines[0],/30 (seconds|秒)/)
            assert.match(lines[0],/start report|开工回执/)
          }
          if(!js)continue
          const button=page.locator('button[aria-describedby="'+id+'"]')
          await button.click()
          assert.equal(await page.evaluate(()=>window.copied.at(-1)),text)
          assert.match(await page.locator('.draft:has(#'+id+') [role=status]').innerText(),/已复制|Copied/)
          await page.evaluate(()=>{window.deny=true})
          await button.click()
          assert.equal(await page.evaluate(()=>window.getSelection().toString()),text)
          await page.evaluate(()=>{window.deny=false})
        }
        for(const summary of await page.locator('summary').all()) await summary.press('Enter')
        const detail=await page.locator('.notes').innerText()
        assert.match(detail,/both receivers are online together|双方再次同时在线/)
        assert.match(detail,/a past start|报过开工/)
        assert.match(detail,/no other update is pending|没有其他回报在排队/)
        assert.match(detail,/separately|分开送达/)
        await check()
        if(js){
          assert.equal(await page.evaluate(()=>window.copied.length),5)
          assert.deepEqual(await page.evaluate(()=>[localStorage.length,sessionStorage.length]),[0,0])
        }
      }
    }
    await ctx.close()
  }
  assert.deepEqual(issues,[])
  console.log('PASS Editor saves a local draft and picks it up by sender without a task ID, both languages at six widths.')
  console.log('PASS Private handoff, original receipt and shutdown check in English and Chinese at six widths with and without JavaScript.')
} finally {await browser.close()}
