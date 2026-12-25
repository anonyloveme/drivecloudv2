package api

import (
	"net/http"
	"telecloud/database"

	"github.com/gin-gonic/gin"
)

func (h *Handler) handleGetMigrationStatus(c *gin.Context) {
	if !c.GetBool("is_admin") {
		c.JSON(http.StatusForbidden, gin.H{"error": "forbidden"})
		return
	}
	r, e := database.MigrationReviewStatus()
	if e != nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": "migration_status_unavailable"})
		return
	}
	c.Header("Cache-Control", "private, no-store")
	c.JSON(http.StatusOK, gin.H{"review_only": r.UploadTasks > 0 || r.Receipts > 0 || r.Files > 0, "upload_tasks": r.UploadTasks, "receipts": r.Receipts, "files": r.Files, "enabled": r.Enabled})
}

// Only show review-only diagnostics to existing task owner. Other users retain
// normal forbidden/not-found checks; DB triggers are independent defense.
func rejectLegacyUpload(c *gin.Context, id, owner string) bool {
	held, e := database.MigrationUploadProtectedForOwner(id, owner)
	if e != nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": "migration_status_unavailable"})
		return true
	}
	if held {
		c.JSON(http.StatusConflict, gin.H{"error": "legacy_task_requires_review"})
		return true
	}
	return false
}
