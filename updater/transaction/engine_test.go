package transaction

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"
)

func id(n uint64) Identity {
	return Identity{n, fmt.Sprintf("2.0.%d", n), fmt.Sprintf("%040x", n), 4, fmt.Sprintf("%064x", n+10), fmt.Sprintf("%064x", n+20), 4096}
}
func cp(s State) State {
	if s.Job != nil {
		j := *s.Job
		s.Job = &j
	}
	return s
}

type mem struct {
	mu        sync.Mutex
	locked    bool
	s         State
	history   []State
	failpoint Phase
	failed    bool
}

func (m *mem) Lock() (func(), error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.locked {
		return nil, ErrBusy
	}
	m.locked = true
	return func() { m.mu.Lock(); m.locked = false; m.mu.Unlock() }, nil
}
func (m *mem) Load() (State, error) { m.mu.Lock(); defer m.mu.Unlock(); return cp(m.s), nil }
func (m *mem) Save(s State) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if !m.locked || !legal(m.s, s) {
		return ErrState
	}
	if s.Job.Phase == m.failpoint {
		m.failed = true
		return ErrState
	}
	m.s = cp(s)
	m.history = append(m.history, cp(s))
	return nil
}
func (m *mem) settled(t *testing.T) State {
	t.Helper()
	for i := 0; i < 2000; i++ {
		m.mu.Lock()
		locked := m.locked
		s := cp(m.s)
		m.mu.Unlock()
		if !locked {
			return s
		}
		time.Sleep(time.Millisecond)
	}
	t.Fatal("transaction did not finish")
	return State{}
}

type authority struct {
	next    Identity
	expired bool
}

func (a *authority) Resolve(_ context.Context, c Credentials, s Selection, old Identity) (Identity, error) {
	if c != cred() || s != a.next.Selection() {
		return Identity{}, ErrApproval
	}
	return a.next, nil
}
func (a *authority) StillEligible(context.Context, Identity, string) error {
	if a.expired {
		return ErrApproval
	}
	return nil
}

type fake struct {
	errAt     string
	calls     []string
	enter     chan struct{}
	release   chan struct{}
	gBad      bool
	proofBad  bool
	healthBad bool
	store     *mem
	badOrder  bool
	proof     SnapshotProof
}

func (f *fake) hit(s string) error {
	f.calls = append(f.calls, s)
	if f.errAt == s {
		return ErrControl
	}
	return nil
}
func (f *fake) Stage(context.Context, string, Identity, Identity) error {
	if f.enter != nil {
		close(f.enter)
		<-f.release
	}
	return f.hit("stage")
}
func (f *fake) Maintenance(context.Context, string, Identity) error { return f.hit("maintenance") }
func (f *fake) Drain(_ context.Context, _ string, i Identity) (Gate, error) {
	return Gate{true, true, true, true, true, true, true, true, true, !f.gBad, 0, i.ArtifactSHA256}, f.hit("drain")
}
func (f *fake) StopOld(context.Context, string, Identity) error     { return f.hit("stop") }
func (f *fake) SealStopped(context.Context, string, Identity) error { return f.hit("seal") }
func (f *fake) SnapshotClone(_ context.Context, _ string, i Identity) (SnapshotProof, error) {
	h := i.ArtifactSHA256
	p := SnapshotProof{h, h, h, h, h, h, h, h, h}
	if f.proofBad {
		p.Worker = ""
	}
	f.proof = p
	return p, f.hit("snapshot")
}
func (f *fake) TrialOffline(context.Context, string, Identity, SnapshotProof) error {
	return f.hit("trial")
}
func (f *fake) ProbeOffline(_ context.Context, _ string, i Identity, p SnapshotProof) (Health, error) {
	return Health{i, digest(p), true, true, !f.healthBad, true, true, true}, f.hit("probe")
}
func (f *fake) RestoreBeforeActivation(context.Context, string, Identity, Phase) error {
	if s, _ := f.store.Load(); s.Job.Irreversible {
		f.badOrder = true
	}
	return f.hit("restore")
}
func (f *fake) ActivatePrivate(context.Context, string, Identity, SnapshotProof) error {
	if s, _ := f.store.Load(); !s.Job.Irreversible || s.Job.Phase != ActivatePending {
		f.badOrder = true
	}
	return f.hit("activate")
}
func (f *fake) VerifyPrivate(context.Context, string, Identity, SnapshotProof) error {
	return f.hit("private")
}
func (f *fake) OpenPublic(context.Context, string, Identity) error {
	if s, _ := f.store.Load(); !s.Job.Irreversible || s.Job.Phase != OpenPending {
		f.badOrder = true
	}
	return f.hit("open")
}
func (f *fake) VerifyPublic(context.Context, string, Identity) error     { return f.hit("public") }
func (f *fake) QuarantinePublic(context.Context, string, Identity) error { return f.hit("quarantine") }
func cred() Credentials                                                  { return Credentials{strings.Repeat("s", 32), strings.Repeat("t", 32)} }
func setup(t *testing.T) (*Engine, *mem, *fake, *authority) {
	t.Helper()
	m := &mem{s: State{1, 1, id(1), id(1), nil}}
	f := &fake{store: m}
	a := &authority{next: id(2)}
	e, err := New(m, a, f)
	if err != nil {
		t.Fatal(err)
	}
	e.pause = time.Microsecond
	return e, m, f, a
}
func accepted(t *testing.T, e *Engine, a *authority) string {
	t.Helper()
	s, err := e.Start(context.Background(), cred(), a.next.Selection())
	if err != nil || !hex32.MatchString(s) {
		t.Fatalf("start: %s %v", s, err)
	}
	return s
}
func has(ss []string, s string) bool {
	for _, x := range ss {
		if x == s {
			return true
		}
	}
	return false
}
func TestTwoReleasesBrowserDropAndSerial(t *testing.T) {
	e, m, f, a := setup(t)
	f.enter = make(chan struct{})
	f.release = make(chan struct{})
	ctx, cancel := context.WithCancel(context.Background())
	job, err := e.Start(ctx, cred(), a.next.Selection())
	if err != nil {
		t.Fatal(err)
	}
	cancel()
	<-f.enter
	if st, _ := e.Status(); st.Job.ID != job {
		t.Fatal("lost ticket")
	}
	if _, err = e.Start(context.Background(), cred(), a.next.Selection()); !errors.Is(err, ErrBusy) {
		t.Fatal("double click was not fenced")
	}
	close(f.release)
	got := m.settled(t)
	if got.Job.Phase != Complete || got.Installed != id(2) || f.badOrder {
		t.Fatal(got, f.calls)
	}
	f.enter = nil
	a.next = id(3)
	other := accepted(t, e, a)
	got = m.settled(t)
	if other == job || got.Installed != id(3) || got.Job.Phase != Complete {
		t.Fatal(got)
	}
}
func TestFailureMatrix(t *testing.T) {
	cases := []struct {
		s                   string
		want                Phase
		restore, quarantine bool
	}{
		{"stage", Blocked, false, false}, {"maintenance", RolledBack, true, false}, {"drain", RolledBack, true, false}, {"stop", RolledBack, true, false}, {"seal", RolledBack, true, false}, {"snapshot", RolledBack, true, false}, {"trial", RolledBack, true, false}, {"probe", RolledBack, true, false}, {"activate", ManualForward, false, false}, {"private", ManualForward, false, false}, {"open", ManualForward, false, true}, {"public", ManualForward, false, true}}
	for _, tc := range cases {
		t.Run(tc.s, func(t *testing.T) {
			e, m, f, a := setup(t)
			f.errAt = tc.s
			accepted(t, e, a)
			s := m.settled(t)
			if s.Job.Phase != tc.want || s.Installed != id(1) || has(f.calls, "restore") != tc.restore || has(f.calls, "quarantine") != tc.quarantine || f.badOrder {
				t.Fatal(s, f.calls)
			}
			if tc.want == ManualForward {
				if CrashDisposition(s) != "hold_forward_only" {
					t.Fatal(s)
				}
				if _, err := e.Start(context.Background(), cred(), a.next.Selection()); err != ErrBusy {
					t.Fatal(err)
				}
			}
		})
	}
}
func TestAllWriterAndProofRequired(t *testing.T) {
	for _, kind := range []string{"writer", "snapshot", "offline"} {
		t.Run(kind, func(t *testing.T) {
			e, m, f, a := setup(t)
			f.gBad = kind == "writer"
			f.proofBad = kind == "snapshot"
			f.healthBad = kind == "offline"
			accepted(t, e, a)
			s := m.settled(t)
			if s.Job.Phase != RolledBack || has(f.calls, "activate") {
				t.Fatal(s, f.calls)
			}
		})
	}
}
func TestRollbackFailureAndExpiredAuthority(t *testing.T) {
	e, m, f, a := setup(t)
	a.expired = true
	accepted(t, e, a)
	if s := m.settled(t); s.Job.Phase != Blocked || has(f.calls, "maintenance") {
		t.Fatal(s)
	}
	e, m, f, a = setup(t)
	f.gBad = true
	f.errAt = "restore"
	accepted(t, e, a)
	if s := m.settled(t); s.Job.Phase != ManualRecovery || s.AllowsNew() {
		t.Fatal(s)
	}
}
func TestPersistBeforeEffect(t *testing.T) {
	for _, k := range []struct {
		phase  Phase
		absent string
	}{{Preparing, "stage"}, {MaintPending, "maintenance"}, {Draining, "drain"}, {StopPending, "stop"}, {SnapshotPending, "snapshot"}, {TrialPending, "trial"}, {ActivatePending, "activate"}, {OpenPending, "open"}} {
		t.Run(string(k.phase), func(t *testing.T) {
			e, m, f, a := setup(t)
			m.failpoint = k.phase
			accepted(t, e, a)
			s := m.settled(t)
			if !m.failed || has(f.calls, k.absent) || s.AllowsNew() {
				t.Fatal(s, f.calls)
			}
		})
	}
}
func TestTamperingAndDowngrade(t *testing.T) {
	e, m, _, a := setup(t)
	sel := a.next.Selection()
	sel.ArtifactSHA256 = id(8).ArtifactSHA256
	if _, err := e.Start(context.Background(), cred(), sel); err == nil {
		t.Fatal("tampered")
	}
	bad := cred()
	bad.SessionProof = ""
	if _, err := e.Start(context.Background(), bad, a.next.Selection()); err == nil {
		t.Fatal("unauthorized")
	}
	a.next = id(4)
	a.expired = true
	accepted(t, e, a)
	state := m.settled(t)
	if state.Highest != id(4) {
		t.Fatal(state)
	}
	for _, n := range []Identity{id(1), id(2), func() Identity { x := id(4); x.Commit = id(7).Commit; return x }(), func() Identity { x := id(5); x.Schema++; return x }()} {
		a.next = n
		if _, err := e.Start(context.Background(), cred(), n.Selection()); err == nil {
			t.Fatal("bad floor/schema accepted")
		}
	}
}
func TestFailClosedRecovery(t *testing.T) {
	e, m, _, a := setup(t)
	accepted(t, e, a)
	m.settled(t)
	for _, s := range m.history {
		d := CrashDisposition(s)
		if s.Job.Phase == Complete && d != "settled" || s.Job.Phase != Complete && s.Job.Irreversible && d != "hold_forward_only" || !s.Job.Irreversible && d != "hold_pre_activation_reconcile" {
			t.Fatal(s, d)
		}
	}
}
