# AGENTS.md

Hướng dẫn cho agent làm việc trong repo này. Đọc trước khi sửa code.

## Quy ước môi trường (Windows)

Shell mặc định là **PowerShell 5.1**. Mỗi lệnh phải có prefix PATH vì PATH có thể thiếu công cụ:

```powershell
$env:Path = [System.Environment]::GetEnvironmentVariable('Path','Machine') + ';' + [System.Environment]::GetEnvironmentVariable('Path','User')
```

- Dùng `npm.cmd` / `npx.cmd`; `npm.ps1` bị ExecutionPolicy chặn.
- `NoDefaultCurrentDirectoryInExePath=1`: gọi `.\install.bat`, `.\.venv\Scripts\python.exe` hoặc đường dẫn tuyệt đối, không gọi trần tên file trong thư mục hiện tại.
- Không có gcc → SQLite phải là `modernc.org/sqlite` (pure Go). Đừng thêm driver cgo.
- pip: luôn `--no-cache-dir` (cache có thể bị từ chối quyền).
- Viết file UTF-8 no BOM:

```powershell
[System.IO.File]::WriteAllText($path, $body, (New-Object System.Text.UTF8Encoding($false)))
```

- Python cần `PYTHONIOENCODING=utf-8` nếu in tiếng Việt ra console (nếu không sẽ `UnicodeEncodeError: 'charmap'`).

## Kiến trúc

`Browser → Go backend (:8080) → Python worker (:8090) → Telegram`

- Trình duyệt **không bao giờ** thấy `DEVYN_WORKER_TOKEN`. Token chỉ đi Go ↔ worker.
- Phiên dashboard: cookie `devyn_session` ký HMAC-SHA256 bởi Go (`internal/auth`). Không dùng itsdangerous/Flask.
- Mọi secret sinh bởi `scripts/make-env.ps1` vào `.env`. `.env.example` để trống secret.
- `frontend/` là SPA thuần JS (không framework, không bundler). Router dựa trên `location.hash`.

## Lệnh thường dùng

```powershell
# Go
cd backend-go; go vet ./...; go test ./...
go build -o ..\devyn-backend.exe .\cmd\devyn

# Python worker
.venv\Scripts\python.exe -m pytest            # trong telegram-worker/
.venv\Scripts\python.exe -m devyn_worker      # chạy worker trực tiếp

# Frontend
npm.cmd run build:css                          # rebuild Tailwind
node --check frontend\assets\js\app.js         # và mọi file trong assets/js

# E2E
npx.cmd playwright test
```

Frontend không có build step cho JS: sửa file là chạy. Chỉ CSS cần `build:css`.

## Quy tắc code

- **Go**: `internal/*` không import `cmd/*`. Handler trả JSON `{code, message}` cho lỗi; `writeError` và `workerError` lo mapping. Đừng để lộ chi tiết worker ra client.
- **SQLite**: thêm cột phải cập nhật cả `CREATE TABLE` lẫn câu `SELECT`/`INSERT` tương ứng — thiếu một chỗ sẽ làm test store fail. Cột thêm sau release đầu phải có entry trong `DB.migrate()` (`ALTER TABLE ... ADD COLUMN`, bỏ qua lỗi duplicate column) để DB cũ vẫn mở được.
- **Proxy**: mọi đường dẫn proxy do người dùng nhập phải đi qua `proxycheck.NormalizeLine` / `ParseList` / `ParseLines` trước khi kiểm tra; `CheckMany` đã tự chuẩn hoá. Không tự viết lại logic parse host:port ở nơi khác. Kiểm tra phải là handshake thật (SOCKS5/HTTP CONNECT tới `api.telegram.org:443`), không chỉ `net.Dial` tới cổng proxy. Kiểm tra hàng loạt nằm trong dialog ở trang Accounts (`createProxyPanel`), không tạo trang riêng; trần 10.000 proxy/lần ở cả `maxProxyBatch` (Go) và `MAX_PROXIES` (JS). Tra khu vực phải qua `GeoClient.LookupMany` (lô 100 IP/request, có cache) — đừng gọi một request cho mỗi proxy, sẽ đụng giới hạn tần suất và mất khu vực của proxy chậm.
- **Tailwind**: không `@apply` một class tự định nghĩa (gây "Cannot apply unknown utility class"). Chỉ `@apply` utility có sẵn; component tự viết bằng CSS thường hoặc dùng class trong HTML.
- **JS view**: mỗi view export `renderX(root)` trả về cleanup (hoặc `() => {}`). Dùng `h()` từ `ui.js`, `toast()` để báo, `state` từ `store.js`. Panel nhúng trong dialog (ví dụ kiểm tra proxy hàng loạt) export `createXPanel()` trả về element, không đăng ký route hay mục NAV.
- **Drawer mobile**: luôn dùng `openDrawer()` / `closeDrawer()` trong `app.js`; `route()` tự đóng drawer. Đừng toggle class `-translate-x-full` rải rác.
- **File tĩnh**: handler gửi `Cache-Control: no-cache` vì frontend không có build step cho JS. Giữ header này, nếu không sửa JS sẽ không thấy cho tới khi người dùng hard refresh.
- **Tailwind arbitrary value**: tránh hàm CSS như `min(96vw,80rem)` trong class — Tailwind bỏ qua và không sinh CSS, khiến element tràn viền. Dùng giá trị đơn giản như `max-w-[80rem]`.
- Không thêm comment vào code trừ khi được yêu cầu.

## Kiểm thử

- Go: `internal/api` (HTTP qua cookiejar), `internal/integration` (pipeline thật ↔ fake worker), `internal/store`, `internal/config`, `internal/auth`, `internal/ratelimit`, `internal/proxycheck` (SOCKS5/HTTP server giả trong test, parse list, geo, strength).
- Python: `tests/test_api.py`, `tests/test_peers.py`, `tests/test_integration_tcp.py`.
- Playwright: `tests/e2e/app.spec.js`, harness `tests/e2e/serve.mjs` (fake worker token `e2e-worker-token`, admin `e2e` / `e2e-password-123`, port `DEVYN_E2E_PORT` mặc định 8099).

Sau khi sửa backend, **rebuild `devyn-backend.exe`** trước khi chạy Playwright, vì harness dùng binary đã build.

## Bảo mật

- Không log token/secret. Không trả token worker về client.
- Bind `127.0.0.1` mặc định.
- `.gitignore` đã loại `.env`, `data/`, `logs/`, `*.exe`, `.venv/`, `node_modules/`.
- Credentials Telegram (`DEVYN_TG_API_ID/HASH`) do người dùng điền (nhập trong ứng dụng hoặc `.env`), không hardcode. Bản nhập trong ứng dụng lưu ở `data/telegram-credentials.json` (chmod 0600) và bảng `settings`, ưu tiên hơn `.env`.

## Điểm cần biết khi debug

- `configured: false` ở `/health` = thiếu Telegram API credentials, không phải lỗi code. Nhập qua nút nhỏ **API ID / Hash** ở trang Tài khoản (mở hộp thoại), hoặc điền `.env`. Trạng thái Worker hiển thị ở trang **Cấu hình**.
- Nhiều tài khoản = nhiều `TelegramClient` (mỗi `sessionId` một client trong `_clients`). Xóa tài khoản sẽ gọi worker `logout(sessionId)` để dọn session.
- Nhập SS: `POST /api/accounts/session/import` (mỗi dòng một session string) → worker `add_session_string` giải mã `StringSession`, copy auth key sang file session mới (`acct-<random>.session`). Mỗi SS thành một account riêng.
- Nhập thư mục `.session`: `POST /api/accounts/session/import-dir` (`{directory, limit}`) → worker `import_session_files` đọc `dc_id/server_address/port/auth_key` **theo tên cột** từ từng `*.session` (Telethon đổi schema v7→v8, không mở file trực tiếp được), tạo session mới trong `session_dir`, xác thực bằng `is_user_authorized`/`get_me`. Mỗi kết quả kèm `sessionString` (StringSession chuẩn Telethon do `_session_string` dựng từ auth key) để dialog hiển thị/chép lại — kể cả file chết vẫn có SS. Go tạo account tên theo số trong tên file (hoặc username), bỏ qua session đã có trong DB. Giới hạn 1000 file/lần ở cả hai phía. File đã bị thu hồi trả `AuthKeyUnregistered` → hiện là "Phiên không còn hiệu lực".
- `start.bat` có thể "treo" khi gọi qua pipe của tool shell do child process giữ stdout — không phải bug; chạy detached rồi kiểm tra `/api/health`.
- Tải tệp lên: `POST /api/accounts/session/import-upload` (multipart, field `file`/`archive`/`upload`, tối đa 512 MiB ở Go, `client_max_size` 1 GiB ở worker) → worker lưu vào `upload_dir` (`DEVYN_TG_SESSION_DIR` cấp cha + `uploads`), rồi `start_import_session_files(upload_path, cleanup_path=...)` chạy nền như import thư mục. Tệp TXT (kể cả UTF-16) chỉ được quét session string; tệp nén được giải nén **song song bằng `ProcessPoolExecutor`** (`devyn_worker/archives.py`, zip/7z/rar/tar*/gz/bz2/xz/lzma/zst/br, đệ quy tối đa 3 tầng, chặn path traversal, giới hạn 1 GiB/5000 tệp) vào `tempfile.mkdtemp(prefix="devyn-import-")`, xong thì xoá cả `_temp_dirs` lẫn `cleanup_path`.
- File `.session` do Telethon mới hơn ghi (schema **v8**, 6 cột có `tmp_auth_key`) **không mở được** bằng Telethon 1.42 (v7, 5 cột) — lỗi `too many values to unpack (expected 5)`. `hydrate()` gọi `_repair_if_outdated` **trước khi** tạo client (tạo client sẽ mở file và giữ handle khoá trên Windows), đọc dc/address/port/auth key theo tên cột rồi ghi lại file theo schema hiện tại (`_rewrite_session_file`). Chỉ sửa khi version trên đĩa **lớn hơn** `CURRENT_VERSION` của Telethon đang cài; file cũ hơn để Telethon tự nâng cấp. `_disconnect_session` gọi thêm `session.close()` vì `disconnect()` không đóng handle SQLite.
- Đa nhân: Go đặt `GOMAXPROCS = NumCPU` và runner chạy **nhiều job song song** — mỗi tài khoản một job (`maxJobs = NumCPU` kẹp 2..8, `DEVYN_MAX_JOBS` ghi đè), `tick` lấy `PendingJobs` (over-fetch ×4) và `reserve` id trước khi spawn goroutine để tick sau không chạy trùng. Worker giải nén/quét text trong `ProcessPoolExecutor` (1 process mỗi nhân) và import SS song song `cores × 8` (`DEVYN_IMPORT_CONCURRENCY`). Trong một job, các nhóm đích được gửi song song `cores × 2` kẹp 2..16 (`DEVYN_FORWARD_CONCURRENCY`), `_MinuteBudget` có lock + đặt chỗ trước khi sleep nên không vượt hạn mức. `cryptg` (wheel) đưa AES ra ngoài GIL — `install.bat` cài best-effort, worker log rõ đã bật hay chưa.
- `DEVYN_ENV_FILE` trỏ file không tồn tại sẽ **tắt** dò `.env` (dùng cho test).
