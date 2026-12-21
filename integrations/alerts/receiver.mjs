// One owner-selected chat. No HTTP listener, model polling, shell or inbox
// content. Accept only an arrival kind and names chosen by the local owner.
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

export function listen(options, receive, stopped) {
  if (options?.enabled !== true) return () => {};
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
  const args = ['as', self, 'alerts', 'stream', '--format', 'notice', '--lifetime', 'stdin'];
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
    const title = formatNotice(line, options);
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
