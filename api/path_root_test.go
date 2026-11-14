package api

import "testing"

// TestNeedsFolderLookup khoá quy tắc "có phải kiểm tra folder đích tồn tại không".
//
// Bối cảnh: handlePostRemoteUpload dùng `if dbPath != "/" { ...tìm folder... }`.
// Với tài khoản con, "/" của người dùng ánh xạ thành "/<username>", nên điều kiện
// đó đúng với root của con và handler đi tìm một row folder không hề tồn tại
// (root không có row riêng) → trả 404 folder_not_found. Trong khi đó đọc "/" và
// tạo folder ở "/" đều chạy bình thường, nên đây là lỗi thật, không phải hành vi
// cố ý. Test này chặn nó quay lại.
func TestNeedsFolderLookup(t *testing.T) {
	cases := []struct {
		name     string
		dbPath   string
		username string
		isAdmin  bool
		want     bool
		why      string
	}{
		{
			name: "admin root", dbPath: "/", username: "admin", isAdmin: true, want: false,
			why: "root của admin không có row riêng, không được tra",
		},
		{
			name: "admin subfolder", dbPath: "/Photos", username: "admin", isAdmin: true, want: true,
			why: "folder con phải tồn tại thật",
		},
		{
			name: "admin nested", dbPath: "/Photos/2026", username: "admin", isAdmin: true, want: true,
			why: "folder lồng nhau cũng phải tồn tại",
		},
		{
			name: "child root", dbPath: "/bob", username: "bob", isAdmin: false, want: false,
			why: "root của con = /<username>; đây là bug gốc trả 404 folder_not_found",
		},
		{
			name: "child subfolder", dbPath: "/bob/Photos", username: "bob", isAdmin: false, want: true,
			why: "folder con của con phải tồn tại thật",
		},
		{
			name: "child nested", dbPath: "/bob/Photos/2026", username: "bob", isAdmin: false, want: true,
			why: "folder lồng nhau của con cũng vậy",
		},
		{
			name: "child whose name prefixes another", dbPath: "/bobby", username: "bob", isAdmin: false, want: true,
			why: "không được dùng so khớp tiền tố: /bobby không phải root của bob",
		},
		{
			name: "child username with space", dbPath: "/a b", username: "a b", isAdmin: false, want: false,
			why: "tên có khoảng trắng vẫn phải nhận đúng root",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := needsFolderLookup(tc.dbPath, tc.username, tc.isAdmin)
			if got != tc.want {
				t.Fatalf("needsFolderLookup(%q, %q, admin=%v) = %v, muốn %v — %s",
					tc.dbPath, tc.username, tc.isAdmin, got, tc.want, tc.why)
			}
		})
	}
}

// TestMapPathRootsFromNeedsFolderLookup kiểm tra hai hàm khớp nhau: đúng cái
// đường dẫn mà mapPath sinh ra cho root của một tài khoản phải là đường dẫn mà
// needsFolderLookup bỏ qua kiểm tra.
func TestMapPathRootsFromNeedsFolderLookup(t *testing.T) {
	users := []struct {
		username string
		isAdmin  bool
	}{
		{"admin", true},
		{"bob", false},
		{"tên có dấu", false},
	}
	for _, u := range users {
		root := mapPath("/", u.username, u.isAdmin)
		if needsFolderLookup(root, u.username, u.isAdmin) {
			t.Fatalf("root %q của user %q vẫn bị tra folder — không nhất quán với mapPath",
				root, u.username)
		}
	}
}
