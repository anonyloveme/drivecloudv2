package tgclient

import (
	"context"
	"fmt"
	"io"
	"mime"
	"net/http"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"telecloud/config"
	"telecloud/database"

	"github.com/gotd/td/tg"
)

func init() {
	go func() {
		ticker := time.NewTicker(30 * time.Minute)
		for now := range ticker.C {
			ordinaryLocations.expire(now)
		}
	}()
}

type cachedLocation struct {
	loc       tg.InputFileLocationClass
	api       *tg.Client // Store the API client that resolved this location
	expiresAt time.Time
}

type tgFileReader struct {
	ctx             context.Context
	cancel          context.CancelFunc
	api             *tg.Client
	loc             tg.InputFileLocationClass
	scope           *ordinaryReadScope
	archiveIdentity ArchiveCacheIdentity
	size            int64
	offset          int64

	// Current chunk (served synchronously)
	chunkData   []byte
	chunkOffset int64

	// Prefetch buffer
	prefetchChunks map[int64][]byte // offset → prefetched chunk data
	prefetchMu     sync.Mutex
	prefetchSem    chan struct{} // capacity 1: ensures only one prefetch goroutine at a time
}

func (r *tgFileReader) Close() error {
	if r.cancel != nil {
		r.cancel()
	}
	return nil
}

func (r *tgFileReader) Read(p []byte) (int, error) {
	if err := r.ctx.Err(); err != nil {
		return 0, err
	}
	if !r.scope.still() {
		return 0, errOrdinaryScopeChanged
	}
	if r.offset >= r.size {
		return 0, io.EOF
	}

	const chunkSize = int64(1024 * 1024)

	// If we have no data or the current offset is outside our cached chunk, load it
	if r.chunkData == nil || r.offset < r.chunkOffset || r.offset >= r.chunkOffset+int64(len(r.chunkData)) {
		chunkStart := (r.offset / chunkSize) * chunkSize

		// Try to get the chunk from the prefetch buffer
		r.prefetchMu.Lock()
		if data, ok := r.prefetchChunks[chunkStart]; ok {
			if r.offset >= chunkStart+int64(len(data)) {
				delete(r.prefetchChunks, chunkStart)
				r.prefetchMu.Unlock()
				return 0, io.ErrUnexpectedEOF
			}
			r.chunkData = data
			r.chunkOffset = chunkStart
			delete(r.prefetchChunks, chunkStart)
			r.prefetchMu.Unlock()
		} else {
			r.prefetchMu.Unlock()
			// Fallback: synchronous fetch with retries
			data, err := r.fetchChunk(r.api, chunkStart, chunkSize)
			if err != nil {
				return 0, err
			}
			if r.offset >= chunkStart+int64(len(data)) {
				return 0, io.ErrUnexpectedEOF
			}
			r.chunkData = data
			r.chunkOffset = chunkStart
		}
	}

	// A group/account change cannot cause even a previously prefetched buffer
	// to be returned by a stale reader after its scope has been invalidated.
	if !r.scope.still() {
		return 0, errOrdinaryScopeChanged
	}
	inChunkOffset := r.offset - r.chunkOffset
	n := copy(p, r.chunkData[inChunkOffset:])
	if !r.scope.still() {
		clear(p[:n])
		return 0, errOrdinaryScopeChanged
	}
	r.offset += int64(n)

	// Trigger prefetch for the NEXT chunk when we reach the midpoint of current chunk.
	// Uses a different bot than the sync fallback to spread rate-limit across sessions.
	if inChunkOffset >= int64(len(r.chunkData))/2 {
		r.triggerPrefetch(r.chunkOffset+chunkSize, chunkSize)
	}

	return n, nil
}

// triggerPrefetch launches a single background goroutine to fetch the next chunk
// using a different bot than the synchronous fallback path. This spreads the
// Telegram rate-limit across sessions without overwhelming a single DC.
func (r *tgFileReader) triggerPrefetch(offset int64, limit int64) {
	if offset >= r.size {
		return
	}

	r.prefetchMu.Lock()
	// Already prefetched or being prefetched
	if _, exists := r.prefetchChunks[offset]; exists {
		r.prefetchMu.Unlock()
		return
	}
	r.prefetchMu.Unlock()

	// Non-blocking: if a prefetch is already running, skip
	select {
	case r.prefetchSem <- struct{}{}:
	default:
		return
	}

	go func() {
		defer func() { <-r.prefetchSem }()

		// Use a different bot than the one used for sync fallback
		fetchAPI := r.scope.nextAPI()
		if fetchAPI == nil {
			return
		}
		data, err := r.fetchChunk(fetchAPI, offset, limit)
		if err != nil {
			return
		}

		r.prefetchMu.Lock()
		r.prefetchChunks[offset] = data
		r.prefetchMu.Unlock()
	}()
}

func (r *tgFileReader) fetchChunk(api *tg.Client, offset int64, limit int64) ([]byte, error) {
	if !r.scope.still() || !r.scope.contains(api) {
		return nil, errOrdinaryScopeChanged
	}
	req := &tg.UploadGetFileRequest{
		Precise:  true,
		Location: r.loc,
		Offset:   offset,
		Limit:    int(limit),
	}

	var res tg.UploadFileClass
	var err error
	for attempt := 0; attempt < 3; attempt++ {
		if !r.scope.still() {
			return nil, errOrdinaryScopeChanged
		}
		res, err = api.UploadGetFile(r.ctx, req)
		if !r.scope.still() {
			return nil, errOrdinaryScopeChanged
		}
		if err == nil {
			// Check for incomplete reads (less bytes than requested limit and not EOF)
			if fileObj, ok := res.(*tg.UploadFile); ok {
				if len(fileObj.Bytes) < int(limit) && offset+int64(len(fileObj.Bytes)) < r.size {
					err = fmt.Errorf("incomplete read from telegram: got %d bytes, expected %d", len(fileObj.Bytes), limit)
					// Sleep briefly and retry
					select {
					case <-time.After(time.Duration(attempt+1) * 500 * time.Millisecond):
						continue
					case <-r.ctx.Done():
						return nil, r.ctx.Err()
					}
				}
			}
			break
		}
		if r.ctx.Err() != nil {
			return nil, r.ctx.Err()
		}
		errStr := err.Error()
		if strings.Contains(errStr, "FLOOD_WAIT") || strings.Contains(errStr, "TIMEOUT") || strings.Contains(errStr, "RPC_CALL_FAIL") {
			waitDuration := time.Duration(attempt+1) * 2 * time.Second
			if strings.Contains(errStr, "FLOOD_WAIT_") {
				parts := strings.Split(errStr, "FLOOD_WAIT_")
				if len(parts) > 1 {
					if secs, e := fmt.Sscanf(parts[1], "%d", new(int)); e == nil && secs > 0 {
						waitDuration = time.Duration(secs) * time.Second
					}
				}
			}
			select {
			case <-time.After(waitDuration):
				continue
			case <-r.ctx.Done():
				return nil, r.ctx.Err()
			}
		}
		select {
		case <-time.After(time.Duration(attempt+1) * time.Second):
		case <-r.ctx.Done():
			return nil, r.ctx.Err()
		}
	}
	if err != nil {
		return nil, err
	}

	switch result := res.(type) {
	case *tg.UploadFile:
		if len(result.Bytes) == 0 && offset < r.size {
			return nil, fmt.Errorf("unexpected end of file from telegram at offset %d (expected %d)", offset, r.size)
		}
		return result.Bytes, nil
	case *tg.UploadFileCDNRedirect:
		return nil, fmt.Errorf("CDN redirect not supported")
	default:
		return nil, fmt.Errorf("unexpected type %T", res)
	}
}

func (r *tgFileReader) Seek(offset int64, whence int) (int64, error) {
	if !r.scope.still() {
		return 0, errOrdinaryScopeChanged
	}
	var newOffset int64
	switch whence {
	case io.SeekStart:
		newOffset = offset
	case io.SeekCurrent:
		newOffset = r.offset + offset
	case io.SeekEnd:
		newOffset = r.size + offset
	}
	if newOffset < 0 {
		newOffset = 0
	}
	if newOffset > r.size {
		newOffset = r.size
	}
	if newOffset != r.offset {
		r.offset = newOffset
		// Invalidate prefetch buffer and current chunk on seek
		r.prefetchMu.Lock()
		r.prefetchChunks = make(map[int64][]byte)
		r.prefetchMu.Unlock()
		r.chunkData = nil
		r.chunkOffset = 0
	}
	return r.offset, nil
}

// StreamContentType describes the stored container. Relabeling Matroska as
// MP4/WebM cannot transcode its bytes or make unsupported codecs playable.
func StreamContentType(file database.File) string {
	if file.MimeType != nil {
		if value, params, err := mime.ParseMediaType(*file.MimeType); err == nil && strings.Contains(value, "/") && value != "application/octet-stream" {
			if formatted := mime.FormatMediaType(value, params); formatted != "" {
				return formatted
			}
		}
	}
	switch strings.ToLower(filepath.Ext(file.Filename)) {
	case ".mp4", ".m4v":
		return "video/mp4"
	case ".webm":
		return "video/webm"
	case ".mkv":
		return "video/x-matroska"
	case ".avi":
		return "video/x-msvideo"
	case ".mov":
		return "video/quicktime"
	case ".flv":
		return "video/x-flv"
	case ".wmv":
		return "video/x-ms-wmv"
	case ".mp3":
		return "audio/mpeg"
	case ".ogg", ".opus":
		return "audio/ogg"
	case ".wav":
		return "audio/wav"
	case ".flac":
		return "audio/flac"
	case ".aac":
		return "audio/aac"
	case ".m4a":
		return "audio/mp4"
	case ".wma":
		return "audio/x-ms-wma"
	case ".pdf":
		return "application/pdf"
	case ".epub":
		return "application/epub+zip"
	}
	if value := mime.TypeByExtension(filepath.Ext(file.Filename)); value != "" {
		return value
	}
	return "application/octet-stream"
}

// Do not publish a 200/206 until the first body write succeeds in obtaining
// bytes from the storage reader. A later interruption can still terminate a
// response already committed: its status cannot be retroactively changed.
type mediaResponseWriter struct {
	http.ResponseWriter
	status    int
	committed bool
}

func (w *mediaResponseWriter) WriteHeader(status int) {
	if w.status == 0 {
		w.status = status
	}
}
func (w *mediaResponseWriter) commit() {
	if !w.committed {
		w.committed = true
		if w.status == 0 {
			w.status = http.StatusOK
		}
		if w.Header().Get("Cache-Control") == "" {
			w.Header().Set("Cache-Control", "private, no-store")
		}
		w.ResponseWriter.WriteHeader(w.status)
	}
}
func (w *mediaResponseWriter) Write(p []byte) (int, error) {
	if len(p) == 0 {
		return 0, nil
	}
	w.commit()
	return w.ResponseWriter.Write(p)
}

type mediaReadObserver struct {
	io.ReadSeeker
	readError error
}

func (r *mediaReadObserver) Read(p []byte) (int, error) {
	n, err := r.ReadSeeker.Read(p)
	if err != nil {
		r.readError = err
	}
	return n, err
}

func ServeTelegramFile(c *http.Request, w http.ResponseWriter, file database.File, cfg *config.Config) error {
	// In particular, do not construct a lazy multipart reader against a
	// disconnected Telegram client and end up panicking during its first Read.
	if cfg == nil || !IsSystemReady() || !IsRunning() || !IsAuthorized() {
		return fmt.Errorf("media_storage_unavailable")
	}
	reader, err := GetTelegramFileReader(c.Context(), file, cfg)
	if err != nil {
		return err
	}
	defer reader.Close()
	return serveOpenedTelegramFile(c, w, file, reader)
}

func serveOpenedTelegramFile(c *http.Request, w http.ResponseWriter, file database.File, reader io.ReadSeeker) error {
	w.Header().Set("Accept-Ranges", "bytes")
	// Browser cache must never replay an authenticated response after switching
	// accounts or revoking a share. Range/seek works without reusable caches.
	if w.Header().Get("Cache-Control") == "" {
		w.Header().Set("Cache-Control", "private, no-store")
	}
	w.Header().Set("X-Accel-Buffering", "no")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	if w.Header().Get("Content-Type") == "" {
		w.Header().Set("Content-Type", StreamContentType(file))
	}
	if w.Header().Get("Content-Disposition") == "" {
		disposition := mime.FormatMediaType("inline", map[string]string{"filename": file.Filename})
		if disposition == "" {
			disposition = "inline"
		}
		w.Header().Set("Content-Disposition", disposition)
	}
	deferred := &mediaResponseWriter{ResponseWriter: w}
	observed := &mediaReadObserver{ReadSeeker: reader}
	http.ServeContent(deferred, c, file.Filename, file.CreatedAt, observed)
	if !deferred.committed && deferred.status >= 200 && deferred.status < 300 && observed.readError != nil {
		// No body was served; discard pending success metadata. The HTTP
		// handler can now return a truthful sanitized storage-unavailable status.
		for _, name := range []string{"Content-Length", "Content-Range", "Content-Disposition", "Content-Type", "Last-Modified", "ETag"} {
			w.Header().Del(name)
		}
		return fmt.Errorf("media_storage_read_failed")
	}
	deferred.commit()
	return nil
}

func GetTelegramFileReader(ctx context.Context, file database.File, cfg *config.Config) (io.ReadSeekCloser, error) {
	// All callers must already resolve an authorized owner/file. Do not reuse
	// cache locations on behalf of an unowned or structurally invalid row.
	if file.ID <= 0 || file.Owner == "" || file.IsFolder || file.Size < 0 {
		return nil, fmt.Errorf("invalid_file_reference")
	}
	scope, e := bindOrdinaryReadScope(cfg)
	if e != nil {
		return nil, e
	}
	parts, e := database.GetFileParts(file.ID)
	if e != nil {
		return nil, e
	}
	if len(parts) > 1 {
		// Validate the referenced parts, then pin them to the same immutable
		// scope for this entire reader. Never rebind a later part to a new group.
		var total int64
		for i, part := range parts {
			if part.FileID != file.ID || part.MessageID <= 0 || part.Size <= 0 || part.Size > file.Size-total || (i > 0 && part.PartIndex <= parts[i-1].PartIndex) {
				return nil, fmt.Errorf("invalid_file_parts")
			}
			total += part.Size
		}
		if total != file.Size {
			return nil, fmt.Errorf("invalid_file_parts")
		}
		ctx, cancel := context.WithCancel(ctx)
		return &multiPartReader{ctx: ctx, cancel: cancel, parts: parts, size: file.Size, scope: scope, archiveIdentity: archiveIdentityForFile(scope, file), owner: file.Owner, fileID: file.ID}, nil
	}
	if file.MessageID == nil || *file.MessageID <= 0 {
		return nil, fmt.Errorf("file has no message ID")
	}
	return getSinglePartReader(ctx, *file.MessageID, file.Size, scope, file.ID, file.Owner)
}

var getSinglePartReader = func(ctx context.Context, msgID int, size int64, scope *ordinaryReadScope, fileID int, owner string) (io.ReadSeekCloser, error) {
	if !scope.still() || msgID <= 0 || size < 0 || fileID <= 0 || owner == "" {
		return nil, errOrdinaryScopeChanged
	}
	ctx, cancel := context.WithCancel(ctx)
	key := ordinaryLocationKey{scope: scope.key, owner: owner, fileID: fileID, messageID: msgID, size: size}
	if cached := ordinaryLocations.get(key, time.Now()); cached != nil && scope.contains(cached.api) && scope.still() {
		return &tgFileReader{ctx: ctx, cancel: cancel, api: cached.api, loc: cached.loc, scope: scope, archiveIdentity: archiveIdentity(scope, owner, fileID, msgID, size), size: size, prefetchChunks: make(map[int64][]byte), prefetchSem: make(chan struct{}, 1)}, nil
	}
	// Resolve only the pinned configured peer, through a pinned client.
	resolve := func(targetApi *tg.Client) (tg.InputFileLocationClass, error) {
		if !scope.still() || !scope.contains(targetApi) {
			return nil, errOrdinaryScopeChanged
		}
		peer, err := resolveLogGroup(ctx, targetApi, scope.key.config.group)
		if err != nil {
			return nil, err
		}
		if !scope.still() || !scope.key.peer.matchesResolved(peer) {
			return nil, errOrdinaryScopeChanged
		}

		var msgs tg.MessageClassArray
		if channel, ok := peer.(*tg.InputPeerChannel); ok {
			res, err := targetApi.ChannelsGetMessages(ctx, &tg.ChannelsGetMessagesRequest{
				Channel: &tg.InputChannel{
					ChannelID:  channel.ChannelID,
					AccessHash: channel.AccessHash,
				},
				ID: []tg.InputMessageClass{&tg.InputMessageID{ID: msgID}},
			})
			if err != nil {
				return nil, err
			}
			switch m := res.(type) {
			case *tg.MessagesMessages:
				msgs = m.Messages
			case *tg.MessagesMessagesSlice:
				msgs = m.Messages
			case *tg.MessagesChannelMessages:
				msgs = m.Messages
			}
		} else {
			res, err := targetApi.MessagesGetMessages(ctx, []tg.InputMessageClass{&tg.InputMessageID{ID: msgID}})
			if err != nil {
				return nil, err
			}
			switch m := res.(type) {
			case *tg.MessagesMessages:
				msgs = m.Messages
			case *tg.MessagesMessagesSlice:
				msgs = m.Messages
			case *tg.MessagesChannelMessages:
				msgs = m.Messages
			}
		}

		if !scope.still() {
			return nil, errOrdinaryScopeChanged
		}
		msg, err := exactOrdinaryReadMessage(msgs, scope.key.peer, msgID)
		if err != nil {
			return nil, err
		}

		if docMedia, ok := msg.Media.(*tg.MessageMediaDocument); ok && docMedia != nil {
			doc, ok := docMedia.Document.(*tg.Document)
			if !ok || doc == nil || doc.ID <= 0 {
				return nil, fmt.Errorf("document is empty")
			}
			if doc.Size != size {
				return nil, fmt.Errorf("document_size_mismatch")
			}
			return doc.AsInputDocumentFileLocation(), nil
		}

		if photoMedia, ok := msg.Media.(*tg.MessageMediaPhoto); ok && photoMedia != nil {
			photo, ok := photoMedia.Photo.(*tg.Photo)
			if !ok || photo == nil || photo.ID <= 0 {
				return nil, fmt.Errorf("photo is empty")
			}
			// Find the best photo size available (largest w/h/size)
			var bestSizeClass tg.PhotoSizeClass
			var maxArea int
			for _, sz := range photo.Sizes {
				switch s := sz.(type) {
				case *tg.PhotoSize:
					area := s.W * s.H
					if area > maxArea {
						maxArea = area
						bestSizeClass = sz
					}
				case *tg.PhotoSizeProgressive:
					area := s.W * s.H
					if area > maxArea {
						maxArea = area
						bestSizeClass = sz
					}
				case *tg.PhotoCachedSize:
					area := s.W * s.H
					if area > maxArea {
						maxArea = area
						bestSizeClass = sz
					}
				}
			}

			if bestSizeClass == nil && len(photo.Sizes) > 0 {
				bestSizeClass = photo.Sizes[len(photo.Sizes)-1]
			}

			if bestSizeClass == nil {
				return nil, fmt.Errorf("no valid photo sizes found")
			}

			return &tg.InputPhotoFileLocation{
				ID:            photo.ID,
				AccessHash:    photo.AccessHash,
				FileReference: photo.FileReference,
				ThumbSize:     bestSizeClass.GetType(),
			}, nil
		}

		return nil, fmt.Errorf("media type not supported for download: %T", msg.Media)
	}

	api := scope.nextAPI()
	if api == nil {
		cancel()
		return nil, errOrdinaryScopeChanged
	}
	loc, err := resolve(api)

	// Fallback only to the same verified scope's main client.
	if err != nil && api != scope.mainAPI && scope.still() {
		// Only retry for specific "not found" or "no media" errors which usually indicate permission issues in bot pool
		errStr := err.Error()
		if strings.Contains(errStr, "not found") || strings.Contains(errStr, "no media") {
			mainApi := scope.mainAPI
			if locRetry, errRetry := resolve(mainApi); errRetry == nil {
				api = mainApi
				loc = locRetry
				err = nil
			}
		}
	}

	if err != nil {
		cancel()
		return nil, err
	}

	// The active generation check and scoped cache insertion both reject a
	// late response after stop/reconfigure, even if an old RPC completed.
	if !scope.still() || !ordinaryLocations.put(key, &cachedLocation{loc: loc, api: api, expiresAt: time.Now().Add(time.Hour)}) {
		cancel()
		return nil, errOrdinaryScopeChanged
	}

	reader := &tgFileReader{
		ctx:             ctx,
		cancel:          cancel,
		api:             api,
		loc:             loc,
		scope:           scope,
		archiveIdentity: archiveIdentity(scope, owner, fileID, msgID, size),
		size:            size,
		prefetchChunks:  make(map[int64][]byte),
		prefetchSem:     make(chan struct{}, 1),
	}

	return reader, nil
}

type multiPartReader struct {
	ctx             context.Context
	cancel          context.CancelFunc
	parts           []database.FilePart
	size            int64
	offset          int64
	scope           *ordinaryReadScope
	archiveIdentity ArchiveCacheIdentity
	owner           string
	fileID          int

	currentReader        io.ReadSeekCloser
	currentIndex         int
	currentPartRemaining int64 // bytes left in current part before EOF

	// Pre-initialized next part reader (avoids gap between parts)
	mu              sync.Mutex
	nextReader      io.ReadSeekCloser
	nextPartIndex   int
	nextInitialized bool
}

func (r *multiPartReader) Close() error {
	if r.currentReader != nil {
		r.currentReader.Close()
	}

	r.mu.Lock()
	if r.nextReader != nil {
		r.nextReader.Close()
		r.nextReader = nil
	}
	r.nextPartIndex = -1
	r.nextInitialized = true // Prevent spawning any new prefetching
	r.mu.Unlock()

	if r.cancel != nil {
		r.cancel()
	}
	return nil
}

func (r *multiPartReader) Read(p []byte) (int, error) {
	if err := r.ctx.Err(); err != nil {
		return 0, err
	}
	if !r.scope.still() {
		return 0, errOrdinaryScopeChanged
	}
	if r.offset >= r.size {
		return 0, io.EOF
	}

	for {
		if r.currentReader == nil {
			// Use pre-initialized nextReader if available and matches
			r.mu.Lock()
			nextReader := r.nextReader
			nextPartIdx := r.nextPartIndex
			r.nextReader = nil
			r.nextInitialized = false
			r.mu.Unlock()

			if nextReader != nil && nextPartIdx == r.currentIndex {
				r.currentReader = nextReader
				r.currentPartRemaining = r.parts[r.currentIndex].Size
			} else {
				if nextReader != nil {
					nextReader.Close()
				}

				// Find which part contains the current offset
				var partStart int64
				found := false
				for i, part := range r.parts {
					if r.offset < partStart+part.Size {
						r.currentIndex = i
						reader, err := getSinglePartReader(r.ctx, part.MessageID, part.Size, r.scope, r.fileID, r.owner)
						if err != nil {
							return 0, err
						}
						relOffset := r.offset - partStart
						if relOffset > 0 {
							if _, err = reader.Seek(relOffset, io.SeekStart); err != nil {
								return 0, err
							}
						}
						r.currentReader = reader
						r.currentPartRemaining = part.Size - relOffset
						found = true
						break
					}
					partStart += part.Size
				}
				if !found {
					return 0, io.EOF
				}
			}
		}

		n, err := r.currentReader.Read(p)
		if n > 0 {
			if !r.scope.still() {
				clear(p[:n])
				return 0, errOrdinaryScopeChanged
			}
			r.offset += int64(n)
			r.currentPartRemaining -= int64(n)

			// Pre-initialize next part reader when approaching end of current part.
			// This eliminates the gap between parts by resolving the next message
			// location and prefetching its first chunk while we still have data to serve.
			const prefetchThreshold = int64(2 * 1024 * 1024) // 2MB
			nextIdx := r.currentIndex + 1

			r.mu.Lock()
			shouldPrefetch := !r.nextInitialized && r.currentPartRemaining <= prefetchThreshold && nextIdx < len(r.parts)
			if shouldPrefetch {
				r.nextInitialized = true
				r.nextPartIndex = nextIdx
				nextPart := r.parts[nextIdx]
				r.mu.Unlock()

				go func() {
					reader, err := getSinglePartReader(r.ctx, nextPart.MessageID, nextPart.Size, r.scope, r.fileID, r.owner)

					r.mu.Lock()
					defer r.mu.Unlock()

					// Check if reader has been closed/cancelled in the meantime
					if r.ctx.Err() != nil {
						if err == nil && reader != nil {
							reader.Close()
						}
						return
					}

					// Check if the user has seeked away to a different part index
					if r.nextPartIndex != nextIdx {
						if err == nil && reader != nil {
							reader.Close()
						}
						return
					}

					if err == nil {
						r.nextReader = reader
					} else {
						// Allow retry on error
						r.nextInitialized = false
					}
				}()
			} else {
				r.mu.Unlock()
			}

			return n, nil
		}
		if err == io.EOF {
			r.currentReader.Close()
			r.currentReader = nil
			r.currentIndex++
			r.currentPartRemaining = 0
			if r.currentIndex >= len(r.parts) {
				return 0, io.EOF
			}
			continue
		}
		return n, err
	}
}

func (r *multiPartReader) Seek(offset int64, whence int) (int64, error) {
	if !r.scope.still() {
		return 0, errOrdinaryScopeChanged
	}
	var newOffset int64
	switch whence {
	case io.SeekStart:
		newOffset = offset
	case io.SeekCurrent:
		newOffset = r.offset + offset
	case io.SeekEnd:
		newOffset = r.size + offset
	}

	if newOffset < 0 {
		newOffset = 0
	}
	if newOffset > r.size {
		newOffset = r.size
	}

	if newOffset != r.offset {
		r.offset = newOffset
		if r.currentReader != nil {
			r.currentReader.Close()
			r.currentReader = nil
		}

		r.mu.Lock()
		if r.nextReader != nil {
			r.nextReader.Close()
			r.nextReader = nil
		}
		// Reset state so prefetching can trigger for the new part
		r.nextPartIndex = -1
		r.nextInitialized = false
		r.mu.Unlock()
	}
	return r.offset, nil
}
