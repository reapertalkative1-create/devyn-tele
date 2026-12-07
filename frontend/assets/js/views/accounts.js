import { h, icon, toast } from "../ui.js";
import { api } from "../api.js";
import { card, statusBadge, emptyState, skeleton, spinner, modal, field } from "../components.js";
import { addTeardown } from "../store.js";
import { createProxyPanel } from "./proxy-panel.js";

export async function renderAccounts(root) {
  const listBox = h("div", { class: "space-y-2" }, skeleton(3));
  let accountsCache = [];
  let configCache = null;

  const addBtn = h(
    "button",
    { class: "btn-primary", onclick: () => openLoginDialog(refresh) },
    h("span", { html: icon("plus", "size-4") }),
    "Thêm tài khoản",
  );

  const importBtn = h(
    "button",
    { class: "btn-ghost", onclick: () => openImportDialog(refresh) },
    h("span", { html: icon("plus", "size-4") }),
    "Nhập session (.session / SS)",
  );

  const proxyBtn = h(
    "button",
    { class: "btn-ghost", onclick: () => openProxyCheckDialog() },
    h("span", { html: icon("shield", "size-4") }),
    "Kiểm tra proxy",
  );

  // Small API credentials indicator/button so the card grid stays free for
  // the account list. Shows a dot when credentials are missing.
  const apiBtn = h(
    "button",
    { class: "btn-ghost !px-2 !py-1.5 text-[12px]", onclick: () => openApiDialog(configCache) },
    h("span", { html: icon("settings", "size-4") }),
    "API ID / Hash",
    h("span", { class: "size-1.5 rounded-full bg-ink-600", "aria-hidden": "true" }),
  );
  const apiDot = apiBtn.lastElementChild;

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
          h("h2", { class: "text-[15px] font-semibold tracking-tight text-mist-100" }, "Tài khoản Telegram"),
          h("p", { class: "mt-0.5 text-[12px] text-mist-400" }, "Mỗi tài khoản lưu một phiên đăng nhập riêng trên máy."),
        ),
        h(
          "div",
          { class: "flex flex-wrap gap-2" },
          h("button", { class: "btn-ghost", onclick: () => load() }, h("span", { html: icon("refresh", "size-4") }), "Làm mới"),
          apiBtn,
          proxyBtn,
          importBtn,
          addBtn,
        ),
      ),
      card({ title: "Danh sách tài khoản", body: listBox }),
    ),
  );

  const load = async () => {
    try {
      const [accounts, config] = await Promise.all([
        api.accounts(),
        api.workerConfig().catch(() => null),
      ]);
      configCache = config?.config || null;
      paintConfig(configCache);
      accountsCache = accounts.accounts || [];
      paintAccounts(accountsCache);
    } catch (error) {
      toast(error.message, "error");
    }
  };

  const paintConfig = (config) => {
    const configured = Boolean(config?.configured && config.source !== "none");
    apiBtn.title = configured
      ? `API ID ${config.apiId} · ${config.source === "saved" ? "đã lưu" : "từ .env"}`
      : "Chưa cấu hình API ID/Hash — bấm để nhập";
    apiDot.classList.toggle("bg-accent-400", configured);
    apiDot.classList.toggle("bg-warn-400", !configured);
  };

  const openApiDialog = (config) => {
    const idInput = h("input", {
      class: "input-mono",
      placeholder: "12345678",
      value: config?.apiId ? String(config.apiId) : "",
      autocomplete: "off",
      inputmode: "numeric",
    });
    const hashInput = h("input", {
      class: "input-mono",
      placeholder: "0123456789abcdef0123456789abcdef",
      autocomplete: "off",
      spellcheck: "false",
    });
    const errorBox = h("p", { class: "hidden text-[11px] text-danger-400" });
    const submit = h("button", { class: "btn-primary" }, "Lưu");

    const body = h(
      "div",
      { class: "space-y-3" },
      h(
        "p",
        { class: "text-[12px] text-mist-400" },
        "Tạo ứng dụng tại my.telegram.org → API development tools, rồi dán API ID và API Hash vào đây. Nhập một lần, dùng cho mọi tài khoản.",
      ),
      field({ label: "API ID", control: idInput }),
      field({ label: "API Hash", control: hashInput, hint: "Chuỗi hex 32 ký tự." }),
      errorBox,
    );

    const dialog = modal({
      title: "API ID / Hash",
      body,
      footer: [h("button", { class: "btn-ghost", onclick: () => dialog.close() }, "Hủy"), submit],
    });
    idInput.focus();

    const fail = (message) => {
      errorBox.textContent = message;
      errorBox.classList.remove("hidden");
    };

    submit.addEventListener("click", async () => {
      errorBox.classList.add("hidden");
      const apiId = Number(idInput.value.trim());
      const apiHash = hashInput.value.trim();
      if (!apiId || apiId <= 0) return fail("API ID phải là số dương");
      if (!/^[0-9a-fA-F]{16,64}$/.test(apiHash)) return fail("API Hash phải là chuỗi hex 32 ký tự");
      submit.disabled = true;
      submit.replaceChildren(spinner("size-4"), "Đang lưu…");
      try {
        const { config: saved } = await api.saveCredentials(apiId, apiHash);
        configCache = saved;
        dialog.close();
        toast("Đã lưu API ID/Hash", "success");
        paintConfig(saved);
      } catch (error) {
        fail(error.message);
      } finally {
        submit.disabled = false;
        submit.replaceChildren("Lưu");
      }
    });
  };

  const paintAccounts = (accounts) => {
    if (!accounts.length) {
      listBox.replaceChildren(
        emptyState({
          title: "Chưa có tài khoản",
          description: "Thêm số điện thoại để đăng nhập Telegram. Mã xác thực được gửi trực tiếp từ Telegram.",
          action: h("button", { class: "btn-primary mt-2", onclick: () => openLoginDialog(refresh) }, "Thêm tài khoản"),
          iconName: "accounts",
        }),
      );
      return;
    }
    listBox.replaceChildren(
      ...accounts.map((account) =>
        h(
          "div",
          { class: "flex flex-wrap items-center gap-3 rounded-lg border border-ink-800 bg-ink-850/50 px-3 py-2.5" },
          h("div", { class: "flex size-8 items-center justify-center rounded-md border border-ink-700 bg-ink-800 text-ink-500", html: icon("accounts", "size-4") }),
          h(
            "div",
            { class: "min-w-0 flex-1" },
            h("p", { class: "truncate text-[13px] font-medium text-mist-100" }, account.name || account.phone),
            h(
              "p",
              { class: "font-mono text-[10px] text-ink-500" },
              [account.username ? `@${account.username}` : null, maskPhone(account.phone), account.tgUserId ? `id ${account.tgUserId}` : null]
                .filter(Boolean)
                .join(" · "),
            ),
            account.live
              ? h(
                  "p",
                  { class: "mt-0.5 text-[10px] text-accent-300" },
                  account.authorized ? "Phiên đang hoạt động" : "Phiên chưa đăng nhập",
                )
              : null,
            proxyRow(account),
          ),
          statusBadge(account.status),
          h(
            "div",
            { class: "flex items-center gap-1" },
            h(
              "button",
              {
                class: "btn-ghost !px-1.5",
                title: "Kiểm tra proxy",
                onclick: (event) => quickCheckProxy(account, event.currentTarget),
              },
              h("span", { html: icon("shield", "size-4") }),
            ),
            h(
              "button",
              {
                class: "btn-danger !px-1.5",
                title: "Xóa tài khoản",
                onclick: () => remove(account),
              },
              h("span", { html: icon("trash", "size-4") }),
            ),
          ),
        ),
      ),
    );
  };

  const remove = async (account) => {
    if (!confirm(`Xóa tài khoản "${account.name}"?`)) return;
    try {
      await api.deleteAccount(account.id);
      toast("Đã xóa tài khoản", "success");
      await load();
    } catch (error) {
      toast(error.message, "error");
    }
  };

  const quickCheckProxy = async (account, button) => {
    if (!account.proxy) {
      openProxyDialog({ accounts: accountsCache, account, onDone: load });
      return;
    }
    button.disabled = true;
    button.replaceChildren(spinner("size-4"));
    try {
      const { result } = await api.checkProxy({ accountId: account.id });
      if (result.ok) {
        toast(`Proxy hoạt động (${result.latencyMs}ms)`, "success");
      } else {
        toast(result.message, "error");
      }
      await load();
    } catch (error) {
      toast(error.message, "error");
      button.disabled = false;
      button.replaceChildren(h("span", { html: icon("shield", "size-4") }));
    }
  };

  const refresh = () => load();

  await load();
  const timer = setInterval(load, 20000);
  addTeardown(() => clearInterval(timer));
  return () => clearInterval(timer);
}

/** Inline proxy status line under an account's metadata. */
function proxyRow(account) {
  const parts = [];
  if (account.proxy) {
    const tone =
      account.proxyStatus === "online"
        ? "text-accent-300"
        : account.proxyStatus === "offline"
          ? "text-danger-400"
          : "text-ink-500";
    parts.push(h("span", { class: `font-mono ${tone}` }, accounts_displayProxy(account.proxy)));
    if (account.proxyStatus === "online") parts.push("proxy OK");
    else if (account.proxyStatus === "offline") parts.push("proxy lỗi");
  } else {
    parts.push(h("span", { class: "text-ink-500" }, "Chưa cấu hình proxy"));
  }
  return h(
    "p",
    { class: "mt-0.5 flex flex-wrap items-center gap-1 text-[10px] text-ink-500" },
    h("span", { html: icon("shield", "size-3") }),
    ...parts,
  );
}

/** Trim credentials so a stored proxy is readable in the list. */
function accounts_displayProxy(proxy) {
  try {
    const url = new URL(proxy.includes("://") ? proxy : `socks5://${proxy}`);
    const auth = url.username ? `${url.username}@` : "";
    const port = url.port ? `:${url.port}` : "";
    return `${url.protocol}//${auth}${url.hostname}${port}`;
  } catch {
    return proxy;
  }
}

/**
 * Bulk proxy checker dialog opened from the Accounts page. The workspace is
 * embedded so users never leave the accounts screen, and the dialog is wide so
 * the results table has room on desktop.
 */
function openProxyCheckDialog() {
  const dialog = modal({
    title: "Kiểm tra proxy",
    size: "xl",
    body: createProxyPanel(),
    footer: [h("button", { class: "btn-ghost", onclick: () => dialog.close() }, "Đóng")],
  });
  return dialog;
}

/**
 * Single proxy dialog scoped to one account. Used by the per-row shield button
 * when an account has no proxy yet, so the address can be saved and checked.
 */
function openProxyDialog({ accounts = [], account = null, onDone } = {}) {
  const proxyInput = h("input", {
    class: "input-mono",
    placeholder: "socks5://user:pass@127.0.0.1:1080",
    value: account?.proxy || "",
    autocomplete: "off",
    spellcheck: "false",
  });

  let selectedAccountId = account?.id || 0;
  const accountSelect = h(
    "select",
    { class: "input" },
    h("option", { value: "0" }, "— Chỉ kiểm tra, không lưu —"),
    ...accounts.map((item) => h("option", { value: String(item.id) }, `${item.name || item.phone}${item.proxy ? " (có proxy)" : ""}`)),
  );
  if (selectedAccountId) accountSelect.value = String(selectedAccountId);
  accountSelect.addEventListener("change", () => {
    selectedAccountId = Number(accountSelect.value) || 0;
    const picked = accounts.find((item) => item.id === selectedAccountId);
    if (picked?.proxy) proxyInput.value = picked.proxy;
  });

  const resultBox = h("div", { class: "hidden" });
  const errorBox = h("p", { class: "hidden text-[11px] text-danger-400" });

  const body = h(
    "div",
    { class: "space-y-3" },
    h(
      "p",
      { class: "text-[12px] text-mist-400" },
      "Proxy được kiểm tra bằng kết nối thật tới api.telegram.org:443 qua SOCKS5 hoặc HTTP CONNECT.",
    ),
    accounts.length
      ? field({ label: "Lưu vào tài khoản", control: accountSelect, hint: "Bỏ trống để chỉ kiểm tra mà không lưu." })
      : null,
    field({
      label: "Địa chỉ proxy",
      control: proxyInput,
      hint: "socks5://host:port hoặc http://user:pass@host:port. Mặc định là SOCKS5 khi không có scheme.",
    }),
    errorBox,
    resultBox,
  );

  const submit = h("button", { class: "btn-primary" }, h("span", { html: icon("shield", "size-4") }), "Kiểm tra");

  const dialog = modal({
    title: account ? `Kiểm tra proxy · ${account.name || account.phone}` : "Kiểm tra proxy",
    body,
    footer: [h("button", { class: "btn-ghost", onclick: () => dialog.close() }, "Đóng"), submit],
  });

  proxyInput.focus();

  submit.addEventListener("click", async () => {
    errorBox.classList.add("hidden");
    resultBox.classList.add("hidden");
    const proxy = proxyInput.value.trim();
    if (!proxy) {
      errorBox.textContent = "Chưa nhập địa chỉ proxy";
      errorBox.classList.remove("hidden");
      return;
    }
    submit.disabled = true;
    submit.replaceChildren(spinner("size-4"), "Đang kiểm tra…");
    try {
      const { result } = await api.checkProxy({ accountId: selectedAccountId || 0, proxy });
      paintProxyResult(resultBox, result);
      resultBox.classList.remove("hidden");
      if (result.ok) {
        toast(`Proxy hoạt động (${result.latencyMs}ms)`, "success");
        if (selectedAccountId) onDone?.();
      } else {
        toast(result.message, "error");
      }
    } catch (error) {
      errorBox.textContent = error.message;
      errorBox.classList.remove("hidden");
    } finally {
      submit.disabled = false;
      submit.replaceChildren(h("span", { html: icon("shield", "size-4") }), "Kiểm tra");
    }
  });
}

function paintProxyResult(box, result) {
  const tone = result.ok
    ? "border-accent-600/40 bg-accent-500/10"
    : "border-danger-500/40 bg-danger-500/10";
  const text = result.ok ? "text-accent-300" : "text-danger-400";
  box.replaceChildren(
    h(
      "div",
      { class: `rounded-lg border ${tone} p-3` },
      h(
        "div",
        { class: "flex flex-wrap items-center gap-2" },
        h("span", { class: `chip ${result.ok ? "border-accent-600/50 bg-accent-500/10 text-accent-300" : "border-danger-500/40 bg-danger-500/10 text-danger-400"}` }, result.ok ? "Hoạt động" : "Không hoạt động"),
        h("span", { class: "text-[11px] text-mist-300" }, result.kind === "socks5" ? "SOCKS5" : "HTTP CONNECT"),
        h("span", { class: "font-mono text-[11px] text-ink-500" }, `${result.host}:${result.port}`),
        result.ok ? h("span", { class: "font-mono text-[11px] text-ink-500" }, `${result.latencyMs}ms`) : null,
      ),
      h("p", { class: `mt-2 text-[11px] ${text}` }, result.message),
      h("p", { class: "mt-1 font-mono text-[10px] text-ink-500" }, `đích: ${result.target}`),
    ),
  );
}

function openImportDialog(onDone) {
  const dirInput = h("input", {
    class: "min-w-0 flex-1 bg-transparent font-mono text-[12px] text-mist-100 placeholder:text-ink-500 outline-none",
    placeholder: "C:\\Users\\DEXTER\\Desktop\\160\\160",
    autocomplete: "off",
    spellcheck: "false",
  });
  const fileInput = h("input", {
    type: "file",
    class: "hidden",
    accept: ".txt,.text,.csv,.list,.session,.zip,.7z,.rar,.tar,.gz,.tgz,.bz2,.tbz,.tbz2,.xz,.txz,.zst,.tzst,.zstd,.lzma,.br",
    multiple: "true",
  });
  const pickBtn = h(
    "button",
    {
      type: "button",
      class: "chip shrink-0 border-ink-600 text-[11px] text-mist-300 transition hover:border-accent-600/60 hover:text-mist-100",
    },
    "Chọn tệp",
  );
  // Both ways of supplying sessions live in one control: type a folder/file
  // path, or pick files to upload (an archive is extracted server-side).
  const sourceBox = h(
    "div",
    { class: "input-group" },
    dirInput,
    pickBtn,
    fileInput,
  );
  const fileHint = h("p", { class: "hidden text-[11px] text-accent-300" });
  const sessionArea = h("textarea", {
    class: "input-mono min-h-40 resize-y leading-relaxed",
    placeholder: "1BVtsOK4u...\n1BVtsOK5v...",
    spellcheck: "false",
    autocomplete: "off",
  });
  const errorBox = h("p", { class: "hidden text-[11px] text-danger-400" });
  const progress = h("p", { class: "hidden text-[11px] text-mist-400" });
  const resultBox = h("div", { class: "hidden" });

  const body = h(
    "div",
    { class: "space-y-3" },
    h(
      "p",
      { class: "text-[12px] text-mist-400" },
      "Nhập thư mục hoặc tệp chứa nhiều session: file .session (Telethon), file .txt chứa session string, hoặc tệp nén bất kỳ định dạng (zip, 7z, rar, tar, gz, bz2, xz, zst, br). Mỗi phiên được thêm thành một tài khoản riêng, đăng nhập song song.",
    ),
    field({
      label: "Thư mục hoặc tệp (.session / .txt / tệp nén)",
      control: sourceBox,
      hint: "Nhập đường dẫn tuyệt đối tới thư mục / một tệp, hoặc bấm Chọn tệp để tải lên (chọn được nhiều tệp).",
    }),
    fileHint,
    field({ label: "Session string (SS)", control: sessionArea, hint: "Mỗi dòng một SS. Bỏ trống nếu đã nhập đường dẫn hoặc chọn tệp." }),
    errorBox,
    progress,
    resultBox,
  );

  const paintPicked = () => {
    const names = [...fileInput.files].map((f) => f.name);
    fileHint.classList.toggle("hidden", !names.length);
    fileHint.textContent = names.length
      ? `Đã chọn ${names.length} tệp: ${names.slice(0, 3).join(", ")}${names.length > 3 ? "…" : ""}`
      : "";
  };

  pickBtn.addEventListener("click", () => fileInput.click());
  dirInput.addEventListener("input", () => {
    // Typing a path and picking files are alternatives; keep one source active.
    if (dirInput.value.trim() && fileInput.files.length) {
      fileInput.value = "";
      paintPicked();
    }
  });
  fileInput.addEventListener("change", () => {
    if (fileInput.files.length) dirInput.value = "";
    paintPicked();
  });

  const submit = h("button", { class: "btn-primary" }, "Nhập session");

  const dialog = modal({
    title: "Nhập session Telegram",
    size: "wide",
    body,
    footer: [h("button", { class: "btn-ghost", onclick: () => dialog.close() }, "Đóng"), submit],
  });
  dirInput.focus();

  const fail = (message) => {
    errorBox.textContent = message;
    errorBox.classList.remove("hidden");
  };

  submit.addEventListener("click", async () => {
    errorBox.classList.add("hidden");
    resultBox.classList.add("hidden");
    const directory = dirInput.value.trim();
    const picked = [...fileInput.files];
    const lines = sessionArea.value
      .split("\n")
      .map((line) => line.trim())
      .filter(Boolean);
    if (!directory && !picked.length && !lines.length) {
      return fail("Chưa nhập đường dẫn, chọn tệp hoặc dán session string");
    }
    submit.disabled = true;
    submit.replaceChildren(spinner("size-4"), "Đang nhập…");
    try {
      if (directory || picked.length) {
        progress.classList.remove("hidden");
        progress.textContent = "Đang bắt đầu…";
        await runDirImport({ directory, files: picked, resultBox, fail, progress });
        onDone?.();
        return;
      }
      const result = await api.importSessions({ sessions: lines });
      paintImportResult(resultBox, result);
      resultBox.classList.remove("hidden");
      const okCount = (result.imported || []).length;
      if (okCount) {
        toast(`Đã thêm ${okCount} tài khoản`, "success");
        onDone?.();
      }
      if (!okCount) {
        fail((result.failed?.[0]?.error) || "Không nhập được session nào");
      }
    } catch (error) {
      fail(error.message);
    } finally {
      progress.classList.add("hidden");
      submit.disabled = false;
      submit.replaceChildren("Nhập session");
    }
  });

  async function runDirImport({ directory, files, resultBox, fail, progress }) {
    const started = [];
    if (directory) started.push(await api.importSessionDir({ directory }));
    for (const file of files) {
      progress.textContent = `Đang tải lên ${file.name}…`;
      started.push(await api.importSessionUpload(file));
    }
    const jobs = started.filter((item) => item?.jobId);
    if (!jobs.length) throw new Error("Worker không trả về mã tiến trình");

    const importedMap = new Map();
    const failedMap = new Map();
    let rounds = 0;
    for (;;) {
      let done = 0;
      let total = 0;
      let running = false;
      for (const job of jobs) {
        const state = await api.importSessionDirStatus(job.jobId);
        if (state.status === "running") running = true;
        total += state.total || 0;
        done += state.done || 0;
        for (const item of state.imported || []) {
          importedMap.set(item.accountId || `s:${item.sessionId}`, item);
        }
        for (const item of state.failed || []) {
          failedMap.set(`f:${item.sessionId || item.source}`, item);
        }
      }
      const merged = {
        status: running ? "running" : "completed",
        done,
        total: Math.max(total, done),
        imported: [...importedMap.values()],
        failed: [...failedMap.values()],
      };
      progress.textContent = `Đang kiểm tra phiên ${done}/${merged.total}…`;
      if (!running) {
        paintImportResult(resultBox, merged);
        resultBox.classList.remove("hidden");
        const okCount = merged.imported.length;
        if (okCount) toast(`Đã thêm ${okCount} tài khoản`, "success");
        if (!okCount) fail((merged.failed?.[0]?.error) || "Không nhập được session nào");
        return merged;
      }
      rounds += 1;
      if (rounds > 1200) throw new Error("Tiến trình nhập quá lâu, thử lại sau");
      await new Promise((resolve) => setTimeout(resolve, 1000));
    }
  }
}

function paintImportResult(box, result) {
  const imported = result.imported || [];
  const failed = result.failed || [];
  const withStrings = [...imported, ...failed].filter((item) => item.sessionString);
  const allStrings = withStrings.map((item) => item.sessionString).join("\n");

  box.replaceChildren(
    h(
      "div",
      { class: "rounded-lg border border-ink-700 bg-ink-900/60 p-3 text-[11px]" },
      h(
        "p",
        { class: "text-mist-300" },
        `Thành công ${imported.length}/${result.total ?? imported.length + failed.length} · Lỗi ${failed.length}`,
      ),
      imported.length
        ? h(
            "ul",
            { class: "mt-2 space-y-0.5 font-mono text-accent-300" },
            ...imported.map((item) =>
              h("li", {}, `✓ ${item.phone || item.username ? (item.phone || "@" + item.username) : "ID " + item.accountId}`),
            ),
          )
        : null,
      failed.length
        ? h(
            "ul",
            { class: "mt-2 space-y-0.5 font-mono text-danger-400" },
            ...failed.map((item) =>
              h(
                "li",
                {},
                `✗ ${item.index ? `dòng ${item.index}` : item.sessionId || item.source || "phiên"}: ${item.error}`,
              ),
            ),
          )
        : null,
      withStrings.length
        ? h(
            "div",
            { class: "mt-3 space-y-2 border-t border-ink-700 pt-3" },
            h(
              "div",
              { class: "flex items-center justify-between gap-2" },
              h("p", { class: "text-mist-300" }, "Session string (SS) tương ứng, mỗi dòng một phiên:"),
              h(
                "button",
                {
                  class: "btn-ghost !px-2 !py-1 text-[11px]",
                  onclick: async (event) => {
                    const button = event.currentTarget;
                    try {
                      await navigator.clipboard.writeText(allStrings);
                      button.textContent = "Đã chép";
                      setTimeout(() => (button.textContent = "Chép tất cả SS"), 1500);
                    } catch {
                      toast("Trình duyệt không cho phép chép tự động", "error");
                    }
                  },
                },
                "Chép tất cả SS",
              ),
            ),
            h("textarea", {
              class: "input-mono h-24 w-full resize-y text-[10px] leading-relaxed",
              readonly: "true",
              spellcheck: "false",
              value: allStrings,
              onclick: (event) => event.currentTarget.select(),
            }),
            h(
              "p",
              { class: "text-[10px] text-ink-500" },
              "Đây là StringSession chuẩn Telethon, dùng lại được ở máy khác hoặc dán lại vào ô session string.",
            ),
          )
        : null,
    ),
  );
}

function openLoginDialog(onDone) {
  const nameInput = h("input", { class: "input", placeholder: "Tên gợi nhớ (tuỳ chọn)" });
  const phoneInput = h("input", { class: "input-mono", placeholder: "+84900000000", autocomplete: "tel" });
  const errorBox = h("p", { class: "hidden text-[11px] text-danger-400" });

  const body = h(
    "div",
    { class: "space-y-3" },
    h("p", { class: "text-[12px] text-mist-400" }, "Mỗi tài khoản đăng nhập vào một phiên riêng, bạn có thể thêm nhiều tài khoản cùng lúc."),
    field({ label: "Tên tài khoản", control: nameInput, hint: "Dùng để phân biệt nhiều tài khoản." }),
    field({ label: "Số điện thoại", control: phoneInput, hint: "Bao gồm mã quốc gia, ví dụ +84912345678." }),
    errorBox,
  );

  const submit = h("button", { class: "btn-primary" }, "Gửi mã đăng nhập");

  const dialog = modal({
    title: "Thêm tài khoản Telegram",
    body,
    footer: [h("button", { class: "btn-ghost", onclick: () => dialog.close() }, "Hủy"), submit],
  });

  const fail = (message) => {
    errorBox.textContent = message;
    errorBox.classList.remove("hidden");
  };

  submit.addEventListener("click", async () => {
    errorBox.classList.add("hidden");
    const phone = phoneInput.value.trim();
    if (phone.length < 6) return fail("Số điện thoại không hợp lệ");
    submit.disabled = true;
    submit.replaceChildren(spinner("size-4"), "Đang gửi…");
    try {
      const started = await api.loginStart(nameInput.value.trim(), phone);
      dialog.close();
      openCodeDialog(started.accountId, started.sessionId, onDone);
    } catch (error) {
      fail(error.message);
    } finally {
      submit.disabled = false;
      submit.replaceChildren("Gửi mã đăng nhập");
    }
  });
}

function openCodeDialog(accountId, sessionId, onDone) {
  const codeInput = h("input", { class: "input-mono text-center text-lg tracking-[0.4em]", placeholder: "12345", maxlength: "6", autocomplete: "one-time-code" });
  const errorBox = h("p", { class: "hidden text-[11px] text-danger-400" });
  const body = h(
    "div",
    { class: "space-y-3" },
    h("p", { class: "text-[12px] text-mist-400" }, "Nhập mã Telegram vừa gửi tới ứng dụng của bạn."),
    field({ label: "Mã xác thực", control: codeInput }),
    errorBox,
  );
  const submit = h("button", { class: "btn-primary" }, "Xác nhận");
  const dialog = modal({
    title: "Nhập mã đăng nhập",
    body,
    footer: [h("button", { class: "btn-ghost", onclick: () => dialog.close() }, "Đóng"), submit],
  });
  codeInput.focus();

  const fail = (message) => {
    errorBox.textContent = message;
    errorBox.classList.remove("hidden");
  };

  submit.addEventListener("click", async () => {
    errorBox.classList.add("hidden");
    const code = codeInput.value.replace(/\s/g, "");
    if (!code) return fail("Chưa nhập mã");
    submit.disabled = true;
    submit.replaceChildren(spinner("size-4"), "Đang xác thực…");
    try {
      const state = await api.loginCode(accountId, sessionId, code);
      dialog.close();
      if (state.stage === "password_needed" || state.needPassword) {
        openPasswordDialog(accountId, sessionId, onDone);
      } else {
        toast("Đăng nhập Telegram thành công", "success");
        onDone?.();
      }
    } catch (error) {
      fail(error.message);
    } finally {
      submit.disabled = false;
      submit.replaceChildren("Xác nhận");
    }
  });
}

function openPasswordDialog(accountId, sessionId, onDone) {
  const passInput = h("input", { class: "input", type: "password", autocomplete: "current-password", placeholder: "Mật khẩu 2FA" });
  const errorBox = h("p", { class: "hidden text-[11px] text-danger-400" });
  const body = h("div", { class: "space-y-3" }, h("p", { class: "text-[12px] text-mist-400" }, "Tài khoản bật xác thực hai lớp."), field({ label: "Mật khẩu 2FA", control: passInput }), errorBox);
  const submit = h("button", { class: "btn-primary" }, "Đăng nhập");
  const dialog = modal({ title: "Xác thực 2FA", body, footer: [h("button", { class: "btn-ghost", onclick: () => dialog.close() }, "Đóng"), submit] });
  passInput.focus();

  submit.addEventListener("click", async () => {
    errorBox.classList.add("hidden");
    if (!passInput.value) {
      errorBox.textContent = "Chưa nhập mật khẩu";
      errorBox.classList.remove("hidden");
      return;
    }
    submit.disabled = true;
    submit.replaceChildren(spinner("size-4"), "Đang đăng nhập…");
    try {
      await api.loginPassword(accountId, sessionId, passInput.value);
      dialog.close();
      toast("Đăng nhập Telegram thành công", "success");
      onDone?.();
    } catch (error) {
      errorBox.textContent = error.message;
      errorBox.classList.remove("hidden");
    } finally {
      submit.disabled = false;
      submit.replaceChildren("Đăng nhập");
    }
  });
}

function maskPhone(phone) {
  if (!phone) return "—";
  return phone.length <= 4 ? "***" : `${"*".repeat(Math.max(0, phone.length - 4))}${phone.slice(-4)}`;
}
