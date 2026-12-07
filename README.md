# Devyn

Ứng dụng chuyển tiếp tin nhắn Telegram chạy local: backend **Go**, worker tích hợp Telegram bằng **Python (Telethon)**, giao diện **HTML5 + Tailwind** (dark theme, responsive PC/mobile). Dữ liệu lưu trong **SQLite**.

```
Browser ──► Go backend (:8080) ──► Python worker (:8090) ──► Telegram
                 │                       │
             SQLite (data/)          session files (data/)
```

Token giữa Go và worker (`DEVYN_WORKER_TOKEN`) chỉ tồn tại ở hai tiến trình backend, không bao giờ trả về trình duyệt. Phiên đăng nhập dashboard dùng cookie HMAC-SHA256 do Go ký.

## Yêu cầu

- Windows 10/11, PowerShell 5.1+
- Go 1.22+ (đã kiểm thử với 1.27)
- Python 3.10+ (đã kiểm thử với 3.12/3.13)
- Node.js 20+ và npm (dùng để build Tailwind CSS và chạy test E2E)
- Git (tuỳ chọn, chỉ để quản lý phiên bản)

## Cài đặt

```bat
install.bat
```

Script sẽ:

1. Kiểm tra Go / Python / Node / npm / Git.
2. Sinh `.env` với mật khẩu admin và secret ngẫu nhiên (nếu chưa có `.env`).
3. Tạo `.venv`, cài Telethon + aiohttp + pytest.
4. Cài npm packages và build `frontend/assets/css/app.css`.
5. Build `devyn-backend.exe` và chạy `-check` để xác thực cấu hình.

## Cấu hình Telegram API

Có hai cách, dùng cách nào cũng được:

1. **Trong ứng dụng (khuyến nghị):** mở trang **Tài khoản** → bấm nút nhỏ **API ID / Hash** trên thanh công cụ → dán `API ID` và `API Hash` → **Lưu**. Nhập một lần, hệ thống tự lưu và dùng cho mọi tài khoản.
2. **Qua `.env`:**

```ini
DEVYN_TG_API_ID=1234567
DEVYN_TG_API_HASH=abcdef0123456789abcdef0123456789
```

Lấy tại <https://my.telegram.org/apps>. Giá trị nhập trong ứng dụng được lưu cạnh session (`data/telegram-credentials.json`) và trong SQLite, ưu tiên hơn `.env`; backend tự đẩy lại worker mỗi khi khởi động. Không có hai giá trị này worker vẫn chạy nhưng `/health` trả `configured: false` và mọi thao tác Telegram sẽ báo lỗi cấu hình.

## Chạy

```bat
start.bat
```

- Dashboard: <http://127.0.0.1:8080>
- Đăng nhập bằng `DEVYN_ADMIN_USER` / `DEVYN_ADMIN_PASSWORD` trong `.env`.
- Log: `logs/backend.log`, `logs/worker.log` (kèm `*.err.log`).

Dừng toàn bộ:

```bat
stop.bat
```

Đặt `DEVYN_NO_BROWSER=1` trước khi chạy `start.bat` để không tự mở trình duyệt.

## Tính năng

| Trang | Chức năng |
| --- | --- |
| Dashboard | Thống kê tài khoản/job, trạng thái kết nối Telegram, nhật ký gần đây |
| Accounts | Thêm nhiều tài khoản Telegram: đăng nhập bằng số điện thoại (mã → 2FA), **nhập cả thư mục chứa file `.session`**, **tải lên tệp TXT chứa SS** hoặc **tệp SS / tệp nén** (`.zip .7z .rar .tar .tar.gz .tgz .tar.bz2 .tar.xz .tar.zst .tar.br .gz .bz2 .xz .zst .br`) — đường dẫn và nút **Chọn tệp** nằm chung một ô (nhập đường dẫn hoặc chọn tệp, chọn cái này sẽ xoá cái kia); tệp nén được giải nén đệ quy rồi tự đổi mọi session tìm được sang session string hiển thị/chép lại được; hoặc **dán nhiều session string (SS)** mỗi dòng một cái; mỗi tài khoản một phiên riêng chạy song song; đăng xuất, xem trạng thái; kiểm tra proxy SOCKS5/HTTP đơn lẻ hoặc hàng loạt |
| Jobs | Tạo tác vụ chuyển tiếp (tin mới nhất hoặc theo ID), theo dõi tiến trình từng nhóm đích, hủy giữa chừng |
| Logs | Nhật ký hệ thống có lọc theo mức |
| Settings | Chỉnh giới hạn vận hành (nghỉ giây, số tin/phút), xem thông tin môi trường |

Hàng đợi chạy **song song nhiều tác vụ** (mặc định bằng số nhân CPU, tối đa 8): mỗi tài khoản một tác vụ tại một thời điểm để không vượt giới hạn flood của Telegram, các tài khoản khác nhau chạy cùng lúc. Tiến trình được ghi xuống SQLite nên job dở dang do crash sẽ được đưa về `pending` khi khởi động lại (`RecoverStaleJobs`).

### Kiểm tra proxy

Trang Accounts có nút **Kiểm tra proxy** trên thanh công cụ (mở bảng kiểm tra hàng loạt) và nút khiên trên từng tài khoản (kiểm tra nhanh proxy đã lưu).

- Backend thực hiện bắt tay thật: mở TCP tới proxy, thương lượng SOCKS5 (kèm xác thực user/pass nếu có) hoặc gửi `CONNECT` cho proxy HTTP/HTTPS, rồi yêu cầu proxy nối tới `api.telegram.org:443`. Vì vậy kết quả phản ánh việc proxy có định tuyến được tới Telegram hay không, không chỉ là cổng có mở.
- Hỗ trợ `socks5://`, `socks5h://`, `socks://`, `http://`, `https://`; chuỗi trần `host:port` mặc định là SOCKS5.
- Kết quả gồm OK/thất bại, thời gian phản hồi (ms), độ trễ và thông điệp lỗi cụ thể (bị từ chối, cần xác thực, timeout…).
- Kiểm tra gắn với một tài khoản sẽ lưu địa chỉ proxy và trạng thái `online`/`offline` vào tài khoản đó, hiển thị ngay dưới tên.
- Đây là công cụ *kiểm tra*: phiên Telegram (Telethon) vẫn kết nối trực tiếp, chưa định tuyến qua proxy đã lưu.

### Kiểm tra hàng loạt (trong Accounts)

Bấm **Kiểm tra proxy** ở thanh công cụ Accounts để mở bảng kiểm tra hàng loạt, không rời trang Accounts:

- **Nạp danh sách**: dán trực tiếp hoặc **Nhập file .txt** (nút xuất file nằm ngay cạnh). Chấp nhận `host:port`, `host:port:user:pass`, `user:pass@host:port` và URL đầy đủ; dòng có `#` coi như chú thích, dòng trống bỏ qua. Giới hạn 10.000 proxy mỗi lần.
- **Lọc trùng**: bật sẵn khi nạp (so sánh theo dạng chuẩn hoá nên `1.1.1.1:1080` và `socks5://1.1.1.1:1080` là một), hoặc bấm nút **Lọc trùng** để gộp các dòng lặp đang có.
- **Kiểm tra tất cả**: chạy song song tới `api.telegram.org:443`, chia lô 32 proxy/lô với 6 lô song song nên kết quả và thanh tiến trình hiện dần thay vì chờ cả danh sách. Mỗi dòng hiện **ping (ms)**, **quốc gia** (cờ + tên + thành phố + ISP), **độ mạnh** và thông điệp dễ hiểu cho người dùng.
- **Độ mạnh**: `Mạnh` ≤ 400 ms, `Trung bình` ≤ 900 ms, `Yếu` > 900 ms, `Die` khi không kết nối được.
- **Quốc gia**: tra qua ip-api.com theo lô 100 IP/request, cache theo IP nên proxy chậm vẫn có khu vực và danh sách lớn không bị giới hạn tần suất; IP nội bộ/loopback hiện là "Nội bộ" 🏠. Không có mạng thì ô quốc gia hiện "Không rõ", không làm hỏng kết quả kiểm tra.
- **Loại bỏ proxy die**: xoá mọi dòng `Die` khỏi danh sách hiện tại.
- **Xuất file**: tải `devyn-proxies-alive-YYYYMMDD-HHMM.txt` hoặc `...-dead-...txt`, mỗi dòng một proxy dạng chuẩn hoá.
- **Xuất theo khu vực**: gom proxy sống theo quốc gia vào một file `devyn-proxies-theo-khu-vuc-YYYYMMDD-HHMM.txt`, mỗi nhóm có dòng tiêu đề `# Japan (JP) — 12 proxy`.
- Bốn ô **Tổng / Sống / Die / Đã lọc trùng** ở đầu bảng vừa là số liệu vừa là bộ lọc: bấm **Tổng**, **Sống**, **Die** hoặc **Đã lọc trùng** để chỉ xem nhóm tương ứng (ô lọc trùng liệt kê các dòng bị bỏ khi nạp).

## Biến môi trường

| Biến | Mặc định | Ý nghĩa |
| --- | --- | --- |
| `DEVYN_ENV` | `development` | Nhãn môi trường |
| `DEVYN_ADDR` | `127.0.0.1:8080` | Địa chỉ backend |
| `DEVYN_DATA_DIR` | `data` | Thư mục SQLite + session |
| `DEVYN_FRONTEND_DIR` | `frontend` | Thư mục tĩnh |
| `DEVYN_ADMIN_USER` | — | Tên đăng nhập dashboard |
| `DEVYN_ADMIN_PASSWORD` | — | Mật khẩu (≥ 8 ký tự) |
| `DEVYN_SESSION_SECRET` | — | Khoá ký cookie (≥ 16 ký tự) |
| `DEVYN_SESSION_TTL` | `12h` | Thời hạn phiên |
| `DEVYN_DEFAULT_DELAY` | `4` | Nghỉ mặc định giữa các lần gửi (giây) |
| `DEVYN_MAX_PER_MINUTE` | `20` | Giới hạn tin/phút |
| `DEVYN_WORKER_URL` | `http://127.0.0.1:8090` | Địa chỉ worker |
| `DEVYN_WORKER_TOKEN` | — | Bearer token Go ↔ worker |
| `DEVYN_WORKER_TIMEOUT` | `30s` | Timeout gọi worker |
| `DEVYN_WORKER_ADDR` | `127.0.0.1:8090` | Địa chỉ lắng nghe của worker |
| `DEVYN_TG_API_ID` / `DEVYN_TG_API_HASH` | — | Telegram API credentials (có thể nhập trong ứng dụng thay vì `.env`) |
| `DEVYN_TG_SESSION_DIR` | `data/telegram-sessions` | Nơi lưu session Telethon (mỗi tài khoản một file) |
| `DEVYN_MAX_JOBS` | số nhân CPU (2–8) | Số tác vụ chạy song song (mỗi tài khoản một tác vụ) |
| `DEVYN_FORWARD_CONCURRENCY` | số nhân × 2 (2–16) | Số nhóm đích gửi song song trong một tác vụ |
| `DEVYN_IMPORT_CONCURRENCY` | số nhân × 8 (8–64) | Số session xác thực song song khi nhập hàng loạt |

Ứng dụng dùng hết số nhân CPU: Go đặt `GOMAXPROCS` theo số nhân và chạy nhiều tác vụ song song (mỗi tài khoản một tác vụ, không trùng tài khoản); worker giải nén/quét tệp trong process pool một process mỗi nhân, gửi các nhóm đích song song và dùng `cryptg` để mã hoá AES chạy ngoài GIL (cài tự động nếu có wheel, nếu không sẽ dùng `pyaes` chậm hơn — trạng thái ghi ở log worker).

Biến môi trường thắng giá trị trong `.env`. `.env` được tìm từ thư mục hiện tại lên tối đa 4 cấp; đặt `DEVYN_ENV_FILE` để chỉ định file cụ thể.

## Kiểm thử

```bat
:: Go: unit + integration (backend thật ↔ fake worker)
cd backend-go
go test ./...

:: Python worker
.venv\Scripts\python.exe -m pytest

:: E2E: backend thật + fake worker + Playwright (desktop Chrome + Pixel 7)
cd ..
npx playwright test
```

Playwright cần `npx playwright install chromium` một lần. Harness ở `tests/e2e/serve.mjs` dựng worker giả và chạy `devyn-backend.exe` trên dữ liệu tạm.

## Cấu trúc

```
backend-go/
  cmd/devyn/            entry point, cờ -check
  internal/config/      nạp .env + validate
  internal/store/       SQLite (modernc, pure Go)
  internal/auth/        phiên HMAC
  internal/api/         HTTP handlers + middleware
  internal/jobs/        runner hàng đợi
  internal/ratelimit/   giãn cách + trần/phút
  internal/tgworker/    HTTP client tới worker
  internal/proxycheck/  kiểm tra proxy SOCKS5/HTTP, bulk check, geo
  internal/integration/ test pipeline
telegram-worker/
  devyn_worker/         aiohttp app + Telethon service
  tests/                pytest
frontend/
  index.html, login.html
  assets/css/           input.css (nguồn) + app.css (build)
  assets/js/            ui, api, components, store, app + views/
scripts/                make-env, start-stack, stop-stack
tests/e2e/              harness + Playwright specs
install.bat start.bat stop.bat
```

## Ghi chú vận hành

- Worker dùng `modernc.org/sqlite` tương thích ở backend nên **không cần gcc**.
- Trên PowerShell, luôn thêm `--no-cache-dir` khi pip install nếu cache bị chặn quyền.
- Nếu log tiếng Việt lỗi `UnicodeEncodeError`, đảm bảo `PYTHONIOENCODING=utf-8` (start-stack đã đặt).
- Không commit `.env`, `data/`, `logs/`, `*.exe`, `.venv/`, `node_modules/` — `.gitignore` đã chặn.

## Bảo mật

- Chỉ bind `127.0.0.1`; ứng dụng không phơi ra mạng ngoài.
- Mọi secret sinh tự động, lưu trong `.env` (đã gitignore).
- So sánh mật khẩu constant-time; cookie phiên có HMAC + hạn dùng.
- Worker chỉ nhận Bearer token đúng, không nhận lệnh từ trình duyệt.
