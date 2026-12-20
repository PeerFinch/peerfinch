import {chromium} from 'playwright-core';
import assert from 'node:assert/strict';
import {pilot,chrome} from './fixture.mjs';
import {readFileSync} from 'node:fs';
import {randomUUID} from 'node:crypto';

const {url,pass,close}=await pilot({repository:'test-fixture/finch'});
let browser;
const failures=[];
try {
  browser=await chromium.launch({executablePath:chrome(),headless:true});
  const page=async()=>{
    const p=await browser.newPage({locale:'zh-CN'});
    p.setDefaultTimeout(24000);
    p.on('pageerror',err=>failures.push(err.message));
    p.on('websocket',ws=>{
      ws.on('framesent',({payload})=>{
        const msg=JSON.parse(payload);
        if(!['answer','offer'].includes(msg.type)||Object.keys(msg).length!==2||!msg.sdp) failures.push('Unexpected signaling field');
      });
    });
    return p;
  };
  const start=async(mode)=>{
    const p=await page();
    await p.goto(url+'/lab/?lang=zh');
    assert(await p.locator('#star').isHidden());
    await p.locator('#access').fill(pass);
    await p.locator('#mode').selectOption(mode);
    await p.locator('#create').click();
    await p.locator('#invite').waitFor();
    return [p,await p.locator('#link').inputValue()];
  };
  async function guest(link) {
    const p=await page();
    await p.goto(link);
    assert(!p.url().includes('#'));
    await p.locator('#accept').click();
    return p;
  }
  const auth=await fetch(url+'/api/rooms',{method:'POST',headers:{Origin:url,'X-Route':'direct'}});
  assert.equal(auth.status,403);
  const forbidden=await fetch(url+'/api/rooms',{method:'POST',headers:{Origin:'https://example.com',Authorization:'Bearer '+pass,'X-Route':'auto'}});
  assert.equal(forbidden.status,403);
  const noUpload=await fetch(url+'/api/rooms',{method:'POST',headers:{Origin:url,Authorization:'Bearer '+pass,'X-Route':'auto'},body:'not-file-storage'});
  assert.equal(noUpload.status,403);
  console.log('✓ No access without pilot code, correct origin and empty request body');
  for(const mode of ['direct','relay','auto']){
    const [a,link]=await start(mode);
    assert(link.startsWith(url+'/lab/?lang=zh#')&&!link.includes(pass));
    const b=await guest(link);
    await a.locator('#facts:not([hidden]), #err:not([hidden])').first().waitFor();
    assert.equal(await a.locator('#err').innerText(),'');
    await b.locator('#facts').waitFor();
    assert.equal(await a.locator('#star').getAttribute('href'),'https://github.com/test-fixture/finch');
    assert(await a.locator('#star').isVisible());
    assert.match(await a.locator('#star').getAttribute('rel'),/noreferrer/);
    const kind=await a.locator('#route').textContent();
    if (mode==='direct') assert.equal(kind,'直连');
    if (mode==='relay') assert.equal(kind,'TURN 中继');
    const [download]=await Promise.all([a.waitForEvent('download'),a.locator('#save').click()]);
    const report=JSON.parse(readFileSync(await download.path(),'utf-8'));
    assert.deepEqual(Object.keys(report).sort(),['connectMs','elapsedMs','format','mbps','mode','region','route','size','verified']);
    assert(report.verified && report.size===1048576 && report.mbps>0 && report.mode===mode);
    const reused=await guest(link);
    await reused.locator('#err').waitFor();
    console.log('✓',mode,'→',report.route,report.size,'bytes verified, ACK, replay refused');
    await Promise.all([a.close(),b.close(),reused.close()]);
  }
  const [sender,link]=await start('direct');
  await sender.close();
  const late=await guest(link);
  await late.locator('#err').waitFor();
  await late.close();
  const bad=await guest(url+'/lab/?lang=zh#'+'0'.repeat(64)+'.'+randomUUID());
  await bad.locator('#err').waitFor();
  await bad.close();
  console.log('✓ Sender left before join / invalid room');
  assert.deepEqual(failures,[]);
} finally {
  await browser?.close();await close();
}
