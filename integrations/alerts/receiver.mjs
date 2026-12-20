// One owner-selected chat. No HTTP listener, model polling, shell or inbox
// content. The CLI outputs exactly "file" or "message" on a fresh delivery.
import { spawn } from 'node:child_process';
import { isAbsolute, basename, dirname } from 'node:path';
import { createInterface } from 'node:readline';
import { lstatSync } from 'node:fs';

const handle = /^[a-z][a-z0-9_-]{0,30}$/;
export function listen(options, receive, stopped) {
  if (options?.enabled !== true) return () => {};
  const { binary, self, from } = options;
  if (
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
  const args = ['as', self, 'alerts', 'stream', '--format', 'event', '--lifetime', 'stdin'];
  if (from) args.push('--from', from);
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
    if (line !== 'message' && line !== 'file') return close(true);
    // No extension API ever receives CLI output or arbitrary remote bytes.
    const title =
      options.lang === 'zh'
        ? line === 'file'
          ? '收到新文件'
          : '收到新消息'
        : line === 'file'
          ? 'New file'
          : 'New message';
    Promise.resolve()
      .then(() => (closed ? undefined : receive(title)))
      .catch(() => close(true));
  });
  child.stdin.on('error', () => close(true));
  child.once('error', () => close(true));
  child.once('close', (code) => close(code !== 0));
  return () => close(false);
}
