package api

import (
	"net/http"
	"telecloud/tgclient"

	"github.com/gin-gonic/gin"
)

func backupAdmin(c *gin.Context) bool {
	c.Header("Cache-Control", "private, no-store")
	if !c.GetBool("is_admin") {
		c.JSON(http.StatusForbidden, gin.H{"error": "forbidden"})
		return false
	}
	return true
}

func (h *Handler) handleGetBackupStatus(c *gin.Context) {
	if !backupAdmin(c) {
		return
	}
	c.JSON(http.StatusOK, tgclient.GetBackupInfo())
}

func backupUnavailable(c *gin.Context) {
	if !backupAdmin(c) {
		return
	}
	// Do not parse untrusted multipart or stream a body to disk. Reject before
	// any backup/restore admission, legacy state change, or restart.
	c.JSON(http.StatusServiceUnavailable, gin.H{"error": tgclient.BackupSafetyStatus})
}

func (h *Handler) handlePostBackup(c *gin.Context)       { backupUnavailable(c) }
func (h *Handler) handlePostBackupToggle(c *gin.Context) { backupUnavailable(c) }
func (h *Handler) handlePostRestore(c *gin.Context)      { backupUnavailable(c) }
