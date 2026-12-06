import { h, icon, toast, fmtTime } from "../ui.js";
import { api } from "../api.js";
import { card, emptyState, skeleton, badge } from "../components.js";
import { addTeardown } from "../store.js";

const LEVELS = [
  { key: "all", label: "Tất cả" },
  { key: "info", label: "Thông tin" },
  { key: "warn", label: "Cảnh báo" },
  { key: "error", label: "Lỗi" },
];

const LEVEL_TONES = {
  info: "text-accent-300 border-accent-600/40 bg-accent-500/10",
  warn: "text-warn-400 border-warn-400/40 bg-warn-400/10",
  error: "text-danger-400 border-danger-500/40 bg-danger-500/10",
  debug: "text-mist-400 border-ink-600 bg-ink-800",
};

export async function renderLogs(root) {
  const listBox = h("div", { class: "space-y-1.5" }, skeleton(6));
  let filter = "all";
  let entries = [];

  const filterRow = h("div", { class: "flex flex-wrap gap-1.5" });
  const paintFilters = () => {
    filterRow.replaceChildren(
      ...LEVELS.map((level) =>
        h(
          "button",
          {
            type: "button",
            class: `chip ${filter === level.key ? "border-accent-600/50 bg-accent-500/10 text-accent-300" : "border-ink-700 bg-ink-850 text-mist-400"}`,
            onclick: () => {
              filter = level.key;
              paintFilters();
              paint();
            },
          },
          level.label,
        ),
      ),
    );
  };

  root.append(
    h(
      "div",
      { class: "space-y-4" },
      h(
        "div",
        { class: "flex flex-wrap items-end justify-between gap-3" },
        h(
          "div",
          {},
          h("h2", { class: "text-[15px] font-semibold tracking-tight text-mist-100" }, "Nhật ký hệ thống"),
          h("p", { class: "mt-0.5 text-[12px] text-mist-400" }, "Sự kiện xác thực, tác vụ và kênh."),
        ),
        h("button", { class: "btn-ghost", onclick: () => load() }, h("span", { html: icon("refresh", "size-4") }), "Làm mới"),
      ),
      card({ title: "Bộ lọc", body: filterRow }),
      card({ title: "Sự kiện", body: listBox }),
    ),
  );

  const load = async () => {
    try {
      const { logs } = await api.logs(200);
      entries = logs || [];
      paint();
    } catch (error) {
      toast(error.message, "error");
    }
  };

  const paint = () => {
    const visible = filter === "all" ? entries : entries.filter((e) => e.level === filter);
    if (!visible.length) {
      listBox.replaceChildren(emptyState({ title: "Không có sự kiện", description: "Chưa có bản ghi phù hợp bộ lọc.", iconName: "logs" }));
      return;
    }
    listBox.replaceChildren(
      ...visible.map((entry) =>
        h(
          "div",
          { class: "flex items-start gap-2.5 rounded-lg border border-ink-800 bg-ink-850/40 px-3 py-2" },
          badge(entry.level, LEVEL_TONES[entry.level] || LEVEL_TONES.debug),
          h(
            "div",
            { class: "min-w-0 flex-1" },
            h("p", { class: "text-[12px] text-mist-200" }, entry.message),
            h("p", { class: "mt-0.5 font-mono text-[10px] text-ink-500" }, `${entry.kind} · ${fmtTime(entry.createdAt)}`),
          ),
        ),
      ),
    );
  };

  paintFilters();
  await load();
  addTeardown(() => {});
  return () => {};
}
