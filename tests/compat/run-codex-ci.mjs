// Manual hosts check. Use a clean CI machine with temporary profiles.
// Pin each native archive before extraction. Never run an npm postinstall.
import { execFileSync } from 'node:child_process';
import { createHash } from 'node:crypto';
import { join, basename } from 'node:path';
import { mkdtempSync, writeFileSync, readdirSync, statSync, rmSync } from 'node:fs';
import { tmpdir } from 'node:os';
import assert from 'node:assert/strict';

const integrity = {
  'win32-x64':
    '+5PWoSzczP4pq5IiBTSSyQme0kbpYBRYqKbpZ8lxkH3InEa93WlHhYEAJ/yWem1zE2/YboHeF4hgoSC8Aj+mdg==',
  'linux-x64':
    '4+3scHuHLyLkwveuIEifTvBeNJq+P66Y1S/e/b6DhJ07egobs0yjfLqDt4eLgrKHqGjjZOZGPC7D6ExlGWBMqA==',
  'darwin-arm64':
    'JOzMa/uSwC1HH4qnyNtWF9Mr5cwjF1ZEyC+JlahIja13aBw8K1rEKdSJhYSUddG2aprUwlaIPHAtjs8QSQjnMg==',
};
const spec = process.platform + '-' + process.arch;
assert(Object.hasOwn(integrity, spec));
const work = mkdtempSync(join(tmpdir(), 'alert-host-'));
const suffix = process.platform === 'win32' ? '.exe' : '';
const client = join(work, 'peerfinch' + suffix);
const run = (cmd, args, cwd) => execFileSync(cmd, args, { cwd, stdio: 'inherit' });
try {
  run('go', ['mod', 'download'], 'client');
  run('go', ['mod', 'verify'], 'client');
  run(
    'go',
    ['build', '-trimpath', '-buildvcs=false', '-ldflags=-s -w -buildid=', '-o', client, '.'],
    'client',
  );
  const response = await fetch(
    'https://registry.npmjs.org/@openai/codex/-/codex-0.179.0-' + spec + '.tgz',
  );
  assert(response.ok);
  const bytes = Buffer.from(await response.arrayBuffer());
  assert.equal(createHash('sha512').update(bytes).digest('base64'), integrity[spec]);
  writeFileSync(join(work, 'codex.tgz'), bytes);
  run('tar', ['-xzf', 'codex.tgz'], work);
  const paths = readdirSync(work, { recursive: true }).filter(
    (n) => basename(n) === 'codex' + suffix,
  );
  const binaries = paths.map((n) => join(work, n)).filter((p) => statSync(p).isFile());
  assert.equal(binaries.length, 1);
  process.env.CODEX_BINARY = binaries[0];
  process.env.PEERFINCH_BINARY = client;
  delete process.env.PEERFINCH_CONNECTOR_BINARY;
  // Exercise the compiled client with real, isolated local receivers on
  // each operating system, independent of the host's model integration.
  delete process.env.PEERFINCH_OLD_BINARY;
  run('go', ['test', '-mod=readonly', '-count=1', '-run', '^Test(LocalCheck|CheckOrder|MailBuffer|SentPage)', '.'], 'client');
  run(process.execPath, ['tests/local-check.mjs']);
  run(process.execPath, ['tests/compat/codex-alerts.mjs']);
} finally {
  rmSync(work, { recursive: true, force: true, maxRetries: 5, retryDelay: 300 });
}
