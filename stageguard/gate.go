// Package stageguard is the opt-in initial V2 staging admission boundary.
// No public route or method can reach the app before one-time root promotion.
// The external cutover controller must persist its irreversible-write journal
// before sending the exact private promotion command.
package stageguard

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"regexp"
	"sync"
	"time"
)

var hex64 = regexp.MustCompile("^[a-f0-9]{64}$")

type Identity struct {
	Version         string `json:"version"`
	Commit          string `json:"commit"`
	MigrationDigest string `json:"migration_digest"`
}

func (i Identity) Valid() bool {
	return i.Version != "" && len(i.Version) <= 64 && i.Commit != "" && len(i.Commit) <= 128 && hex64.MatchString(i.MigrationDigest)
}

type Evidence struct {
	AdminConfigured             bool `json:"admin_configured"`
	AdminHashValid              bool `json:"admin_hash_valid"`
	SchemaVerified              bool `json:"schema_verified"`
	EmbeddedAssetsVerified      bool `json:"embedded_assets_verified"`
	ReceiptQuarantineVerified   bool `json:"receipt_quarantine_verified"`
	NoUnquarantinedTaskRows     bool `json:"no_unquarantined_task_rows"`
	NoPendingCleanupJobs        bool `json:"no_pending_cleanup_jobs"`
	CleanupHeld                 bool `json:"cleanup_held"`
	BackupHeld                  bool `json:"backup_held"`
	MainTelegramAuthorized      bool `json:"main_telegram_authorized"`
	MainTelegramRunning         bool `json:"main_telegram_running"`
	MainStorageIdentityVerified bool `json:"main_storage_identity_verified"`
	LogGroupVerified            bool `json:"log_group_verified"`
	MainSessionBuffered         bool `json:"main_session_buffered"`
	BotPoolParked               bool `json:"bot_pool_parked"`
	RemoteWorkerParked          bool `json:"remote_worker_parked"`
}

func (e Evidence) ready() bool {
	return e.AdminConfigured && e.AdminHashValid && e.SchemaVerified && e.EmbeddedAssetsVerified && e.ReceiptQuarantineVerified && e.NoUnquarantinedTaskRows && e.NoPendingCleanupJobs && e.CleanupHeld && e.BackupHeld && e.MainTelegramAuthorized && e.MainTelegramRunning && e.MainStorageIdentityVerified && e.LogGroupVerified && e.MainSessionBuffered && e.BotPoolParked && e.RemoteWorkerParked
}

type Probe func(context.Context) Evidence
type Activate func(context.Context) error
type Gate struct {
	mu                            sync.Mutex
	identity                      Identity
	challenge                     string
	promoted, consumed, promoting bool
	boundary                      string
	probe                         Probe
	activate                      Activate
}

func New(identity Identity, probe Probe, activate Activate) (*Gate, error) {
	if !identity.Valid() || probe == nil || activate == nil {
		return nil, errors.New("stage_guard_policy_invalid")
	}
	var raw [32]byte
	if _, e := rand.Read(raw[:]); e != nil {
		return nil, e
	}
	challenge := hex.EncodeToString(raw[:])
	clear(raw[:])
	return &Gate{identity: identity, challenge: challenge, probe: probe, activate: activate}, nil
}
func (g *Gate) IsPromoted() bool { g.mu.Lock(); defer g.mu.Unlock(); return g.promoted }
func (g *Gate) WrapHTTP(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !g.IsPromoted() {
			w.Header().Set("Cache-Control", "no-store")
			w.Header().Set("Retry-After", "30")
			w.Header().Set("Content-Type", "application/json; charset=utf-8")
			w.WriteHeader(http.StatusServiceUnavailable)
			if r.Method != http.MethodHead {
				_, _ = io.WriteString(w, `{"error":"staged_maintenance_closed"}`)
			}
			return
		}
		next.ServeHTTP(w, r)
	})
}

type Request struct {
	Command             string   `json:"command"`
	Identity            Identity `json:"identity"`
	Challenge           string   `json:"challenge"`
	ExternalBoundarySHA string   `json:"external_irreversible_boundary_sha256"`
}
type Status struct {
	Phase                    string   `json:"phase"`
	Identity                 Identity `json:"identity"`
	Challenge                string   `json:"challenge,omitempty"`
	ReadyForPrivatePromotion bool     `json:"ready_for_private_promotion"`
	PublicHTTPAdmitted       bool     `json:"public_http_admitted"`
	PossibleWritesBoundary   bool     `json:"possible_writes_boundary"`
	ExternalBoundarySHA      string   `json:"external_irreversible_boundary_sha256,omitempty"`
	Evidence                 Evidence `json:"evidence"`
}
type Response struct {
	OK     bool   `json:"ok"`
	Error  string `json:"error,omitempty"`
	Status Status `json:"status"`
}

func (g *Gate) status(ctx context.Context) Status {
	evidence := g.probe(ctx)
	g.mu.Lock()
	defer g.mu.Unlock()
	phase := "staged_closed"
	challenge := g.challenge
	if g.promoting {
		phase = "promoting_irreversible"
		challenge = ""
	}
	if g.consumed && !g.promoting && !g.promoted {
		phase = "manual_forward_fix_only"
		challenge = ""
	}
	if g.promoted {
		phase = "promoted"
		challenge = ""
	}
	return Status{phase, g.identity, challenge, !g.consumed && evidence.ready() && ctx.Err() == nil, g.promoted, g.consumed, g.boundary, evidence}
}

// HandlePrivate is reachable only through root-authenticated Unix peer
// server below. There is no route in Gin/HTTP. A trusted root must supply the
// digest of its externally persisted irreversible-write journal; this app
// does NOT infer actual root durability from a caller boolean. No rollback
// of database from this point; possible writes even on activation error.
func (g *Gate) HandlePrivate(ctx context.Context, req Request) Response {
	if req.Command == "status" && req.Identity == (Identity{}) && req.Challenge == "" && req.ExternalBoundarySHA == "" {
		return Response{OK: true, Status: g.status(ctx)}
	}
	if req.Command != "promote" || req.Identity != g.identity || !hex64.MatchString(req.Challenge) || !hex64.MatchString(req.ExternalBoundarySHA) {
		return Response{Error: "stage_guard_request_invalid"}
	}
	// Fresh probe; do not hold lock while checking DB/runtime. No HTTP
	// admitted during probe. Promotion consumes one-time challenge before
	// any flush/bot/session write, even on error or client disconnect.
	pctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	ev := g.probe(pctx)
	if !ev.ready() || pctx.Err() != nil {
		return Response{Error: "stage_guard_readiness_unproven", Status: g.status(ctx)}
	}
	g.mu.Lock()
	if g.consumed || g.promoted || g.promoting || subtle.ConstantTimeCompare([]byte(req.Challenge), []byte(g.challenge)) != 1 {
		g.mu.Unlock()
		return Response{Error: "stage_guard_approval_replay"}
	}
	g.consumed = true
	g.promoting = true
	g.boundary = req.ExternalBoundarySHA
	g.challenge = ""
	g.mu.Unlock()
	// App-lifecycle bounded context; a disconnected requester cannot cancel an
	// irreversible activation midway. Process shutdown may still force manual
	// forward-fix; never repeat the command automatically.
	actx, done := context.WithTimeout(ctx, 3*time.Minute)
	defer done()
	e := g.activate(actx)
	g.mu.Lock()
	g.promoting = false
	if e == nil && actx.Err() == nil {
		g.promoted = true
	}
	g.mu.Unlock()
	if e != nil || actx.Err() != nil {
		return Response{Error: "stage_guard_activation_failed_manual_forward_fix", Status: g.status(ctx)}
	}
	return Response{OK: true, Status: g.status(ctx)}
}
func decodeRequest(raw []byte) (Request, error) {
	var r Request
	if len(raw) == 0 || len(raw) > 4096 {
		return r, errors.New("stage_guard_frame_invalid")
	}
	// Canonical compact JSON prevents duplicate/unknown keys and trailing
	// bytes. Root client must use exact fixed fields/order.
	if e := json.Unmarshal(raw, &r); e != nil {
		return r, errors.New("stage_guard_frame_invalid")
	}
	b, e := json.Marshal(r)
	if e != nil || string(b) != string(raw) {
		return r, errors.New("stage_guard_frame_invalid")
	}
	return r, nil
}
