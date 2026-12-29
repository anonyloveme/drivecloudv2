//go:build linux

package bootstrapauth

import (
	"context"
	"encoding/json"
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
	s := Server{plan: p, ledgerDir: dir, verify: verify}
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
	restarted := Server{plan: p, ledgerDir: dir, verify: verify}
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
	s := Server{plan: p, ledgerDir: dir, verify: func(context.Context, Peer, Plan) error { return nil }}
	if e := os.WriteFile(filepath.Join(dir, "receipt.json.pending"), []byte("partial"), 0400); e != nil {
		t.Fatal(e)
	}
	if _, e := s.handle(context.Background(), peer, request{Operation: "begin"}, func() bool { return true }); e == nil {
		t.Fatal("ambiguous receipt retried")
	}
}

// The signed installed UI is unchanged: Begin expects the three JSON fields,
// 2.0.2 and expiry greater than browser now but at most browser now+120s.
// Client clock difference measured -1.5..3.6s; Begin timeout 10s. Check all
// bounded millisecond offsets and successful response times with integer floor.
func TestFreshSuccessorChallengeFitsInstalledUI(t *testing.T) {
	now := time.Unix(1798556000, 999000000)
	p := testPlan(now)
	s := Server{plan: p, freshSuccessor: true}
	c := Challenge{ID: testPin("f"), Version: Version, ExpiresUnix: s.challengeExpiry(now)}
	if c.ExpiresUnix != now.Unix()+90 || !c.valid(now, p) {
		t.Fatal("incorrect fresh TTL")
	}
	var fields map[string]any
	if e := json.Unmarshal(encode(c), &fields); e != nil || len(fields) != 3 || fields["challenge_id"] != c.ID || fields["version"] != "2.0.2" || fields["expires_unix"] != float64(c.ExpiresUnix) {
		t.Fatal("installed UI JSON contract changed")
	}
	for offset := -1500; offset <= 3600; offset += 100 {
		for delay := 0; delay < 10000; delay += 100 {
			browserNow := now.Add(time.Duration(offset+delay) * time.Millisecond).Unix()
			if c.ExpiresUnix <= browserNow || c.ExpiresUnix > browserNow+120 {
				t.Fatal("fresh challenge outside browser contract")
			}
			if delay+15000 >= 90000 {
				t.Fatal("confirm deadline exceeds fresh window")
			}
		}
	}
	old := Server{plan: p}
	if old.challengeExpiry(now) != now.Unix()+120 {
		t.Fatal("historical issuance changed")
	}
	p.ExpiresUnix = now.Unix() + 35
	s.plan = p
	if s.challengeExpiry(now) != p.ExpiresUnix {
		t.Fatal("challenge exceeds context")
	}
}

func TestFreshSuccessorOneShotAndReplay(t *testing.T) {
	dir := testLedger(t)
	p := testPlan(time.Now())
	b, e := currentBoot()
	if e != nil {
		t.Fatal(e)
	}
	p.BootID = b
	peer := Peer{23, 65532, 65532}
	verify := func(ctx context.Context, q Peer, plan Plan) error {
		if q != peer || plan != p {
			return ErrUnavailable
		}
		return nil
	}
	l, e := openLedger(dir)
	if e != nil {
		t.Fatal(e)
	}
	if !l.empty() {
		t.Fatal("new ledger not recognized")
	}
	l.Close()
	s := Server{plan: p, ledgerDir: dir, verify: verify, freshSuccessor: true}
	alive := func() bool { return true }
	call := func(q request) (response, error) { return s.handle(context.Background(), peer, q, alive) }
	before := time.Now().Unix()
	first, e := call(request{Operation: "begin"})
	if e != nil || first.Challenge == nil || first.Challenge.ExpiresUnix > before+91 || first.Challenge.ExpiresUnix < before+90 {
		t.Fatal("fresh begin failed or incorrect TTL")
	}
	if _, e = call(request{Operation: "begin"}); e == nil {
		t.Fatal("duplicate begin")
	}
	l, e = openLedger(dir)
	if e != nil {
		t.Fatal(e)
	}
	if l.empty() {
		t.Fatal("previous challenge qualifies as fresh startup")
	}
	l.Close()
	wrong := request{"confirm", testPin("e"), testPin("b"), testPin("c")}
	if _, e = call(wrong); e == nil {
		t.Fatal("wrong challenge accepted")
	}
	good := request{"confirm", first.Challenge.ID, testPin("b"), testPin("c")}
	if res, e := call(good); e != nil || res.Receipt == nil {
		t.Fatal("valid local test confirmation failed")
	}
	if _, e = call(good); e == nil {
		t.Fatal("consumed nonce replay")
	}
	if _, e = call(request{Operation: "begin"}); e == nil {
		t.Fatal("second begin after receipt")
	}
}
