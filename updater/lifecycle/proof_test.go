package lifecycle

import (
	"encoding/json"
	"strings"
	"telecloud/releaseprobe"
	"telecloud/stageguard"
	tx "telecloud/updater/transaction"
	"testing"
	"time"
)

func h(n int, c string) string { return strings.Repeat(c, n) }
func ident(seq uint64) tx.Identity {
	v := "2.0.0"
	tag := "b"
	if seq > 1 {
		v = "2.0.1"
		tag = "c"
	}
	return tx.Identity{Sequence: seq, Version: v, Commit: h(40, tag), Schema: 1, ManifestSHA256: h(64, "e"), ArtifactSHA256: h(64, tag), ArtifactBytes: 65536}
}
func TestFreshProbeBindsWholeClaim(t *testing.T) {
	n := ident(2)
	q := releaseprobe.Request{Protocol: 1, Job: h(32, "d"), ArtifactSHA: n.ArtifactSHA256, SnapshotSHA: h(64, "f"), Nonce: h(64, "1")}
	r := releaseprobe.Response{Protocol: 1, Ready: true, Job: q.Job, ArtifactSHA: q.ArtifactSHA, SnapshotSHA: q.SnapshotSHA, Nonce: q.Nonce, Commit: n.Commit, SchemaDigest: h(64, "2"), LoginSHA: h(64, "8"), DataDev: 43, DataIno: 171}
	encode := func(v any) []byte { b, _ := json.Marshal(v); return b }
	check := func(z releaseprobe.Response) bool {
		reply, e := offlineReply(encode(z), q, n, r.SchemaDigest, 43, 171)
		return e == nil && reply.OK(n, q.SnapshotSHA)
	}
	if !check(r) {
		t.Fatal("valid")
	}
	for _, modify := range []func(*releaseprobe.Response){func(z *releaseprobe.Response) { z.Ready = false }, func(z *releaseprobe.Response) { z.Nonce = h(64, "b") }, func(z *releaseprobe.Response) { z.DataIno++ }, func(z *releaseprobe.Response) { z.Commit = h(40, "f") }, func(z *releaseprobe.Response) { z.SchemaDigest = h(64, "3") }, func(z *releaseprobe.Response) { z.SnapshotSHA = h(64, "9") }} {
		z := r
		modify(&z)
		if check(z) {
			t.Fatal("unbound claim")
		}
	}
	b := append(encode(r), byte(' '))
	if _, e := offlineReply(b, q, n, r.SchemaDigest, 43, 171); e == nil {
		t.Fatal("noncanonical")
	}
}
func TestJournalBoundaryChangesOnRevisionAndNoPrematurePromote(t *testing.T) {
	now := time.Unix(105, 0)
	o, n := ident(1), ident(2)
	job, p := h(32, "d"), h(64, "f")
	s := tx.State{Format: 1, Revision: 9, Installed: o, Highest: n, Job: &tx.Job{ID: job, Old: o, Next: n, Phase: tx.TrialPending, UpdatedUnix: 100, SnapshotSHA256: p}}
	if _, e := journal(s, job, o, n, p, tx.TrialPending, now); e != nil {
		t.Fatal(e)
	}
	if _, e := journal(s, job, o, n, p, tx.ActivatePending, now); e == nil {
		t.Fatal("before activation")
	}
	s.Job.Phase = tx.ActivatePending
	if _, e := journal(s, job, o, n, p, tx.ActivatePending, now); e == nil {
		t.Fatal("unarmed")
	}
	s.Job.Irreversible = true
	a, e := journal(s, job, o, n, p, tx.ActivatePending, now)
	if e != nil {
		t.Fatal(e)
	}
	s.Revision++
	b, e := journal(s, job, o, n, p, tx.ActivatePending, now)
	if e != nil || len(a) != 64 || a == b {
		t.Fatal("immutable journal ref")
	}
	if _, e = journal(s, job, o, n, p, tx.ActivatePending, now.Add(time.Hour)); e == nil {
		t.Fatal("expired")
	}
}
func TestStagedPublicIsNotPublicAdmission(t *testing.T) {
	id := stageguard.Identity{Version: "2.0.1", Commit: h(40, "b"), MigrationDigest: h(64, "c")}
	v := stageguard.Evidence{AdminConfigured: true, AdminHashValid: true, SchemaVerified: true, EmbeddedAssetsVerified: true, ReceiptQuarantineVerified: true, NoUnquarantinedTaskRows: true, NoPendingCleanupJobs: true, CleanupHeld: true, BackupHeld: true, MainTelegramAuthorized: true, MainTelegramRunning: true, MainStorageIdentityVerified: true, LogGroupVerified: true, MainSessionBuffered: true, BotPoolParked: true, RemoteWorkerParked: true}
	s := stageguard.Status{Phase: "staged_closed", Identity: id, Challenge: h(64, "a"), Evidence: v, ReadyForPrivatePromotion: true}
	check := func(s stageguard.Status, positive bool, boundary string) bool {
		b, _ := json.Marshal(stageguard.Response{OK: true, Status: s})
		_, e := stageReply(b, id, positive, boundary)
		return e == nil
	}
	if !check(s, false, "") {
		t.Fatal("valid private")
	}
	s.Evidence.BackupHeld = false
	if check(s, false, "") {
		t.Fatal("missing fence")
	}
	s.Phase = "promoted"
	s.Challenge = ""
	s.ReadyForPrivatePromotion = false
	s.PublicHTTPAdmitted = true
	s.PossibleWritesBoundary = true
	s.ExternalBoundarySHA = h(64, "d")
	if !check(s, true, s.ExternalBoundarySHA) || check(s, true, h(64, "b")) || check(s, false, "") {
		t.Fatal("promotion identity")
	}
}

func TestGenesisClassificationUsesActualIdentity(t *testing.T) {
	a, f := ident(1), ident(2)
	f.Version = "2.0.2"
	conflict := f
	conflict.ArtifactSHA256 = h(64, "9")
	later := ident(3)
	later.Version = "2.0.3"
	for _, c := range []struct {
		name          string
		id, base      tx.Identity
		first, reject bool
	}{
		{"ordinary-A", a, a, true, false},
		{"ordinary-A-then-2.0.2", f, a, false, false},
		{"actual-forward-genesis", f, f, true, false},
		{"actual-forward-next", later, f, false, false},
		{"forward-equivocation", conflict, f, false, true},
		{"forward-regression-to-A", a, f, false, true},
		{"missing-genesis", f, tx.Identity{}, false, true},
	} {
		t.Run(c.name, func(t *testing.T) {
			first, e := classifyGenesis(c.id, c.base)
			if first != c.first || (e != nil) != c.reject {
				t.Fatalf("classification %t %v", first, e)
			}
		})
	}
}
