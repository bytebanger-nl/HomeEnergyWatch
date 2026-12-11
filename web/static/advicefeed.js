// advicefeed.js: the one owner of the energy advice requests in the PWA. The
// dashboard tile and the detail view share one request per refresh (the way
// costfeed.js shares cost requests), refreshed at each quarter hour, since the
// advice changes with the prices and the deadlines. Only the newest reply is
// applied. A failed refresh keeps the last advice and says so, so an old advice
// is never shown as current. The settings client saves with the revision the
// settings were read at: a save from an older revision is refused (409) and is
// not retried by itself.
//
// api(method, path, body) makes requests; now() is the clock. Both can be
// replaced in tests; the timers are the global ones.

export const QUARTER_MS = 15 * 60 * 1000;
const SETTLE_MS = 3000; // the server's prices for the quarter hour are in by then

/** Milliseconds from now to the next quarter hour, plus a short settle time. */
export function msToNextQuarter(now = Date.now()) {
  return QUARTER_MS - (now % QUARTER_MS) + SETTLE_MS;
}

/**
 * createAdviceFeed returns { subscribe(card), refresh() }. A card is called with
 * { result, error, fetchedAt }: result is the advice (null before the first
 * reply), error the message of the last failed refresh (null when fine),
 * fetchedAt the time of the reply the result comes from.
 */
export function createAdviceFeed({ api, now = () => Date.now(), schedule = setTimeout, unschedule = clearTimeout }) {
  const cards = new Set();
  let state = { result: null, error: null, fetchedAt: null };
  let sent = 0;
  let timer = null;

  const publish = () => { for (const card of cards) card(state); };

  async function refresh() {
    const my = ++sent;
    try {
      const result = await api("GET", "/api/advice");
      if (my !== sent) return; // a newer request already answered
      state = { result, error: null, fetchedAt: now() };
    } catch (e) {
      if (my !== sent) return;
      state = { ...state, error: e.message || "onbekende fout" };
    }
    publish();
    arm();
  }

  function arm() {
    if (timer) unschedule(timer);
    timer = cards.size ? schedule(refresh, msToNextQuarter(now())) : null;
  }

  return {
    subscribe(card) {
      const first = cards.size === 0;
      cards.add(card);
      if (state.result || state.error) card(state);
      if (first) refresh();
      return () => {
        cards.delete(card);
        if (!cards.size && timer) { unschedule(timer); timer = null; }
      };
    },
    refresh,
  };
}

/**
 * createAdviceSettings returns { load(), get(), save(next) }. get() is the
 * settings and revision last read. save(next) sends next with that revision and
 * on success stores the revision the gateway answers. A conflict (409) throws
 * with status 409 and leaves the state unchanged: the caller decides to reload.
 */
export function createAdviceSettings({ api }) {
  let current = null; // { settings, revision }
  return {
    async load() {
      const cfg = await api("GET", "/api/advice/settings");
      current = { settings: cfg.settings, revision: cfg.revision, limits: cfg.limits };
      return current;
    },
    get() {
      return current;
    },
    async save(next) {
      if (!current) throw new Error("instellingen nog niet geladen");
      const out = await api("PUT", "/api/advice/settings", { revision: current.revision, settings: next });
      current = { ...current, settings: out.settings, revision: out.revision };
      return current;
    },
  };
}
