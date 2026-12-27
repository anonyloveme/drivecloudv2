package backupv2

import (
	"context"
	"strings"
	"testing"
	"time"
)

type revokeStore struct {
	*memStore
	revoked bool
	on      string
	gets    int
}

func (r *revokeStore) Put(c context.Context, s Scope, n string, b []byte) (Ref, error) {
	v, e := r.memStore.Put(c, s, n, b)
	if strings.HasSuffix(n, "-manifest") && r.on == "put" {
		r.revoked = true
	}
	return v, e
}
func (r *revokeStore) Get(c context.Context, s Scope, ref Ref, n string, z int) ([]byte, error) {
	v, e := r.memStore.Get(c, s, ref, n, z)
	if strings.HasSuffix(n, "-manifest") {
		r.gets++
		if r.on == "readback" || r.on == "inspect" && r.gets >= 2 {
			r.revoked = true
		}
	}
	return v, e
}
func TestLeaseLossCannotCommitManifestOrRunTwice(t *testing.T) {
	for _, at := range []string{"put", "readback", "inspect"} {
		t.Run(at, func(t *testing.T) {
			c := openFixtureControl(t, t.TempDir())
			configureControl(t, c)
			st := &revokeStore{memStore: controlStore(c), on: at}
			src, master := fixture(t)
			parent := t.TempDir()
			ctx := WithDeploymentProof(context.Background(), strings.Repeat("ab", 32))
			var id string
			_, e := c.RunBackupChecked(ctx, src, parent, master, st, controlLimits(), time.Now(), false, func() bool { return !st.revoked }, func(j Job) { id = j.ID })
			if e == nil || id == "" || !st.revoked {
				t.Fatal("revocation went undetected")
			}
			j, e := c.Entry(ctx, id)
			if e != nil || j.Phase != "needs_reconciliation" || j.ValidatedAt != 0 {
				t.Fatal("incorrect durable state", j.Phase, e)
			}
			count := len(st.writes)
			if _, e = c.RunBackup(ctx, src, parent, master, st, controlLimits(), time.Now(), false); e == nil || count != len(st.writes) {
				t.Fatal("possible send repeated")
			}
			i, e := c.intent(ctx, id, marker(id, -1))
			if e != nil || !i.Ref.valid() || i.Phase == "not_written" {
				t.Fatal("sent ref lost")
			}
			st.revoked = false
			st.on = ""
			if _, e = c.ReconcileChecked(ctx, id, st, parent, controlLimits(), func() bool { return true }); e != nil || count != len(st.writes) {
				t.Fatal("reconcile failed or resent", e)
			}
			if e = c.SetScopedAutomatic(ctx, st.scope, true); e == nil {
				t.Fatal("reconcile alone activated daily")
			}
			st.on = "readback"
			if _, e = c.PreviewRestoreChecked(ctx, id, st, parent, controlLimits(), func() bool { return !st.revoked }); e == nil {
				t.Fatal("revoked preview marked")
			}
			if e = c.SetScopedAutomatic(ctx, st.scope, true); e == nil {
				t.Fatal("revoked preview qualified")
			}
		})
	}
}
