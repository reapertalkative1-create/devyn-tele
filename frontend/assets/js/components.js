import { h, icon } from "./ui.js";

export function badge(label, tone = "text-mist-300 border-ink-600 bg-ink-800") {
  return h("span", { class: `chip ${tone}` }, label);
}

const STATUS_TONES = {
  online: "text-accent-300 border-accent-600/50 bg-accent-500/10",
  completed: "text-accent-300 border-accent-600/50 bg-accent-500/10",
  resolved: "text-accent-300 border-accent-600/50 bg-accent-500/10",
  ready: "text-accent-300 border-accent-600/50 bg-accent-500/10",
  pending: "text-warn-400 border-warn-400/40 bg-warn-400/10",
  running: "text-warn-400 border-warn-400/40 bg-warn-400/10",
  code_sent: "text-warn-400 border-warn-400/40 bg-warn-400/10",
  password_needed: "text-warn-400 border-warn-400/40 bg-warn-400/10",
  failed: "text-danger-400 border-danger-500/40 bg-danger-500/10",
  error: "text-danger-400 border-danger-500/40 bg-danger-500/10",
  unreachable: "text-danger-400 border-danger-500/40 bg-danger-500/10",
  offline: "text-mist-400 border-ink-600 bg-ink-800",
  unknown: "text-mist-400 border-ink-600 bg-ink-800",
  canceled: "text-mist-400 border-ink-600 bg-ink-800",
};

export function statusBadge(status) {
  const labels = {
    online: "Trực tuyến",
    offline: "Ngoại tuyến",
    pending: "Đang chờ",
    running: "Đang chạy",
    completed: "Hoàn tất",
    failed: "Thất bại",
    canceled: "Đã hủy",
    resolved: "Hợp lệ",
    unreachable: "Không tới được",
    unknown: "Chưa rõ",
    code_sent: "Đã gửi mã",
    password_needed: "Cần 2FA",
    ready: "Sẵn sàng",
  };
  return h("span", { class: `chip ${STATUS_TONES[status] || STATUS_TONES.unknown}` }, labels[status] || status);
}

export function card({ title, subtitle, actions, body, class: extra = "" }) {
  const header =
    title || subtitle || actions
      ? h(
          "div",
          { class: "flex items-start justify-between gap-3 border-b border-ink-700/70 px-4 py-3" },
          h(
            "div",
            { class: "min-w-0" },
            title ? h("h2", { class: "truncate text-[13px] font-semibold tracking-tight text-mist-100" }, title) : null,
            subtitle ? h("p", { class: "mt-0.5 text-[12px] text-mist-400" }, subtitle) : null,
          ),
          actions ? h("div", { class: "flex shrink-0 items-center gap-2" }, actions) : null,
        )
      : null;
  return h("section", { class: `surface ${extra}` }, header, h("div", { class: "p-4" }, body));
}

export function statTile({ label, value, hint, icon: iconName, tone = "text-mist-100" }) {
  return h(
    "div",
    { class: "surface-raised p-4" },
    h(
      "div",
      { class: "flex items-center justify-between" },
      h("span", { class: "text-[10px] font-semibold uppercase tracking-[0.14em] text-mist-400" }, label),
      h("span", { class: "text-ink-500", html: icon(iconName, "size-4") }),
    ),
    h("div", { class: `stat-value mt-2 ${tone}` }, value),
    hint ? h("p", { class: "mt-1 text-[11px] text-mist-400" }, hint) : null,
  );
}

export function emptyState({ title, description, action, iconName = "layers" }) {
  return h(
    "div",
    { class: "flex flex-col items-center justify-center gap-2 px-6 py-10 text-center" },
    h("div", {
      class: "mb-1 flex size-10 items-center justify-center rounded-lg border border-ink-700 bg-ink-800 text-ink-500",
      html: icon(iconName, "size-5"),
    }),
    h("h3", { class: "text-[13px] font-semibold text-mist-100" }, title),
    h("p", { class: "max-w-sm text-[12px] leading-relaxed text-mist-400" }, description),
    action || null,
  );
}

export function field({ label, hint, control }) {
  return h(
    "div",
    {},
    h("label", { class: "label" }, label),
    control,
    hint ? h("p", { class: "mt-1 text-[11px] text-mist-400" }, hint) : null,
  );
}

export function toggle({ label, description, checked, onChange }) {
  const input = h("input", { type: "checkbox", checked, class: "peer sr-only" });
  input.addEventListener("change", () => onChange(input.checked));
  return h(
    "label",
    { class: "flex cursor-pointer items-start justify-between gap-4 rounded-lg px-1 py-2" },
    input,
    h(
      "span",
      { class: "min-w-0" },
      h("span", { class: "block text-[13px] font-medium text-mist-200" }, label),
      description ? h("span", { class: "mt-0.5 block text-[11px] text-mist-400" }, description) : null,
    ),
    h(
      "span",
      {
        class:
          "relative mt-0.5 h-5 w-9 shrink-0 rounded-full border border-ink-600 bg-ink-800 transition peer-checked:border-accent-600/50 peer-checked:bg-accent-500/30",
      },
      h("span", {
        "aria-hidden": "true",
        class:
          "pointer-events-none absolute left-0.5 top-0.5 size-3.5 rounded-full bg-mist-400 transition peer-checked:translate-x-4 peer-checked:bg-accent-400",
      }),
    ),
  );
}

export function spinner(size = "size-4") {
  return h("span", {
    class: `${size} animate-spin rounded-full border-2 border-ink-600 border-t-accent-400`,
    role: "status",
    "aria-label": "Đang tải",
  });
}

export function skeleton(rows = 3) {
  return h(
    "div",
    { class: "space-y-2" },
    Array.from({ length: rows }, () => h("div", { class: "h-9 animate-pulse rounded-lg bg-ink-800/70" })),
  );
}

export function modal({ title, body, footer, onClose, wide = false, size = "md" }) {
  const width = {
    md: "max-w-lg",
    wide: "max-w-3xl",
    xl: "max-w-[80rem]",
  }[size] || (wide ? "max-w-3xl" : "max-w-lg");
  const overlay = h("div", {
    class: "fixed inset-0 z-40 flex items-end justify-center bg-black/70 p-0 backdrop-blur-sm sm:items-center sm:p-4",
    role: "dialog",
    "aria-modal": "true",
  });
  const close = () => {
    overlay.remove();
    onClose?.();
  };
  const tall = wide || size === "xl";
  const shell = h(
    "div",
    {
      class: `surface flex w-full flex-col overflow-hidden rounded-b-none sm:rounded-xl ${width} ${
        tall ? "max-h-[92vh] sm:max-h-[88vh]" : "max-h-[92vh]"
      }`,
    },
    h(
      "div",
      { class: "flex shrink-0 items-center justify-between border-b border-ink-700/70 px-4 py-3" },
      h("h2", { class: "text-[13px] font-semibold text-mist-100" }, title),
      h("button", { class: "btn-ghost size-7 !px-0", onclick: close, "aria-label": "Đóng" }, h("span", { html: icon("x", "size-4") })),
    ),
    h("div", { class: `overflow-y-auto p-4 ${tall ? "flex-1" : "max-h-[70vh]"}` }, body),
    footer ? h("div", { class: "flex shrink-0 justify-end gap-2 border-t border-ink-700/70 px-4 py-3" }, footer) : null,
  );
  overlay.append(shell);
  overlay.addEventListener("click", (event) => {
    if (event.target === overlay) close();
  });
  document.body.append(overlay);
  return { close, overlay };
}
