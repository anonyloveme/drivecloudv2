package tgclient

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"telecloud/config"
	"telecloud/database"
	"testing"
	"time"
)

func TestGuardedUploadRevocationBeforeTelegram(t *testing.T) {
	dir := t.TempDir()
	if e := database.InitDB("sqlite", filepath.Join(dir, "guarded.db"), ""); e != nil {
		t.Fatal(e)
	}
	defer database.CloseDB()
	file := filepath.Join(dir, "fixture")
	if e := os.WriteFile(file, []byte("synthetic"), 0600); e != nil {
		t.Fatal(e)
	}
	old := uploadSemaphore
	uploadSemaphore = make(chan struct{}, 1)
	defer func() { uploadSemaphore = old }()
	cfg := &config.Config{MaxPartSize: 1024}
	var sends atomic.Int32
	send := func(context.Context, io.ReaderAt, int64, string, int, *config.Config, *parallelProgressTracker) ([]partResult, error) {
		sends.Add(1)
		return nil, errors.New("test should never send")
	}
	for _, caseName := range []string{"waiting slot", "transaction insert", "before send"} {
		t.Run(caseName, func(t *testing.T) {
			var calls atomic.Int32
			var revoked atomic.Bool
			guard := func(tx *database.WrappedTx) error {
				n := calls.Add(1)
				if revoked.Load() || caseName == "transaction insert" && n >= 2 || caseName == "before send" && n >= 3 {
					return errors.New("revoked")
				}
				return nil
			}
			outcome := make(chan error, 1)
			if caseName == "waiting slot" {
				uploadSemaphore <- struct{}{}
			}
			go func() {
				_, _, e := processCompleteUploadSync(context.Background(), file, "fixture-"+caseName, "/", "text/plain", "", cfg, false, "fixture", guard, send)
				outcome <- e
			}()
			if caseName == "waiting slot" {
				revoked.Store(true)
				<-uploadSemaphore
			}
			select {
			case e := <-outcome:
				if e == nil {
					t.Fatal("revoked upload continued")
				}
			case <-time.After(10 * time.Second):
				t.Fatal("guarded upload blocked")
			}
			if sends.Load() != 0 || count(t, "SELECT COUNT(*) FROM files WHERE owner='fixture'") != 0 {
				t.Fatal("revoked upload sent data or retained provisional metadata")
			}
		})
	}
	ctx := withUploadGuard(context.Background(), func(*database.WrappedTx) error { return errors.New("revoked") })
	fp, e := os.Open(file)
	if e != nil {
		t.Fatal(e)
	}
	defer fp.Close()
	if parts, e := uploadPartsCore(ctx, fp, 9, "fixture", 1, cfg, nil); e == nil || len(parts) != 0 && parts[0].msgID > 0 {
		t.Fatal("revoked part reached Telegram")
	}
}

func TestGuardedUploadVerifiedDescriptorRejectsSubstitution(t *testing.T) {
	dir := t.TempDir()
	if e := database.InitDB("sqlite", filepath.Join(dir, "hash.db"), ""); e != nil {
		t.Fatal(e)
	}
	defer database.CloseDB()
	path := filepath.Join(dir, "fixture")
	if e := os.WriteFile(path, []byte("mismatch"), 0600); e != nil {
		t.Fatal(e)
	}
	old := uploadSemaphore
	uploadSemaphore = make(chan struct{}, 1)
	defer func() { uploadSemaphore = old }()
	cfg := &config.Config{MaxPartSize: 1024}
	ctx := WithVerifiedWorkerArtifact(context.Background(), 8, strings.Repeat("a", 64))
	guard := func(*database.WrappedTx) error { return nil }
	sent := false
	send := func(context.Context, io.ReaderAt, int64, string, int, *config.Config, *parallelProgressTracker) ([]partResult, error) {
		sent = true
		return nil, errors.New("should not send")
	}
	if _, _, e := processCompleteUploadSync(ctx, path, "fixture", "/", "text/plain", "", cfg, false, "fixture", guard, send); e == nil || sent || count(t, "SELECT COUNT(*) FROM files WHERE owner='fixture'") != 0 {
		t.Fatal("replaced descriptor admitted")
	}
}
