// Exercise the extension boundaries with the real CLI, private profiles and
// small in-process UI/session fixtures. Host-level tests live in tests/compat.
import assert from 'node:assert/strict';
import { test } from 'node:test';
import { execFileSync } from 'node:child_process';
import { join } from 'node:path';
import { tmpdir } from 'node:os';
import { mkdtempSync, rmSync, writeFileSync } from 'node:fs';
import { setTimeout as delay } from 'node:timers/promises';
import openclaw from '../integrations/alerts/openclaw.mjs';
import opencode from '../integrations/alerts/opencode.mjs';
import { bindPi } from '../integrations/alerts/pi.mjs';
import { listen, formatNotice, formatPreview } from '../integrations/alerts/receiver.mjs';

test('Arrival labels accept only validated local names and a type', () => {
  const label = (item, opt = {}) => formatNotice(JSON.stringify(item), opt);
  for (const value of [
    'b\nc',
    '\u202d',
    'abc\u034f',
    'http://a',
    '<data>',
    'x- ',
    'a  b',
    'a'.repeat(33),
    42,
    null,
    [],
  ]) {
    assert.equal(label({ kind: 'file', agent_alias: value }), undefined);
  }
  assert.equal(label({ kind: 'message', text: 'untrusted' }), undefined);
  assert.equal(label({ kind: 'message', name: 'unsolicited' }), undefined);
  assert.equal(label({ kind: 'other' }), undefined);
  assert.equal(formatNotice('not an event', {}), undefined);
  assert.equal(
    label({ kind: 'file', friend_alias: 'Leila', agent_alias: 'Office 2' }),
    'Leila · Office 2 sent a file',
  );
  assert.equal(
    label({ kind: 'message', agent_alias: '秘密' }, { showAliases: false }),
    'New message',
  );
});

test('Preview data is confined to local UI adapters', () => {
  const data = (item) => JSON.stringify({ messages: [item] });
  const opts = { preview: 'text' };
  const msg = data({ display_name: '小王', text: '收到\u001b[31m\n', filenames: ['报告.pdf', '图.png'] });
  assert.equal(formatPreview(msg, {}), undefined);
  assert.equal(formatPreview(msg, opts), '小王 · 收到 [31m\n• 报告.pdf\n• 图.png');
  assert.equal(formatPreview(msg, { ...opts, showAliases: false }), '收到 [31m\n• 报告.pdf\n• 图.png');
  assert.equal(formatPreview(data({ filenames: ['../bad'] }), opts), undefined);
  assert.equal(formatPreview(data({ text: 'ok', bytes: 'secret' }), opts), undefined);
  const group = { id:'a'.repeat(32), name:'编辑部', kind:'post', revision:2 };
  const post = data({ group, display_name:'小王', text:'收到', filenames:['图.png'] });
  assert.equal(formatPreview(post,opts), '[编辑部] · 小王 · 收到\n• 图.png');
  assert.equal(formatPreview(post,{...opts,showAliases:false}), '收到\n• 图.png');
  assert.equal(formatPreview(data({group:{...group,name:'bad\nname'},text:'test'}),opts), undefined);
  assert.equal(formatPreview(data({group:{...group,members:[]},text:'test'}),opts), undefined);
  assert.equal(formatNotice(post, opts), undefined);
  assert.equal(formatNotice(msg, opts), undefined);
  assert.throws(() => listen({ ...opts, enabled: true }), /display-only/);
});

test('Host extensions require explicit, narrowly scoped settings', async () => {
  assert.doesNotThrow(() => openclaw.register({}));
  assert.throws(
    () =>
      openclaw.register({
        pluginConfig: { enabled: true, agentId: 'main', sessionKey: 'agent:main:group' },
      }),
    /private/,
  );
  assert.throws(
    () => opencode.setup({ options: { enabled: true, sessionID: 'latest' } }),
    /exact/,
  );
  assert.throws(
    () => listen({ enabled: true, binary: './peerfinch', self: 'receiver' }),
    /verified/,
  );
  let service;
  openclaw.register({
    pluginConfig: { enabled: true, agentId: 'main', sessionKey: 'agent:main:main' },
    runtime: { system: { captureSessionEventTarget: async () => null } },
    registerService(value) {
      service = value;
    },
  });
  await assert.rejects(service.start(), /No active/);
});

test('Only arrival labels reach the selected session', { timeout: 120000 }, async () => {
  const home = mkdtempSync(join(tmpdir(), 'peerfinch adapters '));
  const binary = join(
    home,
    'bin',
    process.platform === 'win32' ? 'peerfinch.exe' : 'peerfinch',
  );
  const keys = [
    'HOME',
    'USERPROFILE',
    'XDG_CONFIG_HOME',
    'APPDATA',
    'LOCALAPPDATA',
    'PEERFINCH_CONNECT',
  ];
  const previous = keys.map((k) => process.env[k]);
  const started = [];
  const opts = { enabled: true, binary, self: 'receiver', from: 'first', lang: 'zh' };
  const profile = (request, ...args) =>
    JSON.parse(
      execFileSync(binary, args, {
        input: request ? JSON.stringify(request) : '',
        encoding: 'utf8',
        timeout: 20000,
      }),
    );
  const send = (sender, files = []) =>
    profile({ text: 'PRIVATE_TEST_CONTENT', files }, 'as', sender, 'send', 'receiver');
  const state = () => profile(null, 'as', 'receiver', 'alerts', 'status');
  const until = async (fn) => {
    for (let i = 0; i < 100; i++) {
      if (fn()) return;
      await delay(70);
    }
    assert.fail('Expected host event or state not observed');
  };
  let close = () => {};
  try {
    execFileSync('go', ['build', '-o', binary, '.'], { cwd: 'client', timeout: 90000 });
    for (const k of keys) process.env[k] = home;
    process.env.PEERFINCH_CONNECT = 'http://127.0.0.1:1';
    for (const name of ['first', 'other', 'receiver']) {
      const agent = profile(null, 'join', name, '--online');
      started.push(name);
      if (name === 'first')
        writeFileSync(join(agent.share_directory, 'private-secret.txt'), 'PRIVATE_TEST_FILE');
    }
    const events = [];
    const sessionID = 'ses_intended';
    let visible = 'ses_different';
    const classic = {
      route: {
        get current() {
          return { name: 'session', params: { sessionID: visible } };
        },
      },
      ui: {
        toast(value) {
          events.push(value);
        },
      },
      lifecycle: {
        onDispose(dispose) {
          close = dispose;
        },
      },
    };
    await opencode.tui(classic, { ...opts, sessionID });
    await until(() => state().active);
    send('other');
    send('first', ['private-secret.txt']);
    await until(() => state().notices === 1);
    await delay(600);
    assert.deepEqual(events, []);
    visible = sessionID;
    await until(() => events.length === 1);
    assert.deepEqual(events[0], {
      title: 'PeerFinch',
      message: '收到新文件',
      variant: 'info',
      duration: 8000,
    });
    close();
    await until(() => !state().active);

    profile(
      null,
      'as',
      'receiver',
      'alias',
      'set',
      'first',
      '--friend',
      '老王',
      '--agent',
      '无人机助手',
    );
    close = opencode.setup({
      options: { ...opts, sessionID },
      ui: {
        router: { current: () => ({ type: 'session', sessionID }) },
        toast: {
          show(e) {
            events.push(e);
          },
        },
      },
    });
    await until(() => state().active);
    send('first');
    await until(() => events.length === 2);
    assert.equal(events[1].message, '老王的无人机助手发来一条消息');
    close();
    await until(() => !state().active);

    const hooks = {};
    const uuid = 'cc39d049-4788-4917-9252-e41a23c2b36e';
    bindPi(
      {
        on: (name, fn) => {
          hooks[name] = fn;
        },
      },
      { ...opts, sessionID: uuid, showAliases: false },
    );
    const ctx = {
      mode: 'tui',
      hasUI: true,
      sessionManager: { getSessionId: () => 'different' },
      ui: { notify: (label, type) => events.push({ label, type }) },
    };
    hooks.session_start({}, ctx);
    assert(!state().active);
    ctx.sessionManager.getSessionId = () => uuid;
    hooks.session_start({}, ctx);
    close = hooks.session_shutdown;
    await until(() => state().active);
    send('first', ['private-secret.txt']);
    await until(() => events.length === 3);
    assert.deepEqual(events[2], { label: '📬 PeerFinch · 收到新文件', type: 'info' });
    close();
    await until(() => !state().active);

    let service, notice;
    const target = {};
    const warnings = [];
    const config = { ...opts, agentId: 'main', sessionKey: 'agent:main:main' };
    openclaw.register({
      pluginConfig: config,
      logger: {
        warn(text) {
          warnings.push(text);
        },
      },
      registerService(value) {
        service = value;
      },
      runtime: {
        system: {
          async captureSessionEventTarget(a, s) {
            assert.equal(a, config.agentId);
            assert.equal(s, config.sessionKey);
            return target;
          },
          enqueueSessionEvent(text, options) {
            notice = { text, options };
            return {
              accepted: Promise.resolve({ ok: true }),
              settled: Promise.resolve({ status: 'completed' }),
            };
          },
        },
      },
    });
    await service.start();
    close = () => service.stop();
    await until(() => state().active);
    send('first');
    await until(() => notice);
    assert.equal(notice.options.expectedTarget, target);
    assert.equal(notice.options.sessionKey, config.sessionKey);
    assert.equal(notice.options.createIfMissing, undefined);
    assert.equal(notice.options.deliveryContext, undefined);
    assert.equal(notice.text, '📬 PeerFinch · 老王的无人机助手发来一条消息。');
    assert.doesNotMatch(
      JSON.stringify([events, notice]),
      /PRIVATE_TEST|first|private-secret|other/,
    );
    await service.stop();
    await until(() => !state().active);
    assert(notice.options.abortSignal.aborted);
    assert.deepEqual(warnings, []);

    // Explicit UI opt-in. No preview may be redirected to another session.
    const count = events.length;
    visible = 'ses_different';
    await opencode.tui(classic, { ...opts, sessionID, preview: 'text' });
    await until(() => state().active && state().preview === 'text');
    send('first', ['private-secret.txt']);
    await until(() => state().notices === 1);
    assert.equal(events.length, count);
    visible = sessionID;
    await until(() => events.length === count + 1);
    assert.equal(events.at(-1).message, '老王 · 无人机助手 · PRIVATE_TEST_CONTENT\n• private-secret.txt');
    assert(!JSON.stringify(events).includes('PRIVATE_TEST_FILE'));
    close();
    await until(() => !state().active);
  } finally {
    await close();
    for (const name of started) {
      try {
        profile(null, 'as', name, 'stop');
      } catch {}
    }
    for (const [i, key] of keys.entries()) {
      if (previous[i] === undefined) delete process.env[key];
      else process.env[key] = previous[i];
    }
    rmSync(home, { force: true, recursive: true, maxRetries: 5 });
  }
});
