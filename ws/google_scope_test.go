package ws

import (
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"telecloud/database"
)

func TestGoogleSocketScopeRequiresCurrentSessionAndIncarnation(t *testing.T) {
	if err := database.InitDB("sqlite", filepath.Join(t.TempDir(), "scope.db"), ""); err != nil {
		t.Fatal(err)
	}
	defer database.CloseDB()
	exec := func(q string, args ...any) {
		if _, e := database.DB.Exec(q, args...); e != nil {
			t.Fatal(e)
		}
	}
	exec("INSERT INTO settings(key,value) VALUES('admin_username','admin')")
	exec("INSERT INTO child_accounts(username,password_hash) VALUES('alice','fixture')")
	exec("INSERT INTO sessions(token,username,expires_at) VALUES(?,?,?)", "old-fixture-session", "alice", time.Now().Add(time.Hour))
	old := googleSocketScope("alice", "old-fixture-session")
	if !strings.HasPrefix(old, "child:") || googleSocketScope("alice", "") != "" || googleSocketScope("bob", "old-fixture-session") != "" {
		t.Fatal("socket session not scoped")
	}
	exec("DELETE FROM child_accounts WHERE username='alice'")
	exec("DELETE FROM sessions WHERE username='alice'")
	exec("INSERT INTO child_accounts(username,password_hash) VALUES('alice','fixture-new')")
	exec("INSERT INTO sessions(token,username,expires_at) VALUES(?,?,?)", "new-fixture-session", "alice", time.Now().Add(time.Hour))
	next := googleSocketScope("alice", "new-fixture-session")
	if next == "" || next == old || googleSocketScope("alice", "old-fixture-session") != "" {
		t.Fatal("recreated account inherited old ws scope")
	}
	meta := GoogleImportProgress{AccountScope: old, SourceName: "fixture"}
	data, e := json.Marshal(meta)
	if e != nil || strings.Contains(string(data), old) || strings.Contains(string(data), "AccountScope") {
		t.Fatal("private scope leaked in JSON")
	}
}
