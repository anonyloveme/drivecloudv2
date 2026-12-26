package api

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"github.com/gin-gonic/gin"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"telecloud/config"
	"telecloud/database"
	"telecloud/remoteworker"
	"telecloud/tgclient"
	"testing"
	"time"
)

const fixtureRemoteToken = "fixture-worker-session"

var fixtureRemoteJob = strings.Repeat("b", 32)
var fixtureRemotePayload = []byte("synthetic worker result")

func workerFixture(t *testing.T) workerOwner {
	t.Helper()
	homeFixture(t)
	homeExec(t, "INSERT INTO sessions(token,username,expires_at) VALUES(?,?,?)", fixtureRemoteToken, "admin", time.Now().Add(time.Hour))
	homeExec(t, "INSERT INTO sessions(token,username,expires_at) VALUES(?,?,?)", "fixture-alice", "alice", time.Now().Add(time.Hour))
	homeExec(t, "INSERT INTO files(filename,path,owner,is_folder) VALUES('Empty','/','admin',1),('Taken','/','alice',1)")
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Request = httptest.NewRequest("GET", "/", nil)
	c.Request.AddCookie(&http.Cookie{Name: "session_token", Value: fixtureRemoteToken})
	c.Set("username", "admin")
	c.Set("is_admin", true)
	a, e := captureWorkerOwner(c)
	if e != nil {
		t.Fatal(e)
	}
	return a
}

type fakeWorker struct {
	cap                         remoteworker.Capabilities
	submit                      remoteworker.State
	response                    remoteworker.State
	statusErr                   error
	submitErr                   error
	lookups                     int
	lastAdmission               string
	cancelState                 remoteworker.State
	ack, copy, submits, cancels int
	copied                      []byte
	ackGuard                    func()
}

func (f *fakeWorker) Capabilities(context.Context, string) (remoteworker.Capabilities, error) {
	return f.cap, nil
}
func (f *fakeWorker) StageInput(context.Context, string, string, string, []byte) (remoteworker.InputReceipt, error) {
	return remoteworker.InputReceipt{}, remoteworker.ErrDenied
}
func (f *fakeWorker) Submit(_ context.Context, _ string, req remoteworker.Request) (remoteworker.State, error) {
	f.lastAdmission = req.AdmissionID
	f.submits++
	return f.submit, f.submitErr
}
func (f *fakeWorker) LookupAdmission(_ context.Context, _ string, admission string, _ remoteworker.Kind) (remoteworker.State, error) {
	f.lookups++
	if admission != f.lastAdmission {
		return remoteworker.State{}, remoteworker.ErrDenied
	}
	return f.submit, nil
}
func (f *fakeWorker) Status(context.Context, string, string, remoteworker.Kind) (remoteworker.State, error) {
	return f.response, f.statusErr
}
func (f *fakeWorker) Cancel(context.Context, string, string, remoteworker.Kind) (remoteworker.State, error) {
	f.cancels++
	return f.cancelState, nil
}
func (f *fakeWorker) Ack(context.Context, string, string) error {
	if f.ackGuard != nil {
		f.ackGuard()
	}
	f.ack++
	return nil
}
func (f *fakeWorker) CopyVerifiedArtifact(_ context.Context, job string, a remoteworker.Artifact, temp string) (string, error) {
	f.copy++
	if job != fixtureRemoteJob || a.Bytes != int64(len(f.copied)) {
		return "", remoteworker.ErrInvalid
	}
	s := sha256.Sum256(f.copied)
	if hex.EncodeToString(s[:]) != a.SHA256 {
		return "", remoteworker.ErrInvalid
	}
	stage, e := os.MkdirTemp(temp, "worker-staging-*")
	if e != nil {
		return "", e
	}
	out, e := os.CreateTemp(stage, "worker-verified-*")
	if e != nil {
		return "", e
	}
	_, e = out.Write(f.copied)
	_ = out.Close()
	return out.Name(), e
}
func workerMock() *fakeWorker {
	s := sha256.Sum256(fixtureRemotePayload)
	return &fakeWorker{cap: remoteworker.Capabilities{Protocol: 1, DurableAdmission: true, MediaInfo: true, MediaDownload: true, Torrent: true, ArtifactExport: true}, submit: remoteworker.State{ID: fixtureRemoteJob, Kind: remoteworker.Torrent, State: "queued"}, response: remoteworker.State{ID: fixtureRemoteJob, Kind: remoteworker.Torrent, State: "fetch_complete", Percent: 100, Result: &remoteworker.Outcome{Status: "complete", Artifacts: []remoteworker.Artifact{{Path: "fixture.bin", Bytes: int64(len(fixtureRemotePayload)), SHA256: hex.EncodeToString(s[:])}}}}, cancelState: remoteworker.State{ID: fixtureRemoteJob, Kind: remoteworker.Torrent, State: "cancelled", Result: &remoteworker.Outcome{Status: "cancelled"}}, copied: fixtureRemotePayload}
}
func TestIsolatedWorkerAdmissionDestinationAndOwnership(t *testing.T) {
	a := workerFixture(t)
	d, e := workerDest(database.RODB, "/Empty", a)
	if e != nil || d.id <= 0 {
		t.Fatal("empty owned destination rejected", e)
	}
	if _, e = workerDest(database.RODB, "/Taken", a); e == nil {
		t.Fatal("foreign destination accepted")
	}
	if _, e = workerDest(database.RODB, "/missing", a); e == nil {
		t.Fatal("missing destination accepted")
	}
	homeExec(t, "UPDATE files SET deleted_at=CURRENT_TIMESTAMP WHERE id=?", d.id)
	homeExec(t, "INSERT INTO files(filename,path,owner,is_folder) VALUES('Empty','/','admin',1)")
	if d.check(database.RODB, a) == nil {
		t.Fatal("changed destination identity accepted")
	}
	forged := a
	forged.username = "alice"
	if forged.check(database.RODB) == nil {
		t.Fatal("forged session accepted")
	}
	homeExec(t, "UPDATE sessions SET expires_at=? WHERE token=?", time.Now().Add(-time.Hour), fixtureRemoteToken)
	if a.check(database.RODB) == nil {
		t.Fatal("expired session accepted")
	}
}
func TestIsolatedWorkerUnavailableNoLegacyFallback(t *testing.T) {
	_ = workerFixture(t)
	f := workerMock()
	f.cap.ArtifactExport = false
	h := &Handler{worker: f, workerJobs: newWorkerJobs(), cfg: &config.Config{TempDir: t.TempDir()}}
	c, w := workerContext("GET", "/api/torrent/status", nil)
	h.handleGetTorrentStatus(c)
	if w.Code != 200 || !strings.Contains(w.Body.String(), "\"enabled\":false") {
		t.Fatal(w.Code, w.Body.String())
	}
	c, w = workerContext("POST", "/api/torrent/add", url.Values{"input": {"https://example.invalid/a.torrent"}, "path": {"/Empty"}})
	h.handlePostTorrentAdd(c)
	if w.Code != 503 || f.submits != 0 {
		t.Fatal("unattested service admitted task", w.Code, f.submits)
	}
	f.cap.ArtifactExport = true
	c, w = workerContext("POST", "/api/torrent/add", url.Values{"input": {"https://example.invalid/a.torrent"}, "path": {"/missing"}})
	h.handlePostTorrentAdd(c)
	if w.Code != 404 || f.submits != 0 {
		t.Fatal("missing destination admitted", w.Code, f.submits)
	}
	c, w = workerContext("POST", "/api/torrent/upload", nil)
	h.handlePostTorrentUpload(c)
	if w.Code != 503 || f.submits != 0 {
		t.Fatal("unattested upload admitted", w.Code, f.submits)
	}
}
func workerContext(method, p string, form url.Values) (*gin.Context, *httptest.ResponseRecorder) {
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	payload := ""
	if form != nil {
		payload = form.Encode()
	}
	c.Request = httptest.NewRequest(method, p, strings.NewReader(payload))
	c.Request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	c.Request.AddCookie(&http.Cookie{Name: "session_token", Value: fixtureRemoteToken})
	c.Set("username", "admin")
	c.Set("is_admin", true)
	return c, w
}
func TestIsolatedWorkerConfirmedImportAndFailures(t *testing.T) {
	for _, name := range []string{"success", "digest mismatch", "unknown status", "commit failed", "owner revoked", "cancel before upload"} {
		t.Run(name, func(t *testing.T) {
			a := workerFixture(t)
			d, e := workerDest(database.RODB, "/Empty", a)
			if e != nil {
				t.Fatal(e)
			}
			f := workerMock()
			h := &Handler{worker: f, workerJobs: newWorkerJobs(), cfg: &config.Config{TempDir: t.TempDir()}}
			id, j, e := h.workerJobs.reserve(a)
			if e != nil {
				t.Fatal(e)
			}
			imported := 0
			h.workerUpload = func(_ context.Context, temp, name, parent, typ, _ string, _ *config.Config, owner string, guard func(*database.WrappedTx) error) (int64, string, error) {
				if f.ack != 0 || owner != "admin" || parent != "/Empty" || name != "fixture.bin" {
					t.Fatal("wrong owner/destination or premature ACK")
				}
				b, e := os.ReadFile(temp)
				if e != nil || string(b) != string(fixtureRemotePayload) {
					t.Fatal("wrong imported bytes")
				}
				tx, e := database.DB.Beginx()
				if e != nil {
					return 0, "", e
				}
				defer tx.Rollback()
				if e = guard(tx); e != nil {
					return 0, "", e
				}
				if name == "fixture.bin" && f.ack != 0 {
					t.Fatal("premature ACK")
				}
				if name == "fixture.bin" && t.Name() == "TestIsolatedWorkerConfirmedImportAndFailures/commit_failed" {
					return 0, "", errors.New("fixture commit failed")
				}
				fid, e := database.InsertAndGetID(tx, "INSERT INTO files(filename,path,owner,size,is_folder,message_id,mime_type) VALUES(?,?,?,?,0,123,?)", name, parent, owner, len(b), typ)
				if e != nil {
					return 0, "", e
				}
				if e = tx.Commit(); e != nil {
					return 0, "", e
				}
				imported++
				return fid, name, nil
			}
			f.ackGuard = func() {
				if name == "success" && imported != 1 {
					t.Fatal("ACK before verified commit")
				}
			}
			switch name {
			case "digest mismatch":
				f.copied = []byte("invalid bytes")
			case "unknown status":
				f.statusErr = errors.New("lost status")
			case "owner revoked":
				homeExec(t, "DELETE FROM sessions WHERE token=?", fixtureRemoteToken)
			case "cancel before upload":
				if state, e := h.workerJobs.requestCancel(id, a); e != nil || state != "cancel_requested" {
					t.Fatal("cancel not pending", state, e)
				}
			}
			h.processWorkerDownload(id, j, a, d, f.submit)
			got := tgclient.GetTask(id)
			if got == nil {
				t.Fatal("missing task status")
			}
			if name == "success" {
				if got.Status != "done" || f.ack != 1 || f.copy != 1 || imported != 1 {
					t.Fatalf("not confirmed: %s %d %d %d", got.Status, f.ack, f.copy, imported)
				}
			} else {
				if got.Status == "done" || f.ack != 0 || imported != 0 {
					t.Fatalf("false success %s %d %d", got.Status, f.ack, imported)
				}
				if name == "cancel before upload" && (got.Status != "cancelled" || f.cancels != 1 || f.copy != 0) {
					t.Fatal("cancel not authoritative")
				}
			}
			files, e := os.ReadDir(h.cfg.TempDir)
			if e != nil || len(files) != 0 {
				t.Fatal("private temp not cleaned")
			}
		})
	}
}
func TestIsolatedWorkerCancellationScope(t *testing.T) {
	a := workerFixture(t)
	r := newWorkerJobs()
	id, j, e := r.reserve(a)
	if e != nil {
		t.Fatal(e)
	}
	defer r.release(id, j)
	other := a
	other.scope = strings.Repeat("f", 64)
	if _, e = r.requestCancel(id, other); e == nil || j.ctx.Err() != nil {
		t.Fatal("foreign cancel")
	}
	if _, _, e = r.reserve(a); e == nil {
		t.Fatal("duplicate owner admission")
	}
	if s, e := r.requestCancel(id, a); s != "cancel_requested" || e != nil || j.ctx.Err() == nil {
		t.Fatal("cancel not requested")
	}
	r.finish(id, j, "done")
	if s, e := r.requestCancel(id, a); s == "cancelled" || e == nil {
		t.Fatal("late cancellation overwrote commit")
	}
}

func TestIsolatedWorkerRecreatedAccountCannotSeeTask(t *testing.T) {
	_ = workerFixture(t)
	old := childFixtureOwner(t, "fixture-alice")
	h := &Handler{workerJobs: newWorkerJobs()}
	id, j, e := h.workerJobs.reserve(old)
	if e != nil {
		t.Fatal(e)
	}
	defer h.workerJobs.release(id, j)
	tgclient.UpdateTaskWithSpeed(id, "downloading", 3, "worker_fetching", "Torrent", "alice", 0, 0, 0)
	request := func(token string, progress bool) *httptest.ResponseRecorder {
		w := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(w)
		c.Request = httptest.NewRequest("GET", "/api/tasks?known="+id, nil)
		c.Request.AddCookie(&http.Cookie{Name: "session_token", Value: token})
		c.Set("username", "alice")
		c.Set("is_admin", false)
		if progress {
			c.Params = gin.Params{{Key: "task_id", Value: id}}
			h.handleGetProgress(c)
		} else {
			h.handleGetTasks(c)
		}
		return w
	}
	if w := request("fixture-alice", false); w.Code != 200 || !strings.Contains(w.Body.String(), id) {
		t.Fatal("owner task missing")
	}
	if w := request("fixture-alice", true); w.Code != 200 {
		t.Fatal("owner progress missing")
	}
	homeExec(t, "DELETE FROM sessions WHERE username='alice'")
	homeExec(t, "DELETE FROM child_accounts WHERE username='alice'")
	homeExec(t, "INSERT INTO child_accounts(username,password_hash) VALUES('alice','new-fixture')")
	homeExec(t, "INSERT INTO sessions(token,username,expires_at) VALUES('recreated','alice',?)", time.Now().Add(time.Hour))
	if w := request("recreated", false); w.Code != 200 || strings.Contains(w.Body.String(), id) {
		t.Fatal("old worker id leaked")
	}
	if w := request("recreated", true); w.Code != 404 {
		t.Fatal("old worker progress leaked")
	}
}
func TestIsolatedWorkerEmptyExportRejectedBeforeAnyImport(t *testing.T) {
	a := workerFixture(t)
	d, e := workerDest(database.RODB, "/Empty", a)
	if e != nil {
		t.Fatal(e)
	}
	f := workerMock()
	sum := sha256.Sum256(nil)
	f.response.Result.Artifacts = append(f.response.Result.Artifacts, remoteworker.Artifact{Path: "empty.txt", Bytes: 0, SHA256: hex.EncodeToString(sum[:])})
	h := &Handler{worker: f, workerJobs: newWorkerJobs(), cfg: &config.Config{TempDir: t.TempDir()}}
	id, j, e := h.workerJobs.reserve(a)
	if e != nil {
		t.Fatal(e)
	}
	h.processWorkerDownload(id, j, a, d, f.submit)
	got := tgclient.GetTask(id)
	if got == nil || got.Status != "error" || got.Message != "worker_empty_artifact_unsupported" || f.copy != 0 || f.ack != 0 {
		t.Fatal("empty export was partially imported or acknowledged")
	}
}
func TestIsolatedWorkerLegacyProxyNeverDials(t *testing.T) {
	hit := false
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { hit = true; w.Write([]byte("fixture")) }))
	defer s.Close()
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest("GET", "/api/proxy/image?url="+url.QueryEscape(s.URL), nil)
	(&Handler{}).handleGetProxyImage(c)
	c.Writer.WriteHeaderNow()
	if w.Code != 410 || hit {
		t.Fatal("legacy proxy performed direct fetch")
	}
}

func privateWorkerJournalFixture(t *testing.T) string {
	t.Helper()
	parent, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(parent, "ledger")
	if err = os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	if err = os.Chmod(dir, 0700); err != nil {
		t.Fatal(err)
	}
	return dir
}

func TestIsolatedWorkerLostAdmissionResponseAndRecovery(t *testing.T) {
	a := workerFixture(t)
	journalDir := privateWorkerJournalFixture(t)
	journal, _, e := remoteworker.OpenJournal(journalDir)
	if e != nil {
		t.Fatal(e)
	}
	r := newWorkerJobs()
	r.journal = journal
	f := workerMock()
	f.submitErr = errors.New("lost submit response")
	h := &Handler{worker: f, workerJobs: r}
	id, j, e := r.reserve(a, remoteworker.Torrent)
	if e != nil {
		t.Fatal(e)
	}
	s, e := h.submitWorker(context.Background(), j, remoteworker.Request{Kind: remoteworker.Torrent, Target: "https://example.invalid/fixture.torrent"})
	if e != nil || s.ID != fixtureRemoteJob || f.submits != 1 || f.lookups != 1 || f.lastAdmission != j.record.Admission {
		t.Fatal("lost submission not resolved by same opaque admission")
	}
	if e = r.manifest(j, f.response.Result.Artifacts); e != nil {
		t.Fatal(e)
	}
	if e = r.beginArtifact(j, 0); e != nil {
		t.Fatal(e)
	}
	if e = r.commitArtifact(j, 0, 987); e != nil {
		t.Fatal(e)
	}
	// Simulate DB rollback/missing file after an app restart. A persisted nonzero
	// receipt alone is not permission to ACK-delete the last worker export.
	j.cancel()
	journal.Close()
	journal, old, e := remoteworker.OpenJournal(journalDir)
	if e != nil || len(old) != 1 {
		t.Fatal("journal restart", e)
	}
	defer journal.Close()
	rr := newWorkerJobs()
	rr.journal = journal
	rr.recovering = true
	f.lookups = 0
	rr.recover(f, old)
	if !rr.needsReview() || f.ack != 0 || f.lookups != 0 {
		t.Fatal("committed receipt without DB evidence auto-cleared")
	}
	if _, _, e = rr.reserve(a, remoteworker.Torrent); e == nil {
		t.Fatal("new job admitted during review")
	}
	_ = id
}
