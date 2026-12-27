package api

import (
	"context"
	"strings"
	"sync/atomic"
	"telecloud/backupv2"
	"testing"
)

type syntheticLease struct{ released atomic.Bool }

func (l *syntheticLease) Valid() bool { return !l.released.Load() }
func (l *syntheticLease) Release()    { l.released.Store(true) }
func testSyntheticPermit(context.Context, string) (BackupResourceLease, error) {
	return &syntheticLease{}, nil
}
func TestBackupDeploymentBindsExactScopeAndHoldsLease(t *testing.T) {
	owner := "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	st := &apiFakeStore{scope: backupv2.Scope{OwnerID: owner, AccountID: 1, PeerKind: "channel", PeerID: 2}}
	opt := SecureBackupOptions{Storage: func(context.Context, string) (backupv2.Store, error) { return st, nil }}
	if applyVerifiedBackupDeployment(&opt, &VerifiedBackupDeployment{}) == nil || opt.TransfersApproved {
		t.Fatal("incomplete policy accepted")
	}
	l := &syntheticLease{}
	d := &VerifiedBackupDeployment{ArtifactSHA256: strings.Repeat("f", 64), AcceptanceSHA256: strings.Repeat("a", 64), Limits: backupv2.DefaultLimits(), StageParent: t.TempDir(), PeerID: 3, AccountID: 1, PeerKind: "channel", Acquire: func(context.Context, string) (BackupResourceLease, error) { return l, nil }, Admitted: func() bool { return true }}
	if applyVerifiedBackupDeployment(&opt, d) != nil || !opt.TransfersApproved {
		t.Fatal("fixture deployment rejected")
	}
	if _, e := opt.Storage(context.Background(), owner); e == nil {
		t.Fatal("wrong target accepted")
	}
	st.scope.PeerID = 3
	if _, e := opt.Storage(context.Background(), owner); e != nil {
		t.Fatal(e)
	}
	svc := SecureBackupService{ctx: context.Background(), opt: opt}
	if e := svc.claim("backup", ""); e != nil || !svc.hasLease() || l.released.Load() {
		t.Fatal("lease not held")
	}
	if e := svc.claim("preview", ""); e == nil {
		t.Fatal("duplicate accepted")
	}
	svc.opt.Admitted = func() bool { return false }
	if !svc.hasLease() {
		t.Fatal("normal maintenance drain revoked in-flight lease")
	}
	l.Release()
	if svc.hasLease() {
		t.Fatal("revoked lease stayed valid")
	}
	svc.finish(nil)
	if svc.hasLease() || !l.released.Load() {
		t.Fatal("lease not released")
	}
}

func TestBackupProviderDeniesScopeChangingAfterBinding(t *testing.T) {
	owner := "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	st := &apiFakeStore{scope: backupv2.Scope{OwnerID: owner, AccountID: 1, PeerKind: "channel", PeerID: 3}}
	opt := SecureBackupOptions{Storage: func(context.Context, string) (backupv2.Store, error) { return st, nil }}
	d := &VerifiedBackupDeployment{ArtifactSHA256: strings.Repeat("f", 64), AcceptanceSHA256: strings.Repeat("a", 64), Limits: backupv2.DefaultLimits(), StageParent: t.TempDir(), PeerID: 3, AccountID: 1, PeerKind: "channel", Acquire: testSyntheticPermit, Admitted: func() bool { return true }}
	if e := applyVerifiedBackupDeployment(&opt, d); e != nil {
		t.Fatal(e)
	}
	p, e := opt.Storage(context.Background(), owner)
	if e != nil {
		t.Fatal(e)
	}
	old := st.scope
	st.scope.PeerID = 4
	if _, e = p.CurrentScope(context.Background()); e == nil {
		t.Fatal("scope changed but still accepted")
	}
	for _, s := range []backupv2.Scope{old, st.scope} {
		if _, e = p.Put(context.Background(), s, "fake", []byte("fixture")); e != backupv2.ErrNotWritten {
			t.Fatal("scope change reached write")
		}
	}
	if st.counter != 0 {
		t.Fatal("unexpected mock write")
	}
}
