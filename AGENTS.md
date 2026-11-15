# Drive v2 — Hướng dẫn cho AI

> **ĐỌC FILE NÀY TRƯỚC KHI LÀM BẤT CỨ ĐIỀU GÌ.**
> Đây là điểm neo cố định để phiên làm việc mới hiểu ngay đang ở đâu.
> Trạng thái chi tiết: **[docs/HANDOFF.md](docs/HANDOFF.md)** — đọc tiếp file đó.

---

## Dự án là gì

"Drive" — Telegram Cloud Storage. Go backend + Vue 3 SPA.

| Thư mục | Vai trò |
|---|---|
| `web-next/` | **Frontend v2 (Vue 3 + Vite + TS) — nơi làm việc chính** |
| `web/` | Frontend v1 (Vue 2 nhúng) — chỉ để tham chiếu, đừng sửa |
| `api/` | HTTP handlers, router |
| `tgclient/` | Upload/Telegram, backup |
| `database/` | SQLite + settings |
| `ws/` | WebSocket hub |
| `docs/HANDOFF.md` | **Trạng thái công việc chi tiết + việc đang làm dở** |
| `scripts/` | Script nâng cấp/rollback |

## Quy tắc bất di bất dịch

1. **Trả lời bằng tiếng Việt.**
2. **Không đổi thuật toán v1** trừ khi có bug thật và được user duyệt.
3. **Luôn `go build` sau `npm run build`** — `main.go` nhúng `web-next/dist` bằng `go:embed`. Quên bước này là giao diện không đổi.
4. **Server đích chỉ có 4 vCPU / 24 GB** — không thêm gì tốn CPU/RAM phía server. Render nên làm ở client.
5. **Không dùng SSH tới server production** cho tới khi user yêu cầu rõ ràng.
6. **Cập nhật `docs/HANDOFF.md` sau mỗi bước hoàn thành** — để kiến thức không mất khi hết phiên.
   Không chờ user nhắc. Ghi kèm: lệnh đã chạy, kết quả test (pass/total), bug đã sửa +
   nguyên nhân gốc, và bẫy mới gặp. Đặt mục mới theo thứ tự `5h`, `5i`, `5j`…

## Server production (đã đo thật, xem HANDOFF §5t)

```
Ubuntu 24.04.4 LTS, aarch64, 4 vCPU / 23 GB RAM
~/drive-new  — Docker compose, image drive:v6, container "drive"
              mount ./data:/app/data, port 127.0.0.1:8091
DỮ LIỆU: 58,934 file, 14 child, 21 tg_sessions, database.db 22 MB, master.key CÓ
Git: branch drive-rebuild, origin = github.com/anonyloveme/drivecloud1
```

- **Chạy Docker, KHÔNG phải systemd** → `scripts/upgrade-v1-to-v2.sh` không áp dụng được.
  Nâng cấp = `docker build -t drive:v8 .` rồi đổi `image:` rồi `docker compose up -d`.
- **Không bao giờ bỏ mount `./data`** và **luôn giữ `master.key`** (xem mục dưới).
- Đừng đụng container `telecloud-tunnel` / `desktop-nginx-1`.
- Docker build trên server phải là ARM64 (`docker build` mặc định đã đúng vì là native).

## Nâng cấp v1 → v2 (giữ nguyên dữ liệu)

Repo có sẵn `scripts/upgrade-v1-to-v2.sh` (có sao lưu) và `scripts/upgrade-inplace.sh`.
Chi tiết: `docs/check-and-deploy-arm64.md` §17, §20; đã kiểm chứng — `docs/HANDOFF.md` §5s.

- **BẮT BUỘC giữ `master.key`** cạnh database. Thiếu nó → app tự tạo key mới, không
  giải mã được `enc:v1:...`, rơi vào Setup Mode và mất toàn bộ cấu hình Telegram
  dù file còn nguyên. Đã tái hiện lỗi này bằng test.
- Schema v2 nâng cấp tại chỗ: `migrateSQLite()` chạy `ALTER TABLE ... ADD COLUMN`
  trong `DB.Exec` **không kiểm lỗi**, nên DB v1 dùng được trực tiếp, không cần
  chuyển đổi. Đã test: 155 file / 2 child / 21 settings giữ nguyên.
- Nếu server chạy **Docker**: không cần script, chỉ đổi `image:` rồi
  `docker compose up -d`. Nhưng **không được bỏ mount `./data`**.

## Chạy dev

```bash
cd web-next && npx vue-tsc --noEmit && npm run build && cd ..
go build -o telecloud-fresh.exe .
for pid in $(tasklist 2>/dev/null | grep -i telecloud | awk '{print $2}'); do taskkill //F //PID $pid; done
# 3 biến dưới đây mặc định là "disabled" — thiếu là YouTube/torrent tắt (503)
DATABASE_PATH=".run/data/database.db" THUMBS_DIR=".run/data/thumbs" TEMP_DIR=".run/data/temp" \
  YTDLP_PATH="$(pwd)/.run/bin/yt-dlp.exe" FFMPEG_PATH="$(which ffmpeg)" \
  TORRENT_PATH="$(pwd)/.run/bin/aria2c.exe" \
  nohup ./telecloud-fresh.exe > .run/server-2.log 2>&1 &
sleep 9 && curl -s -o /dev/null -w "%{http_code}\n" http://127.0.0.1:8091/
grep -E "FFmpeg|YouTube-DLP|Torrent" .run/server-2.log   # phải thấy 3 dòng Enabled
```

- Port **8091**. Login: `admin` / `audit-temp-2026`. Log: `.run/server-2.log`.
- Binary phụ: `.run/bin/yt-dlp.exe`, `.run/bin/aria2c.exe`; `ffmpeg` từ PATH.
- Test tràn ngang toàn thiết bị: `node .run/ui/sweep.mjs` (105 kiểm tra)
- Test remote/torrent/yt-dlp: `node .run/ui/flow10.mjs` (34 kiểm tra)
- Môi trường: Windows + git bash. Shell dùng cú pháp POSIX.

## Trạng thái hiện tại

Đã hoàn thành:
- **13 luồng test: 221 kiểm tra, 0 fail** (thêm 22 kiểm tra chọn file PC/mobile) + responsive **105 kiểm tra, 0 lỗi**.
- **10 file test Go** (`go vet` + `go test` sạch), gồm SSRF, torrent input, GDrive folder ID, share middleware.
- Office/PDF viewer (8 định dạng), Media player + phụ đề, ảnh.
- UI: thanh tiêu đề có màu theo mục, khung ngoài (sidebar + topbar) có bản sắc.
- **Tải YouTube thật** (yt-dlp + ffmpeg) và **torrent thật** (aria2c) — đã kiểm chứng end-to-end.
- **14 bug thật đã sửa**:
  1. PDF không render (race `nextTick` với DOM trong `v-else`).
  2. `OfficeViewer` thiếu CSS vue-office (bảng mất viền).
  3. yt-dlp tắt vẫn nhận task rồi chết ngầm → nay trả 503.
  4. `parseGDriveFolderID` nhận chuỗi rác làm ID → nay trả 400.
  5. `phase`/`GetActiveTasks` giữ task đã xong → spinner quay mãi.
  6. Mobile bulk buttons 26 px → 44 px, thiếu `aria-label`.
  7. Actions menu 36 px trên mobile → 44 px.
  8. `ShareDialog` tự tạo link khi mở dialog → không bao giờ chọn được hạn/mật khẩu.
  9. Click nhanh vào folder → nhảy thẳng 2 cấp (va chạm toạ độ khi danh sách vừa đổi).
  6. `handleGetProxyImage` SSRF mở → nay chặn IP nội bộ.
  7. `IsUnsafeIP` thiếu CGNAT `100.64.0.0/10`.
  8. Sidebar hiện mục ADMIN cho tài khoản con.
  9. `remote-upload` vào gốc tài khoản con trả 404.
 10. yt-dlp thiếu `--ffmpeg-location`.
 11. Dockerfile build `web/` (v1) thay vì `web-next/`.
 12. Torrent magnet không validate.
 13. Đặt tên folder torrent sai.
 14. `@click.stop` chặn click vào tên file → không chọn được.
 15. Shift+click chọn theo thứ tự **gốc**, không theo thứ tự **đã sắp xếp**.
 16. `docker run` tối giản chết ngay: `/app` của root, tiến trình nonroot → không tạo được DB.
 17. Tải nhiều mục gom cả ZIP vào RAM (`blob()`) → treo tab với file lớn.
 18. Nút hàng loạt cao 26px trên mobile (chuẩn chạm 44px).
 19. Nút hàng loạt chỉ có icon trên mobile, thiếu `aria-label`.
  6. `IsValidTorrentInput` nhận mọi chuỗi `magnet:` → nay đòi info-hash hợp lệ, 400.
  7. Tên folder torrent lấy theo đường dẫn temp → nay `Big Buck Bunny` đúng.
  8. **`/api/proxy/image` là SSRF mở** (chỉ dựa vào Content-Type) → nay 403 + `SafeHTTPClient`.
  9. **Dải CGNAT `100.64.0.0/10` không bị chặn** (Tailscale lọt qua) → nay chặn.
  10. **Sidebar hiện nhóm ADMIN cho tài khoản con** → nay ẩn, Settings chuyển sang Tools.
  11. **remote-upload vào root của tài khoản con trả 404** (so sánh nhầm với `/`) → nay 200.
  12. **yt-dlp thiếu `--ffmpeg-location`** → hỏng trên Docker khi ffmpeg ngoài PATH.
  13. **Dockerfile build `web/` (v1) trong khi `main.go` embed `web-next/dist`** →
      `docker build` hỏng / image UI rỗng. Nay 3 stage, build `web-next` bằng Node.
  14. **`@click.stop` trên tên/icon file chặn luôn click chọn trên PC** → chọn file
      rất khó. Nay chỉ stop khi là touch; thêm checkbox, "Chọn tất cả",
      và click lần 2 = mở.

Việc còn lại xem [docs/HANDOFF.md](docs/HANDOFF.md#6-việc-tiếp-theo-ưu-tiên).
Chưa phủ: GDrive import thật (cần OAuth + folder thật), image Docker Oracle (chưa deploy).
