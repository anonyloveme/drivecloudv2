// Package remoteworker is an application-side, typed client for an independently
// attested worker supervisor. It has no executable fallback or public HTTP dial.
package remoteworker

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"time"
	"unicode"
)

type Kind string

const (
	MediaInfo     Kind  = "media_info"
	MediaDownload Kind  = "media_download"
	Torrent       Kind  = "torrent"
	MaxFiles            = 10000
	MaxBytes      int64 = 1 << 40
)

var (
	ErrUnavailable = errors.New("worker_isolation_unavailable")
	ErrUnknown     = errors.New("worker_result_unknown")
	ErrDenied      = errors.New("worker_request_denied")
	// A definite broker denial; wraps ErrDenied so durable admission never retries it.
	ErrUnsupportedCookieTarget = fmt.Errorf("unsupported_cookie_target: %w", ErrDenied)
	ErrNotFound                = errors.New("worker_admission_missing")
	ErrInvalid                 = errors.New("invalid_worker_result")
	idPattern                  = regexp.MustCompile("^[a-f0-9]{32}$")
	ownerPattern               = regexp.MustCompile("^[a-f0-9]{64}$")
	formatPattern              = regexp.MustCompile("^[A-Za-z0-9_.-]{1,80}$")
	digestPattern              = regexp.MustCompile("^[a-f0-9]{64}$")
)

type Capabilities struct {
	Protocol         int  `json:"protocol"`
	DurableAdmission bool `json:"durable_admission"`
	MediaInfo        bool `json:"media_info"`
	MediaDownload    bool `json:"media_download"`
	Torrent          bool `json:"torrent"`
	ArtifactExport   bool `json:"artifact_export"`
	TorrentUpload    bool `json:"torrent_upload"`
	OwnerCookies     bool `json:"owner_cookies"`
}

func (c Capabilities) MediaReady() bool {
	return c.Protocol == 1 && c.DurableAdmission && c.MediaInfo && c.MediaDownload && c.ArtifactExport
}
func (c Capabilities) TorrentReady() bool {
	return c.Protocol == 1 && c.DurableAdmission && c.Torrent && c.ArtifactExport
}

type Request struct {
	AdmissionID    string `json:"admission_id"`
	Kind           Kind   `json:"kind"`
	Target         string `json:"target"`
	FormatID       string `json:"format_id,omitempty"`
	InfoJobID      string `json:"info_job_id,omitempty"`
	DownloadType   string `json:"download_type,omitempty"`
	TorrentInputID string `json:"torrent_input_id,omitempty"`
	CookieInputID  string `json:"cookie_input_id,omitempty"`
}
type Format struct {
	ID          string  `json:"id"`
	Ext         string  `json:"ext"`
	Height      int     `json:"height,omitempty"`
	ApproxBytes int64   `json:"approx_bytes,omitempty"`
	VideoCodec  string  `json:"video_codec,omitempty"`
	AudioCodec  string  `json:"audio_codec,omitempty"`
	FPS         float64 `json:"fps,omitempty"`
}
type Artifact struct {
	Path   string `json:"relative_path"`
	Bytes  int64  `json:"bytes"`
	SHA256 string `json:"sha256"`
}
type Outcome struct {
	Status    string     `json:"status"`
	Code      string     `json:"code,omitempty"`
	Title     string     `json:"title,omitempty"`
	Formats   []Format   `json:"formats,omitempty"`
	Artifacts []Artifact `json:"artifacts,omitempty"`
}
type State struct {
	ID        string   `json:"id"`
	Kind      Kind     `json:"kind"`
	State     string   `json:"state"`
	Percent   int      `json:"percent"`
	Result    *Outcome `json:"result,omitempty"`
	AckQueued bool     `json:"ack_queued,omitempty"`
}

func (s State) Terminal() bool {
	return s.State == "fetch_complete" || s.State == "failed" || s.State == "cancelled" || s.State == "unknown"
}
func ValidID(id string) bool { return idPattern.MatchString(id) }
func validKind(k Kind) bool  { return k == MediaInfo || k == MediaDownload || k == Torrent }
func safeText(s string, limit int) bool {
	if len(s) > limit {
		return false
	}
	for _, r := range s {
		if unicode.IsControl(r) || unicode.Is(unicode.Cf, r) {
			return false
		}
	}
	return true
}
func safePath(v string) bool {
	if v == "" || !safeText(v, 512) || strings.ContainsAny(v, "\\:<>\"|?*&") {
		return false
	}
	parts := strings.Split(v, "/")
	if len(parts) > 20 {
		return false
	}
	for _, s := range parts {
		if s == "" || s == "." || s == ".." || len(s) > 255 || strings.HasSuffix(s, ".") || strings.HasSuffix(s, " ") {
			return false
		}
		base := strings.ToUpper(strings.SplitN(s, ".", 2)[0])
		if base == "CON" || base == "PRN" || base == "AUX" || base == "NUL" || base == "CONIN$" || base == "CONOUT$" || (len(base) == 4 && (strings.HasPrefix(base, "COM") || strings.HasPrefix(base, "LPT")) && base[3] >= '1' && base[3] <= '9') {
			return false
		}
	}
	low := strings.ToLower(v)
	for _, ext := range []string{".aria2", ".part", ".ytdl", ".temp", ".tmp"} {
		if strings.HasSuffix(low, ext) {
			return false
		}
	}
	return true
}
func ValidateArtifacts(aa []Artifact, k Kind) error {
	if k != MediaDownload && k != Torrent || len(aa) < 1 || len(aa) > MaxFiles || k == MediaDownload && len(aa) != 1 {
		return ErrInvalid
	}
	files := map[string]bool{}
	dirs := map[string]string{}
	var total int64
	for _, a := range aa {
		if !safePath(a.Path) || a.Bytes < 0 || a.Bytes > MaxBytes-total || !digestPattern.MatchString(a.SHA256) {
			return ErrInvalid
		}
		low := strings.ToLower(a.Path)
		if files[low] || dirs[low] != "" {
			return ErrInvalid
		}
		files[low] = true
		parts := strings.Split(a.Path, "/")
		for i := 1; i < len(parts); i++ {
			s := strings.Join(parts[:i], "/")
			key := strings.ToLower(s)
			if files[key] || dirs[key] != "" && dirs[key] != s {
				return ErrInvalid
			}
			dirs[key] = s
		}
		total += a.Bytes
	}
	return nil
}
func ValidateState(s State, id string, k Kind) error {
	if !ValidID(s.ID) || (id != "" && s.ID != id) || !validKind(k) || s.Kind != k || s.Percent < 0 || s.Percent > 100 {
		return ErrInvalid
	}
	if s.AckQueued && (s.State != "fetch_complete" || k == MediaInfo) {
		return ErrInvalid
	}
	switch s.State {
	case "queued", "running", "cancel_requested":
		if s.Result != nil || s.Percent == 100 {
			return ErrInvalid
		}
	case "failed", "cancelled", "unknown":
		if s.Result == nil || s.Result.Status != s.State || len(s.Result.Artifacts) != 0 || len(s.Result.Formats) != 0 || s.Result.Title != "" || !safeText(s.Result.Code, 80) {
			return ErrInvalid
		}
	case "fetch_complete":
		o := s.Result
		if s.Percent != 100 || o == nil || o.Status != "complete" || o.Code != "" || !safeText(o.Title, 512) {
			return ErrInvalid
		}
		if k == MediaInfo {
			if len(o.Artifacts) != 0 || len(o.Formats) < 1 || len(o.Formats) > 120 {
				return ErrInvalid
			}
			seen := map[string]bool{}
			for _, f := range o.Formats {
				if !formatPattern.MatchString(f.ID) || seen[f.ID] || !formatPattern.MatchString(f.Ext) || f.Height < 0 || f.Height > 16000 || f.ApproxBytes < 0 || !safeText(f.VideoCodec, 80) || !safeText(f.AudioCodec, 80) || f.FPS < 0 || f.FPS > 1000 {
					return ErrInvalid
				}
				seen[f.ID] = true
			}
		} else if len(o.Formats) != 0 || ValidateArtifacts(o.Artifacts, k) != nil {
			return ErrInvalid
		}
	default:
		return ErrInvalid
	}
	return nil
}

type Client struct {
	http       *http.Client
	base       string
	token      string
	exportRoot string
	strict     bool
}

// The app enables the gateway only with administrator-provisioned private
// paths and a private bearer token. These values never go to the browser.
func NewFromEnv() (*Client, error) {
	return newUnixClient(os.Getenv("DRIVE_WORKER_SOCKET"), os.Getenv("DRIVE_WORKER_TOKEN_FILE"), os.Getenv("DRIVE_WORKER_EXPORT_ROOT"))
}
func absoluteNoSymlink(path string) bool {
	if !filepath.IsAbs(path) || filepath.Clean(path) != path {
		return false
	}
	resolved, e := filepath.EvalSymlinks(path)
	return e == nil && resolved == path
}
func newUnixClient(socket, tokenFile, export string) (*Client, error) {
	peerUID, pe := strconv.ParseUint(os.Getenv("DRIVE_WORKER_PEER_UID"), 10, 32)
	tokenUID, te := strconv.ParseUint(os.Getenv("DRIVE_WORKER_TOKEN_UID"), 10, 32)
	if pe != nil || te != nil || runtime.GOOS != "linux" || !absoluteNoSymlink(socket) || !absoluteNoSymlink(tokenFile) || !absoluteNoSymlink(export) {
		return nil, ErrUnavailable
	}
	st, e := os.Lstat(socket)
	if e != nil || !trustedBrokerSocket(st) {
		return nil, ErrUnavailable
	}
	parent, e := os.Lstat(filepath.Dir(socket))
	if e != nil || !parent.IsDir() || !trustedControlParents(filepath.Dir(socket)) || !trustedControlParents(filepath.Dir(tokenFile)) {
		return nil, ErrUnavailable
	}
	tokenStat, e := os.Lstat(tokenFile)
	if e != nil || !trustedTokenFile(tokenStat, uint32(tokenUID)) || tokenStat.Size() < 32 || tokenStat.Size() > 1025 {
		return nil, ErrUnavailable
	}
	tok, e := openTrustedToken(tokenFile)
	if e != nil {
		return nil, ErrUnavailable
	}
	defer tok.Close()
	got, e := tok.Stat()
	if e != nil || !os.SameFile(got, tokenStat) || !trustedTokenFile(got, uint32(tokenUID)) {
		return nil, ErrUnavailable
	}
	raw, e := io.ReadAll(io.LimitReader(tok, 1026))
	if e != nil || len(raw) > 1025 {
		return nil, ErrUnavailable
	}
	token := strings.TrimSpace(string(raw))
	if len(token) < 32 || len(token) > 1024 {
		return nil, ErrUnavailable
	}
	for _, r := range token {
		if r < 33 || r > 126 {
			return nil, ErrUnavailable
		}
	}
	ex, e := os.Lstat(export)
	if e != nil || !trustedExportRoot(export, ex) {
		return nil, ErrUnavailable
	}
	tr := &http.Transport{Proxy: nil, DisableCompression: true, MaxIdleConns: 4, MaxIdleConnsPerHost: 4, MaxResponseHeaderBytes: 16 << 10, IdleConnTimeout: 10 * time.Second,
		DialContext: func(ctx context.Context, network, address string) (net.Conn, error) {
			if network != "tcp" || address != "worker.invalid:80" {
				return nil, ErrDenied
			}
			now, e := os.Lstat(socket)
			if e != nil || !os.SameFile(now, st) || !trustedBrokerSocket(now) || !trustedControlParents(filepath.Dir(socket)) {
				return nil, ErrUnavailable
			}
			conn, e := (&net.Dialer{Timeout: 3 * time.Second}).DialContext(ctx, "unix", socket)
			if e != nil {
				return nil, e
			}
			if !verifyBrokerPeer(conn, uint32(peerUID)) {
				conn.Close()
				return nil, ErrUnavailable
			}
			return conn, nil
		}}
	return &Client{http: &http.Client{Transport: tr, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}, base: "http://worker.invalid", token: token, exportRoot: export, strict: true}, nil
}

// unsupportedCookieTarget accepts only the broker v5 canonical, bounded error
// contract. It never decodes arbitrary error objects, forwards body text, or
// classifies a different route/status/type as this specific denial.
func unsupportedCookieTarget(resp *http.Response) bool {
	if resp == nil || resp.StatusCode != http.StatusBadRequest || resp.Body == nil ||
		resp.ContentLength > 256 || resp.Header.Get("Content-Encoding") != "" {
		return false
	}
	contentTypes := resp.Header.Values("Content-Type")
	if len(contentTypes) != 1 || contentTypes[0] != "application/json" {
		return false
	}
	payload, err := io.ReadAll(io.LimitReader(resp.Body, 257))
	return err == nil && len(payload) <= 256 &&
		bytes.Equal(bytes.TrimSpace(payload), []byte(`{"error":"unsupported_cookie_target"}`))
}

func (c *Client) exchange(ctx context.Context, owner, method, route string, body any, out any, allowed ...int) error {
	if c == nil || c.http == nil || !ownerPattern.MatchString(owner) {
		return ErrUnavailable
	}
	ctx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	var reader io.Reader
	if body != nil {
		payload, e := json.Marshal(body)
		if e != nil || len(payload) > 32768 {
			return ErrDenied
		}
		reader = bytes.NewReader(payload)
	}
	req, e := http.NewRequestWithContext(ctx, method, c.base+route, reader)
	if e != nil {
		return ErrDenied
	}
	req.Header.Set("Authorization", "Bearer "+c.token)
	req.Header.Set("X-Owner-Scope", owner)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, e := c.http.Do(req)
	if e != nil {
		return ErrUnknown
	}
	defer resp.Body.Close()
	ok := false
	for _, s := range allowed {
		if resp.StatusCode == s {
			ok = true
		}
	}
	if !ok {
		switch resp.StatusCode {
		case 503:
			return ErrUnavailable
		case 404:
			return ErrNotFound
		case 409:
			return ErrUnknown
		case 400, 401, 403, 429:
			return ErrDenied
		default:
			return ErrUnknown
		}
	}
	if out == nil {
		return nil
	}
	const limit = 2 << 20
	payload, e := io.ReadAll(io.LimitReader(resp.Body, limit+1))
	if e != nil || len(payload) > limit {
		return ErrInvalid
	}
	dec := json.NewDecoder(bytes.NewReader(payload))
	dec.DisallowUnknownFields()
	if dec.Decode(out) != nil || dec.Decode(new(any)) != io.EOF {
		return ErrInvalid
	}
	return nil
}
func (c *Client) Capabilities(ctx context.Context, owner string) (Capabilities, error) {
	var v Capabilities
	e := c.exchange(ctx, owner, "GET", "/v1/capabilities", nil, &v, 200)
	if e != nil || v.Protocol != 1 {
		return Capabilities{}, ErrUnavailable
	}
	return v, nil
}
func (c *Client) Submit(ctx context.Context, owner string, r Request) (State, error) {
	var s State
	if !ValidID(r.AdmissionID) || !validKind(r.Kind) || len(r.Target) > 8192 || !safeText(r.Target, 8192) || (r.Target == "" && r.TorrentInputID == "") {
		return s, ErrDenied
	}
	if r.Kind == Torrent {
		if r.CookieInputID != "" || (r.Target == "") == (r.TorrentInputID == "") || r.TorrentInputID != "" && !ValidID(r.TorrentInputID) {
			return s, ErrDenied
		}
	} else {
		if r.TorrentInputID != "" || r.CookieInputID != "" && (!ValidID(r.CookieInputID) || !httpsTarget(r.Target)) {
			return s, ErrDenied
		}
	}
	if r.Kind == MediaDownload {
		if r.DownloadType != "audio" && r.DownloadType != "video" || r.FormatID != "" && (!formatPattern.MatchString(r.FormatID) || !ValidID(r.InfoJobID)) || r.FormatID == "" && r.InfoJobID != "" {
			return s, ErrDenied
		}
	} else if r.FormatID != "" || r.InfoJobID != "" || r.DownloadType != "" {
		return s, ErrDenied
	}
	if e := c.exchange(ctx, owner, "POST", "/v1/jobs", r, &s, 202); e != nil {
		return State{}, e
	}
	if ValidateState(s, "", r.Kind) != nil {
		return State{}, ErrUnknown
	}
	return s, nil
}
func (c *Client) LookupAdmission(ctx context.Context, owner, admission string, k Kind) (State, error) {
	var s State
	if !ValidID(admission) {
		return s, ErrDenied
	}
	if err := c.exchange(ctx, owner, "GET", "/v1/admissions/"+admission, nil, &s, 200); err != nil {
		return State{}, err
	}
	if ValidateState(s, "", k) != nil {
		return State{}, ErrInvalid
	}
	return s, nil
}
func (c *Client) Status(ctx context.Context, owner, id string, k Kind) (State, error) {
	var s State
	if !ValidID(id) {
		return s, ErrDenied
	}
	if e := c.exchange(ctx, owner, "GET", "/v1/jobs/"+id, nil, &s, 200); e != nil {
		return State{}, e
	}
	if ValidateState(s, id, k) != nil {
		return State{}, ErrInvalid
	}
	return s, nil
}
func (c *Client) Cancel(ctx context.Context, owner, id string, k Kind) (State, error) {
	var s State
	if !ValidID(id) {
		return s, ErrDenied
	}
	if e := c.exchange(ctx, owner, "POST", "/v1/jobs/"+id+"/cancel", nil, &s, 200, 202); e != nil {
		return State{}, e
	}
	if ValidateState(s, id, k) != nil || s.State != "cancel_requested" && !s.Terminal() {
		return State{}, ErrInvalid
	}
	return s, nil
}
func (c *Client) Ack(ctx context.Context, owner, id string) error {
	if !ValidID(id) {
		return ErrDenied
	}
	var ack struct {
		Queued bool `json:"ack_queued"`
	}
	if e := c.exchange(ctx, owner, "POST", "/v1/jobs/"+id+"/ack", nil, &ack, 202); e != nil {
		return e
	}
	if !ack.Queued {
		return ErrUnknown
	}
	return nil
}

func httpsTarget(target string) bool {
	u, e := url.Parse(target)
	return e == nil && u != nil && u.Scheme == "https" && u.Host != "" && u.User == nil && u.Fragment == "" && u.Opaque == ""
}

type InputReceipt struct {
	ID          string `json:"id"`
	Kind        string `json:"kind"`
	Bytes       int64  `json:"bytes"`
	SHA256      string `json:"sha256"`
	ExpiresUnix int64  `json:"expires_unix"`
}

// StageInput sends only the deliberately selected user's bounded input to the
// authenticated private broker. It never sends a filename or local path.
func (c *Client) StageInput(ctx context.Context, owner, kind, target string, data []byte) (InputReceipt, error) {
	var result InputReceipt
	if c == nil || c.http == nil || !ownerPattern.MatchString(owner) {
		return result, ErrUnavailable
	}
	max := 2 << 20
	switch kind {
	case "torrent":
		if target != "" {
			return result, ErrDenied
		}
	case "cookies":
		max = 1 << 20
		if len(target) > 8192 || !safeText(target, 8192) || !httpsTarget(target) {
			return result, ErrDenied
		}
	default:
		return result, ErrDenied
	}
	if len(data) < 1 || len(data) > max {
		return result, ErrDenied
	}
	ctx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	req, e := http.NewRequestWithContext(ctx, "POST", c.base+"/v1/inputs/"+kind, bytes.NewReader(data))
	if e != nil {
		return result, ErrDenied
	}
	req.Header.Set("Authorization", "Bearer "+c.token)
	req.Header.Set("X-Owner-Scope", owner)
	req.Header.Set("Content-Type", "application/octet-stream")
	if target != "" {
		req.Header.Set("X-Input-Target", target)
	}
	resp, e := c.http.Do(req)
	if e != nil {
		return result, ErrUnknown
	}
	defer resp.Body.Close()
	if resp.StatusCode != 201 {
		if kind == "cookies" && unsupportedCookieTarget(resp) {
			return result, ErrUnsupportedCookieTarget
		}
		if resp.StatusCode == 503 {
			return result, ErrUnavailable
		}
		if resp.StatusCode >= 400 && resp.StatusCode < 500 {
			return result, ErrDenied
		}
		return result, ErrUnknown
	}
	payload, e := io.ReadAll(io.LimitReader(resp.Body, 4097))
	if e != nil || len(payload) > 4096 {
		return result, ErrInvalid
	}
	dec := json.NewDecoder(bytes.NewReader(payload))
	dec.DisallowUnknownFields()
	if dec.Decode(&result) != nil || dec.Decode(new(any)) != io.EOF {
		return InputReceipt{}, ErrInvalid
	}
	sum := sha256.Sum256(data)
	now := time.Now().Unix()
	if !ValidID(result.ID) || result.Kind != kind || result.Bytes != int64(len(data)) || result.SHA256 != hex.EncodeToString(sum[:]) || result.ExpiresUnix <= now || result.ExpiresUnix > now+600 {
		return InputReceipt{}, ErrInvalid
	}
	return result, nil
}
