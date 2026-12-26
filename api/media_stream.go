package api

import (
	"log"
	"net/http"
	"strconv"
	"strings"
	"telecloud/config"
	"telecloud/database"
	"telecloud/tgclient"

	"github.com/gin-gonic/gin"
)

type mediaFileServer func(*http.Request, http.ResponseWriter, database.File, *config.Config) error

func ownerMediaHeaders(c *gin.Context) {
	c.Header("Cache-Control", "private, no-store")
	c.Header("X-Content-Type-Options", "nosniff")
	c.Header("Referrer-Policy", "no-referrer")
	c.Writer.Header().Add("Vary", "Cookie")
	c.Writer.Header().Add("Vary", "Authorization")
}

func (h *Handler) streamOwnedMedia(c *gin.Context, serve mediaFileServer) {
	ownerMediaHeaders(c)
	id, err := strconv.Atoi(c.Param("id"))
	if err != nil || id <= 0 {
		c.AbortWithStatus(http.StatusBadRequest)
		return
	}
	owner := c.GetString("username")
	if owner == "" {
		c.AbortWithStatus(http.StatusUnauthorized)
		return
	}
	var item database.File
	if err = database.RODB.Get(&item, "SELECT * FROM files WHERE id=? AND owner=? AND deleted_at IS NULL AND is_folder=false AND COALESCE(message_id,0)>0", id, owner); err != nil || !sharedCommittedFile(item) {
		c.AbortWithStatus(http.StatusNotFound)
		return
	}
	// A user may receive an active HTML/SVG/XML via an upload-only link;
	// owner byte-stream responses get the same safe document policy as shares.
	streamDocumentSecurity(c, item)
	serveMediaResponse(c, item, h.cfg, serve)
}

func serveMediaResponse(c *gin.Context, item database.File, cfg *config.Config, serve mediaFileServer) {
	if err := serve(c.Request, c.Writer, item, cfg); err != nil {
		// Do not echo raw Telegram RPC details, identifiers or private filenames.
		log.Printf("[MediaStream] storage read failed code=%s", tgclient.MediaReadDiagnostic(err))
		if !c.Writer.Written() {
			for _, name := range []string{"Content-Length", "Content-Range", "Content-Disposition", "Content-Type", "Last-Modified", "ETag"} {
				c.Writer.Header().Del(name)
			}
			// Do not signal that an attachment started if no bytes can be served.
			cookies := c.Writer.Header().Values("Set-Cookie")
			c.Writer.Header().Del("Set-Cookie")
			for _, cookie := range cookies {
				if !strings.HasPrefix(cookie, "dl_started=") {
					c.Writer.Header().Add("Set-Cookie", cookie)
				}
			}
			c.Writer.Header().Del("Accept-Ranges")
			c.Header("Cache-Control", "no-store")
			c.AbortWithStatusJSON(http.StatusServiceUnavailable, gin.H{"error": "media_storage_unavailable"})
		}
	}
}
