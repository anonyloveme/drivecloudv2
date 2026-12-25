package tgclient

import (
	"context"
	"testing"

	"telecloud/database"
)

func TestDriveUploadActivityCommittedWithMetadata(t *testing.T) {
	m := overwriteFixture(t)
	if _, err := database.DB.Exec("INSERT INTO settings(key,value) VALUES('admin_username','alice')"); err != nil {
		t.Fatal(err)
	}
	if _, err := finalizeUploadMetadata(context.Background(), m); err != nil {
		t.Fatal(err)
	}
	if got := count(t, "SELECT COUNT(*) FROM drive_activity WHERE action='upload' AND file_id=3 AND filename='report.txt' AND size_bytes=8"); got != 1 {
		t.Fatalf("confirmed metadata failed to record activity: %d", got)
	}
	// Replay of the same finalize can't record a second event.
	if _, err := finalizeUploadMetadata(context.Background(), m); err == nil {
		t.Fatal("already finalized upload accepted")
	}
	if got := count(t, "SELECT COUNT(*) FROM drive_activity"); got != 1 {
		t.Fatal("rejected duplicate created an activity event")
	}
}
func TestDriveUploadActivityRollbackOnFailedCommit(t *testing.T) {
	m := overwriteFixture(t)
	if _, err := database.DB.Exec("INSERT INTO settings(key,value) VALUES('admin_username','alice')"); err != nil {
		t.Fatal(err)
	}
	for _, q := range []string{
		"PRAGMA foreign_keys=ON",
		"CREATE TABLE fixture_parent (id INTEGER PRIMARY KEY)",
		"CREATE TABLE fixture_deferred (id INTEGER REFERENCES fixture_parent(id) DEFERRABLE INITIALLY DEFERRED)",
		"CREATE TRIGGER fail_home_activity AFTER INSERT ON drive_activity BEGIN INSERT INTO fixture_deferred VALUES (999); END",
	} {
		if _, err := database.DB.Exec(q); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := finalizeUploadMetadata(context.Background(), m); err == nil {
		t.Fatal("expected failed commit")
	}
	assertOldIntact(t)
	if got := count(t, "SELECT COUNT(*) FROM drive_activity"); got != 0 {
		t.Fatal("failed upload fabricated successful activity")
	}
}

func TestDriveUploadGuestActivityOnlyAfterGuardAndCommit(t *testing.T) {
	m := overwriteFixture(t)
	m.oldID = 0
	m.originalName = ""
	if _, err := database.DB.Exec("INSERT INTO settings(key,value) VALUES('admin_username','alice')"); err != nil {
		t.Fatal(err)
	}
	m.guard = func(tx *database.WrappedTx) error { return context.Canceled }
	if _, err := finalizeUploadMetadata(context.Background(), m); err == nil {
		t.Fatal("rejected guest guard accepted")
	}
	if got := count(t, "SELECT COUNT(*) FROM drive_activity"); got != 0 {
		t.Fatal("rejected guest guard made phantom activity")
	}
	m.guard = func(tx *database.WrappedTx) error { return nil }
	if _, err := finalizeUploadMetadata(context.Background(), m); err != nil {
		t.Fatal(err)
	}
	if got := count(t, "SELECT COUNT(*) FROM drive_activity WHERE action='file_received' AND file_id=3 AND size_bytes=8"); got != 1 {
		t.Fatal("committed guest upload missing event")
	}
}
