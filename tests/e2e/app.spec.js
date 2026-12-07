import { test, expect } from "@playwright/test";

const USER = "e2e";
const PASS = "e2e-password-123";

async function login(page) {
  await page.goto("/login.html");
  await page.getByLabel("Tên đăng nhập").fill(USER);
  await page.getByLabel("Mật khẩu").fill(PASS);
  await page.getByRole("button", { name: "Đăng nhập" }).click();
  await expect(page).toHaveURL(/\/$/);
  await expect(page.getByRole("heading", { name: "Tổng quan vận hành" })).toBeVisible();
}

/** Navigate via the sidebar, opening the drawer first on mobile. */
async function nav(page, label, isMobile) {
  if (isMobile) {
    const drawerOpen = await page.locator("#sidebar").evaluate((el) => !el.classList.contains("-translate-x-full"));
    if (!drawerOpen) await page.getByRole("button", { name: "Mở menu" }).click();
  }
  await page.locator("#sidebar").getByRole("link", { name: label, exact: true }).click();
  await expect(page.locator("#page-title")).toHaveText(label);
}

/** Open the bulk proxy checker from the Accounts page and return its dialog. */
async function openProxyPanel(page, isMobile) {
  await nav(page, "Tài khoản", isMobile);
  await page.getByRole("button", { name: "Kiểm tra proxy" }).first().click();
  const dialog = page.getByRole("dialog");
  await expect(dialog.getByRole("heading", { name: "Kiểm tra proxy" })).toBeVisible();
  return dialog;
}

test.describe("Xác thực", () => {
  test("chuyển hướng khi chưa đăng nhập", async ({ page }) => {
    await page.goto("/");
    await expect(page).toHaveURL(/login\.html/);
    await expect(page.getByRole("heading", { name: "Đăng nhập bảng điều khiển" })).toBeVisible();
  });

  test("báo lỗi khi sai mật khẩu", async ({ page }) => {
    await page.goto("/login.html");
    await page.getByLabel("Tên đăng nhập").fill(USER);
    await page.getByLabel("Mật khẩu").fill("wrong-password");
    await page.getByRole("button", { name: "Đăng nhập" }).click();
    await expect(page.getByRole("alert")).toContainText("Sai tên đăng nhập");
  });

  test("đăng nhập và đăng xuất", async ({ page, isMobile }) => {
    await login(page);
    if (isMobile) await page.getByRole("button", { name: "Mở menu" }).click();
    await page.getByTitle("Đăng xuất").click();
    await expect(page).toHaveURL(/login\.html/);
  });
});

test.describe("Tổng quan", () => {
  test.beforeEach(async ({ page }) => login(page));

  test("hiển thị thẻ thống kê và trạng thái worker", async ({ page }) => {
    const main = page.getByRole("main");
    await expect(main.getByText("Hoàn tất", { exact: true })).toBeVisible();
    await expect(main.getByText("Trạng thái Telegram")).toBeVisible();
    await expect(main.getByText("devyn_e2e")).toBeVisible({ timeout: 10_000 });
  });

  test("điều hướng tới mọi mục", async ({ page, isMobile }) => {
    for (const label of ["Tài khoản", "Tác vụ", "Nhật ký", "Cấu hình", "Tổng quan"]) {
      await nav(page, label, isMobile);
    }
  });
});

test.describe("Jobs", () => {
  test.beforeEach(async ({ page }) => login(page));

  test("yêu cầu tài khoản trước khi tạo tác vụ", async ({ page, isMobile }) => {
    await nav(page, "Tác vụ", isMobile);
    await page.getByRole("button", { name: "Tạo tác vụ" }).first().click();
    const dialog = page.getByRole("dialog");
    await expect(dialog.getByText("Chưa có tài khoản")).toBeVisible();
    await dialog.getByPlaceholder("@kenh_nguon hoặc t.me/kenh_nguon").fill("@src");
    await dialog.getByPlaceholder(/Mỗi dòng một nhóm/).fill("@target1");
    await dialog.getByRole("button", { name: "Bắt đầu" }).click();
    await expect(dialog.getByText(/Chưa có tài khoản|Tài khoản chưa đăng nhập/).first()).toBeVisible();
  });
});

test.describe("Accounts", () => {
  test.beforeEach(async ({ page }) => login(page));

  test("mở hộp thoại thêm tài khoản", async ({ page, isMobile }) => {
    await nav(page, "Tài khoản", isMobile);
    await expect(page.getByRole("button", { name: "Thêm tài khoản" }).first()).toBeVisible({ timeout: 10_000 });
    await page.getByRole("button", { name: "Thêm tài khoản" }).first().click();
    const dialog = page.getByRole("dialog");
    await expect(dialog.getByPlaceholder("+84900000000")).toBeVisible();
    await dialog.getByPlaceholder("+84900000000").fill("123");
    await dialog.getByRole("button", { name: "Gửi mã đăng nhập" }).click();
    await expect(dialog.getByText("Số điện thoại không hợp lệ")).toBeVisible();
  });

  test("nút API ID/Hash mở hộp thoại cấu hình", async ({ page, isMobile }) => {
    await nav(page, "Tài khoản", isMobile);
    const btn = page.getByRole("button", { name: /API ID \/ Hash/ });
    await expect(btn).toBeVisible({ timeout: 10_000 });
    await expect(btn).toHaveAttribute("title", /API ID 1234567/);
    await btn.click();
    const dialog = page.getByRole("dialog");
    await expect(dialog.getByText("API ID / Hash").first()).toBeVisible();
    await expect(dialog.getByPlaceholder("12345678", { exact: true })).toHaveValue("1234567");
  });

  test("nhập nhiều session string cùng lúc", async ({ page, isMobile }) => {
    await nav(page, "Tài khoản", isMobile);
    await page.getByRole("button", { name: "Nhập session (.session / SS)" }).click();
    const dialog = page.getByRole("dialog");
    await expect(dialog.getByRole("heading", { name: "Nhập session Telegram" })).toBeVisible();
    await expect(dialog.getByText("Tên gợi nhớ (tuỳ chọn)")).toHaveCount(0);
    const area = dialog.locator("textarea");
    await area.fill("X".repeat(64) + "\n" + "Y".repeat(64));
    await dialog.getByRole("button", { name: "Nhập session" }).click();
    await expect(dialog.getByText(/Thành công 2\/2/)).toBeVisible();
    await expect(dialog.getByText(/@imported_user/).first()).toBeVisible();
    await dialog.getByRole("button", { name: "Đóng" }).last().click();

    // Keep other specs isolated: remove the accounts this test created.
    const { accounts } = await (await page.request.get("/api/accounts")).json();
    for (const account of accounts.filter((a) => a.username === "imported_user")) {
      await page.request.delete(`/api/accounts/${account.id}`);
    }
  });

  test("nhập cả thư mục file .session", async ({ page, isMobile }) => {
    await nav(page, "Tài khoản", isMobile);
    await page.getByRole("button", { name: "Nhập session (.session / SS)" }).click();
    const dialog = page.getByRole("dialog");
    const dir = dialog.getByPlaceholder("C:\\Users\\DEXTER\\Desktop\\160\\160");
    await expect(dir).toBeVisible();
    await dir.fill("C:/sessions-e2e");
    await dialog.getByRole("button", { name: "Nhập session" }).click();
    await expect(dialog.getByText(/Thành công 1\/2/)).toBeVisible();
    await expect(dialog.getByText(/Phiên không còn hiệu lực/)).toBeVisible();
    await expect(dialog.getByText(/Session string \(SS\) tương ứng/)).toBeVisible();
    await expect(dialog.locator("textarea").last()).toHaveValue(/^1A+/);
    await dialog.getByRole("button", { name: "Đóng" }).last().click();

    const { accounts } = await (await page.request.get("/api/accounts")).json();
    for (const account of accounts.filter((a) => a.username === "dir_user")) {
      await page.request.delete(`/api/accounts/${account.id}`);
    }
  });

  test("tải lên tệp nén chứa session", async ({ page, isMobile }) => {
    await nav(page, "Tài khoản", isMobile);
    await page.getByRole("button", { name: "Nhập session (.session / SS)" }).click();
    const dialog = page.getByRole("dialog");
    const picker = dialog.locator('input[type="file"]');
    await expect(picker).toHaveCount(1);
    await picker.setInputFiles({
      name: "sessions.zip",
      mimeType: "application/zip",
      buffer: Buffer.from("PK\x03\x04session-payload"),
    });
    await expect(dialog.getByText(/Đã chọn 1 tệp: sessions.zip/)).toBeVisible();
    await dialog.getByRole("button", { name: "Nhập session" }).click();
    await expect(dialog.getByText(/Thành công 1\/2/)).toBeVisible();
    await expect(dialog.getByText(/Session string \(SS\) tương ứng/)).toBeVisible();
    await dialog.getByRole("button", { name: "Đóng" }).last().click();

    const { accounts } = await (await page.request.get("/api/accounts")).json();
    for (const account of accounts.filter((a) => a.username === "dir_user")) {
      await page.request.delete(`/api/accounts/${account.id}`);
    }
  });

  test("đường dẫn và chọn tệp nằm chung một ô", async ({ page, isMobile }) => {
    await nav(page, "Tài khoản", isMobile);
    await page.getByRole("button", { name: "Nhập session (.session / SS)" }).click();
    const dialog = page.getByRole("dialog");

    const label = dialog.getByText("Thư mục hoặc tệp (.session / .txt / tệp nén)");
    await expect(label).toHaveCount(1);
    await expect(dialog.getByText("Hoặc chọn tệp để tải lên")).toHaveCount(0);

    const dir = dialog.getByPlaceholder("C:\\Users\\DEXTER\\Desktop\\160\\160");
    const picker = dialog.locator('input[type="file"]');
    await picker.setInputFiles({
      name: "bundle.7z",
      mimeType: "application/x-7z-compressed",
      buffer: Buffer.from("7z-payload"),
    });
    await expect(dialog.getByText(/Đã chọn 1 tệp: bundle.7z/)).toBeVisible();

    // Typing a path replaces the picked files, so only one source is sent.
    await dir.fill("C:/sessions-e2e");
    await expect(dialog.getByText(/Đã chọn 1 tệp/)).toHaveCount(0);
    await expect(picker).toHaveJSProperty("files.length", 0);

    // Picking files again clears the typed path.
    await picker.setInputFiles({
      name: "bundle.zip",
      mimeType: "application/zip",
      buffer: Buffer.from("zip-payload"),
    });
    await expect(dir).toHaveValue("");
    await dialog.getByRole("button", { name: "Đóng" }).last().click();
  });

  test("kiểm tra proxy báo lỗi khi địa chỉ sai", async ({ page, isMobile }) => {
    const dialog = await openProxyPanel(page, isMobile);
    await dialog.getByRole("textbox").first().fill("ftp://x:21");
    await dialog.getByRole("button", { name: "Nạp danh sách" }).click();
    await expect(dialog.getByText("Chưa có proxy")).toBeVisible();
  });

  test("kiểm tra proxy báo die với cổng đóng", async ({ page, isMobile }) => {
    const dialog = await openProxyPanel(page, isMobile);
    await dialog.getByRole("textbox").first().fill("socks5://127.0.0.1:1");
    await dialog.getByRole("button", { name: "Nạp danh sách" }).click();
    await dialog.getByRole("button", { name: "Kiểm tra tất cả" }).click();
    await expect(dialog.getByRole("button", { name: /Die 1/ })).toBeVisible({ timeout: 20_000 });
    await expect(dialog.getByText("Die", { exact: true }).first()).toBeVisible();
    await expect(dialog.getByText(/Không kết nối được proxy/)).toBeVisible();
  });

  test("ô thống kê lọc được danh sách proxy", async ({ page, isMobile }) => {
    const dialog = await openProxyPanel(page, isMobile);
    await dialog.getByRole("textbox").first().fill("socks5://127.0.0.1:1");
    await dialog.getByRole("button", { name: "Nạp danh sách" }).click();
    await dialog.getByRole("button", { name: "Kiểm tra tất cả" }).click();
    await expect(dialog.getByRole("button", { name: /Die 1/ })).toBeVisible({ timeout: 20_000 });

    await dialog.getByRole("button", { name: /Sống 0/ }).click();
    await expect(dialog.getByText("Chưa có proxy sống nào")).toBeVisible();

    await dialog.getByRole("button", { name: /Tổng 1/ }).click();
    await expect(dialog.getByText("socks5://127.0.0.1:1")).toBeVisible();
  });

  test("nạp danh sách và lọc trùng", async ({ page, isMobile }) => {
    const dialog = await openProxyPanel(page, isMobile);
    await dialog.getByRole("textbox").first().fill("1.1.1.1:1080\nsocks5://1.1.1.1:1080\n2.2.2.2:1080\n");
    await dialog.getByRole("button", { name: "Nạp danh sách" }).click();
    await expect(dialog.getByRole("button", { name: /Tổng 2/ })).toBeVisible();
    await expect(dialog.getByText("2.2.2.2:1080")).toBeVisible();

    await dialog.getByRole("button", { name: /Đã lọc trùng 1/ }).click();
    await expect(dialog.getByText("Đã bỏ 1 dòng trùng khi nạp.")).toBeVisible();
  });

  test("loại bỏ proxy die", async ({ page, isMobile }) => {
    const dialog = await openProxyPanel(page, isMobile);
    await dialog.getByRole("textbox").first().fill("socks5://127.0.0.1:1");
    await dialog.getByRole("button", { name: "Nạp danh sách" }).click();
    await dialog.getByRole("button", { name: "Kiểm tra tất cả" }).click();
    await expect(dialog.getByRole("button", { name: /Die 1/ })).toBeVisible({ timeout: 20_000 });
    await dialog.getByRole("button", { name: "Loại bỏ proxy die" }).click();
    await expect(dialog.getByText("Chưa có proxy")).toBeVisible();
  });

  test("xuất file proxy die", async ({ page, isMobile }) => {
    const dialog = await openProxyPanel(page, isMobile);
    await dialog.getByRole("textbox").first().fill("socks5://127.0.0.1:1");
    await dialog.getByRole("button", { name: "Nạp danh sách" }).click();
    await dialog.getByRole("button", { name: "Kiểm tra tất cả" }).click();
    await expect(dialog.getByRole("button", { name: /Die 1/ })).toBeVisible({ timeout: 20_000 });

    const download = page.waitForEvent("download");
    await dialog.getByRole("button", { name: "Xuất proxy die" }).click();
    const file = await download;
    expect(file.suggestedFilename()).toMatch(/devyn-proxies-dead-\d{8}-\d{4}\.txt/);
  });

  test("xuất proxy theo khu vực báo lỗi khi chưa có proxy sống", async ({ page, isMobile }) => {
    const dialog = await openProxyPanel(page, isMobile);
    await dialog.getByRole("textbox").first().fill("socks5://127.0.0.1:1");
    await dialog.getByRole("button", { name: "Nạp danh sách" }).click();
    await dialog.getByRole("button", { name: "Xuất theo khu vực" }).click();
    await expect(page.getByText("Chưa có proxy sống để xuất theo khu vực")).toBeVisible();
  });

  test("hộp thoại proxy đủ rộng để đọc địa chỉ dài", async ({ page, isMobile }) => {
    test.skip(isMobile, "kiểm tra bố cục desktop");
    const dialog = await openProxyPanel(page, isMobile);
    const long = "socks5://verylongusername:verylongpassword@proxy-host-name.example.com:1080";
    await dialog.getByRole("textbox").first().fill(long);
    await dialog.getByRole("button", { name: "Nạp danh sách" }).click();
    await expect(dialog.getByText(long, { exact: true })).toBeVisible();

    const clipped = await dialog.locator("tbody tr td p").evaluateAll((nodes) =>
      nodes.filter((node) => node.scrollWidth > node.clientWidth + 1).length,
    );
    expect(clipped).toBe(0);
  });

  test("nút lọc trùng loại bỏ proxy lặp", async ({ page, isMobile }) => {
    const dialog = await openProxyPanel(page, isMobile);
    await dialog.getByRole("textbox").first().fill("1.1.1.1:1080\n1.1.1.1:1080\nsocks5://1.1.1.1:1080\n2.2.2.2:1080");
    await dialog.getByRole("checkbox").uncheck();
    await dialog.getByRole("button", { name: "Nạp danh sách" }).click();
    await expect(dialog.getByRole("button", { name: /Tổng 4/ })).toBeVisible();
    await dialog.getByRole("button", { name: "Lọc trùng", exact: true }).click();
    await expect(dialog.getByRole("button", { name: /Tổng 2/ })).toBeVisible();
    await expect(dialog.getByRole("button", { name: /Đã lọc trùng 2/ })).toBeVisible();
  });
});

test.describe("Settings", () => {
  test.beforeEach(async ({ page }) => login(page));

  test("cập nhật giới hạn vận hành", async ({ page, isMobile }) => {
    await nav(page, "Cấu hình", isMobile);
    await expect(page.getByText("Thông tin môi trường")).toBeVisible();
    await expect(page.getByText("1 phiên đang đăng nhập")).toBeVisible();
    await page.locator('input[type="number"]').first().fill("9");
    await page.getByRole("button", { name: "Lưu thay đổi" }).click();
    await expect(page.getByText("Đã lưu cấu hình")).toBeVisible();
  });
});

test.describe("Logs", () => {
  test.beforeEach(async ({ page }) => login(page));

  test("hiển thị nhật ký đăng nhập và lọc", async ({ page, isMobile }) => {
    await nav(page, "Nhật ký", isMobile);
    await expect(page.getByText("Đăng nhập bảng điều khiển").first()).toBeVisible();
    await page.getByRole("button", { name: "Lỗi", exact: true }).click();
    await expect(page.getByText("Không có sự kiện")).toBeVisible();
  });
});

test.describe("Responsive", () => {
  test("mobile không tràn ngang", async ({ page, isMobile }) => {
    test.skip(!isMobile, "chỉ chạy trên project mobile");
    await login(page);
    const overflow = await page.evaluate(
      () => document.documentElement.scrollWidth - document.documentElement.clientWidth,
    );
    expect(overflow).toBeLessThanOrEqual(2);
    await expect(page.getByRole("button", { name: "Mở menu" })).toBeVisible();
  });

  test("bảng kiểm tra proxy không tràn ngang trên mobile", async ({ page, isMobile }) => {
    test.skip(!isMobile, "chỉ chạy trên project mobile");
    await login(page);
    const dialog = await openProxyPanel(page, isMobile);
    await dialog.getByRole("textbox").first().fill("1.1.1.1:1080\n2.2.2.2:1080");
    await dialog.getByRole("button", { name: "Nạp danh sách" }).click();
    await expect(dialog.getByRole("button", { name: /Tổng 2/ })).toBeVisible();
    const overflow = await page.evaluate(
      () => document.documentElement.scrollWidth - document.documentElement.clientWidth,
    );
    expect(overflow).toBeLessThanOrEqual(2);
  });
});
