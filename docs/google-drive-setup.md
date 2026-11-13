# Hướng dẫn cấu hình Google Drive import

Tính năng: **Remote Upload → tab Google Drive** (import) và **Settings → Google Drive** (cấu hình).

Import sẽ copy **toàn bộ folder Drive** (đệ quy, giữ cấu trúc cây, kể cả folder rỗng) về Drive OS.

---

## Bước 1 — Tạo project trên Google Cloud Console

1. Vào https://console.cloud.google.com/
2. Đăng nhập bằng tài khoản Google có quyền với folder cần import.
3. Góc trên trái → chọn dropdown project → **New Project**
4. Đặt tên (ví dụ `drive-os-import`) → **Create** → chờ vài giây → chọn project vừa tạo.

## Bước 2 — Bật Google Drive API

1. Menu trái → **APIs & Services** → **Library**
2. Tìm `Google Drive API`
3. Bấm **Enable**

## Bước 3 — Cấu hình OAuth consent screen

1. **APIs & Services** → **OAuth consent screen**
2. Chọn **External** → **Create**
3. Điền:
   - App name: `Drive OS`
   - User support email: email của bạn
   - Developer contact email: email của bạn
4. **Save and Continue**
5. Trang **Scopes** → bỏ qua, **Save and Continue**
6. Trang **Test users** → **Add users** → thêm chính email Google của bạn
   > ⚠️ Quan trọng: nếu app ở chế độ *Testing*, chỉ email trong danh sách này mới kết nối được.
7. **Save and Continue** → **Back to Dashboard**

## Bước 4 — Tạo OAuth Client

1. **APIs & Services** → **Credentials**
2. **+ Create Credentials** → **OAuth client ID**
3. Application type: **Web application**
4. Name: `Drive OS Web`
5. Mục **Authorized redirect URIs** → **Add URI** → dán chính xác:

```
http://localhost:8091/api/gdrive/oauth/callback
```

> Dùng đúng host + port bạn thực sự truy cập. Nếu mở bằng `127.0.0.1` thì phải dùng
> `http://127.0.0.1:8091/...` — Google phân biệt hai host này. Nếu chạy sau domain/tên miền,
> dùng `https://<domain>/api/gdrive/oauth/callback`.
>
> Muốn dùng cả hai thì thêm cả hai URI.

6. **Create**
7. Popup hiện ra → copy **Client ID** và **Client Secret**

## Bước 5 — Nhập vào Drive OS

1. Mở Drive OS → **Settings** → tab **Google Drive**
2. Dán **Client ID**, **Client Secret**
3. Ô **Redirect URI** đã tự điền sẵn — kiểm tra khớp với URI ở Bước 4
4. Bấm **Save**

Trạng thái sẽ chuyển thành **Config complete**.

## Bước 6 — Kết nối

1. Vẫn ở trang đó → bấm **Connect Google Drive**
2. Chọn tài khoản Google
3. Màn hình cảnh báo "Google hasn't verified this app" → bấm **Advanced** → **Go to Drive OS (unsafe)**
   > Bình thường: app tự tạo chưa qua verification của Google. Bạn là chủ app nên an toàn.
4. Đồng ý quyền **xem Google Drive** (chỉ đọc)
5. Quay về Drive OS, trạng thái thành **Connected**

## Bước 7 — Import

1. Mở folder trên Google Drive, copy URL dạng:
   ```
   https://drive.google.com/drive/folders/1AbCdEfGhIjKlMnOp
   ```
2. Drive OS → **Remote Upload** → tab **Google Drive**
3. Dán URL, chọn thư mục đích
4. Bấm **Start Import**

Tiến trình hiện ở danh sách task. Có thể huỷ giữa chừng.

---

## Cách khác: API key (chỉ folder công khai)

Nếu chỉ cần import folder đã chia sẻ **công khai** ("Anyone with the link"):

1. **APIs & Services** → **Credentials** → **+ Create Credentials** → **API key**
2. Copy key
3. Drive OS → **Settings** → **Google Drive** → mục **API key** → dán → **Save**

Ưu điểm: nhanh, không cần OAuth.
Nhược điểm: **không truy cập được folder private**, và không hiện trong "Shared with me"
trừ khi đã share công khai.

---

## Xử lý sự cố

| Lỗi | Nguyên nhân | Cách sửa |
|---|---|---|
| `invalid_client` | Client ID sai / chưa lưu đúng | Kiểm tra lại Client ID ở Bước 4 |
| `redirect_uri_mismatch` | URI ở Bước 4 không khớp chính xác | So lại từng ký tự, kể cả `http` vs `https`, `localhost` vs `127.0.0.1`, có/không dấu `/` cuối |
| `access_blocked` / `403` | Email không nằm trong Test users | Thêm email ở Bước 3.6 |
| `gdrive_auth_not_configured` | Chưa lưu config hoặc chưa Connect | Làm Bước 5 và 6 |
| Import chạy nhưng thiếu file | File thuộc Shared Drive chưa cấp quyền | Đảm bảo tài khoản kết nối có quyền đọc Shared Drive đó |
| Token hết hạn sau 7 ngày | App ở chế độ *Testing* | Google giới hạn refresh token 7 ngày với app chưa publish. Vào lại **Connect** để cấp lại, hoặc publish app (Bước 3 → **Publish App**) |

---

## Ghi chú kỹ thuật

- Scope yêu cầu: `https://www.googleapis.com/auth/drive.readonly` — **chỉ đọc**, không sửa/xoá Drive của bạn.
- Access token tự refresh (buffer 60 giây trước khi hết hạn).
- Hỗ trợ Shared Drives (`supportsAllDrives=true`).
- Giới hạn đệ quy: 10 cấp thư mục.
- Có pagination + retry/backoff khi bị rate limit.
- Credentials lưu trong bảng `settings` của database local, không gửi đi đâu khác.
