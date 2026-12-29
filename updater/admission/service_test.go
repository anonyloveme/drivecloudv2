package admission

import (
	"bytes"
	"context"
	"errors"
	"golang.org/x/crypto/bcrypt"
	"io"
	"strings"
	"sync"
	b "telecloud/updatebridge"
	tx "telecloud/updater/transaction"
	"testing"
	"time"
)

func identity(n uint64) tx.Identity {
	i := tx.Identity{Sequence: n, Version: "2.0.0", Commit: strings.Repeat("1", 40), Schema: 3, ManifestSHA256: strings.Repeat("2", 64), ArtifactSHA256: strings.Repeat("3", 64), ArtifactBytes: 128}
	if n == 2 {
		i.Version = "2.0.1"
		i.ManifestSHA256 = strings.Repeat("4", 64)
		i.ArtifactSHA256 = strings.Repeat("5", 64)
		i.Commit = strings.Repeat("6", 40)
	}
	return i
}

type testCatalog struct {
	r       Release
	changed bool
}

func (c *testCatalog) Latest(_ context.Context, _ tx.Identity, fresh bool) (*Release, error) {
	if c.changed && fresh {
		return nil, tx.ErrRelease
	}
	v := c.r
	return &v, nil
}
func (c *testCatalog) FetchSelected(context.Context, tx.Identity, tx.Identity, io.Writer) error {
	return nil
}

type memRate struct{ n int }

func (r *memRate) Consume(time.Time) error {
	if r.n >= 5 {
		return errRate
	}
	r.n++
	return nil
}

type memStore struct {
	mu sync.Mutex
	op sync.Mutex
	v  tx.State
}

func (r *memStore) Lock() (func(), error) {
	if !r.op.TryLock() {
		return nil, tx.ErrBusy
	}
	return r.op.Unlock, nil
}
func cloneState(s tx.State) tx.State {
	if s.Job != nil {
		j := *s.Job
		s.Job = &j
	}
	return s
}
func (r *memStore) Load() (tx.State, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	return cloneState(r.v), nil
}
func (r *memStore) Save(s tx.State) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.v = cloneState(s)
	return nil
}

type stoppedDriver struct {
	tx.Driver
	stage chan struct{}
	end   chan struct{}
}

func (d stoppedDriver) Stage(context.Context, string, tx.Identity, tx.Identity) error {
	close(d.stage)
	<-d.end
	return errors.New("test stop before mutation")
}
func TestAdmissionIndependentLoginTicketAndNoDuplicate(t *testing.T) {
	now := time.Now()
	old, next := identity(1), identity(2)
	hash, _ := bcrypt.GenerateFromPassword([]byte("fixture-only"), bcrypt.DefaultCost)
	session := strings.Repeat("s", 40)
	valid := true
	cat := &testCatalog{r: Release{Identity: next, Notes: []string{"fix"}, Expires: now.Add(time.Hour).Unix()}}
	rate := &memRate{}
	obs := func(_ context.Context, _ tx.Identity, tok string, reauth bool) (Binding, error) {
		if tok != session || !valid {
			return Binding{}, errDenied
		}
		x := Binding{ActorSHA: sum([]byte("admin")), CredentialSHA: sum(hash), Expires: now.Add(time.Hour).Unix()}
		if reauth {
			x.Verifier = bytes.Clone(hash)
		}
		return x, nil
	}
	s := &Service{readyFor: func(context.Context, tx.Identity, tx.Identity) error { return nil }, requireApplyRoute: func(context.Context, tx.Identity, tx.Identity) (bool, error) { return false, nil }, actor: sum([]byte("admin")), credential: sum(hash), observe: obs, rate: rate, catalog: cat, current: func(context.Context) (tx.Identity, error) { return old, nil }}
	st := &memStore{v: tx.State{Format: 1, Revision: 1, Installed: old, Highest: old}}
	d := stoppedDriver{stage: make(chan struct{}), end: make(chan struct{})}
	defer close(d.end)
	eng, e := tx.New(st, s, d)
	if e != nil {
		t.Fatal(e)
	}
	s.Engine = eng
	ctx := context.Background()
	sel := next.Selection()
	candidate := &b.Selection{ReleaseID: sel.ReleaseID, ManifestSHA256: sel.ManifestSHA256, ArtifactSHA256: sel.ArtifactSHA256}
	rq := func(cmd, tok string, pass string) b.Request {
		r := b.Request{Protocol: 2, Command: cmd, Session: tok}
		if cmd == "apply" {
			r.Selection = candidate
			r.Password = []byte(pass)
		}
		return r
	}
	for _, c := range []string{"status", "check", "apply"} {
		if r := s.Handle(ctx, rq(c, strings.Repeat("x", 40), "fixture-only")); r.Error != "update_admin_session_required" {
			t.Fatalf("%s accepted wrong session", c)
		}
	}
	if r := s.Handle(ctx, rq("check", session, "")); r.Error != "" || r.View.Candidate.Version != "2.0.1" || !r.View.CanApply {
		t.Fatal("verified check failed")
	}
	if r := s.Handle(ctx, rq("apply", session, "bad")); r.Error != "update_reauth_denied" {
		t.Fatal("wrong password accepted")
	}
	cat.changed = true
	if r := s.Handle(ctx, rq("apply", session, "fixture-only")); r.Error != "update_release_rejected" {
		t.Fatalf("unverified refreshed selection: %s", r.Error)
	}
	cat.changed = false
	r := s.Handle(ctx, rq("apply", session, "fixture-only"))
	if r.Error != "" || r.View.Transaction == nil || r.View.Transaction.Target.Version != "2.0.1" {
		t.Fatalf("durable acceptance: %s", r.Error)
	}
	select {
	case <-d.stage:
	case <-time.After(time.Second):
		t.Fatal("no detached runner")
	}
	if r := s.Handle(ctx, rq("apply", session, "fixture-only")); r.Error != "update_busy" {
		t.Fatal("duplicate accepted")
	}
	if e := s.StillEligible(ctx, next, session); e != nil {
		t.Fatal("valid pre-activation session rejected")
	}
	if e := s.StillEligible(ctx, next, strings.Repeat("x", 40)); e == nil {
		t.Fatal("swapped session")
	}
	valid = false
	if e := s.StillEligible(ctx, next, session); e == nil {
		t.Fatal("revoked admin can still activate")
	}
}
func TestAdmissionNeverTrustsHelperReportedVerifier(t *testing.T) {
	hash, _ := bcrypt.GenerateFromPassword([]byte("dummy-known"), bcrypt.DefaultCost)
	swap, _ := bcrypt.GenerateFromPassword([]byte("dummy-other"), bcrypt.DefaultCost)
	s := &Service{actor: sum([]byte("a")), credential: sum(hash)}
	s.observe = func(context.Context, tx.Identity, string, bool) (Binding, error) {
		return Binding{ActorSHA: s.actor, CredentialSHA: s.credential, Expires: time.Now().Unix() + 10, Verifier: bytes.Clone(swap)}, nil
	}
	if _, e := s.binding(context.Background(), identity(1), strings.Repeat("s", 40), true); e == nil {
		t.Fatal("different private verifier accepted even though digest was supplied separately")
	}
}
