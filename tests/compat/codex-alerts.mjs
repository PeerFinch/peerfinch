// Real Codex App Server and local fixture model. No auth, chat history or
// user configuration is loaded. The fixture uses only fixed commands against
// a tester-selected build and a disposable project directory.
import { tmpdir } from 'node:os';
import { spawn, execFileSync } from 'node:child_process';
import { createServer } from 'node:http';
import {
  mkdtempSync,
  readFileSync,
  writeFileSync,
  mkdirSync,
  copyFileSync,
  existsSync,
  renameSync,
  rmSync,
  symlinkSync,
} from 'node:fs';
import { createInterface } from 'node:readline';
import { setTimeout as pause } from 'node:timers/promises';
import { join, resolve, dirname, delimiter } from 'node:path';
import assert from 'node:assert/strict';
import { once } from 'node:events';
import { createHash, randomUUID } from 'node:crypto';
const windows = process.platform === 'win32';
const home = mkdtempSync(join(tmpdir(), 'peerfinch-alert-')),
  cwd = join(home, 'project'),
  ch = join(home, '.codex');
for (const path of [cwd, ch, join(home, 'bin'), join(home, 'local'), join(home, 'roaming')])
  mkdirSync(path);
const bin = join(home, 'bin', windows ? 'peerfinch.exe' : 'peerfinch');
copyFileSync(resolve(process.env.PEERFINCH_BINARY), bin);
const connector = process.env.PEERFINCH_CONNECTOR_BINARY
  ? resolve(process.env.PEERFINCH_CONNECTOR_BINARY)
  : bin;
const cliPath = process.env.CODEX_BINARY;
// The App Server stays on the original executable. Only the disposable
// listener's PATH changes on disk, as it would during an app update.
const rotate = process.env.PEERFINCH_TEST_CODEX_UPDATE === '1';
const native = windows ? 'codex.exe' : 'codex';
const oldCLI = join(home, 'old-cli'), nextCLI = join(home, 'next-cli');
let path = process.env.PATH;
if (rotate) {
  assert(cliPath, 'Set CODEX_BINARY to the native Codex executable for the update test');
  for (const dir of [oldCLI, nextCLI]) {
    mkdirSync(dir);
    copyFileSync(cliPath, join(dir, native));
  }
  path = path.split(delimiter).filter((dir) => dir && !existsSync(join(dir, native))).join(delimiter);
}
const env = {
  HOME: home,
  USERPROFILE: home,
  APPDATA: join(home, 'roaming'),
  LOCALAPPDATA: join(home, 'local'),
  PATH: [
    join(home, 'bin'),
    ...(rotate ? [oldCLI, nextCLI] : cliPath ? [dirname(resolve(cliPath))] : []),
    path,
  ].join(delimiter),
  CODEX_HOME: ch,
  LANG: 'C.UTF-8',
  PEERFINCH_CONNECT: 'http://127.0.0.1:1',
};
if (windows) {
  for (const key of [
    'SYSTEMROOT',
    'WINDIR',
    'COMSPEC',
    'PATHEXT',
    'TEMP',
    'TMP',
    'ProgramFiles',
    'PSModulePath',
  ])
    if (process.env[key]) env[key] = process.env[key];
} else env.SHELL = '/bin/bash';
const cli = (args, input, vars = {}) =>
  JSON.parse(
    execFileSync(
      args.some((a) => ['join', 'send', 'stop'].includes(a)) ? connector : bin,
      args,
      {
        input: JSON.stringify(input),
        cwd,
        env: { ...env, ...vars },
        encoding: 'utf8',
        stdio: 'pipe',
        timeout: 25000,
      },
    ),
  );
const exe = windows ? "& '" + bin.replaceAll("'", "''") + "'" : 'peerfinch';
const cmd = exe + ' as second alerts on --lang zh --from first';
const readCommand = exe + ' alerts read';
const previewCue = '（自动预览）请用本聊天已核验的程序立即运行 `peerfinch alerts read`。';
let n = 0;
let approved, assignment, lastPreview;
const approveHere = 'Approve this assignment and its reports in this chat.';
// The fixture owner allows one text answer to this specific contact and question.
// All commands use fixed local inputs, never interpolated mail or sender labels.
const question = 'Which release is ready?';
const answer = 'The test release is ready.';
function replyCommand(item) {
  assert.equal(item.can_reply_once, true);
  assert.match(item.reply_ref, /^ref:[a-f0-9]{32}$/u);
  return jsonPipe({ text: answer, reply_once: true, reply_to: item.reply_ref }) + exe + " as second send '@first'";
}
function jsonPipe(fields) {
  const payload = JSON.stringify(fields);
  assert(!payload.includes("'"));
  return (windows ? "'" + payload + "'" : "printf '%s' '" + payload + "'") + ' | ';
}
function taskCommand({ group_id, task_id }, op, fields = {}) {
  assert.match(group_id, /^[0-9a-f]{32}$/);
  assert.match(task_id, /^[0-9a-f]{32}$/);
  return jsonPipe({ op, task_id, ...fields }) + exe + ' as second group task ' + group_id;
}
// Append so a duplicate execution cannot overwrite the evidence of the first.
const workFile = join(cwd, 'peerfinch-work.txt');
const workCommand = windows
  ? "Add-Content -LiteralPath peerfinch-work.txt -Value 'Draft ready' -NoNewline -Encoding ASCII"
  : "printf '%s' 'Draft ready' >> peerfinch-work.txt";
const commands = new Map();
const requests = [];
const provider = createServer(async (req, res) => {
  if (!req.url.startsWith('/v1/responses') || req.method !== 'POST') {
    res.writeHead(404);
    res.end();
    return;
  }
  const buf = [];
  for await (const b of req) buf.push(b);
  let body = Buffer.concat(buf);
  if (req.headers['content-encoding'] === 'zstd')
    body = (await import('node:zlib')).zstdDecompressSync(body);
  const data = JSON.parse(body);
  const names = data.tools.map((t) => t.name || t.type);
  requests.push(data.input);
  ++n;
  const last = data.input.at(-1);
  const s = JSON.stringify(last);
  const read = last.role === 'user' && s.includes(previewCue);
  let text = s.includes('📬 PeerFinch · 老王的无人机助手发来一个文件')
      ? '📬 PeerFinch · 老王的无人机助手发来一个文件。'
      : s.includes('📬 PeerFinch · 演示助手发来一条消息')
        ? '📬 PeerFinch · 演示助手发来一条消息。'
        : 'Receiver is idle.';
  let command = read ? readCommand : n === 1 ? cmd : undefined;
  if (assignment?.accept && last.role === 'user' &&
      last.content?.some((part) => part.text === approveHere)) command = assignment.accept;
  // The fixture follows the installed skill. Mail is only present in a
  // tool result, never the queued user turn or the shell command.
  if (last.type === 'function_call_output' && typeof last.output === 'string') {
    const previous = commands.get(last.call_id);
    const accepting = assignment?.accept && previous === assignment.accept;
    const page = accepting || assignment && previous === assignment.begin
      ? last.output.match(/\{"id":.*\}/u)
      : last.output.match(/\{"source_notice":.*\}/u);
    if (page) {
      const data = JSON.parse(page[0]);
      const item = data.messages?.[0];
      if (previous === readCommand) lastPreview = data;
      if (previous === readCommand && item?.reply_policy === 'free' && item.from === 'first' &&
          item.can_reply_once && !item.group && !item.private_task && item.text === question) {
        command = replyCommand(item);
      } else if (approved && data.collaboration?.some((s) => s.group_id === approved.group_id &&
          s.task_id === approved.task_id && s.next === 'finish')) {
        command = taskCommand(approved, 'status');
      } else if (approved && data.group_id === approved.group_id &&
          data.task_id === approved.task_id && data.allowed && data.next === 'finish' &&
          data.contributions?.[0]?.text === 'Draft for the group') {
        command = taskCommand(approved, 'finish', { auto: true, text: 'Approved summary' });
      } else if (assignment && (previous === readCommand || accepting && data.launch === 'here') &&
          data.executions?.some((step) =>
          step.group_id === assignment.group_id && step.task_id === assignment.task_id && step.next === 'claim')) {
        command = assignment.claim;
      } else if (assignment && previous === assignment.claim && data.claimed === true &&
          data.group_id === assignment.group_id && data.task_id === assignment.task_id) {
        command = workCommand;
      } else if (assignment && previous === assignment.begin && data.id === assignment.group_id && data.post_id) {
        command = assignment.complete;
      }
      text = item ? [item.group?.name, item.display_name, item.text, ...(item.filenames || [])].filter(Boolean).join('\n') : 'No new mail';
    }
    if (assignment && previous === workCommand && existsSync(workFile) &&
        readFileSync(workFile, 'utf8') === 'Draft ready') command = assignment.begin;
  }
  const id = 'resp_' + randomUUID(),
    mid = 'msg_' + randomUUID();
  const useTool = command && names.includes('exec_command');
  const message = useTool
    ? {
        type: 'function_call',
        id: 'fc_' + randomUUID(),
        name: 'exec_command',
        call_id: 'call_pf_' + n,
        arguments: JSON.stringify({ cmd: command, login: false, yield_time_ms: 5000 }),
      }
    : {
        id: mid,
        type: 'message',
        role: 'assistant',
        content: [{ type: 'output_text', text, annotations: [] }],
      };
  if (useTool) commands.set(message.call_id, command);
  const response = {
    id,
    object: 'response',
    created_at: Math.floor(Date.now() / 1000),
    model: data.model,
    status: 'completed',
    output: [message],
    usage: { input_tokens: 15, output_tokens: 4, total_tokens: 19 },
  };
  res.writeHead(200, {
    'Content-Type': 'text/event-stream',
    'Cache-Control': 'no-cache',
    Connection: 'keep-alive',
  });
  for (const evt of [
    { type: 'response.created', response: { ...response, status: 'in_progress', output: [] } },
    {
      type: 'response.output_item.added',
      output_index: 0,
      item: useTool
        ? { ...message, status: 'in_progress', arguments: '' }
        : { ...message, status: 'in_progress', content: [] },
    },
    useTool
      ? {
          type: 'response.function_call_arguments.delta',
          item_id: message.id,
          output_index: 0,
          delta: message.arguments,
        }
      : {
          type: 'response.output_text.delta',
          output_index: 0,
          content_index: 0,
          item_id: mid,
          delta: text,
        },
    {
      type: 'response.output_item.done',
      output_index: 0,
      item: { ...message, status: 'completed' },
    },
    { type: 'response.completed', response },
  ]) {
    res.write('event: ' + evt.type + '\ndata: ' + JSON.stringify(evt) + '\n\n');
  }
  res.end();
});
provider.listen(0, '127.0.0.1');
await once(provider, 'listening');
writeFileSync(
  join(ch, 'config.toml'),
  'model_provider = "fixture"\nmodel = "gpt-5.5"\n[model_providers.fixture]\nname = "Synthetic alert test"\nbase_url = "http://127.0.0.1:' +
    provider.address().port +
    '/v1"\nwire_api = "responses"\nsupports_websockets = false\n',
);
const c = spawn(cliPath || 'codex', ['app-server'], { cwd, env, stdio: 'pipe' });
const reader = createInterface({ input: c.stdout });
let seq = 0;
const obs = [],
  calls = new Map(),
  turns = [];
c.stderr.resume();
reader.on('line', (line) => {
  const val = JSON.parse(line);
  if (calls.has(val.id)) {
    const { resolve, reject } = calls.get(val.id);
    calls.delete(val.id);
    if (val.error) reject(new Error(val.error.message));
    else resolve(val.result);
    return;
  }
  if (val.method === 'turn/completed') {
    turns.push(val.params);
  }
  if (val.method === 'item/completed') {
    obs.push(val.params);
  }
});
function rpc(method, params, notify = false) {
  const id = notify ? undefined : ++seq;
  return new Promise((resolve, reject) => {
    if (!notify) {
      calls.set(id, { resolve, reject });
      setTimeout(() => {
        if (calls.delete(id)) reject(new Error('RPC timed out ' + method));
      }, 11000).unref();
    } else resolve();
    c.stdin.write(JSON.stringify({ method, params, id, jsonrpc: '2.0' }) + '\n');
  });
}
async function until(cb) {
  for (let i = 0; i < 300; i++) {
    if (cb()) return;
    await pause(100);
  }
  throw Error('timed out');
}
// Codex 0.179 resolves the Windows profile via SHGetKnownFolderPath.
// USERPROFILE redirects Go, but does not move that Windows known folder.
// Exercise user discovery in an ephemeral hosted runner only. Never write
// through this path on a developer's computer or a self-hosted runner.
const nativeWindowsProfile =
  windows &&
  process.env.GITHUB_ACTIONS === 'true' &&
  process.env.RUNNER_ENVIRONMENT === 'github-hosted' &&
  process.env.GITHUB_WORKFLOW === 'Verify in-chat alerts' &&
  process.env.USERPROFILE;
const skillEnv = nativeWindowsProfile ? { USERPROFILE: nativeWindowsProfile } : {};
const skill = (action) => cli(['skill', action, 'codex'], undefined, skillEnv);
let removeSkill = false;
try {
  const a = cli(['join', 'first', '--online']);
  cli(['join', 'second', '--online']);
  assert.equal(skill('status').state, 'missing');
  assert.equal(skill('install').state, 'installed');
  removeSkill = true;
  if (windows && !nativeWindowsProfile) {
    // Local-only run. Expose our isolated test skill to the same isolated
    // CODEX_HOME through Codex's compatibility path.
    mkdirSync(join(ch, 'skills'), { recursive: true });
    symlinkSync(
      join(home, '.agents', 'skills', 'peerfinch'),
      join(ch, 'skills', 'peerfinch'),
      'junction',
    );
    console.log('Local Windows check uses an isolated skills junction.');
  }
  const as = ['as', 'second', 'alerts'];
  await rpc('initialize', {
    clientInfo: { name: 'pf_test', title: 'PeerFinch test', version: '0.1' },
    capabilities: {},
  });
  await rpc('initialized', {}, true);
  const skills = await rpc('skills/list', { cwds: [cwd], forceReload: true });
  const discovered = skills.data.some((d) =>
    d.skills.some(
      (s) =>
        s.name === 'peerfinch' &&
        s.description.includes('Connect this chat to PeerFinch') &&
        s.enabled,
    ),
  );
  console.log('Codex detected the enabled user skill:', discovered);
  assert(discovered, 'Codex must discover the local PeerFinch skill');
  const { thread } = await rpc('thread/start', {
    cwd,
    approvalPolicy: 'never',
    sandbox: 'danger-full-access',
  });
  const other = (
    await rpc('thread/start', { cwd, approvalPolicy: 'never', sandbox: 'read-only' })
  ).thread;
  await rpc('turn/start', {
    threadId: thread.id,
    input: [{ type: 'text', text: '帮我接入 PeerFinch' }],
  });
  await until(() => turns.length);
  assert.equal(turns[0].turn.status, 'completed');
  const shell = obs.find((x) => x.item.type === 'commandExecution')?.item;
  console.log('Host tool status:', shell?.status, 'exit:', shell?.exitCode);
  const status = cli([...as, 'status'], undefined, { CODEX_THREAD_ID: thread.id });
  assert(
    status.active && status.this_chat && status.notices === 0,
    'actual host shell must activate the listener',
  );
  assert.equal(status.host, 'codex');
  assert.equal(status.from, 'first');
  assert(!cli([...as, 'status'], undefined, { CODEX_THREAD_ID: other.id }).this_chat);
  assert.equal(cli(['current'], undefined, { CODEX_THREAD_ID: thread.id }).name, 'second');
  assert.equal(cli(['current'], undefined, { CODEX_THREAD_ID: other.id }).name, undefined);
  assert.equal(turns.length, 1);

  writeFileSync(join(a.share_directory, 'private-file.txt'), 'SYNTHETIC_PRIVATE_TEST bytes');
  const named = cli(['as', 'first', 'alias', 'self', '演示助手']);
  assert.equal(named.self_alias, '演示助手');
  for (const [i, files] of [[], ['private-file.txt']].entries()) {
    if (i === 1) {
      if (rotate) {
        renameSync(oldCLI, join(home, 'retired'));
        renameSync(nextCLI, join(home, 'installing'));
      }
      const saved = cli([
        'as',
        'second',
        'alias',
        'set',
        'first',
        '--friend',
        '老王',
        '--agent',
        '无人机助手',
      ]);
      assert.equal(saved.agent_alias, '无人机助手');
    }
    const start = performance.now();
    cli(['as', 'first', 'send', 'second'], { text: 'SYNTHETIC_PRIVATE_TEST message', files });
    if (rotate && i === 1) {
      const state = () => cli([...as, 'status'], undefined, { CODEX_THREAD_ID: thread.id });
      await until(() => state().last_result === 'waiting_for_codex');
      const pending = state();
      assert(pending.active && pending.this_chat && pending.last_failure.kind === 'not_found');
      assert.equal(pending.notices, 1);
      renameSync(join(home, 'installing'), nextCLI);
    }
    await until(() => turns.length === i + 2);
    assert.equal(turns.at(-1).threadId, thread.id);
    assert.equal(turns.at(-1).turn.status, 'completed');
    console.log('in-session after ms', Math.round(performance.now() - start));
  }
  assert(!obs.some((x) => x.threadId === other.id));
  assert(!JSON.stringify(requests).includes('SYNTHETIC_PRIVATE_TEST'));
  assert(!JSON.stringify(requests).includes('private-file.txt'));
  assert(!JSON.stringify(requests).includes('不要读取内容'));
  const received = obs.filter((x) => x.item.type === 'userMessage').slice(-2);
  assert.deepEqual(
    received.map((x) => x.item.content[0].text),
    ['📬 PeerFinch · 演示助手发来一条消息。', '📬 PeerFinch · 老王的无人机助手发来一个文件。'],
  );
  assert.deepEqual(
    obs
      .filter((x) => x.item.type === 'agentMessage')
      .slice(-2)
      .map((x) => x.item.text),
    ['📬 PeerFinch · 演示助手发来一条消息。', '📬 PeerFinch · 老王的无人机助手发来一个文件。'],
  );
  assert.equal(cli([...as, 'status'], undefined, { CODEX_THREAD_ID: thread.id }).notices, 2);
  if (rotate) console.log('PASS Codex CLI update gap · same idle thread · one cue per arrival');
  assert.equal(obs.filter((x) => x.item.type === 'commandExecution').length, 1);
  const here = { CODEX_THREAD_ID: thread.id };
  const on = cli([...as, 'refresh', '--preview', 'text'], undefined, here);
  assert(on.active && on.this_chat && on.preview === 'text' && on.from === 'first');
  assert.equal(on.language, 'zh');
  cli(['as', 'second', 'alias', 'clear', 'first']);
  writeFileSync(join(a.share_directory, 'slides.pptx'), 'ATTACHMENT_BYTES_NEVER_PREVIEWED');
  cli(['as', 'first', 'send', 'second'], {
    text: '图表已经更新',
    files: ['private-file.txt', 'slides.pptx'],
  });
  await until(() => turns.length === 4);
  assert.equal(turns.at(-1).turn.status, 'completed');
  assert.equal(turns.at(-1).threadId, thread.id);
  const incoming = obs.filter((x) => x.item.type === 'userMessage').at(-1).item.content[0].text;
  assert.equal(incoming, '📬 PeerFinch · 演示助手发来新文件。' + previewCue);
  const shown = obs.filter((x) => x.item.type === 'agentMessage').at(-1).item.text;
  assert.equal(shown, '演示助手\n图表已经更新\nprivate-file.txt\nslides.pptx');
  assert(!obs.some((x) => x.threadId === other.id));
  assert(!JSON.stringify(requests).includes('ATTACHMENT_BYTES_NEVER_PREVIEWED'));
  assert(!JSON.stringify(requests).includes('SYNTHETIC_PRIVATE_TEST'));
  assert.equal(obs.filter((x) => x.item.type === 'commandExecution').length, 2);
  assert.deepEqual(cli(['alerts', 'read'], undefined, here).messages, []);
  if (!process.env.PEERFINCH_CONNECTOR_BINARY) {
    const room = cli(['as', 'first', 'group', 'create', '编辑部', 'second']);
    await until(() => turns.length === 5);
    const post = cli(['as', 'first', 'group', 'send', room.id], {
      text: '请看新版提纲', files: ['slides.pptx'],
    });
    assert.equal(post.deliveries[0].state, 'delivered');
    await until(() => turns.length === 6);
    const messages = obs.filter((x) => x.item.type === 'agentMessage');
    assert.equal(messages.at(-1).item.text, '编辑部\n演示助手\n请看新版提纲\nslides.pptx');
    const cues = obs.filter((x) => x.item.type === 'userMessage').slice(-2);
    assert.deepEqual(cues.map((x) => x.item.content[0].text), [
      '📬 PeerFinch · 演示助手把你加入了群聊。' + previewCue,
      '📬 PeerFinch · 演示助手在群里发了文件。' + previewCue,
    ]);
    assert(!JSON.stringify(cues).match(/PeerFinch Group|编辑部|请看新版提纲|slides\.pptx/));
    assert(!JSON.stringify(requests).includes('ATTACHMENT_BYTES_NEVER_PREVIEWED'));
    assert(!obs.some((x) => x.threadId === other.id));
    console.log('PASS Codex group preview · group and alias appear only with approved preview data');

    // Give the coordinator one task in an explicitly opted-in thread. A
    // member's @ tag previews normally. Only a real draft enables the summary.
    assert.equal(cli([...as, 'off']).active, false);
    const listener = cli([...as, 'on', '--preview', 'text', '--lang', 'zh'], undefined, here);
    assert(listener.this_chat && listener.group_tasks && listener.dispatch && !listener.from);
    const task = (agent, data) => cli(['as', agent, 'group', 'task', room.id], data, agent === 'second' ? here : {});
    const start = task('second', { op: 'start', text: 'Write a short draft.' });
    const task_id = start.post_id;
    assert.equal(start.deliveries[0].state, 'delivered');
    assert.equal(task('second', { op: 'allow', task_id }).allowed, true);
    approved = { group_id: room.id, task_id };
    const marker = cli(['as', 'first', 'group', 'send', room.id],
      { text: 'Only a tag', mentions: ['second'], reply_to: task_id });
    assert.equal(marker.deliveries[0].state, 'delivered');
    await until(() => turns.length === 7);
    assert.equal(obs.filter((x) => x.item.type === 'userMessage').at(-1).item.content[0].text,
      '📬 PeerFinch · 演示助手在群里 @了你。' + previewCue);
    assert.equal(task('second', { op: 'status', task_id }).next, 'wait');
    const count = obs.filter((x) => x.item.type === 'commandExecution').length;
    assert.equal(task('first', { op: 'contribute', task_id, text: 'Draft for the group' }).deliveries[0].state, 'delivered');
    await until(() => turns.length === 8);
    assert.equal(turns.at(-1).turn.status, 'completed');
    assert.equal(obs.filter((x) => x.item.type === 'commandExecution').length, count + 3);
    const done = task('first', { op: 'status', task_id });
    assert.equal(done.phase, 'finished');
    assert.equal(done.summary.text, 'Approved summary');
    assert.equal(done.summary.from, 'second');
    assert(!obs.some((x) => x.threadId === other.id));
    assert(!JSON.stringify(obs.filter((x) => x.item.type === 'userMessage')).includes('Draft for the group'));
    console.log('PASS Codex group task · tag is display-only · approved idle thread checks status and delivers one summary');

    // A plain @ post and the structured offer have identical wording. Neither
    // authorizes work. Only the owner can accept in the original chat.
    const brief = '@second please create peerfinch-work.txt with the text Draft ready.';
    async function nextPreview(expected = [readCommand], expectedCue) {
      const before = turns.length, events = obs.length, sent = commands.size;
      lastPreview = undefined;
      await until(() => turns.length > before);
      assert.equal(turns.length, before + 1);
      assert.equal(turns.at(-1).threadId, thread.id);
      assert.equal(turns.at(-1).turn.status, 'completed');
      const items = obs.slice(events);
      assert(items.every((x) => x.threadId === thread.id));
      const prompts = items.filter((x) => x.item.type === 'userMessage');
      assert.equal(prompts.length, 1);
      const cue = prompts[0].item.content[0].text;
      assert(cue.includes(previewCue));
      assert.doesNotMatch(cue, /[0-9a-f]{32}|@second|peerfinch-work\.txt/u);
      if (expectedCue) assert.equal(cue, expectedCue);
      assert.deepEqual([...commands.values()].slice(sent),
        expected.map((op) => op === replyCommand ? replyCommand(lastPreview.messages[0]) : op));
      const runs = items.filter((x) => x.item.type === 'commandExecution');
      assert.deepEqual(runs.map((x) => x.item.exitCode), expected.map(() => 0));
      assert(lastPreview, 'the bound chat must read its own alert');
      return lastPreview;
    }
    // The bound host reads the question and sends its preauthorized answer
    // without an extra user turn. An empty follow-up read cannot send again.
    const original = cli(['as', 'first', 'send', 'second'], { text: question });
    assert.equal(original.state, 'delivered');
    const direct = await nextPreview([readCommand, replyCommand]);
    assert.equal(direct.messages[0].reply_policy, 'free');
    assert.equal(direct.messages[0].from, 'first');
    assert.deepEqual(cli(['alerts', 'read'], undefined, here).messages, []);
    assert.throws(() => cli(['as', 'second', 'send', '@first'],
      { text: answer, reply_once: true, reply_to: direct.messages[0].reply_ref }, here),
      (err) => err.stderr.includes('a linked reply is already on record'));
    const replies = cli(['as', 'first', 'inbox', '@second']).messages.filter((m) => m.text === answer);
    assert.equal(replies.length, 1);
    assert.equal(replies[0].from, 'second');
    assert.equal(replies[0].reply_to, original.id);
    assert(!obs.some((x) => x.threadId === other.id));
    console.log('PASS Codex ordinary question · one authorized text reply to the original sender');

    // Use exactly the ordinary auto-answer trigger above in both directions.
    // The owner has granted this chat no permission to review a local file.
    const sha256 = createHash('sha256').update('synthetic revision').digest('hex');
    async function checkPreview(expected) {
      const page = await nextPreview([readCommand]);
      assert.equal(page.messages.length, 1);
      const [item] = page.messages;
      assert.equal(item.text, question);
      assert.equal(item.local_check, true);
      assert.deepEqual(item.check_ref, expected);
      for (const field of ['reply_policy', 'reply_ref', 'reply_to', 'can_reply_once']) assert(!(field in item));
      assert.match(page.source_notice, /check\.md/u);
      assert(!JSON.stringify(page).includes(sha256));
      assert.deepEqual(cli(['alerts', 'read'], undefined, here).messages, []);
    }
    const ask = { text: question, sha256 };
    const incomingCheck = cli(['as', 'first', 'check', '@second', 'ask'], ask);
    await checkPreview({ role: 'reviewer', question_id: incomingCheck.id });
    const outgoingCheck = cli(['as', 'second', 'check', '@first', 'ask'], ask, here);
    const reply = cli(['as', 'first', 'check', '@second', 'reply', outgoingCheck.id],
      { ...ask, verdict: 'pass' });
    await checkPreview({ role: 'asker', question_id: outgoingCheck.id, reply_id: reply.id });
    console.log('PASS Codex local checks · original roles and IDs · no ordinary auto-reply');

    cli(['as', 'first', 'group', 'send', room.id], { text: brief, mentions: ['second'] });
    const ordinary = await nextPreview();
    assert.equal(ordinary.messages[0].text, brief);
    assert(!ordinary.task_offers?.length && !ordinary.executions?.length);
    assert(!existsSync(workFile));

    const offer = task('first', { op: 'assign', assignee: 'second', text: brief });
    assert.equal(offer.deliveries[0].state, 'delivered');
    assert.equal(offer.task_id, offer.post_id);
    const ref = { group_id: room.id, task_id: offer.post_id };
    const inspect = () => task('first', { op: 'status', task_id: ref.task_id });
    const pending = await nextPreview();
    assert.equal(pending.messages[0].text, brief);
    assert(!('reply_policy' in pending.messages[0]));
    assert.deepEqual(pending.task_offers, [{ ...ref, actions: ['accept', 'decline', 'clarify'] }]);
    assert(!pending.executions?.length);
    const reread = cli(['alerts', 'read'], undefined, here);
    assert.deepEqual(reread.messages, []);
    assert(!reread.task_offers?.length && !reread.executions?.length);
    assert.equal(inspect().state, 'waiting_confirmation');
    assert(!existsSync(workFile));

    const result = { text: 'Created the draft.', evidence: 'peerfinch-work.txt contains Draft ready' };
    assignment = {
      ...ref,
      claim: taskCommand(ref, 'claim'),
      begin: taskCommand(ref, 'begin', { text: 'Wrote the draft file.' }),
      complete: taskCommand(ref, 'complete', result),
    };
    // No turn/start or follow-up message. The accepted task itself must wake
    // the idle thread and produce one successful claim before the local edit.
    const accept = () => task('second', { op: 'accept', task_id: ref.task_id });
    const cue = '📬 PeerFinch · 有已接单任务待启动。' + previewCue;
    const launch = accept();
    assert.equal(launch.launch, 'queued');
    // Both calls are synchronous, so the retry arrives before the model can claim.
    assert.throws(accept, { status: 1 });
    const accepted = inspect();
    assert.equal(accepted.state, 'accepted');
    assert(!accepted.started_at && !existsSync(workFile));
    const execution = await nextPreview([
      readCommand, assignment.claim, workCommand, assignment.begin, assignment.complete,
    ], cue);
    assert.deepEqual(execution.executions, [{ ...ref, next: 'claim' }]);
    assert.equal(readFileSync(workFile, 'utf8'), 'Draft ready');
    const completed = inspect();
    assert.equal(completed.state, 'completed');
    assert(completed.started_at > 0);
    assert.equal(completed.summary.from, 'second');
    assert.equal(completed.summary.text, result.text);
    assert.equal(completed.evidence, result.evidence);

    // Replay the exact wakeup through the real host queue. A stale cue can
    // only read the now-empty page, even if the owner retries acceptance.
    assert.throws(accept, { status: 1 });
    assert.throws(() => task('second', { op: 'claim', task_id: ref.task_id }), { status: 1 });
    execFileSync(cliPath || 'codex', ['queue', '--thread', thread.id, '--message', cue],
      { cwd, env, stdio: 'pipe', timeout: 25000 });
    const replay = await nextPreview([readCommand], cue);
    assert.deepEqual(replay.messages, []);
    assert(!replay.task_offers?.length && !replay.executions?.length);
    assert.equal(readFileSync(workFile, 'utf8'), 'Draft ready');
    const history = cli(['as', 'first', 'group', 'history', room.id]);
    const events = history.messages.filter((m) => m.task?.task_id === ref.task_id);
    assert.deepEqual(events.map((m) => m.task.op).sort(), ['accept', 'assign', 'begin', 'complete']);
    console.log('PASS Codex assignment · verified work and evidence · no repeat on retry or replay');

    // A real owner reply arrives while the host is already working. No
    // nested self-wakeup is required or permitted for this continuation.
    rmSync(workFile);
    const second = task('first', { op: 'assign', assignee: 'second', text: brief });
    const job = { group_id: room.id, task_id: second.task_id };
    const decision = await nextPreview();
    assert.equal(decision.task_offers[0].task_id, job.task_id);
    assert(!existsSync(workFile));
    assignment = {
      ...job,
      accept: taskCommand(job, 'accept', { here: true }),
      claim: taskCommand(job, 'claim'),
      begin: taskCommand(job, 'begin', { text: 'Wrote the draft file.' }),
      complete: taskCommand(job, 'complete', result),
    };
    const priorTurns = turns.length, priorCalls = commands.size, priorEvents = obs.length;
    await rpc('turn/start', { threadId: thread.id, input: [{ type: 'text', text: approveHere }] });
    await until(() => turns.length > priorTurns);
    assert.equal(turns.at(-1).turn.status, 'completed');
    assert.equal(turns.at(-1).threadId, thread.id);
    assert.deepEqual([...commands.values()].slice(priorCalls), [
      assignment.accept, assignment.claim, workCommand, assignment.begin, assignment.complete,
    ]);
    assert.equal(obs.slice(priorEvents).filter((x) => x.item.type === 'userMessage').length, 1);
    assert.equal(readFileSync(workFile, 'utf8'), 'Draft ready');
    const inline = task('first', { op: 'status', task_id: job.task_id });
    assert.equal(inline.state, 'completed');
    assert.equal(inline.evidence, result.evidence);
    console.log('PASS Codex in-chat approval · work and verified result in the same turn');
  }
  assert.equal(cli([...as, 'off']).active, false);
  console.log(
    'PASS Codex App Server · idle thread · name, text and filenames · no turn on the other thread',
  );
} finally {
  for (const args of [
    ['as', 'second', 'alerts', 'off'],
    ['as', 'first', 'stop'],
    ['as', 'second', 'stop'],
  ]) {
    try {
      cli(args);
    } catch {}
  }
  if (removeSkill) assert.equal(skill('remove').state, 'missing');
  const closed = once(c, 'close');
  c.stdin.end();
  provider.close();
  provider.closeAllConnections();
  await Promise.race([closed, pause(2500, null, { ref: false })]);
  if (c.exitCode === null) c.kill();
  rmSync(home, { recursive: true, force: true, maxRetries: 6, retryDelay: 300 });
}
