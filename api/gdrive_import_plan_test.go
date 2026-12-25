package api

import (
	"context"
	"database/sql"
	"errors"
	"io"
	"net/http"
	"os"
	"strings"
	"testing"
)

type driveMockTransport func(*http.Request) (*http.Response, error)

func (fn driveMockTransport) RoundTrip(r *http.Request) (*http.Response, error) { return fn(r) }
func mockDrive(fn func(*http.Request) (int, string, string)) *driveReadClient {
	return &driveReadClient{base: driveAPIBase, key: "fixture-public-key", http: &http.Client{Transport: driveMockTransport(func(r *http.Request) (*http.Response, error) {
		if r.URL.Host != "www.googleapis.com" || r.Header.Get("Authorization") != "" || r.Header.Get("X-Goog-Api-Key") != "fixture-public-key" {
			panic("unexpected credential or host")
		}
		code, body, ctype := fn(r)
		return &http.Response{StatusCode: code, Body: io.NopCloser(strings.NewReader(body)), Header: http.Header{"Content-Type": {ctype}}, ContentLength: int64(len(body)), Request: r}, nil
	})}}
}

const (
	rootID  = "root000000000000000000"
	emptyID = "empty00000000000000000"
	blobID  = "blob000000000000000000"
	docID   = "doc0000000000000000000"
	skipID  = "skip000000000000000000"
	zeroID  = "zero000000000000000000"
)

func TestDriveReferenceAndOwnerModes(t *testing.T) {
	for _, url := range []string{"https://drive.google.com/file/d/" + blobID + "/view", "https://docs.google.com/document/d/" + blobID + "/edit", "https://drive.google.com/open?id=" + blobID, blobID} {
		p, e := parseDriveReference(url)
		if e != nil || p.ID != blobID {
			t.Fatalf("unexpected reference %v %v", p, e)
		}
	}
	for _, u := range []string{"https://example.invalid/file/d/" + blobID, "http://drive.google.com/file/d/" + blobID, "https://drive.google.com/open?id=x"} {
		if _, e := parseDriveReference(u); e == nil {
			t.Fatal("invalid reference accepted")
		}
	}
	if _, e := selectGDriveMode("private", "user", "admin", false, true, true); e == nil {
		t.Fatal("private shared across users")
	}
	if _, e := selectGDriveMode("private", "otherAdmin", "admin", true, true, true); e == nil {
		t.Fatal("private shared across admins")
	}
	if _, e := selectGDriveMode("private", "admin", "admin", true, false, true); e != nil {
		t.Fatal(e)
	}
	if mode, e := selectGDriveMode("", "user", "admin", false, true, true); e != nil || mode != "public" {
		t.Fatal("public selected incorrectly")
	}
	if _, e := selectGDriveMode("", "user", "admin", false, false, true); e == nil {
		t.Fatal("silent private fallback")
	}
}
func TestDrivePlanPaginationAndExports(t *testing.T) {
	d := mockDrive(func(r *http.Request) (int, string, string) {
		p, q := r.URL.Path, r.URL.Query()
		if strings.HasSuffix(p, "/"+rootID) {
			return 200, `{"id":"` + rootID + `","name":"Photos","mimeType":"application/vnd.google-apps.folder"}`, "application/json"
		}
		if strings.Contains(q.Get("q"), emptyID) {
			return 200, `{"files":[]}`, "application/json"
		}
		if q.Get("pageToken") == "next" {
			return 200, `{"files":[{"id":"` + docID + `","name":"Report","mimeType":"application/vnd.google-apps.document","capabilities":{"canDownload":true}},{"id":"` + zeroID + `","name":"zero.bin","mimeType":"application/octet-stream","size":"0","capabilities":{"canDownload":true}},{"id":"` + skipID + `","name":"Shortcut","mimeType":"application/vnd.google-apps.shortcut","capabilities":{"canDownload":true}}]}`, "application/json"
		}
		return 200, `{"nextPageToken":"next","files":[{"id":"` + emptyID + `","name":"Empty","mimeType":"application/vnd.google-apps.folder"},{"id":"` + blobID + `","name":"data.bin","mimeType":"application/octet-stream","size":"4","capabilities":{"canDownload":true}},{"id":"` + skipID + `","name":"Denied","mimeType":"application/octet-stream","size":"2","capabilities":{"canDownload":false}}]}`, "application/json"
	})
	p, e := d.plan(context.Background(), driveRef{ID: rootID}, 100)
	if e != nil {
		t.Fatal(e)
	}
	if p.Kind != "folder" || len(p.Folders) != 2 || len(p.Files) != 3 || p.Skipped != 2 || p.Bytes != 4 || p.Unknown != 1 {
		t.Fatalf("bad plan %#v", p)
	}
	if p.Folders[1].Rel != "Photos/Empty" || p.Files[1].Name != "Report.docx" || p.Files[2].Size != 0 {
		t.Fatal("tree or native export inaccurate")
	}
	if _, e = d.plan(context.Background(), driveRef{ID: rootID}, 3); e == nil {
		t.Fatal("global cap not enforced")
	}
}
func TestDrivePlanFailureAndSingleFile(t *testing.T) {
	d := mockDrive(func(r *http.Request) (int, string, string) {
		if strings.HasSuffix(r.URL.Path, "/"+blobID) {
			return 200, `{"id":"` + blobID + `","name":"single.bin","mimeType":"application/octet-stream","size":"3","capabilities":{"canDownload":true}}`, "application/json"
		}
		if strings.HasSuffix(r.URL.Path, "/"+rootID) {
			return 200, `{"id":"` + rootID + `","name":"Folder","mimeType":"application/vnd.google-apps.folder"}`, "application/json"
		}
		return 403, "{}", "application/json"
	})
	p, e := d.plan(context.Background(), driveRef{ID: blobID}, 10)
	if e != nil || p.Kind != "file" || len(p.Files) != 1 || p.Files[0].Parent != "" {
		t.Fatalf("single file not available: %v", e)
	}
	if _, e = d.plan(context.Background(), driveRef{ID: rootID}, 10); e == nil {
		t.Fatal("failed listing reported success")
	}
	if s, _, _ := driveFinalResult(driveImportCounts{Imported: 1, Skipped: 2}, 3, false); s == "done" {
		t.Fatal("misleading skipped result")
	}
	if s, _, _ := driveFinalResult(driveImportCounts{Imported: 1, Failed: 1}, 2, false); s == "done" {
		t.Fatal("misleading partial result")
	}
}
func TestDriveDownloadBoundedAndCleanup(t *testing.T) {
	temp := t.TempDir()
	d := mockDrive(func(r *http.Request) (int, string, string) {
		if strings.HasSuffix(r.URL.Path, "/export") {
			if r.URL.Query().Get("mimeType") == "" {
				t.Fatal("missing export MIME")
			}
			return 200, "docx", "application/octet-stream"
		}
		if strings.HasSuffix(r.URL.Path, "/"+zeroID) {
			return 200, "", "application/octet-stream"
		}
		if strings.HasSuffix(r.URL.Path, "/"+skipID) {
			return 403, "denied", "text/html"
		}
		return 200, "data", "application/octet-stream"
	})
	f := drivePlanFile{ID: blobID, Name: "record", MIME: "application/octet-stream", Size: 4}
	p, n, e := d.download(context.Background(), f, temp, 4)
	if e != nil || n != 4 {
		t.Fatalf("blob download failed: %v", e)
	}
	b, e := os.ReadFile(p)
	if e != nil || string(b) != "data" {
		t.Fatal("bad bytes")
	}
	os.Remove(p)
	if _, _, e = d.download(context.Background(), f, temp, 3); e == nil {
		t.Fatal("size cap not enforced")
	}
	f.Size = 8
	if _, _, e = d.download(context.Background(), f, temp, 8); e == nil {
		t.Fatal("truncation misreported")
	}
	if _, _, e = d.download(context.Background(), drivePlanFile{ID: skipID, Size: -1}, temp, 10); e == nil {
		t.Fatal("provider denial ignored")
	}
	p, n, e = d.download(context.Background(), drivePlanFile{ID: zeroID, Size: 0}, temp, 1)
	if e != nil || n != 0 {
		t.Fatalf("zero byte failed %v", e)
	}
	os.Remove(p)
	p, n, e = d.download(context.Background(), drivePlanFile{ID: docID, Name: "Report.docx", Size: -1, Export: "application/vnd.openxmlformats-officedocument.wordprocessingml.document"}, temp, 10)
	if e != nil || n != 4 {
		t.Fatalf("export failed %v", e)
	}
	os.Remove(p)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, _, e = d.download(ctx, f, temp, 10); e != context.Canceled {
		t.Fatal("cancel reported success")
	}
	entries, e := os.ReadDir(temp)
	if e != nil || len(entries) != 0 {
		t.Fatal("temporary file retained")
	}
}

type driveDestFixture struct{}

func (driveDestFixture) Get(out interface{}, q string, args ...interface{}) error {
	n := out.(*int)
	if strings.Contains(q, "child_accounts") {
		if args[0] == "child" {
			*n = 1
		} else {
			*n = 0
		}
		return nil
	}
	if len(args) == 3 && args[0] == "/user" && args[1] == "folder" && args[2] == "user" {
		*n = 42
		return nil
	}
	return sql.ErrNoRows
}

type driveDestErrorFixture struct{}

func (driveDestErrorFixture) Get(_ interface{}, _ string, _ ...interface{}) error {
	return errors.New("database unavailable")
}
func TestDriveDestinationOwnerBoundary(t *testing.T) {
	q := driveDestFixture{}
	if e := checkDriveDestination(q, "/user", "user", false); e != nil {
		t.Fatal(e)
	}
	if e := checkDriveDestination(q, "/user/folder", "user", false); e != nil {
		t.Fatal(e)
	}
	for _, p := range []string{"/other", "/user2", "/user/missing"} {
		if e := checkDriveDestination(q, p, "user", false); e == nil {
			t.Fatal("destination outside known owner root accepted")
		}
	}
	if e := checkDriveDestination(q, "/child", "admin", true); e == nil {
		t.Fatal("child account directory accepted for admin")
	}
	if e := checkDriveRestrictedRoot(driveDestErrorFixture{}, "/folder", true); e == nil {
		t.Fatal("DB failure did not fail closed")
	}
}

func TestDriveBrowseOwnerTokenPagination(t *testing.T) {
	calls := 0
	d := &driveReadClient{base: driveAPIBase, token: func(context.Context) string { return "fixture-owner-token" }, http: &http.Client{Transport: driveMockTransport(func(r *http.Request) (*http.Response, error) {
		calls++
		if r.URL.Host != "www.googleapis.com" || r.Header.Get("Authorization") != "Bearer fixture-owner-token" || r.Header.Get("X-Goog-Api-Key") != "" {
			t.Fatal("unexpected destination or credentials")
		}
		body := `{"files":[{"id":"` + blobID + `","name":"Selected.bin","mimeType":"application/octet-stream","capabilities":{"canDownload":true}},{"id":"` + skipID + `","name":"Denied","mimeType":"application/octet-stream","capabilities":{"canDownload":false}}],"nextPageToken":"next"}`
		if strings.HasSuffix(r.URL.Path, "/"+emptyID) {
			body = `{"id":"` + emptyID + `","name":"Empty","mimeType":"application/vnd.google-apps.folder"}`
		} else if r.URL.Query().Get("pageToken") == "next" {
			body = `{"files":[]}`
		} else if !strings.Contains(r.URL.Query().Get("q"), "root") {
			body = `{"files":[]}`
		}
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(body)), Header: http.Header{"Content-Type": {"application/json"}}, Request: r}, nil
	})}}
	page, e := d.browse(context.Background(), "", "")
	if e != nil || len(page.Entries) != 2 || !page.Entries[0].Selectable || page.Entries[1].Selectable || page.Next != "next" {
		t.Fatalf("bad browse page %+v %v", page, e)
	}
	page, e = d.browse(context.Background(), "root", "next")
	if e != nil || len(page.Entries) != 0 || page.Next != "" {
		t.Fatal("missing pagination")
	}
	page, e = d.browse(context.Background(), emptyID, "")
	if e != nil || len(page.Entries) != 0 {
		t.Fatal("folder browse failed")
	}
	before := calls
	if _, e = d.browse(context.Background(), "https://example.invalid", ""); e == nil || calls != before {
		t.Fatal("non-provider path accepted")
	}
	public := *d
	public.token = nil
	public.key = "public"
	if _, e = public.browse(context.Background(), "root", ""); e == nil || calls != before {
		t.Fatal("public key allowed private browse")
	}
}
