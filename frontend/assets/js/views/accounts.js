import { h, icon, toast } from "../ui.js";
import { api } from "../api.js";
import { card, statusBadge, emptyState, skeleton, spinner, modal, field } from "../components.js";
import { addTeardown } from "../store.js";

export async function renderAccounts(root) {
  const listBox = h("div", { class: "space-y-2" }, skeleton(3));
  const workerBox = h("div", { class: "text-[12px] text-mist-400" }, "Đang kiểm tra…");

  const addBtn = h(
    "button",
    { class: "btn-primary", onclick: () => openLoginDialog(refresh) },
    h("span", { html: icon("plus", "size-4") }),
    "Thêm tài khoản",
  );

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
        h("div", { class: "flex gap-2" }, h("button", { class: "btn-ghost", onclick: () => load() }, h("span", { html: icon("refresh", "size-4") }), "Làm mới"), addBtn),
      ),
      card({ title: "Worker", subtitle: "Trạng thái tích hợp Telegram", body: workerBox }),
      card({ title: "Danh sách tài khoản", body: listBox }),
    ),
  );

  const load = async () => {
    try {
      const [accounts, worker] = await Promise.all([api.accounts(), api.workerStatus().catch(() => null)]);
      paintWorker(worker?.worker);
      paintAccounts(accounts.accounts || []);
    } catch (error) {
      toast(error.message, "error");
    }
  };

  const paintWorker = (worker) => {
    if (!worker) {
      workerBox.replaceChildren(
        h("p", { class: "text-danger-400" }, "Worker không phản hồi."),
        h("p", { class: "mt-1 text-[11px] text-ink-500" }, "Chạy start.bat để khởi động telegram-worker trên cổng 8090."),
      );
      return;
    }
    workerBox.replaceChildren(
      h(
        "div",
        { class: "flex flex-wrap items-center gap-3" },
        statusBadge(worker.authorized ? "online" : worker.configured ? "offline" : "unknown"),
        h("span", { class: "text-[12px] text-mist-300" }, worker.authorized ? `Đã đăng nhập: ${worker.username || "tài khoản"}` : "Chưa đăng nhập Telegram"),
        !worker.configured
          ? h("span", { class: "chip border-warn-400/40 bg-warn-400/10 text-warn-400" }, "Thiếu API ID/Hash")
          : null,
      ),
      worker.lastError ? h("p", { class: "mt-2 text-[11px] text-warn-400" }, worker.lastError) : null,
    );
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
          ),
          statusBadge(account.status),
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

  const refresh = () => load();

  await load();
  const timer = setInterval(load, 20000);
  addTeardown(() => clearInterval(timer));
  return () => clearInterval(timer);
}

function openLoginDialog(onDone) {
  const nameInput = h("input", { class: "input", placeholder: "Tên gợi nhớ (tuỳ chọn)" });
  const phoneInput = h("input", { class: "input-mono", placeholder: "+84900000000", autocomplete: "tel" });
  const errorBox = h("p", { class: "hidden text-[11px] text-danger-400" });

  const body = h(
    "div",
    { class: "space-y-3" },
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
