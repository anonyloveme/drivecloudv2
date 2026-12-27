package api

import (
	"context"
	"database/sql"
	"github.com/gin-gonic/gin"
	"math"
	"net/http"
	"telecloud/database"
	"time"
)

// Local, cookie-admin-only database diagnostics. Never return DSNs, paths, schema,
// names, raw SQL errors or record contents. Basic metadata is cheap; quick_check
// requires an explicit CSRF-protected click, one concurrent reader and a deadline.
func currentBackupDatabase() (*sql.DB, bool) {
	if database.RODB == nil || database.RODB.DB == nil {
		return nil, false
	}
	return database.RODB.DB.DB, database.IsSQLite()
}
func registerDatabaseOverview(g *gin.RouterGroup, source func() (*sql.DB, bool), admin func(*gin.Context) bool) {
	h := g.Group("/settings/database")
	h.Use(func(c *gin.Context) {
		c.Header("Cache-Control", "private, no-store")
		if admin == nil || !admin(c) {
			c.AbortWithStatusJSON(403, gin.H{"error": "forbidden"})
			return
		}
		c.Next()
	})
	h.Use(csrfMiddleware())
	slot := make(chan struct{}, 1)
	h.GET("/status", func(c *gin.Context) {
		db, sqlite := source()
		if db == nil {
			c.JSON(503, gin.H{"error": "database_unavailable"})
			return
		}
		ctx, cancel := context.WithTimeout(c.Request.Context(), 2*time.Second)
		defer cancel()
		if !sqlite {
			if e := db.PingContext(ctx); e != nil {
				c.JSON(503, gin.H{"error": "database_unavailable"})
				return
			}
			c.JSON(200, gin.H{"engine": "external", "connected": true, "quick_check": false})
			return
		}
		var size, pages int64
		if db.QueryRowContext(ctx, "PRAGMA main.page_size").Scan(&size) != nil || db.QueryRowContext(ctx, "PRAGMA main.page_count").Scan(&pages) != nil || size < 512 || size > 65536 || pages < 0 || pages > math.MaxInt64/size {
			c.JSON(503, gin.H{"error": "database_unavailable"})
			return
		}
		c.JSON(200, gin.H{"engine": "sqlite", "connected": true, "quick_check": true, "database_bytes": pages * size})
	})
	h.POST("/check", func(c *gin.Context) {
		db, sqlite := source()
		if db == nil || !sqlite {
			c.JSON(http.StatusServiceUnavailable, gin.H{"error": "check_unavailable"})
			return
		}
		select {
		case slot <- struct{}{}:
			defer func() { <-slot }()
		default:
			c.JSON(409, gin.H{"error": "check_running"})
			return
		}
		ctx, cancel := context.WithTimeout(c.Request.Context(), 10*time.Second)
		defer cancel()
		// Run using the read-only pool; the only permitted SQL is this constant PRAGMA.
		var result string
		if e := db.QueryRowContext(ctx, "PRAGMA main.quick_check(1)").Scan(&result); e != nil {
			c.JSON(503, gin.H{"error": "check_inconclusive"})
			return
		}
		if result != "ok" {
			c.JSON(409, gin.H{"error": "check_failed"})
			return
		}
		c.JSON(200, gin.H{"result": "ok", "check": "sqlite_quick_check"})
	})
}
