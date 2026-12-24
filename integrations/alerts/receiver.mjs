// One owner-selected chat. Model-facing adapters can receive only an arrival
// kind and owner labels. Only display-only UI adapters can opt into previews.
import { spawn } from 'node:child_process';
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
      !group || !localName(group.name) || !/^[a-f0-9]{32}$/.test(group.id) ||
      !Number.isSafeInteger(group.revision) || group.revision <= 0 ||
      !['post','roster','leave','close'].includes(group.kind) ||
      Object.keys(group).some((k) =>
        !['name','id','revision','kind','post_id','title','parents','reply_to'].includes(k))
    )) return;
    const room = options.showAliases !== false && group ? '[' + group.name + ']' : '';
    const sender = options.showAliases !== false && name ? lineText(name) : '';
    const body = lineText(text);
    const header = [room, sender, body].filter(Boolean).join(' · ');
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
