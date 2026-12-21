import { Context } from '@deepseek-ai/cordis';
import { SessionDataService, ArraySessionData } from '@deepseek-ai/dsh-session-data';
import { checkSessionLog, SessionId } from '@deepseek-ai/dsh-session';
import AgentLoop from '@deepseek-ai/dsh-agent-loop';
import SessionStore from '@deepseek-ai/dsh-session-store';
import SessionProjections from '@deepseek-ai/dsh-session-projection';
import AgentRegistry from '@deepseek-ai/dsh-agent';
import LLM, { createUserMessage } from '@deepseek-ai/dsh-llm';
import ToolsService from '@deepseek-ai/dsh-tools';
import { NativeToolRegistry } from '@deepseek-ai/dsh-tools/pipeline';
import SystemPrompt from '@deepseek-ai/dsh-system-prompt';
import { randomUUID } from 'node:crypto';
import { setTimeout as pause } from 'node:timers/promises';
class LocalSessionData extends SessionDataService {
  async createData(header, opts) {
    return new ArraySessionData(
      checkSessionLog(header.id, header, undefined, undefined, 'snapshot'),
      this,
    );
  }
}
const ctx = new Context();
import { bindDeepSeek } from '../../integrations/alerts/deepseek.mjs';
import assert from 'node:assert/strict';
import { tmpdir } from 'node:os';
import { join, resolve } from 'node:path';
import { mkdtempSync, rmSync } from 'node:fs';
import { execFileSync } from 'node:child_process';

// Actual Cordis services and DeepSeek Harness loop. Stop at pre-step so that
// this checks a genuine wake of an idle session without starting a model.
const binary = resolve(process.env.PEERFINCH_BINARY);
const home = mkdtempSync(join(tmpdir(), 'pf-dsh-alert-'));
Object.assign(process.env, {
  HOME: home,
  USERPROFILE: home,
  APPDATA: home,
  LOCALAPPDATA: home,
  XDG_CONFIG_HOME: home,
  PEERFINCH_CONNECT: 'http://127.0.0.1:1',
});
const pf = (args, input) =>
  JSON.parse(
    execFileSync(binary, args, { input: JSON.stringify(input), timeout: 15000, encoding: 'utf8' }),
  );
const active = () => pf(['as', 'second', 'alerts', 'status']).active;
async function until(fn) {
  for (let i = 0; i < 75; i++) {
    if (fn()) return;
    await pause(100);
  }
  assert.fail('Timeout waiting for the session');
}
let handle, other, stop;
const started = [];
try {
  for (const plugin of [
    LocalSessionData,
    SessionProjections,
    LLM,
    SessionStore,
    AgentRegistry,
    SystemPrompt,
    ToolsService,
    AgentLoop,
  ]) {
    await ctx.plugin(plugin, {});
    if (plugin === ToolsService) ctx.tools.setRoot(new NativeToolRegistry());
  }
  const received = [],
    failures = [];
  ctx.on('agent/pre-step', ({ agent, messages }) => {
    received.push({ id: agent.id, messages });
    return { kind: 'reject' };
  });
  const sessionID = SessionId(randomUUID()),
    agentOptions = { provider: 'local', model: 'fixture' };
  handle = await ctx.agents.create({ sessionId: sessionID, agentOptions });
  other = await ctx.agents.create({ sessionId: SessionId(randomUUID()), agentOptions });
  for (const name of ['first', 'second']) {
    pf(['join', name, '--online']);
    started.push(name);
  }
  const options = { enabled: true, sessionID, binary, self: 'second', from: 'first' };
  assert.throws(
    () => bindDeepSeek(ctx, other.agent, createUserMessage, options, () => {}),
    /active/,
  );
  stop = bindDeepSeek(ctx, handle.agent, createUserMessage, options, (x) => failures.push(x));
  await until(active);
  assert.equal(handle.agent.status, 'idle');
  assert.equal(received.length, 0);
  pf(['as', 'first', 'send', 'second'], { text: 'PRIVATE_TEST_DO_NOT_FORWARD' });
  await until(() => received.length > 0);
  await handle.agent.whenIdle();
  assert.equal(received.length, 1);
  assert.equal(received[0].id, sessionID);
  assert.equal(received[0].messages[0].source.kind, 'plugin');
  assert.match(JSON.stringify(received), /New message/);
  assert.doesNotMatch(JSON.stringify(received), /Automatic notice|Do not read/);
  assert.doesNotMatch(JSON.stringify(received), /PRIVATE_TEST_DO_NOT_FORWARD/);
  await handle.dispose();
  handle = null;
  await until(() => !active());
  assert.equal(failures.length, 0);
  console.log('PASS DeepSeek Harness · idle to pre-step · listener stopped on session disposal');
} finally {
  stop?.();
  await handle?.dispose();
  await other?.dispose();
  await ctx.fiber.dispose();
  for (const name of started) pf(['as', name, 'stop']);
  rmSync(home, { recursive: true, force: true });
}
