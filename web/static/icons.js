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
