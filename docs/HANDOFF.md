# HANDOFF — Trạng thái công việc Drive v2

> File này để phiên làm việc sau (AI mới) đọc và tiếp tục ngay, không cần hỏi lại.
> Cập nhật lần cuối: phiên **audit chuyên sâu toàn luồng** — sửa 2 bug SSRF thật (mục 5j).
>
> **Luôn cập nhật file này sau mỗi bước hoàn thành** — user đã yêu cầu rõ nhiều lần.
> Ghi kèm: lệnh chạy, kết quả test (pass/total), bug đã sửa + nguyên nhân gốc, bẫy mới gặp.

---

## 1. Bối cảnh dự án

- **Sản phẩm**: "Drive" — Telegram Cloud Storage. Go backend + Vue 3 SPA.
- **v1**: `web/` (Vue 2 nhúng, `web/templates/index.html`) — đang chạy production.
- **v2**: `web-next/` (Vue 3 + Vite + TS) — bản viết lại, đang hoàn thiện. **Đây là nơi làm việc.**
- **Nguyên tắc tối thượng**: thuật toán backend v1 **không được đổi** trừ khi có bug thật và được duyệt. Mọi thay đổi phải giữ nguyên hành vi nghiệp vụ.

## 2. Môi trường chạy (dev)

```bash
# Build frontend
cd web-next && npx vue-tsc --noEmit && npm run build

# BẮT BUỘC rebuild Go sau mỗi lần build frontend (nhúng dist qua go:embed)
cd .. && go build -o telecloud-fresh.exe .

# Khởi động server
for pid in $(tasklist 2>/dev/null | grep -i telecloud | awk '{print $2}'); do taskkill //F //PID $pid; done
DATABASE_PATH=".run/data/database.db" THUMBS_DIR=".run/data/thumbs" TEMP_DIR=".run/data/temp" \
  YTDLP_PATH="$(pwd)/.run/bin/yt-dlp.exe" FFMPEG_PATH="$(which ffmpeg)" \
  TORRENT_PATH="$(pwd)/.run/bin/aria2c.exe" \
  nohup ./telecloud-fresh.exe > .run/server-2.log 2>&1 &
```

- Port **8091**. Log: `.run/server-2.log`.
- **Binary phụ nằm ở `.run/bin/`**: `yt-dlp.exe` (v2026.10.26), `aria2c.exe` (v1.37.0).
  `ffmpeg` lấy từ PATH (winget, v9.0.2). **Cả 3 mặc định là `disabled`** — không set env
  thì YouTube/torrent trả 503 và tính năng coi như tắt.
- Kiểm tra nhanh sau khi khởi động: bảng config phải hiện
  `FFmpeg/YouTube-DLP/Torrent Support │ Enabled` (xem mục 5h, 5i).
- LAN IP máy dev: `192.168.88.97`. Tailscale: `100.95.223.70`.
- Đăng nhập dev: user `admin`, pass **`audit-temp-2026`** (mật khẩu gốc đã mất — nên đổi).
- Windows + git bash. Playwright có sẵn, script test trong `.run/ui/*.mjs`.
- `main.go` có `//go:embed all:web-next/dist` → **quên `go build` là giao diện không đổi**.

## 3. Ràng buộc quan trọng

| Ràng buộc | Chi tiết |
|---|---|
| **Server đích** | Oracle A1 ARM64, Ubuntu 24.04, **4 vCPU / 24 GB RAM / 194 GB** |
| **Hiệu năng** | KHÔNG được để tốn CPU/RAM quá mức. Render nên làm phía client. |
| **Deploy** | Docker (`image: drive:v6`, container `drive`, bind `./data:/app/data`), **KHÔNG systemd** |
| **Chưa deploy** | User yêu cầu **tập trung hoàn thiện local trước**, chưa update server |
| **SSH** | `ssh ubuntu@hamhamdodo272` — user yêu cầu **exit, không dùng** cho tới khi được bảo |
| **Ngôn ngữ** | Trả lời bằng **tiếng Việt** |
| **UI** | Google Drive style: xanh Google `#1a73e8`, sidebar trắng, không card phải, FAB |

## 4. Đã hoàn thành (đừng làm lại)

### Backend / dữ liệu
- Migration v1→v2: schema giống hệt, chỉ swap binary. `master.key` bắt buộc.
- `scripts/upgrade-inplace.sh` — tự rollback khi v2 chết (5 trigger + `trap` INT/TERM/HUP).
- `scripts/upgrade-v1-to-v2.sh` — có backup.
- Fix overwrite upload (park/restore) + test `tgclient/overwrite_safety_test.go`.
- Fix `filepath`→`path` cho đường dẫn DB (7 chỗ).
- WebDAV, S3 API, Upload API: đã fix và QA (6/6, 8/8, 5/5).
- Bot pool: `parseBotTokenList()` + list/delete trong UI (token che `••••XXXX`).

### Frontend — UI Google Drive (Mức 2)
- Bảng màu `style.css`: indigo → **Google blue** (`#4285f4` / `#1a73e8`).
- `PageHero.vue` viết lại **phẳng** (bỏ gradient) → 7 trang đổi cùng lúc.
- `AppSidebar.vue` → sidebar trắng.
- `FilesView.vue` → bỏ panel phải, thêm FAB, header phẳng.
- 18 file `.vue`: `indigo/violet/fuchsia` → `primary`.
- Mobile: input `font-size:16px` (chống zoom iOS) + viewport `maximum-scale=1`.

### Bug đã sửa phiên này
1. **Spinner xoay mãi trên mobile** → do `phase` giữ `"telegram_upload"` khi status `done`. Fix ở `tgclient/uploader.go` (terminal state gán `phase = status`).
2. **Task "ma" hiện processing sau reload** → `GetActiveTasks()` trả cả task `done` (giữ RAM 1 giờ). Fix: bỏ qua task terminal.
3. **FAB bị panel upload che** → chuyển sang **phương án A**: panel thành bottom sheet full-width, FAB **ẩn** khi panel mở, nút "+" nằm trong panel.
4. **Tràn ngang** ở `/shared` và `/users` (grid cột pixel cố định) → mobile dùng card dọc, desktop giữ grid.
5. **Tràn ở Settings** (`ConnectionInfo` `<code>` thiếu `min-w-0`, grid thiếu `grid-cols-1`) → đã fix.
6. `TrashView` nút hover-only không bấm được trên mobile → thêm `max-lg:opacity-100`.
7. Xoá `web-next/b.log` khỏi git, thêm `*.log` vào `.gitignore`.

### Test đã có (dùng lại được)
- `.run/ui/sweep.mjs` — **quan trọng nhất**: quét 7 kích thước × 7 trang × 9 tab settings, phát hiện tràn ngang. Kết quả cuối: **105 kiểm tra, 0 lỗi**.
- `.run/ui/after.mjs` — kiểm tra FAB/panel trên 5 thiết bị.
- `.run/ui/audit.mjs`, `mobaudit.mjs`, `apicheck.mjs`, `sec.mjs`.

## 5. ĐÃ XONG — Office/PDF viewer

### Kết quả

| Định dạng | Trạng thái |
|---|---|
| DOCX | OK (bảng có viền nếu file có `Table Grid`) |
| XLSX | OK |
| PPTX | OK |
| **PDF** | **OK** — canvas 892x1262, render đúng |
| `.doc/.xls/.ppt` (OLE2 cũ) | Báo rõ "định dạng cũ" + nút tải về (không crash) |

### 2 bug thật đã sửa

**1. `OfficeViewer.vue` thiếu CSS**
v1 có `import '@vue-office/docx/lib/v3/index.css'`, v2 không có → bảng/layout sai.
Đã thêm cả docx + excel CSS.

**2. `PdfViewer.vue` không render (canvas 300x150 trắng)**
Nguyên nhân **không phải worker** (worker vẫn load 200). Là **race với DOM**:
`<canvas>` nằm trong `<template v-else>` nên chỉ tồn tại khi `loading === false`,
nhưng `renderPage()` chạy lúc `loading` còn `true` → `canvasRef.value === null`
→ return sớm, không vẽ gì.

Fix: set `loading.value = false` → `await nextTick()` → `renderPage()`.
Áp dụng tương tự cho `prevPage()` / `nextPage()`.

Ngoài ra:
- Bỏ `catch {}` rỗng → `console.error` để lỗi không bị nuốt.
- Worker đổi sang `import('pdfjs-dist/build/pdf.worker.min.mjs?url')` (Vite đóng gói đúng).

### Ghi chú khi test
File `.run/fmt/test.docx` tạo bằng `python-docx` **không có** `tblBorders` → bảng
trống viền là **đúng như Word**. Dùng `.run/fmt/test-border.docx` (style `Table Grid`)
để test viền: kết quả **9/9 ô có viền**.

### Ràng buộc tài nguyên (4 vCPU / 24 GB)
Toàn bộ render làm **phía client**. Không thêm LibreOffice hay convert server-side.

## 5b. ĐÃ XONG — Test luồng hoạt động toàn diện

**Tổng: 203 kiểm tra, 0 FAIL** trên 13 luồng + 105 kiểm tra responsive.

> **Số liệu cập nhật sau mục 5h/5i:** `flow10` tăng từ **16 → 34** kiểm tra (đã phủ nhánh
> ytdlp BẬT và torrent BẬT). Tổng 13 luồng hiện là **221 kiểm tra**. Bảng dưới đây giữ
> số gốc của phiên 5b; dòng luồng 10 lấy số mới nhất.

| Luồng | Kết quả | Script |
|---|---|---|
| 1. Đăng nhập / đăng xuất / CSRF | **9/9** | `.run/ui/flow1.mjs` |
| 2. Folder: tạo/đổi tên/xoá/trùng tên | **15/15** | `.run/ui/flow2.mjs` |
| 3. Upload (1/nhiều/trùng tên/tải lại) | **12/12** | `.run/ui/flow3.mjs` |
| 4. Trash / khôi phục / xoá vĩnh viễn | **12/12** | `.run/ui/flow4.mjs` |
| 5. Share link (công khai/mật khẩu/thu hồi) | **17/17** | `.run/ui/flow5.mjs` |
| 6. Settings 9 tab | **30/30** | `.run/ui/flow6.mjs` |
| 7. Users (tạo/xoá/quyền) | **13/13** | `.run/ui/flow7.mjs` |
| 8. Backup | **9/9** | `.run/ui/flow8.mjs` |
| 9. Remote upload URL + SSRF | **16/16** | `.run/ui/flow9.mjs` |
| 10. Torrent / yt-dlp | **34/34** (mục 5i) | `.run/ui/flow10.mjs` |
| 11. Media player + phụ đề + ảnh | **16/16** | `.run/ui/flow11.mjs` |
| 12. Google Drive import | **24/24** | `.run/ui/flow12.mjs` |
| 13. Tìm kiếm / list-grid / sắp xếp / kéo-thả | **14/14** | `.run/ui/flow13.mjs` |
| Responsive sweep (7 thiết bị × 7 trang × 9 tab) | **105, 0 lỗi** | `.run/ui/sweep.mjs` |

Ngoài ra: `go vet ./...` sạch, `go test ./...` pass toàn bộ.

### Kiến thức API rút ra khi test (quan trọng)

- Logout ở **`/logout`**, KHÔNG phải `/api/logout`.
- Rename: **`PUT /api/files/:id/rename`** với form field **`new_name`**.
- Tạo folder: `POST /api/folders` với `path` + `name`.
- CSRF: đọc cookie `csrf_token` rồi **`decodeURIComponent`**, gửi qua header `X-CSRF-Token`.
- Helper test `api()` phải truyền `method/headers/body` tường minh — spread `...o` sau
  `headers` sẽ **ghi đè mất header CSRF** (đây là lỗi của script test, không phải app).
- **Backup KHÔNG có endpoint tải qua HTTP** — bundle gửi lên Telegram. `GET
  /api/settings/backup/download` trả 404 là đúng.
- Backup chạy bất đồng bộ: `POST /api/settings/backup` trả 200 ngay, sau đó `is_running`
  = true cho tới khi xong (vài giây, ~5.6 MB). Test phải poll tới khi `is_running=false`
  rồi mới đọc `status`/`last_time`.
- **Login input KHÔNG có `name` attribute** → dùng `input[type="text"]` và
  `input[type="password"]`, đừng dùng `input[name="username"]`.
- **User mới đăng nhập lần đầu bị buộc đổi mật khẩu** (màn "First-time Password
  Change"). Vẫn tính là đăng nhập thành công — đừng coi là lỗi.
- **`DELETE /api/users/admin` trả 200 nhưng không xoá tài khoản admin** (admin nằm
  trong bảng `settings`, không nằm trong `child_accounts`). Nó chỉ đổi tên folder và
  **huỷ session hiện tại** → phải đăng nhập lại.
- Bảng user là **`child_accounts`**, không phải `users`.
- Routes: `GET/POST /api/users`, `DELETE /api/users/:username`,
  `POST /api/users/:username/reset-pass`.
- Settings API: **`GET /api/settings/admin`** (không phải `/api/admin/settings`),
  `GET /api/settings/user`, `POST /api/settings/password`, `/settings/webdav`,
  `/settings/s3`, `/settings/upload-api`, `/settings/bot-pool`.
- 9 tab settings: account, telegram, webdav, s3, upload-api, gdrive, bot-pool, backup, passkeys.
- **Download qua share là tải file thật** → `page.goto()` ném "Download is starting".
  Dùng `fetch()` trong `evaluate` để kiểm tra, không dùng `goto`.
- Context Playwright mới là `about:blank` → **`fetch` với URL tương đối sẽ lỗi parse**.
  Phải `goto` một trang của app trước để có origin.
- Share token mất hiệu lực ngay sau `DELETE /api/files/:id/share` → trả 404.
- **Upload trùng tên: có `ConflictDialog`** ("Overwrite all / Skip all / Overwrite / Skip
  / Cancel / Start upload"). Không phải bug. Test phải bấm nút rồi bấm "Start upload"
  thì upload mới chạy tiếp, nếu không sẽ treo ở trạng thái chờ.
- Upload nhiều file: `input[type=file]` nhận mảng path, panel xử lý song song OK.
- **Trùng tên folder/file: KHÔNG báo lỗi** — `GetUniqueFilename()` tự tạo bản sao
  `ten (1)`. Đây là hành vi đúng (giống Google Drive), đừng "sửa".

## 5c. ĐÃ XONG — Thanh tiêu đề các mục (PageHero)

**Vấn đề**: header quá nhợt nhạt — icon xám, tiêu đề `font-normal` màu `slate-800`,
phụ đề xám, không có điểm nhấn nào → khó phân biệt đang ở mục nào.

**Đã làm**:
- `PageHero.vue` viết lại: **ô icon vuông bo góc có màu riêng theo `tone`**
  (nền nhạt + viền + icon màu), tiêu đề `font-semibold` màu `slate-900`/trắng.
- Bảng tra cứu **`TONE_CLASSES`** tĩnh cho 7 tông
  (indigo/violet/emerald/amber/rose/sky/slate). Dùng object map thay vì nội suy
  chuỗi để Tailwind **không purge mất class**.
- Thêm `eyebrow` cũng ăn màu theo tone.
- `FilesView.vue` là trang **không dùng** PageHero → đã sửa header riêng của nó cho
  đồng bộ: thêm ô icon `FolderOpen` màu primary + tiêu đề `font-semibold`.
- Vẫn phẳng, không gradient, không đổ bóng — giữ tinh thần Material/Drive.
- Giữ nguyên props + slot → 7 trang đang dùng **không phải sửa gì**.

**Phân biệt màu từng mục**:

| Trang | Tone | Icon |
|---|---|---|
| My Files | indigo (primary) | FolderOpen |
| Shared Links | violet | — |
| Trash | amber | Trash2 |
| Members | emerald | — |
| Settings | slate | — |
| Media Player | rose | Play |
| Remote Upload | sky | — |

**Đã kiểm chứng**:
- 7/7 trang: `font-weight 600`, icon box có nền màu (36–40px).
- Dark mode: chữ trắng, nền icon `tone/15`.
- Responsive sweep: **105 kiểm tra, 0 lỗi** (không tràn ngang ở 320px).


## 5d. ĐÃ XONG — Khung ngoài (sidebar + topbar)

**Vấn đề** (user chỉ ra): mới tô màu phần *bên trong* trang, còn **thanh khung
ngoài vẫn trắng trơn**.

**Đã làm**:
- `AppTopbar.vue`: thêm **vạch gradient 2px** chạy ngang đỉnh topbar
  (`primary-500 → primary-400 → sky-400`). `absolute inset-x-0 top-0`,
  `pointer-events-none`, `aria-hidden`.
- `AppSidebar.vue`:
  - Nền đổi `bg-white` → **`bg-slate-50/60`** (hơi ngả xanh, không trắng trơn).
  - Thêm **`border-r border-slate-200/80`**.
  - Thêm **vạch gradient dọc 2px** ở mép phải (`primary-400/70 → sky-400/40 → trong suốt`),
    nối liền với vạch ngang của topbar thành một khung liền mạch.
    Chỉ hiện từ `lg:` trở lên (mobile sidebar là drawer, không cần).

**Đã kiểm chứng**:
- Desktop: vạch gradient hiện đúng cả hai phía, sidebar nền `oklab(0.984 ... / 0.6)`.
- Dark mode: vạch đổi sang `primary-300/sky-300`, sidebar nền navy, chữ trắng đọc tốt.
- Responsive sweep: **105 kiểm tra, 0 lỗi**.

**Lưu ý kỹ thuật**: vạch trang trí dùng `pointer-events-none` + `aria-hidden` để
không chặn click và không bị screen reader đọc. Sidebar `border` thay vì `ring`
để không làm thay đổi kích thước hộp (tránh lệch layout 1px).


## 5e. ĐÃ XONG — Test Remote / Torrent / yt-dlp (luồng 10)

**Kết quả: 16/16 PASS** — `.run/ui/flow10.mjs`

| Hạng mục | Kết quả |
|---|---|
| SSRF (127.0.0.1, localhost, 192.168.x, 169.254.169.254) | chặn 403 ✔ |
| URL thật (GitHub raw) | tải và lưu đúng ✔ |
| yt-dlp/ffmpeg tắt | từ chối 503, báo rõ lý do ✔ |
| URL rác / thiếu tham số | 400 ✔ |
| Torrent magnet rác | 400/503, không 500 ✔ |
| Cookie status | không lộ nội dung cookie ✔ |
| Giao diện /remote | không tràn ngang, có tab URL Upload ✔ |
| Task rác / file rác | 0 ✔ |

### BUG THẬT ĐÃ SỬA — `handlePostYTDLPDownload` không kiểm tra cấu hình

Trước đây `handleGetYTDLPStatus` báo `enabled:false` (chưa cài yt-dlp/ffmpeg), nhưng
`POST /api/ytdlp/download` **vẫn trả 200 `{"status":"started"}`** rồi để goroutine chết
ngầm → UI hiện task quay mãi mà không có thông báo nào. Chính là loại lỗi "spinner
không dừng" đã gặp ở upload.

**Fix** (`api/handlers_ytdlp.go`): thêm kiểm tra đầu hàm, cùng điều kiện với
`handleGetYTDLPStatus`:

```go
ytdlpEnabled := h.cfg.YTDLPPath != "disabled" && h.cfg.YTDLPPath != "disable"
ffmpegEnabled := h.cfg.FFMPEGPath != "disabled" && h.cfg.FFMPEGPath != "disable"
if !ytdlpEnabled || !ffmpegEnabled {
    c.JSON(http.StatusServiceUnavailable, gin.H{
        "error": "ytdlp_disabled", "message": "...",
        "ytdlp": ytdlpEnabled, "ffmpeg": ffmpegEnabled,
    })
    return
}
```

`YtdlpTab.vue` đã có sẵn cảnh báo `v-if="!ytdlpEnabled"` nên UI không cần sửa.

#### ✅ ĐÃ GIẢI QUYẾT — xem mục 5h (đã cài và test tải video YouTube thật)
### Chưa test được
- **Torrent thật**: tính năng đang tắt, chỉ test được phần từ chối.
- Cần kiểm tra image Docker trên Oracle có sẵn `yt-dlp` + `ffmpeg` không (chưa deploy).


## 5f. ĐÃ XONG — Media (11), GDrive import (12)

### Luồng 11 — Media player + phụ đề: **16/16 PASS** (`.run/ui/flow11.mjs`)

| Hạng mục | Kết quả |
|---|---|
| Trang /media liệt kê video | ✔ |
| Stream video Range request | 206 + `Content-Range` + đúng 1024 byte ✔ |
| Tải phụ đề `.srt` | ✔ (nội dung SRT hợp lệ) |
| Mở video → ArtPlayer | ✔ `<video>` + `.art-video-player` + src đúng |
| Thanh điều khiển | ✔ (9 nút, **chỉ hiện sau khi hover**) |
| Mở ảnh → modal + ảnh lớn | ✔ |

**Không phải bug** (dễ tưởng nhầm khi test):
- ArtPlayer gắn class **`art-hide-cursor`** khi không hover → thanh điều khiển ẩn.
  Phải `mouse.move()` vào player rồi mới đếm `.art-control`.
- Ảnh không nằm ở 25 dòng đầu `/files` (bị phân trang) → phải **tìm kiếm** trước.

### Luồng 12 — Google Drive import: **23/23 PASS** (`.run/ui/flow12.mjs`)

#### BUG THẬT ĐÃ SỬA — `parseGDriveFolderID` nhận chuỗi rác làm folder ID

```go
// CŨ: bất kỳ chuỗi [a-zA-Z0-9_-] dài >= 10 đều được coi là ID
if regexp.MustCompile(`^[a-zA-Z0-9_-]{10,}$`).MatchString(input) { return input }
```

`"khong-phai-url"` (14 ký tự) → trả về chính nó → `handlePostGDriveImport` tạo task
rồi goroutine **chết ngầm**. Người dùng thấy task quay mãi, không có lỗi.

**Fix** (`api/handlers_gdrive.go`):
```go
// Chỉ nhận ID thuần khi KHÔNG trông giống URL
if strings.ContainsAny(input, ":/ ?#&=") { return "" }
// ID thật dài ~33-44 ký tự; đòi tối thiểu 20 để loại rác ngắn
if regexp.MustCompile(`^[a-zA-Z0-9_-]{20,}$`).MatchString(input) { return input }
return ""
```

Kèm test Go khoá hành vi: **`api/gdrive_folderid_test.go`** (2 test, PASS).

#### Đã kiểm chứng thêm
- `gdrive/status` **không lộ** API key (`AIza...`) hay refresh token (`1//...`).
- Thiếu `folder_url`, URL không phải Drive, ID không tồn tại → đều lỗi mềm (không 500).
- `conflict_mode` rename/overwrite/skip đều chấp nhận.
- Tab Google Drive + mục GDrive ở /remote render đúng, không tràn ngang.

#### Chưa test được
GDrive **đã cấu hình** (OAuth connected) nhưng không import thật vì cần chọn folder
trên Drive thật của user.


## 5g. ĐÃ XONG — Tìm kiếm / list-grid / sắp xếp / kéo-thả (luồng 13)

**14/14 PASS** — `.run/ui/flow13.mjs`

- Tìm kiếm lọc đúng, **không phân biệt hoa/thường**, tìm theo đuôi file (`.mp4`).
- Không có kết quả → 0 dòng + thông báo `no_results` (i18n: "No results found for").
- Xoá từ khoá → danh sách trở lại đầy đủ.
- Nút **List View / Grid View** đổi bố cục được.
- Bấm tiêu đề cột **NAME** → sắp xếp lại.
- Kéo file vào trang → hiện overlay hướng dẫn.

**Không phải bug**: không có tab lọc theo loại file (Images/Videos/Documents) —
**v1 cũng không có**, v2 giữ nguyên tính năng, không tự thêm.

## 5h. ĐÃ XONG — Cài yt-dlp + ffmpeg, test tải video YouTube thật

**Kết quả: `flow10.mjs` 22/22 PASS, 0 fail** (trước đây chỉ 16 test và không phủ được nhánh ytdlp BẬT).

### Cài đặt (máy dev Windows)

| Binary | Đường dẫn | Ghi chú |
|---|---|---|
| `yt-dlp` | `.run/bin/yt-dlp.exe` (v2026.10.26) | tải từ GitHub releases |
| `ffmpeg` | `.../Gyan.FFmpeg_.../bin/ffmpeg` (9.0.2) | đã có sẵn qua winget |

Khởi động server **phải set env** vì `YTDLP_PATH` mặc định là `disabled`
(`config/config.go`):

```bash
FF=$(which ffmpeg)
DATABASE_PATH=".run/data/database.db" THUMBS_DIR=".run/data/thumbs" TEMP_DIR=".run/data/temp" \
  YTDLP_PATH="$(pwd)/.run/bin/yt-dlp.exe" FFMPEG_PATH="$FF" \
  nohup ./telecloud-fresh.exe > .run/server-2.log 2>&1 &
```

Kiểm tra: bảng khởi động hiện `YouTube-DLP Support │ Enabled`,
`GET /api/ytdlp/status` → `{"enabled":true}`.

### Đã kiểm chứng luồng tải thật

Video test: `Me at the zoo` (19s, `format_id=18` — 360p, **không cần merge ffmpeg**).

| Bước | Kết quả |
|---|---|
| `POST /api/ytdlp/formats` | 200 — metadata + `formats[]` thật từ YouTube (title, duration, thumbnail) |
| `POST /api/ytdlp/download` | 200 `{"status":"started","task_id":"ytdlp_..."}` |
| Task tracking | `downloading`/`remote_download` → xong; task terminal bị lọc khỏi `/api/tasks` (**đúng**, không phải bug) |
| File trong DB | `Me at the zoo.webm`, 474 478 byte, `mime_type video/webm`, có `thumb_path` + `message_id` |
| Thumbnail | `GET /api/files/:id/thumb` → 200 `image/jpeg` |
| Stream | `GET /api/files/:id/stream` + `Range` → **206**, `Content-Range: bytes 0-1023/474478`, đúng 1024 byte |
| Dữ liệu | magic byte `1a 45 df a3` = container Matroska/WebM → file thật, không hỏng |
| UI `/files` | file hiện trong danh sách, không tràn ngang |

### Bẫy rút ra

- `POST /api/ytdlp/download` **cần cả 2 binary**; thiếu một cái là 503.
- Task `ytdlp_*` **biến mất khỏi `/api/tasks` khi xong** — giống upload. Script test phải
  chấp nhận điều này (break loop) thay vì chờ mãi hoặc coi là task mất.
- `format_id=18` là 360p progressive → tải nhanh, không phụ thuộc merge ffmpeg.
  Format DASH (137+140) mới cần ffmpeg merge.
- Script phụ đã dùng và có thể xoá: `probe_ytdlp.mjs`, `dl_ytdlp.mjs`, `vfy_ytdlp.mjs`,
  `clean_ytdlp.mjs`, `purge_ytdlp.mjs`, `purge2.mjs`.

## 5i. ĐÃ XONG — Bật torrent (aria2c) + 2 bug thật đã sửa

**Kết quả: `flow10.mjs` 34/34 PASS, 0 fail** (trước: 22). `sweep.mjs` 105/105, `go vet` + `go test` sạch.

### Cài đặt

| Binary | Đường dẫn | Ghi chú |
|---|---|---|
| `aria2c` | `.run/bin/aria2c.exe` (v1.37.0) | GitHub releases, win-64bit build |

Torrent dùng **aria2c**, không phải một thư viện Go. Khởi động phải set `TORRENT_PATH`
(mặc định `disabled`), giống `YTDLP_PATH`:

```bash
DATABASE_PATH=".run/data/database.db" THUMBS_DIR=".run/data/thumbs" TEMP_DIR=".run/data/temp" \
  YTDLP_PATH="$(pwd)/.run/bin/yt-dlp.exe" FFMPEG_PATH="$FF" \
  TORRENT_PATH="$(pwd)/.run/bin/aria2c.exe" \
  nohup ./telecloud-fresh.exe > .run/server-2.log 2>&1 &
```

### BUG 1 (thật) — magnet rác được nhận, tạo task rồi chết ngầm

`IsValidTorrentInput` chỉ kiểm tra `strings.HasPrefix(input, "magnet:")` là trả `true`.
Kết quả: `POST /api/torrent/add` với `magnet:?xt=urn:btih:KHONG-PHAI-HASH` → **200 `started`**
+ tạo task → aria2c từ chối ngay (`Unrecognized URI or unsupported protocol`) → task chết,
người dùng chỉ thấy spinner. **Đúng cùng loại lỗi đã gặp ở yt-dlp và GDrive.**

**Fix** (`tgclient/torrent.go`): đòi info-hash hợp lệ:
- 40 ký tự hex (`xt=urn:btih:<40hex>`), hoặc
- 32 ký tự base32 (`xt=urn:btih:<32base32>`), phân biệt hoa/thường.

**Fix** (`api/handlers_torrent.go`): trả kèm `message` tiếng Việt giải thích định dạng.

Test khoá: `tgclient/torrent_input_test.go` — 5 test (hợp lệ / rác / .torrent URL / tên / ưu tiên).

### BUG 2 (thật) — folder đích của torrent đặt tên bằng đường dẫn temp

aria2c in tên torrent theo 2 dạng:
```
FILE: [MEMORY][METADATA]Big+Buck+Bunny          <- tên thật
FILE: .run/tmpt/Big Buck Bunny/a.srt (2more)    <- đường dẫn + hậu tố
```
Code cũ giữ chuỗi **dài hơn** ⇒ luôn lấy đường dẫn. Kết quả thật đã gặp:
```
/ .run_data_temp_torrent_torrent_1794637040711915600_Big Buck Bunny_Big Buck Bunny.en.srt (2more)
```

**Fix**: 2 helper `cleanTorrentName()` + `preferTorrentName()` — bỏ tag `[MEMORY]/[METADATA]`,
bỏ hậu tố `(Nmore)`, bỏ `.torrent`, bỏ segment temp (`torrent_*`, `temp`, `.run`, `D:`),
đổi `+` thành space. Tên còn chứa `/` hoặc `\` **không bao giờ** được ưu tiên.

**Đã kiểm chứng sau fix**: folder = `/Big Buck Bunny`, chứa `Big Buck Bunny.mp4` (276 MB),
`Big Buck Bunny.en.srt`, `poster.jpg` — đúng như mong đợi.

### Đã kiểm chứng luồng torrent thật (Blender Big Buck Bunny, CC-BY)

| Bước | Kết quả |
|---|---|
| `POST /api/torrent/add` (magnet hợp lệ) | 200, `task_id` |
| Tải ngang hàng | 0 → 99% trong ~40s, 275 MB |
| Upload Telegram | ~11 phút, `message_id` được ghi |
| Folder đích | `/Big Buck Bunny`, chứa 3 file |
| Stream mp4 | **206**, `Content-Range: bytes 0-1023/276134947`, magic `66 74 79 70` (`ftyp`) |
| Temp | **dọn sạch** sau khi xong (0 thư mục `torrent_*`) |

### Bẫy test quan trọng

- **Field form là `input`**, KHÔNG phải `magnet`. Test cũ dùng `magnet=` nên luôn nhận 400
  `input_required` — kết quả “pass” giả, che mất bug 1 suốt nhiều phiên.
- **Folder đích chỉ được tạo SAU khi torrent tải xong**, trước khi upload Telegram xong.
- Upload torrent lớn rất chậm (~200–400 KB/s): 276 MB ≈ **11 phút**. Test phải chờ
  `phase != 'remote_download'` hoặc thấy `telegram_upload`, không chờ `done`.
- Kiểm tra “task kết”: so `progress` ở 2 thời điểm (>10s). Task đang upload thật thì tiến
  đô vẫn tăng — không phải kết.

## 5j. ĐÃ XONG — Kiểm tra chuyên sâu toàn bộ luồng (audit bảo mật + phân quyền)

**Kết quả: 13 luồng 221/221 pass, sweep 105/105, `go vet` + `go test` sạch.**
Phát hiện và sửa **1 bug SSRF thật**, thêm **24 test Go** (trước: 5 file test → nay 9).

### BUG THẬT ĐÃ SỬA — `handleGetProxyImage` là SSRF mở

`GET /api/proxy/image?url=...` nhận URL tuỳ ý và fetch bằng `&http.Client{}` trần.
Hào chắn duy nhất là **Content-Type** của response → bất kỳ host nội bộ nào trả `image/png`
đều được proxy trả về nguyên văn.

**Chứng minh** (dựng server nội bộ trả PNG ở `127.0.0.1:9111`):
```
Trước: GET /api/proxy/image?url=http://127.0.0.1:9111/logo.png
       -> 200  content-type: image/png  len=69  magic=89 50 4e 47   ← LỌT
Sau  : -> 403 (không body)
```

**Fix** (`api/handlers_ytdlp.go`): thêm `utils.IsPrivateIP(targetURL)` → 403, và đổi sang
`utils.SafeHTTPClient(15s)` (kiểm tra IP ở tầng dial, chống DNS rebinding).

### BUG THẬT ĐÃ SỬA — dải CGNAT không bị chặn

`utils.IsUnsafeIP` chỉ dựa vào `net.IP.IsPrivate()` (RFC1918 + RFC4193). Dải
**RFC6598 `100.64.0.0/10`** (Tailscale, ZeroTier, CGNAT nhà mạng) **lọt qua**:
```
IsUnsafeIP(100.95.223.70) = false   ← chính là IP Tailscale của máy dev!
```
Nghĩa là URL `http://100.95.223.70:8091/...` truy cập được chính app và mọi máy
khác trong tailnet. **Fix**: thêm `cgnatNet = 100.64.0.0/10` vào `IsUnsafeIP`.

### Test Go mới (24 test)

| File | Test | Nội dung |
|---|---|---|
| `utils/url_test.go` | 10 | `IsUnsafeIP` (mọi dải nội bộ + ranh giới), `IsPrivateIP`, fail-closed khi URL hỏng, `SafeDialContext`, `SafeHTTPClient` (loopback thật + redirect tới metadata), giới hạn redirect, `IsSocialMediaURL` chống domain giả |
| `api/proxy_ssrf_test.go` | 3 | Proxy image phải từ chối loopback/localhost/metadata/CGNAT; server loopback không truy cập được qua `SafeHTTPClient` |

### Đã kiểm tra và KHÔNG thấy lỗi (giữ nguyên, đừng "sửa")

- **Phân quyền giữa user** — 16/16 pass: user không thấy, không xoá/rename/thumb/stream/
download/permanent-delete được file của admin (đều **404**, không 500, không lộ tồn tại).
Tự tạo user → **403**. Đọc `/api/settings/admin` → 403.
  - **Lưu ý khi test**: user mới **bị buộc đổi mật khẩu** → mọi API trả **403
    `force_password_change`**. Phải `POST /api/settings/password` trước rồi mới audit.
- **Path traversal** — 10 dạng tấn công (`..`, `a/b`, `a\\b`, `....//`, NUL, newline, tab,
fullwidth `／`, rỗng, quá dài) đều bị `validateEntryName` chặn đúng mã lỗi.
- **WebDAV** — không auth/sai mật khẩu → 401 + `WWW-Authenticate`; đúng → **207** với body
  multistatus thật; 12 lần sai liên tiếp → **429** (rate limit theo IP, 900s);
  `PROPFIND /webdav/../../api/...` → 404.
- **XSS** — tên file `<img src=x onerror=...>` hiện dạng **text** trong SPA (Vue escape);
  template server-side (`share.html`, `share_login.html`, `share_folder.html`) dùng `{{ }}`
  và `x-text` (Alpine), không có `safe`/`template.HTML`.
- **Share password** — bcrypt, session cookie `HttpOnly`+`Secure`, HMAC-SHA256 cho direct
  token (so sánh `hmac.Equal` constant-time), direct link bị chặn khi có mật khẩu.
- **Chunk upload** — gửi 8 chunk **theo thứ tự ngược** vẫn ghép đúng (dùng `WriteAt`
  offset, không append); `filepath.Base` + kiểm tra `Rel` chặn thoát tempDir; file tạm
  được dọn khi không hoàn tất.
- **Đồng thời** — 10 request tạo folder cùng tên song song → 10 tên duy nhất, không mất dữ liệu.
- **CSRF** — POST thiếu `X-CSRF-Token` → 403.

### Bẫy khi audit

- **Rate limit WebDAV lưu trong RAM** — sau khi test brute force, mọi request từ IP đó
  trả 429 cho tới 900s. Test tiếp phải **khởi động lại server** cho sạch state.
- `GET /webdav/` (có auth đúng) trả **405**, không phải 207 — WebDAV không cho GET thư mục
  gốc. Dùng `PROPFIND` để kiểm tra.
- Route là `/api/proxy/image`, **không phải** `/api/ytdlp/proxy-image`.
- Xoá user → app **rename folder thành `deleted_<user>_<timestamp>`** (không xoá ngay),
  nên DB lại tăng số file active. Nhớ dọn sau khi test user.

## 5k. ĐÃ XONG — Sửa 2 user có `password_hash` rác

**Vấn đề**: cả `bob` và `testuser-voi-ten-cuc-ky-dai-...` đều có `password_hash = 'x'`
(không phải bcrypt) → **không thể đăng nhập**. Dữ liệu rác từ test cũ.

**Cách sửa** — dùng endpoint có sẵn `POST /api/users/:username/reset-pass` (admin):
- bcrypt sinh hash mới, `force_password_change = 1`, xoá session cũ.
- **Giữ nguyên `api_key`** (`k-bob`, `k-testuser-...`) — đây là lý do chọn reset thay vì xoá user.

**Mật khẩu tạm (đã đổi trong lúc test rồi trả lại, xác nhận còn hiệu lực):**

| User | Mật khẩu tạm |
|---|---|
| `bob` | `2IhuxiUCkIT9jjwp` |
| `testuser-voi-ten-cuc-ky-dai-...` | `TZNDS1uUXRFN2eTO` |

**Đã kiểm chứng** (8/8 + 2/2):
- Cả 2 đăng nhập được, `/api/settings/user` → **200** và trả đúng username.
- Đổi mật khẩu được (200), sau đó API trả 200.
- Sai mật khẩu bị từ chối.
- `api_key` vẫn nguyên; `upload-api` vẫn từ chối **403** khi `api_enabled = 0`.

**Lưu ý**: `force_password_change` **đang là 0** sau test (đã đổi pass qua lại hai lần).
Nếu muốn user tự đổi lần đầu, dùng lại `reset-pass` hoặc set cờ.

## 5l. ĐÃ XONG — Gom binary vào `./.run/bin` + sửa bug thiếu `--ffmpeg-location`

**Yêu cầu**: chuyển mọi thứ đã cài về trong thư mục dự án.

**Đã làm**: chép `ffmpeg.exe` + `ffprobe.exe` (9.0.2) từ winget vào `.run/bin/`.
**Không** chép `ffplay.exe` (229 MB, chỉ để xem video tay — yt-dlp không dùng).
MD5 khớp bản gốc từng byte.

| File | Kích thước | Nguồn |
|---|---|---|
| `.run/bin/yt-dlp.exe` | 23 MB | đã có từ trước |
| `.run/bin/aria2c.exe` | 5.6 MB | đã có từ trước |
| `.run/bin/ffmpeg.exe` | 228 MB | winget → chép vào |
| `.run/bin/ffprobe.exe` | 228 MB | winget → chép vào |

Tổng `.run/bin` = **463 MB**. `.run/` bị `.gitignore` (dòng 65) nên **không commit** — máy
khác/Docker phải tự cài hoặc mount.

### BUG THẬT ĐÃ SỬA — yt-dlp không được báo chỗ có ffmpeg

`tgclient/ytdlp.go` dựng args cho yt-dlp **không hề truyền `--ffmpeg-location`**.
yt-dlp tự dò ffmpeg trong `PATH`; nếu không thấy thì chết với `ERROR: ffmpeg not found`
— mà **log của ta không nói gì**, tác vụ chỉ treo rồi lỗi mơ hồ.

Trên máy dev Windows lỗi này **bị che** vì yt-dlp còn dò thư mục cạnh file exe và registry.
Trong **Docker Linux thì sẽ hỏng thật** nếu ffmpeg không nằm trong PATH.

**Fix**: thêm `ffmpegLocation(cfg.FFMPEGPath)` → `--ffmpeg-location <dir>`.
Hàm tách riêng để test được, 10 test trong `tgclient/ffmpeg_location_test.go`.

```
Trước: yt-dlp ... -o <temp> -f 18 <url>
Sau  : yt-dlp ... --ffmpeg-location /app/.run/bin -o <temp> -f 18 <url>
```

### Đã kiểm chứng

- `ffmpeg -version` / `ffprobe -version` từ `.run/bin` → đều OK.
- MD5 trùng bản winget: `b737ac3e…` (ffmpeg), `0f713e7d…` (ffprobe).
- Server chạy với `FFMPEG_PATH=$(pwd)/.run/bin/ffmpeg.exe` → 3 dòng **Enabled**.
- Tải YouTube thật (`Me at the zoo`, format 18) → `done`, file 629 172 B,
  stream **200** `video/mp4`, magic `00 00 00 18 66 74 79 70 6d 70 34 32` (`ftypmp42`) —
  chứng tỏ ffmpeg đã **merge** đúng.
- `go vet` + `go test` sạch; `flow10` **34/34**.

### Bẫy khi kiểm tra ffmpeg

- yt-dlp trên Windows **không** chỉ dò `PATH`: nó còn tìm thư mục chứa exe và registry.
  Muốn chứng minh `--ffmpeg-location` có tác dụng phải xem dòng `[debug] exe versions:`.
- Đặt `PATH=""` hoàn toàn làm yt-dlp **không chạy được** — dùng
  `PATH="/c/Windows/system32"` thay vì rỗng.

## 5m. ĐÃ XONG — Sửa Dockerfile (build web-next) + thêm `.dockerignore`

### BUG THẬT ĐÃ SỬA — Dockerfile build sai frontend

Dockerfile cũ chạy `bash build-frontend.sh` trong **`web/`** (frontend v1), nhưng
`main.go` embed **`web-next/dist`** qua `go:embed`:

```go
//go:embed all:web-next/dist      <- frontend v2, thu duoc embed
//go:embed all:web/templates all:web/static   <- v1, chi con template share
```

`web-next/dist` bị `web-next/.gitignore` loại, nên trong build context nó **không có**.
Kết quả: `docker build` **hỏng ở bước go build** (hoặc image có UI rỗng nếu dist
vô tình còn sót trên máy build). Image trên server vì thế không bao giờ khớp với
bản chạy local.

**Fix — tách thành 3 stage:**

| Stage | Base | Việc |
|---|---|---|
| `web` | `node:22-alpine` | `npm ci` → `npm run build` (có `vue-tsc --noEmit`, type sai là fail image) |
| `builder` | `golang:1.26-bookworm` | `rm -rf web-next/dist` rồi `COPY --from=web /src/dist` → `go build` |
| runtime | `alpine:3.21` | ffmpeg + yt-dlp (verify SHA-256) + aria2 + nodejs |

Bỏ được luôn bước `git submodule update` (không cần nữa, và `.git/` bị loại khỏi context).

### `.dockerignore` mới

Trước đây **không có** → mỗi lần build đẩy cả `.run/` (463 MB binary) và
`node_modules` vào context. Nay loại: `.run/`, `web-next/dist`, `node_modules`,
`*.exe`, `.git/`, `docs/`.

**Cẩn thận**: KHÔNG được loại `web/templates` và `web/static` — `main.go` vẫn embed
chúng (template share, static v1). Đã kiểm tra `.dockerignore` không đụng tới.

### Đã kiểm chứng (không có Docker daemon trên máy này)

Docker Desktop **không khởi động được** trong phiên này (`wslservice` có nhưng không
có tiến trình Docker). Vì vậy từng stage được mô phỏng bằng đúng lệnh:

- Stage `web`: xoá `dist` rồi `npm run build` → tạo lại **75 asset**, 19.36s. → OK
- Stage `builder`: `go build` với dist mới → OK.
- **Chứng minh `go:embed` thật sự nhúng**: dời `web-next/dist` đi nơi khác, khởi động
  lại binary → `GET /` = **200**, `GET /v2/login` = **200**, UI vẫn render
  (sidebar + 7 mục nav). Nghĩa là binary không cần `dist` trên đĩa lúc chạy.
- `go vet` + `go test` sạch; `flow1` 9/9, `flow6` 30/30, `flow10` **34/34**.

### CHƯA kiểm chứng

`docker build` thật **chưa chạy được** (không có daemon). Cần chạy lại trên máy có
Docker Desktop hoặc trên server trước khi tin tưởng image.

## 5n. ĐÃ XONG — Sửa thao tác chọn file (PC + mobile), theo yêu cầu "khó dùng quá"

### So sánh v1 vs v2 (trước khi sửa)

| Thao tác | v1 | v2 (trước) |
|---|---|---|
| Chọn 1 file | tick **checkbox** | click hàng, chỉ đổi màu nền |
| Chọn nhiều | tick nhiều ô | **bắt buộc Ctrl+click** |
| Mở file | click **1 lần** | **double-click** |
| Bỏ chọn | bỏ tick | click vùng trống |
| Thấy đã chọn gì | checkbox + màu | chỉ màu |
| Chọn tất cả | không có | **không có** (hàm `selectAll()` có nhưng không nối UI) |

### BUG THẬT ĐÃ SỬA — `@click.stop` chặn click vào tên file

Trong `FileTable.vue`, icon và tên có `@click.stop="isTouch && openRow(file)"`.
Trên PC `isTouch` = false nên biểu thức **không mở file, nhưng `.stop` vẫn chặn bubble**
→ click vào tên/icon **không tới được handler chọn**. Người dùng chỉ click được vào
khoảng trống của hàng, đó là lý do "chọn file khó".

**Fix**: `onCellClick()` — chỉ `stopPropagation()` khi thật sự là touch và mở file.

### Đã thêm

- **Checkbox mọi dòng** (list) và mọi tile (grid), luôn hiện, không cần hover.
  Mobile: ô 20px trong vùng chạm 44px.
- **Nút "Chọn tất cả"** trên toolbar (8 ngôn ngữ đều có key `files.select_all`).
- **Click lần 2 = mở** (`useFileSelection.handleClick` trả `'open'`), giống Windows
  Explorer. Double-click vẫn hoạt động.
- Hàm `toggle()` tách riêng để tick nhiều ô không vô tình mở file.

### Đã kiểm chứng thực tế (Playwright, dữ liệu thật)

| Bộ | Kết quả |
|---|---|
| `sel_final.mjs` PC + mobile list | **14/14** |
| `sel_grid.mjs` PC + mobile grid | **8/8** |
| `sweep.mjs` (6 thiết bị) | **105, 0 lỗi** |
| 13 luồng | **221 pass, 0 fail** |

Chi tiết đã kiểm: checkbox tồn tại; tick 2 ô → "2 selected"; nút X bỏ chọn;
Select all chọn đủ số mục; click 1 chỉ chọn / click 2 mở (breadcrumb đổi + thấy
folder con); double-click vẫn mở; mobile tap checkbox **không** mở file;
không tràn ngang ở 390×844 (list và grid).

### Bẫy khi test

- **`navigateTo()` chỉ đổi `currentPath`, không đổi URL.** Muốn biết đã mở folder
  phải đọc **breadcrumb** hoặc đếm item, không kiểm tra `location.pathname`.
- Breadcrumb rỗng trên mobile → dùng `N items` / `N selected` để kiểm tra.
- `main div.group` khớp cả hàng list lẫn tile grid — dùng đúng selector con (`p` vs `span.text-sm.font-bold`).
- CSS selector `p.text-\[13px\]` **lỗi** trong Playwright (Tailwind có `[`), dùng `p` thay thế.

### `flow10` từng flaky — đã sửa test, không phải bug code

`flow10` chờ **60s** để thấy folder torrent, nhưng tải thật mất ~51–90s → lúc qua lúc
fail. Đã nâng lên **150s** và thoát sớm ngay khi thấy folder hoặc vào phase upload.
Nay chạy **2 lần liên tiếp đều 34/34**.

**Bẫy quan trọng**: `flow10` dựa vào `beforeIds` (file mới xuất hiện). Nếu chạy lại
khi folder `Big Buck Bunny` **còn sót từ lần trước**, nó không còn là "mới" → fail.
Phải dọn dữ liệu giữa các lần chạy.

## 5o. ĐÃ XONG — Chọn file theo đúng MÔ HÌNH GOOGLE DRIVE

User chốt: làm thao tác chọn/click/double-click **giống Google Drive**. Mục 5n để lại
một điểm sai: click vào hàng → tự tick checkbox, kể cả khi click vào **tên** định mở file.

### Bảng thao tác đã implement (đúng tài liệu Drive)

| Thao tác | Hành vi |
|---|---|
| Click **checkbox** | Chọn / bỏ chọn |
| Click **vùng hàng** (trừ tên/icon) | Chọn mục đó |
| Click **tên file** | **MỞ** ngay |
| Click **icon/thumbnail** | **MỞ** ngay |
| **Double-click** | **MỞ** (vẫn giữ) |
| **Ctrl/Cmd + click** | Thêm/bỏ một mục khỏi vùng chọn |
| **Shift + click** | Chọn dải từ mục neo tới mục này |
| **Ctrl + A** | Chọn tất cả mục đang hiển thị |
| **Esc** | Bỏ chọn tất cả |
| Click **vùng trống** trong khung | Bỏ chọn tất cả |
| Mobile **chạm tên** | Mở ngay (1 chạm) |
| Mobile **chạm checkbox** | Chọn, **không** mở |

Nguồn: [GNOME SelectionPattern — Google Drive (web)](https://wiki.gnome.org/Design/OS/SelectionPattern),
[phím tắt Drive](https://support.google.com/drive/answer/2563044),
[mở file trong Drive](https://support.google.com/drive/answer/2423485).

**Đã bỏ** hành vi "click lần 2 để mở" của mục 5n — Drive không có, và nó là thứ gây
khó chịu ("tôi mới click thôi mà sao đã chọn").

### BUG THẬT #15 — Shift+click chọn SAI mục

`useFileSelection` nhận `() => files.value` (thứ tự **gốc** từ API), nhưng `FileTable`
tự **sắp xếp** lại (`sortedFiles`) rồi mới render. Hai chỉ số lệch nhau nên
Shift+click chọn nhầm.

Đo được: click dòng 0 rồi Shift+click dòng 3 → chọn `[0, 3, 8]` thay vì `[0,1,2,3]`.

Sửa: `FileTable` phát emit `sorted` (danh sách **đã sắp xếp**), `FilesView` giữ trong
`displayedFiles` và dùng nó làm nguồn cho `useFileSelection`. Nay ra đúng `[0,1,2,3]`.

### Đã kiểm chứng thực tế (Playwright, server thật, dữ liệu thật)

| Bộ test | Kết quả |
|---|---|
| `drive_sel.mjs` — list view PC (14 kiểm tra) | **14/14** |
| `drive_grid.mjs` — grid view PC (5) | **5/5** |
| `drive_mobile.mjs` — iPhone 13 (5) | **5/5** |
| `sel_final.mjs` — PC + mobile list (13) | **13/13** |
| `sel_grid.mjs` — PC + mobile grid (7) | **7/7** |
| `sweep.mjs` — 6 thiết bị (105) | **105, 0 lỗi** |
| 13 luồng nghiệp vụ | **221/221** |
| `go vet` + `go test ./...` | sạch |

DB sau test: **155 active / 0 trash**.

### Bẫy khi test (đã vấp thật)

- Đường dẫn trang **KHÔNG phải** `/v2/files`. `/v2` chỉ dành cho `/v2/login` và
  `/v2/setup*`. Trang app là `/files`, `/shared`, `/trash`… Dùng `/v2/files` sẽ nhận
  `<div id="app"><!----></div>` — Vue mount nhưng **render rỗng**, rất dễ tưởng là bug.
- Query URL `/v2/files` bằng `curl` **không kèm** `Accept: text/html` trả **404 JSON**
  (SPA fallback chỉ trả HTML khi Accept có `text/html`). Đó là hành vi đúng, không phải bug.
- Muốn click "vùng trống" phải **quét `elementFromPoint`** để tìm điểm thật sự trống;
  toạ độ ước lượng dễ rơi vào `div.mt-1` của dòng cuối.
- So sánh "đã mở folder chưa" phải dựa vào **số item trên breadcrumb** (`N items`),
  không dựa vào số phần tử `div.group` (folder rỗng vẫn >0).

## 5p. ĐÃ XONG — `docker build` THẬT (lần đầu kiểm chứng được image)

Trước đây Docker daemon không khởi động được nên image **chưa từng chạy thử**. Nay đã
build và chạy thật trên Docker Desktop 29.5.2.

### Kết quả build

```
docker build -t drive:v8 .      → OK, 450 MB
docker compose up                → running, 3 công cụ "Enabled"
```

Đã xác nhận **bên trong image**:

| Kiểm tra | Kết quả |
|---|---|
| `yt-dlp --version` | 2026.10.26 |
| `ffmpeg -version` | 6.1.2 |
| `aria2c --version` | 1.37.0 |
| `node --version` | v22.23.5 (JS runtime cho yt-dlp) |
| UI nhúng trong binary | 25 tham chiếu `web-next/dist`, 7 asset |
| Bảng khởi động | FFmpeg / YouTube-DLP / Torrent = **Enabled** |
| Đăng nhập + danh sách file thật | 25 dòng, không lỗi JS |
| `/v2/setup`, `/v2/login`, asset JS/CSS | 200, không 404 |

### BUG THẬT #16 — `docker run` tối giản làm container CHẾT NGAY

Triệu chứng:

```
failed to connect to write database: unable to open database file (14)
exit=1
```

Nguyên nhân: image chạy bằng user `nonroot` (UID 65532), nhưng `/app` thuộc `root:root`
quyền 755. `DATABASE_PATH` mặc định là `database.db` (tương đối với `/app`) → không
tạo được file. Chỉ `/app/data` là ghi được.

`docker-compose.yml` **có** đặt `DATABASE_PATH=/app/data/database.db` nên đường deploy
qua compose không lộ lỗi này. Nhưng `docker run -p 8091:8091 drive:v8` (cách nhiều người
dùng, và cách README hay hướng dẫn) thì chết ngay.

Sửa trong `Dockerfile`:

```dockerfile
RUN mkdir -p /app/data/thumbs /app/data/temp && chown -R 65532:65532 /app/data
ENV DATABASE_PATH=/app/data/database.db
ENV THUMBS_DIR=/app/data/thumbs
ENV TEMP_DIR=/app/data/temp
```

Tạo sẵn `thumbs/` + `temp/` ở build time để **named volume rỗng** thừa hưởng đúng quyền.

Đã kiểm chứng 3 cách mount đều `running exit=0`, HTTP 200:

1. `docker run` **không** `-e`, không `-v`
2. named volume `-v drive-vol:/app/data`
3. bind mount thư mục host **rỗng**

### Lưu ý cho lần deploy

- `docker-compose.yml` vẫn ghi `image: drive:v6`. Nay image đúng là **`drive:v8`** —
  sửa lại trước khi deploy.
- Build mất ~3–4 phút (npm ci + vue-tsc + go build + apk). Các lần sau dùng cache.
- Nên build trên máy có ≥8 GB RAM cho container Docker; đã cấu hình 7.6 GB và vẫn OK.

## 5q. ĐÃ XONG — Tải nhiều mục: ZIP streaming + trạng thái "đang nén"

### Hành vi (giống Google Drive)

| Người dùng chọn | Kết quả |
|---|---|
| **1 file lẻ** | tải thẳng file, **không** nén |
| **1 folder** | tự nén ZIP (`<ten folder>.zip`) |
| **nhiều mục** (file + folder lẫn) | nén 1 ZIP (`download.zip`) |

Backend `POST /download/bulk` và `GET /download/folder/:id` đã nén **streaming**
(không ghi file tạm ra đĩa), giới hạn 500 mục mỗi lần.

### BUG THẬT #17 — client gom cả ZIP vào RAM

`FilesView.vue` cũ:

```js
return resp.blob()   // nap TOAN BO file ZIP vao RAM
```

Server streaming tốt nhưng client lại giữ hết trong RAM rồi mới lưu. Chọn vài GB file
là treo tab — trong khi chỉ cần để trình duyệt tải streaming.

Sửa: POST từ **`<form>` ẩn nhắm vào `<iframe>` ẩn**. Dùng iframe vì submit thẳng sẽ
điều hướng cả trang sang URL tải, DOM bị thay thế ngay → không kịp hiện trạng thái.

`handleDownloadBulk` nay nhận **cả hai** định dạng:

- `application/json` → `{"ids":[1,2,3]}` (code cũ vẫn chạy)
- `application/x-www-form-urlencoded` / `multipart` → `ids=1,2,3` (form POST)

### Thêm trạng thái khi nén

Nút Download đổi thành **"Zipping..."** + icon quay + `disabled` + `aria-busy="true"`,
tự tắt sau 5 s (form-submit không có sự kiện "xong" nên phải dùng mốc thời gian).
Key `files.zipping` đã thêm vào **8 locale**.

Trước khi sửa, 3 mục 2.9 MB mất **~25 s** mà nút không có phản hồi gì — người dùng dễ
tưởng nút hỏng và bấm lại, tạo thêm request nén.

### Đã kiểm chứng thực tế (`zip_b.mjs` — 14 kiểm tra)

| Kiểm tra | Kết quả |
|---|---|
| 3 mục → ZIP | `504b0304`, 2.77 MB ✅ |
| Nút hiện "Zipping..." + disabled + aria-busy | ✅ |
| Trạng thái tự tắt | ✅ |
| 1 folder qua UI → ZIP | `skill BĐS...zip`, 2.60 MB ✅ |
| `GET /download/folder/392` | 200, `application/zip` ✅ |
| **1 file lẻ → tải thẳng** (JPEG) | magic `ffd8ffe0`, **không** zip ✅ |
| Không lỗi JS | ✅ |

Hồi quy: `drive_sel.mjs` 14/14, `sweep.mjs` 105/105, flow1/4/9/13 xanh,
`go vet` + `go test` sạch, DB **155 active / 0 trash**.

### Bẫy khi test

- **DOCX/XLSX/PPTX cũng có magic `504b0304`** (bản thân chúng là file ZIP). Muốn kiểm
  "file lẻ không bị nén" phải chọn ảnh/video, không chọn file Office — nếu không sẽ
  tưởng nhầm là đã nén.
- Download của một dòng nằm trong menu **Actions** (hover mới hiện), nhãn là
  **"Download Folder (.zip)"** hoặc **"Download file"** — không phải nút "Download"
  trực tiếp trên dòng.
- Sau khi bấm, nhãn nút **đổi thành "Zipping..."**, nên `locator('button:has-text("Download")')`
  mất element. Phải giữ tham chiếu tới element (`window.__dl`) rồi đọc thuộc tính.

## 5r. ĐÃ XONG — Kiểm tra tải ZIP trên MOBILE (phát hiện 2 lỗi nút chọn)

Bạn yêu cầu test lại chức năng tải nhiều mục trên mobile. Test phát hiện **2 vấn đề
thật** trên nút thao tác hàng loạt (bulk action) khi ở màn hình hẹp.

### BUG THẬT #18 — nút hàng loạt quá nhỏ khi chạm trên điện thoại

Số đo trên iPhone 13 trước khi sửa:

| Nút | Kích thước | Vấn đề |
|---|---|---|
| Download | **38 × 26 px** | nhỏ hơn chuẩn chạm 44 px |
| Delete | **38 × 26 px** | như trên |
| Bỏ chọn (X) | **32 × 32 px** | như trên |
| Select all | **38 × 26 px** | như trên |

Nguyên nhân: các nút dùng `!py-1.5` + `!h-8` cố định cho desktop, không có biến thể
mobile. Trên điện thoại, vùng chạm 26 px cao rất dễ trượt sang nút bên cạnh — và
nút Delete nằm ngay cạnh nút Download.

Sửa trong `FileToolbar.vue`: thêm `min-h-11` (44 px) cho 3 nút và
`!h-11 !w-11 sm:!h-8 sm:!w-8` cho nút X. Desktop giữ nguyên (`sm:min-h-0`).

Nay đo lại: **38 × 44 px** — đạt chuẩn chạm.

### BUG THẬT #19 — nút chỉ có icon, không có nhãn cho trình đọc màn hình

`<span class="hidden sm:inline">` ẩn chữ trên mobile. Trước khi sửa, các nút có
`innerText` **rỗng** và không có `aria-label` → trình đọc màn hình chỉ đọc "button".

Sửa: thêm `:aria-label` + `:title` cho Download, Delete, Bỏ chọn, Select all.

### Đã kiểm chứng thực tế trên mobile

`zip_mobile.mjs` — iPhone 13, **10/10**:

| Kiểm tra | Kết quả |
|---|---|
| Không tràn ngang | `ov=0` |
| Có checkbox | 25 ô |
| Chạm 3 ô → "3 selected" | ✅ |
| Nút Download tồn tại + `aria-label="Download"` | 38 × 44 |
| Nút đủ cao để chạm (≥32 px) | ✅ 44 px |
| Hiện trạng thái "Zipping..." + disabled + aria-busy | ✅ |
| Nút bị khoá khi đang nén | ✅ |
| 3 mục → ZIP thật | magic `504b0304`, **2.77 MB**, **21.1 s** |
| Không tràn ngang khi đang nén | `ov=0` |
| Không lỗi JS | ✅ |

`zip_mobile2.mjs` — đa thiết bị:

| Thiết bị | Chọn 2 | Kích thước nút | Nhận ZIP | Tràn ngang |
|---|---|---|---|---|
| iPhone SE (375×667) | ✅ | 38 × 44 | ✅ 2.73 MB | `ov=0` |
| Pixel 5 (393×851) | ✅ | 38 × 44 | ✅ 2.73 MB | `ov=0` |
| iPad mini (1280×720) | ✅ | 104 × 28 | ✅ 2.73 MB | `ov=0` |

**iPad mini 28 px là ĐÚNG, không phải lỗi**: `devices['iPad mini']` cho viewport
**1280×720** → rơi vào nhánh `sm:` (desktop layout có chuột), không phải mobile.

Hồi quy sau khi sửa: `zip_b.mjs` **14/14**, `drive_sel.mjs` **14/14**, `sweep.mjs`
**105/105**, `go vet` + `go test` sạch.

### Bẫy khi test mobile

- `devices['iPad mini']` trả viewport **1280×720** (không phải 768×1024). Muốn test
  đúng layout tablet phải tự đặt `viewport: {width:768, height:1024}`.
- `touchscreen.tap` cần `hasTouch: true`. `devices['iPad mini']` **không** bật sẵn →
  lỗi `hasTouch must be enabled`. Kiểm tra bằng `'ontouchstart' in window` rồi chọn
  `tap` hay `mouse.click`.
- Trên mobile, nhãn nút bị **ẩn bằng CSS** (`hidden sm:inline`) nên
  `innerText` rỗng. Phải tìm nút bằng `aria-label`/`title`, không bằng `has-text`.

## 5s. ĐÃ XONG — Kiểm chứng nâng cấp v1 → v2 KHÔNG MẤT DỮ LIỆU

Yêu cầu gốc của bạn: nâng cấp từ v1 đang chạy trên Oracle A1 lên v2 **mà không mất
hoặc reset dữ liệu**. Repo đã có sẵn 2 script và 1 chương tài liệu cho việc này; đợt
này mình **kiểm chứng lại bằng test thật** thay vì chỉ đọc script.

### Hai script có sẵn

| Script | Khi nào dùng |
|---|---|
| `scripts/upgrade-v1-to-v2.sh` | **Mặc định.** Có sao lưu DB + `master.key` trước khi đổi |
| `scripts/upgrade-inplace.sh` | DB quá lớn, không đủ chỗ sao lưu. Không sao lưu, giữ nguyên tại chỗ |

Chi tiết đầy đủ ở `docs/check-and-deploy-arm64.md` §17 và §20.

### Vì sao an toàn — đã kiểm trong code

`database/db.go` → `migrateSQLite()` chạy `ALTER TABLE ... ADD COLUMN` và
`CREATE TABLE IF NOT EXISTS` cho **mọi** cột/bảng mà v2 cần thêm. Tất cả đều là
`DB.Exec(...)` **không kiểm tra lỗi** → trên DB v1 đã có cột đó, lỗi "duplicate
column" bị bỏ qua, không làm script dừng. Nhờ vậy chạy v2 trên DB v1 là nâng cấp
tại chỗ, không cần chuyển đổi dữ liệu.

### Đã kiểm chứng thật (dựng DB "dạng v1" rồi chạy v2 lên)

Tạo bản sao DB rồi **cố ý gỡ** những gì v2 thêm (`user_settings`, `tg_sessions`,
cột `share_password`/`share_views`/`share_downloads`, các cột `s3_*`,
`webdav_enabled`, `api_enabled`, `force_password_change`), sau đó chạy v2:

| Kiểm tra | Trước | Sau khi chạy v2 |
|---|---|---|
| Số file | 155 | **155** (nguyên vẹn) |
| Child account | 2 | **2** |
| Settings | 21 | **21** |
| Cột bảng `files` | 12 | **15** (tự thêm 3) |
| Cột `child_accounts` | 6 | **11** (tự thêm 5) |
| Bảng `user_settings` | không có | **đã tạo** |
| Bảng `tg_sessions` | không có | **đã tạo** |

Chạy trên **DB thật** (có đủ `tg_sessions`): không có dòng "Setup is incomplete",
không rơi Maintenance Mode. `v1upgrade.mjs` **4/4**:

- Đăng nhập bằng tài khoản admin của v1 → vào `/` được
- Danh sách file v1 còn nguyên (25 dòng ở thư mục gốc)
- `GET /api/users` → 200, thấy 2 child account cũ
- Không lỗi JS

### RỦI RO LỚN NHẤT — đã tái hiện được: mất `master.key`

Đây là thứ duy nhất có thể làm "mất toàn bộ cấu hình" dù database còn nguyên.
Test thật: chạy v2 trên DB đầy đủ nhưng **không có `master.key`** →

```
[MasterKey] Auto-generated secure master key and saved to master.key
Setup is incomplete. Starting in Setup Mode.
GET /files -> 302   (bị đẩy sang trang setup)
```

App **tự tạo key mới**, không giải mã được `enc:v1:...` → `api_id = 0` → Setup Mode.
Toàn bộ `api_id`, `api_hash`, `bot_tokens`, `gdrive_oauth_*`, `s3_*` coi như mất.
**Cả `upgrade-v1-to-v2.sh` và `upgrade-inplace.sh` đều chặn/cảnh báo điểm này.**

### Quy trình nâng cấp trên Oracle A1 (Ubuntu, ARM64)

```bash
# 1. Build binary ARM64 (trên máy có Docker, hoặc ngay trên server)
docker buildx build --platform linux/arm64 -t drive:v8 --load .
#    hoặc trên server: go build -o telecloud-v2 .

# 2. Copy binary lên server, đặt cạnh binary cũ
scp telecloud-v2 ubuntu@<server>:~/drive/telecloud-v2

# 3. Trên server: kiểm tra master.key CÓ THẬT
ls -l ~/drive/master.key ~/drive/database.db

# 4. Chạy script (tự sao lưu rồi mới đổi)
cd ~/drive && chmod +x upgrade-v1-to-v2.sh && ./upgrade-v1-to-v2.sh

# 5. Mở web bằng Ctrl+Shift+R để xoá cache
```

Quay lại v1 nếu cần:
```bash
cp backups/db-<stamp>.db database.db
cp backups/master-<stamp>.key master.key
mv telecloud.v1-<stamp> telecloud
```

### Lưu ý riêng cho đường Docker

Script trên giả định **chạy binary trực tiếp**. Nếu server đang chạy v1 bằng Docker
(`docker-compose.yml`, container `drive`), thì không cần script — chỉ cần:

```bash
docker compose down
# sửa image: drive:v8 trong docker-compose.yml
docker compose up -d
```

**Nhưng vẫn phải giữ nguyên** volume `./data` (chứa `database.db` + `master.key`).
Mất mount này = tạo DB mới = mất dữ liệu, dù image đúng.

## 5t. HIỆN TRẠNG v1 TRÊN SERVER (đo thật, chưa nâng cấp)

Bạn muốn mình xem v1 thật để sau này viết lệnh nâng cấp cho đúng. Đây là số liệu
**đo trực tiếp trên server** (không suy đoán). **Chưa thay đổi gì trên server.**

### Môi trường
```
Ubuntu 24.04.4 LTS, aarch64, 4 vCPU, 23 GB RAM, / còn trống 105 GB
docker buildx v0.33.0 (build ARM64 ngay trên server được)
```

### Cách v1 chạy — DOCKER, KHÔNG phải systemd
Đây là điểm quan trọng nhất: `scripts/upgrade-v1-to-v2.sh` **không dùng được** trên
server này vì nó giả định chạy binary trực tiếp qua systemd.

| | |
|---|---|
| Thư mục dự án | `/home/ubuntu/drive-new` (**không phải** `~/drive`) |
| Compose | `/home/ubuntu/drive-new/docker-compose.yml` |
| Image | `drive:v6` (482 MB, build 5 tháng trước) |
| Container | `drive`, uptime 13 ngày |
| Port | `127.0.0.1:8091:8091` (chỉ nghe localhost — có cloudflared riêng) |
| Mount | `./data:/app/data` |
| User trong container | `65532:65532` |

Có thêm container `telecloud-tunnel` (cloudflared) và `desktop-nginx-1` — **không đụng tới**.

### Dữ liệu thật (quy mô lớn — cần cẩn thận)
```
files          58,934   (active 58,934 — không có thùng rác)
child_accounts     14
settings           25
tg_sessions        21
database.db      22 MB
master.key       64 B   ← CÓ, nên nâng cấp an toàn
data/            1.1 GB
```

### Git trên server
| | |
|---|---|
| Repo | `/home/ubuntu/drive-new` |
| Branch | `drive-rebuild` |
| HEAD | `0d7ff192f9a51e308ac676e980039e7872856c06` |
| Remote `origin` | `https://github.com/anonyloveme/drivecloud1.git` |

**Đã push 18 commit còn thiếu** lên `drivecloud1` (branch `drive-rebuild`):
`4b04529..0d7ff19`. Xác minh `git ls-remote` = `0d7ff192...` = HEAD. Khớp.

Cách push **không để lại token** trên server: truyền qua biến môi trường trong đúng
lệnh, không ghi `~/.git-credentials`. Đã kiểm: `git config --get credential.helper`
trống, `grep ghp_ .git/config` = 0.

### Lệnh nâng cấp ĐÚNG cho server này (Docker, ARM64)

Khác hẳn bản systemd. Không dùng `upgrade-v1-to-v2.sh`.

```bash
# 1. Trên server: sao lưu dữ liệu ra ngoài ./data (đường lùi)
cd /home/ubuntu/drive-new
STAMP=$(date +%Y%m%d-%H%M%S)
mkdir -p ~/db-backup
sqlite3 data/database.db ".backup ~/db-backup/db-$STAMP.db"
cp data/master.key ~/db-backup/master-$STAMP.key
ls -lh ~/db-backup/          # phải thấy 2 file

# 2. Cập nhật code v2 vào chỗ build
#    (git pull, hoặc copy source từ máy dev)

# 3. Build ảnh ARM64 NGAY TRÊN SERVER — v2 build từ web-next/dist
docker build -t drive:v8 .

# 4. Chỉ khi build xong mới đổi tag (giảm downtime)
sed -i 's|image: drive:v6|image: drive:v8|' docker-compose.yml

# 5. Thay container — downtime ~10-20 giây
docker compose up -d

# 6. Kiểm tra
docker logs drive --tail 30
curl -s -o /dev/null -w '%{http_code}
' http://127.0.0.1:8091/
```

**Rollback (quay lại v1 tức thì):**
```bash
cd /home/ubuntu/drive-new
sed -i 's|image: drive:v8|image: drive:v6|' docker-compose.yml
docker compose up -d
# dữ liệu chưa bị đổi cấu trúc nên không cần khôi phục DB ở bước này;
# chỉ khi DB hỏng thật mới cần:
#   cp ~/db-backup/db-$STAMP.db data/database.db
#   cp ~/db-backup/master-$STAMP.key data/master.key
```

### Vì sao nâng cấp Docker KHÔNG cần script
Script kia làm 4 việc: sao lưu, dừng service, đổi binary, khởi động. Với Docker thì
`docker compose up -d` đã tự dừng/tạo container, còn dữ liệu nằm ở `./data` **ngoài**
image nên không bị đụng. Chỉ cần giữ 2 điều kiện:
1. **Không bỏ mount `./data`** — bỏ là tạo DB mới, mất 58,934 file.
2. **Giữ `master.key`** — thiếu là rơi Setup Mode, mất cấu hình Telegram (đã tái hiện ở §5s).

### Chưa làm (theo yêu cầu của bạn — tạm dừng)
Không build, không đổi image, không đụng container. v1 vẫn chạy `drive:v6` bình thường.

## 5u. ĐÃ XONG — Tìm kiếm TOÀN BỘ ổ (backend)

Trước đây ô tìm kiếm chỉ lọc `files.value` — tức **chỉ trong thư mục đang mở**.
Với 58.934 file trên server thật thì gần như vô dụng. Nay có tìm toàn ổ.

### Backend — file mới `api/handlers_search.go`

`GET /api/search?q=…&path=…&limit=…&offset=…`

| Tham số | Ý nghĩa |
|---|---|
| `q` | chuỗi con, không phân biệt hoa thường. Rỗng → trả về rỗng |
| `path` | giới hạn phạm vi (cùng ngữ nghĩa `path` của `/api/files`) |
| `limit` | mặc định 200, tối đa 500 |
| `offset` | phân trang |

Trả về `{files, total, truncated, query}`.

**Phân quyền** — đây là phần dễ rò rỉ nhất, tách thành `buildSearchScope()`:

| Vai trò | Điều kiện SQL |
|---|---|
| Child | `owner = <chính mình>` **và** `path` nằm dưới `/<username>` |
| Admin, không có `path` | không lọc owner, **nhưng bỏ mọi row** nằm trong thư mục của child account |
| Admin, có `path` vào thư mục child | được thấy (đã chủ động đi vào) |

**SQL injection:** dùng placeholder `?` và `LIKE … ESCAPE ''` với `%`/`_`/`\` được
thoát, nên `q="' OR 1=1 --"` khớp chữ thật chứ không phá câu lệnh.

### Đã kiểm chứng

**Go test** `api/search_scope_test.go` — 4 nhóm, gồm:
- mệnh đề WHERE của cả 4 nhánh quyền (đủ/sai số `args`, có/không `owner = ?`)
- child gửi `path` trỏ ra ngoài root bị từ chối
- SQL injection: WHERE không chứa `'`
- `visible()` lọc đúng thư mục child, nhưng `"/bobby"` và `"/bob2"` **không** bị lọc nhầm

> Bẫy đã vấp: bản đầu `visible()` gọi `isChildAccountPath()` → **1 query cho MỖI kết quả**
> (200 kết quả = 200 query) và **panic** khi chưa mở DB. Test bắt được ngay. Sửa: dùng
> `childRoots` đã nạp sẵn một lần trong `buildSearchScope()`.

**API thật** (`search_api.mjs` 8/8, `search_api2.mjs` 8/8):
- admin: 200, 98 kết quả trải **6 thư mục khác nhau** (đúng là toàn ổ)
- `q` rỗng → 0 kết quả
- SQL injection → 200, 0 kết quả (khớp chữ thật)
- bob: 200 nhưng **owners = []**, không thấy file nào của người khác
- **7 payload thoát root** (`/admin`, `/../admin`, `/bob/../../admin`, `//admin`,
  `/./../admin`, `/%2e%2e/admin`, `/bob/../admin`) → đều `ngoai-root=0`

> Vì sao `path=/admin` của bob trả **200 chứ không 403**: `mapPath()` ghép tiền tố
> `/bob` vào **mọi** path của child, nên `/admin` thành `/bob/admin` — nằm trong root
> của bob. Đây là hành vi đúng, không phải lỗ hổng. Đã kiểm bằng 7 payload ở trên.

**UI thật** (`search_ui.mjs` 8/8):
- gõ 1 ký tự → **không** kích hoạt (giữ nguyên 25 dòng của thư mục)
- gõ "skill" → 4 kết quả, **trải 3 thư mục khác nhau**
- mỗi kết quả hiện **đường dẫn** dưới tên file
- header thành `25 items · 329.6 MB · 4 results`
- xoá ô tìm → về đúng thư mục cũ

**Mobile** (`search_mobile.mjs` 9/9): iPhone 13, Pixel 5, iPhone SE — có kết quả,
có đường dẫn, **không tràn ngang**.

### Frontend

| File | Thay đổi |
|---|---|
| `composables/useFileSearch.ts` | **mới.** debounce 300ms, tối thiểu 2 ký tự, bỏ response cũ bằng số thứ tự (không hiện kết quả của từ khoá trước đè lên) |
| `views/FilesView.vue` | `visibleFiles` = kết quả tìm khi đang tìm, ngược lại là nội dung thư mục |
| `components/FileTable.vue` | prop `showPath` → hiện đường dẫn dưới tên file |
| `api/filesApi.ts`, `types/file.ts` | `searchFiles()` + `SearchResponse` |
| 8 locale | `search.results_suffix`, `search.searching` (diff 4 dòng/file) |

### Hồi quy
`sweep.mjs` **105/105** · `drive_sel.mjs` 14/14 · `go vet` sạch · `go test ./...` xanh.

## 5v. ĐÃ XONG — Upload CẢ THƯ MỤC (giữ cấu trúc cây)

Trước đây chỉ chọn được file lẻ. Kéo một thư mục vào thì trình duyệt đưa
`dataTransfer.files` **phẳng**, mất hết đường dẫn → mọi file đổ vào thư mục hiện tại.

### Cách hoạt động — 3 đường vào, đều giữ cấu trúc

| Đường vào | Lấy cấu trúc từ đâu |
|---|---|
| `<input type="file" webkitdirectory>` | `file.webkitRelativePath` → `"Photos/2024/a.jpg"` |
| Kéo-thả | `DataTransferItem.webkitGetAsEntry()` → đi đệ quy `FileSystemDirectoryEntry` |
| Kéo-thả không hỗ trợ entry (Firefox cũ) | quay về `dataTransfer.files` phẳng, `relDir = ""` |

`utils/relativePath.ts` (**mới**):
- `fromFileList()` — cho input thư mục
- `fromDataTransfer()` — đi đệ quy entry; `readEntries()` trả theo lô ~100 nên phải đọc lặp tới khi rỗng
- `dirsToCreate()` — trả danh sách thư mục **sắp theo độ sâu tăng dần** (cha trước con)

`useUploadQueue.enqueueFiles()` giờ nhận `File[] | RelativeFile[]`, thêm `opts.createDirs`.
Mỗi `UploadTask` có thêm `relDir`; `task.path` = `path + "/" + relDir`, nên mỗi tệp tự
đi vào đúng thư mục con của nó.

### BUG THẬT phát hiện khi test lần 2 trên mobile

Lần upload thứ 2 cùng một cây sinh ra **`thumbs (1)/`, `2024 (1)/`, `2024 (2)/`** —
tức thư mục trùng thay vì dùng lại thư mục có sẵn. Nguyên nhân: `handlePostFolders`
gọi `database.GetUniqueFilename()` **luôn đổi tên khi trùng**, không có nhánh
"đã tồn tại thì thôi".

Sửa ở frontend (không đổi backend v1): trước khi tạo, đọc `fetchFiles()` của thư mục
cha và **bỏ qua tên đã có**. Sau khi sửa, kéo lại cùng cây chỉ còn tệp trùng tên bị
đổi thành `a (1).txt` — đúng như Google Drive, không sinh thư mục rác.

### UI
- Thêm nút **Upload folder** cạnh FAB Upload (`FolderUp` icon). Mobile: `h-12`
  (48 px ≥ chuẩn 44 px), chỉ icon + `aria-label` + `title`; desktop hiện chữ.
- `input[webkitdirectory][directory]` ẩn.
- Hàng đợi hiện **thư mục đích** dưới tên tệp khi `relDir` khác rỗng.
- 8 locale: `upload.folder_action`.

### Đã kiểm chứng

Cây test: `Photos/{root.txt, 2024/{a.txt, Summer/{b.txt}}, thumbs/{t.txt}}`

| Test | Kết quả |
|---|---|
| `upfolder.mjs` (PC) | **7/7** — `/UpTest/Photos` có `root.txt`+`2024/`+`thumbs/`; `2024` có `a.txt`+`Summer/`; `Summer` có `b.txt` |
| `upfolder_twice.mjs` | **4/4** — lần 2 **không** sinh thư mục `(1)`; chỉ tệp trùng tên đổi thành `(1)` |
| `upfolder_mobile.mjs` | **30/30** — iPhone 13 / Pixel 5 / iPhone SE: nút 42×48, có `aria-label`, cây đúng 3 cấp, không tràn ngang, không lỗi JS |
| `sweep.mjs` (mọi thiết bị) | **105/105, 0 lỗi** |
| `search_ui` / `search_mobile` | 8/8 · 9/9 |
| `drive_sel` | 14/14 |
| `go vet` + `go test ./...` | xanh |

### Bẫy đã vấp (ghi lại để khỏi lặp)
- Test gán `window.__currentPath` rồi `page.goto()` → **goto nạp lại trang, xoá biến**,
  upload rơi vào `/` thay vì thư mục đích. Lần đầu mình tưởng là bug tính năng; thực ra
  phải **điều hướng thật** vào thư mục (click tên) rồi mới upload.
- Assertion `!arr.some(n => n.includes('(1)'))` bắt nhầm cả **tệp** `a (1).txt`, không chỉ
  thư mục. Phải lọc `endsWith('/')` trước khi kiểm.

## 5w. ĐÃ XONG — Quick Look (xem nhanh bằng Space)

Bấm **Space** trên mục đang chọn để xem nhanh, không cần mở menu hay double-click.
Hành vi theo đúng Finder / Google Drive.

### Bàn phím (PC)

| Phím | Việc |
|---|---|
| `Space` | Mở quick look cho mục đang trỏ tới |
| `Esc` | Đóng quick look; nếu chưa mở thì bỏ chọn |
| `↑` / `↓` | Di chuyển con trỏ giữa các mục (chưa mở) / chuyển file (đang mở) |
| `Enter` | Mở thư mục hoặc tải file như double-click |

Mọi phím **bị bỏ qua khi con trỏ đang ở trong `INPUT`/`TEXTAREA`/contenteditable** —
nhờ vậy gõ dấu cách trong ô tìm kiếm vẫn bình thường (đã có test riêng).

### Nguồn danh sách
`previewCandidates()` lấy từ `visibleFiles` (đã sort, đã lọc theo tìm kiếm) và chỉ giữ
file **mở được bằng viewer**. Nhờ vậy ↑/↓ và next/prev đi đúng thứ tự người dùng
đang nhìn thấy, kể cả khi đang xem kết quả tìm kiếm toàn ổ.

### `cursorId` — khác `lastClickedId`
Thêm `cursorId` vào `useFileSelection`: **không bị xoá khi bỏ chọn**. Nếu dùng
`lastClickedId` (bị `clearSelection()` xoá) thì sau khi bấm ra vùng trống, Space
không còn biết phải mở file nào.

Cũng thêm `selectOnly(id)` cho phím mũi tên.

### Mobile
Không có bàn phím, nên:

- Mục **"Quick look (Space)"** trong Actions menu (icon `Eye`), chỉ hiện với file xem được
- Nhãn có ghi "(Space)" để người dùng PC biết phím tắt, dù đang bấm bằng menu

### BUG THẬT phát hiện trên mobile
Mục trong Actions menu chỉ cao **36 px** — dưới chuẩn chạm 44 px, và đây là menu
nhiều mục nằm sát nhau nên rất dễ bấm nhầm. Sửa: `min-h-11` trên mobile,
`sm:min-h-0` giữ nguyên desktop. Đo lại: **44 px** trên cả 3 thiết bị.

### Đã kiểm chứng

| Test | Kết quả |
|---|---|
| `quicklook.mjs` (PC) | **8/8** — Space mở (video), Esc đóng, Space trong ô tìm kiếm **không** mở, gõ được `"a b"`, ↑↓ chọn được mục |
| `quicklook_mobile.mjs` | **21/21** — iPhone 13 / Pixel 5 / iPhone SE: menu mở, mục 169×44, preview mở, đóng được, không tràn ngang |
| `sweep.mjs` (mọi thiết bị) | **105/105, 0 lỗi** |
| `search_ui`/`search_mobile` | 8/8 · 9/9 |
| `upfolder` | 7/7 |
| `drive_sel` | 14/14 |
| `go vet` + `go test ./...` | xanh |

### Bẫy đã vấp (ghi lại)
- Selector `.fixed.inset-0.z-[.*]` **không hợp lệ** trong `querySelectorAll` (dấu `[`
  của Tailwind không escape được) → throw. Đừng dùng class Tailwind làm selector.
- Test bấm ↑↓ **ngay sau khi gõ ô tìm kiếm** → không có tác dụng, vì `onKeydown` cố ý
  bỏ qua khi focus còn trong `input`. Phải `blur()` trước.
- Mục được chọn trong bảng **không** đổi màu nền — marker là `input[type=checkbox]:checked`.
  Kiểm bằng màu `bg-primary-600` sẽ luôn fail.
- Preview video: thẻ `<video>` xuất hiện **sau** khi component async + metadata tải xong.
  Phải chờ theo điều kiện (lặp kiểm tra) chứ không phải `waitForTimeout` một mốc.

## 5x. ĐÃ XONG — Hạn dùng của link chia sẻ (share expiry)

**Vấn đề:** link chia sẻ tạo ra là **sống mãi mãi**. Không có cách nào để link tự chết
sau 1 giờ / 1 ngày / 1 tuần. Mọi link đã từng chia sẻ (kể cả gửi nhầm người) đều còn
nguyên hiệu lực.

### Backend
- Cột mới `files.share_expires_at DATETIME`.
  - Thêm vào `CREATE TABLE files` (`database/db.go`) cho DB mới.
  - Migration cho DB cũ: `DB.Exec("ALTER TABLE files ADD COLUMN share_expires_at DATETIME")`
    — **không kiểm tra lỗi**, đúng pattern v2: DB đã có cột thì SQLite trả "duplicate
    column", lỗi bị bỏ qua, không sao.
- Struct `database.File.ShareExpiresAt *time.Time`.
- `shareExpired(item) bool` — **NULL/zero = KHÔNG hết hạn**. Đây là điểm sống còn:
  mọi link tạo trước bản này đều có `NULL`, nếu coi NULL là hết hạn thì nâng cấp lên
  là chết toàn bộ link đang chạy.
- `rejectIfShareExpired(c, item)` → `410 Gone` + `{"error":"share_expired"}`.
- Áp ở **tất cả** đường vào của share, không chỉ trang xem:
  | Handler | Hành vi khi hết hạn |
  |---|---|
  | `handleVerifySharePassword` | 410 JSON |
  | `handleGetSharedFile` (trang `/s/:token`) | 410 + HTML "This share link has expired." |
  | `handleGetSharedFolderFiles` | 410 JSON |
  | `handleGetSharedFileMeta` | 410 JSON |
  | `handleDownloadSharedFolderZip` | 410 JSON |
  | `handleGetSharedThumb` | 410 |
  | stream / download / `resolveSharedFileInFolder` / direct link / CBZ | 410 |

  Bỏ sót một đường là link hết hạn vẫn tải được file — nên đã phủ hết.

### Tạo / thu hồi
- `POST /api/files/:id/share` nhận thêm:
  - `expires_in` = **số GIỜ** (`1`, `24`, `168`, `720`). Hợp lệ `1..43800` (5 năm).
  - hoặc `expires_at` = RFC3339, phải ở **tương lai**.
  - Rỗng / `"0"` = không hết hạn.
  - Giá trị rác / âm / quá lớn / quá khứ → **400** (`invalid_expires_in`,
    `expires_in_out_of_range`, `invalid_expires_at`, `expires_at_in_past`).
- Response có thêm `expires_at` (RFC3339) khi có hạn.
- `DELETE /api/files/:id/share` reset luôn `share_expires_at = NULL`.

### Frontend
- `ShareDialog.vue`: hàng 5 nút chọn hạn — **Never / 1 hour / 24 hours / 7 days / 30 days**
  (dịch đủ 8 locale: `share_expiry_never|1h|24h|7d|30d`, `share_expiry_label`,
  `share_expiry_hint`, `share_expired`).
- Mặc định **Never** — giữ đúng hành vi cũ, không làm link cũ tự chết bất ngờ.
- Nút chọn cao **44 px trên mobile**, 28 px trên desktop.
- `createShare(id, password?, expiresIn?)` → `useCreateShare({ id, password, expiresIn })`.
- `SharePageView.vue`: lỗi **410** hiện `t('share_expired')` ("Link chia sẻ này đã hết hạn"),
  **khác** với 404 "không tìm thấy". Trước đây mọi lỗi đều báo "không tìm thấy".

### Bug #22 — dialog tự tạo link nên KHÔNG BAO GIỜ chọn được hạn
`ShareDialog` cũ gọi `createShareLink()` ngay trong `watch(() => props.open)` khi file
chưa có `share_token`. Nghĩa là vừa mở dialog là link được tạo với hạn mặc định, phần
chọn hạn (và cả ô mật khẩu) bị ẩn vĩnh viễn → **tính năng mới vô dụng**.

Phát hiện vì 3/3 thiết bị đều fail "dialog ở trạng thái TẠO MỚI". Sửa:
- Bỏ lệnh tạo tự động; dialog chỉ hiện phần chọn hạn + mật khẩu.
- Nút **"Create & Copy Link"** giờ **luôn hiển thị** (trước chỉ hiện khi bật mật khẩu).
- Người dùng chủ động bấm tạo **sau khi** đã chọn hạn.

Đánh đổi: thêm 1 cú bấm so với trước, nhưng đó là cái bấm bắt buộc để tính năng dùng được.

### Kiểm chứng
| Test | Kết quả |
|---|---|
| `go test ./api/ -run TestShareExpired` | 6/6 (NULL, zero, quá khứ, tương lai, biên) |
| `share_expiry.mjs` (API) | **11/11** |
| `share_expired_real.mjs` (đặt hạn về 2020 trong DB) | **5/5** — 410 ở meta + download, trang báo hết hạn |
| `share_ui.mjs` (PC + iPhone 13 + Pixel 5) | **24/24** — có đủ 5 lựa chọn, mặc định Never, **44 px** mobile |
| `share_e2e.mjs` (PC + iPhone 13) | **6/6** — chọn 24h → tạo → DB lưu **đúng 24.00 giờ** |
| `sweep.mjs` | **105/105** |
| `search_ui` · `search_mobile` · `quicklook` · `quicklook_mobile` · `upfolder` · `drive_sel` | 8 · 9 · 8 · 21 · 7 · 14 — tất cả 0 fail |
| `go vet` + `go test ./...` | xanh |

### Bẫy đã vấp (ghi lại)
- Dialog hiện link **đã tạo** (có 2 nút Copy) thay vì phần chọn hạn → nguyên nhân là
  file trong DB **đã có `share_token`** từ lần test trước. Phải `UPDATE files SET
  share_token=NULL...` rồi reload trang, vì `props.file.share_token` đến từ `GET /api/files`.
- `/s/:token/meta` **không** trả `share_expires_at` (không cần), nên test đọc hạn phải
  query SQLite trực tiếp qua `.run/ui/check_exp.py`.
- Tên nút là **`Create & Copy Link`** (locale `share_create_btn`), không phải "Create link".
- Mục Actions menu là **`Create Share Link`**, không phải "Chia sẻ"/"Share".

## 5y. ĐÃ XONG — Bug #23: click nhanh vào folder làm nhảy 2 cấp

**Triệu chứng (user báo):** "khi click nhanh thì tự dưng lại vào thẳng 2 folder luôn...
nhất là click nhanh vào folder", dù folder con đó không được chủ định mở.

### Tái hiện được
Cây test: `/Photos` có `2024` (dòng 1, y≈344) và `thumbs` (dòng 2, y≈400);
`/Photos/2024` có `Summer` (dòng 1, y≈**344** — **trùng khít** với `2024`).

Bấm nhanh 2 lần vào dòng 1 của `/Photos`:

```
click 1  -> handleDblClick 2024   currentPath=/Photos
click 2  -> handleDblClick Summer currentPath=/Photos/2024
URL cuối: /?path=/Photos/2024/Summer      <-- 2 cấp trong 1 cú bấm nhanh
```

**Nguyên nhân:** hai cú click là hai sự kiện riêng. Cú 1 mở `2024`; danh sách mới hiện
ra gần như tức thì và `Summer` nằm **đúng toạ độ cũ**; cú 2 — vốn nhắm `2024` — rơi
trúng `Summer` và mở luôn cấp 2. Người dùng không hề chủ định mở folder trong.

Đây là **va chạm toạ độ khi danh sách vừa đổi**, không phải double-click bị xử lý 2 lần
(đã đo: mỗi cú click chỉ gọi `handleDblClick` 1 lần).

### Sửa (`FilesView.vue`)
- `navigateTo(path, from?)`: ghi nhớ **thời điểm** và **toạ độ** của cú bấm đã mở folder.
- `isStrayOpen(at?)`: trả true khi cú bấm mới tới trong **500 ms** VÀ lệch dưới **12 px**
  so với cú trước → coi là cú bấm "dư", bỏ qua.
- `navigateTo` cũng **thoát sớm** nếu `path` không đổi (trước đây replace vô ích).
- `FileTable`/`FileGrid` truyền thêm `MouseEvent` qua emit `dblclick`/`open` để có toạ độ.
- `quickLook.show()` mở folder cũng áp guard (không có toạ độ → chỉ so thời gian).
- Xoá `openRow()` trong `FileTable` (không còn dùng sau khi tách emit).

**Vì sao theo TOẠ ĐỘ chứ không chỉ theo thời gian:** guard thuần thời gian (450 ms) đã
thử và **chặn nhầm** — người dùng cố ý bấm folder con ở chỗ khác ngay sau khi vào cũng
bị nuốt. Số liệu quyết định: `2024` và `Summer` cùng `y=344` (trùng khít → phải chặn),
còn `thumbs`/`a.txt` ở `y=400` (khác chỗ → phải cho qua). Ngưỡng 12 px đủ tách hai nhóm.

### Kiểm chứng
| Test | Kết quả |
|---|---|
| `clickguard.mjs` (PC + iPhone 13 + Pixel 5) | **9/9** — click nhanh 2 lần → **chỉ 1 cấp**; click chỗ khác trong 500 ms **vẫn có tác dụng**; click bình thường vẫn mở |
| `sweep.mjs` | **105/105** |
| `drive_sel` · `search_ui` · `search_mobile` · `quicklook` · `quicklook_mobile` · `upfolder` | 14 · 8 · 9 · 8 · 21 · 7 — 0 fail |
| `share_ui` · `share_e2e` · `share_expiry` | 24 · 6 · 11 — 0 fail |
| `go vet` + `go test ./...` | xanh |

### Bẫy đã vấp (ghi lại)
- 15 biến thể click/double-click **không** tái hiện được cho tới khi dùng đúng cây có
  folder con **trùng toạ độ** với folder cha. Muốn tái hiện phải dựng dữ liệu "dòng 1
  của thư mục con nằm đúng chỗ dòng 1 của thư mục cha".
- Phải instrument bằng `console.log` trong `handleDblClick` để biết **tên file thật**
  đang được mở ở mỗi cú bấm; nếu chỉ nhìn URL cuối thì không phân biệt được "1 cú bấm
  mở 2 cấp" với "2 cú bấm chủ ý vào 2 folder".


## 5z. ĐÃ XONG — Kiểm tra lại toàn bộ luồng trên bản build sạch (phiên xác nhận)

**Mục đích**: xác nhận toàn bộ 13 luồng + responsive vẫn xanh trên bản build mới nhất
(HEAD `5062125`), không chỉ tin vào số liệu phiên trước.

### Lệnh đã chạy (tất cả trong folder dự án, không cài gì ra ngoài)

```bash
git status --short ; git rev-parse HEAD        # cây sạch, HEAD 5062125
go vet ./... && go test ./...                  # sạch / pass toàn bộ
cd web-next && npx vue-tsc --noEmit && npm run build
cd .. && go build -o telecloud-fresh.exe .     # BẮT BUỘC sau khi build frontend
# khởi động lại với FFMPEG_PATH trỏ .run/bin/ffmpeg.exe (cả 3 tính năng Enabled)
for i in 1 2 3 4 5 6 7 8 9 10 11 12 13; do node .run/ui/flow$i.mjs | tail -1; done
node .run/ui/sweep.mjs
```

### Kết quả: 321 kiểm tra, 0 FAIL

| Luồng | Kết quả |
|---|---|
| 1. Đăng nhập / CSRF / logout | **9/9** |
| 2. Folder (tạo/đổi tên/xoá/trùng tên/path traversal) | **15/15** |
| 3. Upload (1/nhiều/trùng tên/tải lại) | **12/12** |
| 4. Thùng rác (xoá mềm/khôi phục/xoá vĩnh viễn) | **12/12** |
| 5. Share link (công khai / mật khẩu / thu hồi) | **17/17** |
| 6. Settings 9 tab | **30/30** |
| 7. Users (tạo/xoá/quyền/reset) | **13/13** |
| 8. Backup (chạy thật, xong `status=success`) | **9/9** |
| 9. Remote upload + chặn SSRF | **16/16** |
| 10. Torrent + yt-dlp (**BẬT**, tải video thật + magnet thật) | **34/34** |
| 11. Media player + phụ đề + ảnh | **16/16** |
| 12. Google Drive import | **24/24** |
| 13. Tìm kiếm / list-grid / sắp xếp / kéo-thả | **14/14** |
| Responsive sweep (7 thiết bị) | **105/105** |
| **Tổng** | **321 kiểm tra, 0 fail** |

- `go vet` sạch, `go test ./...` pass (api, tgclient, utils).
- `vue-tsc --noEmit` 0 lỗi; `npm run build` OK (cảnh báo chunk >500 kB là bình thường).
- Log server 2415 dòng: **không panic, không một response 5xx nào**.
- `git status --porcelain` = 0 → test tự dọn dữ liệu, không để rác.

### Ghi chú
- Môi trường `FFMPEG_PATH` lần này trỏ `$(pwd)/.run/bin/ffmpeg.exe` (trước đây là
  `$(which ffmpeg)` từ winget) — cả hai đều cho 3 dòng `Enabled`; dùng bản trong
  `.run/bin` để không phụ thuộc PATH của máy.
- `flow12` vẫn chỉ test được nhánh "chưa cấu hình" (không có OAuth + folder thật).
  Đây là giới hạn đã biết, không phải lỗi mới.

## 5aa. ĐÃ XONG — Test lại bug #23 với folder TRÙNG TÊN (PC + mobile)

**Yêu cầu**: kiểm tra lại ca "click nhanh vào folder thì vào thẳng 2 folder", cụ thể
là khi **folder con trùng tên với folder cha** (nặng hơn ca trùng toạ độ ở §5y).

### Vì sao ca trùng tên là ca khó nhất
Folder cùng tên ⇒ dòng 1 của mọi cấp **luôn nằm cùng toạ độ** và cùng nhãn chữ thăm dò.
Không thể phân biệt "mở 1 cấp" với "mở 2 cấp" bằng tên hay toạ độ — **chỉ đếm được
số cấp trong URL**. Đó chính là điều `samename.mjs` làm.

Cây test: `/Same/Same/Same/leaf.txt` (3 cấp cùng tên `Same`).

### Script mới `.run/ui/samename.mjs` — 6 kiểm tra × 3 thiết bị = **18/18 PASS**

| # | Kiểm tra | PC | iPhone 13 | Pixel 5 |
|---|---|---|---|---|
| 1 | click nhanh **2 lần** → chỉ 1 cấp | ✅ | ✅ | ✅ |
| 2 | click nhanh **3 lần** → vẫn 1 cấp | ✅ | ✅ | ✅ |
| 3 | đợi **>1 s** rồi click lại → mở được cấp 2 (**guard không chặn nhầm**) | ✅ | ✅ | ✅ |
| 4 | **double-click thật** (`clickCount:2`) → chỉ 1 cấp | ✅ | ✅ | ✅ |
| 5 | 2 cú bấm cách **60 ms** → 1 cấp | ✅ | ✅ | ✅ |
| 6 | mở được cấp cuối, thấy `leaf.txt` | ✅ | ✅ | ✅ |

Kết quả URL đo được ở mọi thiết bị: `/Same/Same` — **đúng 1 cấp**, không nhảy 2.

`clickguard.mjs` (ca trùng toạ độ cũ) chạy lại: **9/9 PASS**.

### Lỗi gặp phải — KHÔNG phải bug app (ghi lại để khỏi mất thời gian)
3 kiểm tra đầu tiên FAIL với API trả `n=0` dù DB có `leaf.txt`. Nguyên nhân:
tôi tự `INSERT` row test với **`message_id = NULL`**, mà `handleGetFiles` lọc:

```sql
AND (is_folder = 1 OR message_id IS NOT NULL)
```

File chưa upload lên Telegram thì không có `message_id` ⇒ **bị loại là ĐÚNG**.
Sửa bằng cách gán `message_id` giả cho dữ liệu test, **không sửa backend**.

> **Bẫy**: mọi row test chèn thẳng vào SQLite muốn nhìn thấy trên UI **bắt buộc** có
> `message_id` (nếu là file) — nếu không sẽ tưởng nhầm là bug phân trang hoặc bug đường dẫn.

### Dọn dẹp
Đã xoá 3 row `/Same/*` sau khi test. DB về **185 active** (baseline cũ 184 + 1 file
của user), `0 trash`.

## 5ab. ĐÃ XONG — Mở LAN để dùng mobile truy cập

### Hiện trạng trước khi mở
- `main.go` đã listen **`0.0.0.0:8091`** (`LISTEN_ADDR` mặc định rỗng → `0.0.0.0`).
  **Không cần sửa code.**
- Nút chặn nằm ở **Windows Firewall**: `State ON`, `Policy BlockInbound`, không có rule cho 8091.
- Wi-Fi `WiBee 5` đang ở category **Public**.
- IP máy dev lúc này: **`192.168.0.129`** (Wi-Fi 2), Tailscale `100.95.223.70`.
  > Đổi so với `192.168.88.97` ghi ở §2 — IP DHCP **đổi theo mạng**, đừng tin số cũ.

### Đã làm (chọn cách A: chỉ mở đúng 1 cổng, không tắt firewall)

```powershell
# netsh trực tiếp báo "requires elevation" -> phải qua Start-Process -Verb RunAs
powershell -NoProfile -Command "Start-Process cmd -Verb RunAs -ArgumentList '/c netsh advfirewall firewall add rule name=\"Drive 8091 LAN\" dir=in action=allow protocol=TCP localport=8091 profile=public,private,domain ...' -Wait"
```

Rule kết quả:

| Thuộc tính | Giá trị |
|---|---|
| Name | `Drive 8091 LAN` |
| Direction / Action | In / **Allow** |
| Profiles | Domain, **Private**, **Public** |
| Protocol / LocalPort | TCP / **8091** |
| RemoteIP | Any |

**Không** tắt firewall, **không** đổi category Wi-Fi sang Private (§2 mạng quán cà phê sẽ
bị coi là tin cậy). Chỉ mở đúng cổng 8091.

### Kiểm chứng — `lancheck.mjs` (iPhone 13) **5/5 PASS**

Chạy qua **IP LAN `192.168.0.129`**, không dùng localhost:

| Kiểm tra | Kết quả |
|---|---|
| `GET /` và `/v2/login` qua LAN | 200 |
| `GET /api/files` chưa login | **401** (phân quyền vẫn đúng) |
| Trang login tải được | ✅ |
| Đăng nhập qua LAN | ✅ → `http://192.168.0.129:8091/` |
| Danh sách file render | ✅ 34 dòng |
| Không tràn ngang (iPhone 13) | ✅ overflow=0 |
| Không lỗi console | ✅ |

### Bẫy ghi lại
- **`isSecure()` chỉ bật cookie `Secure` khi `site_url` là `https://`** (`api/middleware.go:75`).
  Đang HTTP nên không cần cấu hình gì thêm để đăng nhập qua LAN được; nếu sau này đặt
  `site_url=https://...` thì cookie `Secure` sẽ **chặn đăng nhập qua HTTP LAN**.
- **Chrome bỏ qua header `Cross-Origin-Opener-Policy`** khi trang chạy HTTP trên IP LAN
  (không phải HTTPS/localhost) → sinh **cảnh báo console**. Đây là hành vi bảo mật
  **đúng của Chrome**, KHÔNG phải lỗi app. Test "không lỗi console" phải **lọc bỏ**
  cảnh báo này, nếu không sẽ báo động giả.
- `netsh` từ git bash **luôn** báo `requires elevation` kể cả khi đã ở admin shell của
  Bash — phải dùng `Start-Process -Verb RunAs` (bấm Yes ở hộp UAC).

### Dùng trên điện thoại
Cùng Wi-Fi với máy dev, mở: **`http://192.168.0.129:8091`** → login `admin` / `audit-temp-2026`.

> IP là DHCP — nếu đổi mạng or restart router thì phải `ipconfig` lại để lấy IP mới.

### Gỡ rule khi không cần nữa
```powershell
powershell -NoProfile -Command "Start-Process cmd -Verb RunAs -ArgumentList '/c netsh advfirewall firewall delete rule name=\"Drive 8091 LAN\"' -Wait"
```

## 5ac. ĐÃ XONG — Thanh kéo dọc lộ ra trên Safari iOS (iPhone 8 Plus)

**User báo**: "trên iPhone 8 Plus Safari, giao diện thấy dài hơn khung hình, vẫn có thanh kéo dọc".

### Đo trước — trang KHÔNG dài hơn khung
`vscroll.mjs`: **56 phép đo × 8 thiết bị** (iPhone SE, 13, 11 Pro Max, Pixel 5/7,
Galaxy S24, Z Fold 6 Cover, iPad mini) → `docH == vh` **mọi trang**, 0 trang dài hơn khung.
`iphone8plus.mjs` (4 biến thể chiều cao Safari: 736 / 667 / 640 / 553 + xoay ngang) → cũng **35/35 vừa khung**.

⇒ Thanh kéo user thấy **không phải cuộn trang**, mà là thanh của **vùng cuộn bên trong**.

### Nguyên nhân gốc — `scrollbar-width` chỉ Chrome hỗ trợ
`.no-scrollbar` cũ chỉ có:
```css
.no-scrollbar { scrollbar-width: none; }
.no-scrollbar::-webkit-scrollbar { display: none; }
```
Vấn đề **không phải** CSS sai, mà là **7 vùng cuộn lớn chưa được gắn class này**:

| Trang | Vùng cuộn | Trước |
|---|---|---|
| `/files` | `min-h-0 flex-1 overflow-auto p-3 pb-24` | **lộ** |
| `/media` | `m-4 min-h-0 flex-1 overflow-auto rounded-2xl border...` | **lộ** |
| `/settings` | `h-full overflow-y-auto` | **lộ** |
| `/trash` `/shared` `/remote` `/users` | cùng pattern `m-4 ... overflow-auto` | **lộ ẩn** (chưa cuộn đủ dài) |

### Đã sửa
1. Gắn `no-scrollbar` vào **7 chỗ**: `FilesView.vue:646`, `MediaView.vue:110`,
   `RemoteView.vue:110`, `SharesView.vue:118`, `TrashView.vue:178`,
   `UsersView.vue:197`, `SettingsView.vue:139`.
2. Gia cố `.no-scrollbar` trong `style.css`: thêm `-ms-overflow-style: none`,
   `scrollbar-gutter: auto`, `::-webkit-scrollbar { width:0; height:0 }`.

### Kiểm chứng trên WEBKIT (engine Safari) — `webkit8p.mjs`
Phải `npx playwright install webkit` (62 MB, **nằm trong project**, giải nén vào
`%LOCALAPPDATA%\ms-playwright`). Chromium **không** tái hiện được lỗi này.

| | Trước | Sau |
|---|---|---|
| Vùng cuộn **hiện** thanh kéo (iPhone 8 Plus, 5 trang) | **6** | **0** |
| Trang dài hơn khung | 0 | 0 |
| Tràn ngang | 0 | 0 |

Ảnh chụp WebKit trước/sau: trước có **thumb xám ở mép phải panel file-list**,
sau **không còn** (đã xác nhận bằng `look_at_image`).

### Hồi quy sau khi sửa
| Test | Kết quả |
|---|---|
| `sweep.mjs` | **105/105, 0 lỗi** |
| `vscroll.mjs` (8 thiết bị) | **56 đo, 0 trang dài hơn khung** |
| `flow1` / `flow2` / `flow4` / `flow13` | 9/9 · 15/15 · 12/12 · 14/14 |
| `go vet` + `go test ./...` | xanh |

### Bẫy ghi lại (quan trọng)
- **`sweep.mjs` CHỈ đo tràn NGANG** (`right > vw`) — nó **không hề đo chiều dọc**.
  Vì thế 105/105 XANH mà thanh kéo dọc vẫn lộ. Muốn phát hiện phải đo `scrollHeight`
  và soi **từng phần tử có `overflow-y: auto/scroll`**.
- **`scrollbar-width: none` là thuộc tính Firefox/Chromium**; Safari iOS phụ thuộc
  `::-webkit-scrollbar`. Gặp lỗi "thanh kéo chỉ hiện trên iPhone" **phải test bằng
  WebKit**, test Chromium sẽ **luôn pass** và che bug.
- **iPhone 8 Plus Safari có 4 chiều cao viewport khác nhau** (736 / 667 / 640 / 553)
  tuỳ thanh địa chỉ và thanh công cụ. Test must đo **cả 4**, không chỉ `devices['iPhone 8 Plus']`.
- Đo "thanh kéo có hiện không" bằng `getComputedStyle` **không đủ tin cậy** ở chế độ
  overlay scrollbar (iOS/headless). Phải **chụp ảnh + `look_at_image`** để xác nhận.

## 5ad. ĐÃ XONG — `sweep.mjs` nay đo CẢ chiều dọc (chống tái phát §5ac)

### Vấn đề cần sửa
`sweep.mjs` cũ chỉ đo **tràn ngang** → bug thanh kéo dọc (§5ac) lọt qua 105/105 xanh
suốt nhiều phiên. Đây là **điểm mù của test**, không phải lỗi code.

### Đã thêm vào `auditFn()` (2 phép đo mới)

| Phép đo | Cách phát hiện |
|---|---|
| **Trang cuộn dọc** | `max(html.scrollHeight, body.scrollHeight) > innerHeight + 2` |
| **Vùng cuộn lộ thanh kéo** | Mọi `body *` có `overflow-y: auto/scroll`, `scrollHeight - clientHeight >= 8`, `height >= 40`, **và không có class `no-scrollbar`** |

Kết quả trả thêm: `vh`, `docH`, `docOverflowY`, `overYPx`, `openScrollers[]`.
Hàm `isBad()` gộp cả 3 loại lỗi: ngang, dọc, thanh kéo.

Output khi FAIL phân biệt rõ 3 nhãn:
```
FAIL iPhone SE (320x568)
     [THANH KEO] /files   <DIV> h=256 cuonThem=2746px | min-h-0 flex-1 overflow-auto p-3 pb-24
     [DOC]       /files   docH=900 vh=568 -> dai hon 332px
     [NGANG]     /files   docSW=412/320 over=true
```

### Chứng minh test KHÔNG rỗng (bắt buộc làm)
Tạm **gỡ** `no-scrollbar` khỏi `FilesView.vue` rồi chạy lại:

```
=== 105 kiểm tra, 7 lỗi ===
FAIL × 7 thiết bị — đều báo [THANH KEO] /files <DIV> cuonThem=1354..2746px
```

Khôi phục lại → **105 kiểm tra, 0 lỗi**. Tức là test mới **thực sự bắt được bug**,
không phải chỉ tăng số cho đẹp.

### Hồi quy sau khi thêm
| Test | Kết quả |
|---|---|
| `sweep.mjs` (đã mở rộng) | **105/105, 0 lỗi** |
| `flow3` / `flow5` / `flow13` | 12/12 · 17/17 · 14/14 |
| `webkit8p.mjs` | **0 vùng lộ thanh kéo** |
| `vscroll.mjs` (8 thiết bị) | 56 đo, 0 trang dài hơn khung |

### Lưu ý khi dùng
- Sweep vẫn chạy **Chromium**. Chromium **không** hiện overlay scrollbar nên phép đo
  "thanh kéo" dựa vào **class `no-scrollbar`** (dấu hiệu tĩnh), không dựa vào ảnh.
  Muốn kiểm **hình ảnh thật** của Safari vẫn phải dùng `webkit8p.mjs`.
- Ngưỡng `>= 8px` cho `scrollHeight - clientHeight`: vùng cuộn ngắn hơn 8px coi như
  không đáng kể. Nếu cần khắt khe đổi về `>= 1`.

---

## 6. Việc tiếp theo (ưu tiên)

0. ~~4 tính năng mới~~ ✅ — tìm kiếm toàn cục (§5u), upload cả thư mục (§5v),
   Quick Look (§5w), **hạn dùng link chia sẻ (§5x)**. Còn: **push 4 commit lên
   `drivecloudv2` master** (`5b905c7`, `3a5c9d8`, `ccf5782`, + commit share expiry).

1. ~~Office/PDF viewer~~ ✅ (mục 5)
2. ~~Test 13 luồng~~ ✅ (mục 5b — 203/203)
3. ~~Thanh tiêu đề các mục~~ ✅ (mục 5c)
4. ~~Khung ngoài sidebar + topbar~~ ✅ (mục 5d)
5. ~~Remote / Torrent / yt-dlp~~ ✅ (mục 5e)
6. ~~Media + GDrive~~ ✅ (mục 5f)
7. ~~Tìm kiếm / list-grid / kéo-thả~~ ✅ (mục 5g)

**Đã phủ hết các luồng chính.** Việc còn lại:
- ~~Cài `yt-dlp` + `ffmpeg` rồi chạy lại `flow10`~~ ✅ (mục 5h — 22/22)
- ~~Bật torrent + test thật~~ ✅ (mục 5i — 34/34, sửa 2 bug thật)
- ~~Audit chuyên sâu toàn luồng~~ ✅ (mục 5j — sửa 2 bug SSRF, thêm 24 test Go)
- ~~Sửa `bob` có `password_hash` rác~~ ✅ (mục 5k — reset cả 2 user, giữ api_key)
- ~~Gom binary vào project~~ ✅ (mục 5l — `.run/bin` 463 MB, sửa `--ffmpeg-location`)
- ~~Sửa Dockerfile~~ ✅ (mục 5m — 3 stage, build `web-next`, thêm `.dockerignore`)
- **Chạy `docker build` thật** — Docker Desktop không khởi động được trong phiên trước,
  nên mới chỉ mô phỏng từng stage. Đây là việc **bắt buộc** trước khi deploy.
- **Đổi mật khẩu admin** — hiện là `audit-temp-2026` đã lộ trong chat (user chưa cần).
- `.run/bin` đã đủ bộ (yt-dlp, aria2c, ffmpeg, ffprobe) nhưng **bị gitignore** —
  máy khác không có sẵn; image Docker tự cài lấy nên không cần commit.
- Dọn `.run/fmt/` và các `.mjs` không cần; **giữ `sweep.mjs` + `flow1..13.mjs`** để regression.
- (Khi user yêu cầu) Deploy v2 lên Oracle qua Docker `drive:v7`.

## 7. Trạng thái dữ liệu hiện tại

- DB `.run/data/database.db`: **155 file active**, **0 trash**, **0 share**,
  `pragma integrity_check = ok`. Toàn bộ file test (Office, ảnh, torrent, yt-dlp) đã dọn
  sau các phiên 5h/5i.
- `child_accounts`: `bob`, `testuser-voi-ten-cuc-ky-dai-...` (của user, giữ nguyên).
- Settings: `webdav_enabled` / `s3_enabled` / `upload_api_enabled` = **false** (đúng baseline).
- **Share link của user đã về 0** — trước đây có `banh-chuoi-fb-...mp4`; file gốc vẫn còn
  trong `/`, chỉ share bị thu hồi. Nếu cần share lại thì tạo mới.
- `.run/data/temp/` chỉ còn `webdav/`, **không còn** thư mục `torrent_*` nào.

## 8. Bẫy cần nhớ

- **`go build` sau mọi `npm run build`** — nếu không, giao diện không đổi.
- Kiểm tra bundle khớp: `curl -s localhost:8091/ | grep -o 'index-.*\.js'` phải có trong `web-next/dist/assets/`.
- CSS Tailwind `@layer utilities`: `bottom-20` (utility) **thắng** `.fab-upload{bottom:...}` → tránh đặt trùng thuộc tính.
- Không dùng `!important` lung tung; ưu tiên class riêng.
- Playwright: route là `/files` (KHÔNG phải `/v2/files`); login ở `/v2/login`.
- **Viewer + `v-if`/`v-else`**: phần tử DOM nằm trong nhánh `v-else` chỉ tồn tại sau
  khi cờ điều kiện đổi. Muốn thao tác DOM ngay (canvas, ref...) phải
  `await nextTick()` sau khi bật cờ. Đây là gốc lỗi PDF 300x150.
- **Không nuốt lỗi**: `catch {}` rỗng làm bug vô hình. Luôn `console.error`.
- File test Office: dùng `.run/fmt/test-border.docx` khi cần kiểm tra viền bảng
  (`python-docx` mặc định không có `tblBorders`).
- **DOCX/XLSX/PPTX cũng có magic `504b0304`** vì bản thân chúng là file ZIP. Muốn
  kiểm "file lẻ không bị nén" phải chọn ảnh/video, không chọn file Office.
- **Mobile ẩn nhãn nút bằng CSS** (`hidden sm:inline`) → `innerText` rỗng. Tìm nút
  bằng `aria-label`/`title`, không dùng `has-text`.
- **`devices['iPad mini']` cho viewport 1280×720**, không phải 768×1024 — rơi vào
  layout desktop. Và nó **không** bật `hasTouch` → `touchscreen.tap` báo lỗi.
- Chuẩn chạm tối thiểu **44 px**; dùng `min-h-11` cho nút mobile thay vì `!h-8`.
- **Playwright mất locator khi nhãn đổi**: nút Download đổi thành "Zipping..." sau khi
  bấm → `locator('button:has-text("Download")')` hết khớp. Giữ tham chiếu element
  (`window.__dl`) rồi đọc thuộc tính.
- Nút tải của một dòng nằm trong menu **Actions** (hover mới hiện), nhãn
  "Download Folder (.zip)" / "Download file" — không phải nút trên dòng.
- Không bao giờ để token GitHub vào `.git/config` (dùng inline).
- Server Oracle: `ssh ubuntu@hamhamdodo272`, app `/home/ubuntu/drive-new`, container `drive`. **Hiện KHÔNG dùng.**
- **3 binary phụ mặc định `disabled`**: `YTDLP_PATH`, `FFMPEG_PATH`, `TORRENT_PATH`. Không
  set env → tính năng tắt và API trả 503. Xem mục 2 và 5h/5i.
- **Torrent dùng `aria2c` ngoài**, không phải thư viện Go — image Docker phải có binary này.
- **Field form của torrent là `input`**, KHÔNG phải `magnet`. Đây là gốc của một test “pass giả”
  kéo dài nhiều phiên (đã sửa trong `flow10.mjs`).
- **Task terminal bị lọc khỏi `/api/tasks`** (`done`/`error`/`cancelled`) — cố ý, để không
  rehydrate task cũ sau reload. Vì thế không thể thấy lỗi qua endpoint này; phải xem log
  hoặc chạy lại thao tác. Đừng “sửa” thành trả cả task terminal.
- **Upload file lớn rất chậm** (~200–400 KB/s ví dụ): 276 MB ≈ **11 phút**. Test phải chờ
  `message_id` xuất hiện trong DB, hoặc chờ `phase` đổi; **không** chờ `done` theo status.
- **Test “task kẹt”** phải so `progress` ở 2 thời điểm (≥10s), không đoán theo status —
  task đang upload thật vẫn có status `telegram` nhưng tiến độ tăng đều.

## 9. Lệnh kiểm tra nhanh

| Test | Kết quả |
|---|---|
| `Node` Go: `go vet ./...` + `go test ./...` | pass (api, tgclient, utils) |
| 13 luồng Playwright | **221 pass, 0 fail** |
| Responsive sweep (**ngang + dọc + thanh kéo**) | **105, 0 lỗi** |
| Safari/WebKit trên iPhone 8 Plus | **0 vùng lộ thanh kéo** |
| `flow10` (torrent/yt-dlp bật) | **34/34** |

```bash
# Test Go (11 file test)
go vet ./... && go test ./...

# Toan bo luong (moi luong tu dang nhap rieng)
for i in 1 2 3 4 5 6 7 8 9 11 12 13; do node .run/ui/flow$i.mjs | tail -1; done

# Luong 10 can server BAT ytdlp+torrent (xem muc 2)
node .run/ui/flow10.mjs

# Quet responsive: tran NGANG + cuon DOC + vung lo thanh keo (muc 5ad)
node .run/ui/sweep.mjs

# BAT BUOC sau moi thay doi CSS/overflow: kiem tra tren engine SAFARI (muc 5ac)
# Chromium KHONG tai hien duoc loi thanh keo cua iOS -> se luon pass gia
npx playwright install webkit        # chi lan dau, 62 MB
node .run/ui/webkit8p.mjs            # ky vong: "Vung cuon HIEN thanh keo (loi that): 0"

# Do chieu doc tren 8 thiet bi (iPhone SE..iPad mini) - muc 5ac
node .run/ui/vscroll.mjs             # ky vong: "0 trang dai hon khung"
```

### Vì sao phải chạy CẢ webkit8p.mjs

`waitForTimeout` và `overflow` khác nhau giữa engine:

- **Chromium**: ẩn overlay scrollbar, tôn trọng `scrollbar-width: none`
  → **luôn xanh** dù code thiếu `no-scrollbar`.
- **WebKit (Safari iOS)**: chỉ hiểu `::-webkit-scrollbar`
  → **lộ thanh kéo** nếu quên class.

Đây chính là lý do bug §5ac sống sót qua 105/105 xanh nhiều phiên. **Đừng bỏ bước WebKit.**
