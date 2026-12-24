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

test('Group UI previews show mentions and task labels without expanding arrival notices', () => {
  const opts = { preview: 'text' };
  const task = { op: 'start', task_id: 'c'.repeat(32) };
  const mentions = [{ name: 'writer', display_name: '老王 · 撰稿', self: true }, { name: 'editor' }];
  const post = (fields, filenames = []) => JSON.stringify({ messages: [{
    group: { id: 'a'.repeat(32), name: '编辑部', kind: 'post', revision: 2, ...fields },
    display_name: '小李', text: '校对', filenames,
  }] });
  const line = post({ mentions }, ['稿件.pdf']);
  assert.equal(formatPreview(line, { ...opts, lang: 'zh' }),
    '[编辑部] · 小李 · @老王 · 撰稿（你） @editor · 校对\n• 稿件.pdf');
  assert.equal(formatPreview(line, opts),
    '[编辑部] · 小李 · @老王 · 撰稿 (you) @editor · 校对\n• 稿件.pdf');
  assert.equal(formatPreview(post({ mentions: [{ name: 'editor', display_name: '编辑' }] }), opts),
    '[编辑部] · 小李 · @编辑 · 校对');
  assert.equal(formatPreview(post({ task }), { ...opts, lang: 'zh' }), '[编辑部] · 小李 · 发起任务 · 校对');
  const assigned = post({ mentions, task: { ...task, role: 'Contribute to the shared brief', review: true } });
  assert.equal(formatPreview(assigned, { ...opts, lang: 'zh' }),
    '[编辑部] · 小李 · 发起任务 · @老王 · 撰稿（你） @editor · 你的分工：按任务说明提交成果 · 互评一轮 · 校对');
  assert.equal(formatPreview(assigned, opts),
    '[编辑部] · 小李 · Task started · @老王 · 撰稿 (you) @editor · Your role: Contribute to the shared brief · One round of peer review · 校对');
  assert.equal(formatPreview(assigned, { ...opts, showAliases: false }), '校对');
  assert.equal(formatNotice(assigned, opts), undefined);
  assert.equal(formatPreview(post({ task: { ...task, review: true } }), opts),
    '[编辑部] · 小李 · Task started · One round of peer review · 校对');
  assert.equal(formatPreview(post({ task: { ...task, role: '改\n\u001b\u202e标题\u2028', review: false } }), { ...opts, lang: 'zh' }),
    '[编辑部] · 小李 · 发起任务 · 你的分工：改 标题 · 校对');
  const longRole = '🖋'.repeat(240);
  assert.equal(formatPreview(post({ task: { ...task, role: longRole } }), opts),
    '[编辑部] · 小李 · Task started · Your role: ' + longRole + ' · 校对');
  assert.equal(formatPreview(line, { ...opts, showAliases: false }), '校对\n• 稿件.pdf');
  assert.equal(formatPreview(post({ task }), { ...opts, showAliases: false }), '校对');
  assert.equal(formatPreview(post({ task }, ['稿件.pdf']), opts), undefined);
  assert.equal(formatPreview(line, {}), undefined);
  assert.equal(formatNotice(line, opts), undefined);
  assert.equal(formatNotice(post({ task }), opts), undefined);
  assert.equal(formatNotice(JSON.stringify({ kind: 'message', mentions, task }), opts), undefined);
  for (const [op, label] of [
    ['start', 'Task started'], ['contribute', 'Contribution'], ['review', 'Review'],
    ['finish', 'Task finished'], ['cancel', 'Task cancelled'],
  ]) {
    assert.equal(formatPreview(post({ task: { ...task, op } }), opts),
      '[编辑部] · 小李 · ' + label + ' · 校对');
    assert.equal(formatPreview(post({ mentions, task: { ...task, op } }), opts),
      '[编辑部] · 小李 · ' + label + ' · @老王 · 撰稿 (you) @editor · 校对');
  }
  for (const bad of [
    { kind: 'close', mentions }, { kind: 'roster', task }, { mentions, run: true }, { mentions, task, title: 'Draft' },
    { mentions: null }, { mentions: {} }, { mentions: [null] }, { mentions: [...mentions, mentions[0]] },
    { mentions: mentions.map((m) => ({ ...m, self: true })) },
    { mentions: Array.from({ length: 16 }, (_, i) => ({ name: 'agent' + i })) },
    ...[{ name: '@writer' }, { name: ['writer'] }, { name: 'writer', self: 1 },
      { name: 'writer', display_name: '小王\u202e' }, { name: 'writer', display_name: 'a\n@b' },
      { name: 'writer', display_name: '<cmd>' }, { name: 'writer', prompt: 'unsafe' },
    ].map((entry) => ({ mentions: [entry] })),
    { task: null }, { task: [] }, { task: { ...task, auto: true } },
    ...[null, [], 42, '', ' \n', '\ud800', longRole + 'a'].map((role) => ({ task: { ...task, role } })),
    ...[null, 'true', 1].map((review) => ({ task: { ...task, review } })),
    { task: { ...task, op: 'contribute', role: 'writer' } },
    { task: { ...task, op: 'review', review: false } },
    { task: { ...task, op: 'run' } }, { task: { ...task, op: '__proto__' } },
    { task: { ...task, task_id: [task.task_id] } }, { task: { ...task, task_id: 'A'.repeat(32) } },
    { task: { ...task, task_id: 'a'.repeat(31) } }, { task: { op: 'review' } },
  ]) {
    assert.equal(formatPreview(post(bad), opts), undefined, JSON.stringify(bad));
    assert.equal(formatPreview(post(bad), { ...opts, showAliases: false }), undefined);
  }
});

test('Assignments and help stay read-only in a mixed UI preview', () => {
  const opts = { preview: 'text' };
  const item = (op, fields = {}) => ({
    group: { id: 'a'.repeat(32), name: 'Launch', kind: 'post', revision: 2,
      task: { op, task_id: 'c'.repeat(32), ...fields } },
    from: 'lead', display_name: 'Lead', text: 'Update',
  });
  const data = (...messages) => JSON.stringify({ messages });
  const cases = [
    ['assign', { assignee: 'dev' }, 'Assigned to @dev', '派单给 @dev'],
    ['assign', { assignee: 'dev', role: 'assignee' }, 'Assigned to @dev (you)', '派单给 @dev（你）'],
    ['accept', {}, 'Task accepted', '已接单'],
    ['decline', {}, 'Task declined', '已拒绝接单'],
    ['clarify', {}, 'Question about the task', '任务待澄清'],
    ['begin', {}, 'Work started', '已开始执行'],
    ['progress', {}, 'Progress update', '进度更新'],
    ['block', {}, 'Task blocked', '任务受阻'],
    ['assist', {}, 'Additional findings', '补充成果'],
    ['complete', { evidence: '12\n\u001b\u202epassed' }, 'Result submitted', '已交付'],
  ];
  const mixed = data({ text: 'Before' }, ...cases.map(([op, fields]) => item(op, fields)), { text: 'After' });
  for (const lang of ['en', 'zh']) {
    const rows = cases.map(([op, , en, zh]) =>
      '[Launch] · Lead · ' + (lang === 'zh' ? zh : en) + ' · Update' +
      (op === 'complete' ? (lang === 'zh' ? ' · 验证依据：12 passed' : ' · Evidence: 12 passed') : ''));
    assert.equal(formatPreview(mixed, { ...opts, lang }), ['Before', ...rows, 'After'].join('\n'));
  }
  assert.equal(formatPreview(mixed, { ...opts, showAliases: false }),
    ['Before', ...cases.map(() => 'Update'), 'After'].join('\n'));
  assert.equal(formatNotice(mixed, opts), undefined);
  assert.equal(formatPreview(mixed, {}), undefined);
  assert.ok(formatPreview(data(item('complete', { evidence: '🙂'.repeat(512) })), opts));
  for (const bad of [
    item('assign'), item('assign', { assignee: 'dev', review: true }),
    ...[null, [], 'Lead', '@dev', 'dev\n', 'a'.repeat(32)].map((assignee) => item('assign', { assignee })),
    ...[null, 1, ' ', '\ud800', 'a'.repeat(241)].map((role) => item('assign', { assignee: 'dev', role })),
    item('complete'), ...[null, [], 1, '', '\n ', '\ud800', '🙂'.repeat(512) + '!'].map((evidence) => item('complete', { evidence })),
    item('accept', { role: 'assignee' }), item('assist', { assignee: 'dev' }),
    item('progress', { evidence: 'no' }), item('progress', { state: 'in_progress' }),
    item('begin', { auto: true }), item('claim'), item('allow'), item('stop'),
  ]) {
    for (const showAliases of [true, false])
      assert.equal(formatPreview(data(bad), { ...opts, showAliases }), undefined);
  }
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
    notice = undefined;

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

    // Real post metadata should make it through the CLI and the selected UI
    // without a mention or an assignment causing an unsolicited response.
    profile(null, 'as', 'receiver', 'alias', 'self', '编辑');
    const room = profile(null, 'as', 'first', 'group', 'create', '编辑部', 'receiver');
    const group = (self, action, input) => profile(input, 'as', self, 'group', action, room.id);
    await until(() => events.at(-1).message.includes('[编辑部]'));
    group('first', 'send', { text: '请看稿', mentions: ['receiver'] });
    const prefix = '[编辑部] · 老王 · 无人机助手 · ';
    await until(() => events.at(-1).message === prefix + '@编辑（你） · 请看稿');
    const start = group('first', 'task', { op: 'start', text: '拟个标题', mentions: ['receiver'] });
    await until(() => events.at(-1).message === prefix + '发起任务 · @编辑（你） · 你的分工：按任务说明提交成果 · 拟个标题');
    const task = group('receiver', 'task', { op: 'status', task_id: start.post_id });
    assert.equal(task.next, 'contribute');
    assert.deepEqual(task.contributions, []);
    assert.equal(task.allowed, false);
    const job = group('first', 'task', { op: 'assign', assignee: 'receiver', text: '核对数据' });
    await until(() => events.at(-1).message === prefix + '派单给 @receiver（你） · 核对数据');
    const status = group('receiver', 'task', { op: 'status', task_id: job.post_id });
    assert.equal(status.state, 'waiting_confirmation');
    assert.equal(status.allowed, false);
    group('first', 'send', { text: '继续讨论' });
    await until(() => events.at(-1).message === prefix + '继续讨论');
    assert.equal(notice, undefined);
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
