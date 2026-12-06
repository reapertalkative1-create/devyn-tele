/** Shared frontend state. */

export const state = {
  session: null,
  busy: false,
  activeJob: 0,
  cachedStats: null,
  cachedLogs: [],
  channels: [],
  accounts: [],
  settings: null,
  teardown: [],
};

export function resetState() {
  state.busy = false;
  state.activeJob = 0;
  state.cachedStats = null;
  state.cachedLogs = [];
  state.channels = [];
  state.accounts = [];
  state.settings = null;
  for (const fn of state.teardown.splice(0)) {
    try {
      fn();
    } catch {
      /* ignore cleanup errors */
    }
  }
}

export function addTeardown(fn) {
  state.teardown.push(fn);
  return fn;
}

export const NAV = [
  { key: "dashboard", label: "Dashboard", icon: "dashboard" },
  { key: "accounts", label: "Accounts", icon: "accounts" },
  { key: "proxies", label: "Proxies", icon: "shield" },
  { key: "channels", label: "Channels", icon: "channels" },
  { key: "jobs", label: "Jobs", icon: "jobs" },
  { key: "logs", label: "Logs", icon: "logs" },
  { key: "settings", label: "Settings", icon: "settings" },
];

export function currentRoute() {
  const hash = location.hash.replace(/^#\/?/, "").split("?")[0];
  return NAV.some((item) => item.key === hash) ? hash : "dashboard";
}
