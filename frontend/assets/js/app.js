/** App shell: sidebar, header, router, session guard. */

import { h, icon, toast } from "./ui.js";
import { api } from "./api.js";
import { state, NAV, currentRoute, resetState } from "./store.js";
import { renderDashboard } from "./views/dashboard.js";
import { renderAccounts } from "./views/accounts.js";
import { renderProxies } from "./views/proxies.js";
import { renderChannels } from "./views/channels.js";
import { renderJobs } from "./views/jobs.js";
import { renderLogs } from "./views/logs.js";
import { renderSettings } from "./views/settings.js";

const VIEWS = {
  dashboard: renderDashboard,
  accounts: renderAccounts,
  proxies: renderProxies,
  channels: renderChannels,
  jobs: renderJobs,
  logs: renderLogs,
  settings: renderSettings,
};

let currentCleanup = null;
const appEl = document.getElementById("app");

export async function boot() {
  try {
    const session = await api.session();
    if (!session.authenticated) {
      location.replace("/login.html");
      return;
    }
    state.session = session;
    renderShell();
    route();
  } catch (error) {
    appEl.replaceChildren(renderBootError(error));
  }
}

function renderBootError(error) {
  return h(
    "div",
    { class: "grid min-h-screen place-items-center p-6" },
    h(
      "div",
      { class: "surface max-w-md p-6 text-center" },
      h("h1", { class: "text-[15px] font-semibold text-mist-100" }, "Không tải được dashboard"),
      h("p", { class: "mt-2 text-[12px] text-mist-400" }, error.message),
      h("a", { class: "btn-primary mt-4", href: "/login.html" }, "Đăng nhập lại"),
    ),
  );
}

function renderShell() {
  const nav = h(
    "nav",
    { class: "space-y-1", "aria-label": "Điều hướng chính" },
    ...NAV.map((item) =>
      h(
        "a",
        { class: "nav-link", href: `#/${item.key}`, dataset: { nav: item.key }, onclick: closeDrawer },
        h("span", { class: "nav-dot" }),
        h("span", { class: "text-ink-500", html: icon(item.icon, "size-4") }),
        item.label,
      ),
    ),
  );

  const sidebar = h(
    "aside",
    {
      class:
        "fixed inset-y-0 left-0 z-30 flex w-[248px] -translate-x-full flex-col border-r border-ink-800 bg-ink-950/95 backdrop-blur transition-transform duration-200 lg:static lg:translate-x-0",
      id: "sidebar",
    },
    h(
      "div",
      { class: "flex items-center gap-2.5 border-b border-ink-800 px-4 py-3.5" },
      h("div", {
        class: "flex size-7 items-center justify-center rounded-md border border-accent-600/50 bg-accent-500/15 text-accent-300",
        html: icon("send", "size-4"),
      }),
      h(
        "div",
        { class: "min-w-0" },
        h("p", { class: "text-[13px] font-semibold tracking-tight text-mist-100" }, "devyn"),
        h("p", { class: "font-mono text-[10px] text-ink-500" }, "telegram forwarder"),
      ),
      h(
        "button",
        {
          class: "btn-ghost ml-auto !px-1.5 lg:hidden",
          onclick: closeDrawer,
          "aria-label": "Đóng menu",
        },
        h("span", { html: icon("x", "size-4") }),
      ),
    ),
    h("div", { class: "flex-1 overflow-y-auto p-2.5" }, nav),
    h(
      "div",
      { class: "border-t border-ink-800 p-2.5" },
      h(
        "div",
        { class: "flex items-center gap-2 rounded-lg px-2.5 py-2" },
        h("span", { class: "size-1.5 rounded-full bg-accent-400" }),
        h(
          "div",
          { class: "min-w-0 flex-1" },
          h("p", { class: "truncate text-[12px] text-mist-200" }, state.session?.username || "admin"),
          h("p", { class: "font-mono text-[10px] text-ink-500" }, state.session?.environment || "development"),
        ),
        h(
          "button",
          { class: "btn-ghost !px-1.5", title: "Đăng xuất", onclick: logout },
          h("span", { html: icon("logout", "size-4") }),
        ),
      ),
    ),
  );

  const scrim = h("div", {
    id: "scrim",
    class: "fixed inset-0 z-20 hidden bg-black/60 lg:hidden",
    onclick: closeDrawer,
  });

  const content = h("main", { class: "min-w-0 flex-1 px-4 py-4 sm:px-6 sm:py-6" });
  const header = h(
    "header",
    { class: "sticky top-0 z-20 border-b border-ink-800 bg-ink-950/85 backdrop-blur" },
    h(
      "div",
      { class: "flex items-center gap-3 px-4 py-3 sm:px-6" },
      h(
        "button",
        {
          class: "btn-ghost lg:hidden",
          onclick: openDrawer,
          "aria-label": "Mở menu",
        },
        h("span", { html: icon("menu", "size-4") }),
      ),
      h("h1", { class: "text-[14px] font-semibold tracking-tight text-mist-100", id: "page-title" }, "Dashboard"),
    ),
  );

  appEl.replaceChildren(
    h(
      "div",
      { class: "flex min-h-screen" },
      sidebar,
      scrim,
      h("div", { class: "flex min-w-0 flex-1 flex-col" }, header, content),
    ),
  );
}

function setTitle(text) {
  const el = document.getElementById("page-title");
  if (el) el.textContent = text;
}

/** Close the mobile drawer; it overlays the page on small screens. */
function closeDrawer() {
  document.getElementById("sidebar")?.classList.add("-translate-x-full");
  document.getElementById("scrim")?.classList.add("hidden");
}

function openDrawer() {
  document.getElementById("sidebar")?.classList.remove("-translate-x-full");
  document.getElementById("scrim")?.classList.remove("hidden");
}

function drawerIsOpen() {
  const el = document.getElementById("sidebar");
  return !!el && !el.classList.contains("-translate-x-full");
}

function syncNav(routeKey) {
  document.querySelectorAll("[data-nav]").forEach((link) => {
    const active = link.dataset.nav === routeKey;
    if (active) link.setAttribute("aria-current", "page");
    else link.removeAttribute("aria-current");
  });
}

export function route() {
  const key = currentRoute();
  const view = VIEWS[key] || renderDashboard;
  const label = NAV.find((item) => item.key === key)?.label || "Dashboard";
  setTitle(label);
  syncNav(key);
  closeDrawer();

  if (typeof currentCleanup === "function") {
    try {
      currentCleanup();
    } catch {
      /* ignore */
    }
  }
  resetState();

  const main = document.querySelector("main");
  if (!main) return;
  main.replaceChildren();

  try {
    currentCleanup = view(main) || null;
  } catch (error) {
    toast(error.message, "error");
    main.replaceChildren(
      h("div", { class: "surface p-6 text-center text-[12px] text-danger-400" }, error.message),
    );
  }
}

async function logout() {
  try {
    await api.logout();
  } catch {
    /* best effort */
  }
  location.replace("/login.html");
}

window.addEventListener("hashchange", route);
boot();
