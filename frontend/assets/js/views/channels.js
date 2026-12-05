import { h, icon, toast } from "../ui.js";
import { api } from "../api.js";
import { card, statusBadge, emptyState, skeleton, spinner, modal, field, badge } from "../components.js";
import { addTeardown } from "../store.js";

export async function renderChannels(root) {
  const listBox = h("div", { class: "space-y-2" }, skeleton(4));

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
          h("h2", { class: "text-[15px] font-semibold tracking-tight text-mist-100" }, "Kênh & nhóm đích"),
          h("p", { class: "mt-0.5 text-[12px] text-mist-400" }, "Chỉ chuyển tiếp tới nơi tài khoản đã được cấp quyền."),
        ),
        h(
          "div",
          { class: "flex gap-2" },
          h("button", { class: "btn-ghost", onclick: () => load() }, h("span", { html: icon("refresh", "size-4") }), "Làm mới"),
          h("button", { class: "btn-primary", onclick: () => openAddDialog(load) }, h("span", { html: icon("plus", "size-4") }), "Thêm kênh"),
        ),
      ),
      card({ title: "Danh sách", subtitle: "Tên, loại và số thành viên được cập nhật khi kiểm tra", body: listBox }),
    ),
  );

  const load = async () => {
    try {
      const { channels } = await api.channels();
      paint(channels || []);
    } catch (error) {
      toast(error.message, "error");
    }
  };

  const paint = (channels) => {
    if (!channels.length) {
      listBox.replaceChildren(
        emptyState({
          title: "Chưa có kênh nào",
          description: "Thêm @username, link t.me hoặc link mời. Hệ thống sẽ kiểm tra quyền truy cập.",
          action: h("button", { class: "btn-primary mt-2", onclick: () => openAddDialog(load) }, "Thêm kênh đầu tiên"),
          iconName: "channels",
        }),
      );
      return;
    }
    listBox.replaceChildren(
      h(
        "div",
        { class: "-mx-4 overflow-x-auto px-4" },
        h(
          "table",
          { class: "w-full min-w-[560px] border-collapse" },
          h(
            "thead",
            {},
            h(
              "tr",
              {},
              h("th", { class: "table-head" }, "Kênh"),
              h("th", { class: "table-head" }, "Loại"),
              h("th", { class: "table-head" }, "Thành viên"),
              h("th", { class: "table-head" }, "Trạng thái"),
              h("th", { class: "table-head text-right" }, "Thao tác"),
            ),
          ),
          h(
            "tbody",
            {},
            ...channels.map((channel) =>
              h(
                "tr",
                { class: "group" },
                h(
                  "td",
                  { class: "table-cell" },
                  h("p", { class: "truncate text-[12px] font-medium text-mist-100" }, channel.name),
                  h("p", { class: "font-mono text-[10px] text-ink-500" }, channel.ref),
                ),
                h("td", { class: "table-cell" }, badge(channel.kind === "channel" ? "Kênh" : channel.kind === "invite" ? "Link mời" : "Nhóm")),
                h("td", { class: "table-cell font-mono" }, channel.memberCount ? channel.memberCount.toLocaleString("vi-VN") : "—"),
                h("td", { class: "table-cell" }, statusBadge(channel.status)),
                h(
                  "td",
                  { class: "table-cell text-right" },
                  h(
                    "div",
                    { class: "flex justify-end gap-1" },
                    h(
                      "button",
                      { class: "btn-ghost !px-1.5", title: "Kiểm tra lại", onclick: (event) => check(channel, event.currentTarget) },
                      h("span", { html: icon("refresh", "size-4") }),
                    ),
                    h(
                      "button",
                      { class: "btn-danger !px-1.5", title: "Xóa", onclick: () => remove(channel) },
                      h("span", { html: icon("trash", "size-4") }),
                    ),
                  ),
                ),
              ),
            ),
          ),
        ),
      ),
    );
  };

  const check = async (channel, button) => {
    button.disabled = true;
    button.replaceChildren(spinner("size-4"));
    try {
      await api.checkChannel(channel.id);
      toast(`Đã kiểm tra ${channel.ref}`, "success");
      await load();
    } catch (error) {
      toast(error.message, "error");
      button.disabled = false;
      button.replaceChildren(h("span", { html: icon("refresh", "size-4") }));
    }
  };

  const remove = async (channel) => {
    if (!confirm(`Xóa kênh "${channel.name}"?`)) return;
    try {
      await api.deleteChannel(channel.id);
      toast("Đã xóa kênh", "success");
      await load();
    } catch (error) {
      toast(error.message, "error");
    }
  };

  await load();
  addTeardown(() => {});
  return () => {};
}

function openAddDialog(onDone) {
  const nameInput = h("input", { class: "input", placeholder: "Tên hiển thị (tuỳ chọn)" });
  const refInput = h("input", { class: "input-mono", placeholder: "@kenh_dich hoặc https://t.me/+AbCdEfGh" });
  const kindSelect = h(
    "select",
    { class: "input" },
    h("option", { value: "group" }, "Nhóm"),
    h("option", { value: "channel" }, "Kênh"),
    h("option", { value: "invite" }, "Link mời"),
  );
  const noteInput = h("input", { class: "input", placeholder: "Ghi chú (tuỳ chọn)" });
  const errorBox = h("p", { class: "hidden text-[11px] text-danger-400" });

  const body = h(
    "div",
    { class: "space-y-3" },
    field({ label: "Tham chiếu", control: refInput, hint: "Username, link t.me hoặc link mời. Hệ thống sẽ tự kiểm tra." }),
    field({ label: "Tên hiển thị", control: nameInput }),
    field({ label: "Loại", control: kindSelect }),
    field({ label: "Ghi chú", control: noteInput }),
    errorBox,
  );

  const submit = h("button", { class: "btn-primary" }, "Thêm kênh");
  const dialog = modal({
    title: "Thêm kênh / nhóm",
    body,
    footer: [h("button", { class: "btn-ghost", onclick: () => dialog.close() }, "Hủy"), submit],
  });

  refInput.focus();

  submit.addEventListener("click", async () => {
    errorBox.classList.add("hidden");
    const ref = refInput.value.trim();
    if (!ref) {
      errorBox.textContent = "Cần nhập username hoặc link";
      errorBox.classList.remove("hidden");
      return;
    }
    submit.disabled = true;
    submit.replaceChildren(spinner("size-4"), "Đang kiểm tra…");
    try {
      const channel = await api.addChannel({
        name: nameInput.value.trim() || ref,
        ref,
        kind: kindSelect.value,
        note: noteInput.value.trim(),
      });
      dialog.close();
      toast(`Đã thêm ${channel.name}`, "success");
      onDone?.();
    } catch (error) {
      errorBox.textContent = error.message;
      errorBox.classList.remove("hidden");
    } finally {
      submit.disabled = false;
      submit.replaceChildren("Thêm kênh");
    }
  });
}
