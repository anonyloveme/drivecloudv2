package api

import (
	"github.com/gin-gonic/gin"
	"io"
	"net/http"
	"telecloud/database"
	"telecloud/remoteworker"
	"telecloud/tgclient"
	"telecloud/utils"
)

func (h *Handler) handleGetTorrentStatus(c *gin.Context) {
	c.Header("Cache-Control", "private, no-store")
	a, e := captureWorkerOwner(c)
	cap := remoteworker.Capabilities{}
	if e == nil {
		cap, _ = h.workerCapabilities(c.Request.Context(), a)
	}
	c.JSON(200, gin.H{"enabled": cap.TorrentReady(), "torrent_upload": cap.TorrentReady() && cap.TorrentUpload, "review_required": h.workerJobs != nil && h.workerJobs.needsReview()})
}
func (h *Handler) handlePostTorrentAdd(c *gin.Context) {
	a, _, ok := requireWorker(c, h, remoteworker.Torrent)
	if !ok {
		return
	}
	input := c.PostForm("input")
	if !tgclient.IsValidTorrentInput(input) {
		c.JSON(400, gin.H{"error": "torrent_invalid_input"})
		return
	}
	// No application-side HEAD/GET to arbitrary torrent URL. The isolated broker
	// validates actual network destinations and performs the only retrieval.
	dbPath, e := validateDriveDestination(c.PostForm("path"), a.username, a.admin)
	if e != nil {
		sendDriveDestinationError(c, e)
		return
	}
	dest, e := workerDest(database.RODB, dbPath, a)
	if e != nil {
		c.JSON(409, gin.H{"error": "worker_destination_changed"})
		return
	}
	id, j, e := h.workerJobs.reserve(a, remoteworker.Torrent)
	if e != nil {
		c.JSON(429, gin.H{"error": "worker_busy"})
		return
	}
	h.startWorkerDownload(c, a, remoteworker.Request{Kind: remoteworker.Torrent, Target: input}, dest, id, j)
}

const maxTorrentInput int64 = 2 << 20

func (h *Handler) handlePostTorrentUpload(c *gin.Context) {
	a, cap, ok := requireWorker(c, h, remoteworker.Torrent)
	if !ok {
		return
	}
	if !cap.TorrentUpload {
		c.JSON(503, gin.H{"error": "worker_torrent_file_unavailable"})
		return
	}
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, maxTorrentInput+65536)
	f, header, e := c.Request.FormFile("file")
	if c.Request.MultipartForm != nil {
		defer c.Request.MultipartForm.RemoveAll()
	}
	if e != nil {
		c.JSON(400, gin.H{"error": "no_file_uploaded"})
		return
	}
	defer f.Close()
	if !utils.HasTorrentExtension(header.Filename) || header.Size < 1 || header.Size > maxTorrentInput {
		c.JSON(400, gin.H{"error": "torrent_invalid_input"})
		return
	}
	dbPath, e := validateDriveDestination(c.PostForm("path"), a.username, a.admin)
	if e != nil {
		sendDriveDestinationError(c, e)
		return
	}
	dest, e := workerDest(database.RODB, dbPath, a)
	if e != nil {
		c.JSON(409, gin.H{"error": "worker_destination_changed"})
		return
	}
	id, j, e := h.workerJobs.reserve(a, remoteworker.Torrent)
	if e != nil {
		c.JSON(429, gin.H{"error": "worker_busy"})
		return
	}
	admitted := false
	defer func() {
		if !admitted {
			h.workerJobs.release(id, j)
		}
	}()
	data, e := io.ReadAll(io.LimitReader(f, maxTorrentInput+1))
	if e != nil || int64(len(data)) != header.Size || int64(len(data)) > maxTorrentInput {
		c.JSON(400, gin.H{"error": "torrent_invalid_input"})
		return
	}
	// The uploaded metadata is only sent to typed private IPC; never saved to a
	// browser-chosen pathname or executed by the application's own container.
	input, e := h.worker.StageInput(c.Request.Context(), a.scope, "torrent", "", data)
	if e != nil {
		workerHTTPError(c, e)
		return
	}
	admitted = true
	h.startWorkerDownload(c, a, remoteworker.Request{Kind: remoteworker.Torrent, TorrentInputID: input.ID}, dest, id, j)
}
