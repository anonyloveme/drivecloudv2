#!/usr/bin/env bash
#
# upgrade-v1-to-v2.sh — Nâng cấp từ Drive v1 lên v2 trên server (Linux/ARM64).
#
# Vì schema database của v2 GIỐNG HỆT v1 (không thêm/bớt bảng hay cột), việc
# nâng cấp chỉ là: dừng v1 -> sao lưu database + cấu hình -> thay binary -> chạy v2.
# Toàn bộ file, tài khoản, share link, passkey, session Telegram được giữ nguyên.
#
# Cách dùng (chạy trên server Oracle):
#   chmod +x upgrade-v1-to-v2.sh
#   ./upgrade-v1-to-v2.sh
#
set -euo pipefail

# ─── Cấu hình (đổi nếu bạn đặt khác) ───────────────────────────────────────
APP_DIR="${APP_DIR:-$(pwd)}"
DB_FILE="${DB_FILE:-$APP_DIR/database.db}"
BIN_OLD="${BIN_OLD:-$APP_DIR/telecloud}"          # binary v1 đang chạy
BIN_NEW="${BIN_NEW:-$APP_DIR/telecloud-v2}"       # binary v2 vừa tải về
PORT="${PORT:-8091}"
BACKUP_DIR="${BACKUP_DIR:-$APP_DIR/backups}"

# KHOÁ GIẢI MÃ — BẮT BUỘC phải giữ nguyên khi nâng cấp.
# Mọi setting nhạy cảm (api_id, api_hash, bot_tokens, gdrive_*, s3_*, upload_api_key)
# được lưu dạng "enc:v1:..." và chỉ giải mã được bằng đúng file này.
# Nếu mất/đổi key, app sẽ giải mã thất bại -> rơi vào Setup Mode và mất toàn bộ
# cấu hình Telegram/Drive dù database vẫn còn đó.
KEY_FILE="${KEY_FILE:-$APP_DIR/master.key}"

say()  { printf '\033[1;36m▸ %s\033[0m\n' "$*"; }
ok()   { printf '\033[1;32m✓ %s\033[0m\n' "$*"; }
warn() { printf '\033[1;33m! %s\033[0m\n' "$*"; }
die()  { printf '\033[1;31m✗ %s\033[0m\n' "$*" >&2; exit 1; }

# ─── 1. Kiểm tra ───────────────────────────────────────────────────────────
say "Kiểm tra môi trường"
[ -f "$BIN_NEW" ] || die "Không thấy binary v2: $BIN_NEW"
chmod +x "$BIN_NEW"
STAMP="$(date +%Y%m%d-%H%M%S)"

if [ -f "$DB_FILE" ]; then
  DB_EXISTS=1
  ok "Tìm thấy database v1: $DB_FILE ($(du -h "$DB_FILE" | cut -f1))"
else
  DB_EXISTS=0
  warn "Không thấy database — v2 sẽ tạo mới và bạn phải chạy setup lại"
fi

if [ -f "$KEY_FILE" ]; then
  ok "Tìm thấy master.key (khoá giải mã credentials)"
else
  warn "KHÔNG thấy $KEY_FILE — các cấu hình nhạy cảm sẽ không giải mã được."
  warn "Nếu v1 trên server dùng key ở chỗ khác, chạy lại với: KEY_FILE=/đường/dẫn/master.key ./upgrade-v1-to-v2.sh"
fi

# ─── 2. Sao lưu ────────────────────────────────────────────────────────────
mkdir -p "$BACKUP_DIR"
if [ "$DB_EXISTS" = "1" ]; then
  say "Sao lưu database"
  # Dùng .backup của sqlite3 để có bản sao nhất quán kể cả khi đang ghi.
  if command -v sqlite3 >/dev/null 2>&1; then
    sqlite3 "$DB_FILE" ".backup '$BACKUP_DIR/db-$STAMP.db'"
  else
    cp "$DB_FILE" "$BACKUP_DIR/db-$STAMP.db"
  fi
  ok "Đã lưu: $BACKUP_DIR/db-$STAMP.db"

  say "Kiểm tra tính toàn vẹn bản sao lưu"
  if command -v sqlite3 >/dev/null 2>&1; then
    RESULT="$(sqlite3 "$BACKUP_DIR/db-$STAMP.db" 'PRAGMA integrity_check;')"
    [ "$RESULT" = "ok" ] || die "Bản sao lưu hỏng: $RESULT"
  fi
  ok "Database hợp lệ"
fi

# Sao lưu khoá giải mã — thiếu file này thì không khôi phục được credentials
if [ -f "$KEY_FILE" ]; then
  cp "$KEY_FILE" "$BACKUP_DIR/master-$STAMP.key"
  ok "Đã lưu: $BACKUP_DIR/master-$STAMP.key"
fi

# ─── 3. Dừng v1 ────────────────────────────────────────────────────────────
say "Dừng v1"
if systemctl list-units --type=service --all 2>/dev/null | grep -qE 'telecloud|drive'; then
  SVC="$(systemctl list-units --type=service --all --no-legend 2>/dev/null | grep -oE '^[a-z0-9_-]*(telecloud|drive)[a-z0-9_-]*' | head -1)"
  if [ -n "${SVC:-}" ]; then
    systemctl stop "$SVC" || warn "Không dừng được $SVC"
    ok "Đã dừng service: $SVC"
  fi
else
  pkill -f "$(basename "$BIN_OLD")" 2>/dev/null && ok "Đã dừng tiến trình v1" || warn "Không có tiến trình v1 đang chạy"
  sleep 2
fi

# ─── 4. Thay binary ────────────────────────────────────────────────────────
say "Thay binary"
if [ -f "$BIN_OLD" ]; then
  mv "$BIN_OLD" "$BIN_OLD.v1-$STAMP"
  ok "Binary cũ đổi tên: $BIN_OLD.v1-$STAMP"
fi
mv "$BIN_NEW" "$BIN_OLD"
chmod +x "$BIN_OLD"
ok "Đã cài v2 vào: $BIN_OLD"

# ─── 5. Chạy v2 ────────────────────────────────────────────────────────────
say "Khởi động v2"
if [ -n "${SVC:-}" ]; then
  systemctl start "$SVC"
  sleep 3
  systemctl is-active --quiet "$SVC" && ok "Service $SVC đang chạy" || die "Service không khởi động được, xem: journalctl -u $SVC -n 50"
else
  cd "$APP_DIR"
  nohup "./$(basename "$BIN_OLD")" > "$APP_DIR/telecloud.log" 2>&1 &
  sleep 4
  ok "Đã chạy nền, log: $APP_DIR/telecloud.log"
fi

# ─── 6. Kiểm tra ───────────────────────────────────────────────────────────
say "Kiểm tra phản hồi"
for i in 1 2 3 4 5; do
  CODE="$(curl -s -o /dev/null -w '%{http_code}' --max-time 5 "http://127.0.0.1:$PORT/" || true)"
  if [ "$CODE" = "200" ]; then ok "Server trả 200 — nâng cấp thành công"; break; fi
  [ "$i" = "5" ] && die "Server không phản hồi (mã $CODE). Xem log rồi khôi phục: cp $BACKUP_DIR/db-$STAMP.db $DB_FILE"
  sleep 2
done

cat <<EOF

────────────────────────────────────────────────────────────
Hoàn tất nâng cấp v1 → v2.

  Database   : $DB_FILE (giữ nguyên dữ liệu)
  Khoá       : $KEY_FILE
  Sao lưu    : $BACKUP_DIR/db-$STAMP.db
  Binary cũ  : $BIN_OLD.v1-$STAMP
  Đăng nhập  : giữ nguyên tài khoản cũ

Nếu cần quay lại v1:
  cp $BACKUP_DIR/db-$STAMP.db $DB_FILE
  cp $BACKUP_DIR/master-$STAMP.key $KEY_FILE
  mv $BIN_OLD.v1-$STAMP $BIN_OLD

Lưu ý: mở trang web bằng Ctrl+Shift+R để xoá cache trình duyệt.
────────────────────────────────────────────────────────────
EOF
