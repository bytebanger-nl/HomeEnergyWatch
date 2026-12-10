// The tado sign-in flow: start it, show the code, then poll until the sign-in is
// approved or refused. Every step checks the life scope (see scope.js) first, so a
// request that returns after the user left the view starts nothing and changes
// nothing: no timer, no reload, no message in a detached box.

/**
 * pairFlow runs one sign-in. start() asks for the code; show(code) displays it;
 * poll() reads the state every interval ms; onConnected() and onFailed(message)
 * end it. Returns the poll timer, or null when the flow ended or the view left.
 */
export async function pairFlow({ life, start, show, poll, onConnected, onFailed, onError, interval = 5000, grace = 6000, now = Date.now }) {
  let code;
  try {
    code = await start();
  } catch (e) {
    if (!life.closed) onError(e);
    return null;
  }
  if (life.closed) return null; // the user left while the code was requested
  show(code);
  const started = now();
  const timer = life.every(async () => {
    let state;
    try {
      state = await poll();
    } catch {
      return; // try again at the next tick
    }
    if (life.closed) return; // the view left during the poll request
    if (state.connected) {
      life.stop(timer);
      onConnected();
    } else if (!state.pending && now() - started > grace) {
      life.stop(timer);
      onFailed(state.message || "Niet verbonden.");
    }
  }, interval);
  return timer;
}
