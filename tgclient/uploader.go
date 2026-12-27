package tgclient

import (
	"context"
	"fmt"
	"telecloud/writers"

	"crypto/tls"
	"io"
	"log"
	"mime"
	"net/http"
	"os"
	"path/filepath"
	"strings"

	"sync"
	"time"

	"telecloud/config"
	"telecloud/database"
	"telecloud/utils"
	"telecloud/ws"

	"github.com/gotd/td/telegram/message"
	"github.com/gotd/td/telegram/message/html"
	"github.com/gotd/td/telegram/uploader"
	"github.com/gotd/td/tg"
)

var (
	UploadTasks = make(map[string]*UploadStatus)
	TaskCancels = make(map[string]context.CancelFunc)
	TaskMutex   sync.Mutex

	// Limit concurrent uploads to Telegram to prevent floodwait
	uploadSemaphore         chan struct{}
	globalDownloadSemaphore chan struct{}

	// Stagger mechanism to prevent bursts
	nextUploadStart time.Time
	startMu         sync.Mutex
	staggerDelay    time.Duration = 300 * time.Millisecond
)

func staggerUpload(ctx context.Context) {
	startMu.Lock()
	now := time.Now()
	if nextUploadStart.Before(now) {
		nextUploadStart = now
	}
	wait := nextUploadStart.Sub(now)
	nextUploadStart = nextUploadStart.Add(staggerDelay)
	startMu.Unlock()

	if wait > 0 {
		t := time.NewTimer(wait)
		defer t.Stop()
		select {
		case <-t.C:
		case <-ctx.Done():
			return
		}
	}
}

var (
	remoteHTTPClient     *http.Client
	remoteHTTPClientOnce sync.Once
)

func getRemoteHTTPClient() *http.Client {
	remoteHTTPClientOnce.Do(func() {
		remoteHTTPClient = &http.Client{
			Timeout: 48 * time.Hour,
			CheckRedirect: func(req *http.Request, via []*http.Request) error {
				if len(via) >= 10 || req.URL == nil || (req.URL.Scheme != "http" && req.URL.Scheme != "https") || req.URL.User != nil || req.URL.Host == "" || req.URL.Opaque != "" || !utils.ValidRemoteHTTPURL(req.URL.String()) || utils.IsPrivateIP(req.URL.String()) {
					return fmt.Errorf("remote redirect denied")
				}
				req.Header.Del("Authorization")
				req.Header.Del("Cookie")
				req.Header.Del("Referer")
				return nil
			},
			Transport: &http.Transport{
				Proxy:                 nil,
				DialContext:           utils.SafeDialContext(15 * time.Second),
				ForceAttemptHTTP2:     true,
				MaxIdleConns:          100,
				MaxIdleConnsPerHost:   10,
				IdleConnTimeout:       90 * time.Second,
				TLSHandshakeTimeout:   10 * time.Second,
				TLSClientConfig:       &tls.Config{MinVersion: tls.VersionTLS12},
				ExpectContinueTimeout: 1 * time.Second,
				ResponseHeaderTimeout: 30 * time.Second,
			},
		}
	})
	return remoteHTTPClient
}

func InitUploader(cfg *config.Config) {
	uploadCount := cfg.UploadConcurrency
	if uploadCount == 0 {
		uploadCount = 1
		if botCount := GetBotCount(); botCount > 0 {
			uploadCount = botCount + 1
		}
	}
	uploadSemaphore = make(chan struct{}, uploadCount)

	if cfg.UploadStaggerMs > 0 {
		staggerDelay = time.Duration(cfg.UploadStaggerMs) * time.Millisecond
	}

	// Set concurrent download limit to 2 for a more comfortable experience
	globalDownloadSemaphore = make(chan struct{}, 2)
}

type UploadStatus struct {
	GoogleImport  *ws.GoogleImportProgress `json:"google_import,omitempty"`
	Status        string                   `json:"status"`
	Percent       int                      `json:"percent"`
	Phase         string                   `json:"phase,omitempty"`
	Progress      float64                  `json:"progress"`
	UploadedBytes int64                    `json:"uploaded"`
	Size          int64                    `json:"total"`
	Speed         int64                    `json:"speed,omitempty"`
	ETA           int                      `json:"eta,omitempty"`
	Filename      string                   `json:"filename,omitempty"`
	Owner         string                   `json:"owner,omitempty"`
	FileID        int64                    `json:"file_id,omitempty"`
	Message       string                   `json:"message,omitempty"`

	// Legacy support for web UI
	OldSize          int64 `json:"size,omitempty"`
	OldUploadedBytes int64 `json:"uploaded_bytes,omitempty"`

	startTime     time.Time
	lastBroadcast time.Time
}

func UpdateTask(taskID string, status string, percent int, msg string, owner string) {
	UpdateTaskWithSpeed(taskID, status, percent, msg, "", owner, 0, 0, 0)
}

func UpdateTaskWithSize(taskID string, status string, percent int, msg string, size int64, uploaded int64, owner string) {
	UpdateTaskWithSpeed(taskID, status, percent, msg, "", owner, size, uploaded, 0)
}

func UpdateTaskWithSpeed(taskID string, status string, percent int, msg string, filename string, owner string, size int64, uploaded int64, speed int64) {
	UpdateTaskWithFile(taskID, status, percent, msg, filename, owner, size, uploaded, speed)
}

func UpdateTaskWithFileID(taskID string, status string, percent int, msg string, fileID int64, filename string, owner string) {
	TaskMutex.Lock()
	defer TaskMutex.Unlock()
	if existing, ok := UploadTasks[taskID]; ok {
		if existing.Status == "done" && status != "done" {
			return
		}
		existing.Phase = status
		existing.Status = status
		existing.Percent = percent
		existing.Message = msg
		existing.FileID = fileID
		if filename != "" {
			existing.Filename = filename
		}
	} else {
		UploadTasks[taskID] = &UploadStatus{
			Status:   status,
			Percent:  percent,
			Message:  msg,
			FileID:   fileID,
			Filename: filename,
			Owner:    owner,
		}
	}

	// Notify frontend about the update with throttling
	if s, ok := UploadTasks[taskID]; ok {
		isTerminal := status == "done" || status == "error" || status == "cancelled"
		if isTerminal || time.Since(s.lastBroadcast) > 500*time.Millisecond {
			s.lastBroadcast = time.Now()
			if !strings.HasPrefix(taskID, "rw_") {
				ws.BroadcastTaskUpdate(s.Owner, taskID, s.Status, s.Percent, s.Message, s.Filename, s.Size, s.UploadedBytes, s.Speed, s.ETA, s.GoogleImport)
			}
		}
	}

	// Auto-cleanup: remove task from memory once terminal
	if status == "done" || status == "error" || status == "cancelled" {
		scheduleTaskCleanup(taskID)
	}
}

// Keep this for compatibility but update internally
func UpdateTaskWithFile(taskID string, status string, percent int, msg string, filename string, owner string, size int64, uploaded int64, manualSpeed ...int64) {
	TaskMutex.Lock()
	defer TaskMutex.Unlock()

	var finalSpeed int64
	if len(manualSpeed) > 0 {
		finalSpeed = manualSpeed[0]
	}

	// Fix #2: single map lookup reused for both guard check and in-place update.
	existing, exists := UploadTasks[taskID]

	if exists {
		// A positively committed upload cannot be cancelled by late progress
		// or failure reports. A racing, confirmed commit may supersede cancel.
		if existing.Status == "done" && status != "done" {
			return
		}
		// Prevent terminal statuses (done, cancelled) from being overwritten
		// by late-arriving updates. We allow 'error' to be overwritten so that
		// manual retries from the UI can still show progress correctly.
		if (existing.Status == "done" || existing.Status == "error" || existing.Status == "cancelled") &&
			(status != "done" && status != "error" && status != "cancelled") {
			return
		}
	}

	// Resolve filename and owner (fall back to existing values).
	finalFilename := filename
	finalOwner := owner
	if exists {
		if filename == "" {
			finalFilename = existing.Filename
		}
		if owner == "" {
			finalOwner = existing.Owner
		}
	} else {
		if filename == "" {
			finalFilename = "File"
		}
	}

	// Resolve size and uploaded bytes.
	var fs, fu int64
	var st time.Time
	if exists {
		fs = size
		if size <= 0 {
			fs = existing.Size
		}
		fu = uploaded
		if uploaded <= 0 {
			fu = existing.UploadedBytes
		}
		// If task is done, ensure progress is 100%
		if status == "done" && fs > 0 {
			fu = fs
		}
		st = existing.startTime
		// Fix #3: reset the upload clock on the very first byte received so that
		// speed is not diluted by time spent waiting in the semaphore queue.
		if existing.UploadedBytes == 0 && fu > 0 {
			st = time.Now()
		}
	} else {
		fs = size
		fu = uploaded
		if status == "done" && fs > 0 {
			fu = fs
		}
		st = time.Now()
	}

	if st.IsZero() {
		st = time.Now()
	}

	var speed int64
	var eta int
	if finalSpeed > 0 {
		speed = finalSpeed
	} else {
		duration := time.Since(st).Seconds()
		if duration > 1 && fu > 0 {
			speed = int64(float64(fu) / duration)
		}
	}

	if speed > 0 && fs > fu {
		eta = int(float64(fs-fu) / float64(speed))
	}

	phase := status
	switch status {
	case "telegram":
		phase = "telegram_upload"
	case "downloading":
		phase = "remote_download"
	case "uploading_to_server":
		phase = "server_upload"
	case "done", "error", "cancelled":
		// Terminal states must not keep a stale phase (e.g. "telegram_upload")
		// from the last progress update: the API exposes `phase` to the client
		// and a finished task showing an in-progress phase makes the UI render
		// a spinner forever after a page reload.
		phase = status
	}

	progress := float64(percent)
	if fs > 0 {
		progress = (float64(fu) / float64(fs)) * 100
	}

	// Fix #2: update the existing struct in-place to avoid allocating a new
	// UploadStatus on every progress callback (~every 512 KB per upload thread).
	if exists {
		existing.Status = status
		existing.Phase = phase
		existing.Percent = percent
		existing.Progress = progress
		existing.Message = msg
		existing.Filename = finalFilename
		existing.Owner = finalOwner
		if fs > 0 {
			existing.Size = fs
			existing.OldSize = fs
		}
		if fu > 0 {
			existing.UploadedBytes = fu
			existing.OldUploadedBytes = fu
		}
		existing.Speed = speed
		existing.ETA = eta
		existing.startTime = st
		// FileID is preserved implicitly (not touched).
	} else {
		existing = &UploadStatus{
			Status:           status,
			Phase:            phase,
			Percent:          percent,
			Progress:         progress,
			Message:          msg,
			Filename:         finalFilename,
			Owner:            finalOwner,
			Size:             fs,
			UploadedBytes:    fu,
			OldSize:          fs,
			OldUploadedBytes: fu,
			Speed:            speed,
			ETA:              eta,
			startTime:        st,
		}
		UploadTasks[taskID] = existing
	}

	// Throttle WebSocket updates to once per 500ms per task, unless terminal.
	isTerminal := status == "done" || status == "error" || status == "cancelled"
	if isTerminal || time.Since(existing.lastBroadcast) > 500*time.Millisecond {
		existing.lastBroadcast = time.Now()
		if !strings.HasPrefix(taskID, "rw_") {
			ws.BroadcastTaskUpdate(finalOwner, taskID, status, percent, msg, existing.Filename, fs, fu, speed, eta, existing.GoogleImport)
		}
	}

	// Auto-cleanup: remove task from memory once terminal.
	if status == "done" || status == "error" || status == "cancelled" {
		scheduleTaskCleanup(taskID)
	}
}

func GetTask(taskID string) *UploadStatus {
	TaskMutex.Lock()
	defer TaskMutex.Unlock()
	if t, ok := UploadTasks[taskID]; ok {
		// Avoid returning a mutable pointer after releasing TaskMutex.
		copy := *t
		if t.GoogleImport != nil {
			meta := *t.GoogleImport
			copy.GoogleImport = &meta
		}
		return &copy
	}
	return nil
}

func CancelTask(taskID string, username string) bool {
	TaskMutex.Lock()

	// Verify owner from memory
	status, ok := UploadTasks[taskID]
	if ok && (status.Owner != username || status.Status == "done") {
		TaskMutex.Unlock()
		return false
	}
	if ok && status.GoogleImport != nil {
		if database.RODB == nil {
			TaskMutex.Unlock()
			return false
		}
		scope, _, err := database.DriveAccountScope(database.RODB, username)
		if err != nil || scope == "" || status.GoogleImport.AccountScope != scope {
			TaskMutex.Unlock()
			return false
		}
	}

	// If not in memory, verify owner from database (for chunked uploads still in progress)
	if !ok {
		var dbOwner string
		err := database.RODB.Get(&dbOwner, "SELECT owner FROM upload_tasks WHERE id = ?", taskID)
		if err != nil || dbOwner != username {
			TaskMutex.Unlock()
			return false
		}
	}

	if cancel, ok := TaskCancels[taskID]; ok {
		cancel()
		delete(TaskCancels, taskID)
	}
	TaskMutex.Unlock()

	// Lock is released, so publish synchronously before acknowledging the
	// cancel request. A retry must see cancellation immediately.
	UpdateTask(taskID, "cancelled", 0, "", username)
	// A commit can win after the initial owner/state check. Never acknowledge
	// cancellation if its late update has been rejected by a committed task.
	result := GetTask(taskID)
	return result != nil && result.Owner == username && result.Status == "cancelled"
}

type uploadProgress struct {
	taskID       string
	totalSize    int64
	previousSize int64
	owner        string
}

func (p uploadProgress) Chunk(ctx context.Context, state uploader.ProgressState) error {
	currentUploaded := p.previousSize + state.Uploaded
	percent := 0
	if p.totalSize > 0 {
		percent = int(float64(currentUploaded) / float64(p.totalSize) * 100)
	}
	UpdateTaskWithSize(p.taskID, "telegram", percent, "", p.totalSize, currentUploaded, p.owner)
	return nil
}

type parallelProgressTracker struct {
	mu           sync.Mutex
	taskID       string
	totalSize    int64
	owner        string
	partSizes    []int64
	runningTotal int64 // Fix #4: maintained incrementally to avoid O(numParts) scan per callback
}

func (t *parallelProgressTracker) UpdatePartProgress(partIndex int, uploaded int64) {
	t.mu.Lock()
	// Fix #4: compute delta and add to running total — O(1) instead of O(numParts)
	delta := uploaded - t.partSizes[partIndex]
	t.partSizes[partIndex] = uploaded
	t.runningTotal += delta
	totalUploaded := t.runningTotal
	t.mu.Unlock()

	if t.taskID == "" {
		return
	}

	percent := 0
	if t.totalSize > 0 {
		percent = int(float64(totalUploaded) / float64(t.totalSize) * 100)
	}
	if percent > 99 {
		percent = 99
	}
	UpdateTaskWithSize(t.taskID, "telegram", percent, "", t.totalSize, totalUploaded, t.owner)
}

type parallelUploadProgress struct {
	tracker   *parallelProgressTracker
	partIndex int
}

func (p parallelUploadProgress) Chunk(ctx context.Context, state uploader.ProgressState) error {
	p.tracker.UpdatePartProgress(p.partIndex, state.Uploaded)
	return nil
}

// adaptiveThreads returns the appropriate upload thread count based on part size.
func adaptiveThreads(partSize int64, cfg *config.Config) int {
	threads := cfg.UploadThreads
	if partSize <= 0 {
		return threads
	}
	if partSize < 10*1024*1024 {
		return 1
	}
	if partSize < 50*1024*1024 && threads > 4 {
		return 4
	}
	return threads
}

// scheduleTaskCleanup removes a terminal task from the in-memory map after 1 hour.
func scheduleTaskCleanup(taskID string) {
	time.AfterFunc(1*time.Hour, func() {
		TaskMutex.Lock()
		delete(UploadTasks, taskID)
		TaskMutex.Unlock()
	})
}

// partResult holds the outcome of uploading one file part to Telegram.
type partResult struct {
	partIndex int
	msgID     int
	err       error
	partSize  int64
}

// uploadPartsCore uploads a seekable file in parallel parts to Telegram.
// Returns ordered part results. On failure, returns partial results (so callers
// can clean up any Telegram messages that were already sent) plus a non-nil error.
func uploadPartsCore(
	ctx context.Context,
	f io.ReaderAt,
	fileSize int64,
	uniqueFilename string,
	numParts int,
	cfg *config.Config,
	tracker *parallelProgressTracker,
) ([]partResult, error) {
	maxParallelParts := 3
	if botCount := GetBotCount(); botCount > 0 {
		maxParallelParts = botCount + 1
		if maxParallelParts > 6 {
			maxParallelParts = 6 // Cap at 6 to prevent server resource exhaustion
		}
	}
	if maxParallelParts > numParts {
		maxParallelParts = numParts
	}
	partSem := make(chan struct{}, maxParallelParts)
	resultsChan := make(chan partResult, numParts)

	parallelCtx, cancelParallel := context.WithCancel(ctx)
	defer cancelParallel()

	var wg sync.WaitGroup
	for i := 0; i < numParts; i++ {
		wg.Add(1)
		go func(partIdx int) {
			defer wg.Done()

			select {
			case partSem <- struct{}{}:
				defer func() { <-partSem }()
			case <-parallelCtx.Done():
				resultsChan <- partResult{partIndex: partIdx, err: parallelCtx.Err()}
				return
			}

			start := int64(partIdx) * cfg.MaxPartSize
			end := start + cfg.MaxPartSize
			if end > fileSize {
				end = fileSize
			}
			partSize := end - start
			sectionReader := io.NewSectionReader(f, start, partSize)

			partFilename := uniqueFilename
			if numParts > 1 {
				partFilename = fmt.Sprintf("%s.part%d", uniqueFilename, partIdx+1)
			}

			var msgID int
			var uploadErr error
			for attempt := 1; attempt <= 15; attempt++ {
				if parallelCtx.Err() != nil {
					uploadErr = parallelCtx.Err()
					break
				}
				if attempt > 1 {
					select {
					case <-parallelCtx.Done():
						uploadErr = parallelCtx.Err()
					case <-time.After(time.Duration(attempt*2) * time.Second):
					}
					if parallelCtx.Err() != nil {
						break
					}
					if _, err := sectionReader.Seek(0, io.SeekStart); err != nil {
						log.Printf("[Upload] Failed to seek section reader: %v", err)
					}
				}

				if err := checkUploadGuard(parallelCtx); err != nil {
					uploadErr = err
					break
				}
				currentApi := GetAPI()
				freshUp := uploader.NewUploader(currentApi).
					WithPartSize(uploader.MaximumPartSize).
					WithThreads(adaptiveThreads(partSize, cfg))
				if tracker != nil {
					freshUp = freshUp.WithProgress(
						parallelUploadProgress{tracker: tracker, partIndex: partIdx})
				}

				msgID, uploadErr = uploadFilePart(parallelCtx, currentApi, freshUp,
					sectionReader, partFilename, uniqueFilename, cfg, partSize)
				if uploadErr == nil {
					break
				}
				log.Printf("[Upload] Part %d attempt %d failed: %v", partIdx+1, attempt, uploadErr)
			}

			if uploadErr != nil {
				cancelParallel()
				resultsChan <- partResult{partIndex: partIdx, err: uploadErr}
				return
			}
			resultsChan <- partResult{partIndex: partIdx, msgID: msgID, partSize: partSize}
		}(i)
	}

	wg.Wait()
	close(resultsChan)

	parts := make([]partResult, numParts)
	var uploadFailed error
	for res := range resultsChan {
		if res.err != nil && uploadFailed == nil {
			uploadFailed = res.err
		}
		parts[res.partIndex] = res
	}
	return parts, uploadFailed
}

type maxSizeReader struct {
	r       io.Reader
	maxSize int64
	read    int64
}

func (m *maxSizeReader) Read(p []byte) (n int, err error) {
	n, err = m.r.Read(p)
	m.read += int64(n)
	if m.maxSize > 0 && m.read > m.maxSize {
		return n, fmt.Errorf("file_too_large")
	}
	return n, err
}

func ProcessCompleteUpload(ctx context.Context, filePath, filename, path, mimeType, taskID string, cfg *config.Config, overwrite bool, owner string) {
	ctx, cancel := context.WithCancel(ctx)
	TaskMutex.Lock()
	TaskCancels[taskID] = cancel
	TaskMutex.Unlock()

	defer func() {
		TaskMutex.Lock()
		delete(TaskCancels, taskID)
		TaskMutex.Unlock()
		cancel()
	}()

	if ctx.Err() != nil {
		return
	}
	stat, err := os.Stat(filePath)
	var fileSize int64
	if err == nil {
		fileSize = stat.Size()
	}

	database.EnsureFoldersExist(path, owner)

	UpdateTaskWithFile(taskID, "telegram", 0, "waiting_slot", filename, owner, fileSize, 0)

	// Wait for a slot in the upload queue
	select {
	case uploadSemaphore <- struct{}{}:
		staggerUpload(ctx)
		defer func() { <-uploadSemaphore }()
	case <-ctx.Done():
		return
	}
	if ctx.Err() != nil {
		return
	}

	UpdateTaskWithFile(taskID, "telegram", 0, "", filename, owner, fileSize, 0)

	uploadScope := currentOverwriteScope(cfg)
	// Handle overwriting: identify old record to be replaced later
	var existingID int
	if overwrite {
		database.RODB.QueryRow("SELECT id FROM files WHERE path = ? AND filename = ? AND is_folder = 0 AND owner = ? AND deleted_at IS NULL AND COALESCE(message_id,0)>0", path, filename, owner).Scan(&existingID)
	}

	// Serialize filename uniqueness check + DB insert to prevent TOCTOU
	// duplicate-filename races, especially on MySQL (no partial unique index).
	unlockInsert := database.AcquireFileInsertLock(owner, path)
	// Reserve a separate provisional filename. The old file keeps its
	// original name and remains readable until the metadata commit.
	uniqueFilename := database.GetUniqueFilename(database.RODB, path, filename, false, 0, owner)
	var fileID int64

	var dbErr error
	for i := 0; i < 5; i++ {
		fileID, dbErr = database.InsertAndGetID(database.DB,
			"INSERT INTO files (filename, path, size, mime_type, is_folder, owner) VALUES (?, ?, ?, ?, 0, ?)",
			uniqueFilename, path, fileSize, mimeType, owner,
		)
		if dbErr == nil {
			break
		}
		uniqueFilename = database.GetUniqueFilename(database.RODB, path, filename, false, 0, owner)
		time.Sleep(100 * time.Millisecond)
	}
	unlockInsert()

	if dbErr != nil {
		UpdateTask(taskID, "error", 0, "err_db_error: "+dbErr.Error(), owner)
		return
	}

	numParts := int((fileSize + cfg.MaxPartSize - 1) / cfg.MaxPartSize)
	if numParts == 0 {
		numParts = 1
	}

	f, err := os.Open(filePath)
	if err != nil {
		_, _ = database.DB.Exec("DELETE FROM files WHERE id = ? AND COALESCE(message_id,0)=0", fileID)
		UpdateTask(taskID, "error", 0, "err_open_file: "+err.Error(), owner)
		return
	}
	defer f.Close()

	progressTracker := &parallelProgressTracker{
		taskID:    taskID,
		totalSize: fileSize,
		owner:     owner,
		partSizes: make([]int64, numParts),
	}

	success := false
	var uploadedMsgIDs []int
	defer func() {
		if !success {
			if err := discardProvisionalUpload(cfg, uploadScope, fileID, owner, path, uploadedMsgIDs); err != nil {
				log.Printf("[Upload] provisional cleanup retained for review: %v", err)
			}
		}
	}()

	parts, uploadFailed := uploadPartsCore(ctx, f, fileSize, uniqueFilename, numParts, cfg, progressTracker)

	// Collect successfully uploaded message IDs for cleanup on any failure path
	for _, p := range parts {
		if p.msgID > 0 {
			uploadedMsgIDs = append(uploadedMsgIDs, p.msgID)
		}
	}

	if uploadFailed != nil || ctx.Err() != nil {
		if ctx.Err() == nil {
			UpdateTask(taskID, "error", 0, "upload_part_failed: "+uploadFailed.Error(), owner)
		}
		return
	}

	if uploadScope != "" && currentOverwriteScope(cfg) != uploadScope {
		UpdateTask(taskID, "error", 0, "storage_scope_changed", owner)
		return
	}
	// Metadata and cleanup tickets commit atomically. No old Telegram
	// message is deleted until this transaction returns successfully.
	job, finalizeErr := finalizeUploadMetadata(ctx, uploadMetadata{
		fileID: fileID, oldID: existingID, name: uniqueFilename,
		originalName: filename, owner: owner, path: path, size: fileSize,
		parts: parts, storageScope: uploadScope,
	})
	if finalizeErr != nil {
		UpdateTask(taskID, "error", 0, "err_db_finalize: "+finalizeErr.Error(), owner)
		return
	}
	success = true
	if overwrite && existingID > 0 {
		uniqueFilename = filename
	}
	startCommittedCleanup(cfg, job)

	localThumb := utils.CreateLocalThumbnail(filePath, mimeType, cfg.FFMPEGPath)
	if localThumb != nil {
		database.DB.Exec("UPDATE files SET thumb_path = ? WHERE id = ?", *localThumb, fileID)
	}

	UpdateTaskWithFileID(taskID, "done", 100, "", fileID, uniqueFilename, owner)

	select {
	case <-time.After(1000 * time.Millisecond):
	case <-ctx.Done():
	}
}

func ProcessRemoteUpload(ctx context.Context, url, path, taskID string, cfg *config.Config, overwrite bool, owner string) {
	filename := filepath.Base(url)
	if idx := strings.Index(filename, "?"); idx != -1 {
		filename = filename[:idx]
	}

	ctx, cancel := context.WithTimeout(ctx, 48*time.Hour)
	TaskMutex.Lock()
	TaskCancels[taskID] = cancel
	TaskMutex.Unlock()

	defer func() {
		TaskMutex.Lock()
		delete(TaskCancels, taskID)
		TaskMutex.Unlock()
		cancel()
	}()

	// SSRF Protection (Check before waiting in queue)
	if !utils.ValidRemoteHTTPURL(url) || utils.IsPrivateIP(url) {
		UpdateTaskWithFile(taskID, "error", 0, "err_forbidden_url", filename, owner, 0, 0)
		return
	}

	UpdateTaskWithFile(taskID, "waiting_slot", 0, "waiting_slot", filename, owner, 0, 0)

	// 1. Wait for a slot in the global download queue (HTTP download limit)
	select {
	case globalDownloadSemaphore <- struct{}{}:
		defer func() { <-globalDownloadSemaphore }()
	case <-ctx.Done():
		UpdateTaskWithFile(taskID, "error", 0, "upload_cancelled_waiting", "", owner, 0, 0)
		return
	}

	database.EnsureFoldersExist(path, owner)
	UpdateTaskWithFile(taskID, "downloading", 0, "initiating_request", filename, owner, 0, 0)

	// 2. Get the file stream using pooled client
	client := getRemoteHTTPClient()
	req, err := http.NewRequestWithContext(ctx, "GET", url, nil)
	if err != nil {
		UpdateTaskWithFile(taskID, "error", 0, "request_creation_failed", "", owner, 0, 0)
		return
	}

	// Add User-Agent to avoid being blocked by some servers
	req.Header.Set("User-Agent", "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/120.0.0.0 Safari/537.36")

	resp, err := client.Do(req)
	if err != nil {
		UpdateTaskWithFile(taskID, "error", 0, "connection_failed", "", owner, 0, 0)
		return
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		msg := "err_remote_failed"
		if resp.StatusCode == http.StatusNotFound {
			msg = "err_remote_not_found"
		} else if resp.StatusCode == http.StatusForbidden || resp.StatusCode == http.StatusUnauthorized {
			msg = "err_remote_forbidden"
		} else if resp.StatusCode >= 500 {
			msg = "err_remote_server_error"
		}
		UpdateTask(taskID, "error", 0, msg, "")
		return
	}

	size := resp.ContentLength
	// Multi-part remote upload allows any size

	// Determine filename from final URL after redirects
	filename = filepath.Base(resp.Request.URL.Path)
	if cd := resp.Header.Get("Content-Disposition"); cd != "" {
		if _, params, err := mime.ParseMediaType(cd); err == nil {
			if f, ok := params["filename"]; ok {
				filename = f
			}
		}
	}
	// Clean filename
	filename = filepath.Base(filename)
	if filename == "" || filename == "." || filename == "/" {
		filename = "downloaded_file"
	}

	mimeType := resp.Header.Get("Content-Type")
	if mimeType == "" {
		mimeType = "application/octet-stream"
	}

	rangeSupport := resp.Header.Get("Accept-Ranges") == "bytes"
	rangeNote := ""
	if !rangeSupport {
		rangeNote = " [No Resume Support]"
	}

	// Guess extension if missing
	if filepath.Ext(filename) == "" && mimeType != "application/octet-stream" {
		exts, _ := mime.ExtensionsByType(mimeType)
		if len(exts) > 0 {
			// exts[0] includes the dot, e.g., ".jpg"
			filename += exts[0]
		}
	}

	// ✅ OPTIMIZATION: Trigger automatic disk buffering for large files without HTTP Range support.
	// This prevents massive bandwidth waste and retries from downloading the entire prefix repeatedly.
	if !rangeSupport && size > 200*1024*1024 {
		tempDir := cfg.TempDir
		_ = os.MkdirAll(tempDir, os.ModePerm)
		tempFilePath := filepath.Join(tempDir, "remote_"+taskID+"_"+filename)

		out, err := os.OpenFile(tempFilePath, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0644)
		if err != nil {
			UpdateTaskWithFile(taskID, "error", 0, "err_disk_buffer_open: "+err.Error(), filename, owner, size, 0)
			return
		}

		pr := &utils.CountingReader{R: resp.Body}
		stopProgress := make(chan struct{})
		go func() {
			ticker := time.NewTicker(500 * time.Millisecond)
			defer ticker.Stop()
			for {
				select {
				case <-ticker.C:
					percent := int((float64(pr.N) / float64(size)) * 100)
					UpdateTaskWithFile(taskID, "downloading", percent, "downloading_to_buffer", filename, owner, size, pr.N)
				case <-stopProgress:
					return
				case <-ctx.Done():
					return
				}
			}
		}()

		_, copyErr := io.Copy(out, pr)
		close(stopProgress)
		_ = out.Close()

		if copyErr != nil {
			_ = os.Remove(tempFilePath)
			if ctx.Err() != nil {
				return // cancelled by user
			}
			UpdateTaskWithFile(taskID, "error", 0, "err_disk_buffer_write: "+copyErr.Error(), filename, owner, size, 0)
			return
		}

		// Handover to ProcessCompleteUpload asynchronously; retain task lease.
		finish, ok := writers.RetainScope(writers.Upload, writers.Upload)
		if !ok {
			_ = os.Remove(tempFilePath)
			UpdateTask(taskID, "error", 0, "writer_admission_fenced", owner)
			return
		}
		go func() {
			defer finish()
			defer os.Remove(tempFilePath)
			ProcessCompleteUpload(ctx, tempFilePath, filename, path, mimeType, taskID, cfg, overwrite, owner)
		}()
		return
	}

	UpdateTaskWithFile(taskID, "telegram", 0, "waiting_slot"+rangeNote, filename, owner, size, 0)

	// Wait for a slot in the upload queue
	select {
	case uploadSemaphore <- struct{}{}:
		staggerUpload(ctx)
		defer func() { <-uploadSemaphore }()
	case <-ctx.Done():
		UpdateTaskWithFile(taskID, "error", 0, "upload_cancelled_waiting", filename, owner, size, 0)
		return
	}

	UpdateTaskWithFile(taskID, "telegram", 0, rangeNote, filename, owner, size, 0)

	uploadScope := currentOverwriteScope(cfg)
	// Handle overwriting: identify old record to be replaced later
	var existingID int
	if overwrite {
		database.RODB.QueryRow("SELECT id FROM files WHERE path = ? AND filename = ? AND is_folder = 0 AND owner = ? AND deleted_at IS NULL AND COALESCE(message_id,0)>0", path, filename, owner).Scan(&existingID)
	}

	// Serialize filename uniqueness check + DB insert to prevent TOCTOU races.
	unlockInsert := database.AcquireFileInsertLock(owner, path)
	// Keep the original row and reserve a separate provisional name.
	uniqueFilename := database.GetUniqueFilename(database.RODB, path, filename, false, 0, owner)
	var fileID int64
	var dbErr error
	for i := 0; i < 5; i++ {
		fileID, dbErr = database.InsertAndGetID(database.DB,
			"INSERT INTO files (filename, path, size, mime_type, is_folder, owner) VALUES (?, ?, ?, ?, 0, ?)",
			uniqueFilename, path, size, mimeType, owner,
		)
		if dbErr == nil {
			break
		}
		uniqueFilename = database.GetUniqueFilename(database.RODB, path, filename, false, 0, owner)
		time.Sleep(100 * time.Millisecond)
	}
	unlockInsert()

	if dbErr != nil {
		UpdateTask(taskID, "error", 0, "err_db_error: "+dbErr.Error(), "")
		return
	}

	success := false
	var uploadedMsgIDs []int
	defer func() {
		if !success {
			if err := discardProvisionalUpload(cfg, uploadScope, fileID, owner, path, uploadedMsgIDs); err != nil {
				log.Printf("[Upload] provisional cleanup retained for review: %v", err)
			}
		}
	}()

	// Allow unlimited file size for remote uploads since we split it
	var bodyReader io.ReadCloser = resp.Body
	defer func() {
		if bodyReader != nil {
			bodyReader.Close()
		}
	}()

	partIndex := 0
	totalUploaded := int64(0)
	var lastPartSize int64

	var remoteParts []partResult

	for {
		partFilename := uniqueFilename
		if size > cfg.MaxPartSize || size == -1 {
			partFilename = fmt.Sprintf("%s.part%d", uniqueFilename, partIndex+1)
		}

		var msgID int
		var uploadErr error

		// Determine max attempts: reduce if no range support and deep into the file
		maxAttempts := 3
		if !rangeSupport && totalUploaded > 0 {
			maxAttempts = 2 // Only 1 retry if we have to discard data manually
		}

		// Retry loop for each part
		for attempt := 1; attempt <= maxAttempts; attempt++ {
			if ctx.Err() != nil {
				return // Intentionally canceled
			}

			// If this is a retry, we need to re-open the body and skip to the current offset
			if attempt > 1 {
				if bodyReader != nil {
					bodyReader.Close()
				}

				// Re-connect to source with Range header
				newReq, _ := http.NewRequestWithContext(ctx, "GET", resp.Request.URL.String(), nil)
				newReq.Header.Set("User-Agent", "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/120.0.0.0 Safari/537.36")
				newReq.Header.Set("Range", fmt.Sprintf("bytes=%d-", totalUploaded))

				newResp, err := client.Do(newReq)
				if err != nil {
					uploadErr = err
					time.Sleep(time.Duration(attempt) * time.Second)
					continue
				}

				if newResp.StatusCode == http.StatusOK || newResp.StatusCode == http.StatusPartialContent {
					bodyReader = newResp.Body
					if newResp.StatusCode == http.StatusOK && totalUploaded > 0 {
						// Source doesn't support Range, must discard prefix manually
						io.CopyN(io.Discard, bodyReader, totalUploaded)
					}
				} else {
					newResp.Body.Close()
					uploadErr = fmt.Errorf("remote server status %d on retry", newResp.StatusCode)
					time.Sleep(time.Duration(attempt) * time.Second)
					continue
				}
			}

			// Wrap current stream part
			pr := &utils.CountingReader{R: io.LimitReader(bodyReader, cfg.MaxPartSize)}
			currentApi := GetAPI()

			curPartSize := cfg.MaxPartSize
			if size > 0 && size-totalUploaded < cfg.MaxPartSize {
				curPartSize = size - totalUploaded
			}

			up := uploader.NewUploader(currentApi).
				WithPartSize(uploader.MaximumPartSize).
				WithProgress(uploadProgress{taskID: taskID, totalSize: size, previousSize: totalUploaded, owner: owner}).
				WithThreads(adaptiveThreads(curPartSize, cfg))

			msgID, uploadErr = uploadFilePart(ctx, currentApi, up, pr, partFilename, uniqueFilename, cfg, -1)

			if uploadErr == nil {
				// Successfully uploaded this part
				lastPartSize = pr.N
				totalUploaded += lastPartSize
				uploadedMsgIDs = append(uploadedMsgIDs, msgID)

				remoteParts = append(remoteParts, partResult{
					msgID:    msgID,
					partSize: lastPartSize,
				})
				break // Success, break retry loop
			}

			log.Printf("[RemoteUpload] Part %d attempt %d failed: %v", partIndex+1, attempt, uploadErr)
			time.Sleep(time.Duration(attempt) * time.Second)
		}

		if uploadErr != nil {
			UpdateTask(taskID, "error", 0, "upload_part_failed: "+uploadErr.Error(), "")
			return
		}

		partIndex++

		// Check if we finished
		if size > 0 && totalUploaded >= size {
			break
		}
		if size <= 0 && lastPartSize < cfg.MaxPartSize {
			break
		}
	}

	if uploadScope != "" && currentOverwriteScope(cfg) != uploadScope {
		UpdateTask(taskID, "error", 0, "storage_scope_changed", owner)
		return
	}
	// Metadata and cleanup tickets commit atomically. No old Telegram
	// message is deleted until this transaction returns successfully.
	job, finalizeErr := finalizeUploadMetadata(ctx, uploadMetadata{
		fileID: fileID, oldID: existingID, name: uniqueFilename,
		originalName: filename, owner: owner, path: path, size: totalUploaded,
		parts: remoteParts, storageScope: uploadScope,
	})
	if finalizeErr != nil {
		UpdateTask(taskID, "error", 0, "err_db_finalize: "+finalizeErr.Error(), owner)
		return
	}
	success = true
	if overwrite && existingID > 0 {
		uniqueFilename = filename
	}
	startCommittedCleanup(cfg, job)

	// Note: Remote uploads usually don't have a local file for thumbnail generation
	// unless we download it first. Since this is a streaming upload, we skip local thumb for now.
	// But we signal done so the UI refreshes.
	UpdateTaskWithFileID(taskID, "done", 100, "", fileID, uniqueFilename, owner)
}

// ProcessCompleteUploadSync is the synchronous version for the Upload API.
// ProcessCompleteUploadSync is the synchronous version for the Upload API.
func ProcessCompleteUploadSync(ctx context.Context, filePath, filename, path, mimeType, taskID string, cfg *config.Config, overwrite bool, owner string) (fileID int64, finalName string, err error) {
	return processCompleteUploadSync(ctx, filePath, filename, path, mimeType, taskID, cfg, overwrite, owner, nil, uploadPartsCore)
}

// ProcessFileRequestUpload is a restricted uploader: never recreates a folder,
// overwrites existing files or generates thumbnails from anonymous input.
func ProcessFileRequestUpload(ctx context.Context, filePath, filename, path, mimeType, taskID string, cfg *config.Config, owner string, guard func(*database.WrappedTx) error) (int64, string, error) {
	if guard == nil {
		return 0, "", fmt.Errorf("missing file request guard")
	}
	return processCompleteUploadSync(ctx, filePath, filename, path, mimeType, taskID, cfg, false, owner, guard, uploadPartsCore)
}

// ProcessAuthenticatedDriveUpload is only for Google Drive import after its
// owner, grant, destination and planned filename have been checked. It keeps
// all guarded metadata/send checks and enables bounded image thumbnails from
// the pinned descriptor, unlike anonymous File Request uploads.
func ProcessAuthenticatedDriveUpload(ctx context.Context, filePath, filename, path, mimeType string, cfg *config.Config, owner string, guard func(*database.WrappedTx) error) (int64, string, error) {
	if guard == nil {
		return 0, "", fmt.Errorf("missing authenticated drive guard")
	}
	return processCompleteUploadSyncOptions(ctx, filePath, filename, path, mimeType, "", cfg, false, owner, guard, uploadPartsCore, true)
}

func processCompleteUploadSync(ctx context.Context, filePath, filename, path, mimeType, taskID string, cfg *config.Config, overwrite bool, owner string, guard func(*database.WrappedTx) error, sendParts func(context.Context, io.ReaderAt, int64, string, int, *config.Config, *parallelProgressTracker) ([]partResult, error)) (int64, string, error) {
	return processCompleteUploadSyncOptions(ctx, filePath, filename, path, mimeType, taskID, cfg, overwrite, owner, guard, sendParts, false)
}

func processCompleteUploadSyncOptions(ctx context.Context, filePath, filename, path, mimeType, taskID string, cfg *config.Config, overwrite bool, owner string, guard func(*database.WrappedTx) error, sendParts func(context.Context, io.ReaderAt, int64, string, int, *config.Config, *parallelProgressTracker) ([]partResult, error), authenticatedDrive bool) (fileID int64, finalName string, err error) {
	if authenticatedDrive && (guard == nil || overwrite) {
		return 0, "", fmt.Errorf("invalid authenticated drive upload")
	}
	if taskID != "" {
		var cancel context.CancelFunc
		ctx, cancel = context.WithCancel(ctx)
		TaskMutex.Lock()
		TaskCancels[taskID] = cancel
		TaskMutex.Unlock()
		defer func() {
			TaskMutex.Lock()
			delete(TaskCancels, taskID)
			TaskMutex.Unlock()
			cancel()
		}()
	}

	if guard == nil {
		database.EnsureFoldersExist(path, owner)
	}

	// Wait for a slot in the upload queue
	select {
	case uploadSemaphore <- struct{}{}:
		defer func() { <-uploadSemaphore }()
		staggerUpload(ctx)
	case <-ctx.Done():
		return 0, "", fmt.Errorf("upload cancelled while waiting for queue")
	}

	if err := verifyUploadGuard(ctx, guard); err != nil {
		return 0, "", err
	}
	if cfg == nil || cfg.MaxPartSize <= 0 {
		return 0, "", fmt.Errorf("invalid upload configuration")
	}
	f, fileInfo, err := openUploadDescriptor(filePath, guard != nil)
	if err != nil {
		return 0, "", err
	}
	defer f.Close()
	fileSize := fileInfo.Size()
	if err := verifyWorkerDescriptor(ctx, f, fileInfo); err != nil {
		return 0, "", err
	}
	uploadScope := currentOverwriteScope(cfg)
	// Handle overwriting: identify old record to be replaced later
	var existingID int
	if overwrite {
		database.RODB.QueryRow("SELECT id FROM files WHERE path = ? AND filename = ? AND is_folder = 0 AND owner = ? AND deleted_at IS NULL AND COALESCE(message_id,0)>0", path, filename, owner).Scan(&existingID)
	}

	var uniqueFilename string
	var dbErr error
	if guard != nil {
		if overwrite {
			return 0, "", fmt.Errorf("guarded overwrite forbidden")
		}
		fileID, uniqueFilename, dbErr = reserveGuardedUpload(ctx, guard, filename, path, mimeType, owner, fileSize, authenticatedDrive)
	} else {
		unlockInsert := database.AcquireFileInsertLock(owner, path)
		uniqueFilename = database.GetUniqueFilename(database.RODB, path, filename, false, 0, owner)
		for i := 0; i < 5; i++ {
			fileID, dbErr = database.InsertAndGetID(database.DB,
				"INSERT INTO files (filename, path, size, mime_type, is_folder, owner) VALUES (?, ?, ?, ?, 0, ?)",
				uniqueFilename, path, fileSize, mimeType, owner)
			if dbErr == nil {
				break
			}
			uniqueFilename = database.GetUniqueFilename(database.RODB, path, filename, false, 0, owner)
			time.Sleep(100 * time.Millisecond)
		}
		unlockInsert()
	}
	if dbErr != nil {
		return 0, "", fmt.Errorf("db insert: %w", dbErr)
	}

	success := false
	reservedFileID := fileID
	var uploadedMsgIDs []int
	defer func() {
		if !success {
			if err := discardProvisionalUpload(cfg, uploadScope, reservedFileID, owner, path, uploadedMsgIDs); err != nil {
				log.Printf("[Upload] provisional cleanup retained for review: %v", err)
			}
		}
	}()

	numParts := int((fileSize + cfg.MaxPartSize - 1) / cfg.MaxPartSize)
	if numParts == 0 {
		numParts = 1
	}

	var progressTracker *parallelProgressTracker
	if taskID != "" {
		progressTracker = &parallelProgressTracker{
			taskID:    taskID,
			totalSize: fileSize,
			owner:     owner,
			partSizes: make([]int64, numParts),
		}
	}

	if err := verifyUploadGuard(ctx, guard); err != nil {
		return 0, "", err
	}
	if guard != nil {
		st, statErr := f.Stat()
		if statErr != nil || !guardedSourceRegular(st) || st.Size() != fileSize || !st.ModTime().Equal(fileInfo.ModTime()) {
			return 0, "", fmt.Errorf("guarded upload source changed")
		}
	}
	parts, uploadFailed := sendParts(withUploadGuard(ctx, guard), f, fileSize, uniqueFilename, numParts, cfg, progressTracker)

	for _, p := range parts {
		if p.msgID > 0 {
			uploadedMsgIDs = append(uploadedMsgIDs, p.msgID)
		}
	}

	if uploadFailed != nil {
		return 0, "", fmt.Errorf("upload parallel parts: %w", uploadFailed)
	}

	if uploadScope != "" && currentOverwriteScope(cfg) != uploadScope {
		return 0, "", fmt.Errorf("telegram storage changed during upload")
	}
	// Metadata and cleanup tickets commit atomically. No old Telegram
	// message is deleted until this transaction returns successfully.
	job, finalizeErr := finalizeUploadMetadata(ctx, uploadMetadata{
		fileID: fileID, oldID: existingID, name: uniqueFilename,
		originalName: filename, owner: owner, path: path, size: fileSize,
		parts: parts, storageScope: uploadScope, guard: guard,
	})
	if finalizeErr != nil {
		return 0, "", finalizeErr
	}
	success = true
	if overwrite && existingID > 0 {
		uniqueFilename = filename
	}
	startCommittedCleanup(cfg, job)

	var localThumb *string
	if guard == nil {
		localThumb = utils.CreateLocalThumbnail(filePath, mimeType, cfg.FFMPEGPath)
	} else if authenticatedDrive && verifyUploadGuard(ctx, guard) == nil {
		st, statErr := f.Stat()
		if statErr == nil && guardedSourceRegular(st) && st.Size() == fileSize && st.ModTime().Equal(fileInfo.ModTime()) {
			localThumb, _ = utils.CreateDriveImageThumbnail(f, fileSize, mimeType)
		}
	}
	if localThumb != nil {
		if authenticatedDrive {
			// This is optional post-commit metadata, never another transfer.
			// Do not attach it to a deleted/replaced/moved row or a revoked grant.
			attached := false
			tx, e := database.DB.Beginx()
			if e == nil {
				if ctx.Err() == nil && guard(tx) == nil && len(parts) > 0 {
					result, updateErr := tx.Exec("UPDATE files SET thumb_path = ? WHERE id = ? AND owner = ? AND path = ? AND message_id = ? AND deleted_at IS NULL AND thumb_path IS NULL", *localThumb, fileID, owner, path, parts[0].msgID)
					if updateErr == nil {
						rows, rowErr := result.RowsAffected()
						if rowErr == nil && rows == 1 && tx.Commit() == nil {
							attached = true
						}
					}
				}
				_ = tx.Rollback()
			}
			if !attached {
				// A commit error can be ambiguous. Never remove a thumbnail
				// unless the database positively proves it is unreferenced.
				var refs int
				if database.RODB.Get(&refs, "SELECT COUNT(*) FROM files WHERE thumb_path = ?", *localThumb) == nil && refs == 0 {
					_ = os.Remove(*localThumb)
				}
			}
		} else {
			database.DB.Exec("UPDATE files SET thumb_path = ? WHERE id = ?", *localThumb, fileID)
		}
	}

	return fileID, uniqueFilename, nil
}

func deleteMessagesWithClient(ctx context.Context, api *tg.Client, logGroupID string, msgIDs []int) error {
	peer, err := resolveLogGroup(ctx, api, logGroupID)
	if err != nil {
		return err
	}

	const batchSize = 100
	for i := 0; i < len(msgIDs); i += batchSize {
		end := i + batchSize
		if end > len(msgIDs) {
			end = len(msgIDs)
		}
		batch := msgIDs[i:end]

		switch p := peer.(type) {
		case *tg.InputPeerChannel:
			_, err = api.ChannelsDeleteMessages(ctx, &tg.ChannelsDeleteMessagesRequest{
				Channel: &tg.InputChannel{ChannelID: p.ChannelID, AccessHash: p.AccessHash},
				ID:      batch,
			})
		case *tg.InputPeerChat:
			_, err = api.MessagesDeleteMessages(ctx, &tg.MessagesDeleteMessagesRequest{
				Revoke: true,
				ID:     batch,
			})
		default:
			_, err = api.MessagesDeleteMessages(ctx, &tg.MessagesDeleteMessagesRequest{
				Revoke: true,
				ID:     batch,
			})
		}

		if err != nil {
			return err
		}
	}
	return nil
}

func DeleteMessages(ctx context.Context, cfg *config.Config, msgIDs []int) error {
	if len(msgIDs) == 0 {
		return nil
	}

	// 1. Try deleting using the main user account client
	var lastErr error
	if Client != nil {
		if err := deleteMessagesWithClient(ctx, Client.API(), cfg.LogGroupID, msgIDs); err == nil {
			return nil
		} else {
			lastErr = err
		}
	}

	// 2. Fallback to using the bots in the bot pool (since user client might not have permissions to delete bot messages)
	BotPoolMu.RLock()
	var botClients []*tg.Client
	for _, bot := range BotPool {
		if bot.Client != nil && !bot.Deleted {
			botClients = append(botClients, bot.Client.API())
		}
	}
	BotPoolMu.RUnlock()

	for _, botAPI := range botClients {
		if err := deleteMessagesWithClient(ctx, botAPI, cfg.LogGroupID, msgIDs); err == nil {
			return nil
		} else {
			lastErr = err
		}
	}

	if lastErr != nil {
		return fmt.Errorf("failed to delete messages with all clients: %w", lastErr)
	}
	return fmt.Errorf("no authorized Telegram client available for deletion")
}
func GetActiveTasks(username string) map[string]*UploadStatus {
	return GetTasksForOwner(username, nil)
}

// GetTasksForOwner returns active tasks and terminal snapshots only for IDs
// explicitly requested by the same owner. A missing ID is not a success.
func GetTasksForOwner(username string, known map[string]struct{}) map[string]*UploadStatus {
	var currentScope string
	if database.RODB != nil {
		currentScope, _, _ = database.DriveAccountScope(database.RODB, username)
	}
	TaskMutex.Lock()
	defer TaskMutex.Unlock()

	tasks := make(map[string]*UploadStatus)
	for id, status := range UploadTasks {
		if status.Owner != username {
			continue
		}
		if status.GoogleImport != nil && (currentScope == "" || status.GoogleImport.AccountScope != currentScope) {
			continue
		}
		// Only expose tasks that are still running. Finished tasks linger in
		// memory for an hour (scheduleTaskCleanup), and handing them out here
		// made a fresh page load rehydrate them as if they were in progress.
		switch status.Status {
		case "done", "error", "cancelled":
			if _, requested := known[id]; !requested {
				continue
			}
		}
		// The HTTP response serializes after this mutex is released.
		snapshot := *status
		if status.GoogleImport != nil {
			meta := *status.GoogleImport
			snapshot.GoogleImport = &meta
		}
		tasks[id] = &snapshot
	}
	return tasks
}

func uploadFilePart(ctx context.Context, api *tg.Client, up *uploader.Uploader, r io.Reader, filename, caption string, cfg *config.Config, size int64) (int, error) {
	if err := checkUploadGuard(ctx); err != nil {
		return 0, err
	}
	u := uploader.NewUpload(filename, r, size)
	file, err := up.Upload(ctx, u)
	if err != nil {
		if secs, ok := ParseFloodWait(err); ok {
			MarkBotCooldown(api, secs)
		}
		return 0, err
	}

	if err := checkUploadGuard(ctx); err != nil {
		return 0, err
	}
	sender := message.NewSender(api)
	peer, err := resolveLogGroup(ctx, api, cfg.LogGroupID)
	if err != nil {
		return 0, err
	}

	displayInfo := caption
	if displayInfo == "" {
		displayInfo = filename
	}

	finalCaption := "<b>📄 File:</b> " + displayInfo + "\n\n<b>🚀 Powered by Drive</b>\n<i>Unlimited Cloud Storage via Telegram</i>\n\n🔗 <a href=\"https://github.com/hoanganhblog/drivecloud1\">GitHub Repository</a>"

	docBuilder := message.UploadedDocument(file, html.String(nil, finalCaption)).
		Filename(filename).
		MIME("application/octet-stream")

	if err := checkUploadGuard(ctx); err != nil {
		return 0, err
	}
	res, err := sender.To(peer).Media(ctx, docBuilder)
	if err != nil {
		if secs, ok := ParseFloodWait(err); ok {
			MarkBotCooldown(api, secs)
		}
		return 0, err
	}

	var msgID int
	if updReq, ok := res.(*tg.Updates); ok {
		for _, u := range updReq.Updates {
			if m, ok := u.(*tg.UpdateNewMessage); ok {
				if msg, ok := m.Message.(*tg.Message); ok {
					msgID = msg.ID
					break
				}
			} else if m, ok := u.(*tg.UpdateNewChannelMessage); ok {
				if msg, ok := m.Message.(*tg.Message); ok {
					msgID = msg.ID
					break
				}
			}
		}
	}
	if msgID <= 0 {
		return 0, fmt.Errorf("could not get message ID")
	}
	return msgID, nil
}

func ProcessRemoteUploadSync(ctx context.Context, url, path, taskID string, cfg *config.Config, overwrite bool, owner string) (int64, string, error) {
	if !utils.ValidRemoteHTTPURL(url) || utils.IsPrivateIP(url) {
		return 0, "", fmt.Errorf("remote destination denied")
	}
	ctx, boundCancel := context.WithTimeout(ctx, 48*time.Hour)
	defer boundCancel()
	if taskID != "" {
		var cancel context.CancelFunc
		ctx, cancel = context.WithCancel(ctx)
		TaskMutex.Lock()
		TaskCancels[taskID] = cancel
		TaskMutex.Unlock()
		defer func() {
			TaskMutex.Lock()
			delete(TaskCancels, taskID)
			TaskMutex.Unlock()
			cancel()
		}()
	}

	filename := filepath.Base(url)
	if idx := strings.Index(filename, "?"); idx != -1 {
		filename = filename[:idx]
	}

	UpdateTaskWithFile(taskID, "waiting_slot", 0, "waiting_slot", filename, owner, 0, 0)

	// 1. Wait for a slot in the remote upload queue (HTTP download limit)
	select {
	case globalDownloadSemaphore <- struct{}{}:
		defer func() { <-globalDownloadSemaphore }()
	case <-ctx.Done():
		return 0, "", fmt.Errorf("cancelled while waiting for remote slot")
	}

	client := getRemoteHTTPClient()
	req, err := http.NewRequestWithContext(ctx, "GET", url, nil)
	if err != nil {
		return 0, "", err
	}
	req.Header.Set("User-Agent", "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/120.0.0.0 Safari/537.36")

	resp, err := client.Do(req)
	if err != nil {
		return 0, "", fmt.Errorf("remote connection failed")
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return 0, "", fmt.Errorf("remote server returned status %d", resp.StatusCode)
	}

	size := resp.ContentLength
	filename = filepath.Base(resp.Request.URL.Path)
	if cd := resp.Header.Get("Content-Disposition"); cd != "" {
		if _, params, err := mime.ParseMediaType(cd); err == nil {
			if f, ok := params["filename"]; ok {
				filename = f
			}
		}
	}
	filename = filepath.Base(filename)
	if filename == "" || filename == "." || filename == "/" {
		filename = "downloaded_file"
	}

	mimeType := resp.Header.Get("Content-Type")
	if mimeType == "" {
		mimeType = "application/octet-stream"
	}

	rangeSupport := resp.Header.Get("Accept-Ranges") == "bytes"
	rangeNote := ""
	if !rangeSupport {
		rangeNote = " [No Resume Support]"
	}

	if filepath.Ext(filename) == "" && mimeType != "application/octet-stream" {
		exts, _ := mime.ExtensionsByType(mimeType)
		if len(exts) > 0 {
			filename += exts[0]
		}
	}

	database.EnsureFoldersExist(path, owner)
	if taskID != "" {
		UpdateTask(taskID, "telegram", 0, "waiting_slot"+rangeNote, "")
	}

	// Wait for a slot in the upload queue
	select {
	case uploadSemaphore <- struct{}{}:
		staggerUpload(ctx)
		defer func() { <-uploadSemaphore }()
	case <-ctx.Done():
		return 0, "", fmt.Errorf("cancelled while waiting for upload slot")
	}

	uploadScope := currentOverwriteScope(cfg)
	// Handle overwriting: identify old record to be replaced later
	var existingID int
	if overwrite {
		database.RODB.QueryRow("SELECT id FROM files WHERE path = ? AND filename = ? AND is_folder = 0 AND owner = ? AND deleted_at IS NULL AND COALESCE(message_id,0)>0", path, filename, owner).Scan(&existingID)
	}

	// Serialize filename uniqueness check + DB insert to prevent TOCTOU races.
	unlockInsert := database.AcquireFileInsertLock(owner, path)
	// Keep the original row and reserve a separate provisional name.
	uniqueFilename := database.GetUniqueFilename(database.RODB, path, filename, false, 0, owner)

	var fileID int64
	var dbErr error
	for i := 0; i < 5; i++ {
		fileID, dbErr = database.InsertAndGetID(database.DB,
			"INSERT INTO files (filename, path, size, mime_type, is_folder, owner) VALUES (?, ?, ?, ?, 0, ?)",
			uniqueFilename, path, size, mimeType, owner,
		)
		if dbErr == nil {
			break
		}
		uniqueFilename = database.GetUniqueFilename(database.RODB, path, filename, false, 0, owner)
		time.Sleep(100 * time.Millisecond)
	}
	unlockInsert()

	if dbErr != nil {
		return 0, "", dbErr
	}

	success := false
	var uploadedMsgIDs []int
	defer func() {
		if !success {
			if err := discardProvisionalUpload(cfg, uploadScope, fileID, owner, path, uploadedMsgIDs); err != nil {
				log.Printf("[Upload] provisional cleanup retained for review: %v", err)
			}
		}
	}()

	var bodyReader io.ReadCloser = resp.Body
	defer func() {
		if bodyReader != nil {
			bodyReader.Close()
		}
	}()

	partIndex := 0
	totalUploaded := int64(0)
	var lastPartSize int64

	var remoteParts []partResult

	for {
		partFilename := uniqueFilename
		if size > cfg.MaxPartSize || size == -1 {
			partFilename = fmt.Sprintf("%s.part%d", uniqueFilename, partIndex+1)
		}

		UpdateTask(taskID, "telegram", 0, fmt.Sprintf("uploading_part_%d", partIndex+1), "")

		var msgID int
		var uploadErr error

		// Determine max attempts: reduce if no range support and deep into the file
		maxAttempts := 3
		if !rangeSupport && totalUploaded > 0 {
			maxAttempts = 2
		}

		// Retry loop for each part
		for attempt := 1; attempt <= maxAttempts; attempt++ {
			if ctx.Err() != nil {
				return 0, "", ctx.Err()
			}

			if attempt > 1 {
				if bodyReader != nil {
					bodyReader.Close()
				}

				// Re-connect to source with Range header
				newReq, _ := http.NewRequestWithContext(ctx, "GET", resp.Request.URL.String(), nil)
				newReq.Header.Set("User-Agent", "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/120.0.0.0 Safari/537.36")
				newReq.Header.Set("Range", fmt.Sprintf("bytes=%d-", totalUploaded))

				newResp, err := client.Do(newReq)
				if err != nil {
					uploadErr = err
					time.Sleep(time.Duration(attempt) * time.Second)
					continue
				}

				if newResp.StatusCode == http.StatusOK || newResp.StatusCode == http.StatusPartialContent {
					bodyReader = newResp.Body
					if newResp.StatusCode == http.StatusOK && totalUploaded > 0 {
						// Source doesn't support Range, must discard prefix manually
						io.CopyN(io.Discard, bodyReader, totalUploaded)
					}
				} else {
					newResp.Body.Close()
					uploadErr = fmt.Errorf("remote server status %d on retry", newResp.StatusCode)
					time.Sleep(time.Duration(attempt) * time.Second)
					continue
				}
			}

			// Wrap current stream part
			pr := &utils.CountingReader{R: io.LimitReader(bodyReader, cfg.MaxPartSize)}
			currentApi := GetAPI()

			curPartSize := cfg.MaxPartSize
			if size > 0 && size-totalUploaded < cfg.MaxPartSize {
				curPartSize = size - totalUploaded
			}

			up := uploader.NewUploader(currentApi).
				WithPartSize(uploader.MaximumPartSize).
				WithProgress(uploadProgress{taskID: taskID, totalSize: size, previousSize: totalUploaded, owner: owner}).
				WithThreads(adaptiveThreads(curPartSize, cfg))

			msgID, uploadErr = uploadFilePart(ctx, currentApi, up, pr, partFilename, uniqueFilename, cfg, -1)

			if uploadErr == nil {
				// Successfully uploaded this part
				lastPartSize = pr.N
				totalUploaded += lastPartSize
				uploadedMsgIDs = append(uploadedMsgIDs, msgID)

				remoteParts = append(remoteParts, partResult{
					msgID:    msgID,
					partSize: lastPartSize,
				})
				break // Success, break retry loop
			}

			log.Printf("[RemoteUploadSync] Part %d attempt %d failed: %v", partIndex+1, attempt, uploadErr)
			time.Sleep(time.Duration(attempt) * time.Second)
		}

		if uploadErr != nil {
			return 0, "", fmt.Errorf("upload_part_failed: %w", uploadErr)
		}

		partIndex++

		// Check if we finished
		if size > 0 && totalUploaded >= size {
			break
		}
		if size <= 0 && lastPartSize < cfg.MaxPartSize {
			break
		}
	}

	if uploadScope != "" && currentOverwriteScope(cfg) != uploadScope {
		return 0, "", fmt.Errorf("telegram storage changed during upload")
	}
	// Metadata and cleanup tickets commit atomically. No old Telegram
	// message is deleted until this transaction returns successfully.
	job, finalizeErr := finalizeUploadMetadata(ctx, uploadMetadata{
		fileID: fileID, oldID: existingID, name: uniqueFilename,
		originalName: filename, owner: owner, path: path, size: totalUploaded,
		parts: remoteParts, storageScope: uploadScope,
	})
	if finalizeErr != nil {
		return 0, "", finalizeErr
	}
	success = true
	if overwrite && existingID > 0 {
		uniqueFilename = filename
	}
	startCommittedCleanup(cfg, job)
	return fileID, uniqueFilename, nil
}
