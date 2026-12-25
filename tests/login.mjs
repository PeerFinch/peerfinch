// Exercise the real account Worker, browser UI, session cookies and durable
// objects. Replace the three upstreams only inside this isolated test entry.
// Nothing in the public Worker accepts a testing origin, code or signing key.
import assert from 'node:assert/strict';
import { once } from 'node:events';
import { readFileSync, writeFileSync } from 'node:fs';
import { createHash, randomUUID } from 'node:crypto';
import { createServer } from 'node:net';
import { buildSync } from 'esbuild';
import { Miniflare, Response, convertV4MiniflareOptions } from 'miniflare';
import { generateKeyPair, exportJWK, SignJWT } from 'jose';
import { chromium } from 'playwright-core';
import { chrome } from './fixture.mjs';

const server = createServer();
server.listen(0, '127.0.0.1');
await once(server, 'listening');
const port = server.address().port;
await new Promise((resolve) => server.close(resolve));
const origin = 'http://localhost:' + port;
const google = { id: '123456789-test.apps.googleusercontent.com', secret: randomUUID() };
const guard = { site: randomUUID(), secret: randomUUID() };
const { privateKey, publicKey } = await generateKeyPair('RS256');
const jwk = { ...(await exportJWK(publicKey)), alg: 'RS256', kid: 'login-test' };
const requests = new Map(),
  mail = new Map(),
  faults = [];
let bypassed = 0,
  issued = 0;
const entry = `
  import worker,{CloudAccount} from './worker/index.mjs';
  export {CloudAccount};
  export default {
    fetch(request,env) {
      return worker.fetch(request,{...env,
        LOGIN_EMAIL:{async send(data){
          const reply=await fetch('https://mail.invalid/',{method:'POST',body:JSON.stringify(data)});
          if(!reply.ok)throw Error();
          return reply.json();
        }},
        ASSETS:{fetch(req){
          const url=new URL(req.url);
          return fetch('https://assets.invalid'+url.pathname);
        }}
      });
    }
  };
`;
const script = buildSync({
  stdin: { contents: entry, resolveDir: process.cwd() },
  platform: 'browser',
  format: 'esm',
  bundle: true,
  write: false,
}).outputFiles[0].text;
const mf = new Miniflare(
  convertV4MiniflareOptions({
    host: '127.0.0.1',
    port,
    cf: false,
    compatibilityDate: '2026-12-01',
    bindings: {
      ACCOUNT_ORIGIN: origin,
      GOOGLE_OAUTH: JSON.stringify(google),
      LOGIN_CHECK: JSON.stringify(guard),
    },
    durableObjects: { ACCOUNTS: { className: 'CloudAccount', useSQLite: true } },
    modules: [{ type: 'ESModule', path: 'index.mjs', contents: script }],
    outboundService: async (req) => {
      try {
        const url = new URL(req.url);
        if (url.hostname === 'assets.invalid') {
          assert(!url.search);
          const path = url.pathname === '/account/' ? '/account/index.html' : url.pathname;
          assert(/^\/(?:account\/)?[a-z.-]+\.(?:html|css|svg|mjs)$/.test(path));
          const type = {
            html: 'text/html',
            mjs: 'text/javascript',
            css: 'text/css',
            svg: 'image/svg+xml',
          }[path.split('.').pop()];
          return new Response(readFileSync('public' + path), {
            headers: { 'content-type': type + '; charset=utf-8' },
          });
        }
        if (req.url === 'https://mail.invalid/') {
          const body = await req.json();
          assert.equal(body.from.email, 'code@login.peerfinch.com');
          assert.equal(typeof body.to, 'string');
          assert.match(body.to, /@(?:gmail\.com|example\.com|example\.org)$/);
          assert(!body.subject.match(/[0-9]{6}/));
          const code = body.text.match(/\d{6}/)[0];
          if (body.to === 'failure@example.com') return new Response(null, { status: 503 });
          mail.set(body.to, code);
          return Response.json({ messageId: randomUUID() });
        }
        if (req.url === 'https://challenges.cloudflare.com/turnstile/v0/siteverify') {
          const form = new URLSearchParams(await req.text());
          assert.equal(form.get('secret'), guard.secret);
          const ok = form.get('response') === 'verified';
          return Response.json({ success: ok, hostname: 'localhost', action: 'peerfinch_email' });
        }
        if (req.url === 'https://www.googleapis.com/oauth2/v3/certs')
          return Response.json({ keys: [jwk] });
        if (req.url === 'https://oauth2.googleapis.com/token') {
          const form = new URLSearchParams(await req.text());
          const step = requests.get(form.get('code'));
          if (!step) return Response.json({ error: 'denied' }, { status: 400 });
          requests.delete(form.get('code'));
          assert.equal(form.get('redirect_uri'), origin + '/account/');
          assert.equal(form.get('client_id'), google.id);
          assert.equal(form.get('client_secret'), google.secret);
          assert.equal(
            createHash('sha256').update(form.get('code_verifier')).digest('base64url'),
            step.challenge,
          );
          const now = Math.floor(Date.now() / 1000);
          const token = await new SignJWT({
            iss: 'https://accounts.google.com',
            aud: google.id,
            azp: google.id,
            iat: now,
            exp: now + 600,
            nonce: step.nonce,
            sub: '111',
            email: 'alice@gmail.com',
            email_verified: true,
            ...step.claims,
          })
            .setProtectedHeader({ alg: 'RS256', kid: jwk.kid })
            .sign(privateKey);
          return Response.json({ id_token: token, access_token: randomUUID() });
        }
        bypassed++;
        throw Error('Unexpected provider request');
      } catch (error) {
        faults.push(error);
        return Response.json({ error: 'unexpected' }, { status: 500 });
      }
    },
  }),
);
await mf.ready;

function client() {
  const jar = new Map();
  const call = async (op, body = {}, expected = 200, headers = {}) => {
    const r = await fetch(origin + '/api/account/' + op, {
      method: 'POST',
      headers: {
        'content-type': 'application/json',
        ...(op.startsWith('device/')
          ? {}
          : { origin, cookie: [...jar].map((kv) => kv.join('=')).join('; ') }),
        ...headers,
      },
      body: JSON.stringify(body),
    });
    const answer = await r.json();
    assert.equal(r.status, expected, op + ' ' + (answer.error || '') + ' (' + r.status + ')');
    assert.match(r.headers.get('cache-control'), /no-store/);
    for (const field of r.headers.getSetCookie()) {
      assert.match(field, /SameSite=Strict; HttpOnly/);
      const [k, v] = field.split(';')[0].split('=');
      if (v) jar.set(k, v);
      else jar.delete(k);
    }
    return answer;
  };
  call.email = (email, action = 'login', status = 200) =>
    call('login/email', { email, lang: 'zh', action, check: 'verified' }, status);
  call.check = (email, code = mail.get(email), status = 200) =>
    call('login/verify', { email, code }, status);
  call.google = async (claims, action = 'login', status = 200) => {
    const reply = await call('login/google', { action, lang: 'en' });
    return call('login/finish', authorization(reply.url, claims), status);
  };
  return call;
}
function authorization(url, claims = {}) {
  const target = new URL(url);
  assert.equal(target.origin, 'https://accounts.google.com');
  const q = target.searchParams;
  assert.equal(q.get('scope'), 'openid email');
  assert.equal(q.get('code_challenge_method'), 'S256');
  assert.equal(q.get('redirect_uri'), origin + '/account/');
  assert.equal(q.get('client_id'), google.id);
  const code = randomUUID();
  requests.set(code, { nonce: q.get('nonce'), challenge: q.get('code_challenge'), claims });
  return { code, state: q.get('state') };
}
async function endpoints() {
  const a = client(),
    b = client(),
    old = client();
  assert.deepEqual(await a('login/options'), { google: true, site: guard.site });
  await a('login/options', {}, 403, { origin: 'https://wrong.invalid' });
  await a(
    'login/email',
    { email: 'alex@example.com', lang: 'en', action: 'login', check: 'bad' },
    403,
  );
  await a.email('alex@example.com', 'add', 401);
  await a.email('a@example.com\nBcc: sam@example.com', 'login', 400);
  assert.equal(mail.size, 0);
  await a.email('failure@example.com', 'login', 503);
  const addr = 'alice@gmail.com';
  assert.equal((await a.email(' Alice@Gmail.com ')).verify, addr);
  await b.email('al.ice+other@gmail.com', 'login', 429);
  assert.equal((await b.check(addr, mail.get(addr), 410)).error, 'code_expired');
  const first = await a.check(addr);
  assert.equal(first.email, addr);
  assert(!first.google);
  await a.check(addr, mail.get(addr), 410);
  await a('login/remove', {}, 409);
  await a('logout');
  const viaGoogle = await b.google({});
  assert.equal(viaGoogle.uid, first.uid);
  assert(viaGoogle.google);
  assert.equal((await a.google({})).uid, first.uid);
  const stale = client();
  const start = await stale('login/google', { action: 'login', lang: 'zh' });
  const callback = authorization(start.url);
  await old('login/finish', callback, 410);
  await stale('login/finish', { ...callback, state: '0'.repeat(64) }, 410);
  assert.equal((await stale('login/finish', callback)).uid, first.uid);
  await stale('login/finish', callback, 410);
  for (const bad of [
    { aud: 'unrelated' },
    { azp: 'other' },
    { email_verified: false },
    { iss: 'http://wrong.invalid' },
    { nonce: 'a'.repeat(64) },
    { exp: 1 },
    { iat: 1 },
  ])
    await client().google(bad, 'login', 401);
  await client().google({ sub: '222' }, 'login', 409);
  await client().google({ email: 'renamed@gmail.com' }, 'login', 409);
  const pending = client();
  const thirdParty = await pending.google({ email: 'please-check@example.org', sub: '555' });
  await pending('view', {}, 401);
  const verified = await pending.check(thirdParty.verify);
  assert(verified.google);
  const oldInfo = await old('key/create');
  const link = await client()('device/start', { label: 'Study' });
  await old('pair/approve', { code: link.code });
  await old.email('legacy@example.com', 'add');
  const linked = await old.check('legacy@example.com');
  assert.equal(linked.uid, oldInfo.uid);
  assert.equal(linked.devices[0].label, 'Study');
  await old.google({}, 'add', 409);
  assert.equal((await old('view')).email, 'legacy@example.com');
  await old('login/remove');
  const joined = await old.google({ email: 'old@gmail.com', sub: '333' }, 'add');
  assert.equal(joined.uid, oldInfo.uid);
  await old('logout');
  const reset = await old.google({ email: 'old@gmail.com', sub: '333' });
  assert.equal(reset.uid, oldInfo.uid);
  await old('delete', { confirm: reset.uid });
  const fresh = await old.google({ email: 'old@gmail.com', sub: '333' });
  assert.notEqual(fresh.uid, reset.uid);
  assert.equal(fresh.devices.length, 0);
  const tries = client(),
    victim = 'mistake@example.com';
  await tries.email(victim);
  const wrong = mail.get(victim) === '999999' ? '000000' : '999999';
  for (let i = 0; i < 5; i++) await tries.check(victim, wrong, 401);
  await tries.check(victim, mail.get(victim), 410);
  await tries('view', {}, 401);
  const race = await Promise.all(
    Array.from({ length: 6 }, () => client().google({ email: 'race@gmail.com', sub: '999' })),
  );
  assert.equal(new Set(race.map((r) => r.uid)).size, 1);
  const different = await Promise.all(
    Array.from({ length: 30 }, (_, i) =>
      client().google({ email: 'new' + i + '@gmail.com', sub: 'other' + i }),
    ),
  );
  assert.equal(new Set(different.map((r) => r.uid)).size, different.length);
  console.log(
    '✓ One-use, browser-bound codes, Google OIDC, concurrent joins, legacy device retention and deletion',
  );
}
async function ui() {
  const browser = await chromium.launch({ executablePath: chrome(), args: ['--no-sandbox'] });
  try {
    const page = await browser.newPage({ viewport: { width: 1280, height: 840 } });
    page.setDefaultTimeout(8000);
    page.on('pageerror', (error) => faults.push(error));
    page.on('console', (m) => {
      if (
        m.type() === 'error' &&
        /content.security.policy|refused to (?:frame|load)/i.test(m.text())
      )
        faults.push(Error(m.text().slice(0, 150)));
    });
    await page.route('**/*', async (route) => {
      const url = new URL(route.request().url());
      if (url.origin === origin) return route.continue();
      if (url.hostname === 'challenges.cloudflare.com') {
        issued++;
        return route.fulfill({
          contentType: 'application/javascript',
          body: 'window.turnstile={render(node,o){if(o.action!=="peerfinch_email")throw Error();o.callback("verified");return 1},remove(){}};',
        });
      }
      if (url.hostname === 'accounts.google.com') {
        const auth = authorization(url, { sub: '678', email: 'browser@gmail.com' });
        return route.fulfill({
          contentType: 'text/html',
          body:
            '<script>location.replace("' +
            origin +
            '/account/?' +
            new URLSearchParams(auth) +
            '")</script>',
        });
      }
      bypassed++;
      return route.abort();
    });
    const capture = async (name) => {
      if (process.env.PEERFINCH_LOGIN_SCREENSHOTS)
        await page.screenshot({
          path: process.env.PEERFINCH_LOGIN_SCREENSHOTS + '/' + name + '.png',
          fullPage: true,
        });
    };
    const to = (user) => page.locator(user).waitFor({ state: 'visible' });
    await page.goto(origin + '/account/?lang=zh');
    await to('#login-google');
    await capture('sign-in-zh');
    assert.doesNotMatch(await page.locator('body').innerText(), /屏幕锁|私人密钥|通行密钥/);
    assert.equal(issued, 0);
    await page.setViewportSize({ width: 375, height: 780 });
    await page.click('#lang');
    await capture('sign-in-en-mobile');
    assert.equal(await page.evaluate(() => document.body.scrollWidth <= innerWidth), true);
    assert.doesNotMatch(await page.innerText('#app'), /screen lock|passkey|private key/i);
    await page.fill('#login-email', 'browser@gmail.com');
    await page.click('#send-code');
    await to('#login-code');
    await capture('sign-in-code');
    assert.equal(issued, 1);
    const code = mail.get('browser@gmail.com');
    await page.fill('#login-code', code === '999999' ? '111111' : '999999');
    await to('#status.error');
    await page.fill('#login-code', code);
    await to('#tab-security');
    await page.click('#tab-security');
    await to('#login-google');
    const id = await page.textContent('.hero .eyebrow');
    await page.click('#login-google');
    await to('#remove-login, #tab-security[aria-current]');
    await page.waitForFunction(() =>
      document.querySelector('#app')?.innerText.includes('Google linked'),
    );
    assert.equal(await page.textContent('.hero .eyebrow'), id);
    await page.click('#signout');
    await to('#login-google');
    // A desktop webview must hand off the original device link before
    // starting OAuth. Reproduce a remote tab with no route to Google.
    const device = await client()('device/start', { label: 'My laptop' });
    const embedded = await browser.newPage({
      viewport: { width: 375, height: 830 },
      userAgent: 'Mozilla/5.0 (Windows NT 10.0) Electron/45.6.1 Safari/537.36',
    });
    embedded.on('pageerror', (error) => faults.push(error));
    const requests = [];
    await embedded.route('**/*', async (route) => {
      const url = new URL(route.request().url());
      requests.push(url.href);
      if (url.origin === origin) return route.continue();
      if (url.hostname === 'challenges.cloudflare.com')
        return route.fulfill({contentType: 'application/javascript',
          body: 'window.turnstile={render(n,o){o.callback("verified");return 1},remove(){}};'});
      bypassed++;
      return route.abort();
    });
    await embedded.addInitScript(() => Object.defineProperty(navigator, 'clipboard', {
      value: {writeText: async (s) => { window.copied = s; }},
    }));
    const friendsURL = origin + '/account/?lang=zh#mail';
    await embedded.goto(friendsURL);
    await embedded.click('#copy-login-url');
    const friendsHandoff = await embedded.evaluate(() => window.copied);
    assert.equal(friendsHandoff, friendsURL);
    await page.goto(friendsHandoff);
    await page.click('#login-google');
    await to('#mail-peer');
    assert.equal(await page.innerText('#tab-mail'), '好友');
    assert.match(await page.textContent('.account-id .mail-id'), /^pf_[a-f0-9]{32}$/);
    assert.equal(await page.locator('#mail-enable,#mail-text').count(), 0);
    assert.equal(page.url(), friendsURL);
    assert.equal(await page.evaluate(() => sessionStorage.length), 0);
    await page.click('#signout');
    await to('#login-google');
    console.log('✓ Google returns to Friends with the full account ID and request form');
    const link = origin + '/account/?lang=zh#link=' + device.code;
    await embedded.goto(link + '&next=https%3A%2F%2Fexample.org');
    await embedded.click('#copy-login-url');
    const handoff = await embedded.evaluate(() => window.copied);
    assert.equal(handoff, link);
    assert.equal(await embedded.locator('#login-google').count(), 0);
    await embedded.click('#show-device-qr');
    await embedded.waitForSelector('.device-qr canvas');
    assert(!requests.some(url => url.includes(device.code) || url.includes('login/google')));
    assert(!(await embedded.evaluate(() => localStorage.length || sessionStorage.length)));
    assert(await embedded.evaluate(() => document.documentElement.scrollWidth <= innerWidth));
    if (process.env.PEERFINCH_LOGIN_SCREENSHOTS) {
      const dir = process.env.PEERFINCH_LOGIN_SCREENSHOTS;
      await embedded.screenshot({path: dir+'/device-mobile.png',fullPage:true});
      await embedded.locator('.device-qr canvas').screenshot({path:dir+'/device-qr.png'});
      writeFileSync(dir+'/qr-target',link);
      await embedded.setViewportSize({width: 960, height: 800});
      await embedded.screenshot({path:dir+'/device-orca.png',fullPage:true});
    }
    await embedded.click('#show-device-qr');
    assert.equal(await embedded.locator('.device-qr canvas').count(), 0);
    await embedded.fill('#login-email', 'embedded@example.org');
    await embedded.click('#send-code');
    await embedded.waitForSelector('#login-code');
    await embedded.fill('#login-code', mail.get('embedded@example.org'));
    await embedded.waitForSelector('.pair');
    assert.equal(await embedded.innerText('#check'),device.code.slice(-6).toUpperCase());
    await embedded.close();
    console.log('✓ Embedded browser email and private handoff without a Google redirect');
    await page.goto(handoff);
    await page.click('#login-google');
    await to('.pair');
    assert((await page.innerText('#app')).includes('My laptop'));
    assert(!page.url().includes('state='));
    assert(!(await page.evaluate(() => localStorage.length || sessionStorage.length)));
    const poll = await client()('device/poll', { code: device.code, secret: device.secret });
    assert(poll.pending);
    await capture('sign-in-approve');
    console.log(
      '✓ Real browser email / Google return, no system prompt and no automatic device approval',
    );
  } finally {
    await browser.close();
  }
}
try {
  await endpoints();
  await ui();
  assert.equal(bypassed, 0);
  assert.deepEqual(faults, []);
} finally {
  await mf.dispose();
  for (const f of faults) console.error(f.message.slice(0, 170));
}
