/** Minimal DOM helpers. No framework, no runtime dependencies. */

const SVG_NS = "http://www.w3.org/2000/svg";

const PATHS = {
  dashboard: "M3 3h7v7H3zM14 3h7v4h-7zM14 11h7v10h-7zM3 14h7v7H3z",
  accounts: "M12 12a4 4 0 1 0 0-8 4 4 0 0 0 0 8zM4 21v-1a6 6 0 0 1 6-6h4a6 6 0 0 1 6 6v1",
  globe: "M12 21a9 9 0 1 0 0-18 9 9 0 0 0 0 18zM3 12h18M12 3c2.5 2.6 3.8 5.7 3.8 9s-1.3 6.4-3.8 9c-2.5-2.6-3.8-5.7-3.8-9S9.5 5.6 12 3z",
  jobs: "M4 7h16v13H4zM8 7V4h8v3M9 12h6",
  logs: "M6 3h9l4 4v14H6zM15 3v4h4M9 12h6M9 16h6",
  settings: "M12 15a3 3 0 1 0 0-6 3 3 0 0 0 0 6zM19.4 15a7.5 7.5 0 0 0 0-6l1.8-1-2-3.4-1.9 1a7.5 7.5 0 0 0-5.2-3L12 0H8l-.1 2.6a7.5 7.5 0 0 0-5.2 3L.8 4.6l-2 3.4 1.8 1a7.5 7.5 0 0 0 0 6",
  send: "M22 2 11 13M22 2l-7 20-4-9-9-4z",
  plus: "M12 5v14M5 12h14",
  trash: "M4 7h16M9 7V4h6v3M6 7l1 14h10l1-14",
  refresh: "M21 12a9 9 0 1 1-3-6.7M21 3v6h-6",
  search: "M11 19a8 8 0 1 0 0-16 8 8 0 0 0 0 16zM21 21l-4.3-4.3",
  play: "M6 4l14 8-14 8z",
  stop: "M6 6h12v12H6z",
  check: "M20 6 9 17l-5-5",
  x: "M18 6 6 18M6 6l12 12",
  arrow: "M5 12h14M13 6l6 6-6 6",
  shield: "M12 2 4 6v6c0 5 3.4 9.2 8 10 4.6-.8 8-5 8-10V6z",
  logout: "M9 21H5a2 2 0 0 1-2-2V5a2 2 0 0 1 2-2h4M16 17l5-5-5-5M21 12H9",
  menu: "M3 6h18M3 12h18M3 18h18",
};

/** Create an element. Props: class, html, textContent, dataset, on*, others = attributes. */
export function h(tag, props = {}, ...children) {
  const el = document.createElement(tag);
  for (const [key, value] of Object.entries(props || {})) {
    if (value === null || value === undefined || value === false) continue;
    if (key === "class") el.className = value;
    else if (key === "html") el.innerHTML = value;
    else if (key === "text") el.textContent = value;
    else if (key === "dataset") Object.assign(el.dataset, value);
    else if (key === "style" && typeof value === "object") Object.assign(el.style, value);
    else if (key.startsWith("on") && typeof value === "function") {
      el.addEventListener(key.slice(2).toLowerCase(), value);
    } else if (key === "checked" || key === "disabled" || key === "value") el[key] = value;
    else el.setAttribute(key, value === true ? "" : String(value));
  }
  appendChildren(el, children);
  return el;
}

function appendChildren(el, children) {
  for (const child of children.flat(4)) {
    if (child === null || child === undefined || child === false || child === true) continue;
    el.append(child instanceof Node ? child : document.createTextNode(String(child)));
  }
}

/**
 * Devyn mark: an octagonal tile with a mint hairline rim and a faceted
 * paper-plane glyph, matching the brand lockup at every size.
 */
export function logoMark(cls = "size-8") {
  return `<svg class="${cls}" viewBox="0 0 32 32" fill="none" aria-hidden="true"><defs><linearGradient id="dvTile" x1="7" y1="1" x2="26" y2="31" gradientUnits="userSpaceOnUse"><stop stop-color="#0b3829"/><stop offset="1" stop-color="#05130e"/></linearGradient><linearGradient id="dvPlane" x1="9" y1="5" x2="25" y2="22" gradientUnits="userSpaceOnUse"><stop stop-color="#a7f3cd"/><stop offset="1" stop-color="#34d399"/></linearGradient></defs><path d="M9.2.6h13.6l8.6 8.6v13.6l-8.6 8.6H9.2L.6 22.8V9.2z" fill="url(#dvTile)" stroke="#34d399" stroke-opacity=".34"/><path d="M22 2 11 13M22 2l-7 20-4-9-9-4z" transform="translate(7.75 7.75) scale(.66)" stroke="url(#dvPlane)" stroke-width="2.4" stroke-linecap="round" stroke-linejoin="round"/></svg>`;
}

/** Inline SVG icon markup. */
export function icon(name, cls = "size-4") {
  const path = PATHS[name] || PATHS.dashboard;
  return `<svg class="${cls}" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.7" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><path d="${path}"/></svg>`;
}

export function iconEl(name, cls = "size-4") {
  const span = document.createElement("span");
  span.className = "inline-flex shrink-0";
  span.innerHTML = icon(name, cls);
  span.firstElementChild.setAttribute("xmlns", SVG_NS);
  return span;
}

export function debounce(fn, ms = 250) {
  let timer = 0;
  return (...args) => {
    clearTimeout(timer);
    timer = setTimeout(() => fn(...args), ms);
  };
}

let toastHost = null;

export function toast(message, tone = "info", ms = 3800) {
  if (!toastHost) {
    toastHost = h("div", {
      class: "pointer-events-none fixed bottom-4 right-4 z-50 flex w-[min(92vw,360px)] flex-col gap-2",
      role: "status",
      "aria-live": "polite",
    });
    document.body.append(toastHost);
  }
  const tones = {
    info: "border-ink-600 bg-ink-850 text-mist-200",
    success: "border-accent-600/50 bg-accent-500/10 text-accent-300",
    warn: "border-warn-400/40 bg-warn-400/10 text-warn-400",
    error: "border-danger-500/40 bg-danger-500/10 text-danger-400",
  };
  const node = h(
    "div",
    { class: `pointer-events-auto rounded-lg border px-3 py-2 text-[12px] shadow-lg shadow-black/40 ${tones[tone] || tones.info}` },
    message,
  );
  toastHost.append(node);
  setTimeout(() => {
    node.style.opacity = "0";
    node.style.transform = "translateY(4px)";
    node.style.transition = "all 160ms ease";
    setTimeout(() => node.remove(), 200);
  }, ms);
}

export function fmtTime(unixSeconds) {
  if (!unixSeconds) return "—";
  const date = new Date(unixSeconds * 1000);
  return date.toLocaleString("vi-VN", { hour12: false });
}

export function fmtRelative(unixSeconds) {
  if (!unixSeconds) return "—";
  const diff = Math.floor(Date.now() / 1000 - unixSeconds);
  if (diff < 60) return `${diff}s trước`;
  if (diff < 3600) return `${Math.floor(diff / 60)}p trước`;
  if (diff < 86400) return `${Math.floor(diff / 3600)}h trước`;
  return `${Math.floor(diff / 86400)}d trước`;
}
