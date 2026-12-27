package api

import (
	"context"
	"sync/atomic"
	"telecloud/backupv2"
	"testing"
	"time"
)

type syntheticGrant struct {
	path               string
	exp                time.Time
	docs               int
	ok                 bool
	consumed, released int
}

func (g *syntheticGrant) ConsumeOnce(context.Context) (func(), error) {
	if g.consumed > 0 {
		return nil, errProbe
	}
	g.consumed++
	return func() { g.released++ }, nil
}
func (g *syntheticGrant) Valid() bool                   { return g.ok }
func (g *syntheticGrant) Scope() (int64, string, int64) { return 1000001, "chat", 2000002 }
func (g *syntheticGrant) StageParent() string           { return g.path }
func (g *syntheticGrant) MaxDocuments() int             { return g.docs }
func (g *syntheticGrant) Expires() time.Time            { return g.exp }
func TestBackupProbeCappedFixtureRoundtripAndNoReplay(t *testing.T) {
	g := &syntheticGrant{path: t.TempDir(), ok: true, docs: 8, exp: time.Now().Add(90 * time.Second)}
	var once atomic.Bool
	st := &apiFakeStore{objects: map[backupv2.Ref]apiFakeObject{}}
	opened := 0
	writerHolds := 0
	mk := func(_ context.Context, owner string) (backupv2.Store, error) {
		opened++
		a, k, p := g.Scope()
		st.scope = backupv2.Scope{OwnerID: owner, AccountID: a, PeerKind: k, PeerID: p}
		return st, nil
	}
	take := func() (func(), bool) { writerHolds++; return func() { writerHolds-- }, true }
	r, e := runProbeFixture(context.Background(), g, mk, &once, take)
	if e != nil || !r.SourceUnchanged || !r.Info.SyntheticMasterMatches || !r.Info.SyntheticRowMatches || !r.Info.RestoreVerified || r.Info.Attempts != r.Info.PlannedDocs || r.Info.Attempts != int(st.counter) || r.Info.Readbacks < r.Info.Attempts || r.Info.Attempts > 8 || g.released != 1 || writerHolds != 0 {
		t.Fatalf("synthetic probe result: %v %#v", e, r)
	}
	if _, e = runProbeFixture(context.Background(), g, mk, &once, take); e == nil || opened != 1 || g.consumed != 1 || writerHolds != 0 {
		t.Fatal("nonce replay or leaked writer lease")
	}
}
func TestBackupProbeDenyWrongPeerNoSend(t *testing.T) {
	g := &syntheticGrant{path: t.TempDir(), ok: true, docs: 8, exp: time.Now().Add(90 * time.Second)}
	st := &apiFakeStore{objects: map[backupv2.Ref]apiFakeObject{}}
	var once atomic.Bool
	r, e := runProbeFixture(context.Background(), g, func(_ context.Context, owner string) (backupv2.Store, error) {
		st.scope = backupv2.Scope{OwnerID: owner, AccountID: 1000001, PeerKind: "chat", PeerID: 666}
		return st, nil
	}, &once, func() (func(), bool) { return func() {}, true })
	if e == nil || r.SourceUnchanged || st.counter != 0 || g.released != 1 {
		t.Fatal("incorrect synthetic destination")
	}
}
func TestBackupProbeBudgetBeforeStore(t *testing.T) {
	g := &syntheticGrant{path: t.TempDir(), ok: true, docs: 1, exp: time.Now().Add(time.Minute)}
	var once atomic.Bool
	if _, e := runProbeFixture(context.Background(), g, func(context.Context, string) (backupv2.Store, error) {
		t.Fatal("unused store should not open")
		return nil, nil
	}, &once, func() (func(), bool) { return func() {}, true }); e == nil || g.released != 1 {
		t.Fatal("cap or release")
	}
}
