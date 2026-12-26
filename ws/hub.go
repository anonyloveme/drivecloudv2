package ws

import (
	"context"
	"encoding/json"
	"log"
	"net/http"
	"strings"
	"sync"
	"time"

	"telecloud/database"

	"github.com/coder/websocket"
)

type Hub struct {
	clients    map[*client]bool
	broadcast  chan []byte
	register   chan *client
	unregister chan *client
	mu         sync.Mutex
}

type client struct {
	hub                        *Hub
	conn                       *websocket.Conn
	username                   string
	googleScope, googleSession string // internal exact account generation/session, never serialized
}

func NewHub() *Hub {
	return &Hub{
		broadcast:  make(chan []byte),
		register:   make(chan *client),
		unregister: make(chan *client),
		clients:    make(map[*client]bool),
	}
}

func (h *Hub) Run(ctx context.Context) {
	for {
		select {
		case <-ctx.Done():
			return
		case client := <-h.register:
			h.mu.Lock()
			h.clients[client] = true
			h.mu.Unlock()
		case client := <-h.unregister:
			h.mu.Lock()
			if _, ok := h.clients[client]; ok {
				delete(h.clients, client)
				client.conn.Close(websocket.StatusNormalClosure, "")
			}
			h.mu.Unlock()
		case message := <-h.broadcast:
			// message format expected to be handled elsewhere if needed,
			// but we'll focus on the specific TaskUpdate for targeted broadcast
			h.mu.Lock()
			for client := range h.clients {
				client.conn.Write(ctx, websocket.MessageText, message)
			}
			h.mu.Unlock()
		}
	}
}

// BroadcastToUser sends a message only to clients belonging to a specific user.
// The mutex is released before writing to avoid blocking the hub if a client is slow.
func (h *Hub) BroadcastToUser(ctx context.Context, username string, message []byte) {
	h.broadcastToUser(ctx, username, "", message)
}

// Google task events contain private source/destination names. Match the
// incarnation captured at the websocket handshake AND revalidate the session
// and account before sending. Other legacy event types are not changed here.
func (h *Hub) broadcastToUser(ctx context.Context, username, googleScope string, message []byte) {
	// Snapshot the target clients first, then release the lock before writing.
	// This prevents a slow/stalled connection from blocking the entire hub.
	h.mu.Lock()
	var targets []*client
	for c := range h.clients {
		if c.username == username && (googleScope == "" || c.googleScope == googleScope) {
			targets = append(targets, c)
		}
	}
	h.mu.Unlock()

	for _, c := range targets {
		if googleScope != "" && googleSocketScope(c.username, c.googleSession) != googleScope {
			continue
		}
		err := c.conn.Write(ctx, websocket.MessageText, message)
		if err != nil {
			log.Printf("websocket write error for user %s: %v", username, err)
			h.mu.Lock()
			if _, ok := h.clients[c]; ok {
				delete(h.clients, c)
				c.conn.Close(websocket.StatusInternalError, "")
			}
			h.mu.Unlock()
		}
	}
}

var globalHub *Hub
var once sync.Once

// InitHub initialises the singleton hub with the given context.
// Must be called once before any call to GetHub or HandleWebSocket.
// When ctx is cancelled (e.g. on graceful shutdown), the hub goroutine exits.
func InitHub(ctx context.Context) {
	once.Do(func() {
		globalHub = NewHub()
		go globalHub.Run(ctx)
	})
}

func GetHub() *Hub {
	// Fallback: if InitHub was never called, start with background context.
	once.Do(func() {
		globalHub = NewHub()
		go globalHub.Run(context.Background())
	})
	return globalHub
}

func googleSocketScope(username, token string) string {
	if username == "" || token == "" || database.RODB == nil {
		return ""
	}
	tx, err := database.RODB.Beginx()
	if err != nil {
		return ""
	}
	defer tx.Rollback()
	var row struct {
		Username string     `db:"username"`
		Expires  *time.Time `db:"expires_at"`
	}
	if tx.Get(&row, "SELECT username,expires_at FROM sessions WHERE token=?", token) != nil || row.Username != username || row.Expires == nil || !row.Expires.After(time.Now()) {
		return ""
	}
	scope, admin, err := database.DriveAccountScope(tx, username)
	if err != nil {
		return ""
	}
	if !admin {
		var force bool
		if tx.Get(&force, "SELECT force_password_change FROM child_accounts WHERE username=?", username) != nil || force {
			return ""
		}
	}
	return scope
}
func HandleWebSocket(w http.ResponseWriter, r *http.Request, username string) {
	siteURL := strings.TrimRight(database.GetSetting("site_url"), "/")
	origin := r.Header.Get("Origin")

	if siteURL != "" && origin != "" {
		originHost := origin
		if idx := strings.Index(origin, "://"); idx != -1 {
			originHost = origin[idx+3:]
		}
		siteHost := siteURL
		if idx := strings.Index(siteURL, "://"); idx != -1 {
			siteHost = siteURL[idx+3:]
		}
		if !strings.EqualFold(originHost, siteHost) {
			http.Error(w, "Forbidden: origin mismatch", http.StatusForbidden)
			return
		}
	}

	c, err := websocket.Accept(w, r, &websocket.AcceptOptions{
		InsecureSkipVerify: false,
	})
	if err != nil {
		log.Printf("websocket accept error: %v", err)
		return
	}

	hub := GetHub()
	cl := &client{hub: hub, conn: c, username: username}
	if cookie, e := r.Cookie("session_token"); e == nil {
		if scope := googleSocketScope(username, cookie.Value); scope != "" {
			cl.googleScope, cl.googleSession = scope, cookie.Value
		}
	}
	hub.register <- cl

	// Keep connection alive and handle disconnection
	ctx := r.Context()

	// Ping every 30s to keep connection alive through idle-killing proxies/firewalls.
	// This is critical for long uploads (large files waiting in semaphore queue).
	go func() {
		ticker := time.NewTicker(30 * time.Second)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				if err := c.Ping(ctx); err != nil {
					return
				}
			}
		}
	}()

	for {
		_, _, err := c.Read(ctx)
		if err != nil {
			hub.unregister <- cl
			break
		}
	}
}

type GoogleImportProgress struct {
	AccountScope        string `json:"-"` // immutable account incarnation, internal only
	Revision            int64  `json:"revision"`
	PlanReady           bool   `json:"plan_ready"`
	Finished            bool   `json:"finished"`
	SourceName          string `json:"source_name,omitempty"`
	SourceKind          string `json:"source_kind,omitempty"`
	PlannedItems        int    `json:"planned_items"`
	PlannedFiles        int    `json:"planned_files"`
	PlannedFolders      int    `json:"planned_folders"`
	CompletedItems      int    `json:"completed_items"`
	ImportedFiles       int    `json:"imported_files"`
	CreatedFolders      int    `json:"created_folders"`
	SkippedItems        int    `json:"skipped_items"`
	FailedItems         int    `json:"failed_items"`
	KnownBytes          int64  `json:"known_bytes"`
	UnknownSizes        int    `json:"unknown_sizes"`
	DestinationReady    bool   `json:"destination_ready"`
	DestinationPath     string `json:"destination_path,omitempty"`
	DestinationFolderID int64  `json:"-"`
}

type TaskUpdate struct {
	GoogleImport  *GoogleImportProgress `json:"google_import,omitempty"`
	TaskID        string                `json:"task_id"`
	Status        string                `json:"status"`
	Phase         string                `json:"phase,omitempty"`
	Progress      float64               `json:"progress"`
	Percent       int                   `json:"percent"`
	Message       string                `json:"message,omitempty"`
	Filename      string                `json:"filename,omitempty"`
	Size          int64                 `json:"size,omitempty"`
	UploadedBytes int64                 `json:"uploaded_bytes,omitempty"`
	Speed         int64                 `json:"speed,omitempty"`
	ETA           int                   `json:"eta,omitempty"`
}

func BroadcastTaskUpdate(owner, taskID, status string, percent int, msg string, filename string, size int64, uploadedBytes int64, speed int64, eta int, google ...*GoogleImportProgress) {
	phase := status
	switch status {
	case "telegram":
		phase = "telegram_upload"
	case "downloading":
		phase = "remote_download"
	case "uploading_to_server":
		phase = "server_upload"
	}

	progress := float64(percent)
	if status == "done" {
		progress = 100
	} else if size > 0 {
		progress = (float64(uploadedBytes) / float64(size)) * 100
	}

	update := TaskUpdate{
		TaskID:        taskID,
		Status:        status,
		Phase:         phase,
		Progress:      progress,
		Percent:       percent,
		Message:       msg,
		Filename:      filename,
		Size:          size,
		UploadedBytes: uploadedBytes,
		Speed:         speed,
		ETA:           eta,
	}
	if len(google) > 0 && google[0] != nil {
		meta := *google[0]
		update.GoogleImport = &meta
	}
	data, err := json.Marshal(update)
	if err != nil {
		log.Printf("json marshal error: %v", err)
		return
	}

	// Never fan a task update out to every connected client: task events
	// contain filenames and sizes, so a task whose owner is unknown simply has
	// no recipient instead of leaking to other accounts.
	if owner == "" {
		return
	}

	// Targeted broadcast
	if update.GoogleImport != nil {
		// Never downgrade private Google events to username-only broadcast.
		if scope := update.GoogleImport.AccountScope; scope != "" {
			go GetHub().broadcastToUser(context.Background(), owner, scope, data)
		}
		return
	}
	go GetHub().BroadcastToUser(context.Background(), owner, data)
}
