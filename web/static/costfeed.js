// costfeed.js: the one owner of the dashboard's cost requests. A request (its
// base URL) is made once per refresh, every minute and at midnight, and its
// reply goes to every card subscribed to that base, so the cards of one meter
// show the same moment. A card that subscribes later gets the last reply at
// once. Nothing runs while no card is subscribed. Only the reply of the newest
// request is applied: a slow or reordered reply never replaces a newer one.
//
// api(method, path) makes the request; now() is the clock. Both can be
// replaced in tests; the timers are the global ones.
export function createCostFeed({ api, intervalMs, now = () => new Date() }) {
  const feeds = new Map(); // base URL -> { cards: Set<fn>, last, sent }
  let timer = null;
  let midnight = null;
  // the gateway floors 'from' to its own local midnight and stops at now
  const urlOf = (base) => {
    const at = new Date(Math.floor(now().getTime() / 60e3) * 60e3);
    const to = new Date(at.getTime() + 24 * 3600e3);
    return `${base}&from=${at.toISOString()}&to=${to.toISOString()}&bucket=day`;
  };
  const fetchFeed = async (base, feed) => {
    const sent = ++feed.sent;
    let res = null;
    try { res = await api("GET", urlOf(base)); } catch { /* no cost model or no such meter */ }
    if (sent !== feed.sent) return;
    feed.last = res;
    for (const card of feed.cards) card(res);
  };
  const refresh = () => { for (const [base, feed] of feeds) fetchFeed(base, feed); };
  const armMidnight = () => {
    clearTimeout(midnight);
    const t = now();
    const next = new Date(t.getFullYear(), t.getMonth(), t.getDate() + 1);
    midnight = setTimeout(() => { refresh(); armMidnight(); }, next - t + 1000);
  };
  const stopTimers = () => { clearInterval(timer); clearTimeout(midnight); timer = null; midnight = null; };
  return {
    subscribe(base, card) {
      let feed = feeds.get(base);
      if (!feed) {
        feed = { cards: new Set(), last: undefined, sent: 0 };
        feeds.set(base, feed);
        fetchFeed(base, feed);
      }
      feed.cards.add(card);
      if (feed.last !== undefined) card(feed.last);
      if (!timer) { timer = setInterval(refresh, intervalMs); armMidnight(); }
      return () => {
        feed.cards.delete(card);
        if (!feed.cards.size && feeds.get(base) === feed) feeds.delete(base);
        if (!feeds.size) stopTimers();
      };
    },
  };
}
