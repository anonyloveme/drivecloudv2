package api

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"mime"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"strings"
	"sync"
	"telecloud/config"
	"telecloud/database"
	"telecloud/remoteworker"
	"telecloud/tgclient"
	"telecloud/utils"
	"telecloud/writers"
	"time"
)

// Worker gateway only accepts typed requests. It never receives database paths,
// Telegram credentials, browser session tokens, or an app temp path.
type workerGateway interface {
	Capabilities(context.Context, string) (remoteworker.Capabilities, error)
	StageInput(context.Context, string, string, string, []byte) (remoteworker.InputReceipt, error)
	Submit(context.Context, string, remoteworker.Request) (remoteworker.State, error)
	LookupAdmission(context.Context, string, string, remoteworker.Kind) (remoteworker.State, error)
	Status(context.Context, string, string, remoteworker.Kind) (remoteworker.State, error)
	Cancel(context.Context, string, string, remoteworker.Kind) (remoteworker.State, error)
	Ack(context.Context, string, string) error
	CopyVerifiedArtifact(context.Context, string, remoteworker.Artifact, string) (string, error)
}
type workerUploadFunc func(context.Context, string, string, string, string, string, *config.Config, string, func(*database.WrappedTx) error) (int64, string, error)

type workerOwner struct {
	username, session, scope string
	admin                    bool
	childID                  int64
}

var errWorkerAuth = errors.New("worker_session_required")

func captureWorkerOwner(c *gin.Context) (workerOwner, error) {
	a := workerOwner{username: c.GetString("username"), admin: c.GetBool("is_admin")}
	a.session, _ = c.Cookie("session_token")
	if a.username == "" || len(a.username) > 256 || a.session == "" || len(a.session) > 128 || database.RODB == nil {
		return a, errWorkerAuth
	}
	if !a.admin {
		if e := database.RODB.Get(&a.childID, "SELECT id FROM child_accounts WHERE username=?", a.username); e != nil || a.childID <= 0 {
			return a, errWorkerAuth
		}
	}
	if e := a.check(database.RODB); e != nil {
		return a, e
	}
	hash := sha256.Sum256([]byte(fmt.Sprintf("drivecloud-worker-owner-v1|%t|%d|%q", a.admin, a.childID, a.username)))
	a.scope = hex.EncodeToString(hash[:])
	return a, nil
}
func (a workerOwner) check(q database.Queryer) error {
	if a.username == "" || a.session == "" || q == nil {
		return errWorkerAuth
	}
	var row struct {
		Username string     `db:"username"`
		Expires  *time.Time `db:"expires_at"`
	}
	if e := q.Get(&row, "SELECT username,expires_at FROM sessions WHERE token=?", a.session); e != nil || row.Username != a.username || row.Expires == nil || !row.Expires.After(time.Now()) {
		return errWorkerAuth
	}
	var admin string
	if q.Get(&admin, "SELECT value FROM settings WHERE key=?", "admin_username") != nil || admin == "" || (admin == a.username) != a.admin {
		return errWorkerAuth
	}
	if !a.admin {
		var child struct {
			ID    int64 `db:"id"`
			Force bool  `db:"force_password_change"`
		}
		if q.Get(&child, "SELECT id,force_password_change FROM child_accounts WHERE username=?", a.username) != nil || child.ID != a.childID || child.Force {
			return errWorkerAuth
		}
	}
	return nil
}

type workerDestination struct {
	path string
	id   int64
}

func workerDest(q database.Queryer, p string, a workerOwner) (workerDestination, error) {
	if e := a.check(q); e != nil {
		return workerDestination{}, e
	}
	id, e := driveDestinationIdentity(q, p, a.username, a.admin)
	if e != nil {
		return workerDestination{}, e
	}
	return workerDestination{p, id}, nil
}
func (d workerDestination) check(q database.Queryer, a workerOwner) error {
	now, e := workerDest(q, d.path, a)
	if e != nil || now.id != d.id {
		return errors.New("worker_destination_changed")
	}
	return nil
}
func (h *Handler) workerCapabilities(ctx context.Context, a workerOwner) (remoteworker.Capabilities, error) {
	if h.worker == nil || h.workerJobs == nil || h.workerJobs.unavailable() {
		return remoteworker.Capabilities{}, remoteworker.ErrUnavailable
	}
	return h.worker.Capabilities(ctx, a.scope)
}
func workerCode(e error) string {
	switch {
	case errors.Is(e, errWorkerAuth):
		return "worker_session_required"
	case errors.Is(e, remoteworker.ErrUnavailable):
		return "worker_isolation_unavailable"
	case errors.Is(e, remoteworker.ErrUnsupportedCookieTarget):
		return "unsupported_cookie_target"
	case errors.Is(e, remoteworker.ErrDenied):
		return "worker_request_denied"
	case errors.Is(e, remoteworker.ErrInvalid):
		return "invalid_worker_result"
	default:
		return "worker_result_unknown"
	}
}
func workerHTTPError(c *gin.Context, e error) {
	code := workerCode(e)
	status := http.StatusServiceUnavailable
	switch code {
	case "worker_session_required":
		status = http.StatusUnauthorized
	case "worker_request_denied", "unsupported_cookie_target":
		status = http.StatusBadRequest
	case "invalid_worker_result", "worker_result_unknown":
		status = http.StatusBadGateway
	}
	c.JSON(status, gin.H{"error": code})
}
func workerAvailable(cap remoteworker.Capabilities, kind remoteworker.Kind) bool {
	if kind == remoteworker.Torrent {
		return cap.TorrentReady()
	}
	return cap.MediaReady()
}
func requireWorker(c *gin.Context, h *Handler, kind remoteworker.Kind) (workerOwner, remoteworker.Capabilities, bool) {
	c.Header("Cache-Control", "private, no-store")
	a, e := captureWorkerOwner(c)
	if e != nil {
		workerHTTPError(c, e)
		return a, remoteworker.Capabilities{}, false
	}
	cap, e := h.workerCapabilities(c.Request.Context(), a)
	if e != nil || !workerAvailable(cap, kind) {
		workerHTTPError(c, remoteworker.ErrUnavailable)
		return a, cap, false
	}
	return a, cap, true
}

type workerJob struct {
	owner     workerOwner
	ctx       context.Context
	cancel    context.CancelFunc
	requested bool
	terminal  string
	record    remoteworker.JournalRecord
}
type workerJobRegistry struct {
	mu                            sync.Mutex
	jobs                          map[string]*workerJob
	journal                       *remoteworker.Journal
	blocked, recovering, draining bool
	scratch                       uint64
}

func newWorkerJobs() *workerJobRegistry { return &workerJobRegistry{jobs: make(map[string]*workerJob)} }
func remoteWorkerID(id string) bool     { return strings.HasPrefix(id, "rw_") }
func (r *workerJobRegistry) reserve(a workerOwner, kinds ...remoteworker.Kind) (string, *workerJob, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.blocked || r.recovering || r.draining {
		return "", nil, remoteworker.ErrUnavailable
	}
	count := 0
	for _, v := range r.jobs {
		if v.terminal == "" {
			count++
			if v.owner.scope == a.scope {
				return "", nil, errors.New("worker_busy")
			}
		}
	}
	if count >= 2 {
		return "", nil, errors.New("worker_busy")
	}
	id := "rw_" + uuid.NewString()
	ctx, cancel := context.WithTimeout(context.Background(), 48*time.Hour)
	kind := remoteworker.Torrent
	if len(kinds) > 0 {
		kind = kinds[0]
	}
	j := &workerJob{owner: a, ctx: ctx, cancel: cancel, record: remoteworker.JournalRecord{Admission: strings.ReplaceAll(uuid.NewString(), "-", ""), Owner: a.scope, Task: id, Kind: kind, Phase: "reserved"}}
	if r.journal != nil {
		if e := r.journal.Save(j.record); e != nil {
			r.blocked = true
			cancel()
			return "", nil, remoteworker.ErrUnavailable
		}
	}
	r.jobs[id] = j
	return id, j, nil
}
func (r *workerJobRegistry) release(id string, j *workerJob) {
	if j.record.Phase == "reserved" {
		r.complete(j, "cancelled")
	}
	r.mu.Lock()
	if r.jobs[id] == j {
		delete(r.jobs, id)
	}
	r.mu.Unlock()
	j.cancel()
}
func (r *workerJobRegistry) finish(id string, j *workerJob, terminal string) {
	r.mu.Lock()
	if r.jobs[id] == j {
		j.terminal = terminal
		j.owner.session = ""
	}
	r.mu.Unlock()
	j.cancel()
	time.AfterFunc(time.Hour, func() {
		r.mu.Lock()
		if r.jobs[id] == j {
			delete(r.jobs, id)
		}
		r.mu.Unlock()
	})
}
func (r *workerJobRegistry) owns(id string, a workerOwner) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	j := r.jobs[id]
	return j != nil && j.owner.scope == a.scope
}
func (h *Handler) ownsWorkerTask(c *gin.Context, id string) bool {
	if h.workerJobs == nil {
		return false
	}
	a, e := captureWorkerOwner(c)
	return e == nil && h.workerJobs.owns(id, a)
}
func (r *workerJobRegistry) requestCancel(id string, a workerOwner) (string, error) {
	r.mu.Lock()
	j := r.jobs[id]
	if j == nil || j.owner.scope != a.scope {
		r.mu.Unlock()
		return "", errors.New("task_not_found")
	}
	if j.terminal != "" {
		v := j.terminal
		r.mu.Unlock()
		if v == "cancelled" {
			return "cancelled", nil
		}
		return "", errors.New("task_already_terminal")
	}
	j.requested = true
	cancel := j.cancel
	r.mu.Unlock()
	cancel()
	return "cancel_requested", nil
}
func (h *Handler) cancelIsolatedWorker(c *gin.Context, id string) {
	a, e := captureWorkerOwner(c)
	if e != nil {
		workerHTTPError(c, e)
		return
	}
	if h.workerJobs == nil {
		c.JSON(404, gin.H{"error": "task_not_found"})
		return
	}
	status, e := h.workerJobs.requestCancel(id, a)
	if e != nil {
		if e.Error() == "task_already_terminal" {
			c.JSON(409, gin.H{"error": "task_already_terminal"})
		} else {
			c.JSON(404, gin.H{"error": "task_not_found"})
		}
		return
	}
	if status == "cancel_requested" {
		c.JSON(202, gin.H{"status": status})
		return
	}
	c.JSON(200, gin.H{"status": "cancelled"})
}

// Poll only an acknowledged, exact owner-bound ID. On cancel or lost status,
// send one cancel request, never re-admit/retry the job, and await a bounded
// authoritative terminal state. No artifacts are imported after lost status.
func waitWorker(ctx context.Context, w workerGateway, owner string, initial remoteworker.State, progress func(int), cancelNotice func(), verifyOwner func() error) (remoteworker.State, error) {
	s := initial
	last := 0
	for {
		if verifyOwner != nil && verifyOwner() != nil {
			_, _ = stopWorker(w, owner, s)
			return remoteworker.State{}, errWorkerAuth
		}
		if ctx.Err() != nil {
			if cancelNotice != nil {
				cancelNotice()
			}
			return stopWorker(w, owner, s)
		}
		if e := remoteworker.ValidateState(s, initial.ID, initial.Kind); e != nil {
			return remoteworker.State{}, e
		}
		if s.Terminal() {
			return s, nil
		}
		if s.Percent > last {
			last = s.Percent
			if progress != nil {
				progress(last)
			}
		}
		select {
		case <-ctx.Done():
			continue
		case <-time.After(700 * time.Millisecond):
		}
		next, e := w.Status(ctx, owner, initial.ID, initial.Kind)
		if e != nil {
			if ctx.Err() != nil {
				continue
			}
			_, _ = stopWorker(w, owner, s)
			return remoteworker.State{}, remoteworker.ErrUnknown
		}
		s = next
	}
}
func stopWorker(w workerGateway, owner string, s remoteworker.State) (remoteworker.State, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 24*time.Second)
	defer cancel()
	result, e := w.Cancel(ctx, owner, s.ID, s.Kind)
	if e != nil {
		return remoteworker.State{}, remoteworker.ErrUnknown
	}
	for {
		if remoteworker.ValidateState(result, s.ID, s.Kind) != nil {
			return remoteworker.State{}, remoteworker.ErrUnknown
		}
		if result.Terminal() {
			return result, nil
		}
		select {
		case <-ctx.Done():
			return remoteworker.State{}, remoteworker.ErrUnknown
		case <-time.After(700 * time.Millisecond):
		}
		result, e = w.Status(ctx, owner, s.ID, s.Kind)
		if e != nil {
			return remoteworker.State{}, remoteworker.ErrUnknown
		}
	}
}
func workerLabel(k remoteworker.Kind) string {
	if k == remoteworker.Torrent {
		return "Torrent"
	}
	return "Media download"
}
func (h *Handler) startWorkerDownload(c *gin.Context, a workerOwner, req remoteworker.Request, d workerDestination, id string, j *workerJob) {
	if h.workerJobs == nil || h.worker == nil || j == nil {
		workerHTTPError(c, remoteworker.ErrUnavailable)
		return
	}
	if d.check(database.RODB, a) != nil {
		h.workerJobs.release(id, j)
		c.JSON(409, gin.H{"error": "worker_destination_changed"})
		return
	}
	_, finish, ok := writers.Fork(c.Request.Context(), writers.RemoteWorker)
	if !ok {
		h.workerJobs.release(id, j)
		workerHTTPError(c, remoteworker.ErrUnavailable)
		return
	}
	initial, e := h.submitWorker(c.Request.Context(), j, req)
	if e != nil {
		defer finish()
		h.workerJobs.release(id, j)
		workerHTTPError(c, e)
		return
	}
	tgclient.UpdateTaskWithSpeed(id, "downloading", 0, "worker_fetching", workerLabel(req.Kind), a.username, 0, 0, 0)
	go func() { defer finish(); h.processWorkerDownload(id, j, a, d, initial) }()
	c.JSON(http.StatusOK, gin.H{"status": "started", "task_id": id})
}
func (h *Handler) processWorkerDownload(id string, j *workerJob, a workerOwner, d workerDestination, initial remoteworker.State) {
	terminal, msg, pct := "error", "worker_result_unknown", 0
	journalPhase := "review"
	defer func() {
		tgclient.UpdateTaskWithSpeed(id, terminal, pct, msg, workerLabel(initial.Kind), a.username, 0, 0, 0)
		h.workerJobs.complete(j, journalPhase)
		h.workerJobs.finish(id, j, terminal)
	}()
	progress := func(v int) {
		if v > pct {
			pct = min(v, 99)
			tgclient.UpdateTaskWithSpeed(id, "downloading", pct, "worker_fetching", workerLabel(initial.Kind), a.username, 0, 0, 0)
		}
	}
	notice := func() {
		tgclient.UpdateTaskWithSpeed(id, "downloading", pct, "worker_cancel_requested", workerLabel(initial.Kind), a.username, 0, 0, 0)
	}
	result, e := waitWorker(j.ctx, h.worker, a.scope, initial, progress, notice, func() error { return a.check(database.RODB) })
	if e != nil {
		msg = "worker_result_unknown"
		return
	}
	switch result.State {
	case "cancelled":
		terminal, msg = "cancelled", "worker_cancelled"
		journalPhase = "cancelled"
		return
	case "unknown":
		return
	case "failed":
		msg = "worker_failed"
		journalPhase = "failed"
		return
	case "fetch_complete":
	default:
		return
	}
	if j.ctx.Err() != nil {
		// Worker may have finished before cancellation reached it, but no app upload
		// was admitted. Acknowledge export cleanup only with authoritative completion.
		ackCtx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
		defer cancel()
		if result.AckQueued || h.worker.Ack(ackCtx, a.scope, result.ID) == nil {
			journalPhase = "cancelled"
		}
		terminal, msg = "cancelled", "worker_cancelled"
		return
	}
	if result.Result == nil || remoteworker.ValidateArtifacts(result.Result.Artifacts, initial.Kind) != nil {
		return
	}
	if d.check(database.RODB, a) != nil {
		msg = "worker_destination_changed"
		return
	}
	cap, e := h.workerCapabilities(j.ctx, a)
	if e != nil || !workerAvailable(cap, initial.Kind) {
		msg = "worker_isolation_unavailable"
		return
	}
	aa := result.Result.Artifacts
	for _, artifact := range aa {
		if artifact.Bytes <= 0 {
			msg = "worker_empty_artifact_unsupported"
			return
		}
	}
	if e = h.workerJobs.manifest(j, aa); e != nil {
		msg = "worker_result_unknown"
		return
	}
	pct = 0
	tgclient.UpdateTaskWithSpeed(id, "processing", 0, "worker_importing", workerLabel(initial.Kind), a.username, 0, 0, 0)
	committed := 0
	attempted := false
	madeFolder := false
	// A multiple-file result gets a distinct folder; never merge/overwrite an
	// existing owner's folder implicitly. Relative artifact descendants stay intact.
	root := d
	dirs := map[string]workerDestination{"": d}
	for artifactIndex, artifact := range aa {
		if j.ctx.Err() != nil || d.check(database.RODB, a) != nil {
			break
		}
		cap, e = h.workerCapabilities(j.ctx, a)
		if e != nil || !workerAvailable(cap, initial.Kind) {
			msg = "worker_isolation_unavailable"
			break
		}
		// Copy one file at a time to app-only temp. The trusted export remains
		// read-only with verified resource budget; reserve app disk as well.
		_, free, e := utils.GetDiskSpace(h.cfg.TempDir)
		const reserve uint64 = 1 << 30
		if e != nil || !h.workerJobs.reserveScratch(free, reserve, uint64(artifact.Bytes)) {
			msg = "err_insufficient_storage"
			break
		}
		f, e := h.worker.CopyVerifiedArtifact(j.ctx, result.ID, artifact, h.cfg.TempDir)
		if e != nil {
			h.workerJobs.releaseScratch(uint64(artifact.Bytes))
			msg = "invalid_worker_result"
			break
		}
		e = func() error {
			defer h.workerJobs.releaseScratch(uint64(artifact.Bytes))
			if !validWorkerTemp(h.cfg.TempDir, f, artifact.Bytes) {
				return remoteworker.ErrInvalid
			}
			defer func() { os.Remove(f); os.Remove(filepath.Dir(f)) }()
			if j.ctx.Err() != nil {
				return j.ctx.Err()
			}
			if d.check(database.RODB, a) != nil {
				return errors.New("worker_destination_changed")
			}
			if err := h.workerJobs.beginArtifact(j, artifactIndex); err != nil {
				return err
			}
			if len(aa) > 1 && committed == 0 && root.path == d.path {
				root, e = makeWorkerFolder(j.ctx, a, d, d, "Torrent")
				if e != nil {
					return e
				}
				dirs[""] = root
				madeFolder = true
			}
			parts := strings.Split(artifact.Path, "/")
			name := parts[len(parts)-1]
			if validateEntryName(name) != "" {
				return remoteworker.ErrInvalid
			}
			parent := root
			for n := 1; n < len(parts); n++ {
				rel := strings.Join(parts[:n], "/")
				if old, ok := dirs[rel]; ok {
					parent = old
					continue
				}
				created, e := makeWorkerFolder(j.ctx, a, d, parent, parts[n-1])
				if e != nil {
					return e
				}
				dirs[rel] = created
				madeFolder = true
				parent = created
			}
			if parent.check(database.RODB, a) != nil || j.ctx.Err() != nil {
				return errors.New("worker_destination_changed")
			}
			guard := func(tx *database.WrappedTx) error {
				if j.ctx.Err() != nil {
					return j.ctx.Err()
				}
				if e := d.check(tx, a); e != nil {
					return e
				}
				return parent.check(tx, a)
			}
			typ := mime.TypeByExtension(path.Ext(name))
			if typ == "" {
				typ = "application/octet-stream"
			}
			attempted = true
			// The restricted synchronous uploader returns success only after confirmed
			// Telegram part metadata and the DB guard commit. No child task reports
			// completion of the parent. It never overwrites existing files.
			if h.workerUpload == nil {
				return remoteworker.ErrUnavailable
			}
			fileID, _, e := h.workerUpload(tgclient.WithVerifiedWorkerArtifact(j.ctx, artifact.Bytes, artifact.SHA256), f, name, parent.path, typ, "", h.cfg, a.username, guard)
			if e != nil {
				return e
			}
			if fileID <= 0 {
				return remoteworker.ErrUnknown
			}
			return h.workerJobs.commitArtifact(j, artifactIndex, fileID)
		}()
		if e != nil {
			msg = "worker_import_failed"
			break
		}
		committed++
		pct = committed * 100 / len(aa)
		if pct > 99 {
			pct = 99
		}
		tgclient.UpdateTaskWithSpeed(id, "processing", pct, "worker_importing", workerLabel(initial.Kind), a.username, 0, 0, 0)
	}
	if committed == len(aa) {
		// The final actual DB commit wins a racing cancellation.
		ackCtx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
		defer cancel()
		if e = h.workerJobs.persist(j, "ack_pending"); e != nil {
			msg = "worker_result_unknown"
			return
		}
		if e = h.worker.Ack(ackCtx, a.scope, result.ID); e != nil {
			msg = "worker_done_cleanup_pending"
			journalPhase = "ack_pending"
		} else {
			msg = "worker_done"
			journalPhase = "done"
		}
		terminal, pct = "done", 100
		return
	}
	// Never claim complete nor retry automatically after partial/uncertain upload.
	// The supervisor retains bounded output for controlled reconciliation, no ACK.
	if j.ctx.Err() != nil && committed == 0 && !attempted && !madeFolder && j.record.Pending == 0 {
		ackCtx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
		defer cancel()
		if e = h.worker.Ack(ackCtx, a.scope, result.ID); e == nil {
			journalPhase = "cancelled"
		}
		terminal, msg = "cancelled", "worker_cancelled"
		return
	}
	if committed > 0 || madeFolder {
		msg = "worker_partial_import"
		return
	}
	if d.check(database.RODB, a) != nil {
		msg = "worker_destination_changed"
	}
}
func makeWorkerFolder(ctx context.Context, a workerOwner, base, parent workerDestination, name string) (workerDestination, error) {
	if ctx.Err() != nil {
		return workerDestination{}, ctx.Err()
	}
	if validateEntryName(name) != "" {
		return workerDestination{}, remoteworker.ErrInvalid
	}
	unlock := database.AcquireFileInsertLock(a.username, parent.path)
	defer unlock()
	tx, e := database.DB.Beginx()
	if e != nil {
		return workerDestination{}, e
	}
	defer tx.Rollback()
	if e = base.check(tx, a); e != nil {
		return workerDestination{}, e
	}
	if e = parent.check(tx, a); e != nil {
		return workerDestination{}, e
	}
	n := database.GetUniqueFilename(tx, parent.path, name, true, 0, a.username)
	p := path.Join(parent.path, n)
	if e = checkDriveRestrictedRoot(tx, p, a.admin); e != nil {
		return workerDestination{}, e
	}
	id, e := database.InsertAndGetID(tx, "INSERT INTO files (filename,path,is_folder,owner) VALUES (?,?,1,?)", n, parent.path, a.username)
	if e != nil {
		return workerDestination{}, e
	}
	if e = database.RecordDriveActivity(tx, a.username, database.DriveFolderCreated, id, n, parent.path, 0); e != nil {
		return workerDestination{}, e
	}
	if ctx.Err() != nil {
		return workerDestination{}, ctx.Err()
	}
	if e = tx.Commit(); e != nil {
		return workerDestination{}, e
	}
	return workerDestination{p, id}, nil
}
func validWorkerTemp(temp, file string, size int64) bool {
	dir, e := filepath.Abs(temp)
	if e != nil || !filepath.IsAbs(file) || filepath.Clean(file) != file || filepath.Dir(filepath.Dir(file)) != dir || !strings.HasPrefix(filepath.Base(filepath.Dir(file)), "worker-staging-") || !strings.HasPrefix(filepath.Base(file), "worker-verified-") {
		return false
	}
	stage, e := os.Lstat(filepath.Dir(file))
	if e != nil || !stage.IsDir() || stage.Mode()&os.ModeSymlink != 0 {
		return false
	}
	st, e := os.Lstat(file)
	return e == nil && st.Mode().IsRegular() && st.Size() == size
}
