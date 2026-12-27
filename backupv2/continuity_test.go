package backupv2

import (
	"context"
	"os"
	"testing"
)

func TestReadOnlyCarryControlStamp(t *testing.T) {
	if os.Getenv("DC_TEST_TWO") == "" {
		t.Skip("isolated native fixture")
	}
	p := t.TempDir()
	ctrl := openFixtureControl(t, p)
	ctx := context.Background()
	key, flags, e := ReadContinuity(ctx, p)
	if e != nil || !validHex(key, 32) || !validHex(flags, 32) {
		t.Fatal("initial read", e)
	}
	if k, f, e := ReadContinuity(ctx, p); e != nil || k != key || f != flags {
		t.Fatal("not stable")
	}
	if _, e := ctrl.db.ExecContext(ctx, "UPDATE control_meta SET wrapped_recovery=?, recovery_verified=1 WHERE id=1", []byte("fixture-wrapped-not-a-real-secret")); e != nil {
		t.Fatal(e)
	}
	if changed, f, e := ReadContinuity(ctx, p); e != nil || changed == key || f != flags {
		t.Fatal("changed wrapped recovery not detected", e)
	}
	if _, e := ctrl.db.ExecContext(ctx, "UPDATE control_meta SET automatic=1 WHERE id=1"); e != nil {
		t.Fatal(e)
	}
	if _, _, e = ReadContinuity(ctx, p); e == nil {
		t.Fatal("automatic state without its qualified scoped target accepted")
	}
}
