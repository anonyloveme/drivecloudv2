package api

import (
	"fmt"
	"mime"
	"os"
	"path"
	"path/filepath"
	"strings"
	"telecloud/database"
	"telecloud/tgclient"
	"time"

	"github.com/gin-gonic/gin"
)

// Public share responses must not be cached past revocation or send a
// capability URL as a referrer. Owner API caching is unchanged.
func publicShareHeaders(c *gin.Context) {
	c.Header("Cache-Control", "no-store")
	c.Header("Referrer-Policy", "no-referrer")
	c.Header("X-Content-Type-Options", "nosniff")
}
func sharedCommittedFile(item database.File) bool {
	return !item.IsFolder && item.MessageID != nil && *item.MessageID > 0 && validateEntryName(item.Filename) == ""
}
func canonicalSharedParent(p string) bool {
	if !strings.HasPrefix(p, "/") || path.Clean(p) != p {
		return false
	}
	if p == "/" {
		return true
	}
	for _, seg := range strings.Split(strings.TrimPrefix(p, "/"), "/") {
		if validateEntryName(seg) != "" {
			return false
		}
	}
	return true
}
func sharedFolderContains(base, parent string) bool {
	return canonicalSharedParent(parent) && (parent == base || strings.HasPrefix(parent, base+"/"))
}

// A public path is relative to the shared root, never a physical path.
func sharedFolderPath(item database.File, reqPath string) (string, bool) {
	if item.Owner == "" || !canonicalSharedParent(item.Path) || validateEntryName(item.Filename) != "" {
		return "", false
	}
	relative := strings.Trim(reqPath, "/")
	if relative != "" {
		for _, seg := range strings.Split(relative, "/") {
			if validateEntryName(seg) != "" {
				return "", false
			}
		}
	}
	base := path.Join(item.Path, item.Filename)
	if base == "/" {
		return "", false
	}
	target := path.Join(base, relative)
	return target, sharedFolderContains(base, target)
}

// Only the allowlisted representation of the shared entry is serialized.
// The database model can carry share capabilities, owner and local paths.
type publicSharedFile struct {
	ID        int       `json:"id"`
	Filename  string    `json:"filename"`
	Size      int64     `json:"size"`
	CreatedAt time.Time `json:"created_at"`
	IsFolder  bool      `json:"is_folder"`
	MimeType  *string   `json:"mime_type"`
	HasThumb  bool      `json:"has_thumb"`
}
type publicSharedFileRow struct {
	ID        int       `db:"id"`
	Filename  string    `db:"filename"`
	Size      int64     `db:"size"`
	CreatedAt time.Time `db:"created_at"`
	IsFolder  bool      `db:"is_folder"`
	MimeType  *string   `db:"mime_type"`
	ThumbPath *string   `db:"thumb_path"`
}

// Allow thumbnails only from the configured thumbnail store, even for
// inconsistent legacy rows or symlinks. Never expose their local path.
func (h *Handler) publicShareThumb(stored *string) (string, bool) {
	if stored == nil || h.cfg == nil || h.cfg.ThumbsDir == "" {
		return "", false
	}
	root, err := filepath.Abs(h.cfg.ThumbsDir)
	if err != nil {
		return "", false
	}
	root, err = filepath.EvalSymlinks(root)
	if err != nil {
		return "", false
	}
	target, err := filepath.Abs(*stored)
	if err != nil {
		return "", false
	}
	target, err = filepath.EvalSymlinks(target)
	if err != nil {
		return "", false
	}
	relative, err := filepath.Rel(root, target)
	if err != nil || relative == "." || relative == ".." || filepath.IsAbs(relative) || strings.HasPrefix(relative, ".."+string(os.PathSeparator)) {
		return "", false
	}
	info, err := os.Stat(target)
	return target, err == nil && info.Mode().IsRegular()
}

func publicShareAttachment(name string) string {
	if value := mime.FormatMediaType("attachment", map[string]string{"filename": name}); value != "" {
		return value
	}
	return "attachment"
}

func publicShareStreamSecurity(c *gin.Context, item database.File) {
	publicShareHeaders(c)
	streamDocumentSecurity(c, item)
}
func streamDocumentSecurity(c *gin.Context, item database.File) {
	storedMime := tgclient.StreamContentType(item)
	c.Header("Content-Type", storedMime)
	storedMime = strings.ToLower(storedMime)
	name := strings.ToLower(item.Filename)
	// Uploaded active documents cannot execute in DriveCloud's origin.
	if strings.Contains(storedMime, "html") || strings.Contains(storedMime, "xml") || strings.HasSuffix(name, ".html") || strings.HasSuffix(name, ".htm") || strings.HasSuffix(name, ".svg") || strings.HasSuffix(name, ".xml") || strings.HasSuffix(name, ".xhtml") {
		c.Header("Content-Security-Policy", "sandbox; default-src 'none'; style-src 'unsafe-inline'")
	}
}

// Stream candidate metadata in constant memory and reject invalid stored
// paths before counting byte totals. LIKE alone can't validate dot segments.
func sharedFolderStats(owner, prefix string) (int, int64, error) {
	rows, err := database.RODB.Query("SELECT filename,path,COALESCE(size,0) FROM files WHERE owner=? AND (path=? OR path LIKE ? ESCAPE '!') AND is_folder=? AND COALESCE(message_id,0)>0 AND deleted_at IS NULL", owner, prefix, sharedFolderDescendants(prefix), false)
	if err != nil {
		return 0, 0, err
	}
	defer rows.Close()
	count := 0
	var total int64
	for rows.Next() {
		var name, parent string
		var size int64
		if err := rows.Scan(&name, &parent, &size); err != nil {
			return 0, 0, err
		}
		if !sharedFolderContains(prefix, parent) || validateEntryName(name) != "" {
			continue
		}
		if size < 0 || size > (1<<63-1)-total {
			return 0, 0, fmt.Errorf("invalid shared file size")
		}
		count++
		total += size
	}
	return count, total, rows.Err()
}

func sharedFolderZipPath(prefix string, f database.File) (string, bool) {
	if !sharedFolderContains(prefix, f.Path) || validateEntryName(f.Filename) != "" {
		return "", false
	}
	sub := strings.TrimPrefix(strings.TrimPrefix(f.Path, prefix), "/")
	entry := path.Join(path.Base(prefix), sub, f.Filename)
	if path.IsAbs(entry) || path.Clean(entry) != entry {
		return "", false
	}
	for _, seg := range strings.Split(entry, "/") {
		// Avoid Windows drive/ADS and trailing-dot/space traversal aliases.
		if validateEntryName(seg) != "" || strings.Contains(seg, ":") || strings.TrimRight(seg, " .") != seg {
			return "", false
		}
	}
	return entry, true
}
