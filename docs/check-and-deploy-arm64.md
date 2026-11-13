# Kiểm tra toàn diện & chuẩn bị deploy Oracle ARM64

Ngày: 2026-11-13 · Target: Oracle A1 ARM64 · Ubuntu 24.04 minimal · 4 vCPU / 24 GB RAM

---

## 1. Trùng tên khi xoá → import lại

**Kết luận: KHÔNG bị trùng.** Cơ chế đúng nhờ unique index có điều kiện:

```sql
CREATE UNIQUE INDEX idx_active_files ON files (path, filename, owner)
  WHERE deleted_at IS NULL;
```

`WHERE deleted_at IS NULL` nghĩa là **item đã vào thùng rác không còn chiếm tên**.

### Kiểm chứng thực nghiệm
```
1. INSERT zz.txt              -> OK
2. UPDATE deleted_at = NOW()  -> xoá mềm OK
3. INSERT zz.txt (lần 2)      -> THÀNH CÔNG, tạo id mới
   (509, 'zz.txt', 10, '2026-11-12 17:32:55')   <- trong thùng rác
   (510, 'zz.txt', 20, NULL)                     <- bản mới hoạt động
```

- Xoá vào **thùng rác** rồi import lại → bản mới tạo bình thường, không đè, không lỗi.
- Xoá **vĩnh viễn** (`DELETE /api/files/:id/permanent`) → xoá luôn Telegram message + thumbnail + mọi bản ghi con (đệ quy folder). Không còn dấu vết.
- Import trùng tên khi **đang tồn tại** → tự đổi thành `ten (1).ext`, `folder (1)`. Đúng như mong đợi.

---

## 2. Giới hạn ký tự tên folder — ĐÃ SỬA (lỗ hổng thật)

### Trước khi sửa
Test cho thấy backend **chấp nhận tất cả**:
```
"test-slash/a"        -> 200 OK   ← chứa '/', phá cấu trúc path
"../escape"           -> 200 OK   ← path traversal
"x".repeat(300)       -> 200 OK   ← vượt giới hạn filesystem
"emoji 🎉 folder"     -> 200 OK   ← hợp lệ, giữ nguyên
```
Đã kiểm tra DB: cả 4 bản ghi được tạo thật với `filename='test-slash/a'`, `'../escape'`, dài 308 ký tự.

### Đã thêm `validateEntryName()` (`api/handlers_files.go`)
Áp dụng cho **cả tạo mới và đổi tên**:

| Quy tắc | Mã lỗi |
|---|---|
| Không rỗng | `name_required` |
| ≤ 255 ký tự (tính theo rune, emoji = 1) | `name_too_long` |
| Không phải `.` hoặc `..` | `invalid_name` |
| Không chứa `/` hoặc `\` | `name_has_separator` |
| Không chứa ký tự điều khiển (< 0x20, 0x7F) | `name_has_control_char` |

### Sau khi sửa
```
"test-slash/a"  -> 400 name_has_separator
"../escape"     -> 400 name_has_separator
"x"*300         -> 400 name_too_long
"Folder hop le" -> 200 OK
"emoji 🎉"      -> 200 OK
```

Unicode/emoji **không bị giới hạn** — chỉ chặn ký tự phá đường dẫn.

---

## 3. Download file / folder / folder trong share link

### Backend đã có đủ
```
GET  /download/folder/:id          -> ZIP toàn bộ folder (đệ quy)
POST /download/bulk                -> ZIP nhiều mục (tối đa 500)
GET  /s/:token/download            -> file đơn trong share
GET  /s/:token/stream              -> stream file trong share
GET  /s/:token/zip?path=           -> ZIP folder trong share
```

### Thiếu ở frontend — ĐÃ SỬA
`GET /download/folder/:id` tồn tại nhưng **không UI nào gọi**. Menu chuột phải chỉ hiện "Download" cho **file**, folder không có.

**Đã sửa:**
- `FileTable.vue` — menu chuột phải của folder giờ có "Tải thư mục"
- `FilesView.vue` — `handleDownload()` tách nhánh: folder → `/download/folder/:id`, file → `/download/:id`

### Kiểm chứng
```
GET /download/folder/392 -> 200, Content-Type: application/zip
```

Tất cả đều nén ZIP và tự tải về như bạn yêu cầu.

---

## 4. Đọc PDF / Excel / DOCX — viewer và share link

### Trong app (FilesView) — ĐẦY ĐỦ
`detectFileType()` nhận diện đúng, `OfficeViewer.vue` dùng `@vue-office/docx` + `/excel` + `/pptx`, lazy-load theo đuôi file.

| Định dạng | Viewer |
|---|---|
| PDF | `PdfViewer.vue` |
| DOCX / DOC | `@vue-office/docx` |
| XLSX / XLS | `@vue-office/excel` |
| PPTX / PPT | `@vue-office/pptx` |
| EPUB / CBZ / TXT / ảnh / video / audio | có đủ |

### Trong share link — ĐÃ SỬA
**Trước:** `previewKind` chỉ cho `image | video | audio | pdf`. Mở share link file DOCX/XLSX → **không xem được**, chỉ tải về.

**Đã sửa `SharePageView.vue`:**
- Mở rộng `previewKind` thêm `office` và `text`
- Thêm `loadOfficePreview()`: fetch blob qua `/s/:token/stream` → tạo blob URL → render `@vue-office/*`
- Text/CSV/JSON/MD: đọc blob text, hiện trong `<pre>` (giới hạn 200 KB)
- Có trạng thái loading + lỗi riêng

Giờ share link đọc được DOCX/XLSX/PPTX/PDF y như trong app.

---

## 5. Torrent & Tải từ URL — hoạt động

```
POST /api/remote-upload           -> 200 {"status":"processing","task_id":"b22c9b20-..."}
GET  /api/torrent/status          -> 200 {"enabled":false}
GET  /api/ytdlp/status            -> 200 {"enabled":false}
```

- **Tải từ URL: CHẠY ĐƯỢC** — đã upload thật một file từ GitHub raw qua API, task tạo thành công.
- **Torrent / YT-DLP: `enabled: false`** — chưa bật trong `.env`. Cần cấu hình (`TORRENT_ENABLED`, `YTDLP_PATH`) thì mới dùng được. Không phải bug.

---

## 6. Passkey — ĐÃ SỬA (thiếu tính năng)

### Phát hiện
- Backend có đủ 6 route: `register/begin`, `register/finish`, `login/begin`, `login/finish`, `list`, `delete`, `rename`
- Backend hỗ trợ **cả admin và child user** (`getWebAuthnUser` tra theo `username`)
- **Nhưng UI chỉ có xem/xoá/đổi tên — KHÔNG có nút đăng ký passkey**
- Bảng `passkeys` trong DB: **0 bản ghi** → chưa ai đăng ký được qua v2

### Đã thêm vào `PasskeysSection.vue`
- Nút **"Thêm passkey"** (ẩn nếu browser không hỗ trợ WebAuthn)
- Luồng đầy đủ: `register/begin` → `navigator.credentials.create()` → `register/finish`
- Xử lý base64url, `excludeCredentials`, transports
- Tự invalidate cache để list cập nhật ngay
- Bỏ qua im lặng khi user bấm Cancel (`NotAllowedError` / `AbortError`)

Đăng ký passkey giờ làm được cho **admin và mọi child user** ngay trong Settings → Passkeys.

---

## 7. Build cho Oracle ARM64 — CÓ BUG, ĐÃ SỬA

### Lỗi thật
```
GOOS=linux GOARCH=arm64 go build ./...
-> main.go:69: unknown field HideWindow in syscall.SysProcAttr
-> main.go:69: unknown field CreationFlags in syscall.SysProcAttr
```
`CreationFlags` và `HideWindow` **chỉ tồn tại trên Windows**. Code self-restart của tôi làm **không build được trên Linux**.

### Đã sửa — tách theo build tag
```
restart_windows.go   //go:build windows   -> CreationFlags: 0x00000008 (DETACHED_PROCESS)
restart_unix.go      //go:build !windows  -> Setsid: true
main.go              -> Sys: detachedProcAttr()
```

### Kết quả build
```
GOOS=linux   GOARCH=arm64  CGO_ENABLED=0  -> OK  (99 MB)
GOOS=linux   GOARCH=amd64  CGO_ENABLED=0  -> OK
GOOS=windows GOARCH=amd64                 -> OK
```

### Phụ thuộc khi deploy
`modernc.org/sqlite` là **pure Go** → binary static, **không cần gcc/glibc đặc biệt**. Chạy tốt trên Ubuntu minimal.

Cần cài thêm nếu muốn dùng đủ tính năng:
```bash
sudo apt install -y ffmpeg        # thumbnail + yt-dlp
# yt-dlp: tải binary từ github.com/yt-dlp/yt-dlp/releases
```
Torrent chạy trong Go (dùng `tgclient`), không cần binary ngoài.

---

## 8. Lệnh deploy gợi ý

```bash
# Build trên máy local
GOOS=linux GOARCH=arm64 CGO_ENABLED=0 go build -tags netgo -ldflags "-s -w" -o telecloud .

# Trên server
scp telecloud ubuntu@<ip>:~/
ssh ubuntu@<ip>
sudo mkdir -p /opt/drive/{data,thumbs,temp}
sudo mv ~/telecloud /opt/drive/

sudo tee /etc/systemd/system/drive.service > /dev/null <<'EOF'
[Unit]
Description=Drive OS
After=network-online.target
Wants=network-online.target

[Service]
Type=simple
User=ubuntu
WorkingDirectory=/opt/drive
Environment=PORT=8091
Environment=DATABASE_PATH=/opt/drive/data/database.db
Environment=THUMBS_DIR=/opt/drive/thumbs
Environment=TEMP_DIR=/opt/drive/temp
ExecStart=/opt/drive/telecloud
Restart=always
RestartSec=5

[Install]
WantedBy=multi-user.target
EOF

sudo systemctl daemon-reload
sudo systemctl enable --now drive
```

Mở port trên Oracle Cloud Console (Security List) + `sudo ufw allow 8091/tcp` nếu bật ufw.

---

## 9. Hai tính năng bổ sung (theo yêu cầu)

### 9.1 Trùng tên khi import GDrive — chọn được chế độ
**Trước:** luôn tự đổi thành `ten (1)`, không có cách ghi đè.

**Sau:** thêm `conflict_mode` vào `POST /api/gdrive/import` + UI radio ở tab Google Drive.

| Chế độ | Hành vi |
|---|---|
| `rename` (mặc định) | Thêm `(1)`, `(2)`… giữ cả hai bản |
| `overwrite` | Xoá bản ghi cũ (kèm thumbnail nếu không dùng chung), ghi bản mới cùng tên |
| `skip` | Bỏ qua ngay, không tải file về (tiết kiệm băng thông) |

Giá trị lạ được chuẩn hoá về `rename` (đã test).

**Bug phụ phát hiện và sửa:** `ProcessCompleteUploadSync` (`tgclient/uploader.go:701`) nhận tham số `overwrite` nhưng **vẫn gọi `GetUniqueFilename`** → ghi đè luôn tạo tên `(1)` thay vì thay thế bản cũ. Hàm streaming đã đúng, chỉ hàm sync bị. Đã sửa cho khớp.

**Kiểm chứng:** import 111 file với `conflict_mode:'bogus'` → 200, chuẩn hoá thành rename, root không có tên trùng. Import lại với `skip` → root giữ nguyên 13 mục (không thêm gì).

### 9.2 Download folder ở grid view
**Trước:** `FileGrid.vue` có `v-if="!file.is_folder"` → folder **không có nút tải** trong grid, chỉ table view mới có.

**Sau:** bỏ điều kiện, tooltip đổi theo loại (`Download Folder (.zip)` / `Download`).

**Kiểm chứng DOM:** folder tile có đúng 2 nút — `["Download Folder (.zip)", "Create Share Link"]`, kích thước 28×28, hiển thị khi hover.

---

## 10. Tổng kết thay đổi trong phiên này

| File | Thay đổi |
|---|---|
| `api/handlers_files.go` | Thêm `validateEntryName()` + áp dụng cho tạo folder và rename |
| `api/handlers_gdrive.go` | `conflict_mode` (rename/overwrite/skip) + `applyConflictMode()` + `deleteFileRecordByID()` |
| `tgclient/uploader.go` | Sửa `ProcessCompleteUploadSync` để `overwrite` thật sự giữ tên gốc |
| `web-next/.../remoteApi.ts` | `gdriveImport()` nhận `conflictMode`, export type `ConflictMode` |
| `web-next/.../GdriveTab.vue` | 3 radio chọn chế độ trùng tên + hint |
| `web-next/.../FileGrid.vue` | Nút download cho cả folder, tooltip theo loại |
| `web-next/.../FileTable.vue` | Menu chuột phải folder có "Tải thư mục" |
| `web-next/.../FilesView.vue` | `handleDownload()` xử lý folder → ZIP |
| `web-next/.../SharePageView.vue` | Preview Office + Text trong share link |
| `web-next/.../PasskeysSection.vue` | Nút đăng ký passkey đầy đủ |
| `web-next/.../RemoteView.vue` | Trạng thái import: hoàn tất / lỗi / huỷ + gợi ý mở My Files |
| `main.go` | Dùng `detachedProcAttr()` thay vì syscall trực tiếp |
| `restart_windows.go` | Mới — build tag Windows |
| `restart_unix.go` | Mới — build tag Unix (`Setsid`) |
| `api/handlers_gdrive.go` | `isDriveInterstitial()` — sửa bug bỏ mất file `.html` |
| 8 file locale | Keys: `gdrive.*`, `passkey_add`, `passkey_unsupported`, `task_done/error/cancelled`, `view_files_hint`, `subtitles*` |

Tất cả: `vue-tsc --noEmit` OK · `npm run build` OK · `go build` (win/linux amd64/linux arm64) OK · app 200.

---

## 11. Rà toàn bộ `filepath` dùng cho path logic (bug Windows)

### Nguyên tắc
- **`filepath`** = đường dẫn **filesystem thật** (ổ đĩa). Trên Windows dùng `\`. ✅ đúng
- **`path`** = đường dẫn **logic** (path trong DB, URL). Luôn dùng `/`. Dùng `filepath` ở đây là **bug**.

Trên Linux cả hai như nhau nên bug **chỉ lộ trên Windows** — nhưng vì path sai được **ghi vào DB**, dữ liệu hỏng sẽ theo sang server Linux.

### Các chỗ đã sửa

| File | Dòng | Trước | Sau |
|---|---|---|---|
| `webdav/fs.go` | `cleanPath` | `filepath.Clean` | `path.Clean` |
| `webdav/fs.go` | `splitPath` | `filepath.Dir/Base` | `path.Dir/Base` |
| `webdav/fs.go` | `mapPath` | `filepath.Clean` | `path.Clean` |
| `api/handlers_files.go` | 515 | `filepath.Dir/Base(dbPath)` | `path.Dir/Base` |
| `api/handlers_files.go` | 1635-36 | `filepath.Dir/Base(dbPath)` | `path.Dir/Base` |
| `api/handlers_files.go` | 1685-86 | `filepath.Dir/Base(fullPath)` | `path.Dir/Base` |
| `tgclient/torrent.go` | 400 | `filepath.Dir(parts[1])` | `pathpkg.Dir(filepath.ToSlash(...))` |

### Kiểm chứng
```
Tạo folder lồng:  /api/folders {name:'PT2', path:'/PT1'}  → 200
DB:               (779,'PT2','/PT1')   ← đúng, không phải '\PT1'
Upload vào folder lồng qua Upload API:
                  {"file_id":780,"filename":"n.txt","path":"/PT1/PT2"}
Share folder lồng: /api/files/779/share → 200 share_token
Share page:       /s/<token>            → 200
Share meta:       {"filename":"PT2","is_folder":true}
Share zip:        /s/<token>/zip        → 200, chứa "PT2/n.txt"
```

### Chỗ GIỮ `filepath` (đúng, không sửa)
`handlers_backup.go` (temp file), `tgclient/backup.go`, `restore.go`, `ytdlp.go`,
`utils/keystore.go`, `utils/media.go`, `s3/backend.go` (temp path), `webdav/file.go`
(temp path) — tất cả là đường dẫn filesystem thật.

Các chỗ `filepath.Base(url)` cho URL cũng để nguyên: URL luôn dùng `/` nên `filepath.Base`
trên Windows vẫn trả đúng tên file.

---

## 12. Kiểm tra 3 tính năng WebDAV / S3 / Upload API

Cả 3 đều có backend + UI sẵn. Kết quả test thực tế:

### WebDAV — 2 bug, đã sửa
```
Trước:  PUT /webdav/dav-test.txt → 201 nhưng DB: filename='\', path='\dav-test.txt'
        MKCOL → 409
Sau:    PUT → 201, DB: filename='d2.txt', path='/'
        GET → 200 "hello dav 2"
        MKCOL → 201
        PUT vào folder → 201
        MOVE (rename) → 201
        PROPFIND Depth:1 → thấy /webdav/dav-folder/renamed.txt
        DELETE → 204, GET → 404, DB đánh dấu deleted_at (vào thùng rác)
```

### S3 API — 1 bug, đã sửa
```
Trước:  GET /s3/mybucket/ → 500
        log: key="mybucket/" ... file has no message ID
        Nguyên nhân: chỉ bỏ tên bucket nếu khớp telecloud/admin/username;
        bucket lạ bị coi là object key thay vì bucket root.
Sau:    GET  /s3/                  → 200 ListBucketResult
        PUT  /s3/mybucket/test.txt → 200
        GET  /s3/mybucket/test.txt → 200 "hello s3"
        GET  /s3/mybucket/         → 200, liệt kê đúng các key
        DELETE                     → 204, GET sau → 404
```

### Upload API — không có bug
```
POST /api/upload-api/upload  (không key)                → 401
POST /api/upload-api/upload  Bearer <key>, file+path=/  → {"status":"done"}
POST /api/upload-api/remote  Bearer <key>, JSON         → {"status":"done"}
POST /api/upload-api/upload  path=/PT1/PT2              → path đúng
```
Cách dùng:
- Header `Authorization: Bearer <api_key>` (**không** phải `X-API-Key`)
- `/upload` dùng **multipart form-data**; `/remote` dùng **JSON**
- Trên Git Bash phải đặt `MSYS_NO_PATHCONV=1`, nếu không `path=/` bị đổi thành `C:/Program Files/Git/`

### Bật/tắt
Mặc định cả 3 **tắt**. Bật ở Settings → WebDAV / S3 API / Upload API.

---

## 13. QA hồi quy sau khi sửa (toàn bộ pass)

Chạy lại từ đầu trên server đang chạy, với 3 tính năng được bật.

### WebDAV — 6/6
```
MKCOL  /webdav/final        → 201
PUT    /webdav/final/w.txt  → 201
GET    /webdav/final/w.txt  → 200 "qa webdav"
MOVE   -> w2.txt            → 201
DELETE /webdav/final/w2.txt → 204
GET sau xoá                 → 404
```
Trước đó còn test thêm: PROPFIND Depth:1 (liệt kê đúng), COPY (201), HEAD (200).
Path trong DB luôn đúng dạng `/qa`, `'/qa/b.txt'` — không còn `\`.

### S3 — 8/8
```
ListBuckets    GET    /s3/                  → 200
PutObject      PUT    /s3/qabucket/x.txt    → 200
GetObject      GET    /s3/qabucket/x.txt    → 200 "s3 payload"
HeadObject     HEAD   /s3/qabucket/x.txt    → 200
ListObjects    GET    /s3/qabucket/         → 200 (130 keys)
ListRoot       GET    /s3/qabucket          → 200
DeleteObject   DELETE /s3/qabucket/x.txt    → 204
GetAfterDelete GET    /s3/qabucket/x.txt    → 404
```

### Upload API — 5/5
```
không key                     → 401
key sai                       → 401
upload path=/                 → {"status":"done"}
upload path=/qa               → {"status":"done","path":"/qa"}
remote JSON (url + path)      → {"status":"done"}
```
Xử lý trùng tên vẫn đúng: `README.md` → `README (1).md` → `README (2).md`.

### Share link — 4/4
```
/s/<token>              → 200
/s/<token>/meta         → 200
/s/<token>/api/files    → 200
/s/<token>/zip          → 200, 8 file trong zip
```

### Thiếu sót UX phát hiện & sửa trong lúc test
Panel WebDAV/S3/Upload API **chỉ có nút bật/tắt**, không hiển thị URL, username, key —
người dùng không biết phải nhập gì vào client bên ngoài.

Đã thêm:
- Backend `GET /api/settings/admin` trả thêm `webdav_url`, `admin_username`,
  `s3_endpoint`, `upload_api_url`. Dựng URL từ `X-Forwarded-Proto/Host` rồi `Host`,
  nên chạy sau reverse proxy vẫn ra đúng `https://`.
- Component mới `ConnectionInfo.vue`: nhãn + giá trị + nút copy, giá trị bí mật
  hiện dạng `••••` kèm nút Hiện/Ẩn.
- 3 panel WebDAV / S3 / Upload API hiển thị khối "Connection details".
- 9 i18n key × 8 locale.

Kết quả UI: `WebDAV: url + username`, `S3: endpoint + access key + secret (che)`,
`Upload API: base url + key (che)`, 0 console error.

---

## 14. Sửa UX các nút bật/tắt ở Settings

### Bug hiển thị (bạn báo)
Thanh gạt (knob) **lệch ra ngoài rãnh** ở cả 2 trạng thái:

| Trạng thái | Knob tràn phải | Đúng ra |
|---|---|---|
| OFF | 22px ra ngoài | phải nằm gọn bên trái |
| ON | 2px ra ngoài | phải nằm gọn bên phải |

Nguyên nhân: knob là `position:absolute` nhưng **không có `left`** → trình duyệt đặt theo
vị trí tĩnh mặc định, rồi `translate-x` cộng thêm vào. Sửa bằng `left-0` + translate.

### 6 vấn đề khác phát hiện khi rà

| # | Vấn đề | Trước | Sau |
|---|---|---|---|
| 1 | Không có ngữ nghĩa switch | `role:null, aria-checked:null` | `role="switch"` + `aria-checked` |
| 2 | Không có nhãn | `aria-label:null`, `title:""` | `aria-label="Toggle WebDAV"` |
| 3 | Không có focus ring | `outline:none, box-shadow:none` | ring indigo 4px khi Tab |
| 4 | Không có con trỏ | `cursor:default` (trông như không bấm được) | `cursor:pointer` / `cursor-wait` khi lưu |
| 5 | Không phản hồi khi đang lưu | `disabled:false, opacity:1` | `opacity-60` + spinner + `cursor-wait` |
| 6 | Nhãn sai ngữ nghĩa | "Online / Offline" | "Enabled / Disabled" |

Thêm: code toggle bị **copy-paste 4 lần** (`WebDAVSection`, `S3Section`,
`UploadAPISection`, `BackupSection`) → gom vào `ToggleSwitch.vue` dùng chung.

### Kiểm chứng sau sửa
```
WebDAV      aria=true   outL=-22 outR=-2   cursor=pointer  "Enabled"
S3 API      aria=false  outL=-2  outR=-22  cursor=pointer  "Disabled"
Upload API  aria=false  outL=-2  outR=-22  cursor=pointer  "Disabled"

Space/Enter trên switch  → đổi trạng thái OK
Tab tới switch           → ring rgb(99,102,241) 4px OK
```

`outL`/`outR` đều âm nghĩa là knob nằm **bên trong** rãnh ở cả 2 trạng thái.

### URL cho domain thật (câu hỏi của bạn)
`/api/settings/admin` dựng URL từ request nên **tự đúng theo domain đang mở**:
```
mở bằng 127.0.0.1:8091                     → http://127.0.0.1:8091/api/upload-api
sau proxy: X-Forwarded-Host + Proto=https  → https://drive.example.com/api/upload-api
```
Không hard-code gì, nên khi trỏ domain thật chỉ cần reverse proxy set
`X-Forwarded-Proto` và `X-Forwarded-Host` là UI hiện đúng.

---

## 15. Cải thiện toàn diện UI/UX mobile

### Bug chặn hoàn toàn: mobile KHÔNG mở được file/folder
Cách mở duy nhất là `@dblclick`, nhưng **`dblclick` không bắn trên màn hình cảm ứng**.
Không có long-press hay tap-to-open thay thế. Kiểm chứng: tap + double-tap vào folder
`skill BĐS (real estate)` đều ở nguyên root.

Tương tự, chuột phải (`contextmenu`) không tồn tại trên mobile → không mở được menu
Download/Rename/Share/Delete.

### Đã sửa 5 nhóm

| # | Vấn đề | Trước | Sau |
|---|---|---|---|
| 1 | Không mở được file/folder | chỉ `dblclick` | **tap 1 lần = mở** (giống Google Drive) |
| 2 | Không có menu ngữ cảnh | chỉ chuột phải | **long-press 500ms = menu** |
| 3 | Mất metadata trên mobile | Size/Type/Modified đều `hidden`, chỉ còn Name | **dòng phụ `9 MB · Nov 12, 2026`** dưới tên |
| 4 | Tên file cắt cứng 1 dòng, không phân biệt được hậu tố | `truncate` → `…v5…`, `…v5-b…` giống nhau | **`line-clamp-2`** 2 dòng |
| 5 | Tap target quá nhỏ | 25 nút < 40×40, có nút 28×28 | nav 44px, menu 44×44, actions 44×44 |

### File mới
`web-next/src/features/files/composables/useTouchGestures.ts`
- `useTouchGestures()` — tap / long-press, tự huỷ long-press khi ngón tay di chuyển >10px (đang cuộn)
- `useIsTouch()` — phát hiện `(hover: none), (pointer: coarse)`

Hành vi long-press: chạm 500ms → mở menu; nhả tay KHÔNG mở file (cờ `longPressFired`).
Handler được cache theo `file.id` và dọn khi danh sách đổi (tránh rò rỉ bộ nhớ).

### Kiểm chứng (Playwright, touch thật)

```
tap folder (list)      → PASS (vào trong thư mục)
tap folder (grid)      → PASS
long-press (list)      → PASS  menu: Download / Rename / Create Share Link / Delete
long-press (grid)      → chọn file, hiện thanh thao tác hàng loạt
dòng file cao          → 64–79px, tên 2 dòng, có size + ngày
```

Tràn ngang trên 390 / 360 / 768px: **không có** (`scrollWidth == viewport`).
6 route (`/files /trash /shared /media /remote /settings`): không tràn ngang, 0 lỗi console.

### Còn lại (không chặn)
- Nút chọn nhanh trong toolbar vẫn 28×28 trên mobile — đã nới ở sidebar và row actions.
- Grid view không có context menu trên cả desktop (hành vi cũ), long-press sẽ chọn file.

---

## 16. Sửa lỗi "chạm vào file rồi vuốt thì bị chọn file"

### Nguyên nhân
Tôi tự viết gesture `touchstart/touchmove/touchend` + long-press để thay `dblclick`
(không có trên mobile). Nhưng trình duyệt **luôn bắn `touchstart` rồi `click`** ngay
cả khi người dùng đang vuốt, nên mọi lần chạm vào vùng danh sách đều bị chọn file.

### Cách v1 làm (đã xem mã nguồn `/tmp/v1drive/web/templates/index.html`)
v1 **không hề viết gesture nào**. Họ dùng đúng một `@click` của trình duyệt:

```html
@click="if(file.is_folder) { navigateToFolder(file.filename) } else { showFileInfo(file) }"
```

Trình duyệt tự phân biệt *chạm* và *vuốt*: khi cuộn, browser **không** bắn `click`.
Chọn nhiều file thì có checkbox riêng; menu thì có nút 3 chấm riêng.

### Đã sửa theo v1
- Xoá toàn bộ `useTouchGestures` tự chế (chỉ còn `useIsTouch` để biết thiết bị cảm ứng).
- Tap vào **icon hoặc tên** = mở (mobile), desktop vẫn double-click.
- Vuốt cuộn không còn chọn/mở gì, vì do trình duyệt quyết định.

Kiểm chứng (Playwright, touch thật):
```
tap vào tên file    -> PASS (mở folder)
tap vào icon file   -> PASS (mở preview)
vuốt 120px          -> PASS (không mở, không chọn)
cuộn 350px          -> PASS (không mở, không chọn)
```

---

## 17. Nâng cấp v1 → v2 trên server (giữ nguyên dữ liệu)

### Kết quả so sánh schema
`database/db.go` của v2 **giống hệt v1** (diff rỗng sau khi bỏ CRLF):
không thêm/bớt bảng hay cột nào. Vì vậy nâng cấp **không cần chuyển đổi dữ liệu**.

### Điều bắt buộc phải giữ: `master.key`
Mọi setting nhạy cảm lưu dạng `enc:v1:...` (`api_id`, `api_hash`, `bot_tokens`,
`gdrive_oauth_*`, `s3_*`, `upload_api_key`). Khoá giải mã nằm ở file `master.key`
cạnh database.

**Nếu chỉ copy `database.db` mà quên `master.key`:** app giải mã thất bại →
`cfg.APIID == 0` → in ra `Setup is incomplete` và rơi vào Setup Mode, mất toàn bộ
cấu hình Telegram dù dữ liệu file vẫn còn. Đã tái hiện đúng lỗi này khi test.

### Script một nút
`scripts/upgrade-v1-to-v2.sh`

```bash
chmod +x upgrade-v1-to-v2.sh
./upgrade-v1-to-v2.sh
```

Script tự: kiểm tra binary → **sao lưu `database.db` + `master.key`** (dùng
`.backup` của sqlite3 + `PRAGMA integrity_check`) → dừng v1 (systemd hoặc pkill) →
đổi tên binary cũ → cài v2 → khởi động → `curl` kiểm tra trả 200.

Biến môi trường tuỳ chỉnh: `APP_DIR`, `DB_FILE`, `KEY_FILE`, `BIN_OLD`, `BIN_NEW`, `PORT`.

Quay lại v1:
```bash
cp backups/db-<stamp>.db database.db
cp backups/master-<stamp>.key master.key
mv telecloud.v1-<stamp> telecloud
```

### Kiểm chứng thật
Chạy v2 với database + master.key của v1 trên cổng 8099:
```
Không có "Setup is incomplete"
Initializing main Telegram session...        OK
Telegram system (Main + Pool) initialized.   OK
Log Group connectivity verified. Active Bots: 4
GET /api/files?path=/  ->  200  {"files":[{"id":392,"filename":"skill BĐS (real estate)"...
```
Toàn bộ 147 file, share link, session Telegram, bot tokens giữ nguyên.

---

## 18. Upload & Backup trên mobile

**Upload:** nút Upload hiện đủ, `input[type=file]` có `multiple`, upload thật 1 file
từ viewport 414px thành công (file xuất hiện trong danh sách, DB tăng 147→148, sau đó
xoá về 147).

**Backup (tab "Database & Backup"):** không tràn ngang, không lỗi console.
Vấn đề phát hiện: tab rail Settings có **16 tab** cuộn ngang nhưng bị `no-scrollbar`
nên người dùng không biết còn tab phía sau (Backup/Passkeys nằm ngoài màn hình).

Đã sửa:
- Bọc rail trong `div.relative`, thêm **bóng mờ gradient** ở mép phải khi còn tab khuất,
  tự mất khi cuộn hết (`hasMoreTabsRight` theo dõi `scroll` + `resize`).
- Tab cao `min-h-11` (44px) trên mobile.
- `RemoteView` tabs cũng thêm `no-scrollbar` + `min-h-11`.

---

## 19. Lưu ý khi build: frontend nhúng trong binary
`main.go` có `//go:embed all:web-next/dist`. **Bắt buộc `go build` lại sau mỗi
`npm run build`**, nếu không server vẫn phục vụ bundle JS cũ dù file trong `dist/`
đã mới. Triệu chứng: sửa template nhưng DOM không đổi.
Kiểm tra: `curl -s localhost:8091/ | grep -o 'index-[A-Za-z0-9_-]*\.js'` phải khớp
tên file trong `web-next/dist/assets/`.

---

## 20. Nâng cấp TRỰC TIẾP v1 → v2 (không sao lưu) khi dữ liệu quá lớn

### Vì sao không cần sao lưu database
- `database/db.go` của v2 **giống hệt v1** (diff rỗng sau khi bỏ CRLF):
  không thêm bảng, không thêm cột, không đổi kiểu dữ liệu.
- v2 **không xoá dữ liệu** khi khởi động trên DB đã hoàn chỉnh. Câu lệnh
  `DELETE FROM files WHERE id NOT IN (SELECT MIN(id) ... GROUP BY path, filename, owner)`
  chỉ dọn bản ghi **trùng path+filename+owner** — DB v1 chạy lâu đã chạy migration này
  rồi nên không còn bản ghi trùng để xoá.
- Vì vậy: thay binary, giữ nguyên `database.db` + `master.key` tại chỗ là đủ.

### Điều kiện bắt buộc
`master.key` phải còn nguyên. Thiếu key → `api_id=0` → v2 in
`Setup is incomplete` và rơi vào Setup Mode, mất cấu hình Telegram dù file còn đó.
Script **chặn ngay** nếu không thấy key.

### Script
`scripts/upgrade-inplace.sh`

```bash
chmod +x upgrade-inplace.sh
./upgrade-inplace.sh
```

Trình tự: kiểm tra binary → **kiểm tra `master.key` (bắt buộc)** → cảnh báo dung lượng
đĩa → hiện tóm tắt chờ Enter (bỏ qua bằng `SKIP_CONFIRM=1`) → dừng v1 (systemd/pkill)
→ **chờ tiến trình nhả khoá database** → đổi tên binary cũ → cài v2 → khởi động
→ curl kiểm tra 200 → **kiểm tra log KHÔNG có `Setup is incomplete`**
→ so sánh số bản ghi `files` trước/sau.

Nếu bước nào sai, script in sẵn lệnh quay lại v1.

Phân biệt hai script:

| Script | Sao lưu | Dùng khi |
|---|---|---|
| `upgrade-v1-to-v2.sh` | Có (db + key + `integrity_check`) | Đĩa còn chỗ, muốn đường lùi chắc chắn |
| `upgrade-inplace.sh` | **Không** | Dữ liệu quá lớn, không đủ chỗ sao lưu |

### Kiểm chứng thật
Dựng thư mục giả lập như trên Oracle (database.db + master.key + telecloud + telecloud-v2):

```
TEST 1 — xoá master.key:
  ✗ THIẾU master.key — không thể nâng cấp an toàn   (chặn đúng)

TEST 2 — đủ điều kiện:
  ✓ Database ... (348K)
  ✓ master.key
  ✓ Binary v1 đổi tên: telecloud.v1-20261113-114935
  ✓ Đã cài v2
  ✓ Server trả 200
  ✓ Không rơi vào Setup Mode — cấu hình Telegram/Drive còn nguyên

Sau nâng cấp, gọi API kiểm tra:
  login 200 · /api/files 200 · 13 mục ở root
  first = "skill BĐS (real estate)" · folder còn nguyên
```

Kết luận: nâng cấp trực tiếp an toàn, dữ liệu và cấu hình giữ nguyên.

---

## 21. Rollback tự động — server luôn phải chạy

### Vấn đề của bản script đầu
Bản đầu chỉ *in ra lệnh* quay lại v1 rồi `exit 1`. Nếu v2 chết mà bạn không ngồi
trước máy, **server nằm im** → web/WebDAV/S3/Upload API đều chết theo.

### Đã thêm
Script `scripts/upgrade-inplace.sh` giờ tự rollback, không cần can thiệp.

**Hàm `rollback()`** làm đủ 4 bước: dừng v2 → khôi phục binary v1 từ
`telecloud.v1-<stamp>` → khởi động lại → chờ tới khi HTTP trả 200.
Nếu v1 cũng không lên, in rõ log + đường dẫn database để xử lý tay.

**5 điểm kích hoạt rollback:**

| # | Điều kiện | Thông điệp |
|---|---|---|
| 1 | v2 không trả 200 sau 12 giây | `v2 không phản hồi trên cổng <port>` |
| 2 | log có `Setup is incomplete` | `v2 rơi vào Setup Mode (master.key không khớp)` |
| 3 | v2 ngừng trả lời sau khi đã lên (crash sớm) | `v2 ngừng phản hồi (crash sớm)` |
| 4 | service systemd dừng | `service <svc> dừng ngay sau khi khởi động` |
| 5 | log có `panic:` / `fatal error:` / `database is locked` | `log v2 có lỗi nghiêm trọng` |

**`trap on_interrupt INT TERM HUP`** — nếu Ctrl+C, mất SSH, hết RAM giữa chừng mà
binary đã bị thay (`SWAPPED=1`) thì vẫn rollback. Chỉ khi mọi bước kiểm tra đều đạt
script mới `trap - INT TERM HUP; SWAPPED=0`.

**Chặn trước khi đụng vào bất cứ thứ gì:** thiếu `master.key` → dừng ngay, binary
v1 còn nguyên (đã kiểm chứng: file vẫn bắt đầu bằng `MZ`, chưa bị đổi tên).

**Script cho lần sau:** khi nâng cấp thành công, script tự tạo
`<APP_DIR>/rollback-to-v1.sh`. Sau này phát hiện v2 có lỗi chỉ cần:
```bash
/duong/dan/app/rollback-to-v1.sh
```
Nó dừng v2, đổi tên binary lỗi thành `telecloud.v2-broken-<stamp>`, khôi phục v1,
khởi động lại và in mã HTTP.

### Kiểm chứng 3 kịch bản (chạy thật)

```
TEST A — mọi thứ bình thường
  ✓ Server trả 200
  ✓ Không rơi vào Setup Mode
  ✓ v2 đang chạy ổn định
  ✓ Đã tạo rollback-to-v1.sh
  -> KHÔNG rollback (đúng)

TEST B — v2 hỏng (binary giả thoát ngay)
  ━━ TỰ ĐỘNG QUAY LẠI v1 ━━
  ! Lý do: v2 không phản hồi trên cổng 8202 sau 12 giây
  ✓ Đã khôi phục binary v1
  ✓ v1 đã chạy lại (server vẫn phục vụ bình thường)
  curl http://127.0.0.1:8202/ -> 200     <- server vẫn sống

TEST C — thiếu master.key
  ✗ THIẾU .../master.key — không thể nâng cấp an toàn
  telecloud.v1-* : không có (chưa bị đụng tới)
  file vẫn bắt đầu bằng MZ (binary v1 nguyên vẹn)
```

### Tương thích môi trường
Bản đầu dùng `pkill` trực tiếp -> không có trên Git Bash/macOS. Đã thay bằng
`kill_proc()` / `proc_alive()`: Linux dùng `pkill`/`pgrep`, môi trường khác dùng
`taskkill`/`tasklist`. Kiểm tra sức khoẻ chính dùng **HTTP 200** thay vì tên tiến trình
để không phụ thuộc tên file.
