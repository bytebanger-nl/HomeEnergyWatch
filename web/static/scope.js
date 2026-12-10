// A scope owns the timers and subscriptions of one view (a settings section, a
// card). close() stops them all and makes every later call a no-op, so an async
// call that finishes after the user left cannot start a timer on a view that is
// gone. Use it for any setTimeout/setInterval that outlives one request.

export function scope() {
  let closed = false;
  const timers = new Set();
  const stops = [];

  // schedule runs fn once after ms; returns null when the scope is closed
  function timeout(fn, ms) {
    if (closed) return null;
    const t = setTimeout(() => { timers.delete(t); fn(); }, ms);
    timers.add(t);
    return t;
  }

  // every(fn, ms) runs fn each ms; returns null when the scope is closed
  function every(fn, ms) {
    if (closed) return null;
    const t = setInterval(fn, ms);
    timers.add(t);
    return t;
  }

  function stop(t) {
    if (t == null) return;
    clearTimeout(t);
    clearInterval(t);
    timers.delete(t);
  }

  // own registers an unsubscribe function; it runs at once if already closed
  function own(unsubscribe) {
    if (closed) unsubscribe();
    else stops.push(unsubscribe);
  }

  function close() {
    if (closed) return;
    closed = true;
    for (const t of timers) { clearTimeout(t); clearInterval(t); }
    timers.clear();
    for (const fn of stops.splice(0)) fn();
  }

  return {
    get closed() { return closed; },
    timeout, every, stop, own, close,
  };
}
