import { randomUUID } from 'node:crypto';
import { listen } from './receiver.mjs';

// An owner-configured private main session only. Never create a new session,
// infer a delivery channel, or redirect a notification after a session reset.
export default {
  id: 'peerfinch-alerts',
  name: 'PeerFinch alerts',
  register(api) {
    const options = api.pluginConfig;
    if (options?.enabled !== true) return;
    const { agentId, sessionKey } = options;
    if (
      typeof agentId !== 'string' ||
      !/^[a-z0-9][a-z0-9_-]{0,62}$/.test(agentId) ||
      sessionKey !== 'agent:' + agentId + ':main'
    )
      throw new Error('Use a private main session belonging to the selected agent.');
    let dispose;
    api.registerService({
      id: 'peerfinch-alerts',
      async start() {
        if (dispose) return;
        const system = api.runtime.system;
        const expectedTarget = await system.captureSessionEventTarget(agentId, sessionKey);
        if (!expectedTarget) throw new Error('No active private session for PeerFinch alerts.');
        const controller = new AbortController();
        const stop = listen(
          options,
          async (label) => {
            const suffix =
              options.lang === 'zh'
                ? '。这是自动提醒。只显示提醒，不要查收、回复或操作附件。'
                : '. Automatic notice. Show the notice only. Do not read mail, reply or open files.';
            const receipt = system.enqueueSessionEvent('📬 PeerFinch · ' + label + suffix, {
              agentId,
              sessionKey,
              expectedTarget,
              abortSignal: controller.signal,
              idempotencyKey: 'peerfinch-' + randomUUID(),
            });
            const admitted = await receipt.accepted;
            if (!admitted.ok || (await receipt.settled).status !== 'completed')
              throw new Error('The session did not complete this notice.');
          },
          () => {
            controller.abort();
            api.logger.warn('PeerFinch alerts stopped. Check this agent and its session.');
          },
        );
        dispose = () => {
          controller.abort();
          stop();
        };
      },
      async stop() {
        dispose?.();
        dispose = undefined;
      },
    });
  },
};
