import { h, icon, toast } from "../ui.js";
import { api } from "../api.js";
import { card, field, skeleton, spinner } from "../components.js";

export async function renderSettings(root) {
  const infoBox = h("div", { class: "space-y-2" }, skeleton(3));
  const formBox = h("div", { class: "space-y-3" }, skeleton(2));

  root.append(
    h(
      "div",
      { class: "space-y-4" },
      h(
        "div",
        {},
        h("h2", { class: "text-[15px] font-semibold tracking-tight text-mist-100" }, "Cấu hình"),
        h("p", { class: "mt-0.5 text-[12px] text-mist-400" }, "Thông số vận hành. Bí mật chỉ đọc từ .env, không hiển thị ở đây."),
      ),
      h(
        "div",
        { class: "grid gap-4 xl:grid-cols-2" },
        card({ title: "Thông tin môi trường", body: infoBox }),
        card({ title: "Giới hạn vận hành", body: formBox }),
      ),
    ),
  );

  const load = async () => {
    try {
      const settings = await api.settings();
      paintInfo(settings);
      paintForm(settings);
    } catch (error) {
      toast(error.message, "error");
    }
  };

  const paintInfo = (settings) => {
    const rows = [
      ["Môi trường", settings.environment],
      ["Worker URL", settings.workerUrl],
      ["Phiên đăng nhập", `${Math.round((settings.sessionTtl || 0) / 3600)} giờ`],
    ];
    infoBox.replaceChildren(
      ...rows.map(([label, value]) =>
        h(
          "div",
          { class: "flex items-center justify-between gap-3 rounded-lg border border-ink-800 px-3 py-2" },
          h("span", { class: "text-[12px] text-mist-400" }, label),
          h("span", { class: "truncate font-mono text-[11px] text-mist-200" }, String(value)),
        ),
      ),
    );
  };

  const paintForm = (settings) => {
    const delayInput = h("input", { class: "input w-28", type: "number", min: "0", max: "600", value: String(settings.defaultDelay ?? 4) });
    const rateInput = h("input", { class: "input w-28", type: "number", min: "1", max: "120", value: String(settings.maxPerMinute ?? 20) });
    const saveBtn = h("button", { class: "btn-primary" }, h("span", { html: icon("check", "size-4") }), "Lưu thay đổi");

    saveBtn.addEventListener("click", async () => {
      saveBtn.disabled = true;
      saveBtn.replaceChildren(spinner("size-4"), "Đang lưu…");
      try {
        await api.updateSettings({
          defaultDelay: Number(delayInput.value),
          maxPerMinute: Number(rateInput.value),
        });
        toast("Đã lưu cấu hình", "success");
      } catch (error) {
        toast(error.message, "error");
      } finally {
        saveBtn.disabled = false;
        saveBtn.replaceChildren(h("span", { html: icon("check", "size-4") }), "Lưu thay đổi");
      }
    });

    formBox.replaceChildren(
      field({ label: "Nghỉ mặc định (giây)", control: delayInput, hint: "Áp dụng khi tác vụ không chỉ định. Tối thiểu 3 giây để tránh FLOOD_WAIT." }),
      field({ label: "Tối đa mỗi phút", control: rateInput, hint: "Số lần chuyển tiếp tối đa mỗi phút cho mỗi tác vụ." }),
      h("div", { class: "flex justify-end border-t border-ink-700/60 pt-3" }, saveBtn),
    );
  };

  await load();
  return () => {};
}
