// Browser-only sign-in. Provider credentials, OAuth tokens, and verification
// codes must never go to an agent, analytics, logs, or an account response.
import { createRemoteJWKSet, jwtVerify } from 'jose';
import { allowedKeys, digest, opaque, problem, requireThat as check, token } from './paddle.mjs';
import { equalDigest, invoke, SESSION_MS } from './directory.mjs';

const encoder = new TextEncoder();
const googleKeys = createRemoteJWKSet(new URL('https://www.googleapis.com/oauth2/v3/certs'));
const fields = (o, ...keys) => check(allowedKeys(o, keys));
const language = (lang) => check(lang === 'en' || lang === 'zh');

function configuration(env) {
  const config = {};
  try {
    const { id, secret } = JSON.parse(env.GOOGLE_OAUTH);
    if (
      /^[0-9]+-[a-z0-9-]+\.apps\.googleusercontent\.com$/.test(id) &&
      typeof secret === 'string' &&
      secret.length >= 20
    )
      config.google = { id, secret };
  } catch {}
  try {
    const { site, secret } = JSON.parse(env.LOGIN_CHECK);
    if (
      env.LOGIN_EMAIL?.send &&
      /^[\w-]{15,100}$/.test(site) &&
      typeof secret === 'string' &&
      secret.length >= 20
    )
      config.email = { site, secret };
  } catch {}
  return config;
}

export function address(value) {
  check(typeof value === 'string', 'invalid_email');
  const email = value.trim().toLowerCase();
  check(
    email.length <= 254 &&
      !email.includes('..') &&
      /^[a-z0-9_+'-](?:[a-z0-9_.+'-]{0,62}[a-z0-9_+'-])?@(?:[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?\.)+[a-z]{2,63}$/.test(
        email,
      ),
    'invalid_email',
  );
  return email;
}

// Don't allow plus aliases or dotted Gmail variants to evade send limits.
// Keep the exact normalized address for account ownership checks.
function destination(email) {
  const [local, domain] = email.split('@');
  const name = local.split('+')[0];
  return ['gmail.com', 'googlemail.com'].includes(domain)
    ? name.replaceAll('.', '') + '@gmail.com'
    : name + '@' + domain;
}

function randomCode() {
  const word = new Uint32Array(1);
  do {
    crypto.getRandomValues(word);
  } while (word[0] >= 4_294_000_000);
  return String(word[0] % 1_000_000).padStart(6, '0');
}

async function botCheck(key, answer, origin) {
  check(
    typeof answer === 'string' && answer.length > 0 && answer.length <= 2048,
    'verify_browser',
    403,
  );
  try {
    const r = await fetch('https://challenges.cloudflare.com/turnstile/v0/siteverify', {
      method: 'POST',
      redirect: 'manual',
      body: new URLSearchParams({ secret: key.secret, response: answer }),
      signal: AbortSignal.timeout(8000),
    });
    const x = await r.json();
    if (
      r.ok &&
      x.success === true &&
      x.hostname === origin.hostname &&
      x.action === 'peerfinch_email'
    )
      return;
  } catch {}
  throw problem(403, 'verify_browser');
}

async function begin(ctx, action) {
  check(action === 'login' || action === 'add');
  if (action === 'login') return null;
  const auth = await ctx.owner();
  await invoke(ctx.env, 'owner', auth.uid, 'identity/check', auth);
  return auth;
}

async function finish(ctx, email, google, auth) {
  if (auth) {
    const live = await ctx.owner();
    check(live.uid === auth.uid && equalDigest(live.session, auth.session), 'sign_in', 401);
  }
  const secret = token();
  const proof = { email, mail: await digest('mail\n' + email), google };
  const result = await invoke(ctx.env, 'signins', 'v1', auth ? 'add' : 'login', {
    proof,
    auth,
    newSession: auth ? undefined : await digest(secret),
  });
  if (!auth) ctx.set('session', result.uid + '.' + secret, SESSION_MS / 1000);
  return result;
}

async function sendCode(ctx, email, lang, auth, google = '') {
  const { env } = ctx;
  check(configuration(env).email, 'email_unavailable', 503);
  await invoke(env, 'mailrate', await digest('network\n' + ctx.ip), 'source', {});
  const nonce = token(),
    code = randomCode(),
    id = await digest(nonce);
  // Only the browser has the high-entropy nonce. The stored digest alone
  // cannot be used to test guesses for the six-digit code.
  const hash = await digest([nonce, email, code].join('\n'));
  const key = await digest(destination(email));
  await invoke(env, 'mailbox', key, 'issue', { id, auth, hash, google });
  const cn = lang === 'zh';
  const purpose = auth ? (cn ? '绑定邮箱' : 'link your email') : cn ? '登录' : 'sign in';
  try {
    const response = await env.LOGIN_EMAIL.send({
      from: { email: 'code@login.peerfinch.com', name: 'PeerFinch' },
      to: email,
      subject: cn ? 'PeerFinch ' + purpose + '验证码' : 'Your PeerFinch verification code',
      text: cn
        ? '你的 PeerFinch ' +
          purpose +
          '验证码是 ' +
          code +
          '，5 分钟内有效。\n\n请仅在刚才打开的 peerfinch.com 页面输入。不要发给任何人或 Agent。\n若非本人操作，请忽略此邮件。'
        : 'Use ' +
          code +
          ' to ' +
          purpose +
          ' on PeerFinch. It expires in 5 minutes.\n\nEnter it only on the peerfinch.com page where you requested it. Never share it with a person or an agent.\nIf you did not request this, ignore this email.',
    });
    if (!response?.messageId) throw Error();
  } catch {
    await invoke(env, 'mailbox', key, 'discard', { id }).catch(() => {});
    throw problem(503, 'email_unavailable');
  }
  ctx.set('email', nonce, 300);
  return { verify: email, retryAfter: 60, expiresIn: 300 };
}

async function checkCode(ctx, body) {
  fields(body, 'email', 'code');
  const email = address(body.email);
  check(typeof body.code === 'string' && /^\d{6}$/.test(body.code), 'invalid_code');
  const nonce = ctx.read('email');
  check(opaque(nonce), 'code_expired', 410);
  const result = await invoke(ctx.env, 'mailbox', await digest(destination(email)), 'verify', {
    id: await digest(nonce),
    hash: await digest([nonce, email, body.code].join('\n')),
  });
  ctx.set('email', '', 0);
  return finish(ctx, email, result.google, result.auth);
}

const callback = (ctx) => ctx.url.origin + '/account/';
async function googleStart(ctx, body, keys) {
  fields(body, 'action', 'lang');
  language(body.lang);
  const auth = await begin(ctx, body.action);
  const state = token(),
    nonce = token(),
    verifier = token(),
    secret = token();
  const challenge = btoa(
    String.fromCharCode(
      ...new Uint8Array(await crypto.subtle.digest('SHA-256', encoder.encode(verifier))),
    ),
  )
    .replace(/\+/g, '-')
    .replace(/\//g, '_')
    .replace(/=+$/, '');
  await invoke(ctx.env, 'challenge', await digest(secret + '\n' + state), 'issue', {
    nonce,
    verifier,
    auth,
    lang: body.lang,
    oauth: true,
  });
  ctx.set('oauth', secret, 600);
  const params = new URLSearchParams({
    client_id: keys.id,
    redirect_uri: callback(ctx),
    response_type: 'code',
    scope: 'openid email',
    prompt: 'select_account',
    state,
    nonce,
    code_challenge: challenge,
    code_challenge_method: 'S256',
    hl: body.lang === 'zh' ? 'zh-CN' : 'en',
  });
  return { url: 'https://accounts.google.com/o/oauth2/v2/auth?' + params };
}

async function googleFinish(ctx, body, keys) {
  fields(body, 'code', 'state');
  const secret = ctx.read('oauth');
  check(opaque(secret) && opaque(body.state), 'expired', 410);
  check(typeof body.code === 'string' && /^[!-~]{1,2048}$/.test(body.code));
  const step = await invoke(
    ctx.env,
    'challenge',
    await digest(secret + '\n' + body.state),
    'consume',
    {},
  );
  check(step.oauth, 'expired', 410);
  ctx.set('oauth', '', 0);
  let claims;
  try {
    const r = await fetch('https://oauth2.googleapis.com/token', {
      method: 'POST',
      redirect: 'manual',
      signal: AbortSignal.timeout(9000),
      body: new URLSearchParams({
        client_id: keys.id,
        client_secret: keys.secret,
        redirect_uri: callback(ctx),
        grant_type: 'authorization_code',
        code: body.code,
        code_verifier: step.verifier,
      }),
    });
    if (!r.ok) throw Error();
    const { id_token } = await r.json();
    const { payload } = await jwtVerify(id_token, googleKeys, {
      issuer: ['accounts.google.com', 'https://accounts.google.com'],
      audience: keys.id,
      algorithms: ['RS256'],
      maxTokenAge: 600,
      clockTolerance: 10,
      requiredClaims: ['sub', 'iat', 'exp', 'nonce', 'email', 'email_verified'],
    });
    if (
      !equalDigest(payload.nonce, step.nonce) ||
      payload.email_verified !== true ||
      typeof payload.sub !== 'string' ||
      !/^[\x21-\x7e]{1,255}$/.test(payload.sub) ||
      payload.aud !== keys.id ||
      (payload.azp !== undefined && payload.azp !== keys.id)
    )
      throw Error();
    claims = payload;
  } catch {
    throw problem(401, 'google_failed');
  }
  const email = address(claims.email);
  const google = await digest('google\n' + claims.sub);
  // For third-party addresses Google may only have checked mailbox ownership
  // when the user first registered. Require a fresh proof of possession.
  if (!email.endsWith('@gmail.com') && !(typeof claims.hd === 'string' && claims.hd.length > 0)) {
    return sendCode(ctx, email, step.lang, step.auth, google);
  }
  return finish(ctx, email, google, step.auth);
}

export async function signIn(ctx, op, body) {
  const { google, email } = configuration(ctx.env);
  switch (op) {
    case 'login/options':
      fields(body);
      return { google: !!google, site: email?.site || '' };
    case 'login/email': {
      fields(body, 'email', 'action', 'lang', 'check');
      language(body.lang);
      const addr = address(body.email);
      const auth = await begin(ctx, body.action);
      check(email, 'email_unavailable', 503);
      await botCheck(email, body.check, ctx.url);
      return sendCode(ctx, addr, body.lang, auth);
    }
    case 'login/verify':
      return checkCode(ctx, body);
    case 'login/google':
    case 'login/finish':
      check(google, 'google_unavailable', 503);
      return op === 'login/google'
        ? googleStart(ctx, body, google)
        : googleFinish(ctx, body, google);
    case 'login/remove':
    case 'delete': {
      const auth = await ctx.owner();
      if (op === 'delete') {
        fields(body, 'confirm');
        check(body.confirm === auth.uid);
      } else fields(body);
      await invoke(ctx.env, 'owner', auth.uid, 'authorize', auth);
      const data = await invoke(ctx.env, 'signins', 'v1', op === 'delete' ? 'delete' : 'remove', {
        auth,
      });
      if (op === 'delete') ctx.set('session', '', 0);
      return data;
    }
    default:
      throw problem(404, 'not_found');
  }
}
