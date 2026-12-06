import { h, icon, toast } from "../ui.js";
import { api } from "../api.js";
import { badge, emptyState, spinner } from "../components.js";

const STRENGTH = {
  strong: { label: "Mạnh", tone: "text-accent-300 border-accent-600/50 bg-accent-500/10" },
  medium: { label: "Trung bình", tone: "text-warn-400 border-warn-400/40 bg-warn-400/10" },
  weak: { label: "Yếu", tone: "text-mist-400 border-ink-600 bg-ink-800" },
  dead: { label: "Die", tone: "text-danger-400 border-danger-500/40 bg-danger-500/10" },
  pending: { label: "Chờ", tone: "text-ink-500 border-ink-700 bg-ink-850" },
};

const MAX_PROXIES = 10000;

// A dead proxy costs a full 8s timeout, so a single request over a large list
// leaves the UI blank for minutes. Checks run in batches sized to the backend
// concurrency cap so each batch resolves in one timeout window, and results
// plus the progress bar update as every batch lands.
const BATCH_SIZE = 32;
const BATCH_CONCURRENCY = 32;
const PARALLEL_BATCHES = 6;

/**
 * Bulk proxy workspace, embedded inside the Accounts "Kiểm tra proxy" dialog.
 *
 * It owns its state so the dialog can be opened repeatedly without leaking
 * listeners: everything is scoped to the returned element.
 */
export function createProxyPanel() {
  const state = {
    rows: [],
    duplicates: [],
    filter: "all",
    dedupe: true,
    checking: false,
    elapsedMs: 0,
  };

  const statsBox = h("div", { class: "grid grid-cols-2 gap-2 sm:grid-cols-4" });
  const inputArea = h("textarea", {
    class: "input-mono min-h-[92px] resize-y leading-relaxed",
    placeholder: "1.2.3.4:1080\nsocks5://user:pass@5.6.7.8:1080\nhttp://9.9.9.9:8080",
    spellcheck: "false",
    autocomplete: "off",
  });
  const hint = h("p", { class: "text-[11px] text-mist-400" }, `Mỗi dòng một proxy. Tối đa ${MAX_PROXIES.toLocaleString("vi-VN")} proxy mỗi lần.`);

  const listBox = h("div", { class: "space-y-2" });
  const dedupeToggle = h("input", { type: "checkbox", checked: true, class: "size-3.5 accent-accent-500" });
  const fileInput = h("input", { type: "file", accept: ".txt,text/plain", class: "hidden" });

  const importBtn = h(
    "button",
    { class: "btn-ghost", onclick: () => fileInput.click() },
    h("span", { html: icon("logs", "size-4") }),
    "Nhập file .txt",
  );
  const exportAlive = h(
    "button",
    { class: "btn-ghost", onclick: () => exportList("alive") },
    h("span", { html: icon("check", "size-4") }),
    "Xuất proxy sống",
  );
  const exportRegion = h(
    "button",
    { class: "btn-ghost", onclick: () => exportByRegion() },
    h("span", { html: icon("channels", "size-4") }),
    "Xuất theo khu vực",
  );
  const exportDead = h(
    "button",
    { class: "btn-ghost", onclick: () => exportList("dead") },
    h("span", { html: icon("x", "size-4") }),
    "Xuất proxy die",
  );
  const loadBtn = h(
    "button",
    { class: "btn-ghost", onclick: () => loadList() },
    h("span", { html: icon("refresh", "size-4") }),
    "Nạp danh sách",
  );
  const dedupeBtn = h(
    "button",
    { class: "btn-ghost", onclick: () => dedupeRows() },
    h("span", { html: icon("check", "size-4") }),
    "Lọc trùng",
  );
  const clearBtn = h("button", { class: "btn-ghost", onclick: () => clearAll() }, "Xóa trắng");
  const removeDeadBtn = h(
    "button",
    { class: "btn-danger", onclick: () => removeDead() },
    h("span", { html: icon("trash", "size-4") }),
    "Loại bỏ proxy die",
  );
  const checkBtn = h(
    "button",
    { class: "btn-primary", onclick: () => runCheck() },
    h("span", { html: icon("play", "size-4") }),
    "Kiểm tra tất cả",
  );

  const progressFill = h("div", {
    class: "h-1.5 w-0 rounded-full bg-accent-500 transition-[width] duration-200",
  });
  const progressTrack = h("div", { class: "hidden h-1.5 overflow-hidden rounded-full bg-ink-800" }, progressFill);
  const progressLabel = h("p", { class: "hidden text-[11px] text-mist-400" });

  const setProgress = (done, total) => {
    if (!total) {
      progressTrack.classList.add("hidden");
      progressLabel.classList.add("hidden");
      return;
    }
    progressTrack.classList.remove("hidden");
    progressLabel.classList.remove("hidden");
    progressFill.style.width = `${Math.round((done / total) * 100)}%`;
    progressLabel.textContent = `Đang kiểm tra ${done.toLocaleString("vi-VN")}/${total.toLocaleString("vi-VN")} proxy…`;
  };

  dedupeToggle.addEventListener("change", () => {
    state.dedupe = dedupeToggle.checked;
  });

  fileInput.addEventListener("change", async () => {
    const file = fileInput.files?.[0];
    if (!file) return;
    try {
      const text = await file.text();
      const count = text.split(/\r?\n/).filter((line) => line.trim()).length;
      if (count > MAX_PROXIES) {
        toast(`File có ${count.toLocaleString("vi-VN")} dòng, chỉ nạp ${MAX_PROXIES.toLocaleString("vi-VN")} dòng đầu`, "warn");
        inputArea.value = text.split(/\r?\n/).slice(0, MAX_PROXIES).join("\n");
      } else {
        inputArea.value = text;
      }
      toast(`Đã nạp ${file.name} (${Math.min(count, MAX_PROXIES).toLocaleString("vi-VN")} dòng)`, "success");
    } catch (error) {
      toast(error.message, "error");
    } finally {
      fileInput.value = "";
    }
  });

  const element = h(
    "div",
    { class: "space-y-3" },
    statsBox,
    h(
      "div",
      { class: "space-y-2" },
      inputArea,
      h(
        "div",
        { class: "flex flex-wrap items-center justify-between gap-2" },
        hint,
        h(
          "label",
          { class: "flex cursor-pointer items-center gap-1.5 text-[11px] text-mist-400" },
          dedupeToggle,
          "Lọc trùng khi nạp",
        ),
      ),
      h(
        "div",
        { class: "flex flex-wrap items-center gap-2" },
        importBtn,
        exportAlive,
        exportDead,
        exportRegion,
        fileInput,
      ),
      h(
        "div",
        { class: "flex flex-wrap items-center gap-2 border-t border-ink-800 pt-2" },
        loadBtn,
        dedupeBtn,
        clearBtn,
        removeDeadBtn,
        h("div", { class: "ml-auto" }, checkBtn),
      ),
      progressTrack,
      progressLabel,
    ),
    listBox,
  );

  const loadList = async () => {
    const text = inputArea.value.trim();
    if (!text) {
      toast("Chưa có proxy nào để nạp", "warn");
      return;
    }
    const rawCount = text.split(/\r?\n/).filter((line) => line.trim()).length;
    if (rawCount > MAX_PROXIES) {
      toast(`Danh sách vượt ${MAX_PROXIES.toLocaleString("vi-VN")} dòng, hãy rút gọn trước`, "error");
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
      state.duplicates = state.dedupe
        ? (lines || [])
            .filter((line) => line.duplicate)
            .map((line) => ({ proxy: line.original, url: line.url, result: null, strength: "pending" }))
        : [];
      state.elapsedMs = 0;
      state.filter = "all";
      paintStats();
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

  const dedupeRows = () => {
    if (!state.rows.length) {
      toast("Chưa có proxy nào để lọc trùng", "warn");
      return;
    }
    const seen = new Set();
    const kept = [];
    const removedRows = [];
    for (const row of state.rows) {
      if (seen.has(row.url)) {
        removedRows.push(row);
        continue;
      }
      seen.add(row.url);
      kept.push(row);
    }
    state.rows = kept;
    state.duplicates = [...state.duplicates, ...removedRows];
    paintStats();
    paintRows();
    toast(
      removedRows.length ? `Đã loại ${removedRows.length} proxy trùng` : "Không có proxy trùng",
      removedRows.length ? "success" : "info",
    );
  };

  const clearAll = () => {
    inputArea.value = "";
    state.rows = [];
    state.duplicates = [];
    state.elapsedMs = 0;
    state.filter = "all";
    paintStats();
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
    clearAllBtnDisabled(true);

    const total = state.rows.length;
    let done = 0;
    let alive = 0;
    let dead = 0;
    const started = performance.now();

    state.rows = state.rows.map((row) => ({ ...row, result: null, strength: "pending" }));
    paintStats();
    paintRows();
    setProgress(0, total);

    const batches = [];
    for (let start = 0; start < total; start += BATCH_SIZE) {
      batches.push({ start, rows: state.rows.slice(start, start + BATCH_SIZE) });
    }

    try {
      const queue = [...batches];
      const worker = async () => {
        while (queue.length) {
          const batch = queue.shift();
          const { results } = await api.checkProxies(
            batch.rows.map((row) => row.url),
            BATCH_CONCURRENCY,
          );
          results.forEach((entry, offset) => {
            const row = state.rows[batch.start + offset];
            if (!row) return;
            row.result = entry?.result || null;
            row.strength = entry?.strength || "dead";
            if (row.strength === "dead") dead++;
            else alive++;
          });
          done += batch.rows.length;
          state.elapsedMs = Math.round(performance.now() - started);
          setProgress(done, total);
          paintStats();
          if (state.filter !== "dup") paintRows();
        }
      };
      await Promise.all(Array.from({ length: Math.min(PARALLEL_BATCHES, batches.length) }, worker));
      toast(`${alive} proxy sống · ${dead} proxy die`, alive ? "success" : "warn");
    } catch (error) {
      toast(error.message, "error");
    } finally {
      state.checking = false;
      checkBtn.disabled = false;
      checkBtn.replaceChildren(h("span", { html: icon("play", "size-4") }), "Kiểm tra tất cả");
      clearAllBtnDisabled(false);
      setProgress(0, 0);
      paintStats();
      paintRows();
    }
  };

  const clearAllBtnDisabled = (disabled) => {
    for (const button of [loadBtn, dedupeBtn, clearBtn, removeDeadBtn, importBtn]) {
      button.disabled = disabled;
    }
  };

  const removeDead = () => {
    const dead = state.rows.filter((row) => row.strength === "dead").length;
    if (!dead) {
      toast("Không có proxy die để loại bỏ", "info");
      return;
    }
    state.rows = state.rows.filter((row) => row.strength !== "dead");
    paintStats();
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
    download(
      rows.map((row) => row.url),
      `devyn-proxies-${wantAlive ? "alive" : "dead"}-${stamp()}.txt`,
    );
    toast(`Đã xuất ${rows.length} proxy ${wantAlive ? "sống" : "die"}`, "success");
  };

  const exportByRegion = () => {
    const alive = state.rows.filter((row) => row.strength !== "dead" && row.strength !== "pending");
    const groups = new Map();
    for (const row of alive) {
      const geo = row.result?.geo;
      const code = geo?.countryCode || "??";
      const label = geo?.country || "Không rõ khu vực";
      if (!groups.has(code)) groups.set(code, { label, flag: geo?.flag || "🌐", rows: [] });
      groups.get(code).rows.push(row);
    }
    if (!groups.size) {
      toast("Chưa có proxy sống để xuất theo khu vực", "warn");
      return;
    }
    const ordered = [...groups.entries()].sort((a, b) => b[1].rows.length - a[1].rows.length);
    const content = ordered
      .map(([code, group]) => {
        const header = `# ${group.label} (${code}) — ${group.rows.length} proxy`;
        return `${header}\n${group.rows.map((row) => row.url).join("\n")}`;
      })
      .join("\n\n");
    download([content], `devyn-proxies-theo-khu-vuc-${stamp()}.txt`, "text/plain;charset=utf-8", true);
    toast(`Đã xuất ${alive.length} proxy sống chia ${ordered.length} khu vực`, "success");
  };

  /** Trigger a text download. `raw` skips the trailing newline normalisation. */
  const download = (lines, filename, mime = "text/plain;charset=utf-8", raw = false) => {
    const content = raw ? lines[0] + "\n" : lines.join("\n") + "\n";
    const blob = new Blob([content], { type: mime });
    const url = URL.createObjectURL(blob);
    const anchor = h("a", { href: url, download: filename });
    document.body.append(anchor);
    anchor.click();
    anchor.remove();
    setTimeout(() => URL.revokeObjectURL(url), 1500);
  };

  const counts = () => ({
    all: state.rows.length,
    alive: state.rows.filter((row) => row.strength !== "dead" && row.strength !== "pending").length,
    dead: state.rows.filter((row) => row.strength === "dead").length,
    dup: state.duplicates.length,
  });

  /** Clickable summary tiles double as the result filter. */
  const paintStats = () => {
    const tally = counts();
    const tiles = [
      { key: "all", label: "Tổng", value: tally.all, tone: "text-mist-100" },
      { key: "alive", label: "Sống", value: tally.alive, tone: "text-accent-300" },
      { key: "dead", label: "Die", value: tally.dead, tone: "text-danger-400" },
      { key: "dup", label: "Đã lọc trùng", value: tally.dup, tone: "text-ink-500" },
    ];
    statsBox.replaceChildren(
      ...tiles.map((tile) => {
        const active = state.filter === tile.key;
        return h(
          "button",
          {
            type: "button",
            class: `surface-raised px-3 py-2 text-left transition cursor-pointer hover:border-ink-600 hover:bg-ink-800 ${
              active ? "!border-accent-600/60 !bg-accent-500/10" : ""
            }`,
            onclick: () => {
              state.filter = tile.key;
              paintStats();
              paintRows();
            },
            title: `Xem ${tile.label.toLowerCase()}`,
            "aria-label": `${tile.label} ${tile.value}`,
            "aria-pressed": active ? "true" : "false",
          },
          h(
            "div",
            { class: "flex items-center justify-between gap-2" },
            h(
              "p",
              { class: `text-[10px] font-semibold uppercase tracking-[0.12em] ${active ? "text-accent-300" : "text-mist-400"}` },
              tile.label,
            ),
            tile.key === "all" && state.elapsedMs
              ? h("span", { class: "font-mono text-[9px] text-ink-500", "aria-hidden": "true" }, `${(state.elapsedMs / 1000).toFixed(1)}s`)
              : null,
          ),
          h("span", { class: `font-mono text-xl font-semibold tabular-nums ${tile.tone}` }, String(tile.value)),
        );
      }),
    );
  };

  const paintRows = () => {
    if (state.filter === "dup") {
      paintDuplicates();
      return;
    }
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
      if (state.filter === "dead") return row.strength === "dead";
      return true;
    });
    if (!visible.length) {
      const text = state.filter === "alive" ? "Chưa có proxy sống nào" : state.filter === "dead" ? "Chưa có proxy die nào" : "Không có mục phù hợp";
      listBox.replaceChildren(emptyState({ title: text, description: "Bấm vào ô Tổng để xem lại toàn bộ danh sách.", iconName: "shield" }));
      return;
    }
    listBox.replaceChildren(
      h(
        "div",
        { class: "-mx-1 overflow-x-auto" },
        h(
          "table",
          { class: "w-full min-w-[760px] border-collapse" },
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
                  { class: "table-cell max-w-[260px]" },
                  h("p", { class: "break-all font-mono text-[11px] text-mist-100", title: row.url }, row.proxy),
                ),
                h("td", { class: "table-cell whitespace-nowrap font-mono tabular-nums" }, pingCell(row)),
                h("td", { class: "table-cell" }, geoCell(row)),
                h("td", { class: "table-cell whitespace-nowrap" }, badge(STRENGTH[row.strength]?.label || row.strength, STRENGTH[row.strength]?.tone)),
                h(
                  "td",
                  { class: "table-cell min-w-[220px] max-w-[340px]" },
                  h(
                    "p",
                    {
                      class: `text-[11px] leading-snug ${
                        row.result?.ok ? "text-mist-300" : row.strength === "pending" ? "text-ink-500" : "text-danger-400"
                      }`,
                      title: row.result?.message || "",
                    },
                    row.result ? row.result.message : "Chưa kiểm tra",
                  ),
                ),
                h(
                  "td",
                  { class: "table-cell text-right" },
                  h(
                    "button",
                    { class: "btn-ghost !px-1.5", title: "Xóa khỏi danh sách", onclick: () => removeRow(row) },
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
    paintStats();
    paintRows();
  };

  /** Duplicate rows are shown separately so the tile can act as a filter too. */
  const paintDuplicates = () => {
    if (!state.duplicates.length) {
      listBox.replaceChildren(
        emptyState({
          title: "Không có proxy trùng",
          description: "Mọi dòng trong danh sách đều là proxy khác nhau.",
          iconName: "check",
        }),
      );
      return;
    }
    listBox.replaceChildren(
      h(
        "div",
        { class: "space-y-2" },
        h(
          "p",
          { class: "text-[11px] text-mist-400" },
          `Đã bỏ ${state.duplicates.length} dòng trùng khi nạp. Bấm Tổng để quay lại danh sách chính.`,
        ),
        h(
          "div",
          { class: "-mx-1 overflow-x-auto" },
          h(
            "table",
            { class: "w-full min-w-[420px] border-collapse" },
            h(
              "thead",
              {},
              h(
                "tr",
                {},
                h("th", { class: "table-head" }, "Proxy trùng"),
                h("th", { class: "table-head" }, "Dạng chuẩn hoá"),
              ),
            ),
            h(
              "tbody",
              {},
              ...state.duplicates.map((row) =>
                h(
                  "tr",
                  {},
                  h("td", { class: "table-cell max-w-[220px]" }, h("p", { class: "truncate font-mono text-[11px] text-mist-300", title: row.proxy }, row.proxy)),
                  h("td", { class: "table-cell max-w-[220px]" }, h("p", { class: "truncate font-mono text-[11px] text-ink-500", title: row.url }, row.url)),
                ),
              ),
            ),
          ),
        ),
      ),
    );
  };

  paintStats();
  paintRows();
  return element;
}

function pingCell(row) {
  if (!row.result || !row.result.ok) return h("span", { class: "text-ink-500" }, "—");
  const ms = row.result.latencyMs;
  const tone = ms <= 400 ? "text-accent-300" : ms <= 900 ? "text-warn-400" : "text-mist-400";
  return h("span", { class: tone }, `${ms} ms`);
}

function geoCell(row) {
  const geo = row.result?.geo;
  if (!geo) {
    return row.result?.ok
      ? h("span", { class: "text-[11px] text-ink-500", title: "Chưa tra được khu vực" }, "Không rõ")
      : h("span", { class: "text-ink-500" }, "—");
  }
  return h(
    "div",
    { class: "flex items-center gap-1.5 whitespace-nowrap" },
    h("span", { class: "text-[13px] leading-none" }, geo.flag || "🌐"),
    h(
      "div",
      { class: "min-w-0" },
      h("p", { class: "text-[11px] text-mist-200" }, [geo.country || geo.countryCode, geo.city].filter(Boolean).join(" · ")),
      geo.isp ? h("p", { class: "max-w-[170px] truncate text-[10px] text-ink-500", title: geo.isp }, geo.isp) : null,
    ),
  );
}

function stamp() {
  const now = new Date();
  const pad = (value) => String(value).padStart(2, "0");
  return `${now.getFullYear()}${pad(now.getMonth() + 1)}${pad(now.getDate())}-${pad(now.getHours())}${pad(now.getMinutes())}`;
}
