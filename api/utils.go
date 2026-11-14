package api

import (
	"fmt"
	"path"
	"strings"
	"telecloud/database"

	"github.com/gin-gonic/gin"
)

func mapPath(userPath, username string, isAdmin bool) string {
	cleanPath := path.Clean("/" + userPath)
	if isAdmin {
		return cleanPath
	}
	if cleanPath == "/" {
		return "/" + username
	}
	return "/" + username + cleanPath
}

func unmapPath(dbPath, username string, isAdmin bool) string {
	if isAdmin {
		return dbPath
	}
	prefix := "/" + username
	if dbPath == prefix {
		return "/"
	}
	if strings.HasPrefix(dbPath, prefix+"/") {
		return strings.TrimPrefix(dbPath, prefix)
	}
	return dbPath
}

func formatBytes(b int64) string {
	const unit = 1024
	if b < unit {
		return fmt.Sprintf("%d B", b)
	}
	div, exp := int64(unit), 0
	for n := b / unit; n >= unit; n /= unit {
		div *= unit
		exp++
	}
	return fmt.Sprintf("%.2f %cB", float64(b)/float64(div), "KMGTPE"[exp])
}

func isChildAccountPath(dbPath string) bool {
	return isChildAccountPathQuery(database.RODB, dbPath)
}

func isChildAccountPathQuery(q database.Queryer, dbPath string) bool {
	cleanPath := path.Clean(dbPath)
	if cleanPath == "/" {
		return false
	}
	parts := strings.Split(strings.TrimPrefix(cleanPath, "/"), "/")
	rootFolder := parts[0]

	var exists int
	q.Get(&exists, "SELECT COUNT(*) FROM child_accounts WHERE username = ?", rootFolder)
	return exists > 0
}
func getRequestOrigin(c *gin.Context) string {
	scheme := "http"
	if c.Request.TLS != nil || c.GetHeader("X-Forwarded-Proto") == "https" {
		scheme = "https"
	}
	return scheme + "://" + c.Request.Host
}

// needsFolderLookup reports whether a destination path must be verified to exist
// as a folder before starting a background upload.
//
// The caller's own root already exists implicitly and has no files row of its
// own, so it must be excluded: "/" for an admin, "/<username>" for a child
// account. Testing a literal `dbPath != "/"` was wrong for children — their root
// maps to "/<username>", so remote-upload into it returned 404 folder_not_found
// while reading and creating folders there worked fine.
func needsFolderLookup(dbPath, username string, isAdmin bool) bool {
	if isAdmin {
		return dbPath != "/"
	}
	return dbPath != "/" + username
}
