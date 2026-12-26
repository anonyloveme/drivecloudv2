package api

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"telecloud/config"
	"telecloud/database"
	"telecloud/tgclient"
	"telecloud/ws"
)

func TestV1DriveWorkerConcurrencyAndStop(t *testing.T) {
	for _, tc := range []struct{ cfg, want int }{{0, 3}, {1, 1}, {2, 2}, {8, 3}} {
		if got := driveImportConcurrency(tc.cfg); got != tc.want {
			t.Fatalf("limit %d -> %d", tc.cfg, got)
		}
	}
	jobs := make([]driveFileJob, 8)
	for i := range jobs {
		jobs[i].file.Name = fmt.Sprint(i)
		jobs[i].parent = fmt.Sprint(i % 3)
	}
	var peak, active, started atomic.Int32
	all := make(chan struct{})
	done := make(chan struct{})
	var results []driveFileResult
	go func() {
		runDriveFilePool(context.Background(), 3, jobs, func(ctx context.Context, job driveFileJob) driveFileResult {
			n := active.Add(1)
			for p := peak.Load(); n > p && !peak.CompareAndSwap(p, n); p = peak.Load() {
			}
			if started.Add(1) == 3 {
				close(all)
			}
			select {
			case <-all:
			case <-ctx.Done():
			}
			active.Add(-1)
			return driveFileImported
		}, func(r driveFileResult) { results = append(results, r) })
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(3 * time.Second):
		t.Fatal("worker pool stalled")
	}
	if peak.Load() != 3 || len(results) != 8 {
		t.Fatalf("peak %d results %d", peak.Load(), len(results))
	}
	// Revocation by one of three active workers cancels the other two and
	// prevents any queued item from being started.
	ready, exit := make(chan struct{}), make(chan struct{})
	started.Store(0)
	results = nil
	go func() {
		runDriveFilePool(context.Background(), 3, jobs, func(ctx context.Context, job driveFileJob) driveFileResult {
			idx := started.Add(1)
			if idx == 3 {
				close(ready)
			}
			<-ready
			if idx == 1 {
				return driveFileGrantChanged
			}
			<-ctx.Done()
			return driveFileFailed
		}, func(r driveFileResult) { results = append(results, r) })
		close(exit)
	}()
	select {
	case <-exit:
	case <-time.After(3 * time.Second):
		t.Fatal("grant cancellation stalled")
	}
	if started.Load() != 3 || len(results) != 3 {
		t.Fatalf("queued after revoke: %d/%d", started.Load(), len(results))
	}
}

func TestV1DriveWorkerCallerCancel(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	started := make(chan struct{}, 10)
	done := make(chan struct{})
	var got atomic.Int32
	go func() {
		runDriveFilePool(ctx, 2, make([]driveFileJob, 9), func(ctx context.Context, _ driveFileJob) driveFileResult {
			started <- struct{}{}
			<-ctx.Done()
			return driveFileFailed
		}, func(_ driveFileResult) { got.Add(1) })
		close(done)
	}()
	for i := 0; i < 2; i++ {
		select {
		case <-started:
		case <-time.After(time.Second):
			t.Fatal("worker did not start")
		}
	}
	cancel()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("caller cancellation stalled")
	}
	if got.Load() != 2 || len(started) != 0 {
		t.Fatal("queued work after cancel")
	}
}

func TestV1DriveNameClaimsAndLateConflict(t *testing.T) {
	claims := driveNameClaims{}
	exists := func(n string) (bool, error) { return n == "a.txt", nil }
	first, skip, e := claims.choose("/one", "a.txt", "rename", exists)
	if e != nil || skip || first != "a (1).txt" {
		t.Fatalf("first %q %v %v", first, skip, e)
	}
	second, skip, e := claims.choose("/one", "a (1).txt", "rename", exists)
	if e != nil || skip || second != "a (1) (1).txt" {
		t.Fatalf("collision %q %v %v", second, skip, e)
	}
	independent, skip, e := claims.choose("/two", "a (1).txt", "rename", exists)
	if e != nil || skip || independent != "a (1).txt" {
		t.Fatal("different folder wrongly shared namespace")
	}
	if _, skip, e = claims.choose("/one", "a.txt", "skip", exists); e != nil || !skip {
		t.Fatal("skip not honored")
	}
	// The actual transactional late-name conflict is covered by the guarded
	// uploader's synthetic send test; zero-file metadata creation is refused.
}

func TestV1DriveBudgetWaitAccountingAndCancel(t *testing.T) {
	b := newDriveByteBudget(10)
	n, e := b.reserve(context.Background(), drivePlanFile{Size: 6})
	if e != nil || n != 6 {
		t.Fatal(n, e)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	got := make(chan int64, 1)
	go func() {
		n, e := b.reserve(ctx, drivePlanFile{Size: 6})
		if e != nil {
			got <- -1
		} else {
			got <- n
		}
	}()
	select {
	case <-got:
		t.Fatal("oversubscribed")
	case <-time.After(30 * time.Millisecond):
	}
	if !b.finish(6, 2) {
		t.Fatal("partial transfer accounting")
	}
	select {
	case n = <-got:
		if n != 6 {
			t.Fatal(n)
		}
	case <-time.After(time.Second):
		t.Fatal("budget stalled")
	}
	if b.finish(6, 7) {
		t.Fatal("accepted overflow probe")
	}
	if _, e = b.reserve(ctx, drivePlanFile{Size: 2}); e == nil {
		t.Fatal("failed bytes were not counted")
	}
	x := newDriveByteBudget(5)
	if n, e = x.reserve(ctx, drivePlanFile{Size: -1}); e != nil || n != 5 {
		t.Fatal(n, e)
	}
	wait := make(chan error, 1)
	go func() { _, e := x.reserve(ctx, drivePlanFile{Size: 1}); wait <- e }()
	cancel()
	select {
	case e = <-wait:
		if e == nil {
			t.Fatal("cancelled reservation")
		}
	case <-time.After(time.Second):
		t.Fatal("cancel blocked")
	}
	x.finish(5, 0)
}

func TestV1DriveTempGlobalHeadroom(t *testing.T) {
	b := &driveTempBudget{changed: make(chan struct{})}
	free := func() (int64, error) { return driveTempHeadroom + 10, nil }
	release, e := b.take(context.Background(), 6, free)
	if e != nil {
		t.Fatal(e)
	}
	c := make(chan func(), 1)
	go func() {
		r, e := b.take(context.Background(), 5, free)
		if e != nil {
			c <- nil
		} else {
			c <- r
		}
	}()
	select {
	case <-c:
		t.Fatal("temp reservations oversubscribed")
	case <-time.After(30 * time.Millisecond):
	}
	release()
	release()
	select {
	case r := <-c:
		if r == nil {
			t.Fatal("failed reservation")
		}
		r()
	case <-time.After(time.Second):
		t.Fatal("temp reservation stalled")
	}
	if _, e = b.take(context.Background(), 10, free); e == nil {
		t.Fatal("headroom exceeded")
	}
}

func fixtureDriveAuthority(t *testing.T, owner, destPath string) (workerOwner, workerDestination) {
	t.Helper()
	token := uuid.NewString()
	homeExec(t, "INSERT INTO sessions(token,username,expires_at) VALUES(?,?,?)", token, owner, time.Now().Add(time.Hour))
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Request = httptest.NewRequest("POST", "/api/gdrive/import", nil)
	c.Request.AddCookie(&http.Cookie{Name: "session_token", Value: token})
	c.Set("username", owner)
	c.Set("is_admin", owner == "admin")
	a, e := captureWorkerOwner(c)
	if e != nil {
		t.Fatal(e)
	}
	d, e := workerDest(database.RODB, destPath, a)
	if e != nil {
		t.Fatal(e)
	}
	return a, d
}

func TestV1DriveRealMockParallelPositiveAndZero(t *testing.T) {
	homeFixture(t)
	a, dest := fixtureDriveAuthority(t, "alice", "/alice")
	var active, peak, started, committed atomic.Int32
	ready := make(chan struct{})
	var once sync.Once
	d := mockDrive(func(r *http.Request) (int, string, string) {
		if strings.HasSuffix(r.URL.Path, "/"+rootID) {
			return 200, `{"id":"` + rootID + `","name":"Parallel fixtures","mimeType":"application/vnd.google-apps.folder"}`, "application/json"
		}
		if r.URL.Query().Get("alt") == "media" {
			n := active.Add(1)
			for p := peak.Load(); n > p && !peak.CompareAndSwap(p, n); p = peak.Load() {
			}
			if started.Add(1) == 3 {
				once.Do(func() { close(ready) })
			}
			select {
			case <-ready:
			case <-r.Context().Done():
			}
			active.Add(-1)
			return 200, "payload", "application/octet-stream"
		}
		return 200, `{"files":[{"id":"` + blobID + `","name":"duplicate.txt","mimeType":"application/octet-stream","size":"7","capabilities":{"canDownload":true}},{"id":"` + docID + `","name":"duplicate.txt","mimeType":"application/octet-stream","size":"7","capabilities":{"canDownload":true}},{"id":"` + skipID + `","name":"third.txt","mimeType":"application/octet-stream","size":"7","capabilities":{"canDownload":true}},{"id":"` + zeroID + `","name":"zero.txt","mimeType":"application/octet-stream","size":"0","capabilities":{"canDownload":true}}]}`, "application/json"
	})
	// Mock only the actual Telegram transport boundary: assert exact downloaded
	// test bytes and commit protected synthetic message metadata transactionally.
	fakeUpload := func(ctx context.Context, filename, name, parent, mime string, _ *config.Config, owner string, guard func(*database.WrappedTx) error) (int64, string, error) {
		data, e := os.ReadFile(filename)
		if e != nil || string(data) != "payload" {
			return 0, "", fmt.Errorf("bad payload")
		}
		tx, e := database.DB.Beginx()
		if e != nil {
			return 0, "", e
		}
		defer tx.Rollback()
		if e = guard(tx); e != nil {
			return 0, "", e
		}
		n := committed.Add(1)
		id, e := database.InsertAndGetID(tx, "INSERT INTO files(filename,path,owner,size,is_folder,mime_type,message_id) VALUES(?,?,?,?,0,?,?)", name, parent, owner, len(data), mime, 100+n)
		if e != nil {
			return 0, "", e
		}
		if e = guard(tx); e != nil {
			return 0, "", e
		}
		if e = tx.Commit(); e != nil {
			return 0, "", e
		}
		return id, name, nil
	}
	id := uuid.NewString()
	defer removeGoogleTaskFixture(id)
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	driveImportSlots <- struct{}{}
	tgclient.UpdateGoogleImportTask(id, "alice", "processing", "listing", ws.GoogleImportProgress{AccountScope: googleAccountScope(a)})
	(&Handler{cfg: &config.Config{TempDir: t.TempDir(), UploadConcurrency: 3}}).processDrivePlanWithUpload(ctx, cancel, d, driveRef{ID: rootID}, id, dest, a, "rename", fakeUpload)
	status := tgclient.GetTask(id)
	if status == nil || status.Status != "error" || status.GoogleImport == nil || status.GoogleImport.ImportedFiles != 3 || status.GoogleImport.SkippedItems != 1 || peak.Load() != 3 || !strings.Contains(status.Message, "zero-byte") {
		t.Fatalf("real mock pool peak=%d status=%+v", peak.Load(), status)
	}
	var count int
	if e := database.RODB.Get(&count, "SELECT COUNT(*) FROM files WHERE owner='alice' AND path='/alice/Parallel fixtures' AND is_folder=0 AND message_id>0 AND size=7"); e != nil || count != 3 {
		t.Fatal("confirmed file metadata", count, e)
	}
	if e := database.RODB.Get(&count, "SELECT COUNT(*) FROM files WHERE owner='alice' AND filename='zero.txt'"); e != nil || count != 0 {
		t.Fatal("invisible zero file leaked")
	}
}

func TestV1DriveRecreatedAccountSessionAndParentDenied(t *testing.T) {
	for _, scenario := range []string{"account", "session", "parent", "commit-parent"} {
		t.Run(scenario, func(t *testing.T) {
			homeFixture(t)
			if _, _, e := createDriveFolderWithID("/alice", "Selected", "alice", false, nil); e != nil {
				t.Fatal(e)
			}
			a, dest := fixtureDriveAuthority(t, "alice", "/alice/Selected")
			mutate := func() {
				switch scenario {
				case "account":
					homeExec(t, "DELETE FROM child_accounts WHERE username='alice'")
					homeExec(t, "INSERT INTO child_accounts(username,password_hash) VALUES('alice','new-fixture')")
				case "session":
					homeExec(t, "DELETE FROM sessions WHERE token=?", a.session)
				default:
					homeExec(t, "UPDATE files SET deleted_at=CURRENT_TIMESTAMP WHERE id=?", dest.id)
					homeExec(t, "INSERT INTO files(filename,path,owner,is_folder) VALUES('Selected','/alice','alice',1)")
				}
			}
			d := mockDrive(func(r *http.Request) (int, string, string) {
				if r.URL.Query().Get("alt") == "media" {
					if scenario != "commit-parent" {
						mutate()
					}
					return 200, "payload", "application/octet-stream"
				}
				return 200, `{"id":"` + blobID + `","name":"fixture.bin","mimeType":"application/octet-stream","size":"7","capabilities":{"canDownload":true}}`, "application/json"
			})
			var calls atomic.Int32
			fakeUpload := func(ctx context.Context, filename, name, parent, mime string, cfg *config.Config, owner string, guard func(*database.WrappedTx) error) (int64, string, error) {
				calls.Add(1)
				if scenario != "commit-parent" {
					return 0, "", fmt.Errorf("unexpected upload")
				}
				mutate()
				tx, e := database.DB.Beginx()
				if e != nil {
					return 0, "", e
				}
				defer tx.Rollback()
				if e = guard(tx); e == nil {
					t.Error("same-path recreated parent accepted")
					return 0, "", fmt.Errorf("guard unexpectedly accepted")
				}
				return 0, "", e
			}
			id := uuid.NewString()
			defer removeGoogleTaskFixture(id)
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			driveImportSlots <- struct{}{}
			tgclient.UpdateGoogleImportTask(id, "alice", "processing", "listing", ws.GoogleImportProgress{AccountScope: googleAccountScope(a)})
			(&Handler{cfg: &config.Config{TempDir: t.TempDir(), UploadConcurrency: 3}}).processDrivePlanWithUpload(ctx, cancel, d, driveRef{ID: blobID}, id, dest, a, "rename", fakeUpload)
			status := tgclient.GetTask(id)
			if scenario == "account" {
				if status != nil {
					t.Fatal("new account inherited old task")
				}
			} else if status == nil || status.Status != "error" || status.GoogleImport.ImportedFiles != 0 {
				t.Fatalf("stale authority reported success %+v", status)
			}
			want := int32(0)
			if scenario == "commit-parent" {
				want = 1
			}
			if calls.Load() != want {
				t.Fatal("unexpected worker sends", calls.Load())
			}
		})
	}
}

func TestV1DriveCleanupVerifiesAbsence(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "fixture.tmp")
	if err := os.WriteFile(file, []byte("synthetic"), 0600); err != nil {
		t.Fatal(err)
	}
	if !cleanupDriveTemp(file) || !cleanupDriveTemp(file) {
		t.Fatal("known file not removed")
	}
	nonempty := filepath.Join(dir, "keep")
	if err := os.Mkdir(nonempty, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(nonempty, "child"), []byte("synthetic"), 0600); err != nil {
		t.Fatal(err)
	}
	if cleanupDriveTemp(nonempty) {
		t.Fatal("unremoved temp was incorrectly acknowledged")
	}
}
func TestV1DriveRecreatedNestedParentDenied(t *testing.T) {
	homeFixture(t)
	a, dest := fixtureDriveAuthority(t, "alice", "/alice")
	var attempts atomic.Int32
	d := mockDrive(func(r *http.Request) (int, string, string) {
		if strings.HasSuffix(r.URL.Path, "/"+rootID) {
			return 200, `{"id":"` + rootID + `","name":"Source","mimeType":"application/vnd.google-apps.folder"}`, "application/json"
		}
		if r.URL.Query().Get("alt") == "media" {
			// Selected account root unchanged; only the newly created source
			// folder is deleted and replaced at the identical logical path.
			homeExec(t, "UPDATE files SET deleted_at=CURRENT_TIMESTAMP WHERE owner='alice' AND path='/alice' AND filename='Source' AND is_folder=1")
			homeExec(t, "INSERT INTO files(filename,path,owner,is_folder) VALUES('Source','/alice','alice',1)")
			attempts.Add(1)
			// An otherwise retryable provider response must not trigger a
			// second HTTP request after the exact nested parent changed.
			return 429, "retry", "application/octet-stream"
		}
		return 200, `{"files":[{"id":"` + blobID + `","name":"fixture.bin","mimeType":"application/octet-stream","size":"7","capabilities":{"canDownload":true}}]}`, "application/json"
	})
	id := uuid.NewString()
	defer removeGoogleTaskFixture(id)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	driveImportSlots <- struct{}{}
	tgclient.UpdateGoogleImportTask(id, "alice", "processing", "listing", ws.GoogleImportProgress{AccountScope: googleAccountScope(a)})
	(&Handler{cfg: &config.Config{TempDir: t.TempDir(), UploadConcurrency: 3}}).processDrivePlanWithUpload(ctx, cancel, d, driveRef{ID: rootID}, id, dest, a, "rename", func(context.Context, string, string, string, string, *config.Config, string, func(*database.WrappedTx) error) (int64, string, error) {
		t.Error("unexpected upload to recreated nested parent")
		return 0, "", fmt.Errorf("unexpected upload")
	})
	s := tgclient.GetTask(id)
	if s == nil || s.Status != "error" || s.GoogleImport.ImportedFiles != 0 || s.GoogleImport.FailedItems != 1 || attempts.Load() != 1 {
		t.Fatalf("nested identity guard %+v", s)
	}
}
