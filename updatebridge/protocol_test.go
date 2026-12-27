package updatebridge

import (
	"bytes"
	"context"
	"encoding/binary"
	"io"
	"net"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestUpdateBridgeRejectsBadFraming(t *testing.T) {
	for _, raw := range []string{`{"protocol":2,"protocol":2}`, `{}`, `{"command":"reboot"}`, strings.Repeat("x", MaxFrame+1)} {
		var buf bytes.Buffer
		_ = binary.Write(&buf, binary.BigEndian, uint32(len(raw)))
		buf.WriteString(raw)
		var req Request
		if readFrame(&buf, &req) == nil {
			t.Fatal("accepted noncanonical request")
		}
	}
}
func TestUpdateBridgePeerDenied(t *testing.T) {
	a, c := net.Pipe()
	defer c.Close()
	go ServeOne(context.Background(), a, false, ServiceFunc(func(context.Context, Request) Response { t.Error("unexpected service dispatch"); return Response{} }))
	tmp := make([]byte, 1)
	if _, err := c.Read(tmp); err == nil {
		t.Fatal("peer accepted")
	}
}
func TestUpdateBridgeMaintenancePublicProjection(t *testing.T) {
	for _, p := range []string{"preparing", "snapshot_pending", "manual_forward", "secret path"} {
		r := httptest.NewRequest("GET", MaintenancePath, nil)
		w := httptest.NewRecorder()
		MaintenanceStatus(func() (string, bool) { return p, true }).ServeHTTP(w, r)
		if p == "secret path" {
			if w.Code != 503 || strings.Contains(w.Body.String(), p) {
				t.Fatal("unrecognized phase disclosed")
			}
		} else if w.Code != 200 || !strings.Contains(w.Body.String(), "\"maintenance\":true") || !strings.Contains(w.Header().Get("Cache-Control"), "no-store") {
			t.Fatal("bad projection", p)
		}
	}
}

func TestUpdateBridgeRequiresCorrectTerminalIdentity(t *testing.T) {
	current := Identity{"2.0.0", 1}
	next := Identity{"2.0.1", 2}
	for _, tc := range []struct {
		phase    string
		observed Identity
		valid    bool
	}{
		{"complete", current, false}, {"complete", next, true}, {"rolled_back", current, true}, {"rolled_back", next, false}, {"rollback_pending", next, true},
	} {
		r := Response{Protocol: Version, View: &View{Installed: tc.observed, Transaction: &Progress{ID: strings.Repeat("a", 32), Phase: tc.phase, Target: next}}}
		if r.valid() != tc.valid {
			t.Fatalf("wrong terminal validation: %s", tc.phase)
		}
	}
}
func TestUpdateBridgeDefinitivePreDispatchOnly(t *testing.T) {
	req := Request{Protocol: Version, Command: "status", Session: strings.Repeat("s", 32)}
	_, err := Exchange(context.Background(), func(context.Context) (net.Conn, error) { return nil, io.ErrClosedPipe }, req)
	if err != ErrNotSent {
		t.Fatal("dial failure was not classified as definitely not sent")
	}
	_, err = Exchange(context.Background(), func(context.Context) (net.Conn, error) {
		a, b := net.Pipe()
		go func() { defer a.Close(); var got Request; _ = readFrame(a, &got) }()
		return b, nil
	}, req)
	if err == nil || err == ErrNotSent {
		t.Fatal("lost post-dispatch reply cannot permit replay")
	}
}

func TestIngressTicketIsOpaqueApplyOnly(t *testing.T) {
	v := Request{Protocol: Version, Command: "apply", Session: strings.Repeat("s", 40),
		Selection: &Selection{ReleaseID: "drivecloud-v2-2-2.0.1", ManifestSHA256: strings.Repeat("a", 64), ArtifactSHA256: strings.Repeat("b", 64)},
		Password:  []byte("fixture")}
	if !v.valid() {
		t.Fatal("legacy Apply")
	}
	v.IngressTicket = strings.Repeat("c", 64)
	if !v.valid() {
		t.Fatal("opaque handle rejected syntactically")
	}
	for _, bad := range []string{"https://fixture.example", strings.Repeat("0", 64), strings.Repeat("C", 64), strings.Repeat("a", 63)} {
		v.IngressTicket = bad
		if v.valid() {
			t.Fatal("bad handle accepted")
		}
	}
	v = Request{Protocol: Version, Command: "status", Session: strings.Repeat("s", 40), IngressTicket: strings.Repeat("c", 64)}
	if v.valid() {
		t.Fatal("status accepted ingress handle")
	}
}
