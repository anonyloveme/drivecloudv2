package api

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"telecloud/config"
	"telecloud/database"
)

// Exercise the actual HTTP chunk handler with a fresh SQLite database, temp
// directory and injected fake final uploader. No Telegram traffic is possible.
func TestChunkHandlerRetryAndIsolation(t *testing.T) {
	dir := t.TempDir()
	if err := database.InitDB("sqlite", filepath.Join(dir, "test.db"), ""); err != nil {
		t.Fatal(err)
	}
	defer database.CloseDB()
	cfg := &config.Config{TempDir: filepath.Join(dir, "chunks")}
	h := NewHandler(cfg, nil, nil, nil)
	var calls atomic.Int32
	started := make(chan []byte, 1)
	release := make(chan struct{})
	defer close(release)
	h.processUpload = func(_ context.Context, filename, _, _, _, _ string, _ *config.Config, _ bool, _ string) {
		calls.Add(1)
		data, err := os.ReadFile(filename)
		if err != nil {
			started <- []byte("read error: " + err.Error())
		} else {
			started <- data
		}
		<-release
	}
	gin.SetMode(gin.TestMode)
	r := gin.New()
	r.Use(func(c *gin.Context) { c.Set("username", c.GetHeader("X-Test-Owner")); c.Set("is_admin", false) })
	r.POST("/upload", h.handlePostUpload)
	r.GET("/check/:task_id", h.handleGetUploadCheck)
	id := uuid.NewString()
	send := func(owner, destination string, idx int, data string) *httptest.ResponseRecorder {
		var body bytes.Buffer
		writer := multipart.NewWriter(&body)
		for k, v := range map[string]string{
			"filename": "fixture.txt", "path": destination, "task_id": id,
			"chunk_index": fmt.Sprint(idx), "total_chunks": "3", "chunk_size": "4",
			"total_size": "10", "overwrite": "false",
		} {
			if err := writer.WriteField(k, v); err != nil {
				t.Fatal(err)
			}
		}
		f, err := writer.CreateFormFile("file", "fixture.txt")
		if err != nil {
			t.Fatal(err)
		}
		if _, err = f.Write([]byte(data)); err != nil {
			t.Fatal(err)
		}
		writer.Close()
		req := httptest.NewRequest(http.MethodPost, "/upload", &body)
		req.Header.Set("Content-Type", writer.FormDataContentType())
		req.Header.Set("X-Test-Owner", owner)
		rec := httptest.NewRecorder()
		r.ServeHTTP(rec, req)
		return rec
	}
	assert := func(rec *httptest.ResponseRecorder, expected int) {
		t.Helper()
		if rec.Code != expected {
			t.Fatalf("status=%d want=%d response=%s", rec.Code, expected, rec.Body.String())
		}
	}
	// Create legitimate synthetic folders for destination checks.
	for _, f := range [][3]string{{"/alice", "nested", "alice"}, {"/alice", "different", "alice"}, {"/bob", "nested", "bob"}} {
		if _, err := database.DB.Exec("INSERT INTO files (path, filename, owner, is_folder, size) VALUES (?, ?, ?, 1, 0)", f[0], f[1], f[2]); err != nil {
			t.Fatal(err)
		}
	}
	assert(send("alice", "/missing", 0, "abcd"), 404)
	assert(send("alice", "/nested", 0, "abcd"), 200)
	assert(send("alice", "/nested", 0, "XXXX"), 200)    // retry cannot rewrite accepted bytes
	assert(send("bob", "/nested", 1, "efgh"), 403)      // can't inject into another account
	assert(send("alice", "/different", 1, "efgh"), 409) // metadata frozen
	assert(send("alice", "/nested", 1, "efg"), 400)     // malformed length
	assert(send("alice", "/nested", 1, "efgh"), 200)

	req := httptest.NewRequest(http.MethodGet, "/check/"+id, nil)
	req.Header.Set("X-Test-Owner", "alice")
	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, req)
	assert(rec, 200)
	var receipts struct {
		Chunks []int `json:"chunks"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &receipts); err != nil || fmt.Sprint(receipts.Chunks) != "[0 1]" {
		t.Fatalf("persisted receipts=%v err=%v", receipts.Chunks, err)
	}
	final := send("alice", "/nested", 2, "ij")
	assert(final, 200)
	select {
	case data := <-started:
		if string(data) != "abcdefghij" {
			t.Fatalf("assembled content=%q", data)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("finalizer did not start")
	}

	// Simulate a disconnected client that resends the final packet while Phase B
	// is still running. The accepted bytes must not be overwritten or finalized twice.
	duplicate := send("alice", "/nested", 2, "XX")
	assert(duplicate, 200)
	if calls.Load() != 1 {
		t.Fatalf("uploader calls=%d want=1", calls.Load())
	}
	data, err := os.ReadFile(filepath.Join(cfg.TempDir, id+"_fixture.txt"))
	if err != nil || string(data) != "abcdefghij" {
		t.Fatalf("duplicate modified assembled file: %q (%v)", data, err)
	}
	// Signal finalization cleanup and wait before the isolated DB is closed.
	release <- struct{}{}
	deadline := time.Now().Add(5 * time.Second)
	for {
		if _, ok := chunkTrackerSync.Load(id); !ok {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("finalizer cleanup did not finish")
		}
		time.Sleep(time.Millisecond)
	}
}

// Phase A cancellation deletes only the owned temp file and preserves a
// tombstone. Phase B cancellation propagates through the actual context and
// leaves the file intact until the worker releases it.
func TestChunkCancelDoesNotRaceWorker(t *testing.T) {
	dir := t.TempDir()
	if err := database.InitDB("sqlite", filepath.Join(dir, "cancel.db"), ""); err != nil {
		t.Fatal(err)
	}
	defer database.CloseDB()
	h := NewHandler(&config.Config{TempDir: filepath.Join(dir, "chunks")}, nil, nil, nil)
	started := make(chan string, 1)
	cancelled := make(chan struct{}, 1)
	release := make(chan struct{})
	defer close(release)
	h.processUpload = func(ctx context.Context, filePath, _, _, _, _ string, _ *config.Config, _ bool, _ string) {
		started <- filePath
		<-ctx.Done()
		cancelled <- struct{}{}
		<-release
	}
	gin.SetMode(gin.TestMode)
	r := gin.New()
	r.Use(func(c *gin.Context) { c.Set("username", c.GetHeader("X-Test-Owner")); c.Set("is_admin", false) })
	r.POST("/upload", h.handlePostUpload)
	r.POST("/cancel", h.handleCancelUpload)

	send := func(id, owner string, idx int, body string) int {
		var buf bytes.Buffer
		w := multipart.NewWriter(&buf)
		for k, v := range map[string]string{"filename": "fixture.txt", "path": "/", "task_id": id, "chunk_index": fmt.Sprint(idx), "total_chunks": "2", "chunk_size": "4", "total_size": "6", "overwrite": "false"} {
			if err := w.WriteField(k, v); err != nil {
				t.Fatal(err)
			}
		}
		f, err := w.CreateFormFile("file", "fixture.txt")
		if err != nil {
			t.Fatal(err)
		}
		if _, err = f.Write([]byte(body)); err != nil {
			t.Fatal(err)
		}
		w.Close()
		req := httptest.NewRequest(http.MethodPost, "/upload", &buf)
		req.Header.Set("Content-Type", w.FormDataContentType())
		req.Header.Set("X-Test-Owner", owner)
		rec := httptest.NewRecorder()
		r.ServeHTTP(rec, req)
		return rec.Code
	}
	cancel := func(id, owner string) int {
		body := bytes.NewBufferString("task_id=" + id)
		req := httptest.NewRequest(http.MethodPost, "/cancel", body)
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		req.Header.Set("X-Test-Owner", owner)
		rec := httptest.NewRecorder()
		r.ServeHTTP(rec, req)
		return rec.Code
	}
	a, b := uuid.NewString(), uuid.NewString()
	defer chunkTrackerSync.Delete(a)
	defer chunkTrackerSync.Delete(b)
	check := func(got, want int) {
		t.Helper()
		if got != want {
			t.Fatalf("status %d want %d", got, want)
		}
	}

	check(send(a, "alice", 0, "abcd"), 200)
	partial := filepath.Join(h.cfg.TempDir, a+"_fixture.txt")
	// Prefix lookalike must not be deleted by cancellation.
	lookalike := filepath.Join(h.cfg.TempDir, a+"_other-task_fixture.txt")
	if err := os.WriteFile(lookalike, []byte("unrelated"), 0600); err != nil {
		t.Fatal(err)
	}
	check(cancel(a, "bob"), 403)
	if _, err := os.Stat(partial); err != nil {
		t.Fatal("other owner removed partial", err)
	}
	check(cancel(a, "alice"), 200)
	check(send(a, "alice", 1, "ef"), 409)
	if _, err := os.Stat(partial); !os.IsNotExist(err) {
		t.Fatalf("partial remains: %v", err)
	}
	if _, err := os.Stat(lookalike); err != nil {
		t.Fatal("unrelated file removed", err)
	}

	check(send(b, "alice", 0, "abcd"), 200)
	check(send(b, "alice", 1, "ef"), 200)
	var processingFile string
	select {
	case processingFile = <-started:
	case <-time.After(5 * time.Second):
		t.Fatal("worker did not start")
	}
	check(cancel(b, "alice"), 200)
	select {
	case <-cancelled:
	case <-time.After(5 * time.Second):
		t.Fatal("worker did not receive context cancellation")
	}
	if data, err := os.ReadFile(processingFile); err != nil || string(data) != "abcdef" {
		t.Fatalf("active worker's file was removed/damaged: %q %v", data, err)
	}
	check(send(b, "alice", 1, "XX"), 409)
	release <- struct{}{}
	deadline := time.Now().Add(5 * time.Second)
	for {
		if _, err := os.Stat(processingFile); os.IsNotExist(err) {
			var count int
			if err = database.DB.Get(&count, "SELECT COUNT(*) FROM upload_tasks WHERE id=?", b); err == nil && count == 0 {
				break
			}
		}
		if time.Now().After(deadline) {
			t.Fatal("worker cleanup did not finish")
		}
		time.Sleep(time.Millisecond)
	}
}
