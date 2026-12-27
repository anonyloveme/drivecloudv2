package backupv2

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func openFixtureControl(t *testing.T, parent string) *Control {
	t.Helper()
	c, e := OpenControl(parent, fakeKey(91))
	if e != nil {
		t.Fatalf("control: %v", e)
	}
	t.Cleanup(func() { _ = c.Close() })
	return c
}
func configureControl(t *testing.T, c *Control) {
	t.Helper()
	ctx := context.Background()
	if e := c.ConfigureRecovery(ctx, fakeKey(29), true); e != nil {
		t.Fatal(e)
	}
	if e := c.ConfirmRecovery(ctx, fakeKey(29)); e != nil {
		t.Fatal(e)
	}
}
func controlStore(c *Control) *memStore { st := newStore(); st.scope.OwnerID = c.OwnerID(); return st }
func (s *memStore) FindExact(ctx context.Context, scope Scope, name string, size int, sha string, created int64, known Ref) (Ref, error) {
	if ctx.Err() != nil || scope != s.scope {
		return Ref{}, ErrScope
	}
	var r Ref
	count := 0
	for _, o := range s.objects {
		if o.scope == scope && o.name == name && len(o.data) == size && hash(o.data) == sha {
			r = o.ref
			count++
		}
	}
	if count != 1 {
		return Ref{}, ErrIntegrity
	}
	return r, nil
}
func TestControlRecoveryOnboardingAndPersistentDailyOptIn(t *testing.T) {
	parent := t.TempDir()
	c := openFixtureControl(t, parent)
	ctx := context.Background()
	s, e := c.KeyStatus(ctx)
	if e != nil || s.Configured || s.Verified || s.Automatic {
		t.Fatal("initial state")
	}
	if e = c.SetAutomatic(ctx, true); !errors.Is(e, ErrKeyUnverified) {
		t.Fatal("enabled without key")
	}
	if e = c.ConfigureRecovery(ctx, fakeKey(29), false); !errors.Is(e, ErrKey) {
		t.Fatal("no save acknowledgment accepted")
	}
	if e = c.ConfigureRecovery(ctx, fakeKey(29), true); e != nil {
		t.Fatal(e)
	}
	if e = c.ConfirmRecovery(ctx, fakeKey(30)); !errors.Is(e, ErrKey) {
		t.Fatal("wrong recovery key confirmed")
	}
	if e = c.SetAutomatic(ctx, true); !errors.Is(e, ErrKeyUnverified) {
		t.Fatal("enabled before key proof")
	}
	if e = c.ConfirmRecovery(ctx, fakeKey(29)); e != nil {
		t.Fatal(e)
	}
	if e = c.ConfigureRecovery(ctx, fakeKey(30), true); e == nil {
		t.Fatal("uncontrolled key replacement")
	}
	if e = c.SetAutomatic(ctx, true); e == nil {
		t.Fatal("unscoped automatic grant")
	}
	if second, e := OpenControl(parent, fakeKey(91)); e == nil {
		_ = second.Close()
		t.Fatal("second controller allowed")
	}
	owner := c.OwnerID()
	if e = c.Close(); e != nil {
		t.Fatal(e)
	}
	raw, e := os.ReadFile(filepath.Join(parent, controlDirName, controlFile))
	if e != nil {
		t.Fatal(e)
	}
	if bytes.Contains(raw, fakeKey(29)) {
		t.Fatal("plaintext recovery key found in catalog")
	}
	c2 := openFixtureControl(t, parent)
	s, e = c2.KeyStatus(ctx)
	if e != nil || !s.Configured || !s.Verified || s.Automatic || c2.OwnerID() != owner {
		t.Fatal("control restart lost state")
	}
	key, e := c2.recovery(ctx, true)
	if e != nil || !bytes.Equal(key, fakeKey(29)) {
		t.Fatal("wrapped key invalid")
	}
	clear(key)
	if e = c2.Close(); e != nil {
		t.Fatal(e)
	}
	wrong, e := OpenControl(parent, fakeKey(92))
	if e != nil {
		t.Fatal(e)
	}
	defer wrong.Close()
	if key, e = wrong.recovery(ctx, true); e == nil || key != nil {
		t.Fatal("wrong wrap key decrypted")
	}
}
func TestJournaledBackupVersionsCatalogAndPreview(t *testing.T) {
	c := openFixtureControl(t, t.TempDir())
	configureControl(t, c)
	st := controlStore(c)
	src, key := fixture(t)
	ctx := context.Background()
	ctx = WithDeploymentProof(ctx, strings.Repeat("ab", 32))
	stageParent := t.TempDir()
	now := time.Now()
	a, e := c.RunBackup(ctx, src, stageParent, key, st, controlLimits(), now, false)
	if e != nil || a.Phase != "committed" || a.Summary == nil || a.Summary.MetadataFiles != 1 {
		t.Fatalf("backup: %v", e)
	}
	before := len(st.writes)
	if _, e = c.RunBackup(ctx, src, stageParent, key, st, controlLimits(), now, true); !errors.Is(e, ErrBusy) || len(st.writes) != before {
		t.Fatal("automatic ran without opt in")
	}
	if e = c.SetScopedAutomatic(ctx, st.scope, true); e == nil {
		t.Fatal("without preview")
	}
	if _, e = c.PreviewRestore(ctx, a.ID, st, stageParent, controlLimits()); e != nil {
		t.Fatal(e)
	}
	bad := st.scope
	bad.PeerID++
	if e = c.SetScopedAutomatic(ctx, bad, true); e == nil {
		t.Fatal("cross peer")
	}
	if e = c.SetScopedAutomatic(WithDeploymentProof(ctx, strings.Repeat("cd", 32)), st.scope, true); e == nil {
		t.Fatal("cross deployment")
	}
	if e = c.SetScopedAutomatic(ctx, st.scope, true); e != nil {
		t.Fatal(e)
	}
	if _, e = c.RunBackup(WithDeploymentProof(ctx, strings.Repeat("cd", 32)), src, stageParent, key, st, controlLimits(), now, true); e == nil {
		t.Fatal("old opt-in on a changed deployment")
	}
	b, e := c.RunBackup(ctx, src, stageParent, key, st, controlLimits(), now.Add(time.Second), true)
	if e != nil || b.ID == a.ID {
		t.Fatal("second version failed", e)
	}
	if _, e = c.RunBackup(ctx, src, stageParent, key, st, controlLimits(), now.Add(time.Second), true); !errors.Is(e, ErrBusy) {
		t.Fatal("daily duplicate")
	}
	rows, e := c.List(ctx, 0, "", 100)
	if e != nil || len(rows) != 2 || rows[0].ID != b.ID || rows[1].ID != a.ID {
		t.Fatal("catalog wrong")
	}
	next, e := c.List(ctx, rows[0].Created, rows[0].ID, 1)
	if e != nil || len(next) != 1 || next[0].ID != a.ID {
		t.Fatal("pagination wrong")
	}
	receipt, e := c.ExportReceipt(ctx, a.ID)
	if e != nil || receipt.ID != a.ID {
		t.Fatal("locator export")
	}
	restored, e := c.PreviewRestore(ctx, a.ID, st, stageParent, controlLimits())
	if e != nil || restored.ID != a.ID || restored.MetadataFiles != 1 {
		t.Fatal("restore preview", e)
	}
	checked, e := c.Entry(ctx, a.ID)
	if e != nil || checked.ValidatedAt <= 0 {
		t.Fatal("restore validation date not durable")
	}
}
func TestDurableUnknownManifestReconcileAfterRestart(t *testing.T) {
	parent := t.TempDir()
	c := openFixtureControl(t, parent)
	configureControl(t, c)
	st := controlStore(c)
	src, key := fixture(t)
	ctx := context.Background()
	sp := t.TempDir()
	a, e := c.RunBackup(ctx, src, sp, key, st, controlLimits(), time.Now(), false)
	if e != nil {
		t.Fatal(e)
	}
	count := len(st.writes)
	st.failAt = st.attempts + count
	st.failMode = "uncertain"
	if _, e = c.RunBackup(ctx, src, sp, key, st, controlLimits(), time.Now().Add(time.Second), false); !errors.Is(e, ErrUncertainCommit) {
		t.Fatal("manifest unknown not detected", e)
	}
	rows, e := c.List(ctx, 0, "", 100)
	if e != nil || len(rows) != 2 || rows[0].Phase != "needs_reconciliation" || rows[0].Summary != nil {
		t.Fatal("uncertain backup shown successful")
	}
	id := rows[0].ID
	attempts := st.attempts
	if _, e = c.ExportReceipt(ctx, id); e == nil {
		t.Fatal("uncertain receipt exported")
	}
	if _, e = c.RunBackup(ctx, src, sp, key, st, controlLimits(), time.Now(), false); !errors.Is(e, ErrBusy) || st.attempts != attempts {
		t.Fatal("uncertain backup blindly retried")
	}
	if e = c.Close(); e != nil {
		t.Fatal(e)
	}
	c2 := openFixtureControl(t, parent)
	res, e := c2.Reconcile(ctx, id, st, sp, controlLimits())
	if e != nil || res.Phase != "committed" || res.Summary == nil {
		t.Fatal("manifest reconciliation", e)
	}
	if st.attempts != attempts {
		t.Fatal("reconciliation uploaded")
	}
	if _, e = c2.ExportReceipt(ctx, a.ID); e != nil {
		t.Fatal("old backup lost")
	}
}
func TestDurableIntentAndIncompleteNoManifest(t *testing.T) {
	parent := t.TempDir()
	c := openFixtureControl(t, parent)
	configureControl(t, c)
	st := controlStore(c)
	ctx := context.Background()
	j, e := c.Reserve(ctx, st.scope, time.Now(), false)
	if e != nil {
		t.Fatal(e)
	}
	data := bytes.Repeat([]byte{2}, 100)
	if e = c.beginIntent(ctx, j, marker(j.ID, -1), data); e == nil {
		t.Fatal("manifest before parts accepted")
	}
	if e = c.beginIntent(ctx, j, marker(j.ID, 1), data); e == nil {
		t.Fatal("out of order accepted")
	}
	if e = c.beginIntent(ctx, j, marker(j.ID, 0), data); e != nil {
		t.Fatal(e)
	}
	// Crash between durable intent and response. No re-send is permitted.
	if e = c.Close(); e != nil {
		t.Fatal(e)
	}
	c2 := openFixtureControl(t, parent)
	if _, e = c2.Reserve(ctx, st.scope, time.Now(), false); !errors.Is(e, ErrBusy) {
		t.Fatal("restart lost pending operation")
	}
	res, e := c2.Reconcile(ctx, j.ID, st, t.TempDir(), controlLimits())
	if !errors.Is(e, ErrNoManifest) || res.Phase != "incomplete" || st.attempts != 0 {
		t.Fatal("incomplete remote action", e)
	}
	if _, e = c2.Reserve(ctx, st.scope, time.Now().Add(time.Second), false); e != nil {
		t.Fatal("cannot start after explicit incomplete close", e)
	}
}
func TestJournalDefiniteNoWriteOnlyRetry(t *testing.T) {
	c := openFixtureControl(t, t.TempDir())
	configureControl(t, c)
	st := controlStore(c)
	src, key := fixture(t)
	ctx := context.Background()
	st.failAt = 2
	st.failMode = "not_written"
	if _, e := c.RunBackup(ctx, src, t.TempDir(), key, st, controlLimits(), time.Now(), false); e != nil {
		t.Fatal(e)
	}
	if st.attempts != len(st.writes)+1 {
		t.Fatal("wrong retry")
	}
}
func controlLimits() Limits {
	l := testLimits()
	l.ChunkBytes = 64 << 10
	l.Timeout = 90 * time.Second
	return l
}

func TestControlRejectsHardlinkedCatalog(t *testing.T) {
	parent := t.TempDir()
	dir := filepath.Join(parent, controlDirName)
	if e := createPrivateDirectory(dir); e != nil {
		t.Fatal(e)
	}
	original := filepath.Join(parent, "synthetic-keep.txt")
	data := []byte("synthetic control alias must not be modified")
	if e := os.WriteFile(original, data, 0600); e != nil {
		t.Fatal(e)
	}
	if e := os.Link(original, filepath.Join(dir, controlFile)); e != nil {
		t.Skip("hardlinks unavailable")
	}
	if c, e := OpenControl(parent, fakeKey(91)); e == nil {
		_ = c.Close()
		t.Fatal("hardlinked catalog accepted")
	}
	actual, e := os.ReadFile(original)
	if e != nil || !bytes.Equal(actual, data) {
		t.Fatal("source alias modified")
	}
}
func TestBackupWorkloadGuardStopsBeforeFurtherSends(t *testing.T) {
	c := openFixtureControl(t, t.TempDir())
	configureControl(t, c)
	st := controlStore(c)
	src, key := fixture(t)
	ctx := context.Background()
	parent := t.TempDir()
	if _, e := c.RunBackupChecked(ctx, src, parent, key, st, controlLimits(), time.Now(), false, func() bool { return false }); !errors.Is(e, ErrBusy) || st.attempts != 0 {
		t.Fatal("busy guard ignored")
	}
	if _, e := c.RunBackupChecked(ctx, src, parent, key, st, controlLimits(), time.Now(), false, func() bool { return st.attempts == 0 }); e == nil || st.attempts != 1 {
		t.Fatal("mid-transfer guard ignored")
	}
	rows, e := c.List(ctx, 0, "", 100)
	if e != nil || len(rows) != 1 || rows[0].Phase != "needs_reconciliation" {
		t.Fatal("partial job not preserved")
	}
	for _, n := range st.writes {
		if strings.HasSuffix(n, "-manifest") {
			t.Fatal("guard admitted manifest")
		}
	}
}
