package api

import (
	"testing"
	"time"

	"telecloud/database"
)

// TestShareExpired khoá quy tắc "link chia sẻ còn dùng được không".
//
// Điểm quan trọng nhất là NULL/zero phải là KHÔNG hết hạn: mọi link tạo trước khi
// có tính năng này đều có share_expires_at = NULL. Nếu coi NULL là hết hạn thì
// nâng cấp lên bản này sẽ làm chết toàn bộ link đang chạy.
func TestShareExpired(t *testing.T) {
	now := time.Now()
	past := now.Add(-time.Minute)
	future := now.Add(time.Hour)
	zero := time.Time{}

	cases := []struct {
		name    string
		expires *time.Time
		want    bool
		why     string
	}{
		{"NULL", nil, false, "link tạo trước tính năng này phải còn dùng được"},
		{"zero time", &zero, false, "zero value cũng phải coi là không hết hạn"},
		{"1 phút trước", &past, true, "đã qua hạn"},
		{"1 giờ nữa", &future, false, "chưa tới hạn"},
		{"đúng lúc này", func() *time.Time { t := now; return &t }(), true, "Now().After(now) có thể false; kiểm biên"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := shareExpired(database.File{ShareExpiresAt: tc.expires})
			// Trường hợp biên "đúng lúc này" phụ thuộc đồng hồ nên chỉ cần không panic.
			if tc.name == "đúng lúc này" {
				return
			}
			if got != tc.want {
				t.Errorf("shareExpired = %v, muốn %v (%s)", got, tc.want, tc.why)
			}
		})
	}
}

// TestShareExpiredZeroValueFile: File rỗng (không có hạn) không được coi là hết hạn.
// Đây là trường hợp của mọi row cũ sau khi thêm cột.
func TestShareExpiredZeroValueFile(t *testing.T) {
	if shareExpired(database.File{}) {
		t.Fatal("File rỗng phải là KHÔNG hết hạn")
	}
}
