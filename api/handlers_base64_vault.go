package api

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"io"
	"log"
	"mime"
	"net/http"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/gin-gonic/gin"
	"telecloud/config"
	"telecloud/database"
	"telecloud/tgclient"
	"telecloud/utils"
	"telecloud/vault"
)

// This first vault release deliberately supports exactly the existing SQLite
// single-server mode; other DB engines expose "vault_unavailable".
func registerVaultRoutes(g *gin.RouterGroup, cfg *config.Config) {
	var service *vault.Service
	reason := "unsupported_database"
	if database.IsSQLite() && database.DB != nil && cfg != nil && cfg.TempDir != "" {
		var e error
		service, e = vault.New(database.DB.DB.DB, tgclient.NewVaultStorage(cfg), filepath.Join(cfg.TempDir, "base64-vault-stage"), func(path string) (uint64, error) { _, free, e := utils.GetDiskSpace(path); return free, e })
		switch {
		case e == nil:
			reason = "available"
		case errors.Is(e, vault.ErrBusy):
			reason = "stage_lock_busy"
		case errors.Is(e, vault.ErrDisk):
			reason = "stage_path_or_acl"
		default:
			reason = "schema_or_initialization"
		}
	}
	if service == nil {
		log.Printf("[Base64Vault] unavailable reason=%s", reason)
	}
	registerVaultHandlersReason(g, service, reason)
}

type vaultRateEntry struct {
	start time.Time
	n     int
}

func vaultRate() gin.HandlerFunc {
	var mu sync.Mutex
	m := make(map[string]vaultRateEntry)
	return func(c *gin.Context) {
		user := c.GetString("username")
		if user == "" {
			c.AbortWithStatusJSON(http.StatusUnauthorized, gin.H{"error": "unauthorized"})
			return
		}
		now := time.Now()
		mu.Lock()
		a := m[user]
		if now.Sub(a.start) >= time.Minute {
			a = vaultRateEntry{start: now}
		}
		if len(m) >= 1024 {
			for k, v := range m {
				if now.Sub(v.start) >= time.Minute {
					delete(m, k)
				}
			}
		}
		if a.n >= 120 || len(m) >= 1024 && a.n == 0 {
			mu.Unlock()
			c.AbortWithStatusJSON(http.StatusTooManyRequests, gin.H{"error": "vault_rate_limit"})
			return
		}
		a.n++
		m[user] = a
		mu.Unlock()
		c.Next()
	}
}
func vaultError(c *gin.Context, e error) {
	status, code := http.StatusInternalServerError, "vault_failed"
	switch {
	case errors.Is(e, vault.ErrBadInput):
		status, code = 400, "invalid_input"
	case errors.Is(e, vault.ErrNotFound):
		status, code = 404, "asset_not_found"
	case errors.Is(e, vault.ErrLimit):
		status, code = 413, "vault_limit"
	case errors.Is(e, vault.ErrBusy):
		status, code = 429, "vault_busy"
	case errors.Is(e, vault.ErrConflict):
		status, code = 409, "vault_state_conflict"
	case errors.Is(e, vault.ErrStorage):
		status, code = 503, "storage_unavailable"
	case errors.Is(e, vault.ErrIntegrity):
		status, code = 422, "integrity_mismatch"
	case errors.Is(e, vault.ErrDeleteBlocked):
		status, code = 409, "recovered_filename_deletion_blocked"
	case errors.Is(e, vault.ErrReconcile):
		status, code = 409, "reconciliation_required"
	case errors.Is(e, vault.ErrDisk):
		status, code = 507, "staging_capacity"
	case errors.Is(e, context.Canceled) || errors.Is(e, context.DeadlineExceeded):
		status, code = 408, "vault_cancelled"
	}
	c.JSON(status, gin.H{"error": code})
}

type vaultUploadBody struct {
	io.ReadCloser
	stopRead func()
}

func (b vaultUploadBody) Close() error { b.stopRead(); return b.ReadCloser.Close() }

func registerVaultHandlers(g *gin.RouterGroup, s *vault.Service) {
	registerVaultHandlersReason(g, s, "unavailable")
}
func registerVaultHandlersReason(g *gin.RouterGroup, s *vault.Service, reason string) {
	v := g.Group("/tools/base64/vault")
	v.Use(func(c *gin.Context) {
		c.Header("Cache-Control", "private, no-store")
		c.Header("X-Content-Type-Options", "nosniff")
		if s == nil {
			c.AbortWithStatusJSON(503, gin.H{"error": "vault_unavailable", "reason": reason})
			return
		}
		c.Next()
	})
	v.Use(vaultRate())
	v.GET("", func(c *gin.Context) {
		items, e := s.List(c.Request.Context(), c.GetString("username"))
		if e != nil {
			vaultError(c, e)
			return
		}
		c.JSON(200, gin.H{"items": items, "max_bytes": vault.MaxBytes, "owner_quota": vault.OwnerQuota, "max_assets": vault.MaxOwnerAssets, "retention": "until_deleted"})
	})
	v.POST("", func(c *gin.Context) {
		c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 8192)
		var req struct {
			Name string `json:"name"`
			Mime string `json:"mime"`
			Size *int64 `json:"size"`
		}
		decoder := json.NewDecoder(c.Request.Body)
		decoder.DisallowUnknownFields()
		if e := decoder.Decode(&req); e != nil || req.Size == nil {
			vaultError(c, vault.ErrBadInput)
			return
		}
		var extra any
		if decoder.Decode(&extra) != io.EOF {
			vaultError(c, vault.ErrBadInput)
			return
		}
		a, e := s.Reserve(c.Request.Context(), c.GetString("username"), req.Name, req.Mime, *req.Size)
		if e != nil {
			vaultError(c, e)
			return
		}
		c.JSON(201, a)
	})
	v.GET("/:id", func(c *gin.Context) {
		a, e := s.Get(c.Request.Context(), c.GetString("username"), c.Param("id"))
		if e != nil {
			vaultError(c, e)
			return
		}
		c.JSON(200, a)
	})
	v.PUT("/:id/content", func(c *gin.Context) {
		if !strings.EqualFold(c.GetHeader("Content-Type"), "application/octet-stream") || c.Request.ContentLength > vault.MaxBytes {
			vaultError(c, vault.ErrBadInput)
			return
		}
		// Avoid an indefinite stalled body occupying a vault slot. A raw upload
		// requires explicit HTTP read deadlines; fail closed on unsupported stacks.
		controller := http.NewResponseController(c.Writer)
		if e := controller.SetReadDeadline(time.Now().Add(10 * time.Minute)); e != nil {
			vaultError(c, vault.ErrStorage)
			return
		}
		defer controller.SetReadDeadline(time.Time{})
		c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, vault.MaxBytes+1)
		body := vaultUploadBody{ReadCloser: c.Request.Body, stopRead: func() { _ = controller.SetReadDeadline(time.Now()) }}
		a, e := s.Upload(c.Request.Context(), c.GetString("username"), c.Param("id"), body)
		if e != nil {
			vaultError(c, e)
			return
		}
		c.JSON(200, a)
	})
	v.POST("/:id/cancel", func(c *gin.Context) {
		if e := s.Cancel(c.Request.Context(), c.GetString("username"), c.Param("id")); e != nil {
			vaultError(c, e)
			return
		}
		c.JSON(200, gin.H{"status": "cancel_requested"})
	})
	v.POST("/:id/reconcile", func(c *gin.Context) {
		a, e := s.Reconcile(c.Request.Context(), c.GetString("username"), c.Param("id"))
		if e != nil {
			// Only the exact owned, positively referenced reconciliation can
			// expose an allowlisted diagnostic; never pass through RPC strings.
			if diagnostic := vault.DiagnosticFrom(e); diagnostic != "" {
				c.JSON(http.StatusConflict, gin.H{"error": "reconciliation_required", "diagnostic": diagnostic})
			} else {
				vaultError(c, e)
			}
			return
		}
		c.JSON(200, a)
	})
	v.DELETE("/:id", func(c *gin.Context) {
		if e := s.Delete(c.Request.Context(), c.GetString("username"), c.Param("id")); e != nil {
			vaultError(c, e)
			return
		}
		c.Status(http.StatusNoContent)
	})
	// Named /download/ so the existing gzip middleware excludes this stream.
	v.GET("/download/:id", func(c *gin.Context) {
		format := c.Query("format")
		if format != "raw" && format != "dataurl" && format != "packet" {
			vaultError(c, vault.ErrBadInput)
			return
		}
		p, e := s.Prepare(c.Request.Context(), c.GetString("username"), c.Param("id"))
		if e != nil {
			vaultError(c, e)
			return
		}
		defer p.Close()
		length, e := vault.OutputLength(p.Asset, format)
		if e != nil {
			vaultError(c, e)
			return
		}
		controller := http.NewResponseController(c.Writer)
		if e = controller.SetWriteDeadline(time.Now().Add(10 * time.Minute)); e != nil {
			vaultError(c, vault.ErrStorage)
			return
		}
		defer controller.SetWriteDeadline(time.Time{})
		c.Header("Content-Type", "text/plain; charset=utf-8")
		c.Header("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": vault.OutputName(p.Asset, format)}))
		c.Header("Content-Length", strconv.FormatInt(length, 10))
		c.Header("X-Accel-Buffering", "no")
		c.Status(200)
		// Once body begins, never append JSON or a success footer to an interrupted response.
		if e = vault.WriteBase64(c.Request.Context(), p.Asset, p.File, c.Writer, format); e != nil {
			c.Abort()
		}
	})
}

// Existing user deletion migrates ordinary files to admin; do not do that with
// private vault assets. Require the original owner to explicitly delete assets.
func vaultChildDeletionGuard(ctx context.Context, tx *database.WrappedTx, username string) error {
	if !database.IsSQLite() {
		return nil
	}
	var exists int
	if e := tx.Get(&exists, "SELECT COUNT(*) FROM sqlite_master WHERE type='table' AND name='base64_vault_assets'"); e != nil {
		return e
	}
	if exists == 0 {
		return nil
	}
	var id int64
	e := tx.Get(&id, "SELECT id FROM child_accounts WHERE username=?", username)
	if errors.Is(e, sql.ErrNoRows) {
		return nil
	}
	if e != nil {
		return e
	}
	var n int
	if e = tx.Get(&n, "SELECT COUNT(*) FROM base64_vault_assets WHERE owner_scope=?", "child:"+strconv.FormatInt(id, 10)); e != nil {
		return e
	}
	if n != 0 {
		return vault.ErrConflict
	}
	return ctx.Err()
}
