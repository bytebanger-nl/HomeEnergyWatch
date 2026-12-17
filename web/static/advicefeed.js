// advicefeed.js: the one owner of the energy advice requests in the PWA. The
// dashboard tile and the screens of #/advies share one feed (sharedAdviceFeed):
// one request for the advice (GET /api/advice) and one for the appliances with
// their learning state (GET /api/appliances) per refresh, the way costfeed.js
// shares cost requests. It refreshes at each quarter hour, since the advice
// changes with the prices and the deadlines, and soon after the gateway says an
// appliance changed (the "appliances" stream event, changed()): several such
// events close together give one refresh. Only the newest reply is applied. A
// failed refresh keeps the last answer and says so, so an old advice is never
// shown as current. The settings client saves with the revision the settings
// were read at: a save from an older revision is refused (409) and is not
// retried by itself.
//
// api(method, path, body) makes requests; now() is the clock; schedule and
// unschedule are the timers. All can be replaced in tests.

import { clockOf } from "./util.js";

/**
 * Whether the advice may be acted on now: it was answered, it is not stale
 * (a forecast can expire before the next quarter hour), and the last refresh succeeded.
 * Shared by every screen of the advice (the tile, Adviezen, Klimaatadvies).
 */
export function isCurrent(res, now, refreshError) {
  return !refreshError && !!res && now < Date.parse(res.valid_until);
}

export function forecastSource(f, tz) {
  const stamp = (v) => new Date(v).toLocaleString("nl-NL", { timeZone: tz, day: "numeric", month: "short", hour: "2-digit", minute: "2-digit" });
  const parts = ["RuneFlow NL"];
  if (f.generated_at) {
    parts.push("model " + f.model, "gemaakt " + stamp(f.generated_at), "ontvangen " + stamp(f.fetched_at));
    if (f.expires_at) parts.push("bruikbaar tot " + stamp(f.expires_at) + " (voorlopige grens)");
    parts.push("bron tot " + stamp(f.until));
  } else parts.push("nog geen gegevens");
  if (f.checked_at) parts.push("laatste controle " + stamp(f.checked_at));
  if (f.failed) parts.push("ophalen mislukt");
  if (f.stale) parts.push("verouderd, buiten gebruik");
  return parts.join(" · ");
}

/** Why a cost is a scenario (feed-in not known yet), the same words for appliances and climate. */
export function conditionalWhy(importOnly) {
  return importOnly
    ? "De saldering van dit jaar is niet volledig gemeten en er is teruggeleverd, dus de kosten liggen nog niet vast"
    : "De kosten hangen af van teruglevering die nog niet bekend is";
}

/** The notice of a failed refresh, the same on every advice screen; "" when the last refresh succeeded. */
export function refreshNotice(st, tz) {
  if (!st?.error) return "";
  const at = st.fetchedAt ? `, laatste update ${clockOf(new Date(st.fetchedAt).toISOString(), tz)}` : "";
  return `Energieadvies niet bijgewerkt (${st.error}). Het getoonde advies kan verouderd zijn${at}.`;
}

export const QUARTER_MS = 15 * 60 * 1000;
const SETTLE_MS = 3000; // the server's prices for the quarter hour are in by then
export const CHANGE_DEBOUNCE_MS = 400; // stream events closer together than this give one refresh

/** Milliseconds from now to the next quarter hour, plus a short settle time. */
export function msToNextQuarter(now = Date.now()) {
  return QUARTER_MS - (now % QUARTER_MS) + SETTLE_MS;
}

/**
 * createAdviceFeed returns { subscribe(card), refresh(), changed() }. A card is
 * called with { result, appliances, error, fetchedAt }: result is the advice
 * and appliances the answer of GET /api/appliances (each null before its first
 * reply), error the message of the last failed refresh (null when fine),
 * fetchedAt the time of the reply the result comes from.
 */
export function createAdviceFeed({ api, now = () => Date.now(), schedule = setTimeout, unschedule = clearTimeout }) {
  const cards = new Set();
  let state = { result: null, appliances: null, error: null, fetchedAt: null };
  let sent = 0;
  let timer = null;
  let soon = null; // the pending refresh after a change

  const publish = () => { for (const card of cards) card(state); };

  async function refresh() {
    const my = ++sent;
    if (soon) { unschedule(soon); soon = null; }
    const [advice, appliances] = await Promise.allSettled([api("GET", "/api/advice"), api("GET", "/api/appliances")]);
    if (my !== sent) return; // a newer request already answered
    const failed = [advice, appliances].find((r) => r.status === "rejected");
    state = {
      result: advice.status === "fulfilled" ? advice.value : state.result,
      appliances: appliances.status === "fulfilled" ? appliances.value : state.appliances,
      error: failed ? failed.reason?.message || "onbekende fout" : null,
      fetchedAt: advice.status === "fulfilled" ? now() : state.fetchedAt,
    };
    publish();
    arm();
  }

  function arm() {
    if (timer) unschedule(timer);
    const at = now();
    const expiry = Date.parse(state.result?.forecast?.expires_at) - at;
    const wait = msToNextQuarter(at);
    timer = cards.size ? schedule(refresh, expiry > 0 ? Math.min(wait, expiry + 250) : wait) : null;
  }

  return {
    subscribe(card) {
      const first = cards.size === 0;
      cards.add(card);
      if (state.result || state.appliances || state.error) card(state);
      if (first) refresh();
      return () => {
        cards.delete(card);
        if (cards.size) return;
        if (timer) { unschedule(timer); timer = null; }
        if (soon) { unschedule(soon); soon = null; }
      };
    },
    refresh,
    /** Something changed at the gateway: refresh soon, once for a burst of changes; nothing while nobody listens. */
    changed() {
      if (!cards.size) return;
      if (soon) unschedule(soon);
      soon = schedule(() => { soon = null; refresh(); }, CHANGE_DEBOUNCE_MS);
    },
  };
}

let shared = null;
/** The feed of the whole app: the tile and the screens of #/advies use this one, so they share each request. */
export function sharedAdviceFeed(api) {
  if (!shared) shared = createAdviceFeed({ api });
  return shared;
}

// The gateway refuses a save of the profiles of #143 with this hint: they are
// managed per appliance now, and a tab still running the old screen must reload.
const PROFILES_MOVED = "Apparaten en profielen";

/** Whether an error is the refusal of profiles that moved to Apparaten en profielen. */
export function profilesMoved(err) {
  return err?.status === 409 && String(err.message || "").includes(PROFILES_MOVED);
}

/**
 * createAdviceSettings returns { load(), get(), save(next) }. get() is the
 * settings and revision last read. save(next) sends next with that revision and
 * on success stores the revision the gateway answers. The profiles are never
 * sent: the gateway still lists them (read only, profiles_deprecated) for older
 * screens, but they are edited as appliances now. A conflict (409) throws with
 * status 409 and leaves the state unchanged: the caller decides to reload. A
 * refusal that says the profiles moved reloads the app (reload()).
 */
export function createAdviceSettings({ api, reload = () => globalThis.location?.reload() }) {
  let current = null; // { settings, revision, limits }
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
      if (!current) throw new Error("De instellingen zijn nog niet geladen.");
      const { profiles: _p, profiles_deprecated: _d, ...settings } = next;
      try {
        const out = await api("PUT", "/api/advice/settings", { revision: current.revision, settings });
        current = { ...current, settings: out.settings, revision: out.revision };
        return current;
      } catch (e) {
        if (profilesMoved(e)) reload();
        throw e;
      }
    },
  };
}
