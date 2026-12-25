package tgclient

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"telecloud/config"
	"telecloud/database"
	"testing"
)

func TestFileRequestUploaderCollisionAndGuard(t *testing.T) {
	dir := t.TempDir()
	if err := database.InitDB("sqlite", filepath.Join(dir, "test.db"), ""); err != nil {
		t.Fatal(err)
	}
	defer database.CloseDB()
	if _, err := database.DB.Exec("INSERT INTO files (filename,path,owner,size,message_id,is_folder) VALUES ('fixture.txt','/drop','alice',3,123,0),('drop','/','alice',0,NULL,1)"); err != nil {
		t.Fatal(err)
	}
	fp := filepath.Join(dir, "file")
	if err := os.WriteFile(fp, []byte("new"), 0600); err != nil {
		t.Fatal(err)
	}
	oldSem := uploadSemaphore
	uploadSemaphore = make(chan struct{}, 2)
	defer func() { uploadSemaphore = oldSem }()
	var next atomic.Int32
	next.Store(200)
	send := func(_ context.Context, r io.ReaderAt, size int64, name string, parts int, _ *config.Config, _ *parallelProgressTracker) ([]partResult, error) {
		buf := make([]byte, size)
		if _, e := r.ReadAt(buf, 0); e != nil || string(buf) != "new" || parts != 1 {
			return nil, errors.New("bad fixture")
		}
		return []partResult{{msgID: int(next.Add(1)), partSize: size}}, nil
	}
	cfg := &config.Config{MaxPartSize: 1024}
	guard := func(tx *database.WrappedTx) error { return nil }
	names := make(chan string, 2)
	var wg sync.WaitGroup
	for i := 0; i < 2; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, name, e := processCompleteUploadSync(context.Background(), fp, "fixture.txt", "/drop", "application/octet-stream", "", cfg, false, "alice", guard, send)
			if e != nil {
				t.Errorf("upload: %v", e)
			}
			names <- name
		}()
	}
	wg.Wait()
	close(names)
	found := map[string]bool{}
	for n := range names {
		found[n] = true
	}
	if !found["fixture (1).txt"] || !found["fixture (2).txt"] {
		t.Fatalf("collision names %v", found)
	}
	if count(t, "SELECT COUNT(*) FROM files WHERE owner='alice' AND path='/drop' AND message_id IS NOT NULL") != 3 || count(t, "SELECT COUNT(*) FROM files WHERE filename='fixture.txt' AND message_id=123") != 1 {
		t.Fatal("original changed")
	}
	// Guard invoked after fake Telegram returns; failure must not publish new metadata.
	fail := func(*database.WrappedTx) error { return errors.New("revoked") }
	if _, _, e := processCompleteUploadSync(context.Background(), fp, "rejected.txt", "/drop", "application/octet-stream", "", cfg, false, "alice", fail, send); e == nil {
		t.Fatal("revoked upload published")
	}
	if count(t, "SELECT COUNT(*) FROM files WHERE filename='rejected.txt' AND message_id IS NOT NULL") != 0 {
		t.Fatal("rejected metadata visible")
	}
}
