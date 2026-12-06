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
  { key: "dashboard", label: "Tổng quan", icon: "dashboard" },
  { key: "accounts", label: "Tài khoản", icon: "accounts" },
  { key: "channels", label: "Kênh", icon: "channels" },
  { key: "jobs", label: "Tác vụ", icon: "jobs" },
  { key: "logs", label: "Nhật ký", icon: "logs" },
  { key: "settings", label: "Cấu hình", icon: "settings" },
];

export function currentRoute() {
  const hash = location.hash.replace(/^#\/?/, "").split("?")[0];
  return NAV.some((item) => item.key === hash) ? hash : "dashboard";
}
