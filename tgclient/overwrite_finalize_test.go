package tgclient

import (
	"context"
	"errors"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"testing"

	"telecloud/config"
	"telecloud/database"
)

const testCleanupScope = "synthetic-storage-scope"

func overwriteFixture(t *testing.T) uploadMetadata {
	t.Helper()
	if err := database.InitDB("sqlite", filepath.Join(t.TempDir(), "overwrite.db"), ""); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { database.CloseDB() })
	exec := func(q string, args ...any) {
		t.Helper()
		if _, err := database.DB.Exec(q, args...); err != nil {
			t.Fatal(err)
		}
	}
	exec("INSERT INTO files (id,filename,path,owner,size,message_id,is_folder) VALUES (1,'report.txt','/','alice',12,10,0)")
	exec("INSERT INTO file_parts (file_id,message_id,part_index,size) VALUES (1,10,0,4),(1,11,1,4),(1,12,2,4)")
	// Another file still references old message 11: overwrite must retain it.
	exec("INSERT INTO files (id,filename,path,owner,size,message_id,is_folder) VALUES (2,'copy.txt','/','alice',4,11,0)")
	// This is the actual separately reserved provisional replacement.
	exec("INSERT INTO files (id,filename,path,owner,size,is_folder) VALUES (3,'report (1).txt','/','alice',8,0)")
	return uploadMetadata{fileID: 3, oldID: 1, name: "report (1).txt", originalName: "report.txt", owner: "alice", path: "/", size: 8, parts: []partResult{{msgID: 21, partSize: 4}, {msgID: 22, partSize: 4}}, storageScope: testCleanupScope}
}
func count(t *testing.T, q string, args ...any) int {
	t.Helper()
	var n int
	if err := database.DB.Get(&n, q, args...); err != nil {
		t.Fatal(err)
	}
	return n
}
func assertOldIntact(t *testing.T) {
	t.Helper()
	if n := count(t, "SELECT COUNT(*) FROM files WHERE id=1 AND filename='report.txt' AND owner='alice' AND message_id=10 AND size=12"); n != 1 {
		t.Fatal("old metadata lost or renamed")
	}
	if n := count(t, "SELECT COUNT(*) FROM file_parts WHERE file_id=1"); n != 3 {
		t.Fatal("old parts lost")
	}
	if n := count(t, "SELECT COUNT(*) FROM upload_cleanup_queue"); n != 0 {
		t.Fatalf("old cleanup queued despite failed transaction: %d", n)
	}
	if n := count(t, "SELECT COUNT(*) FROM file_parts WHERE file_id=3"); n != 0 {
		t.Fatal("new parts survived rollback")
	}
}
func TestOverwriteActualTransactionFailurePreservesOriginal(t *testing.T) {
	t.Run("statement_failure", func(t *testing.T) {
		m := overwriteFixture(t)
		if _, err := database.DB.Exec(`CREATE TRIGGER fail_new_metadata BEFORE UPDATE ON files WHEN NEW.id=3 BEGIN SELECT RAISE(ABORT,'synthetic failure'); END`); err != nil {
			t.Fatal(err)
		}
		job, err := finalizeUploadMetadata(context.Background(), m)
		if err == nil || job.jobID != "" {
			t.Fatalf("failed finalize incorrectly accepted: %+v %v", job, err)
		}
		assertOldIntact(t)
	})
	t.Run("actual_deferred_commit_failure", func(t *testing.T) {
		m := overwriteFixture(t)
		// The trigger statement succeeds. The foreign-key violation is checked
		// only by COMMIT, after the original delete and new-row update occurred.
		// This exercises a real SQLite transaction failure, not a simulated API.
		for _, q := range []string{
			"PRAGMA foreign_keys=ON",
			"CREATE TABLE fixture_parent (id INTEGER PRIMARY KEY)",
			"CREATE TABLE fixture_deferred (id INTEGER REFERENCES fixture_parent(id) DEFERRABLE INITIALLY DEFERRED)",
			"CREATE TRIGGER fail_at_commit AFTER INSERT ON upload_cleanup_queue BEGIN INSERT INTO fixture_deferred VALUES (999); END",
		} {
			if _, err := database.DB.Exec(q); err != nil {
				t.Fatal(err)
			}
		}
		job, err := finalizeUploadMetadata(context.Background(), m)
		if err == nil || job.jobID != "" {
			t.Fatalf("failed COMMIT incorrectly accepted: %+v %v", job, err)
		}
		if !strings.Contains(err.Error(), "commit upload metadata") {
			t.Fatalf("expected failure at actual COMMIT, got %v", err)
		}
		assertOldIntact(t)
	})
}
func TestOverwriteCommittedCleanupIsRetryableAndReferenceSafe(t *testing.T) {
	m := overwriteFixture(t)
	job, err := finalizeUploadMetadata(context.Background(), m)
	if err != nil {
		t.Fatal(err)
	}
	if job.jobID == "" {
		t.Fatal("missing cleanup ticket")
	}
	if n := count(t, "SELECT COUNT(*) FROM files WHERE id=1"); n != 0 {
		t.Fatal("old row still present after commit")
	}
	if n := count(t, "SELECT COUNT(*) FROM files WHERE id=3 AND filename='report.txt' AND owner='alice' AND message_id=21 AND size=8"); n != 1 {
		t.Fatal("new metadata not committed")
	}
	if n := count(t, "SELECT COUNT(*) FROM file_parts WHERE file_id=3"); n != 2 {
		t.Fatal("new parts not committed")
	}
	var queued []int
	if err := database.DB.Select(&queued, "SELECT message_id FROM upload_cleanup_queue WHERE job_id=? ORDER BY message_id", job.jobID); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(queued, []int{10, 12}) {
		t.Fatalf("unsafe orphan candidates: %v", queued)
	}
	var attempts int
	fake := func(ctx context.Context, ids []int) error {
		attempts++
		// The callback observes committed replacement; metadata cannot roll back
		// if Telegram is unavailable.
		if count(t, "SELECT COUNT(*) FROM files WHERE id=3 AND message_id=21") != 1 {
			t.Fatal("remote cleanup before commit")
		}
		return errors.New("synthetic remote deletion outage")
	}
	if err := processOverwriteCleanup(context.Background(), job, testCleanupScope, fake); err == nil {
		t.Fatal("remote failure swallowed")
	}
	if attempts != 1 || count(t, "SELECT COUNT(*) FROM upload_cleanup_queue WHERE job_id=?", job.jobID) != 2 {
		t.Fatal("failed cleanup was not retained")
	}
	// Prove durability across a closed/reopened SQLite instance (synthetic).
	var dbPath string
	if err := database.DB.Get(&dbPath, "SELECT file FROM pragma_database_list WHERE name='main'"); err != nil {
		t.Fatal(err)
	}
	if err := database.CloseDB(); err != nil {
		t.Fatal(err)
	}
	if err := database.InitDB("sqlite", dbPath, ""); err != nil {
		t.Fatal(err)
	}
	if count(t, "SELECT COUNT(*) FROM upload_cleanup_queue WHERE job_id=?", job.jobID) != 2 {
		t.Fatal("cleanup ticket lost on restart")
	}
	if err := processOverwriteCleanup(context.Background(), job, "wrong-storage", fake); err == nil || attempts != 1 {
		t.Fatal("wrong storage scope permitted remote cleanup")
	}
	// Simulate a reference appearing after commit: recheck must preserve it.
	if _, err := database.DB.Exec("INSERT INTO files (filename,path,owner,size,message_id,is_folder) VALUES ('later-copy','/','alice',4,12,0)"); err != nil {
		t.Fatal(err)
	}
	var deleted []int
	if err := processOverwriteCleanup(context.Background(), job, testCleanupScope, func(_ context.Context, ids []int) error { deleted = append(deleted, ids...); return nil }); err != nil {
		t.Fatal(err)
	}
	sort.Ints(deleted)
	if !reflect.DeepEqual(deleted, []int{10}) {
		t.Fatalf("deleted still-referenced messages: %v", deleted)
	}
	if count(t, "SELECT COUNT(*) FROM upload_cleanup_queue WHERE job_id=?", job.jobID) != 0 {
		t.Fatal("confirmed job not cleared")
	}
	if count(t, "SELECT COUNT(*) FROM files WHERE message_id IN (11,12)") != 2 {
		t.Fatal("shared copies lost")
	}
}
func TestOverwriteStaleTargetAndCancelledCommit(t *testing.T) {
	t.Run("target_changed", func(t *testing.T) {
		m := overwriteFixture(t)
		if _, err := database.DB.Exec("UPDATE files SET filename='renamed.txt' WHERE id=1"); err != nil {
			t.Fatal(err)
		}
		if _, err := finalizeUploadMetadata(context.Background(), m); err == nil {
			t.Fatal("stale target was overwritten")
		}
		if count(t, "SELECT COUNT(*) FROM files WHERE id=1 AND filename='renamed.txt' AND message_id=10") != 1 || count(t, "SELECT COUNT(*) FROM upload_cleanup_queue") != 0 {
			t.Fatal("changed old target was damaged")
		}
	})
	t.Run("cancelled", func(t *testing.T) {
		m := overwriteFixture(t)
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		if _, err := finalizeUploadMetadata(ctx, m); err == nil {
			t.Fatal("cancelled upload committed")
		}
		assertOldIntact(t)
	})
}
func TestFailedUploadCompensationCannotDeleteCommittedReplacement(t *testing.T) {
	t.Run("provisional", func(t *testing.T) {
		m := overwriteFixture(t)
		job, err := discardProvisionalMetadata(testCleanupScope, m.fileID, m.owner, m.path, []int{21, 22})
		if err != nil {
			t.Fatal(err)
		}
		if count(t, "SELECT COUNT(*) FROM files WHERE id=1 AND filename='report.txt' AND message_id=10") != 1 {
			t.Fatal("original lost")
		}
		if count(t, "SELECT COUNT(*) FROM files WHERE id=3") != 0 || count(t, "SELECT COUNT(*) FROM upload_cleanup_queue WHERE job_id=?", job.jobID) != 2 {
			t.Fatal("provisional cleanup not committed")
		}
	})
	t.Run("ambiguous_commit_actually_succeeded", func(t *testing.T) {
		m := overwriteFixture(t)
		if _, err := finalizeUploadMetadata(context.Background(), m); err != nil {
			t.Fatal(err)
		}
		// Model a caller receiving a connection error after a successful commit.
		// The compensation must inspect the row, not trust the caller's error.
		if _, err := discardProvisionalMetadata(testCleanupScope, m.fileID, m.owner, m.path, []int{21, 22}); err == nil {
			t.Fatal("published row accepted for discard")
		}
		if count(t, "SELECT COUNT(*) FROM files WHERE id=3 AND message_id=21") != 1 || count(t, "SELECT COUNT(*) FROM upload_cleanup_queue WHERE message_id IN (21,22)") != 0 {
			t.Fatal("committed replacement scheduled for deletion")
		}
	})
}

// No live Telegram client is configured in this test. A pending job must
// never be acknowledged as remotely deleted simply because no clients exist.
func TestDeleteMessagesNoClientsFailsClosed(t *testing.T) {
	if Client != nil || len(BotPool) > 0 {
		t.Skip("requires no Telegram clients")
	}
	if err := DeleteMessages(context.Background(), &config.Config{}, []int{123}); err == nil {
		t.Fatal("no-client deletion reported success")
	}
}

func TestNonOverwriteFinalizeAndGeometry(t *testing.T) {
	m := overwriteFixture(t)
	m.oldID = 0
	m.parts = []partResult{{msgID: 31, partSize: 8}}
	bad := m
	bad.parts = []partResult{{msgID: 31, partSize: 7}}
	if _, err := finalizeUploadMetadata(context.Background(), bad); err == nil {
		t.Fatal("bad upload geometry accepted")
	}
	job, err := finalizeUploadMetadata(context.Background(), m)
	if err != nil {
		t.Fatal(err)
	}
	if job.jobID != "" || count(t, "SELECT COUNT(*) FROM upload_cleanup_queue") != 0 {
		t.Fatal("ordinary upload scheduled deletion")
	}
	if count(t, "SELECT COUNT(*) FROM files WHERE id=3 AND filename='report (1).txt' AND message_id=31") != 1 {
		t.Fatal("ordinary upload not finalized")
	}
	if count(t, "SELECT COUNT(*) FROM files WHERE id=1 AND filename='report.txt' AND message_id=10") != 1 {
		t.Fatal("ordinary upload destroyed original")
	}
}
