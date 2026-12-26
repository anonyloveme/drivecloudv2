package api

import (
	"bytes"
	"context"
	"fmt"
	"github.com/gin-gonic/gin"
	"io"
	"net/http"
	"net/url"
	"os"
	"telecloud/database"
	"telecloud/remoteworker"
	"telecloud/tgclient"
	"time"
)

func (h *Handler) handleGetYTDLPStatus(c *gin.Context) {
	c.Header("Cache-Control", "private, no-store")
	a, e := captureWorkerOwner(c)
	cap := remoteworker.Capabilities{}
	if e == nil {
		cap, _ = h.workerCapabilities(c.Request.Context(), a)
	}
	c.JSON(200, gin.H{"enabled": cap.MediaReady(), "cookies_enabled": cap.MediaReady() && cap.OwnerCookies, "review_required": h.workerJobs != nil && h.workerJobs.needsReview()})
}
func cookieHeader(raw []byte) bool {
	first, _, _ := bytes.Cut(raw, []byte{'\n'})
	first = bytes.TrimSpace(first)
	return bytes.Equal(first, []byte("# Netscape HTTP Cookie File")) || bytes.Equal(first, []byte("# HTTP Cookie File"))
}

const maxCookieInput int64 = 1 << 20

func (h *Handler) handleGetYTDLPCookiesStatus(c *gin.Context) {
	c.Header("Cache-Control", "private, no-store")
	a, e := captureWorkerOwner(c)
	if e != nil {
		workerHTTPError(c, e)
		return
	}
	cap, _ := h.workerCapabilities(c.Request.Context(), a)
	has, protected := false, false
	if h.cfg != nil {
		root, name, e := openWorkerCookieStore(h.cfg.CookiesDir, a, false)
		if e == nil {
			defer root.Close()
			if st, e := root.Lstat(name); e == nil && st.Mode().IsRegular() {
				has = true
				_, e = workerCookieMetadata(root, name)
				protected = e == nil
			}
		}
	}
	// No metadata about any previous username-only cookie jar is returned.
	c.JSON(200, gin.H{"has_cookie": has, "protected": protected, "cookies_enabled": cap.MediaReady() && cap.OwnerCookies})
}
func (h *Handler) handlePostYTDLPCookies(c *gin.Context) {
	a, cap, ok := requireWorker(c, h, remoteworker.MediaInfo)
	if !ok {
		return
	}
	if !cap.OwnerCookies || h.cfg == nil {
		c.JSON(503, gin.H{"error": "worker_cookie_unavailable"})
		return
	}
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, maxCookieInput+65536)
	f, header, e := c.Request.FormFile("cookie_file")
	if c.Request.MultipartForm != nil {
		defer c.Request.MultipartForm.RemoveAll()
	}
	if e != nil {
		c.JSON(400, gin.H{"error": "invalid_cookie_format"})
		return
	}
	defer f.Close()
	if header.Size < 1 || header.Size > maxCookieInput {
		c.JSON(400, gin.H{"error": "file_too_large"})
		return
	}
	data, e := io.ReadAll(io.LimitReader(f, maxCookieInput+1))
	defer zeroCookie(data)
	if e != nil || int64(len(data)) != header.Size || int64(len(data)) > maxCookieInput || !cookieHeader(data) {
		c.JSON(400, gin.H{"error": "invalid_cookie_format"})
		return
	}
	if a.check(database.RODB) != nil {
		workerHTTPError(c, errWorkerAuth)
		return
	}
	root, name, e := openWorkerCookieStore(h.cfg.CookiesDir, a, true)
	if e != nil {
		c.JSON(503, gin.H{"error": "save_failed"})
		return
	}
	defer root.Close()
	if e = writeWorkerCookie(root, name, data, func() error { return a.check(database.RODB) }); e != nil {
		c.JSON(503, gin.H{"error": "save_failed"})
		return
	}
	c.JSON(200, gin.H{"status": "success"})
}
func (h *Handler) handleDeleteYTDLPCookies(c *gin.Context) {
	a, e := captureWorkerOwner(c)
	if e != nil {
		workerHTTPError(c, e)
		return
	}
	if h.cfg == nil {
		c.JSON(404, gin.H{"error": "cookie_not_found"})
		return
	}
	root, name, e := openWorkerCookieStore(h.cfg.CookiesDir, a, false)
	if os.IsNotExist(e) {
		c.JSON(200, gin.H{"status": "success"})
		return
	}
	if e != nil {
		c.JSON(403, gin.H{"error": "invalid_cookie_file"})
		return
	}
	defer root.Close()
	st, e := root.Lstat(name)
	if os.IsNotExist(e) {
		c.JSON(200, gin.H{"status": "success"})
		return
	}
	if e != nil || !cookieFileSafe(st) || a.check(database.RODB) != nil {
		c.JSON(403, gin.H{"error": "invalid_cookie_file"})
		return
	}
	if e = root.Remove(name); e != nil {
		c.JSON(503, gin.H{"error": "delete_failed"})
		return
	}
	c.JSON(200, gin.H{"status": "success"})
}
func (h *Handler) stageWorkerCookie(c *gin.Context, a workerOwner, cap remoteworker.Capabilities, target string) (string, bool) {
	if c.PostForm("use_cookies") != "true" {
		return "", true
	}
	if !cap.OwnerCookies || h.cfg == nil {
		c.JSON(503, gin.H{"error": "worker_cookie_unavailable"})
		return "", false
	}
	u, e := url.Parse(target)
	if e != nil || u.Scheme != "https" || u.Host == "" || u.User != nil || u.Fragment != "" || u.Opaque != "" {
		c.JSON(400, gin.H{"error": "worker_cookie_https_required"})
		return "", false
	}
	root, name, e := openWorkerCookieStore(h.cfg.CookiesDir, a, false)
	if e != nil {
		c.JSON(400, gin.H{"error": "cookie_not_found"})
		return "", false
	}
	defer root.Close()
	data, e := readWorkerCookie(root, name)
	defer zeroCookie(data)
	if e != nil || a.check(database.RODB) != nil {
		c.JSON(400, gin.H{"error": "worker_cookie_requires_protected_file"})
		return "", false
	}
	input, e := h.worker.StageInput(c.Request.Context(), a.scope, "cookies", target, data)
	if e != nil {
		workerHTTPError(c, e)
		return "", false
	}
	return input.ID, true
}

func (h *Handler) handlePostYTDLPFormats(c *gin.Context) {
	a, cap, ok := requireWorker(c, h, remoteworker.MediaInfo)
	if !ok {
		return
	}
	target := c.PostForm("url")
	if !tgclient.IsValidURL(target) {
		c.JSON(400, gin.H{"error": "invalid_url_format"})
		return
	}
	id, j, e := h.workerJobs.reserve(a, remoteworker.MediaInfo)
	if e != nil {
		c.JSON(429, gin.H{"error": "worker_busy"})
		return
	}
	defer h.workerJobs.release(id, j)
	cookie, ok := h.stageWorkerCookie(c, a, cap, target)
	if !ok {
		return
	}
	initial, e := h.submitWorker(c.Request.Context(), j, remoteworker.Request{Kind: remoteworker.MediaInfo, Target: target, CookieInputID: cookie})
	if e != nil {
		workerHTTPError(c, e)
		return
	}
	ctx, cancel := context.WithTimeout(j.ctx, 90*time.Second)
	stop := context.AfterFunc(c.Request.Context(), cancel)
	defer stop()
	defer cancel()
	s, e := waitWorker(ctx, h.worker, a.scope, initial, nil, nil, func() error { return a.check(database.RODB) })
	if e != nil || s.State == "unknown" {
		h.workerJobs.review(j)
	} else if s.State == "failed" || s.State == "cancelled" {
		h.workerJobs.complete(j, s.State)
	} else if s.State == "fetch_complete" {
		h.workerJobs.complete(j, "done")
	} else {
		h.workerJobs.review(j)
	}
	if e != nil || ctx.Err() != nil || s.State != "fetch_complete" || s.Result == nil || a.check(database.RODB) != nil {
		workerHTTPError(c, remoteworker.ErrUnknown)
		return
	}
	formats := make([]gin.H, 0, len(s.Result.Formats))
	for _, f := range s.Result.Formats {
		resolution := ""
		if f.Height > 0 {
			resolution = fmt.Sprintf("%dp", f.Height)
		} else if f.VideoCodec == "none" {
			resolution = "audio only"
		}
		formats = append(formats, gin.H{"format_id": f.ID, "format_note": "", "ext": f.Ext, "resolution": resolution, "filesize": 0, "filesize_approx": f.ApproxBytes, "vcodec": f.VideoCodec, "acodec": f.AudioCodec, "format": "", "height": f.Height, "fps": f.FPS})
	}
	// No unvalidated media URL, extractor stdout, thumbnail, private metadata or
	// credential is projected from the worker.
	c.JSON(200, gin.H{"info_job_id": s.ID, "id": s.ID, "title": s.Result.Title, "formats": formats})
}
func (h *Handler) handlePostYTDLPDownload(c *gin.Context) {
	a, cap, ok := requireWorker(c, h, remoteworker.MediaDownload)
	if !ok {
		return
	}
	target, format, infoJob, downloadType := c.PostForm("url"), c.PostForm("format_id"), c.PostForm("info_job_id"), c.PostForm("download_type")
	if !tgclient.IsValidURL(target) || (downloadType != "audio" && downloadType != "video") || (format != "" && !remoteworker.ValidID(infoJob)) {
		c.JSON(400, gin.H{"error": "worker_request_denied"})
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
	id, j, e := h.workerJobs.reserve(a, remoteworker.MediaDownload)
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
	cookie, ok := h.stageWorkerCookie(c, a, cap, target)
	if !ok {
		return
	}
	admitted = true
	h.startWorkerDownload(c, a, remoteworker.Request{Kind: remoteworker.MediaDownload, Target: target, FormatID: format, InfoJobID: infoJob, DownloadType: downloadType, CookieInputID: cookie}, dest, id, j)
}

func (h *Handler) handleGetProxyImage(c *gin.Context) {
	// The SPA does not depend on this legacy arbitrary URL proxy. Remote image
	// bytes must not be served under the authenticated application origin.
	c.Header("Cache-Control", "private, no-store")
	c.Status(http.StatusGone)
}
