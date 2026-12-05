import { h, icon, toast, fmtRelative } from "../ui.js";
import { api } from "../api.js";
import { card, statusBadge, emptyState, skeleton, spinner, modal, field, toggle, badge } from "../components.js";
import { addTeardown } from "../store.js";

const state = {
  jobs: [],
  channels: [],
  accounts: [],
  activeJob: 0,
  poll: 0,
};

export async function renderJobs(root) {
  const listBox = h("div", { class: "space-y-2" }, skeleton(4));
  const detailBox = h("div", { class: "space-y-2" }, skeleton(2));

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
          h("h2", { class: "text-[15px] font-semibold tracking-tight text-mist-100" }, "Tác vụ chuyển tiếp"),
          h("p", { class: "mt-0.5 text-[12px] text-mist-400" }, "Hàng đợi chạy tuần tự, có thể hủy giữa chừng."),
        ),
        h(
          "div",
          { class: "flex gap-2" },
          h("button", { class: "btn-ghost", onclick: () => load() }, h("span", { html: icon("refresh", "size-4") }), "Làm mới"),
          h("button", { class: "btn-primary", onclick: () => openComposeDialog(load) }, h("span", { html: icon("plus", "size-4") }), "Tạo tác vụ"),
        ),
      ),
      h(
        "div",
        { class: "grid gap-4 xl:grid-cols-[1.6fr_1fr]" },
        card({ title: "Hàng đợi", body: listBox }),
        card({ title: "Chi tiết", subtitle: "Chọn một tác vụ để xem tiến trình", body: detailBox }),
      ),
    ),
  );

  const load = async () => {
    try {
      const [jobs, channels, accounts] = await Promise.all([
        api.jobs(60),
        api.channels().catch(() => ({ channels: [] })),
        api.accounts().catch(() => ({ accounts: [] })),
      ]);
      state.jobs = jobs.jobs || [];
      state.activeJob = jobs.activeJob || 0;
      state.channels = channels.channels || [];
      state.accounts = accounts.accounts || [];
      paint();
    } catch (error) {
      toast(error.message, "error");
    }
  };

  const paint = () => {
    if (!state.jobs.length) {
      listBox.replaceChildren(
        emptyState({
          title: "Chưa có tác vụ",
          description: "Tạo tác vụ để chuyển tin từ kênh nguồn tới các nhóm đã lưu.",
          action: h("button", { class: "btn-primary mt-2", onclick: () => openComposeDialog(load) }, "Tạo tác vụ"),
          iconName: "jobs",
        }),
      );
      detailBox.replaceChildren(h("p", { class: "text-[12px] text-ink-500" }, "Chưa có tác vụ nào."));
      return;
    }
    listBox.replaceChildren(
      ...state.jobs.map((job) =>
        h(
          "button",
          {
            type: "button",
            class: `flex w-full flex-wrap items-center gap-3 rounded-lg border px-3 py-2.5 text-left transition ${
              state.activeJob === job.id ? "border-accent-600/50 bg-accent-500/5" : "border-ink-800 bg-ink-850/50 hover:border-ink-600"
            }`,
            onclick: () => showDetail(job.id),
          },
          h("span", { class: "font-mono text-[11px] text-ink-500" }, `#${job.id}`),
          h(
            "span",
            { class: "min-w-0 flex-1" },
            h("span", { class: "block truncate font-mono text-[12px] text-mist-200" }, job.source),
            h("span", { class: "block text-[10px] text-ink-500" }, `${job.total} nhóm · ${job.options?.delaySeconds ?? 0}s nghỉ · ${fmtRelative(job.createdAt)}`),
          ),
          h(
            "span",
            { class: "flex items-center gap-2" },
            h("span", { class: "font-mono text-[10px] text-mist-400" }, `${job.done}/${job.total}`),
            statusBadge(job.status),
          ),
        ),
      ),
    );
    const active = state.jobs.find((j) => j.id === state.activeJob) || state.jobs[0];
    if (active) showDetail(active.id);
  };

  const showDetail = async (id) => {
    try {
      const job = await api.job(id);
      paintDetail(job);
    } catch (error) {
      toast(error.message, "error");
    }
  };

  const paintDetail = (job) => {
    const canCancel = job.status === "pending" || job.status === "running";
    detailBox.replaceChildren(
      h(
        "div",
        { class: "space-y-3" },
        h(
          "div",
          { class: "flex items-center justify-between" },
          h("p", { class: "font-mono text-[12px] text-mist-100" }, `#${job.id} · ${job.source}`),
          statusBadge(job.status),
        ),
        h(
          "div",
          { class: "grid grid-cols-2 gap-2 text-[11px]" },
          metaRow("Chế độ", job.mode === "ids" ? "Theo ID" : "Tin mới nhất"),
          metaRow("Lấy", job.mode === "ids" ? `${job.messageIds?.length || 0} ID` : `${job.fetchLast} tin`),
          metaRow("Hoàn tất", `${job.done}/${job.total}`),
          metaRow("Thất bại", String(job.failed)),
        ),
        job.error ? h("p", { class: "rounded-lg border border-danger-500/30 bg-danger-500/5 px-3 py-2 text-[11px] text-danger-400" }, job.error) : null,
        h(
          "ul",
          { class: "max-h-64 space-y-1 overflow-y-auto" },
          ...(job.targets || []).map((target) =>
            h(
              "li",
              { class: "flex items-center justify-between gap-2 rounded-md border border-ink-800 bg-ink-900/60 px-2.5 py-1.5" },
              h(
                "span",
                { class: "min-w-0" },
                h("span", { class: "block truncate font-mono text-[11px] text-mist-300" }, target.target),
                target.error ? h("span", { class: "block truncate text-[10px] text-danger-400" }, target.error) : null,
              ),
              h("span", { class: "flex shrink-0 items-center gap-2" }, h("span", { class: "font-mono text-[10px] text-ink-500" }, `×${target.forwarded}`), statusBadge(target.status)),
            ),
          ),
        ),
        canCancel
          ? h(
              "button",
              { class: "btn-danger w-full", onclick: () => cancel(job) },
              h("span", { html: icon("stop", "size-4") }),
              "Hủy tác vụ",
            )
          : null,
      ),
    );
  };

  const cancel = async (job) => {
    if (!confirm(`Hủy tác vụ #${job.id}?`)) return;
    try {
      await api.cancelJob(job.id);
      toast("Đã gửi yêu cầu hủy", "success");
      await load();
    } catch (error) {
      toast(error.message, "error");
    }
  };

  await load();
  const timer = setInterval(() => {
    if (state.activeJob) load();
  }, 3000);
  addTeardown(() => clearInterval(timer));
  return () => clearInterval(timer);
}

function metaRow(label, value) {
  return h(
    "div",
    { class: "rounded-md border border-ink-800 px-2.5 py-1.5" },
    h("p", { class: "text-[10px] uppercase tracking-wider text-ink-500" }, label),
    h("p", { class: "font-mono text-[11px] text-mist-200" }, value),
  );
}

function openComposeDialog(onDone) {
  const accountSelect = h("select", { class: "input" });
  for (const account of state.accounts) {
    accountSelect.append(h("option", { value: String(account.id) }, `${account.name} (${account.status})`));
  }

  const sourceInput = h("input", { class: "input-mono", placeholder: "@kenh_nguon hoặc t.me/kenh_nguon" });

  const targetArea = h("textarea", {
    class: "input-mono min-h-[90px] resize-y",
    placeholder: "Mỗi dòng một nhóm: @group1\nt.me/group2",
  });

  const channelChips = h("div", { class: "flex flex-wrap gap-1.5" });
  for (const channel of state.channels.slice(0, 12)) {
    channelChips.append(
      h(
        "button",
        {
          type: "button",
          class: "chip border-ink-700 bg-ink-800 text-mist-300 hover:border-accent-600/50 hover:text-accent-300",
          onclick: () => {
            const current = targetArea.value.trim();
            if (current.split(/\n/).includes(channel.ref)) return;
            targetArea.value = [current, channel.ref].filter(Boolean).join("\n");
          },
        },
        channel.ref,
      ),
    );
  }

  const modeLast = h("button", { type: "button", class: "btn-primary" }, "Tin mới nhất");
  const modeIds = h("button", { type: "button", class: "btn-ghost" }, "Theo ID");
  const lastInput = h("input", { class: "input w-24", type: "number", min: "1", max: "100", value: "1" });
  const idsInput = h("input", { class: "input-mono", placeholder: "1234, 1235" });
  const lastPanel = field({ label: "Số tin gần nhất", control: lastInput });
  const idsPanel = h("div", { class: "hidden" }, field({ label: "ID tin nhắn", control: idsInput }));

  let mode = "last";
  const setMode = (next) => {
    mode = next;
    lastPanel.classList.toggle("hidden", next !== "last");
    idsPanel.classList.toggle("hidden", next !== "ids");
    modeLast.className = next === "last" ? "btn-primary" : "btn-ghost";
    modeIds.className = next === "ids" ? "btn-primary" : "btn-ghost";
  };
  modeLast.addEventListener("click", () => setMode("last"));
  modeIds.addEventListener("click", () => setMode("ids"));

  const delayInput = h("input", { class: "input w-24", type: "number", min: "0", max: "600", value: "4" });
  const options = { joinTargets: true, dropAuthor: false, silent: true, stopOnError: false };

  const errorBox = h("p", { class: "hidden text-[11px] text-danger-400" });

  const body = h(
    "div",
    { class: "space-y-3" },
    state.accounts.length ? field({ label: "Tài khoản", control: accountSelect }) : h("p", { class: "rounded-lg border border-warn-400/30 bg-warn-400/5 px-3 py-2 text-[11px] text-warn-400" }, "Chưa có tài khoản. Hãy đăng nhập Telegram trước."),
    field({ label: "Nguồn", control: sourceInput }),
    field({ label: "Nhóm đích", control: targetArea, hint: "Mỗi dòng một nhóm. Bấm chip bên dưới để thêm nhanh." }),
    channelChips,
    h("div", { class: "flex gap-2" }, modeLast, modeIds),
    lastPanel,
    idsPanel,
    h("div", { class: "grid grid-cols-2 gap-3" }, field({ label: "Nghỉ (giây)", control: delayInput }), h("div")),
    h(
      "div",
      { class: "divide-y divide-ink-700/40 rounded-lg border border-ink-700/60 bg-ink-800/30 px-3 py-1" },
      toggle({ label: "Tự tham gia nhóm", description: "Dùng link mời khi chưa ở trong nhóm", checked: true, onChange: (v) => (options.joinTargets = v) }),
      toggle({ label: "Ẩn tác giả", description: "Bỏ tên người đăng gốc", checked: false, onChange: (v) => (options.dropAuthor = v) }),
      toggle({ label: "Gửi im lặng", description: "Không tạo thông báo", checked: true, onChange: (v) => (options.silent = v) }),
      toggle({ label: "Dừng khi lỗi", description: "Bỏ các nhóm còn lại nếu một nhóm lỗi", checked: false, onChange: (v) => (options.stopOnError = v) }),
    ),
    errorBox,
  );

  const submit = h("button", { class: "btn-primary" }, "Bắt đầu");
  const dialog = modal({
    title: "Tạo tác vụ chuyển tiếp",
    body,
    footer: [h("button", { class: "btn-ghost", onclick: () => dialog.close() }, "Hủy"), submit],
  });

  submit.addEventListener("click", async () => {
    errorBox.classList.add("hidden");
    const source = sourceInput.value.trim();
    const targets = [...new Set(targetArea.value.split(/[\n,;]+/).map((v) => v.trim()).filter(Boolean))];
    if (!source) return fail("Chưa nhập nguồn");
    if (!targets.length) return fail("Chưa nhập nhóm đích");

    const payload = {
      accountId: Number(accountSelect.value) || 0,
      source,
      targets,
      mode,
      fetchLast: mode === "last" ? Math.min(100, Math.max(1, Number(lastInput.value) || 1)) : 0,
      messageIds:
        mode === "ids"
          ? idsInput.value.split(/[\s,]+/).map((v) => Number(v)).filter((n) => Number.isFinite(n) && n > 0)
          : [],
      options: {
        ...options,
        delaySeconds: Math.min(600, Math.max(0, Number(delayInput.value) || 0)),
      },
    };
    if (mode === "ids" && !payload.messageIds.length) return fail("Danh sách ID không hợp lệ");

    submit.disabled = true;
    submit.replaceChildren(spinner("size-4"), "Đang tạo…");
    try {
      const job = await api.createJob(payload);
      dialog.close();
      toast(`Đã tạo tác vụ #${job.id}`, "success");
      onDone?.();
    } catch (error) {
      fail(error.message);
    } finally {
      submit.disabled = false;
      submit.replaceChildren("Bắt đầu");
    }
  });

  function fail(message) {
    errorBox.textContent = message;
    errorBox.classList.remove("hidden");
  }
}
