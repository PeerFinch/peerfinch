import { listen } from './receiver.mjs';

// For a DeepSeek Harness composition that already owns a published Agent.
// Pass createUserMessage from that same installation of @deepseek-ai/dsh-llm.
// Retain object identity, not just the ID of a session that could be resumed.
export function bindDeepSeek(ctx, agent, createUserMessage, options, onFailure) {
  if (options?.enabled !== true) return () => {};
  const id = options.sessionID;
  if (
    !agent ||
    typeof id !== 'string' ||
    !id ||
    agent.id !== id ||
    ctx.agents.get(id) !== agent ||
    typeof createUserMessage !== 'function' ||
    typeof onFailure !== 'function'
  ) {
    throw new Error('Select one active DeepSeek Harness session and supply a failure handler.');
  }
  let stopped = false;
  const stop = listen(
    options,
    (label) => {
      if (stopped || ctx.agents.get(id) !== agent) {
        throw new Error('The selected session is no longer active.');
      }
      const text =
        '📬 PeerFinch · ' +
        label +
        (options.lang === 'zh'
          ? '。自动提醒。只显示提醒，不要读取、回复或打开附件。'
          : '. Automatic notice. Show the notice only. Do not read mail, reply or open files.');
      agent.followup(
        createUserMessage({
          content: [{ type: 'text', text }],
          source: { kind: 'plugin', plugin: 'peerfinch', form: 'notice', summary: 'PeerFinch' },
        }),
      );
    },
    () => {
      close();
      onFailure('PeerFinch alerts stopped. Check the selected agent and session.');
    },
  );
  const off = ctx.on('agent/disposed', ({ agent: disposed }) => {
    if (disposed === agent) close();
  });
  function close() {
    if (stopped) return;
    stopped = true;
    off();
    stop();
  }
  return close;
}
