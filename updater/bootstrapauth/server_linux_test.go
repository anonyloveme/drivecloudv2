//go:build linux

package bootstrapauth

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func testLedger(t *testing.T) string {
	t.Helper()
	if os.Geteuid() != 0 || os.Getegid() != 0 {
		t.Skip("root-only ledger test")
	}
	home, e := os.UserHomeDir()
	if e != nil {
		t.Fatal(e)
	}
	dir, e := os.MkdirTemp(home, "drivecloud-bootstrapauth-test-")
	if e != nil {
		t.Fatal(e)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	return dir
}
func TestDurableOneShotAndPeer(t *testing.T) {
	dir := testLedger(t)
	p := testPlan(time.Now())
	b, e := currentBoot()
	if e != nil {
		t.Fatal(e)
	}
	p.BootID = b
	peer := Peer{23, 65532, 65532}
	verified := true
	verify := func(ctx context.Context, q Peer, x Plan) error {
		if !verified || q != peer || x != p {
			return ErrUnavailable
		}
		return nil
	}
	s := Server{p, dir, verify}
	alive := func() bool { return true }
	call := func(q request) (response, error) { return s.handle(context.Background(), peer, q, alive) }
	if r, e := call(request{Operation: "available"}); e != nil || !r.OK {
		t.Fatal("available")
	}
	if _, e := os.Stat(filepath.Join(dir, "challenge.json")); !os.IsNotExist(e) {
		t.Fatal("GET-equivalent changed ledger")
	}
	if _, e := s.handle(context.Background(), Peer{22, 65532, 65532}, request{Operation: "begin"}, alive); e == nil {
		t.Fatal("wrong peer")
	}
	first, e := call(request{Operation: "begin"})
	if e != nil || first.Challenge == nil {
		t.Fatal("begin")
	}
	if _, e := call(request{Operation: "begin"}); e == nil {
		t.Fatal("duplicate begin")
	}
	if _, e := call(request{"confirm", testPin("e"), testPin("b"), testPin("c")}); e == nil {
		t.Fatal("wrong challenge")
	}
	verified = false
	q := request{"confirm", first.Challenge.ID, testPin("b"), testPin("c")}
	if _, e := call(q); e == nil {
		t.Fatal("peer changed")
	}
	verified = true
	res, e := call(q)
	if e != nil || res.Receipt == nil {
		t.Fatal("confirm")
	}
	if _, e := call(q); e == nil {
		t.Fatal("replay")
	}
	// Restarted process retains the exact same one-shot ledger.
	var r Receipt
	l, e := openLedger(dir)
	if e != nil {
		t.Fatal(e)
	}
	if e := l.read("receipt.json", &r); e != nil || r != *res.Receipt {
		t.Fatal("receipt readback")
	}
	l.Close()
	restarted := Server{p, dir, verify}
	if _, e := restarted.handle(context.Background(), peer, request{Operation: "available"}, alive); e == nil {
		t.Fatal("consumed challenge reopened")
	}
}
func TestUncertainWriteFailClosed(t *testing.T) {
	dir := testLedger(t)
	p := testPlan(time.Now())
	b, e := currentBoot()
	if e != nil {
		t.Fatal(e)
	}
	p.BootID = b
	peer := Peer{23, 65532, 65532}
	s := Server{p, dir, func(context.Context, Peer, Plan) error { return nil }}
	if e := os.WriteFile(filepath.Join(dir, "receipt.json.pending"), []byte("partial"), 0400); e != nil {
		t.Fatal(e)
	}
	if _, e := s.handle(context.Background(), peer, request{Operation: "begin"}, func() bool { return true }); e == nil {
		t.Fatal("ambiguous receipt retried")
	}
}
