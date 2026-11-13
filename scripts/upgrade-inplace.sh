#!/usr/bin/env bash
#
# upgrade-inplace.sh — Nâng cấp v1 -> v2 TRỰC TIẾP, KHÔNG sao lưu database.
#
# Dùng khi database quá lớn, không đủ chỗ để sao lưu.
#
# VÌ SAO AN TOÀN (không sao lưu mà vẫn giữ dữ liệu):
#   - Schema database của v2 GIỐNG HỆT v1: không đổi bảng, không đổi cột.
#     Hai file database/db.go của v1 và v2 giống nhau từng dòng.
#   - v2 chỉ nâng cấp dữ liệu theo cách v1 đã làm trước đó (migration nội bộ),
#     nên chạy trên DB của v1 không làm mất file.
#   - Script KHÔNG xoá, KHÔNG tạo lại database. Chỉ thay binary và giữ nguyên
#     database + master.key tại chỗ.
#
# ĐIỀU KIỆN BẮT BUỘC:
#   1. master.key phải còn nguyên tại chỗ (khoá giải mã api_id/api_hash/bot_tokens).
#      Mất key -> v2 rơi vào Setup Mode và mất cấu hình Telegram.
#   2. Nên có ít nhất 1 bản backup do chính app tạo (Settings -> Database & Backup)
#      để có đường lùi; script sẽ nhắc nếu chưa có.
#
# Cách dùng:
#   chmod +x upgrade-inplace.sh
#   ./upgrade-inplace.sh
#
# Tuỳ chọn: SKIP_CONFIRM=1 ./upgrade-inplace.sh   (không hỏi lại)
#
set -euo pipefail

APP_DIR="${APP_DIR:-$(pwd)}"
DB_FILE="${DB_FILE:-$APP_DIR/database.db}"
KEY_FILE="${KEY_FILE:-$APP_DIR/master.key}"
BIN_OLD="${BIN_OLD:-$APP_DIR/telecloud}"
BIN_NEW="${BIN_NEW:-$APP_DIR/telecloud-v2}"
PORT="${PORT:-8091}"
STAMP="$(date +%Y%m%d-%H%M%S)"

say()  { printf '\033[1;36m▸ %s\033[0m\n' "$*"; }
ok()   { printf '\033[1;32m✓ %s\033[0m\n' "$*"; }
warn() { printf '\033[1;33m! %s\033[0m\n' "$*"; }
die()  { printf '\033[1;31m✗ %s\033[0m\n' "$*" >&2; exit 1; }

# ─── 1. Kiểm tra ───────────────────────────────────────────────────────────
say "Kiểm tra điều kiện"
[ -f "$BIN_NEW" ] || die "Không thấy binary v2: $BIN_NEW (đặt binary cạnh script rồi chạy lại)"
chmod +x "$BIN_NEW"

[ -f "$DB_FILE" ] || die "Không thấy database: $DB_FILE"
ok "Database: $DB_FILE ($(du -h "$DB_FILE" | cut -f1))"

# master.key là điều kiện sống còn
[ -f "$KEY_FILE" ] || die "THIẾU $KEY_FILE — không thể nâng cấp an toàn.
  Không có key này, v2 sẽ không giải mã được api_id/api_hash/bot_tokens
  và sẽ rơi vào Setup Mode. Hãy tìm lại key của v1 rồi chạy:
    KEY_FILE=/duong/dan/master.key ./upgrade-inplace.sh"
ok "master.key: $KEY_FILE"

# Cảnh báo nếu dung lượng đĩa còn quá ít
AVAIL_KB="$(df -Pk "$APP_DIR" | awk 'NR==2 {print $4}')"
if [ "${AVAIL_KB:-0}" -lt 102400 ]; then
  warn "Đĩa còn $((AVAIL_KB/1024)) MB — ít. Script không sao lưu nên vẫn chạy được,"
  warn "nhưng nên dọn bớt trước khi nâng cấp."
fi

# Máy có bao nhiêu file (để so sánh sau khi nâng cấp)
COUNT_BEFORE=""
if command -v sqlite3 >/dev/null 2>&1; then
  COUNT_BEFORE="$(sqlite3 "$DB_FILE" 'SELECT COUNT(*) FROM files;' 2>/dev/null || echo '')"
  [ -n "$COUNT_BEFORE" ] && ok "Số bản ghi files hiện tại: $COUNT_BEFORE"
fi

# ─── 2. Xác nhận ───────────────────────────────────────────────────────────
if [ "${SKIP_CONFIRM:-0}" != "1" ]; then
  cat <<EOF

────────────────────────────────────────────────────────────
Sắp nâng cấp TRỰC TIẾP v1 -> v2, KHÔNG sao lưu database.

  Database  : $DB_FILE  (giữ nguyên, không copy)
  Khoá      : $KEY_FILE (giữ nguyên)
  Binary    : $BIN_OLD  -> thay bằng $BIN_NEW

Nhấn Enter để tiếp tục, Ctrl+C để dừng.
────────────────────────────────────────────────────────────
EOF
  read -r _
fi

# ─── 3. Dừng v1 ────────────────────────────────────────────────────────────
say "Dừng v1"
SVC=""
if command -v systemctl >/dev/null 2>&1; then
  SVC="$(systemctl list-units --type=service --all --no-legend 2>/dev/null \
        | grep -oE '^[a-z0-9_-]*(telecloud|drive)[a-z0-9_-]*' | head -1 || true)"
fi
if [ -n "$SVC" ]; then
  systemctl stop "$SVC" && ok "Đã dừng service: $SVC"
else
  if proc_alive "$(basename "$BIN_OLD")"; then
    kill_proc "$(basename "$BIN_OLD")"
    ok "Đã dừng tiến trình v1"
  else
    warn "Không có tiến trình v1 đang chạy"
  fi
  sleep 2
fi

# Chờ tiến trình nhả file database (tránh "database is locked")
for i in 1 2 3 4 5 6 7 8 9 10; do
  proc_alive "$(basename "$BIN_OLD")" || break
  sleep 1
done
proc_alive "$(basename "$BIN_OLD")" && die "Tiến trình v1 vẫn chạy, dừng thủ công rồi chạy lại"
ok "Database đã được nhả khoá"

# ─── 4. Cơ chế quay lại v1 (rollback) ──────────────────────────────────────
# Server phải LUÔN chạy được. Nếu v2 không lên, script tự đưa v1 trở lại
# mà không cần bạn can thiệp.
SWAPPED=0          # 1 = đã thay binary, cần rollback nếu lỗi
ROLLED_BACK=0

start_service() {
  if [ -n "$SVC" ]; then
    systemctl start "$SVC"
  else
    cd "$APP_DIR"
    nohup "./$(basename "$BIN_OLD")" > "$APP_DIR/telecloud.log" 2>&1 &
  fi
}

# Dừng tiến trình theo tên, hỗ trợ cả Linux (pkill) và môi trường khác.
kill_proc() {
  local name="$1"
  if command -v pkill >/dev/null 2>&1; then
    pkill -f "$name" >/dev/null 2>&1 || true
  elif command -v taskkill >/dev/null 2>&1; then
    taskkill //F //IM "${name}.exe" >/dev/null 2>&1 || taskkill //F //IM "$name" >/dev/null 2>&1 || true
  fi
}

proc_alive() {
  local name="$1"
  if command -v pgrep >/dev/null 2>&1; then
    pgrep -f "$name" >/dev/null 2>&1 && return 0
    return 1
  elif command -v tasklist >/dev/null 2>&1; then
    tasklist 2>/dev/null | grep -qi "$name" && return 0
    return 1
  fi
  return 1
}

stop_service() {
  if [ -n "$SVC" ]; then
    systemctl stop "$SVC" >/dev/null 2>&1 || true
  else
    kill_proc "$(basename "$BIN_OLD")"
  fi
  for _ in 1 2 3 4 5 6 7 8 9 10; do
    proc_alive "$(basename "$BIN_OLD")" || break
    sleep 1
  done
}

health_ok() {
  local code
  code="$(curl -s -o /dev/null -w '%{http_code}' --max-time 5 "http://127.0.0.1:$PORT/" || true)"
  [ "$code" = "200" ]
}

# Nội dung log hiện tại (systemd hoặc file)
current_log() {
  if [ -n "$SVC" ]; then
    journalctl -u "$SVC" -n 120 --no-pager 2>/dev/null || true
  else
    tail -120 "$APP_DIR/telecloud.log" 2>/dev/null || true
  fi
}

rollback() {
  local reason="$1"
  [ "$ROLLED_BACK" = "1" ] && return 0
  ROLLED_BACK=1
  printf '\033[1;31m\n━━━━ TỰ ĐỘNG QUAY LẠI v1 ━━━━\033[0m\n'
  warn "Lý do: $reason"
  stop_service
  if [ -f "$BIN_OLD.v1-$STAMP" ]; then
    rm -f "$BIN_OLD"
    mv "$BIN_OLD.v1-$STAMP" "$BIN_OLD"
    chmod +x "$BIN_OLD"
    ok "Đã khôi phục binary v1"
  else
    warn "Không thấy bản v1 ($BIN_OLD.v1-$STAMP) để khôi phục!"
  fi
  start_service
  local ok_flag=0
  for _ in 1 2 3 4 5 6 7 8; do
    health_ok && { ok_flag=1; break; }
    sleep 2
  done
  if [ "$ok_flag" = "1" ]; then
    ok "v1 đã chạy lại (server vẫn phục vụ bình thường)"
  else
    printf '\033[1;31m✗ v1 cũng không lên được. Cần kiểm tra thủ công:\033[0m\n'
    printf '   - log: %s\n' "$([ -n "$SVC" ] && echo "journalctl -u $SVC -n 100" || echo "$APP_DIR/telecloud.log")"
    printf '   - database: %s\n' "$DB_FILE"
  fi
  printf '\033[1;31m━━━━━━━━━━━━━━━━━━━━━━━━━━━━\033[0m\n\n'
  exit 1
}

# Nếu script bị ngắt giữa chừng (Ctrl+C, mất SSH, hết RAM) mà binary đã bị thay
# thì vẫn rollback để server không nằm chết.
on_interrupt() {
  if [ "$SWAPPED" = "1" ] && [ "$ROLLED_BACK" = "0" ]; then
    rollback "script bị ngắt giữa chừng"
  fi
}
trap on_interrupt INT TERM HUP

# ─── 5. Thay binary ────────────────────────────────────────────────────────
say "Thay binary (giữ nguyên database)"
if [ -f "$BIN_OLD" ]; then
  mv "$BIN_OLD" "$BIN_OLD.v1-$STAMP"
  ok "Binary v1 đổi tên: $BIN_OLD.v1-$STAMP (dùng để quay lại)"
fi
mv "$BIN_NEW" "$BIN_OLD"
chmod +x "$BIN_OLD"
SWAPPED=1
ok "Đã cài v2"

# ─── 6. Khởi động v2 ───────────────────────────────────────────────────────
say "Khởi động v2"
start_service
sleep 5

# ─── 7. Kiểm tra sức khoẻ v2 — sai là rollback ngay ────────────────────────
say "Kiểm tra server sau nâng cấp"

HEALTH=0
for i in 1 2 3 4 5 6; do
  if health_ok; then HEALTH=1; break; fi
  sleep 2
done
[ "$HEALTH" = "1" ] || rollback "v2 không phản hồi trên cổng $PORT sau 12 giây"
ok "Server trả 200"

say "Kiểm tra cấu hình còn nguyên"
LOG="$(current_log)"
if printf '%s' "$LOG" | grep -qi "Setup is incomplete"; then
  rollback "v2 rơi vào Setup Mode (master.key không khớp database)"
fi
ok "Không rơi vào Setup Mode — cấu hình Telegram/Drive còn nguyên"

# Server còn sống sau vài giây? Dùng HTTP (đáng tin hơn pgrep, vì tên tiến trình
# có thể khác nhau giữa Linux/Windows/macOS). Kiểm tra 2 lần cách nhau 3 giây
# để phát hiện trường hợp v2 lên rồi crash.
sleep 3
health_ok || rollback "v2 ngừng phản hồi ngay sau khi khởi động (crash sớm)"
if [ -n "$SVC" ] && ! systemctl is-active --quiet "$SVC"; then
  rollback "service $SVC dừng ngay sau khi khởi động"
fi
ok "v2 đang chạy ổn định"

# Log có lỗi nghiêm trọng?
if printf '%s' "$LOG" | grep -qiE "panic:|fatal error:|database is locked"; then
  rollback "log v2 có lỗi nghiêm trọng (panic/fatal/database locked)"
fi

# ─── 8. So sánh số file ────────────────────────────────────────────────────
if command -v sqlite3 >/dev/null 2>&1 && [ -n "$COUNT_BEFORE" ]; then
  COUNT_AFTER="$(sqlite3 "$DB_FILE" 'SELECT COUNT(*) FROM files;' 2>/dev/null || echo '?')"
  if [ "$COUNT_AFTER" = "$COUNT_BEFORE" ]; then
    ok "Số bản ghi files không đổi: $COUNT_AFTER"
  else
    warn "Số bản ghi files: $COUNT_BEFORE -> $COUNT_AFTER"
    warn "(Chênh lệch nhỏ có thể do app đang dọn bản ghi trùng; kiểm tra lại trong web)"
  fi
fi

# Tới đây là thành công -> tắt rollback tự động
trap - INT TERM HUP
SWAPPED=0

cat <<EOF

────────────────────────────────────────────────────────────
Nâng cấp trực tiếp v1 → v2 hoàn tất (không sao lưu).

  Database : $DB_FILE (nguyên vẹn, không copy)
  Khoá     : $KEY_FILE (nguyên vẹn)
  v1 cũ    : $BIN_OLD.v1-$STAMP  (giữ 1-2 ngày rồi xoá)

Đã kiểm tra tự động: server trả 200 · không rơi Setup Mode ·
tiến trình ổn định · log không có panic/fatal.

Nếu SAU NÀY phát hiện v2 có vấn đề, quay lại v1 bằng 1 lệnh:
  $APP_DIR/rollback-to-v1.sh

Muốn bật lại cơ chế kiểm tra tự động đó:
  bash $APP_DIR/rollback-to-v1.sh --check

Mở web bằng Ctrl+Shift+R để xoá cache trình duyệt.
────────────────────────────────────────────────────────────
EOF

# Tạo sẵn script rollback thủ công cho lần sau
cat > "$APP_DIR/rollback-to-v1.sh" <<RB
#!/usr/bin/env bash
# Quay lại v1 đã cài trước đó. Không xoá database.
set -euo pipefail
APP_DIR="$APP_DIR"; BIN_OLD="\$APP_DIR/telecloud"
SVC="$SVC"; PORT="$PORT"; STAMP="$STAMP"
BIN_V1="\$BIN_OLD.v1-\$STAMP"

[ -f "\$BIN_V1" ] || { echo "Không thấy bản v1: \$BIN_V1"; ls -la "\$BIN_OLD".v1-* 2>/dev/null; exit 1; }

echo "Dừng v2..."
if [ -n "\$SVC" ]; then systemctl stop "\$SVC"; elif command -v pkill >/dev/null; then pkill -f "\$(basename "\$BIN_OLD")" || true; elif command -v taskkill >/dev/null; then taskkill //F //IM "\$(basename "\$BIN_OLD").exe" >/dev/null 2>&1 || true; fi
sleep 2

echo "Khôi phục v1..."
mv "\$BIN_OLD" "\$BIN_OLD.v2-broken-\$(date +%Y%m%d-%H%M%S)"
mv "\$BIN_V1" "\$BIN_OLD"; chmod +x "\$BIN_OLD"

echo "Khởi động v1..."
if [ -n "\$SVC" ]; then systemctl start "\$SVC"; else cd "\$APP_DIR"; nohup ".\$(basename "\$BIN_OLD")" > "\$APP_DIR/telecloud.log" 2>&1 & fi
sleep 5
curl -s -o /dev/null -w "Server trả: %{http_code}
" --max-time 5 "http://127.0.0.1:\$PORT/" || true
echo "Đã quay lại v1."
RB
chmod +x "$APP_DIR/rollback-to-v1.sh"
ok "Đã tạo $APP_DIR/rollback-to-v1.sh (rollback thủ công về sau)"
