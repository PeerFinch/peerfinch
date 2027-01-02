// Check both public routes without contacting the production website or a real clipboard.
import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import { chromium } from 'playwright-core'
import { chrome } from './fixture.mjs'

const root = new URL('https://peerfinch.test/')
const paths = ['/guide/delegate/','/zh/delegate/']
const files = new Set([...paths,'/guide/two-reviewers/review.css','/guide/two-reviewers/review.mjs','/finch.svg'])
const guides = {
  assign:'private-tasks',receipt:'task-receipt','leaving-soon':'task-receipt',
  receipts:'task-receipts','wake-receiver':'reconnect','save-draft':'private-draft','find-draft':'private-draft',
}
assert.match(readFileSync('public/task-receipts.md','utf8'),/--receipts\b/)
const csp = readFileSync('public/_headers','utf8').match(/Content-Security-Policy: (.+)/)[1]
const browser = await chromium.launch({ executablePath:chrome(),args:['--host-resolver-rules=MAP * ~NOTFOUND'] })
const issues = []
try {
  for(const js of [false,true]){
    const ctx = await browser.newContext({javaScriptEnabled:js,offline:true,serviceWorkers:'block',hasTouch:true})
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
        if(window.hold)await new Promise(resolve=>{window.finish=resolve})
        window.copied.push(value)
      }}})
    })
    for(const path of paths){
      const zh = path.startsWith('/zh/')
      const url = new URL(path,root)
      const morning = zh ? '昨天我在这个对话里私下派的任务，哪些还要我跟？只列进展，别发消息。'
        : 'Which of the private tasks I assigned in this chat yesterday need my attention? Show progress only. Don’t send messages.'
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
        assert.equal(await page.locator('button:visible').count(),js?4:0,info)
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
        for(const [id,guideName] of Object.entries(guides)){
          const editor=id.endsWith('-draft')
          if(id==='receipts'){
            const entry=page.locator('.intro a[href="#morning"]')
            const section=page.locator('#morning')
            assert((await entry.boundingBox()).height>=44,info)
            if(width<=390)await entry.tap()
            else await entry.press('Enter')
            assert.equal(new URL(page.url()).hash,'#morning')
            assert(await section.evaluate(el=>el===document.activeElement))
            const action=section.locator('.draft:has(#receipts)').locator(js?'button':'[role=status]')
            const box=await action.boundingBox()
            assert(box.y>=0 && box.y+box.height<=height,info+' morning CTA')
            assert(await section.locator('#receipts').evaluate(el=>getComputedStyle(el).userSelect==='all'))
            assert.equal(await section.locator('#receipts span').evaluate(el=>el.getClientRects().length),1,info+' morning URL')
            const help=await section.innerText()
            assert.match(help,zh?/需要处理.*交稿待验.*等待.*已结束.*不代表已读/:/Needs attention.*Ready for review.*Waiting.*Closed.*read it/)
            assert.match(help,zh?/时区.*原派单时间.*今天收到/:/original send time.*time zone.*received today/)
            assert.match(help,zh?/v0\.61\+.*本机已收到.*关机.*不开接收程序.*不重发.*不读成果正文/
              :/v0\.61\+.*received on this device.*queued after a shutdown.*won’t start the receiver.*resend messages.*read the submitted work/)
            if(js){
              assert(box.height>=44)
              await page.keyboard.press('Tab')
              assert(await action.evaluate(el=>el.matches(':focus-visible')))
            }else assert.match(await action.innerText(),/选中上面两行|Select both lines/)
          }
          if(id==='wake-receiver'){
            const details=page.locator('#wake-both')
            assert.equal(await details.locator('.prompt').isVisible(),false)
            await details.locator('summary').press('Enter')
            const text=await details.innerText()
            assert.match(text,zh?/两台设备各自的原对话.*同一账号.*无需互加好友/:/original chat on each computer.*your own account/)
            assert.match(text,zh?/两端同时在线.*账号恢复连接.*原派单对话.*空列表/:/online together.*account reconnects.*assigning chat.*empty list/)
          }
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
          assert.equal(lines[1],'https://peerfinch.com/'+guideName+'.md')
          if(id==='assign') {
            assert.match(lines[0],/confirm the recipient and brief|确认发给谁、发什么/)
            assert.match(lines[0],/No publishing|别代发/)
            assert.match(await page.locator('.plan-tip').innerText(),/which version|以哪版为准/)
            assert.equal(await page.locator('.limits a[href$="#next"]').count(),1)
          }
          else if(id==='receipts'){
            assert.equal(lines[0],morning)
            if(!js){
              await prompt.click()
              assert.equal(await page.evaluate(()=>getSelection().toString()),text)
            }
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
          if(id==='wake-receiver'){
            assert.match(lines[0],zh?/核对原身份.*先问我.*恢复后台接收.*别重发/:/original identity.*ask before.*background receiving.*Don’t resend/)
            if(!js){
              await prompt.click()
              assert.equal(await page.evaluate(()=>getSelection().toString()),text)
            }
          }
          if(!js)continue
          const button=page.locator('button[aria-describedby="'+id+'"]')
          if(id==='wake-receiver')await page.evaluate(()=>{window.hold=true})
          if(id==='receipts'){
            if(width<=390)await button.tap()
            else await page.keyboard.press('Enter')
          }else await button.click()
          if(id==='wake-receiver'){
            // A user can select other text while a clipboard request is pending.
            const other=page.locator('#leaving-soon')
            await other.click()
            await page.evaluate(()=>{window.hold=false; window.finish()})
            assert.equal(await page.evaluate(()=>getSelection().toString()),await other.innerText(),info)
          }
          assert.equal(await page.evaluate(()=>window.copied.at(-1)),text)
          assert.match(await page.locator('.draft:has(#'+id+') [role=status]').innerText(),/已复制|Copied/)
          if(id==='receipts')assert.equal(await page.evaluate(()=>getSelection().toString()),'',info+' stale fallback')
          // Chrome can drop the Space click if the tap's :active state ends during the keypress.
          if(id==='receipts' && width<=390)await page.locator('button[aria-describedby=receipts]:not(:active)').waitFor()
          await page.evaluate(()=>{window.deny=true})
          if(id==='receipts')await button.press('Space')
          else await button.click()
          assert.equal(await page.evaluate(()=>window.getSelection().toString()),text)
          if(id==='receipts')assert.match(await page.locator('.draft:has(#receipts) [role=status]').innerText(),/手动复制|by hand/)
          await page.evaluate(()=>{window.deny=false})
        }
        for(const summary of await page.locator('summary').all()) await summary.press('Enter')
        assert.match(await page.locator('#morning .limits details').innerText(),zh?/已绑定.*私聊任务.*授权.*仍可验证.*查不到记录，不代表没派过/
          :/private tasks.*linked chat.*authorized.*still be verifiable.*empty list doesn’t mean/)
        const detail=await page.locator('.notes').innerText()
        assert.match(detail,/both receivers are online together|双方再次同时在线/)
        assert.match(detail,/a past start|报过开工/)
        assert.match(detail,/no other update is pending|没有其他回报在排队/)
        assert.match(detail,/separately|分开送达/)
        await check()
        if(js){
          assert.equal(await page.evaluate(()=>window.copied.length),Object.keys(guides).length)
          assert.deepEqual(await page.evaluate(()=>[localStorage.length,sessionStorage.length]),[0,0])
        }
        if(width===320 || width===1366){
          await page.goto('about:blank')
          await page.goto(url.href+'#morning')
          assert(await page.locator('#morning').evaluate(el=>el===document.activeElement))
          assert.match(await page.locator('#morning .draft-hint').innerText(),zh?/少列跨设备任务/:/Entire cross-device tasks may be missing/);
          const direct=await page.locator(js?'button[aria-describedby=receipts]':'.draft:has(#receipts) [role=status]').boundingBox()
          assert(direct.y>=0 && direct.y+direct.height<=height,info+' direct morning CTA')
          assert.equal(await page.locator('#receipts').innerText(),morning+'\nhttps://peerfinch.com/task-receipts.md')
        }
      }
    }
    await ctx.close()
  }
  assert.deepEqual(issues,[])
  console.log('PASS Yesterday’s private assignments in both languages, including direct links, touch, keyboard, clipboard denial and manual copy.')
  console.log('PASS Editor saves a local draft and picks it up by sender without a task ID, both languages at six widths.')
  console.log('PASS Private handoff, original receipt and shutdown check in English and Chinese at six widths with and without JavaScript.')
} finally {await browser.close()}
