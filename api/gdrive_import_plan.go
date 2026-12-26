package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode"
)

const (
	driveAPIBase         = "https://www.googleapis.com/drive/v3/files"
	gdriveFolder         = "application/vnd.google-apps.folder"
	gdriveNative         = "application/vnd.google-apps."
	maxGDriveDepth       = 30
	maxGDriveEntries     = 50000
	maxGDrivePages       = 50000
	maxGDriveFileBytes   = int64(32 << 30)
	maxGDriveJobBytes    = int64(256 << 30)
	maxGDriveExportBytes = int64(10_000_000)
)

var driveIDPattern = regexp.MustCompile(`^[a-zA-Z0-9_-]{20,200}$`)
var driveKeyPattern = regexp.MustCompile(`^[a-zA-Z0-9_-]{1,256}$`)

type driveRef struct{ ID, Key string }

func parseDriveReference(input string) (driveRef, error) {
	input = strings.TrimSpace(input)
	if driveIDPattern.MatchString(input) {
		return driveRef{ID: input}, nil
	}
	u, err := url.Parse(input)
	if err != nil || u.Scheme != "https" || u.User != nil || (u.Host != "drive.google.com" && u.Host != "docs.google.com") {
		return driveRef{}, errors.New("invalid_drive_link")
	}
	segments := strings.Split(strings.Trim(u.Path, "/"), "/")
	var id string
	for i, v := range segments {
		if (v == "folders" || v == "d") && i+1 < len(segments) {
			id = segments[i+1]
			break
		}
	}
	if id == "" && u.Host == "drive.google.com" && (u.Path == "/open" || u.Path == "/uc") {
		id = u.Query().Get("id")
	}
	key := u.Query().Get("resourcekey")
	if !driveIDPattern.MatchString(id) || (key != "" && !driveKeyPattern.MatchString(key)) {
		return driveRef{}, errors.New("invalid_drive_link")
	}
	return driveRef{ID: id, Key: key}, nil
}
func parseGDriveFolderID(input string) string {
	r, e := parseDriveReference(input)
	if e != nil {
		return ""
	}
	return r.ID
}

type driveMetadata struct {
	ID           string  `json:"id"`
	Name         string  `json:"name"`
	MIME         string  `json:"mimeType"`
	Size         *string `json:"size"`
	Trashed      bool    `json:"trashed"`
	Key          string  `json:"resourceKey"`
	Capabilities struct {
		CanDownload bool `json:"canDownload"`
	} `json:"capabilities"`
}

const driveFields = "id,name,mimeType,size,trashed,resourceKey,capabilities(canDownload)"

type driveListPage struct {
	Files      []driveMetadata `json:"files"`
	Next       string          `json:"nextPageToken"`
	Incomplete bool            `json:"incompleteSearch"`
}
type driveReadClient struct {
	base       string
	http       *http.Client
	key        string
	token      func(context.Context) string
	grantOwner string
	grantID    string
	authorize  func(context.Context) error // pinned import authority, nil for foreground preview
}

func newDriveReadClient(key string, token func(context.Context) string) *driveReadClient {
	return &driveReadClient{base: driveAPIBase, key: key, token: token, http: &http.Client{Timeout: time.Hour, CheckRedirect: func(req *http.Request, via []*http.Request) error {
		// Only approved Google download endpoints. Never forward auth on origin changes.
		if len(via) > 4 || req.URL.Scheme != "https" || req.URL.User != nil {
			return errors.New("drive_redirect_denied")
		}
		host := req.URL.Hostname()
		if req.URL.Port() != "" || (host != "www.googleapis.com" && host != "drive.usercontent.google.com" && !strings.HasSuffix(host, ".googleusercontent.com")) {
			return errors.New("drive_redirect_denied")
		}
		if req.URL.Host != via[0].URL.Host {
			req.Header.Del("Authorization")
			req.Header.Del("X-Goog-Api-Key")
			req.Header.Del("X-Goog-Drive-Resource-Keys")
		}
		return nil
	}}}
}
func (d *driveReadClient) get(ctx context.Context, suffix string, params url.Values, ref driveRef) (*http.Response, error) {
	if params == nil {
		params = url.Values{}
	}
	for attempt := 0; attempt < 3; attempt++ {
		if d.authorize != nil {
			if err := d.authorize(ctx); err != nil {
				return nil, err
			}
		}
		endpoint := d.base + suffix + "?" + params.Encode()
		req, e := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
		if e != nil {
			return nil, errors.New("drive_request_invalid")
		}
		if d.token != nil {
			token := d.token(ctx)
			if token == "" {
				return nil, errors.New("drive_auth_expired")
			}
			req.Header.Set("Authorization", "Bearer "+token)
		} else {
			if d.key == "" {
				return nil, errors.New("gdrive_auth_not_configured")
			}
			req.Header.Set("X-Goog-Api-Key", d.key)
		}
		if ref.Key != "" && driveIDPattern.MatchString(ref.ID) && driveKeyPattern.MatchString(ref.Key) {
			req.Header.Set("X-Goog-Drive-Resource-Keys", ref.ID+"/"+ref.Key)
		}
		resp, err := d.http.Do(req)
		if err == nil && resp.StatusCode == http.StatusOK {
			if d.authorize != nil {
				if e := d.authorize(ctx); e != nil {
					resp.Body.Close()
					return nil, e
				}
			}
			return resp, nil
		}
		if err != nil {
			if ctx.Err() != nil {
				return nil, ctx.Err()
			}
			return nil, errors.New("drive_network_error")
		}
		code := resp.StatusCode
		resp.Body.Close()
		if code != 429 && code != 500 && code != 502 && code != 503 && code != 504 {
			return nil, fmt.Errorf("drive_http_%d", code)
		}
		if attempt == 2 {
			return nil, fmt.Errorf("drive_http_%d", code)
		}
		delay := time.NewTimer(time.Duration(attempt+1) * time.Second)
		select {
		case <-ctx.Done():
			delay.Stop()
			return nil, ctx.Err()
		case <-delay.C:
		}
	}
	return nil, errors.New("drive_network_error")
}
func (d *driveReadClient) readJSON(ctx context.Context, suffix string, q url.Values, ref driveRef, target any) error {
	resp, e := d.get(ctx, suffix, q, ref)
	if e != nil {
		return e
	}
	defer resp.Body.Close()
	r := io.LimitReader(resp.Body, 8<<20)
	decoder := json.NewDecoder(r)
	if e = decoder.Decode(target); e != nil {
		return errors.New("drive_bad_metadata")
	}
	// reject trailing data and truncated/invalid JSON
	var extra any
	if decoder.Decode(&extra) != io.EOF {
		return errors.New("drive_bad_metadata")
	}
	if d.authorize != nil {
		return d.authorize(ctx)
	}
	return nil
}
func (d *driveReadClient) metadata(ctx context.Context, ref driveRef) (driveMetadata, error) {
	var m driveMetadata
	err := d.readJSON(ctx, "/"+ref.ID, url.Values{"fields": {driveFields}, "supportsAllDrives": {"true"}}, ref, &m)
	if err != nil {
		return m, err
	}
	if m.ID != ref.ID || m.Trashed || m.MIME == "" {
		return m, errors.New("drive_item_unavailable")
	}
	return m, nil
}
func driveSafeName(s string) string {
	s = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) || strings.ContainsRune("/\\", r) {
			return '_'
		}
		return r
	}, s)
	s = strings.TrimSpace(s)
	if s == "" || s == "." || s == ".." {
		return "_"
	}
	// Bound names without splitting a UTF-8 sequence.
	r := []rune(s)
	if len(r) > 200 {
		s = string(r[:200])
	}
	return s
}

type drivePlanFile struct {
	ID, Key, Name, Parent, MIME, Export string
	Size                                int64 // -1 means unknown; 0 is an explicit zero-byte blob
}
type drivePlanFolder struct{ Name, Parent, Rel string }
type drivePlan struct {
	Name    string            `json:"name"`
	Kind    string            `json:"kind"`
	Files   []drivePlanFile   `json:"-"`
	Folders []drivePlanFolder `json:"-"`
	Skipped int               `json:"skipped"`
	Bytes   int64             `json:"bytes"`
	Unknown int               `json:"unknown_sizes"`
	Entries int               `json:"-"`
}

func driveExport(mime string) (string, string) {
	switch mime {
	case gdriveNative + "document":
		return "application/vnd.openxmlformats-officedocument.wordprocessingml.document", ".docx"
	case gdriveNative + "spreadsheet":
		return "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet", ".xlsx"
	case gdriveNative + "presentation":
		return "application/vnd.openxmlformats-officedocument.presentationml.presentation", ".pptx"
	default:
		return "", ""
	}
}
func driveUniqueName(used map[string]bool, name string) string {
	if !used[name] {
		used[name] = true
		return name
	}
	ext := path.Ext(name)
	stem := strings.TrimSuffix(name, ext)
	for i := 2; ; i++ {
		n := fmt.Sprintf("%s (%d)%s", stem, i, ext)
		if !used[n] {
			used[n] = true
			return n
		}
	}
}
func (d *driveReadClient) plan(ctx context.Context, root driveRef, limit int) (drivePlan, error) {
	plan := drivePlan{}
	meta, e := d.metadata(ctx, root)
	if e != nil {
		return plan, e
	}
	if meta.Key == "" {
		meta.Key = root.Key
	}
	plan.Name = driveSafeName(meta.Name)
	plan.Kind = "file"
	if meta.MIME == gdriveFolder {
		plan.Kind = "folder"
	}
	visited := map[string]bool{}
	pagesSeen := 0
	var walk func(driveMetadata, string, map[string]bool, int) error
	walk = func(item driveMetadata, parent string, used map[string]bool, depth int) error {
		if e := ctx.Err(); e != nil {
			return e
		}
		plan.Entries++
		if plan.Entries > limit || depth > maxGDriveDepth {
			return errors.New("drive_tree_limit")
		}
		if item.Trashed || !driveIDPattern.MatchString(item.ID) {
			plan.Skipped++
			return nil
		}
		if item.MIME == gdriveFolder {
			if visited[item.ID] {
				plan.Skipped++
				return nil
			}
			visited[item.ID] = true
			n := driveUniqueName(used, driveSafeName(item.Name))
			rel := path.Join(parent, n)
			plan.Folders = append(plan.Folders, drivePlanFolder{Name: n, Parent: parent, Rel: rel})
			localUsed := map[string]bool{}
			pages := map[string]bool{}
			next := ""
			for {
				pagesSeen++
				if pagesSeen > maxGDrivePages {
					return errors.New("drive_tree_limit")
				}
				q := url.Values{"q": {"'" + item.ID + "' in parents and trashed = false"}, "fields": {"files(" + driveFields + "),nextPageToken,incompleteSearch"}, "pageSize": {"100"}, "supportsAllDrives": {"true"}, "includeItemsFromAllDrives": {"true"}}
				if next != "" {
					q.Set("pageToken", next)
				}
				var p driveListPage
				if err := d.readJSON(ctx, "", q, driveRef{ID: item.ID, Key: item.Key}, &p); err != nil {
					return err
				}
				if p.Incomplete {
					return errors.New("drive_list_incomplete")
				}
				for _, child := range p.Files {
					if err := walk(child, rel, localUsed, depth+1); err != nil {
						return err
					}
				}
				next = p.Next
				if next == "" {
					break
				}
				if pages[next] || len(pages) >= limit {
					return errors.New("drive_list_incomplete")
				}
				pages[next] = true
			}
			return nil
		}
		if !item.Capabilities.CanDownload {
			plan.Skipped++
			return nil
		}
		f := drivePlanFile{ID: item.ID, Key: item.Key, Parent: parent, MIME: item.MIME, Size: -1}
		name := driveSafeName(item.Name)
		if strings.HasPrefix(item.MIME, gdriveNative) {
			export, ext := driveExport(item.MIME)
			if export == "" {
				plan.Skipped++
				return nil
			}
			f.Export = export
			f.MIME = export
			if !strings.HasSuffix(strings.ToLower(name), ext) {
				name += ext
			}
		} else if item.Size != nil {
			v, err := strconv.ParseInt(*item.Size, 10, 64)
			if err != nil || v < 0 {
				return errors.New("drive_bad_metadata")
			}
			f.Size = v
		}
		if f.Size > maxGDriveFileBytes {
			plan.Skipped++
			return nil
		}
		if f.Size >= 0 {
			if plan.Bytes > maxGDriveJobBytes-f.Size {
				return errors.New("drive_job_size_limit")
			}
			plan.Bytes += f.Size
		} else {
			plan.Unknown++
		}
		f.Name = driveUniqueName(used, name)
		plan.Files = append(plan.Files, f)
		return nil
	}
	e = walk(meta, "", map[string]bool{}, 0)
	return plan, e
}
func (d *driveReadClient) download(ctx context.Context, f drivePlanFile, tempDir string, budget int64) (pathname string, written int64, err error) {
	if e := ctx.Err(); e != nil {
		return "", 0, e
	}
	if tempDir == "" {
		return "", 0, errors.New("drive_temp_not_configured")
	}
	capBytes := min(maxGDriveFileBytes, budget)
	suffix := "/" + f.ID
	params := url.Values{"alt": {"media"}, "supportsAllDrives": {"true"}}
	if f.Export != "" {
		suffix += "/export"
		params = url.Values{"mimeType": {f.Export}}
		capBytes = min(capBytes, maxGDriveExportBytes)
	}
	if capBytes < 0 || f.Size > capBytes {
		return "", 0, errors.New("drive_job_size_limit")
	}
	resp, e := d.get(ctx, suffix, params, driveRef{ID: f.ID, Key: f.Key})
	if e != nil {
		return "", 0, e
	}
	defer resp.Body.Close()
	if resp.ContentLength > capBytes {
		return "", 0, errors.New("drive_size_limit")
	}
	// An HTML landing page is not binary data. Actual HTML files are permitted only if
	// their provider metadata is HTML; no scan warning/abuse acknowledgement or form follow.
	if strings.Contains(strings.ToLower(resp.Header.Get("Content-Type")), "text/html") && !strings.HasPrefix(f.MIME, "text/html") {
		return "", 0, errors.New("drive_download_blocked")
	}
	tmp, e := os.CreateTemp(tempDir, "gdrive-*")
	if e != nil {
		return "", 0, errors.New("drive_temp_failed")
	}
	p := tmp.Name()
	success := false
	defer func() {
		tmp.Close()
		if !success && !cleanupDriveTemp(p) {
			// Return the private temp path only to the internal worker so it
			// can retry exact cleanup and report a sanitized warning. Never
			// return this path as metadata or send it to Telegram.
			pathname = p
		}
	}()
	n, e := io.Copy(tmp, io.LimitReader(resp.Body, capBytes+1))
	if e != nil {
		return "", n, errors.New("drive_download_interrupted")
	}
	if e = tmp.Close(); e != nil {
		return "", n, errors.New("drive_temp_failed")
	}
	if n > capBytes {
		return "", n, errors.New("drive_size_limit")
	}
	if f.Size >= 0 && n != f.Size {
		return "", n, errors.New("drive_size_mismatch")
	}
	if f.Export != "" && n == 0 {
		return "", n, errors.New("drive_empty_export")
	}
	if e = ctx.Err(); e != nil {
		return "", n, e
	}
	success = true
	return p, n, nil
}

type driveBrowseEntry struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Kind        string `json:"kind"`
	ResourceKey string `json:"resource_key,omitempty"`
	Selectable  bool   `json:"selectable"`
}
type driveBrowsePage struct {
	Entries []driveBrowseEntry `json:"entries"`
	Next    string             `json:"next_page"`
}

func (d *driveReadClient) browse(ctx context.Context, folder, pageToken string) (driveBrowsePage, error) {
	// Browse is never available via public key; require the explicit private mode.
	out := driveBrowsePage{Entries: []driveBrowseEntry{}}
	if d.token == nil {
		return out, errors.New("gdrive_private_not_available")
	}
	if len(pageToken) > 4096 || strings.ContainsAny(pageToken, "\x00\r\n") {
		return out, errors.New("drive_page_invalid")
	}
	if folder == "" {
		folder = "root"
	}
	ref := driveRef{ID: folder}
	if folder != "root" {
		if !driveIDPattern.MatchString(folder) {
			return out, errors.New("invalid_drive_link")
		}
		m, e := d.metadata(ctx, ref)
		if e != nil {
			return out, e
		}
		if m.MIME != gdriveFolder {
			return out, errors.New("drive_not_folder")
		}
		ref.Key = m.Key
	}
	q := url.Values{"q": {"'" + folder + "' in parents and trashed = false"}, "fields": {"files(" + driveFields + "),nextPageToken,incompleteSearch"}, "pageSize": {"50"}, "orderBy": {"folder,name_natural"}, "supportsAllDrives": {"true"}, "includeItemsFromAllDrives": {"true"}}
	if pageToken != "" {
		q.Set("pageToken", pageToken)
	}
	var page driveListPage
	if e := d.readJSON(ctx, "", q, ref, &page); e != nil {
		return out, e
	}
	if page.Incomplete || (pageToken != "" && page.Next == pageToken) || len(page.Files) > 50 || len(page.Next) > 4096 {
		return out, errors.New("drive_list_incomplete")
	}
	for _, item := range page.Files {
		if item.Trashed || !driveIDPattern.MatchString(item.ID) {
			continue
		}
		entry := driveBrowseEntry{ID: item.ID, Name: driveSafeName(item.Name), Kind: "file", Selectable: item.Capabilities.CanDownload}
		if driveKeyPattern.MatchString(item.Key) {
			entry.ResourceKey = item.Key
		}
		if item.MIME == gdriveFolder {
			entry.Kind = "folder"
			entry.Selectable = true
		} else if strings.HasPrefix(item.MIME, gdriveNative) {
			kind, _ := driveExport(item.MIME)
			entry.Selectable = entry.Selectable && kind != ""
		}
		out.Entries = append(out.Entries, entry)
	}
	out.Next = page.Next
	return out, nil
}
