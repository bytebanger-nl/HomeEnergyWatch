// Line icons (24x24, stroke = currentColor, so they follow the text colour),
// shared by Instellingen and Automatisering so both screens draw the same set.
// Static markup only; nothing user-supplied goes in here.
import { h } from "./util.js";

const svgIcon = (body) => `<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true" focusable="false">${body}</svg>`;
export const ICONS = {
  bolt: svgIcon('<path d="M13 2 4 14h7l-1 8 9-12h-7z"/>'),
  database: svgIcon('<ellipse cx="12" cy="5" rx="8" ry="3"/><path d="M4 5v6c0 1.7 3.6 3 8 3s8-1.3 8-3V5"/><path d="M4 11v6c0 1.7 3.6 3 8 3s8-1.3 8-3v-6"/>'),
  trend: svgIcon('<path d="M3 17l6-6 4 4 8-8"/><path d="M14 7h7v7"/>'),
  download: svgIcon('<path d="M12 3v12"/><path d="m7 10 5 5 5-5"/><path d="M4 20h16"/>'),
  drive: svgIcon('<rect x="3" y="11" width="18" height="7" rx="2"/><path d="M5 11l2-6h10l2 6"/><path d="M7 15h.01"/>'),
  document: svgIcon('<path d="M6 3h8l4 4v14H6z"/><path d="M9 13h6M9 17h6"/>'),
  bars: svgIcon('<path d="M4 20V10M10 20V4M16 20v-7"/>'),
  mail: svgIcon('<rect x="3" y="5" width="18" height="14" rx="2"/><path d="m3 7 9 6 9-6"/>'),
  shield: svgIcon('<path d="M12 3 4 6v6c0 5 3.5 8 8 9 4.5-1 8-4 8-9V6z"/>'),
  lock: svgIcon('<rect x="5" y="11" width="14" height="10" rx="2"/><path d="M8 11V8a4 4 0 0 1 8 0v3"/>'),
  globe: svgIcon('<circle cx="12" cy="12" r="9"/><path d="M3 12h18M12 3c3 3.5 3 14.5 0 18M12 3c-3 3.5-3 14.5 0 18"/>'),
  sliders: svgIcon('<path d="M4 6h10M18 6h2M4 12h4M12 12h8M4 18h10M18 18h2"/><circle cx="16" cy="6" r="2"/><circle cx="10" cy="12" r="2"/><circle cx="16" cy="18" r="2"/>'),
  layout: svgIcon('<rect x="3" y="4" width="18" height="16" rx="2"/><path d="M3 9h18M9 9v11"/>'),
  puzzle: svgIcon('<path d="M4 4h6v3a2 2 0 1 1 4 0V4h6v6h-3a2 2 0 1 0 0 4h3v6h-6v-3a2 2 0 1 0-4 0v3H4z"/>'),
  network: svgIcon('<rect x="9" y="3" width="6" height="5" rx="1"/><rect x="3" y="16" width="6" height="5" rx="1"/><rect x="15" y="16" width="6" height="5" rx="1"/><path d="M12 8v4M6 16v-4h12v4"/>'),
  // Automatisering
  hand: svgIcon('<path d="M8 13V5.5a1.5 1.5 0 0 1 3 0V12"/><path d="M11 11.5v-2a1.5 1.5 0 0 1 3 0V12"/><path d="M14 10.5a1.5 1.5 0 0 1 3 0V12"/><path d="M17 11.5a1.5 1.5 0 0 1 3 0V16a6 6 0 0 1-6 6h-2a6 6 0 0 1-4.6-2.2L4.3 16a1.6 1.6 0 0 1 2.4-2.1L8 15"/>'),
  clock: svgIcon('<circle cx="12" cy="12" r="9"/><path d="M12 7v5l3 2"/>'),
  thermometer: svgIcon('<path d="M14 14.8V5a2 2 0 0 0-4 0v9.8a4 4 0 1 0 4 0z"/><path d="M12 9v7"/>'),
  power: svgIcon('<path d="M12 3v8"/><path d="M6.4 6.6a8 8 0 1 0 11.2 0"/>'),
  hourglass: svgIcon('<path d="M6 3h12M6 21h12"/><path d="M7 3c0 5 10 5 10 9s-10 4-10 9"/><path d="M17 3c0 5-10 5-10 9s10 4 10 9"/>'),
  bell: svgIcon('<path d="M6 16V11a6 6 0 0 1 12 0v5l2 2H4z"/><path d="M10 21h4"/>'),
  branch: svgIcon('<circle cx="6" cy="6" r="2"/><circle cx="18" cy="6" r="2"/><circle cx="6" cy="18" r="2"/><path d="M6 8v8"/><path d="M18 8c0 5-6 4-11 9"/>'),
  play: svgIcon('<path d="M7 4v16l13-8z"/>'),
  undo: svgIcon('<path d="M9 14 4 9l5-5"/><path d="M4 9h11a5 5 0 0 1 0 10h-3"/>'),
  info: svgIcon('<circle cx="12" cy="12" r="9"/><path d="M12 11v5M12 8h.01"/>'),
  more: svgIcon('<circle cx="5" cy="12" r="1.2"/><circle cx="12" cy="12" r="1.2"/><circle cx="19" cy="12" r="1.2"/>'),
  chevron: svgIcon('<path d="m9 6 6 6-6 6"/>'),
  up: svgIcon('<path d="M12 19V5"/><path d="m6 11 6-6 6 6"/>'),
  down: svgIcon('<path d="M12 5v14"/><path d="m6 13 6 6 6-6"/>'),
  close: svgIcon('<path d="M6 6l12 12M18 6 6 18"/>'),
  copy: svgIcon('<rect x="8" y="8" width="12" height="12" rx="2"/><path d="M16 8V5a1 1 0 0 0-1-1H5a1 1 0 0 0-1 1v10a1 1 0 0 0 1 1h3"/>'),
  trash: svgIcon('<path d="M4 7h16M10 11v6M14 11v6"/><path d="M6 7l1 13h10l1-13M9 7V4h6v3"/>'),
  plus: svgIcon('<path d="M12 5v14M5 12h14"/>'),
  user: svgIcon('<circle cx="12" cy="8" r="4"/><path d="M4 21a8 8 0 0 1 16 0"/>'),
  // Energieadvies: the appliance types (appliance.TypeInfo icon keys)
  washer: svgIcon('<rect x="4" y="3" width="16" height="18" rx="2"/><circle cx="12" cy="13" r="4.5"/><path d="M7 6.5h3"/>'),
  dryer: svgIcon('<rect x="4" y="3" width="16" height="18" rx="2"/><circle cx="12" cy="13" r="4.5"/><path d="M10 12c1-1 3 1 4 0M10 14.5c1-1 3 1 4 0"/>'),
  dishwasher: svgIcon('<rect x="4" y="3" width="16" height="18" rx="2"/><path d="M4 8h16M8 12v6M12 12v6M16 12v6"/>'),
  airco: svgIcon('<rect x="3" y="5" width="18" height="8" rx="2"/><path d="M6 10h12M8 16c0 2-2 2-2 4M12 16v4M16 16c0 2 2 2 2 4"/>'),
  boiler: svgIcon('<rect x="6" y="2.5" width="12" height="19" rx="6"/><path d="M12 8.5c-1.6 1.9-1.6 3.6 0 5 1.6-1.4 1.6-3.1 0-5z"/><path d="M9.5 17.5h5"/>'),
  plug: svgIcon('<path d="M9 3v5M15 3v5"/><path d="M6 8h12v3a6 6 0 0 1-12 0z"/><path d="M12 17v4"/>'),
};

/** An icon in a span of class cls (default "settings-icon": 18 px, the secondary text colour). */
export function iconSpan(name, cls = "settings-icon") {
  const span = h("span", { class: cls });
  span.innerHTML = ICONS[name] ?? "";
  return span;
}

// ---------- weather (WMO weather codes) ----------
// Coloured pictograms (sun, cloud, rain) for the weather tile and #/weer;
// their colours are classes in app.css (.wi), so they follow dark mode.
const wsvg = (body) => `<svg viewBox="0 0 24 24" aria-hidden="true" focusable="false">${body}</svg>`;
const SUN = '<circle cx="12" cy="12" r="4.2" class="sunf"/><path d="M12 2.8v2M12 19.2v2M2.8 12h2M19.2 12h2M5.5 5.5l1.4 1.4M17.1 17.1l1.4 1.4M5.5 18.5l1.4-1.4M17.1 6.9l1.4-1.4" class="sunl"/>';
const SMALL_SUN = '<circle cx="8.5" cy="8.5" r="3.3" class="sunf"/><path d="M8.5 2.6v1.4M2.6 8.5h1.4M4.4 4.4l1 1M12.6 4.4l-1 1" class="sunl"/>';
const MOON = '<path d="M15.5 3.5a8 8 0 1 0 5 12.6A7 7 0 0 1 15.5 3.5z" class="moon"/>';
const SMALL_MOON = '<path d="M10.5 2.5a5.3 5.3 0 1 0 3.6 8.6 4.6 4.6 0 0 1-3.6-8.6z" class="moon"/>';
const CLOUD_LOW = '<path d="M9 19h8.5a3.6 3.6 0 0 0 .3-7.2 5 5 0 0 0-9.6 1.4A2.9 2.9 0 0 0 9 19z" class="cl"/>';
const CLOUD = '<path d="M7 18h10a4 4 0 0 0 .4-8 5.5 5.5 0 0 0-10.6 1.6A3.3 3.3 0 0 0 7 18z" class="cl"/>';
const CLOUD_HIGH = '<path d="M7 15h10a4 4 0 0 0 .4-8 5.5 5.5 0 0 0-10.6 1.6A3.3 3.3 0 0 0 7 15z" class="cl"/>';
const RAIN = '<path d="M8.5 17.5l-1 2.5M12.5 17.5l-1 2.5M16.5 17.5l-1 2.5" class="rn"/>';
const DRIZZLE = '<path d="M8.5 18v.8M12.5 19v.8M16.5 18v.8" class="rn"/>';
const SNOW = '<circle cx="8.5" cy="18.5" r="1.1" class="sn"/><circle cx="12.5" cy="20.5" r="1.1" class="sn"/><circle cx="16.5" cy="18.5" r="1.1" class="sn"/>';
const SLEET = '<path d="M8.5 17.5l-1 2.5M16.5 17.5l-1 2.5" class="rn"/><circle cx="12.5" cy="19.5" r="1.1" class="sn"/>';
const BOLT = '<path d="M12.8 15.5 10.6 19h3l-2 3.5" class="th"/>';
const FOG = '<path d="M4 18h16M6 21h12" class="fg"/>';
export const WEATHER_ICONS = {
  clear: wsvg(SUN),
  "clear-night": wsvg(MOON),
  partly: wsvg(SMALL_SUN + CLOUD_LOW),
  "partly-night": wsvg(SMALL_MOON + CLOUD_LOW),
  cloudy: wsvg(CLOUD),
  fog: wsvg(CLOUD_HIGH + FOG),
  drizzle: wsvg(CLOUD_HIGH + DRIZZLE),
  rain: wsvg(CLOUD_HIGH + RAIN),
  showers: wsvg(SMALL_SUN + '<path d="M9 17h8.5a3.6 3.6 0 0 0 .3-7.2 5 5 0 0 0-9.6 1.4A2.9 2.9 0 0 0 9 17z" class="cl"/><path d="M10.5 19l-.8 2.2M14.5 19l-.8 2.2M18.3 19l-.8 2.2" class="rn"/>'),
  sleet: wsvg(CLOUD_HIGH + SLEET),
  snow: wsvg(CLOUD_HIGH + SNOW),
  thunder: wsvg(CLOUD_HIGH + BOLT),
  unknown: wsvg('<circle cx="12" cy="12" r="8.5" class="cl" stroke-dasharray="2 2.5"/><path d="M10 9.5a2.2 2.2 0 1 1 3 2c-.7.3-1 .8-1 1.5M12 16.2v.1" class="q"/>'),
};

// WMO weather code -> pictogram and Dutch condition (Open-Meteo's codes)
const WMO = {
  0: ["clear", "Onbewolkt", "Helder"], 1: ["partly", "Overwegend helder"], 2: ["partly", "Half bewolkt"], 3: ["cloudy", "Bewolkt"],
  45: ["fog", "Mist"], 48: ["fog", "Mist met rijp"],
  51: ["drizzle", "Lichte motregen"], 53: ["drizzle", "Motregen"], 55: ["drizzle", "Dichte motregen"],
  56: ["sleet", "Lichte ijzel"], 57: ["sleet", "IJzel"],
  61: ["rain", "Lichte regen"], 63: ["rain", "Regen"], 65: ["rain", "Zware regen"], 66: ["sleet", "Lichte ijzelregen"], 67: ["sleet", "IJzelregen"],
  71: ["snow", "Lichte sneeuw"], 73: ["snow", "Sneeuw"], 75: ["snow", "Zware sneeuw"], 77: ["snow", "Motsneeuw"],
  80: ["showers", "Lichte buien"], 81: ["showers", "Buien"], 82: ["showers", "Zware buien"], 85: ["snow", "Sneeuwbuien"], 86: ["snow", "Zware sneeuwbuien"],
  95: ["thunder", "Onweer"], 96: ["thunder", "Onweer met hagel"], 99: ["thunder", "Zwaar onweer met hagel"],
};

/** The pictogram key and Dutch text of a WMO weather code; night swaps sun for moon. Unknown: {icon: "unknown", text: "onbekend"}. */
export function weatherCode(code, night = false) {
  const w = code == null ? null : WMO[code];
  if (!w) return { icon: "unknown", text: "onbekend" };
  const [icon, text, nightText] = w;
  const moon = night && (icon === "clear" || icon === "partly");
  return { icon: moon ? `${icon}-night` : icon, text: night && nightText ? nightText : text };
}

/** A weather pictogram (span.wi, its text as the label) for a WMO code. */
export function weatherIcon(code, { night = false, cls = "wi" } = {}) {
  const w = weatherCode(code, night);
  const span = h("span", { class: cls, role: "img", "aria-label": w.text, title: w.text });
  span.innerHTML = WEATHER_ICONS[w.icon];
  return span;
}

/** An arrow along which the wind blows (dir: degrees it comes from); span.wa. Null without a direction: no arrow that points nowhere. */
export function windArrow(dir) {
  if (dir == null || !Number.isFinite(Number(dir))) return null;
  const span = h("span", { class: "wa", "aria-hidden": "true" });
  span.innerHTML = '<svg viewBox="0 0 16 16" focusable="false"><path d="M8 2v11M4.5 9.5L8 13l3.5-3.5"/></svg>';
  span.style.transform = `rotate(${Math.round(dir)}deg)`;
  return span;
}
