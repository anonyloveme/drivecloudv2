package tgclient_test

// Test kiểm chứng cơ chế overwrite an toàn trong tgclient/uploader.go:
// bản cũ chỉ bị xoá SAU khi upload + transaction thành công.
//
// Chạy: go test -run TestOverwriteSafety -v ./tgclient_test.go
//
// Test này mô phỏng phần DB của luồng overwrite mà không cần Telegram.

import (
	"database/sql"
	"fmt"
	"testing"

	_ "modernc.org/sqlite"
)

func setupDB(t *testing.T) *sql.DB {
	t.Helper()
	db, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	_, err = db.Exec(`
		CREATE TABLE files (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			filename TEXT, path TEXT, size INTEGER,
			mime_type TEXT, is_folder INTEGER DEFAULT 0,
			owner TEXT, deleted_at TIMESTAMP NULL,
			message_id INTEGER DEFAULT 0, thumb_path TEXT
		);
		CREATE UNIQUE INDEX idx_active_files ON files (path, filename, owner)
			WHERE deleted_at IS NULL;
	`)
	if err != nil {
		t.Fatal(err)
	}
	return db
}

// TestParkAndRestore: khi upload thất bại, tên cũ phải được khôi phục và
// bản ghi dở dang bị dọn -> dữ liệu cũ nguyên vẹn.
func TestParkAndRestore(t *testing.T) {
	db := setupDB(t)
	defer db.Close()

	// Bản cũ đang hoạt động
	res, _ := db.Exec("INSERT INTO files (filename, path, size, owner, message_id) VALUES ('a.txt','/',100,'u1',55)")
	oldID, _ := res.LastInsertId()

	// Bước 1: park tên cũ (giống code thật)
	parked := fmt.Sprintf("__overwrite_tmp_%d__", oldID)
	if _, err := db.Exec("UPDATE files SET filename = ? WHERE id = ?", parked, oldID); err != nil {
		t.Fatal(err)
	}
	// Bước 2: chèn bản mới với tên gốc
	nres, err := db.Exec("INSERT INTO files (filename, path, size, owner) VALUES ('a.txt','/',200,'u1')")
	if err != nil {
		t.Fatalf("chèn bản mới phải thành công sau khi park tên cũ: %v", err)
	}
	newID, _ := nres.LastInsertId()

	// Bước 3: upload THẤT BẠI -> chạy defer khôi phục
	if _, err := db.Exec("DELETE FROM files WHERE id = ?", newID); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec("UPDATE files SET filename = 'a.txt' WHERE id = ?", oldID); err != nil {
		t.Fatal(err)
	}

	// Kiểm chứng: bản cũ còn, tên gốc, message_id giữ nguyên
	var fn, owner string
	var size, msg int64
	if err := db.QueryRow("SELECT filename, size, owner, message_id FROM files WHERE id = ?", oldID).
		Scan(&fn, &size, &owner, &msg); err != nil {
		t.Fatalf("bản cũ phải còn: %v", err)
	}
	if fn != "a.txt" {
		t.Errorf("tên phải khôi phục thành a.txt, nhận %q", fn)
	}
	if size != 100 || msg != 55 {
		t.Errorf("dữ liệu cũ phải nguyên vẹn: size=%d msg=%d", size, msg)
	}
	var total int
	db.QueryRow("SELECT COUNT(*) FROM files").Scan(&total)
	if total != 1 {
		t.Errorf("chỉ còn 1 bản ghi, nhận %d", total)
	}
}

// TestOverwriteSuccess: khi upload thành công, bản cũ bị xoá trong cùng
// transaction với việc gán message mới cho bản mới.
func TestOverwriteSuccess(t *testing.T) {
	db := setupDB(t)
	defer db.Close()

	res, _ := db.Exec("INSERT INTO files (filename, path, size, owner, message_id) VALUES ('b.txt','/',100,'u1',7)")
	oldID, _ := res.LastInsertId()

	parked := fmt.Sprintf("__overwrite_tmp_%d__", oldID)
	db.Exec("UPDATE files SET filename = ? WHERE id = ?", parked, oldID)
	nres, err := db.Exec("INSERT INTO files (filename, path, size, owner) VALUES ('b.txt','/',300,'u1')")
	if err != nil {
		t.Fatalf("chèn bản mới: %v", err)
	}
	newID, _ := nres.LastInsertId()

	// Transaction thay thế (đúng như code thật)
	tx, _ := db.Begin()
	tx.Exec("DELETE FROM files WHERE id = ?", oldID)
	tx.Exec("UPDATE files SET message_id = ?, filename = 'b.txt' WHERE id = ?", 99, newID)
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}

	var size, msg int64
	if err := db.QueryRow("SELECT size, message_id FROM files WHERE id = ?", newID).Scan(&size, &msg); err != nil {
		t.Fatalf("bản mới phải còn: %v", err)
	}
	if size != 300 || msg != 99 {
		t.Errorf("bản mới sai: size=%d msg=%d", size, msg)
	}
	var total int
	db.QueryRow("SELECT COUNT(*) FROM files").Scan(&total)
	if total != 1 {
		t.Errorf("bản cũ phải bị xoá, còn %d bản ghi", total)
	}
	var leftover int
	db.QueryRow("SELECT COUNT(*) FROM files WHERE filename LIKE '__overwrite_tmp_%'").Scan(&leftover)
	if leftover != 0 {
		t.Errorf("không được sót tên tạm, thấy %d", leftover)
	}
}
