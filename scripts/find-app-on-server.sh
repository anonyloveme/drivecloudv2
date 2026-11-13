#!/usr/bin/env bash
# find-app-on-server.sh — tìm binary, database và master.key của Drive trên server.
# Chạy TRÊN server Oracle (sau khi ssh vào), không cần quyền root:
#   bash find-app-on-server.sh
# Hoặc chạy kèm sudo nếu muốn quét cả /root:
#   sudo bash find-app-on-server.sh

echo "════════ HỆ THỐNG ════════"
uname -m
echo "Nhân: $(uname -r)"
echo "Đĩa còn trống:"; df -h / 2>/dev/null | tail -1

echo
echo "════════ TIẾN TRÌNH ĐANG CHẠY ════════"
ps -eo pid,user,etime,cmd 2>/dev/null | grep -iE "telecloud|drive" | grep -v grep || echo "(không thấy tiến trình)"
echo "-- cổng đang nghe --"
(ss -tlnp 2>/dev/null || netstat -tlnp 2>/dev/null) | grep -E ":(80|443|8080|8091|3000)\b" || echo "(không thấy)"

echo
echo "════════ SYSTEMD SERVICE ════════"
systemctl list-units --type=service --all --no-legend 2>/dev/null \
  | grep -iE "telecloud|drive" || echo "(không có service tên telecloud/drive)"

echo
echo "════════ TÌM BINARY ════════"
for d in /opt /root /home /srv /usr/local/bin /app; do
  [ -d "$d" ] || continue
  find "$d" -maxdepth 4 \( -name "telecloud*" -o -name "drive" \) \
       -type f -executable 2>/dev/null | head -20
done

echo
echo "════════ TÌM DATABASE ════════"
for d in /opt /root /home /srv /app; do
  [ -d "$d" ] || continue
  find "$d" -maxdepth 5 \( -name "database.db*" -o -name "*.sqlite*" \) -type f 2>/dev/null \
    | while read -r f; do
        printf '%s  %s\n' "$(du -h "$f" 2>/dev/null | cut -f1)" "$f"
      done
done

echo
echo "════════ TÌM MASTER.KEY (QUAN TRỌNG) ════════"
for d in /opt /root /home /srv /app; do
  [ -d "$d" ] || continue
  find "$d" -maxdepth 5 -name "master.key*" -type f 2>/dev/null
done

echo
echo "════════ CẤU HÌNH / ENV ════════"
for f in /etc/systemd/system/telecloud*.service /etc/systemd/system/drive*.service \
         /etc/default/telecloud /etc/default/drive; do
  [ -f "$f" ] && { echo "--- $f ---"; grep -iE "ExecStart|WorkingDirectory|DATABASE_PATH|Environment" "$f"; }
done

echo
echo "════════ GỢI Ý BƯỚC TIẾP ════════"
cat <<'TIP'
Nếu tìm được database.db nhưng KHÔNG thấy master.key:
  -> key có thể nằm ở WorkingDirectory của service, hoặc trong /root (chạy lại bằng sudo),
     hoặc dùng env ENCRYPTION_KEY. Gửi lại kết quả để xác định.

Sau khi xác định được thư mục app (ví dụ /opt/telecloud):
  cd /opt/telecloud
  ls -la                      # phải thấy database.db và master.key
  du -h database.db           # kích thước DB
TIP
