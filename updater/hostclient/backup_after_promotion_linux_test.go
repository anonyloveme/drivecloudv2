//go:build linux

package hostclient

import (
	"context"
	"strings"
	"telecloud/hostbackup"
	tx "telecloud/updater/transaction"
	"testing"
	"time"
)

func TestBackupPostPromotionRequiresSeparateApprovalAndSealedJob(t *testing.T) {
	got, e := ((*Docker)(nil)).BackupAfterPromotion(context.Background(), BackupPromotion{})
	if e != nil || got.State != "not_requested" {
		t.Fatal("default must do nothing")
	}
	h := strings.Repeat("a", 64)
	c := strings.Repeat("b", 40)
	next := tx.Identity{Sequence: 2, Version: "2.2.3", Commit: c, Schema: 1, ManifestSHA256: h, ArtifactSHA256: h, ArtifactBytes: 80}
	old := next
	old.Sequence = 1
	job := strings.Repeat("c", 32)
	v := BackupPromotion{Intent: RuntimeIntent{Job: job, Next: next, Old: RuntimeBinding{Identity: old}}, Pin: CandidatePin{CID: h, Plan: CandidatePlan{Job: job, Private: true, SpecSHA: h}}, Seen: Observed{CID: h, SpecSHA: h, ArtifactSHA: h, Process: "73/4/now"}, Trust: hostbackup.Trust{Repository: "fixture/repo", SignerSHA: h}, Release: hostbackup.ReleaseReceipt{Repository: "fixture/repo", SignerSHA: h, ArtifactSHA: h, Authenticated: true}}
	j := &tx.Job{ID: job, Next: next, Old: old, Irreversible: true, Phase: tx.OpenPending}
	a := BackupApproval{Version: 1, Purpose: "single-existing-session-synthetic-backup", Job: job, Repository: "fixture/repo", SignerSHA: h, ManifestSHA: h, ArtifactSHA: h, Commit: c, Sequence: 2, Account: 10, Peer: 12, PeerKind: "chat", MaxDocs: 8, Issued: time.Now().Unix() - 2, Expires: time.Now().Unix() + 20}
	a.DatabaseBytes = 2 << 20
	a.StageBytes = 110 << 20
	a.Chunk = 1 << 20
	v.Pin.Plan.Backup = CandidateBackupCaps{Enabled: true, ArtifactSHA: h, DBMaxBytes: 2 << 20, CapacityBytes: 110 << 20, ChunkBytes: 1 << 20}
	for _, change := range []func(*BackupApproval){func(x *BackupApproval) { x.DatabaseBytes++ }, func(x *BackupApproval) { x.StageBytes++ }, func(x *BackupApproval) { x.Chunk++ }} {
		o := a
		change(&o)
		if approvedJob(o, v, j) {
			t.Fatal("review cap changed relative to reserved volume")
		}
	}
	if !approvedJob(a, v, j) {
		t.Fatal("fixture eligibility")
	}
	j.Irreversible = false
	if approvedJob(a, v, j) {
		t.Fatal("reversible state")
	}
	j.Irreversible = true
	j.Phase = tx.Complete
	if approvedJob(a, v, j) {
		t.Fatal("public/finished")
	}
	j.Phase = tx.OpenPending
	a.Expires = time.Now().Unix() - 1
	if approvedJob(a, v, j) {
		t.Fatal("expired approval")
	}
	b := PrivateBackupBoundary{Job: job, CID: h, SpecSHA: h, ArtifactSHA: h, Process: v.Seen.Process, PrivateIngressReceipt: h, SingleSessionReceipt: h, TLSReceipt: h, WriterFenceReceipt: h, MainAuthorized: true, PrivateOriginHeld: true, AuthenticatedAdminTLS: true, WriterFenceReady: true}
	if !validBackupBoundary(b, v.Intent, v.Pin, v.Seen) {
		t.Fatal("boundary")
	}
	b.PrivateOriginHeld = false
	if validBackupBoundary(b, v.Intent, v.Pin, v.Seen) {
		t.Fatal("public")
	}
}
func TestDedicatedBackupMountAttrs(t *testing.T) {
	for _, r := range []struct {
		s         string
		stage, ok bool
	}{{"12 2 8:1 / /x rw,nosuid,nodev,noexec - ext4 dev rw", true, true}, {"12 2 8:1 / /x rw,nodev - ext4 dev rw", true, false}, {"12 2 8:1 /s /x rw,nosuid,nodev,noexec - xfs dev rw", true, false}, {"18 2 8:1 /x /x ro,nodev - ext4 dev rw", false, true}, {"18 2 8:1 /x /x rw - ext4 dev rw", false, false}} {
		id, e := mountedBackup([]byte(r.s), "/x", r.stage)
		if (e == nil) != r.ok || r.ok && id == 0 {
			t.Fatal(r.s)
		}
	}
}
