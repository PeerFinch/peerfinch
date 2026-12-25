// Only the current tab's short-lived navigation intent survives Google's
// round trip. The Worker holds the verifier and binds it to an HttpOnly cookie.
const storageKey = 'peerfinch-return';
const origin = 'https://accounts.google.com';
const challengeURL = 'https://challenges.cloudflare.com/turnstile/v0/api.js?render=explicit';

export function takeReturn() {
  const params = new URLSearchParams(location.search);
  const callback = params.has('code') || params.has('error') || params.has('state');
  let stored;
  try {
    stored = JSON.parse(sessionStorage.getItem(storageKey));
    sessionStorage.removeItem(storageKey);
  } catch {}
  if (!callback) return null;
  // Strip the one-use code before any other requests or navigation.
  const valid =
    stored &&
    stored.until > Date.now() &&
    stored.state === params.get('state') &&
    /^[a-f0-9]{64}$/.test(stored.state);
  const back = valid ? stored : {};
  const query = back.zh ? '?lang=zh' : '';
  history.replaceState(null, '', '/account/' + query);
  return {
    ...back,
    failed: !valid || params.has('error') || !params.get('code'),
    oauthCode: params.get('code'),
  };
}

let loading;
async function browserCheck(site, element, lang, fail) {
  if (!window.turnstile && !loading) {
    loading = new Promise((resolve, reject) => {
      const script = document.createElement('script');
      script.src = challengeURL;
      script.async = true;
      const timeout = setTimeout(() => reject(fail()), 15000);
      script.onload = () => {
        clearTimeout(timeout);
        resolve();
      };
      script.onerror = () => {
        clearTimeout(timeout);
        reject(fail());
      };
      document.head.append(script);
    }).catch((error) => {
      loading = null;
      throw error;
    });
  }
  await loading;
  const client = window.turnstile;
  if (!client) throw fail();
  let id, timer;
  try {
    return await new Promise((resolve, reject) => {
      const stop = () => {
        reject(fail());
        return true;
      };
      timer = setTimeout(stop, 90000);
      id = client.render(element, {
        sitekey: site,
        action: 'peerfinch_email',
        language: lang === 'zh' ? 'zh-CN' : 'en',
        size: 'flexible',
        appearance: 'interaction-only',
        retry: 'never',
        callback: resolve,
        'error-callback': stop,
        'timeout-callback': stop,
        'expired-callback': stop,
      });
    });
  } finally {
    clearTimeout(timer);
    if (id != null) client.remove(id);
    element.replaceChildren();
  }
}

export function loginControls({
  t,
  lang,
  api,
  run,
  el,
  box,
  note,
  h,
  button,
  bare,
  render,
  afterLogin,
  methodError,
  copy,
  intent,
  status,
}) {
  let options = {},
    pending,
    previous = '',
    timer;
  function reset() {
    pending = null;
    previous = '';
    clearInterval(timer);
  }
  async function prepare() {
    options = await api('login/options');
  }
  async function complete(reply, linking) {
    if (reply.verify) {
      pending = { email: reply.verify, again: Date.now() + reply.retryAfter * 1000, google: true };
      render();
      document.getElementById('login-code')?.focus();
      return;
    }
    reset();
    await afterLogin(reply);
    if (linking) status(t('Sign-in method added. Your account is unchanged.', '已绑定到原账号。'));
  }
  async function resume(back) {
    if (back.failed) throw methodError('google_cancelled');
    const reply = await api('login/finish', { code: back.oauthCode, state: back.state });
    await complete(reply, back.linking);
  }
  async function google(linking) {
    const { url } = await api('login/google', { action: linking ? 'add' : 'login', lang: lang() });
    const destination = new URL(url);
    if (destination.origin !== origin || destination.pathname !== '/o/oauth2/v2/auth')
      throw methodError('google_failed');
    const state = destination.searchParams.get('state');
    try {
      sessionStorage.setItem(
        storageKey,
        JSON.stringify({
          ...intent(),
          state,
          linking,
          zh: lang() === 'zh',
          until: Date.now() + 600000,
        }),
      );
    } catch {
      throw methodError('google_storage');
    }
    location.assign(destination.href);
  }
  // Start Google in the browser that will complete the whole sign-in.
  // Never hand off an OAuth state, verifier, cookie or authorization code.
  // Rebuild a same-origin link from the validated device intent only.
  function browserHandoff(linking) {
    const zh = lang() === 'zh';
    const target = intent();
    const params = new URLSearchParams(target.intent);
    const code = params.get('link');
    const device = !linking && /^[0-9a-f]{32}$/.test(code || '');
    const base = location.origin + '/account/' + (zh ? '?lang=zh' : '');
    if (linking || (!device && (params.size || target.relay))) {
      return note(linking
        ? t('To link Google, open your account in a regular browser and go to Security.',
            '如需绑定 Google，请在系统浏览器中登录原账号，打开「安全」。')
        : t('For Google, open the original link in a regular browser.',
            '如需用 Google 登录，请在系统浏览器中打开原链接。'));
    }
    const url = base + (device ? '#link=' + code : target.mail ? '#mail' : '');
    const copied = t('Copied. Paste into your browser.', '已复制，请粘贴到系统浏览器。');
    const copyButton = button('copy-login-url',
      device ? t('Copy device link', '复制设备授权链接') : t('Copy sign-in link', '复制登录链接'),
      async () => {
        await copy(url, copied);
        copyButton.textContent = copied;
      }, 'btn light');
    const qr = box('device-qr');
    const toggle = bare('show-device-qr', t('Scan with my phone', '用自己的手机扫码'), async () => {
      if (qr.childElementCount) {
        qr.replaceChildren();
        toggle.textContent = t('Scan with my phone', '用自己的手机扫码');
        toggle.setAttribute('aria-expanded', 'false');
        return;
      }
      // The QR is made locally only on request. No third-party QR service.
      try {
        const { encode } = await import('./uqr.mjs');
        const { size, data } = encode(url, { ecc: 'M', border: 4 });
        const canvas = el('canvas', { width: size * 6, height: size * 6, role: 'img',
          'aria-label': t('Private device approval QR code', '私人设备授权二维码') });
        const ctx = canvas.getContext('2d');
        ctx.fillStyle = '#fff';
        ctx.fillRect(0, 0, canvas.width, canvas.height);
        ctx.fillStyle = '#102723';
        data.forEach((row, y) => row.forEach((dark, x) => {
          if (dark) ctx.fillRect(x * 6, y * 6, 6, 6);
        }));
        qr.replaceChildren(canvas, note(t(
          'Scan privately. Check the device and code before approving, then return to your agent.',
          '请勿转发。用手机核对设备和确认码，批准后回到 Agent 对话。')));
        toggle.textContent = t('Hide QR code', '收起二维码');
        toggle.setAttribute('aria-expanded', 'true');
      } catch {
        qr.replaceChildren(note(t('QR unavailable. Copy the device link instead.', '二维码暂不可用，请复制授权链接。')));
      }
    });
    toggle.setAttribute('aria-expanded', 'false');
    return box('browser-handoff',
      note(t('For Google, paste this link into your regular browser.',
        '用 Google 登录，请把链接粘贴到系统浏览器。')),
      copyButton, device ? toggle : null, device ? qr : null);
  }
  function googleButton(linking) {
    const b = button(
      'login-google',
      linking
        ? t('Link Google', '绑定 Google 账号')
        : t('Continue with Google', '使用 Google 登录'),
      () => google(linking),
      'btn light google',
    );
    b.prepend(el('img', { src: '/account/google.svg', alt: '', width: 40, height: 40 }));
    return b;
  }
  function verifyForm(linking) {
    const code = el('input', {
      id: 'login-code',
      autocomplete: 'one-time-code',
      autocapitalize: 'off',
      type: 'text',
      inputmode: 'numeric',
      pattern: '[0-9]{6}',
      required: '',
      dir: 'ltr',
      maxlength: 6,
      placeholder: '000000',
    });
    const submit = el(
      'button',
      { type: 'submit', id: 'verify-code', class: 'btn' },
      linking ? t('Verify and link', '验证并绑定') : t('Sign in', '登录'),
    );
    const form = el(
      'form',
      {
        onsubmit: (event) => {
          event.preventDefault();
          run(async () => {
            submit.disabled = true;
            code.readOnly = true;
            const request = { email: pending.email, code: code.value };
            try {
              await complete(await api('login/verify', request), linking);
            } catch (e) {
              code.value = '';
              code.readOnly = false;
              code.focus();
              submit.disabled = false;
              throw e;
            }
          });
        },
      },
      el('label', { for: code.id }, t('6-digit code', '6 位验证码')),
      code,
      submit,
    );
    code.oninput = () => {
      code.value = code.value.replace(/\D/g, '');
      if (code.value.length === 6) form.requestSubmit();
    };
    const holder = box('check');
    const again = bare('resend-code', '', async () => {
      if (pending.google) return google(linking);
      return send(pending.email, linking, holder, again);
    });
    const draw = () => {
      if (!pending || !again.isConnected) {
        clearInterval(timer);
        return;
      }
      const left = Math.max(0, Math.ceil((pending.again - Date.now()) / 1000));
      again.disabled = left > 0;
      again.textContent = left
        ? t('Resend in ' + left + 's', left + ' 秒后可重发')
        : pending.google
          ? t('Try Google again', '重新使用 Google')
          : t('Resend code', '重新发送');
    };
    again.disabled = true;
    clearInterval(timer);
    timer = setInterval(draw, 1000);
    queueMicrotask(draw);
    return box(
      'login-controls',
      h(2, t('Check your email', '查看你的邮箱')),
      note(
        t('We sent a code to ', '验证码已发至 '),
        el('strong', { dir: 'ltr' }, pending.email),
        t('. It expires in 5 minutes.', '，5 分钟内有效。'),
      ),
      form,
      holder,
      box(
        'between',
        again,
        bare('edit-email', t('Go back', '返回'), () => {
          pending = null;
          render();
          document.getElementById('login-email')?.focus();
        }),
      ),
    );
  }
  async function send(email, linking, holder, submit) {
    const label = submit.textContent;
    submit.disabled = true;
    submit.textContent = t('Sending…', '发送中…');
    try {
      const check = await browserCheck(options.site, holder, lang(), () =>
        methodError('verify_browser'),
      );
      const result = await api('login/email', {
        email,
        action: linking ? 'add' : 'login',
        lang: lang(),
        check,
      });
      previous = result.verify;
      pending = { email: result.verify, again: Date.now() + result.retryAfter * 1000 };
      render();
      document.getElementById('login-code')?.focus();
    } finally {
      submit.disabled = false;
      submit.textContent = label;
    }
  }
  function controls(account) {
    const linking = !!account;
    if (pending) return verifyForm(linking);
    const useGoogle = options.google && !account?.google;
    const embedded = /Electron|Orca\/|\bwv\b|WebView/i.test(navigator.userAgent);
    const useEmail = options.site && !account?.email;
    const email = el('input', {
      id: 'login-email',
      type: 'email',
      autocomplete: 'email',
      autocapitalize: 'none',
      spellcheck: 'false',
      dir: 'ltr',
      maxlength: 254,
      required: '',
      placeholder: 'you@example.com',
      value: previous,
    });
    const check = box('check');
    const submit = el(
      'button',
      { type: 'submit', class: 'btn', id: 'send-code' },
      t('Send code', '发送验证码'),
    );
    const form = el(
      'form',
      {
        onsubmit: (event) => {
          event.preventDefault();
          run(() => send(email.value.trim(), linking, check, submit));
        },
      },
      el('label', { for: email.id }, t('Email address', '邮箱地址')),
      email,
      check,
      submit,
    );
    return box(
      'login-controls',
      h(
        2,
        linking ? t('Sign-in methods', '登录方式') : t('Sign in to PeerFinch', '登录 PeerFinch'),
      ),
      !linking && (useGoogle || useEmail)
        ? note(t('First sign-in creates your account.', '首次登录会自动创建账号。'))
        : null,
      linking && !account.email
        ? note(
            t(
              'Add a sign-in method to this account to keep your devices and friends.',
              '绑定到当前账号，保留已有设备和好友。',
            ),
          )
        : null,
      account?.email
        ? note(
            el('strong', { dir: 'ltr' }, account.email),
            account.google
              ? t(' · Google linked', ' · 已绑定 Google')
              : useGoogle
                ? t(' · Use this address for Google too.', ' · 请用相同邮箱绑定 Google。')
                : null,
          )
        : null,
      useGoogle ? (embedded ? browserHandoff(linking) : googleButton(linking)) : null,
      useGoogle && useEmail ? box('divider', t('or', '或')) : null,
      useEmail ? form : null,
      !linking && !embedded && new URLSearchParams(intent().intent).has('link')
        ? el('details', { id: 'switch-browser' },
            el('summary', {}, t('Use another browser or phone', '换浏览器或用手机授权')),
            browserHandoff(false))
        : null,
    );
  }
  return {
    prepare,
    controls,
    reset,
    resume,
    pending: () => !!pending,
    available: () => !!(options.google || options.site),
  };
}
