// Package writers implements a private root-operated application work fence.
// It is deliberately independent of HTTP auth and never authorizes storage
// migration. A drain means safe to stop, NOT absence of Telegram session IO;
// the host must prove the old app and all external writers are dead before copy.
package writers

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"regexp"
	"strings"
	"sync"
)

type Kind string

const (
	API          Kind = "api"
	WebDAV       Kind = "webdav"
	S3           Kind = "s3"
	Vault        Kind = "vault"
	Upload       Kind = "upload"
	RemoteWorker Kind = "remote_worker"
	Google       Kind = "google"
	Telegram     Kind = "telegram"
	Maintenance  Kind = "maintenance_jobs"
	Backup       Kind = "backup"
)

var categories = []Kind{API, WebDAV, S3, Vault, Upload, RemoteWorker, Google, Telegram, Maintenance, Backup}
var ErrFenced = errors.New("writer_admission_fenced")
var jobPattern = regexp.MustCompile("^[0-9a-f]{32}$")
var artifactPattern = regexp.MustCompile("^[0-9a-f]{64}$")

type identity struct {
	Job string `json:"job_id"`
	SHA string `json:"artifact_sha256"`
}
type marker struct {
	Protocol int        `json:"protocol"`
	Current  identity   `json:"current"`
	Consumed []identity `json:"consumed"`
}
type Request struct {
	Protocol       int    `json:"protocol"`
	Command        string `json:"command"`
	JobID          string `json:"job_id"`
	ArtifactSHA256 string `json:"artifact_sha256"`
}
type Response struct {
	Protocol                int           `json:"protocol"`
	OK                      bool          `json:"ok"`
	Error                   string        `json:"error"`
	JobID                   string        `json:"job_id"`
	ArtifactSHA256          string        `json:"artifact_sha256"`
	Fenced                  bool          `json:"fenced"`
	Active                  int           `json:"active"`
	Coverage                map[Kind]bool `json:"coverage"`
	ReadyToStop             bool          `json:"ready_to_stop"`
	TelegramSessionMayFlush bool          `json:"telegram_session_may_flush"`
	ReadyToRelease          bool          `json:"ready_to_release"`
}
type Gate struct {
	mu                         sync.Mutex
	state                      marker
	active                     map[Kind]int
	sockets                    map[*lease]context.CancelFunc
	configured, fault, started bool
	persist                    func(marker, marker) error
	workerIdle                 func() bool
	releaseReady               func() bool
	// Session storage callbacks remain allowed; host MUST stop app before snapshot.
	sessionActive int
	runtimeActive int
	revision      uint64
}
type lease struct {
	g      *Gate
	kind   Kind
	active bool
}
type leaseKey struct{}

func New() *Gate {
	return &Gate{state: marker{Protocol: 1, Consumed: []identity{}}, active: make(map[Kind]int), sockets: make(map[*lease]context.CancelFunc)}
}

var current = New()

func (g *Gate) closed() bool { return g.fault || g.state.Current.Job != "" }
func validKind(k Kind) bool {
	for _, x := range categories {
		if x == k {
			return true
		}
	}
	return false
}
func (g *Gate) acquire(ctx context.Context, k Kind, continued Kind) (context.Context, func(), bool) {
	if !validKind(k) {
		return ctx, nil, false
	}
	g.mu.Lock()
	parent, _ := ctx.Value(leaseKey{}).(*lease)
	hasParent := parent != nil && parent.g == g && parent.active
	if g.closed() && !hasParent && !(continued != "" && g.active[continued] > 0) {
		g.mu.Unlock()
		return ctx, nil, false
	}
	l := &lease{g, k, true}
	g.active[k]++
	g.revision++
	g.mu.Unlock()
	done := func() {
		g.mu.Lock()
		defer g.mu.Unlock()
		if l.active {
			l.active = false
			g.active[k]--
			g.revision++
			delete(g.sockets, l)
		}
	}
	return context.WithValue(ctx, leaseKey{}, l), done, true
}
func Acquire(k Kind) (func(), bool) {
	_, done, ok := current.acquire(context.Background(), k, "")
	return done, ok
}
func Admitted() bool { current.mu.Lock(); defer current.mu.Unlock(); return !current.closed() }

// Fork retains an admitted request/task before spawning detached work. Parent
// authorization cannot be forged with an exposed string or an expired context.
func Fork(ctx context.Context, k Kind) (context.Context, func(), bool) {
	return current.acquire(context.WithoutCancel(ctx), k, "")
}

// RetainScope is ONLY used where a dependency interface has no context and its
// synchronous call chain is a documented parent entrypoint of kind parent.
// Acquire before the original parent returns; never use for fresh intake.
func RetainScope(k, parent Kind) (func(), bool) {
	_, done, ok := current.acquire(context.Background(), k, parent)
	return done, ok
}

// ReserveRestart is a process-lifetime lease in managed deployments. The
// request is rejected if the updater fence already won; manual restart that
// won first makes drain false until that process has actually exited.
func ReserveRestart() bool {
	g := current
	g.mu.Lock()
	defer g.mu.Unlock()
	if !g.configured {
		return true
	}
	if g.closed() {
		return false
	}
	g.active[Maintenance]++
	g.revision++
	return true
}
func Managed() bool { current.mu.Lock(); defer current.mu.Unlock(); return current.configured }
func RuntimeSession() func() {
	g := current
	g.mu.Lock()
	g.runtimeActive++
	g.mu.Unlock()
	var once sync.Once
	return func() { once.Do(func() { g.mu.Lock(); g.runtimeActive--; g.mu.Unlock() }) }
}
func RuntimeIdle() bool {
	current.mu.Lock()
	defer current.mu.Unlock()
	return current.runtimeActive == 0 && current.sessionActive == 0
}
func Session() func() {
	g := current
	g.mu.Lock()
	g.sessionActive++
	g.revision++
	g.mu.Unlock()
	var once sync.Once
	return func() { once.Do(func() { g.mu.Lock(); g.sessionActive--; g.revision++; g.mu.Unlock() }) }
}
func ConfigureHooks(workerIdle, releaseReady func() bool) {
	current.mu.Lock()
	defer current.mu.Unlock()
	current.workerIdle = workerIdle
	current.releaseReady = releaseReady
	current.started = true
	current.revision++
}
func httpKind(path string) Kind {
	switch {
	case path == "/webdav" || strings.HasPrefix(path, "/webdav/"):
		return WebDAV
	case path == "/s3" || strings.HasPrefix(path, "/s3/"):
		return S3
	case strings.Contains(path, "/vault"):
		return Vault
	case strings.Contains(path, "/gdrive"):
		return Google
	case strings.Contains(path, "/backup"):
		return Backup
	default:
		return API
	}
}
func WrapHTTP(next http.Handler) http.Handler { return current.WrapHTTP(next) }
func (g *Gate) WrapHTTP(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ctx, done, ok := g.acquire(r.Context(), httpKind(r.URL.Path), "")
		if !ok {
			w.Header().Set("Cache-Control", "no-store")
			w.Header().Set("Retry-After", "10")
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusServiceUnavailable)
			if r.Method != "HEAD" {
				_, _ = io.WriteString(w, `{"error":"writer_admission_fenced"}`)
			}
			return
		}
		defer done()
		if r.URL.Path == "/api/ws" {
			var cancel context.CancelFunc
			ctx, cancel = context.WithCancel(ctx)
			defer cancel()
			l, _ := ctx.Value(leaseKey{}).(*lease)
			g.mu.Lock()
			g.sockets[l] = cancel
			if g.closed() {
				cancel()
			}
			g.mu.Unlock()
		}
		next.ServeHTTP(w, r.WithContext(ctx))
	})
}
func validID(i identity) bool {
	return jobPattern.MatchString(i.Job) && artifactPattern.MatchString(i.SHA)
}
func (g *Gate) responseLocked(ok bool, err string, worker, appReady bool) Response {
	coverage := make(map[Kind]bool, len(categories))
	n := 0
	for _, k := range categories {
		n += g.active[k]
		coverage[k] = g.closed() && g.configured && g.started && !g.fault && g.active[k] == 0
	}
	// A live process can still persist Telegram session state. Telegram
	// application intake is closed, but no all-writers-zero assertion here.
	coverage[Telegram] = false
	coverage[RemoteWorker] = coverage[RemoteWorker] && worker
	ready := g.configured && g.started && !g.fault && g.closed() && n == 0 && g.sessionActive == 0 && worker && appReady
	releaseReady := g.configured && g.started && !g.fault && g.closed() && appReady
	return Response{1, ok, err, g.state.Current.Job, g.state.Current.SHA, g.closed(), n + g.sessionActive, coverage, ready, true, releaseReady}
}
func (g *Gate) Handle(req Request) Response {
	g.mu.Lock()
	wi, rr, revision, wasClosed := g.workerIdle, g.releaseReady, g.revision, g.closed()
	g.mu.Unlock()
	// Never call external probes under the admission mutex; they may acquire
	// registry/client locks. With the fence closed and all active leases zero,
	// no new application work can start between the probe and returned status.
	worker, appReady := wi != nil && wi(), rr != nil && rr()
	g.mu.Lock()
	defer g.mu.Unlock()
	stable := revision == g.revision && wasClosed
	respond := func(ok bool, e string) Response { return g.responseLocked(ok, e, worker && stable, appReady) }
	if !g.configured || g.fault || req.Protocol != 1 {
		return respond(false, "writer_control_unavailable")
	}
	id := identity{req.JobID, req.ArtifactSHA256}
	if req.Command == "status" {
		if id != (identity{}) && (!validID(id) || id != g.state.Current) {
			return respond(false, "writer_identity_mismatch")
		}
		return respond(true, "")
	}
	if !validID(id) {
		return respond(false, "writer_identity_invalid")
	}
	switch req.Command {
	case "fence":
		if g.state.Current != (identity{}) {
			if g.state.Current == id {
				return respond(true, "")
			}
			return respond(false, "writer_other_job")
		}
		if len(g.state.Consumed) >= 512 {
			return respond(false, "writer_history_full")
		}
		for _, used := range g.state.Consumed {
			if used.Job == id.Job {
				return respond(false, "writer_job_replay")
			}
		}
		// Lock closes admissions before durable marker persists. On uncertainty stay
		// closed until operator reviews; NEVER automatically reopen.
		prior := g.state
		g.state.Current = id
		if err := g.persist(prior, g.state); err != nil {
			g.fault = true
			return respond(false, "writer_persistence_failed")
		}
		for _, cancel := range g.sockets {
			cancel()
		}
		return respond(true, "")
	case "release":
		if g.state.Current != id {
			return respond(false, "writer_identity_mismatch")
		}
		status := g.responseLocked(true, "", worker, appReady)
		if !status.ReadyToRelease {
			return respond(false, "writer_release_not_ready")
		}
		next := marker{1, identity{}, append(append([]identity{}, g.state.Consumed...), id)}
		if err := g.persist(g.state, next); err != nil {
			g.fault = true
			return respond(false, "writer_persistence_failed")
		}
		g.state = next
		return respond(true, "")
	default:
		return respond(false, "writer_command_invalid")
	}
}
func decode(raw []byte) (Request, error) {
	var r Request
	if len(raw) == 0 || len(raw) > 4096 || json.Unmarshal(raw, &r) != nil {
		return r, errors.New("writer_frame_invalid")
	}
	b, e := json.Marshal(r)
	if e != nil || string(b) != string(raw) {
		return r, errors.New("writer_frame_invalid")
	}
	return r, nil
}
