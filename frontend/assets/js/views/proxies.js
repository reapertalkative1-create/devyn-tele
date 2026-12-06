import { h, icon, toast } from "../ui.js";
import { api } from "../api.js";
import { card, emptyState, spinner, badge } from "../components.js";
import { addTeardown } from "../store.js";

const STRENGTH = {
  strong: { label: "Mạnh", tone: "text-accent-300 border-accent-600/50 bg-accent-500/10" },
  medium: { label: "Trung bình", tone: "text-warn-400 border-warn-400/40 bg-warn-400/10" },
  weak: { label: "Yếu", tone: "text-mist-400 border-ink-600 bg-ink-800" },
  dead: { label: "Die", tone: "text-danger-400 border-danger-500/40 bg-danger-500/10" },
};

export async function renderProxies(root) {
  const state = {
    rows: [],
    filter: "all",
    dedupe: true,
    checking: false,
    elapsedMs: 0,
  };

  const statsBox = h("div", { class: "grid grid-cols-2 gap-2 sm:grid-cols-4" });
  const inputArea = h("textarea", {
    class: "input-mono min-h-[112px] resize-y leading-relaxed",
    placeholder: "1.2.3.4:1080\nsocks5://user:pass@5.6.7.8:1080\nhttp://9.9.9.9:8080",
    spellcheck: "false",
    autocomplete: "off",
  });
  const listBox = h("div", { class: "space-y-2" });
  const filterRow = h("div", { class: "flex flex-wrap items-center gap-1.5" });
  const dedupeToggle = h("input", { type: "checkbox", checked: true, class: "size-3.5 accent-accent-500" });
  const fileInput = h("input", { type: "file", accept: ".txt,text/plain", class: "hidden" });

  const checkBtn = h(
    "button",
    { class: "btn-primary", onclick: () => runCheck() },
    h("span", { html: icon("play", "size-4") }),
    "Kiểm tra tất cả",
  );
  const exportAlive = h(
    "button",
    { class: "btn-ghost", onclick: () => exportList("alive") },
    h("span", { html: icon("check", "size-4") }),
    "Xuất proxy sống",
  );
  const exportDead = h(
    "button",
    { class: "btn-ghost", onclick: () => exportList("dead") },
    h("span", { html: icon("x", "size-4") }),
    "Xuất proxy die",
  );
  const removeDeadBtn = h(
    "button",
    { class: "btn-danger", onclick: () => removeDead() },
    h("span", { html: icon("trash", "size-4") }),
    "Loại bỏ proxy die",
  );

  dedupeToggle.addEventListener("change", () => {
    state.dedupe = dedupeToggle.checked;
    paintFilterRow();
  });

  fileInput.addEventListener("change", async () => {
    const file = fileInput.files?.[0];
    if (!file) return;
    try {
      const text = await file.text();
      inputArea.value = text;
      toast(`Đã nạp ${file.name} (${text.split(/\r?\n/).filter(Boolean).length} dòng)`, "success");
    } catch (error) {
      toast(error.message, "error");
    } finally {
      fileInput.value = "";
    }
  });

  root.append(
    h(
      "div",
      { class: "space-y-3" },
      h(
        "div",
        { class: "flex flex-wrap items-end justify-between gap-3" },
        h(
          "div",
          {},
          h("h2", { class: "text-[15px] font-semibold tracking-tight text-mist-100" }, "Kiểm tra proxy"),
          h("p", { class: "mt-0.5 text-[12px] text-mist-400" }, "Nạp danh sách, kiểm tra tới api.telegram.org, lọc trùng và xuất kết quả."),
        ),
        h(
          "div",
          { class: "flex flex-wrap gap-2" },
          h("button", { class: "btn-ghost", onclick: () => fileInput.click() }, h("span", { html: icon("logs", "size-4") }), "Nhập file .txt"),
          checkBtn,
        ),
      ),
      statsBox,
      card({
        title: "Danh sách proxy",
        subtitle: "Mỗi dòng một proxy — host:port, host:port:user:pass hoặc URL đầy đủ",
        actions: h(
          "label",
          { class: "flex cursor-pointer items-center gap-1.5 text-[11px] text-mist-400" },
          dedupeToggle,
          "Lọc trùng",
        ),
        body: h(
          "div",
          { class: "space-y-2" },
          inputArea,
          h(
            "div",
            { class: "flex flex-wrap items-center gap-2" },
            h("button", { class: "btn-ghost", onclick: () => loadList() }, h("span", { html: icon("refresh", "size-4") }), "Nạp danh sách"),
            h("button", { class: "btn-ghost", onclick: () => dedupeRows() }, h("span", { html: icon("check", "size-4") }), "Lọc trùng"),
            h("button", { class: "btn-ghost", onclick: () => clearAll() }, "Xóa trắng"),
            exportAlive,
            exportDead,
            removeDeadBtn,
            fileInput,
          ),
        ),
      }),
      card({
        title: "Kết quả",
        actions: filterRow,
        body: listBox,
      }),
    ),
  );

  const loadList = async () => {
    const text = inputArea.value.trim();
    if (!text) {
      toast("Chưa có proxy nào để nạp", "warn");
      return;
    }
    try {
      const { entries, lines, stats } = await api.parseProxies(text);
      const chosen = state.dedupe
        ? entries.map((entry) => ({ original: entry.original, url: entry.url }))
        : (lines || [])
            .filter((line) => line.valid)
            .map((line) => ({ original: line.original, url: line.url }));

      state.rows = chosen.map((entry) => ({
        proxy: entry.original || entry.url,
        url: entry.url,
        result: null,
        strength: "pending",
      }));
      state.elapsedMs = 0;
      paintStats(stats);
      paintFilterRow();
      paintRows();
      if (state.dedupe && stats.duplicates > 0) {
        toast(`Đã lọc ${stats.duplicates} dòng trùng`, "info");
      }
      if (stats.invalid > 0) {
        toast(`Bỏ qua ${stats.invalid} dòng không hợp lệ`, "warn");
      }
    } catch (error) {
      toast(error.message, "error");
    }
  };

  /** Remove duplicate proxies from the current list on demand. */
  const dedupeRows = () => {
    if (!state.rows.length) {
      toast("Chưa có proxy nào để lọc trùng", "warn");
      return;
    }
    const seen = new Set();
    const before = state.rows.length;
    const kept = [];
    for (const row of state.rows) {
      const key = row.url;
      if (seen.has(key)) continue;
      seen.add(key);
      kept.push(row);
    }
    const removed = before - kept.length;
    state.rows = kept;
    paintStats(null);
    paintFilterRow();
    paintRows();
    toast(removed ? `Đã loại ${removed} proxy trùng` : "Không có proxy trùng", removed ? "success" : "info");
  };

  const clearAll = () => {
    inputArea.value = "";
    state.rows = [];
    state.elapsedMs = 0;
    paintStats(null);
    paintFilterRow();
    paintRows();
  };

  const runCheck = async () => {
    if (state.checking) return;
    if (!state.rows.length) {
      await loadList();
      if (!state.rows.length) return;
    }
    state.checking = true;
    checkBtn.disabled = true;
    checkBtn.replaceChildren(spinner("size-4"), "Đang kiểm tra…");
    try {
      const { results, alive, dead, total, elapsedMs } = await api.checkProxies(
        state.rows.map((row) => row.url),
      );
      state.rows = state.rows.map((row, index) => {
        const result = results[index]?.result || null;
        return {
          ...row,
          result,
          strength: results[index]?.strength || "dead",
        };
      });
      state.elapsedMs = elapsedMs;
      paintStats({ total, alive, dead, duplicates: 0, invalid: 0 });
      paintFilterRow();
      paintRows();
      toast(`${alive} sống · ${dead} die`, alive ? "success" : "warn");
    } catch (error) {
      toast(error.message, "error");
    } finally {
      state.checking = false;
      checkBtn.disabled = false;
      checkBtn.replaceChildren(h("span", { html: icon("play", "size-4") }), "Kiểm tra tất cả");
    }
  };

  const removeDead = () => {
    const dead = state.rows.filter((row) => row.strength === "dead").length;
    if (!dead) {
      toast("Không có proxy die để loại bỏ", "info");
      return;
    }
    state.rows = state.rows.filter((row) => row.strength !== "dead");
    paintStats(null);
    paintFilterRow();
    paintRows();
    toast(`Đã loại bỏ ${dead} proxy die`, "success");
  };

  const exportList = (kind) => {
    const wantAlive = kind === "alive";
    const rows = state.rows.filter((row) =>
      wantAlive ? row.strength !== "dead" && row.strength !== "pending" : row.strength === "dead",
    );
    if (!rows.length) {
      toast(wantAlive ? "Chưa có proxy sống để xuất" : "Chưa có proxy die để xuất", "warn");
      return;
    }
    const content = rows.map((row) => row.url).join("\n") + "\n";
    const blob = new Blob([content], { type: "text/plain;charset=utf-8" });
    const url = URL.createObjectURL(blob);
    const anchor = h("a", {
      href: url,
      download: `devyn-proxies-${wantAlive ? "alive" : "dead"}-${stamp()}.txt`,
    });
    document.body.append(anchor);
    anchor.click();
    anchor.remove();
    setTimeout(() => URL.revokeObjectURL(url), 1500);
    toast(`Đã xuất ${rows.length} proxy ${wantAlive ? "sống" : "die"}`, "success");
  };

  const paintStats = (stats) => {
    const alive = state.rows.filter((row) => row.strength !== "dead" && row.strength !== "pending").length;
    const dead = state.rows.filter((row) => row.strength === "dead").length;
    const pending = state.rows.filter((row) => row.strength === "pending").length;
    const tiles = [
      { label: "Tổng", value: state.rows.length, tone: "text-mist-100" },
      { label: "Sống", value: alive, tone: "text-accent-300" },
      { label: "Die", value: dead, tone: "text-danger-400" },
      {
        label: pending ? "Chờ kiểm tra" : "Đã lọc trùng",
        value: pending ? pending : stats?.duplicates ?? 0,
        tone: "text-ink-500",
        hint: state.elapsedMs ? `${(state.elapsedMs / 1000).toFixed(1)}s` : null,
      },
    ];
  statsBox.replaceChildren(
    ...tiles.map((tile) =>
      h(
        "div",
        { class: "surface-raised px-3 py-2" },
        h(
          "div",
          { class: "flex items-center justify-between gap-2" },
          h("p", { class: "text-[10px] font-semibold uppercase tracking-[0.12em] text-mist-400" }, tile.label),
          tile.hint ? h("span", { class: "font-mono text-[9px] text-ink-500" }, tile.hint) : null,
        ),
        h("span", { class: `font-mono text-xl font-semibold tabular-nums ${tile.tone}` }, String(tile.value)),
      ),
    ),
  );
  };

  const paintFilterRow = () => {
    const counts = {
      all: state.rows.length,
      alive: state.rows.filter((row) => row.strength !== "dead" && row.strength !== "pending").length,
      dead: state.rows.filter((row) => row.strength === "dead").length,
      pending: state.rows.filter((row) => row.strength === "pending").length,
    };
    const options = [
      { key: "all", label: "Tất cả" },
      { key: "alive", label: "Sống" },
      { key: "dead", label: "Die" },
      { key: "pending", label: "Chờ" },
    ];
    filterRow.replaceChildren(
      ...options.map((option) =>
        h(
          "button",
          {
            type: "button",
            class: `chip ${state.filter === option.key ? "border-accent-600/50 bg-accent-500/10 text-accent-300" : "border-ink-700 bg-ink-850 text-mist-400"}`,
            onclick: () => {
              state.filter = option.key;
              paintFilterRow();
              paintRows();
            },
          },
          `${option.label} ${counts[option.key]}`,
        ),
      ),
    );
  };

  const paintRows = () => {
    if (!state.rows.length) {
      listBox.replaceChildren(
        emptyState({
          title: "Chưa có proxy",
          description: "Dán danh sách hoặc nhập file .txt, bấm Nạp danh sách rồi Kiểm tra tất cả.",
          iconName: "shield",
        }),
      );
      return;
    }
    const visible = state.rows.filter((row) => {
      if (state.filter === "all") return true;
      if (state.filter === "alive") return row.strength !== "dead" && row.strength !== "pending";
      return row.strength === state.filter;
    });
    if (!visible.length) {
      listBox.replaceChildren(
        emptyState({ title: "Không có mục phù hợp", description: "Thử đổi bộ lọc.", iconName: "shield" }),
      );
      return;
    }
    listBox.replaceChildren(
      h(
        "div",
        { class: "-mx-4 overflow-x-auto px-4" },
        h(
          "table",
          { class: "w-full min-w-[660px] border-collapse" },
          h(
            "thead",
            {},
            h(
              "tr",
              {},
              h("th", { class: "table-head" }, "Proxy"),
              h("th", { class: "table-head" }, "Ping"),
              h("th", { class: "table-head" }, "Quốc gia"),
              h("th", { class: "table-head" }, "Độ mạnh"),
              h("th", { class: "table-head" }, "Kết quả"),
              h("th", { class: "table-head text-right" }, ""),
            ),
          ),
          h(
            "tbody",
            {},
            ...visible.map((row) =>
              h(
                "tr",
                {},
                h(
                  "td",
                  { class: "table-cell max-w-[240px]" },
                  h("p", { class: "truncate font-mono text-[11px] text-mist-100", title: row.url }, row.proxy),
                  row.result?.target ? h("p", { class: "truncate font-mono text-[10px] text-ink-500" }, row.result.target) : null,
                ),
                h("td", { class: "table-cell font-mono tabular-nums" }, pingCell(row)),
                h("td", { class: "table-cell" }, geoCell(row)),
                h("td", { class: "table-cell" }, badge(STRENGTH[row.strength]?.label || row.strength, STRENGTH[row.strength]?.tone)),
                h(
                  "td",
                  { class: "table-cell max-w-[200px]" },
                  h(
                    "p",
                    { class: `truncate text-[11px] ${row.result?.ok ? "text-mist-300" : row.strength === "pending" ? "text-ink-500" : "text-danger-400"}`, title: row.result?.message || "" },
                    row.result ? row.result.message : "Chưa kiểm tra",
                  ),
                ),
                h(
                  "td",
                  { class: "table-cell text-right" },
                  h(
                    "button",
                    {
                      class: "btn-ghost !px-1.5",
                      title: "Xóa khỏi danh sách",
                      onclick: () => removeRow(row),
                    },
                    h("span", { html: icon("trash", "size-3.5") }),
                  ),
                ),
              ),
            ),
          ),
        ),
      ),
    );
  };

  const removeRow = (row) => {
    state.rows = state.rows.filter((item) => item !== row);
    paintStats(null);
    paintFilterRow();
    paintRows();
  };

  paintStats(null);
  paintFilterRow();
  paintRows();
  addTeardown(() => {});
  return () => {};
}

function pingCell(row) {
  if (!row.result) return h("span", { class: "text-ink-500" }, "—");
  if (!row.result.ok) return h("span", { class: "text-danger-400" }, "—");
  const ms = row.result.latencyMs;
  const tone = ms <= 400 ? "text-accent-300" : ms <= 900 ? "text-warn-400" : "text-mist-400";
  return h("span", { class: tone }, `${ms} ms`);
}

function geoCell(row) {
  const geo = row.result?.geo;
  if (!geo) {
    return h("span", { class: "text-ink-500" }, row.strength === "pending" ? "—" : "—");
  }
  return h(
    "div",
    { class: "flex items-center gap-1.5" },
    h("span", { class: "text-[13px] leading-none" }, geo.flag || "🌐"),
    h(
      "div",
      { class: "min-w-0" },
      h("p", { class: "truncate text-[11px] text-mist-200" }, geo.country || geo.countryCode),
      geo.isp ? h("p", { class: "truncate text-[10px] text-ink-500", title: geo.isp }, geo.isp) : null,
    ),
  );
}

function stamp() {
  const now = new Date();
  const pad = (value) => String(value).padStart(2, "0");
  return `${now.getFullYear()}${pad(now.getMonth() + 1)}${pad(now.getDate())}-${pad(now.getHours())}${pad(now.getMinutes())}`;
}
