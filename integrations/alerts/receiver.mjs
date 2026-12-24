// One owner-selected chat. Model-facing adapters can receive only an arrival
// kind and owner labels. Only display-only UI adapters can opt into previews.
import { spawn } from 'node:child_process';
import { Buffer } from 'node:buffer';
import { isAbsolute, basename, dirname } from 'node:path';
import { createInterface } from 'node:readline';
import { lstatSync } from 'node:fs';

const handle = /^[a-z][a-z0-9_-]{0,30}$/;
const namePattern =
  /^[\p{L}\p{Nd}][\p{L}\p{Nd}\p{Mn}\p{Mc}]*(?:[ _·-][\p{L}\p{Nd}][\p{L}\p{Nd}\p{Mn}\p{Mc}]*)*$/u;
function localName(value) {
  return (
    typeof value === 'string' &&
    [...value].length <= 32 &&
    value === value.normalize('NFC') &&
    !/[\u034f\u115f\u1160\u3164\uffa0\p{Variation_Selector}]/u.test(value) &&
    namePattern.test(value)
  );
}

export function formatNotice(line, options) {
  if (line.length > 1024) return;
  let item;
  try {
    item = JSON.parse(line);
  } catch {
    return;
  }
  if (
    !item ||
    !['message', 'file'].includes(item.kind) ||
    Object.keys(item).some(
      (key) =>
        key !== 'kind' &&
        (!['friend_alias', 'agent_alias'].includes(key) || !localName(item[key])),
    )
  )
    return;
  const zh = options.lang === 'zh';
  const file = item.kind === 'file';
  const sender =
    options.showAliases === false
      ? ''
      : [item.friend_alias, item.agent_alias].filter(Boolean).join(zh ? '的' : ' · ');
  if (sender) {
    if (zh) return sender + (file ? '发来一个文件' : '发来一条消息');
    return sender + (file ? ' sent a file' : ' sent a message');
  }
  if (zh) return file ? '收到新文件' : '收到新消息';
  return file ? 'New file' : 'New message';
}

// UI text never enters a prompt. Strip controls before terminal rendering,
// including escape sequences, directional overrides and embedded line breaks.
function lineText(value) {
  return value.replace(/[\p{Cc}\p{Cf}\p{Zl}\p{Zp}]+/gu, ' ').trim();
}

// These fields label an existing group post in the UI. They never select
// a session, change delivery, or request a model turn.
const taskLabels = new Map([
  ['start', ['Task started', '发起任务']],
  ['contribute', ['Contribution', '提交成果']],
  ['review', ['Review', '互评']],
  ['finish', ['Task finished', '任务完成']],
  ['cancel', ['Task cancelled', '任务取消']],
  ['assign', ['Assigned to', '派单给']],
  ['accept', ['Task accepted', '已接单']],
  ['decline', ['Task declined', '已拒绝接单']],
  ['clarify', ['Question about the task', '任务待澄清']],
  ['begin', ['Work started', '已开始执行']],
  ['progress', ['Progress update', '进度更新']],
  ['block', ['Task blocked', '任务受阻']],
  ['complete', ['Result submitted', '已交付']],
  ['assist', ['Additional findings', '补充成果']],
]);
function validMentions(mentions) {
  if (!Array.isArray(mentions) || mentions.length > 15) return false;
  const seen = new Set();
  let selfMentioned = false;
  for (const mention of mentions) {
    if (!mention || typeof mention !== 'object' || Array.isArray(mention) ||
        Object.keys(mention).some((k) => !['name', 'display_name', 'self'].includes(k)))
      return false;
    const { name, display_name: label, self } = mention;
    if (typeof name !== 'string' || !handle.test(name) || seen.has(name) ||
        (self !== undefined && typeof self !== 'boolean') || (self && selfMentioned)) return false;
    if (self) selfMentioned = true;
    if (label !== undefined) {
      if (typeof label !== 'string' || label.length > 160) return false;
      // A local display name can combine a friend alias and an agent alias.
      const parts = label.split(' · ');
      if (parts.length > 2 || !parts.every(localName)) return false;
    }
    seen.add(name);
  }
  return true;
}
function validTask(task) {
  if (!task || typeof task !== 'object' || Array.isArray(task) ||
      !taskLabels.has(task.op) || typeof task.task_id !== 'string' || !/^[a-f0-9]{32}$/.test(task.task_id))
    return false;
  const { op, role, review, assignee, evidence } = task;
  // The stream contains the original post only. Execution grants, choices
  // and local status fields belong to the bound chat, never this adapter.
  if (op === 'assign' && (typeof assignee !== 'string' || !handle.test(assignee)))
    return false;
  if (op === 'complete' && (typeof evidence !== 'string' || Buffer.byteLength(evidence) > 2048 ||
      !/[^\p{White_Space}]/u.test(evidence) || /\p{Cs}/u.test(evidence)))
    return false;
  return Object.keys(task).every((k) => k === 'op' || k === 'task_id' ||
    (op === 'start' && (k === 'role' || k === 'review')) ||
    (op === 'assign' && (k === 'assignee' || k === 'role')) ||
    (op === 'complete' && k === 'evidence')) &&
    (review === undefined || typeof review === 'boolean') &&
    (role === undefined || (typeof role === 'string' && role.length <= 480 &&
      [...role].length <= 240 && /[^\p{White_Space}]/u.test(role) && !/\p{Cs}/u.test(role)));
}
function roleLabel(role, zh) {
  const text = zh && role === 'Contribute to the shared brief' ? '按任务说明提交成果' : lineText(role);
  return text ? (zh ? '你的分工：' : 'Your role: ') + text : '';
}
export function formatPreview(line, options) {
  if (options?.preview !== 'text' || line.length > 12 * 1024 * 1024) return;
  let page;
  try {
    page = JSON.parse(line);
  } catch {
    return;
  }
  if (!Array.isArray(page?.messages) || !page.messages.length || page.messages.length > 100)
    return;
  const rows = [];
  for (const item of page.messages) {
    if (!item || typeof item !== 'object' || Array.isArray(item) ||
        Object.keys(item).some((k) => !['from', 'display_name', 'text', 'filenames', 'group'].includes(k)))
      return;
    const { from, display_name: name, text = '', filenames = [] } = item;
    if (
      (name !== undefined && (typeof name !== 'string' || name.length > 160)) ||
      (from !== undefined && (typeof from !== 'string' || !handle.test(from))) ||
      typeof text !== 'string' || text.length > 16384 ||
      !Array.isArray(filenames) || filenames.length > 4 ||
      filenames.some((f) => typeof f !== 'string' || !f || f.length > 160 ||
        /[\/\\:\p{Cc}\p{Cf}]/u.test(f)) ||
      (!text && !filenames.length)
    )
      return;
    const group = item.group;
    if (group !== undefined && (
      !group || !localName(group.name) || typeof group.id !== 'string' || !/^[a-f0-9]{32}$/.test(group.id) ||
      !Number.isSafeInteger(group.revision) || group.revision <= 0 ||
      !['post','roster','leave','close'].includes(group.kind) ||
      (group.mentions !== undefined && (group.kind !== 'post' || !validMentions(group.mentions))) ||
      (group.task !== undefined && (group.kind !== 'post' ||
        filenames.length || group.title !== undefined || group.parents !== undefined || !validTask(group.task))) ||
      Object.keys(group).some((k) =>
        !['name','id','revision','kind','post_id','title','parents','reply_to','mentions','task'].includes(k))
    )) return;
    const visible = options.showAliases !== false;
    const zh = options.lang === 'zh';
    const room = visible && group ? '[' + group.name + ']' : '';
    const sender = visible && name ? lineText(name) : '';
    const task = visible && group?.task;
    const label = task ? taskLabels.get(task.op)[zh ? 1 : 0] : '';
    const assignee = task?.assignee ? ' @' + task.assignee +
      (task.role ? (zh ? '（你）' : ' (you)') : '') : '';
    const role = task?.op === 'start' && task.role ? roleLabel(task.role, zh) : '';
    const review = task?.review ? (zh ? '互评一轮' : 'One round of peer review') : '';
    const mentions = visible && group?.mentions ? group.mentions.map((m) =>
      '@' + (m.display_name || m.name) + (m.self ? (zh ? '（你）' : ' (you)') : ''),
    ).join(' ') : '';
    const body = lineText(text);
    const proof = task?.evidence ? lineText(task.evidence) : '';
    const evidence = proof ? (zh ? '验证依据：' : 'Evidence: ') + proof : '';
    const header = [room, sender, label + assignee, mentions, role, review, body, evidence].filter(Boolean).join(' · ');
    if (header) rows.push(header);
    for (const filename of filenames) rows.push('• ' + lineText(filename));
  }
  return rows.join('\n') || undefined;
}

export function listen(options, receive, stopped) {
  return start(options, receive, stopped, false);
}

// Keep this separate from listen() so a config option can never make a
// user-role, system event or follow-up adapter forward untrusted mail.
export function listenUI(options, receive, stopped) {
  return start(options, receive, stopped, true);
}

function start(options, receive, stopped, ui) {
  if (options?.enabled !== true) return () => {};
  const preview = options.preview === 'text';
  if (preview && !ui || ![undefined, 'off', 'text'].includes(options.preview))
    throw new Error('Text previews require a display-only adapter.');
  const { binary, self, from } = options;
  if (
    (options.showAliases !== undefined && typeof options.showAliases !== 'boolean') ||
    typeof binary !== 'string' ||
    !isAbsolute(binary) ||
    !/^peerfinch(\.exe)?$/i.test(basename(binary)) ||
    !lstatSync(binary).isFile() ||
    typeof self !== 'string' ||
    !handle.test(self) ||
    (from !== undefined && (typeof from !== 'string' || !handle.test(from)))
  ) {
    throw new Error('Use the verified absolute PeerFinch path and exact local handles.');
  }
  const args = ['as', self, 'alerts', 'stream', '--lifetime', 'stdin'];
  if (preview) args.push('--preview', 'text');
  else args.push('--format', 'notice');
  if (from) args.push('--from', '@' + from);
  if (options.showAliases === false) args.push('--names', 'off');
  const keys = [
    'HOME',
    'USERPROFILE',
    'LOCALAPPDATA',
    'APPDATA',
    'XDG_CONFIG_HOME',
    'SYSTEMROOT',
    'WINDIR',
    'TEMP',
    'TMP',
    'TMPDIR',
    'PEERFINCH_ACCOUNT_ORIGIN',
  ];
  const env = Object.fromEntries(
    keys.filter((k) => process.env[k]).map((k) => [k, process.env[k]]),
  );
  const child = spawn(binary, args, {
    cwd: dirname(binary),
    env,
    shell: false,
    windowsHide: true,
    stdio: ['pipe', 'pipe', 'ignore'],
  });
  const lines = createInterface({ input: child.stdout, crlfDelay: Infinity });
  let closed = false;
  function close(failed) {
    if (closed) return;
    closed = true;
    lines.close();
    if (child.exitCode === null && !child.killed) child.kill();
    if (failed) stopped();
  }
  lines.on('line', (line) => {
    if (closed) return;
    const title = preview ? formatPreview(line, options) : formatNotice(line, options);
    if (!title) return close(true);
    Promise.resolve()
      .then(() => (closed ? undefined : receive(title)))
      .catch(() => close(true));
  });
  child.stdin.on('error', () => close(true));
  child.once('error', () => close(true));
  child.once('close', (code) => close(code !== 0));
  return () => close(false);
}
