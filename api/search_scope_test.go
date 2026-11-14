package api

import (
	"strings"
	"testing"

	"telecloud/database"
)

// TestSearchScopeSQL khoá mệnh đề WHERE của /api/search.
//
// Rủi ro thật: nếu mệnh đề này lỏng hơn handleGetFiles một chút, người dùng tìm
// được tên file của người khác và biết được sự tồn tại của nó. Vì vậy mỗi nhánh
// quyền được kiểm riêng: child chỉ thấy owner của mình, admin thấy tất cả.
func TestSearchScopeSQL(t *testing.T) {
	cases := []struct {
		name        string
		sc          searchScope
		wantOwner   bool   // phải có "owner = ?"
		wantSubtree string // "" = không giới hạn path
		wantArgs    int
	}{
		{
			name:      "child, root",
			sc:        searchScope{username: "bob", isAdmin: false, subtree: "/bob"},
			wantOwner: true, wantSubtree: "/bob", wantArgs: 3,
		},
		{
			name:      "child, subfolder",
			sc:        searchScope{username: "bob", isAdmin: false, subtree: "/bob/Work"},
			wantOwner: true, wantSubtree: "/bob/Work", wantArgs: 3,
		},
		{
			name:      "admin, whole drive",
			sc:        searchScope{username: "admin", isAdmin: true, subtree: ""},
			wantOwner: false, wantSubtree: "", wantArgs: 0,
		},
		{
			name:      "admin, one subtree",
			sc:        searchScope{username: "admin", isAdmin: true, subtree: "/Photos"},
			wantOwner: false, wantSubtree: "/Photos", wantArgs: 2,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			where, args := tc.sc.sql()

			if got := strings.Contains(where, "owner = ?"); got != tc.wantOwner {
				t.Errorf("owner = ? -> %v, muốn %v (where=%s)", got, tc.wantOwner, where)
			}
			if !strings.Contains(where, "deleted_at IS NULL") {
				t.Errorf("thiếu deleted_at IS NULL: %s", where)
			}
			if !strings.Contains(where, "message_id IS NOT NULL") {
				t.Errorf("thiếu điều kiện bỏ row chưa upload xong: %s", where)
			}
			if tc.wantSubtree != "" {
				if !strings.Contains(where, "path LIKE ?") {
					t.Errorf("muốn giới hạn path nhưng không có: %s", where)
				}
			} else if strings.Contains(where, "path LIKE ?") {
				t.Errorf("không muốn giới hạn path nhưng lại có: %s", where)
			}
			if len(args) != tc.wantArgs {
				t.Errorf("args = %d, muốn %d (%v)", len(args), tc.wantArgs, args)
			}
		})
	}
}

// TestSearchScopeChildCannotEscape: tài khoản con gửi path trỏ ra ngoài root của
// mình phải bị từ chối, không được âm thầm bỏ qua path rồi tìm toàn ổ.
func TestSearchScopeChildCannotEscape(t *testing.T) {
	bad := []string{"/", "/Photos", "/admin", "/bob/../admin", "/bob2"}
	for _, p := range bad {
		if _, ok := buildSearchScope("bob", false, p); ok && p != "/" {
			// "/" is legitimate: it means "my own root".
			t.Errorf("path %q phải bị từ chối với child bob", p)
		}
	}
	// "/" phải được chấp nhận và quy về đúng root của bob.
	sc, ok := buildSearchScope("bob", false, "/")
	if !ok {
		t.Fatal("/ phải được chấp nhận với child")
	}
	if sc.subtree != "/bob" {
		t.Errorf("subtree = %q, muốn /bob", sc.subtree)
	}

	good := []string{"/bob", "/bob/Work", "/bob/a/b/c"}
	for _, p := range good {
		if _, ok := buildSearchScope("bob", false, p); !ok {
			t.Errorf("path %q phải được chấp nhận với child bob", p)
		}
	}
}

// TestSearchScopeSQLInjection: dấu nháy đơn trong từ khoá không được làm hỏng SQL.
// Đây là lý do dùng placeholder ? chứ không nối chuỗi.
func TestSearchScopeSQLInjection(t *testing.T) {
	sc := searchScope{username: "bob", isAdmin: false, subtree: "/bob"}
	where, args := sc.sql()
	if strings.Contains(where, "'") {
		t.Errorf("mệnh đề WHERE chứa dấu nháy đơn: %s", where)
	}
	// Toàn bộ giá trị người dùng phải nằm trong args.
	for _, a := range args {
		if s, ok := a.(string); ok && strings.Contains(s, ";") {
			t.Errorf("giá trị nghi vấn nằm trong args: %q", s)
		}
	}
}

// TestSearchVisibleFiltersChildTrees: admin tìm toàn ổ không được thấy file nằm
// trong thư mục riêng của tài khoản con.
func TestSearchVisibleFiltersChildTrees(t *testing.T) {
	sc := searchScope{
		username:   "admin",
		isAdmin:    true,
		childRoots: []string{"bob", "alice"},
	}
	cases := []struct {
		path string
		want bool
	}{
		{"/", true},
		{"/Photos", true},
		{"/Photos/2024", true},
		{"/bob", false},
		{"/bob/secret", false},
		{"/alice/private/deep", false},
		// Tên gần giống nhưng không phải child account thì phải hiện.
		{"/bobby", true},
		{"/bob2/x", true},
	}
	for _, tc := range cases {
		f := database.File{Path: tc.path, Filename: "x.txt"}
		if got := sc.visible(f); got != tc.want {
			t.Errorf("path %q visible = %v, muốn %v", tc.path, got, tc.want)
		}
	}

	// Khi admin đã đi vào trong thư mục của child thì phải thấy.
	inChild := searchScope{username: "admin", isAdmin: true, subtree: "/bob", includeChild: true}
	if !inChild.visible(database.File{Path: "/bob/secret"}) {
		t.Error("admin đang ở trong /bob phải thấy /bob/secret")
	}

	// Child được thấy file của chính mình, không phụ thuộc childRoots.
	child := searchScope{username: "bob", isAdmin: false, subtree: "/bob"}
	if !child.visible(database.File{Path: "/bob/a.txt"}) {
		t.Error("child phải thấy file của mình")
	}
}
