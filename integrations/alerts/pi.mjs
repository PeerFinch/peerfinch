import { listenUI } from './receiver.mjs';

// Pi can display notices directly, without impersonating a user or starting
// inference. A reload or session switch tears down the old listener.
export function bindPi(pi, options) {
  if (options?.enabled !== true) return;
  const id = options.sessionID;
  if (typeof id !== 'string' || !/^[\da-f]{8}(?:-[\da-f]{4}){3}-[\da-f]{12}$/i.test(id)) {
    throw new Error('Select the exact Pi session ID for alerts.');
  }
  let stop;
  function close() {
    stop?.();
    stop = undefined;
  }
  pi.on('session_shutdown', close);
  pi.on('session_start', (_event, ctx) => {
    close();
    const selected = () =>
      ctx.mode === 'tui' && ctx.hasUI && ctx.sessionManager.getSessionId() === id;
    if (!selected()) return;
    stop = listenUI(
      options,
      (label) => {
        if (!selected()) return close();
        ctx.ui.notify('📬 PeerFinch · ' + label, 'info');
      },
      () => {
        close();
        if (selected()) ctx.ui.notify('PeerFinch alerts stopped.', 'warning');
      },
    );
  });
}
