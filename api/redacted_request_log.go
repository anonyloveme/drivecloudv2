package api

import (
	"github.com/gin-gonic/gin"
	"io"
	"log"
	"net/http"
	"time"
)

// Registered route patterns contain no capability tokens, query parameters,
// filenames or session headers. Unknown paths are not logged verbatim.
func redactedRequestLogger() gin.HandlerFunc {
	return func(c *gin.Context) {
		started := time.Now()
		c.Next()
		route := c.FullPath()
		if route == "" {
			route = "unmatched"
		}
		log.Printf("[HTTP] status=%d duration=%s route=%q", c.Writer.Status(), time.Since(started), route)
	}
}

// Gin recovery normally dumps the HTTP request including non-Authorization
// headers, which can expose public upload password sessions in logs.
func redactedRecovery() gin.HandlerFunc {
	return gin.CustomRecoveryWithWriter(io.Discard, func(c *gin.Context, _ interface{}) {
		log.Printf("[HTTP] panic route=%q", c.FullPath())
		c.AbortWithStatus(http.StatusInternalServerError)
	})
}
