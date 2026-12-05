import { h, icon, toast } from "../ui.js";
import { api } from "../api.js";
import { card, statTile, statusBadge, emptyState, skeleton, spinner } from "../components.js";
import { state, addTeardown } from "../store.js";

export async function renderDashboard(root) {
  const statsBox = h("div", { class: "grid gap-3 sm:grid-cols-2 xl:grid-cols-4" }, skeleton(1), skeleton(1), skeleton(1), skeleton(1));
  const workerBox = h("div", { class: "space-y-2" }, skeleton(2));
  const logsBox = h("div", { class: "space-y-2" }, skeleton(3));
  const actionsBox = h("div", { class: "grid gap-2 sm:grid-cols-2" });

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
          h("h2", { class: "text-[15px] font-semibold tracking-tight text-mist-100" }, "Tổng quan vận hành"),
          h("p", { class: "mt-0.5 text-[12px] text-mist-400" }, "Theo dõi tài khoản, kênh và tác vụ chuyển tiếp."),
        ),
        h(
          "div",
          { class: "flex gap-2" },
          h("button", { class: "btn-ghost", onclick: () => load() }, h("span", { html: icon("refresh", "size-4") }), "Làm mới"),
          h("a", { class: "btn-primary", href: "#/jobs" }, h("span", { html: icon("plus", "size-4") }), "Tác vụ mới"),
        ),
      ),
      statsBox,
      h(
        "div",
        { class: "grid gap-4 xl:grid-cols-[1.5fr_1fr]" },
        card({ title: "Nhật ký gần đây", subtitle: "Sự kiện mới nhất từ hệ thống", body: logsBox }),
        h(
          "div",
          { class: "space-y-4" },
          card({ title: "Trạng thái Telegram", subtitle: "Kết nối tới worker", body: workerBox }),
          card({ title: "Lối tắt", body: actionsBox }),
        ),
      ),
    ),
  );

  const paintActions = () => {
    actionsBox.replaceChildren(
      quickLink("Thêm kênh", "channels", "channels"),
      quickLink("Quản lý tài khoản", "accounts", "accounts"),
      quickLink("Xem tác vụ", "jobs", "jobs"),
      quickLink("Cấu hình", "settings", "settings"),
    );
  };

  const load = async () => {
    try {
      const [overview, worker] = await Promise.all([api.overview(), api.workerStatus().catch(() => null)]);
      const stats = overview.stats || {};
      state.cachedStats = stats;
      state.activeJob = overview.activeJob || 0;
      paintStats(stats, overview.activeJob);
      paintLogs(overview.logs || []);
      paintWorker(worker?.worker);
    } catch (error) {
      toast(error.message, "error");
    }
  };

  const paintStats = (stats, activeJob) => {
    statsBox.replaceChildren(
      statTile({ label: "Tài khoản", value: stats.accounts ?? 0, hint: "Đã liên kết Telegram", icon: "accounts" }),
      statTile({ label: "Kênh / nhóm", value: stats.channels ?? 0, hint: "Mục tiêu đã lưu", icon: "channels" }),
      statTile({
        label: "Tác vụ",
        value: stats.jobs ?? 0,
        hint: activeJob ? `#${activeJob} đang chạy` : `${stats.pending ?? 0} đang chờ`,
        icon: "jobs",
        tone: activeJob ? "text-warn-400" : "text-mist-100",
      }),
      statTile({
        label: "Hoàn tất",
        value: stats.completed ?? 0,
        hint: `${stats.logs ?? 0} sự kiện ghi nhận`,
        icon: "check",
        tone: "text-accent-300",
      }),
    );
  };

  const paintLogs = (logs) => {
    state.cachedLogs = logs;
    if (!logs.length) {
      logsBox.replaceChildren(
        emptyState({ title: "Chưa có hoạt động", description: "Nhật ký sẽ xuất hiện khi bạn thêm kênh hoặc chạy tác vụ." }),
      );
      return;
    }
    logsBox.replaceChildren(
      h(
        "ul",
        { class: "space-y-1.5" },
        ...logs.map((entry) =>
          h(
            "li",
            { class: "flex items-start gap-2.5 rounded-lg border border-ink-800 bg-ink-850/60 px-3 py-2" },
            levelDot(entry.level),
            h(
              "div",
              { class: "min-w-0 flex-1" },
              h("p", { class: "truncate text-[12px] text-mist-200" }, entry.message),
              h("p", { class: "font-mono text-[10px] text-ink-500" }, `${entry.kind} · ${fmtClock(entry.createdAt)}`),
            ),
          ),
        ),
      ),
    );
  };

  const paintWorker = (worker) => {
    if (!worker) {
      workerBox.replaceChildren(
        h("p", { class: "text-[12px] text-danger-400" }, "Không gọi được worker Telegram."),
        h("p", { class: "mt-1 text-[11px] text-ink-500" }, "Chạy start.bat để khởi động telegram-worker."),
      );
      return;
    }
    const rows = [
      ["Cấu hình API", worker.configured],
      ["Kết nối", worker.connected],
      ["Đăng nhập", worker.authorized],
    ];
    workerBox.replaceChildren(
      h(
        "div",
        { class: "space-y-1.5" },
        ...rows.map(([label, ok]) =>
          h(
            "div",
            { class: "flex items-center justify-between rounded-lg border border-ink-800 px-3 py-2" },
            h("span", { class: "text-[12px] text-mist-300" }, label),
            ok ? statusBadge("online") : statusBadge("offline"),
          ),
        ),
        h(
          "div",
          { class: "flex items-center justify-between px-1 pt-1" },
          h("span", { class: "text-[11px] text-ink-500" }, "Tài khoản"),
          h("span", { class: "font-mono text-[11px] text-mist-300" }, worker.username || "—"),
        ),
        worker.lastError
          ? h("p", { class: "rounded-lg border border-warn-400/30 bg-warn-400/5 px-3 py-2 text-[11px] text-warn-400" }, worker.lastError)
          : null,
      ),
    );
  };

  paintActions();
  await load();
  const timer = setInterval(load, 15000);
  addTeardown(() => clearInterval(timer));
  return () => clearInterval(timer);
}

function quickLink(label, route, iconName) {
  return h(
    "a",
    { class: "btn-ghost justify-start", href: `#/${route}` },
    h("span", { html: icon(iconName, "size-4") }),
    label,
  );
}

function levelDot(level) {
  const tone =
    level === "error"
      ? "bg-danger-500"
      : level === "warn"
        ? "bg-warn-400"
        : level === "info"
          ? "bg-accent-400"
          : "bg-ink-500";
  return h("span", { class: `mt-1.5 size-1.5 shrink-0 rounded-full ${tone}` });
}

function fmtClock(unix) {
  if (!unix) return "—";
  return new Date(unix * 1000).toLocaleTimeString("vi-VN", { hour12: false });
}
