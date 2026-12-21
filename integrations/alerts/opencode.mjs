// OpenCode TUI. Stay inside the designated session and do not start a turn.
import { listenUI } from './receiver.mjs';

function start(options, current, show) {
  if (options?.enabled !== true) return () => {};
  const target = options.sessionID;
  if (typeof target !== 'string' || !/^ses_[a-zA-Z0-9_-]+$/.test(target))
    throw new Error('Choose the exact OpenCode session ID for alerts.');
  let pending;
  function flush() {
    if (pending && current() === target) {
      show({ title: 'PeerFinch', message: pending, variant: 'info', duration: 8000 });
      pending = undefined;
    }
  }
  function alert(message) {
    pending = message;
    flush();
  }
  const stop = listenUI(options, alert, () =>
    alert(
      options.lang === 'zh'
        ? '提醒已断开，请检查连接。'
        : 'Alerts disconnected. Check the receiver.',
    ),
  );
  // When another chat is visible, hold the toast until this chat is back.
  const timer = setInterval(flush, 750);
  timer.unref?.();
  return () => {
    clearInterval(timer);
    pending = undefined;
    stop();
  };
}
export default {
  id: 'peerfinch.alerts',
  async tui(api, options) {
    const close = start(
      options,
      () => {
        const route = api.route.current;
        return route?.name === 'session' && route.params.sessionID;
      },
      (value) => api.ui.toast(value),
    );
    api.lifecycle.onDispose(close);
  },
  setup(context) {
    return start(
      context.options,
      () => {
        const route = context.ui.router.current();
        return route?.type === 'session' && route.sessionID;
      },
      (value) => context.ui.toast.show(value),
    );
  },
};
