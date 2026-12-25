package tgclient

import (
	"bytes"
	"errors"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"telecloud/database"
)

func TestMediaStreamMimeIsContainerNotFakeConversion(t *testing.T) {
	generic, matroska, aac, bad := "application/octet-stream", "video/x-matroska", "audio/mp4", "invalid"
	for _, tt := range []struct {
		name   string
		stored *string
		want   string
	}{
		{"sample.mp4", &generic, "video/mp4"},
		{"sample.MKV", nil, "video/x-matroska"},
		{"sample.mkv", &matroska, "video/x-matroska"},
		{"sample.webm", &generic, "video/webm"},
		{"sample.avi", &generic, "video/x-msvideo"},
		{"sample.mov", &generic, "video/quicktime"},
		{"sample.m4a", &aac, "audio/mp4"},
		{"sample.mp3", &bad, "audio/mpeg"},
		{"sample.wav", nil, "audio/wav"},
		{"sample.pdf", &generic, "application/pdf"},
		{"sample.epub", nil, "application/epub+zip"},
	} {
		if got := StreamContentType(database.File{Filename: tt.name, MimeType: tt.stored}); got != tt.want {
			t.Errorf("%s: MIME=%s want=%s", tt.name, got, tt.want)
		}
	}
}

type observedHTTPWriter struct {
	*httptest.ResponseRecorder
	headers int
}

func (w *observedHTTPWriter) WriteHeader(code int) { w.headers++; w.ResponseRecorder.WriteHeader(code) }

type fixtureReadFailure struct{ *bytes.Reader }

func (r fixtureReadFailure) Read(p []byte) (int, error) {
	return 0, errors.New("private storage detail")
}

func TestMediaRangeSeekAndNoStore(t *testing.T) {
	data := []byte("0123456789")
	file := database.File{Filename: "synthetic.mp4", Size: int64(len(data)), CreatedAt: time.Now().Add(-time.Hour)}
	for _, tt := range []struct {
		name, method, rangeValue, body, contentRange string
		status                                       int
	}{
		{"whole", "GET", "", "0123456789", "", 200},
		{"seek", "GET", "bytes=2-5", "2345", "bytes 2-5/10", 206},
		{"suffix", "GET", "bytes=-3", "789", "bytes 7-9/10", 206},
		{"invalid", "GET", "bytes=99-", "invalid range: failed to overlap", "bytes */10", 416},
		{"head", "HEAD", "", "", "", 200},
	} {
		t.Run(tt.name, func(t *testing.T) {
			req := httptest.NewRequest(tt.method, "/stream", nil)
			if tt.rangeValue != "" {
				req.Header.Set("Range", tt.rangeValue)
			}
			w := &observedHTTPWriter{ResponseRecorder: httptest.NewRecorder()}
			if err := serveOpenedTelegramFile(req, w, file, bytes.NewReader(data)); err != nil {
				t.Fatal(err)
			}
			if w.Code != tt.status || !strings.Contains(w.Body.String(), tt.body) || w.Header().Get("Content-Range") != tt.contentRange || w.headers != 1 {
				t.Fatalf("status=%d body=%q content-range=%q headers=%d", w.Code, w.Body.String(), w.Header().Get("Content-Range"), w.headers)
			}
			if !strings.Contains(w.Header().Get("Cache-Control"), "no-store") || w.Header().Get("Accept-Ranges") != "bytes" {
				t.Fatal("seek or private cache guard missing")
			}
			if tt.status < 400 && w.Header().Get("Content-Type") != "video/mp4" {
				t.Fatal("bad playback MIME")
			}
		})
	}
}

func TestMediaFirstReadErrorDoesNotCommitSuccess(t *testing.T) {
	for _, r := range []string{"", "bytes=3-5"} {
		req := httptest.NewRequest("GET", "/stream", nil)
		if r != "" {
			req.Header.Set("Range", r)
		}
		w := &observedHTTPWriter{ResponseRecorder: httptest.NewRecorder()}
		item := database.File{Filename: "synthetic.mp4", Size: 10}
		err := serveOpenedTelegramFile(req, w, item, fixtureReadFailure{bytes.NewReader([]byte("0123456789"))})
		if err == nil || strings.Contains(err.Error(), "private storage detail") || w.headers != 0 || w.Body.Len() != 0 || w.Header().Get("Content-Length") != "" || w.Header().Get("Content-Range") != "" {
			t.Fatal("unexpected committed response or raw diagnostic")
		}
	}
	w := httptest.NewRecorder()
	if err := ServeTelegramFile(httptest.NewRequest("GET", "/stream", nil), w, database.File{}, nil); err == nil || w.Body.Len() != 0 {
		t.Fatal("unavailable storage did not fail before serving")
	}
}
