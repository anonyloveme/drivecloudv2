package api

// Explicitly constructed candidate service. Not wired to SetupRouter or main;
// mandatory legacy gate remains active. All real deployment bindings require
// independently approved synthetic Telegram roundtrip and hard quota/traffic
// policy. Tests supply synthetic dependencies.
import (
	"context"
	"crypto/hmac"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"telecloud/backupv2"
	"telecloud/database"
	"time"

	"github.com/gin-gonic/gin"
)

type SecureBackupOptions struct {
	DeploymentProof         string
	ExpectedScope           backupv2.Scope
	Control                 *backupv2.Control
	StageParent             string
	Source                  func() *sql.DB
	MasterKey               func() ([]byte, error) // return independent caller-owned copy; cleared by service
	Storage                 func(context.Context, string) (backupv2.Store, error)
	AcquireLease            func(context.Context, string) (BackupResourceLease, error)
	Admitted                func() bool // real workload and hard quota gate, rechecked at each stage
	Limits                  backupv2.Limits
	TransfersApproved       bool   // default false, only after verified real synthetic release gate
	SiteOrigin              string // HTTPS trusted site, or explicit loopback HTTP for local testing
	TrustedLoopbackTLSProxy bool
}
type SecureBackupService struct {
	opt                 SecureBackupOptions
	ctx                 context.Context
	cancel              context.CancelFunc
	mu                  sync.Mutex
	lease               BackupResourceLease
	busy, closed        bool
	schedulerActive     bool
	action, id, outcome string
	wg                  sync.WaitGroup
}

func NewSecureBackupService(ctx context.Context, opt SecureBackupOptions) (*SecureBackupService, error) {
	if ctx == nil || opt.Control == nil || opt.StageParent == "" || opt.Source == nil || opt.MasterKey == nil || opt.Storage == nil || opt.Admitted == nil || !opt.Limits.Valid() || !validBackupOrigin(opt.SiteOrigin) || opt.TransfersApproved && opt.AcquireLease == nil {
		return nil, backupv2.ErrInvalid
	}
	c, cancel := context.WithCancel(ctx)
	s := &SecureBackupService{opt: opt, ctx: c, cancel: cancel}

	return s, nil
}

// StartAfterPromotion is host-only. A status request never starts automatic work.
func (s *SecureBackupService) StartAfterPromotion() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed || !s.opt.TransfersApproved || !s.opt.Admitted() || !validProof(s.opt.DeploymentProof) {
		return backupv2.ErrBusy
	}
	if !s.schedulerActive {
		s.wg.Add(1)
		s.schedulerActive = true
		go s.daily()
	}
	return nil
}
func (s *SecureBackupService) approvedScope() backupv2.Scope {
	x := s.opt.ExpectedScope
	x.OwnerID = s.opt.Control.OwnerID()
	return x
}
func (s *SecureBackupService) proofCtx(c context.Context) context.Context {
	return backupv2.WithDeploymentProof(c, s.opt.DeploymentProof)
}
func (s *SecureBackupService) Close() error {
	s.mu.Lock()
	s.closed = true
	s.cancel()
	s.mu.Unlock()
	s.wg.Wait()
	return s.opt.Control.Close()
}
func (s *SecureBackupService) claim(action, id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed || s.busy || !s.opt.TransfersApproved || !s.opt.Admitted() {
		return backupv2.ErrBusy
	}
	if s.opt.AcquireLease == nil {
		return backupv2.ErrBusy
	}
	lease, e := s.opt.AcquireLease(s.ctx, action)
	if e != nil || lease == nil {
		if lease != nil {
			lease.Release()
		}
		return backupv2.ErrBusy
	}
	if !lease.Valid() {
		lease.Release()
		return backupv2.ErrBusy
	}
	s.lease = lease
	s.busy = true
	s.action = action
	s.id = id
	s.outcome = "running"
	s.wg.Add(1)
	return nil
}
func backupCode(e error) string {
	switch {
	case e == nil:
		return "verified"
	case errors.Is(e, backupv2.ErrBusy):
		return "busy"
	case errors.Is(e, backupv2.ErrKeyUnverified):
		return "key_unverified"
	case errors.Is(e, backupv2.ErrKey):
		return "key_invalid"
	case errors.Is(e, backupv2.ErrScope):
		return "scope_unavailable"
	case errors.Is(e, backupv2.ErrIntegrity):
		return "integrity_failed"
	case errors.Is(e, backupv2.ErrDisk):
		return "staging_unavailable"
	case errors.Is(e, backupv2.ErrUncertainCommit):
		return "needs_reconciliation"
	case errors.Is(e, backupv2.ErrNoManifest):
		return "incomplete_no_manifest"
	case errors.Is(e, backupv2.ErrInvalid):
		return "invalid_request"
	default:
		return "operation_failed"
	}
}
func (s *SecureBackupService) finish(e error) {
	s.mu.Lock()
	if s.lease != nil {
		s.lease.Release()
		s.lease = nil
	}
	s.busy = false
	s.outcome = backupCode(e)
	s.mu.Unlock()
	s.wg.Done()
}
func (s *SecureBackupService) start(ctx context.Context, automatic bool) (string, error) {
	if e := s.claim("backup", ""); e != nil {
		return "", e
	}
	type result struct {
		id string
		e  error
	}
	admitted := make(chan string, 1)
	done := make(chan result, 1)
	go func() {
		var e error
		var id string
		defer func() {
			if recover() != nil {
				e = backupv2.ErrStorage
			}
			s.finish(e)
			done <- result{id, e}
		}()
		source := s.opt.Source()
		if source == nil {
			e = backupv2.ErrInvalid
			return
		}
		key, er := s.opt.MasterKey()
		if er != nil {
			e = backupv2.ErrKey
			return
		}
		defer clear(key)
		bind, bc := context.WithTimeout(s.ctx, s.opt.Limits.CallTimeout)
		st, er := s.opt.Storage(bind, s.opt.Control.OwnerID())
		bc()
		if er != nil {
			e = backupv2.ErrScope
			return
		}
		_, e = s.opt.Control.RunBackupChecked(s.proofCtx(s.ctx), source, s.opt.StageParent, key, st, s.opt.Limits, time.Now().UTC(), automatic, s.hasLease, func(j backupv2.Job) {
			id = j.ID
			s.mu.Lock()
			s.id = id
			s.mu.Unlock()
			admitted <- id
		})
	}()
	select {
	case id := <-admitted:
		return id, nil
	case res := <-done:
		// If a durable job was reserved, return its ID regardless of a subsequent
		// rapid failure; catalog is authoritative, 202 is not a success claim.
		if res.id != "" {
			return res.id, nil
		}
		return "", res.e
	case <-ctx.Done():
		return "", ctx.Err()
	}
}
func (s *SecureBackupService) hasLease() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	// Admission closure stops new jobs; an already held lease remains counted through drain.
	// Actual revocation (including source/peer/quota changes) is reported by the lease itself.
	return !s.closed && s.busy && s.lease != nil && s.lease.Valid()
}
func (s *SecureBackupService) daily() {
	defer s.wg.Done()
	ticker := time.NewTicker(15 * time.Minute)
	defer ticker.Stop()
	for {
		select {
		case <-s.ctx.Done():
			return
		case <-ticker.C:
			ctx, cancel := context.WithTimeout(s.ctx, 30*time.Second)
			k, e := s.opt.Control.KeyStatus(ctx)
			if e == nil && k.Automatic && k.Verified && k.LastAutomaticDay < time.Now().UTC().Unix()/86400 {
				// A successful reservation durably consumes the daily slot; unresolved
				// reservations block later days as well. No minute-by-minute resend.
				ready, enabled, qualErr := s.opt.Control.DailyStatus(s.proofCtx(ctx), s.approvedScope())
				if qualErr == nil && ready && enabled {
					_, _ = s.start(ctx, true)
				}
			}
			cancel()
		}
	}
}
func (s *SecureBackupService) startCheck(ctx context.Context, id, action string) error {
	j, e := s.opt.Control.Entry(ctx, id)
	if e != nil {
		return e
	}
	if action == "preview" && j.Phase != "committed" || action == "reconcile" && j.Phase != "needs_reconciliation" {
		return backupv2.ErrInvalid
	}
	if e = s.claim(action, id); e != nil {
		return e
	}
	go func() {
		var e error
		defer func() {
			if recover() != nil {
				e = backupv2.ErrStorage
			}
			s.finish(e)
		}()
		bind, bc := context.WithTimeout(s.ctx, s.opt.Limits.CallTimeout)
		st, er := s.opt.Storage(bind, s.opt.Control.OwnerID())
		bc()
		if er != nil {
			e = backupv2.ErrScope
			return
		}
		switch action {
		case "preview":
			_, e = s.opt.Control.PreviewRestoreChecked(s.proofCtx(s.ctx), id, &leasedBackupStore{Store: st, guard: s.hasLease}, s.opt.StageParent, s.opt.Limits, s.hasLease)
		case "reconcile":
			_, e = s.opt.Control.ReconcileChecked(s.proofCtx(s.ctx), id, &leasedBackupStore{Store: st, guard: s.hasLease}, s.opt.StageParent, s.opt.Limits, s.hasLease)
		default:
			e = backupv2.ErrInvalid
		}
	}()
	return nil
}
func validBackupOrigin(origin string) bool {
	u, e := url.Parse(origin)
	if e != nil || u.Host == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" || u.Path != "" || u.Opaque != "" {
		return false
	}
	if u.Scheme == "https" {
		return true
	}
	return u.Scheme == "http" && loopbackHost(u.Hostname())
}
func loopbackHost(host string) bool {
	if strings.EqualFold(host, "localhost") {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}
func loopbackRemote(addr string) bool {
	h, _, e := net.SplitHostPort(addr)
	ip := net.ParseIP(h)
	return e == nil && ip != nil && ip.IsLoopback()
}
func (s *SecureBackupService) secureRequest(c *gin.Context) bool {
	r := c.Request
	u, e := url.Parse(s.opt.SiteOrigin)
	if e != nil || !strings.EqualFold(r.Host, u.Host) {
		return false
	}
	if u.Scheme == "http" {
		if !loopbackRemote(r.RemoteAddr) || !loopbackHost(u.Hostname()) {
			return false
		}
	} else if r.TLS == nil {
		// Reverse proxy only with explicit operator trust and loopback socket,
		// exact singular HTTPS header, no generic forwarded IP trust.
		proto := r.Header.Values("X-Forwarded-Proto")
		if !s.opt.TrustedLoopbackTLSProxy || !loopbackRemote(r.RemoteAddr) || len(proto) != 1 || proto[0] != "https" {
			return false
		}
	}
	// Mutations require exact Origin in addition to CSRF and authenticated session.
	if r.Method != http.MethodGet {
		o := r.Header.Values("Origin")
		if len(o) != 1 || o[0] != s.opt.SiteOrigin {
			return false
		}
	}
	if f := r.Header.Get("Sec-Fetch-Site"); f != "" && f != "same-origin" && f != "none" {
		return false
	}
	return true
}
func actualBackupAdmin(c *gin.Context) bool {
	if !c.GetBool("is_admin") {
		return false
	}
	token, e := c.Cookie("session_token")
	if e != nil || token == "" {
		return false
	}
	user := database.LookupSessionUser(token)
	return user != "" && user == c.GetString("username") && user == database.GetSetting("admin_username")
}
func secureBackupError(c *gin.Context, e error) {
	code := backupCode(e)
	status := http.StatusServiceUnavailable
	switch code {
	case "busy":
		status = http.StatusConflict
	case "key_invalid", "key_unverified", "invalid_request":
		status = http.StatusBadRequest
	}
	c.JSON(status, gin.H{"error": code})
}
func decodeBackupBody(c *gin.Context, dst any) bool {
	if c.ContentType() != "application/json" {
		c.JSON(http.StatusUnsupportedMediaType, gin.H{"error": "invalid_request"})
		return false
	}
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 512)
	dec := json.NewDecoder(c.Request.Body)
	dec.DisallowUnknownFields()
	if e := dec.Decode(dst); e != nil {
		c.JSON(400, gin.H{"error": "invalid_request"})
		return false
	}
	var extra any
	if e := dec.Decode(&extra); e != io.EOF {
		c.JSON(400, gin.H{"error": "invalid_request"})
		return false
	}
	return true
}
func backupKey(s string) ([]byte, error) {
	if len(s) != 64 {
		return nil, backupv2.ErrKey
	}
	b, e := hex.DecodeString(s)
	if e != nil || hex.EncodeToString(b) != s {
		clear(b)
		return nil, backupv2.ErrKey
	}
	return b, nil
}

// RegisterSecureBackupRoutes receives nil by default and an explicitly
// constructed enrollment-only runtime otherwise. The existing authenticated
// API group still rechecks CSRF and actual cookie-admin here.
func RegisterSecureBackupRoutes(api *gin.RouterGroup, s *SecureBackupService) {
	registerSecureBackupRoutes(api, s, actualBackupAdmin)
}
func registerSecureBackupRoutes(api *gin.RouterGroup, s *SecureBackupService, admin func(*gin.Context) bool) {
	registerBackupProvider(api, func() *SecureBackupService { return s }, admin, func(*gin.Context) bool { return true })
}

func registerBackupProvider(api *gin.RouterGroup, provider func() *SecureBackupService, admin, allowed func(*gin.Context) bool) {
	const slot = "secure-backup-control"
	g := api.Group("/settings/backup-v2")
	g.Use(func(c *gin.Context) {
		c.Header("Cache-Control", "private, no-store")
		c.Header("Pragma", "no-cache")
		if admin == nil || !admin(c) {
			c.AbortWithStatusJSON(403, gin.H{"error": "forbidden"})
			return
		}
		if allowed != nil && !allowed(c) {
			c.AbortWithStatusJSON(403, gin.H{"error": "secure_origin_required"})
			return
		}
		s := provider()
		if s == nil {
			c.AbortWithStatusJSON(503, gin.H{"error": "backup_unavailable"})
			return
		}
		if !s.secureRequest(c) {
			c.AbortWithStatusJSON(403, gin.H{"error": "secure_origin_required"})
			return
		}
		c.Set(slot, s)
		c.Next()
	}, csrfMiddleware())
	g.GET("/status", func(c *gin.Context) {
		s := c.MustGet(slot).(*SecureBackupService)
		k, e := s.opt.Control.KeyStatus(c.Request.Context())
		if e != nil {
			secureBackupError(c, e)
			return
		}
		s.mu.Lock()
		busy, action, id, outcome := s.busy, s.action, s.id, s.outcome
		promoted := s.schedulerActive
		s.mu.Unlock()
		qualified, enabled := false, false
		if promoted && s.opt.TransfersApproved {
			qualified, enabled, _ = s.opt.Control.DailyStatus(s.proofCtx(c.Request.Context()), s.approvedScope())
		}
		c.JSON(200, gin.H{"configured": k.Configured, "verified": k.Verified, "daily_ready": qualified, "automatic": k.Automatic && enabled, "available": s.opt.TransfersApproved, "busy": busy, "action": action, "job_id": id, "outcome": outcome})
	})
	g.POST("/key/configure", func(c *gin.Context) {
		s := c.MustGet(slot).(*SecureBackupService)
		var req struct {
			Key   string `json:"key"`
			Saved bool   `json:"saved"`
		}
		if !decodeBackupBody(c, &req) {
			return
		}
		key, e := backupKey(req.Key)
		req.Key = ""
		if e != nil {
			secureBackupError(c, e)
			return
		}
		defer clear(key)
		master, e := s.opt.MasterKey()
		if e != nil {
			secureBackupError(c, backupv2.ErrKey)
			return
		}
		defer clear(master)
		if hmac.Equal(key, master) {
			secureBackupError(c, backupv2.ErrKey)
			return
		}
		if e = s.opt.Control.ConfigureRecovery(c.Request.Context(), key, req.Saved); e != nil {
			secureBackupError(c, e)
			return
		}
		c.JSON(200, gin.H{"configured": true, "verified": false})
	})
	g.POST("/key/confirm", func(c *gin.Context) {
		s := c.MustGet(slot).(*SecureBackupService)
		var req struct {
			Key string `json:"key"`
		}
		if !decodeBackupBody(c, &req) {
			return
		}
		key, e := backupKey(req.Key)
		req.Key = ""
		if e != nil {
			secureBackupError(c, e)
			return
		}
		defer clear(key)
		if e = s.opt.Control.ConfirmRecovery(c.Request.Context(), key); e != nil {
			secureBackupError(c, e)
			return
		}
		c.JSON(200, gin.H{"configured": true, "verified": true})
	})
	g.POST("/automatic", func(c *gin.Context) {
		s := c.MustGet(slot).(*SecureBackupService)
		var req struct {
			Enabled bool `json:"enabled"`
		}
		if !decodeBackupBody(c, &req) {
			return
		}
		if req.Enabled {
			s.mu.Lock()
			promoted := s.schedulerActive
			s.mu.Unlock()
			if !promoted {
				secureBackupError(c, backupv2.ErrBusy)
				return
			}
			if !s.opt.TransfersApproved || !s.opt.Admitted() {
				secureBackupError(c, backupv2.ErrBusy)
				return
			}
			ctx, cancel := context.WithTimeout(c.Request.Context(), s.opt.Limits.CallTimeout)
			st, e := s.opt.Storage(ctx, s.opt.Control.OwnerID())
			if e == nil && st == nil {
				e = backupv2.ErrScope
			}
			if e == nil {
				actual, scopeErr := st.CurrentScope(ctx)
				e = scopeErr
				if e == nil && actual != s.approvedScope() {
					e = backupv2.ErrScope
				}
			}
			cancel()
			if e != nil {
				secureBackupError(c, backupv2.ErrScope)
				return
			}
		}
		if e := s.opt.Control.SetScopedAutomatic(s.proofCtx(c.Request.Context()), s.approvedScope(), req.Enabled); e != nil {
			secureBackupError(c, e)
			return
		}
		c.JSON(200, gin.H{"automatic": req.Enabled})
	})
	g.GET("/catalog", func(c *gin.Context) {
		s := c.MustGet(slot).(*SecureBackupService)
		before := int64(0)
		limit := 50
		var e error
		if v := c.Query("before"); v != "" {
			before, e = strconv.ParseInt(v, 10, 64)
			if e != nil || before <= 0 {
				secureBackupError(c, backupv2.ErrInvalid)
				return
			}
		}
		if v := c.Query("limit"); v != "" {
			limit, e = strconv.Atoi(v)
			if e != nil {
				secureBackupError(c, backupv2.ErrInvalid)
				return
			}
		}
		rows, e := s.opt.Control.List(c.Request.Context(), before, c.Query("before_id"), limit)
		if e != nil {
			secureBackupError(c, e)
			return
		}
		c.JSON(200, gin.H{"items": rows})
	})
	g.POST("/start", func(c *gin.Context) {
		s := c.MustGet(slot).(*SecureBackupService)
		id, e := s.start(c.Request.Context(), false)
		if e != nil {
			secureBackupError(c, e)
			return
		}
		c.JSON(202, gin.H{"job_id": id, "status": "accepted"})
	})
	g.POST("/:id/preview", func(c *gin.Context) {
		s := c.MustGet(slot).(*SecureBackupService)
		if e := s.startCheck(c.Request.Context(), c.Param("id"), "preview"); e != nil {
			secureBackupError(c, e)
			return
		}
		c.JSON(202, gin.H{"status": "accepted"})
	})
	g.POST("/:id/reconcile", func(c *gin.Context) {
		s := c.MustGet(slot).(*SecureBackupService)
		if e := s.startCheck(c.Request.Context(), c.Param("id"), "reconcile"); e != nil {
			secureBackupError(c, e)
			return
		}
		c.JSON(202, gin.H{"status": "accepted"})
	})
	g.POST("/:id/locator", func(c *gin.Context) {
		s := c.MustGet(slot).(*SecureBackupService)
		r, e := s.opt.Control.ExportReceipt(c.Request.Context(), c.Param("id"))
		if e != nil {
			secureBackupError(c, e)
			return
		}
		// Contains nonsecret exact storage locator only; do not return key or DB.
		c.Header("Content-Disposition", "attachment; filename=\"drivecloud-backup-locator.json\"")
		c.JSON(200, r)
	})
}
