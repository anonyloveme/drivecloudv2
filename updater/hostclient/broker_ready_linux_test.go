//go:build linux

package hostclient

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
)

func TestCapabilityResponseBoundary(t *testing.T) {
	const body = `{"protocol":1,"durable_admission":true,"media_info":true,"media_download":true,"torrent":true,"artifact_export":true,"torrent_upload":true,"owner_cookies":true}`
	for _, x := range []struct {
		key, b, status, typ, extra string
		full, valid                bool
	}{
		{"ready", body, "200 OK", "application/json", "", true, true},
		{"warming", strings.Replace(body, "true", "false", 1), "200 OK", "application/json; charset=utf-8", "", false, true},
		{"duplicate", body[:1] + `"media_info":false,` + body[1:], "200 OK", "application/json", "", false, false},
		{"case", strings.Replace(body, `"media_info"`, `"Media_Info"`, 1), "200 OK", "application/json", "", false, false},
		{"wrong-version", strings.Replace(body, ":1", ":2", 1), "200 OK", "application/json", "", false, false},
		{"no-scope", strings.Replace(body, `,"owner_cookies":true`, "", 1), "200 OK", "application/json", "", false, false},
		{"encoding", body, "200 OK", "application/json", "Content-Encoding: gzip\r\n", false, false},
		{"redirect", body, "302 Found", "application/json", "Location: https://example.invalid/\r\n", false, false},
		{"untrusted-html", body, "200 OK", "text/html", "", false, false},
		{"response-cookie", body, "200 OK", "application/json", "Set-Cookie: sample=1\r\n", false, false},
		{"oversize", strings.Repeat("a", 4097), "200 OK", "application/json", "", false, false},
	} {
		t.Run(x.key, func(t *testing.T) {
			frame := fmt.Sprintf("HTTP/1.1 %s\r\nContent-Length: %d\r\nContent-Type: %s\r\n%s\r\n%s", x.status, len(x.b), x.typ, x.extra, x.b)
			got, e := readCapsResponse(strings.NewReader(frame))
			if (e == nil) != x.valid || got != x.full {
				t.Fatal("response accepted or rejected incorrectly", got, e)
			}
		})
	}
}
func TestCapabilitySocketAndReleaseBinding(t *testing.T) {
	const p = "/run/sample-worker.sock"
	row := "000: 00000002 00000000 00010000 0001 01 73 " + p + "\n"
	connected := "000: 00000002 00000000 00000000 0001 03 81 " + p + "\n"
	for _, s := range []string{row, row + connected} {
		v, e := listenerInode([]byte(s), p)
		if e != nil || v != 73 {
			t.Fatal("missing correct listener")
		}
	}
	for _, s := range []string{connected, row + row, strings.Replace(row, " 0001 ", " 0002 ", 1), strings.Replace(row, " 73 ", " 0 ", 1), strings.Replace(row, " 01 ", " 03 ", 1), row + "ambiguous " + p + "\n"} {
		if _, e := listenerInode([]byte(s), p); e == nil {
			t.Fatal("unbound listener")
		}
	}
	j := WriterJob{ID: strings.Repeat("1", 32), ArtifactSHA: strings.Repeat("2", 64)}
	good := fenceRecord{1, false, j.ID, j.ArtifactSHA}
	if !readyGate(good, &j) || !readyGate(good, nil) || readyGate(fenceRecord{1, true, j.ID, j.ArtifactSHA}, nil) || readyGate(fenceRecord{1, false, "", j.ArtifactSHA}, &j) || readyGate(fenceRecord{1, false, j.ID, strings.Repeat("3", 64)}, &j) {
		t.Fatal("bad release identity")
	}
	c, stop := context.WithCancel(context.Background())
	stop()
	if e := new(WorkerBarrier).ProveReleasedAvailable(c, j); !errors.Is(e, ErrRuntime) {
		t.Fatal("ignored cancellation")
	}
}
