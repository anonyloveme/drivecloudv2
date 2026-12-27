package backupwire

import (
	"context"
	"encoding/json"
	"net"
	"strings"
	"telecloud/hostbackup"
	"testing"
	"time"
)

func wireFixture() (hostbackup.Charge, hostbackup.RuntimeID) {
	s := strings.Repeat("a", 64)
	g := hostbackup.Charge{Version: 1, Nonce: s[:32], TargetSHA: s, ReviewSHA: s, ContainerID: s, ArtifactSHA: s, Issued: time.Now().Unix() - 2, Expires: time.Now().Unix() + 20}
	return g, hostbackup.RuntimeID{BinarySHA: s, StartTicks: 40}
}
func pipe(t *testing.T, a Actions) (net.Conn, chan error) {
	t.Helper()
	c, s := net.Pipe()
	c.SetDeadline(time.Now().Add(3 * time.Second))
	s.SetDeadline(time.Now().Add(3 * time.Second))
	r := make(chan error, 1)
	go func() { defer s.Close(); r <- Serve(context.Background(), s, func() bool { return true }, a) }()
	t.Cleanup(func() { c.Close() })
	return c, r
}
func TestPrivateFrames(t *testing.T) {
	g, id := wireFixture()
	count := 0
	a := Actions{State: func() string { return "ready" }, Arm: func(context.Context) error { count++; return nil }, Probe: func(ctx context.Context, r Redeem) (json.RawMessage, error) {
		if _, e := r(ctx, g, id, strings.Repeat("b", 32)); e != nil {
			return nil, e
		}
		return json.RawMessage(`{"fixture":true}`), nil
	}}
	ok := func() bool { return true }
	c, done := pipe(t, a)
	if v, e := State(c, ok); e != nil || v != "ready" || <-done != nil {
		t.Fatal("status")
	}
	c, done = pipe(t, a)
	if Arm(c, ok) != nil || <-done != nil || count != 1 {
		t.Fatal("arm")
	}
	c, done = pipe(t, a)
	raw, e := Probe(context.Background(), c, ok, g, func(_ context.Context, ac hostbackup.Charge, i hostbackup.RuntimeID, h string) (hostbackup.Redemption, error) {
		if ac != g || i != id {
			t.Fatal("identity")
		}
		return hostbackup.Redemption{Version: 1, Nonce: ac.Nonce, ChargeSHA: ac.SHA(), TargetSHA: ac.TargetSHA, Challenge: h, At: time.Now().Unix()}, nil
	})
	if e != nil || string(raw) != `{"fixture":true}` || <-done != nil {
		t.Fatal("duplex", e)
	}
}
func TestPrivateOperatorDeny(t *testing.T) {
	nested := json.RawMessage(`{"x":1,"x":2}`)
	f := Frame{V: 1, Op: "proof", Proof: nested}
	wire, _ := json.Marshal(f)
	if CanonicalJSON(wire, f) {
		t.Fatal("duplicate nested key")
	}
	var approval struct{ Peer int }
	a := []byte(`{"Peer":4,"Peer":7}`)
	json.Unmarshal(a, &approval)
	if CanonicalJSON(a, approval) {
		t.Fatal("ambiguous approval peer")
	}
	g, id := wireFixture()
	c, done := pipe(t, Actions{Probe: func(ctx context.Context, cb Redeem) (json.RawMessage, error) {
		_, e := cb(ctx, g, id, strings.Repeat("2", 32))
		return nil, e
	}})
	_, e := Probe(context.Background(), c, func() bool { return true }, g, func(context.Context, hostbackup.Charge, hostbackup.RuntimeID, string) (hostbackup.Redemption, error) {
		return hostbackup.Redemption{}, ErrClosed
	})
	if e == nil {
		t.Fatal("bad redemption")
	}
	c.Close()
	<-done
	for _, raw := range []string{`{"v":1,"op":"status","op":"arm"}`, `{"v":1,"op":"shell"}`, `{"v":1,"op":"status","path":"bad"}`, `{"v":1,"op":"arm","nonce":"unsolicited"}`, `{"v":0,"op":"arm"}`} {
		c, done = pipe(t, Actions{Arm: func(context.Context) error { t.Fatal("bad arm"); return nil }})
		c.Write([]byte(raw + "\n"))
		if <-done == nil {
			t.Fatal("bad frame accepted")
		}
	}
}
