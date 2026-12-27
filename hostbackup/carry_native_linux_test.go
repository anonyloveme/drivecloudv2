//go:build linux

package hostbackup

import (
	"bytes"
	"encoding/json"
	"os"
	"strings"
	"testing"
	"time"
)

func TestNativeHistoricalAuthorityWithoutTransfer(t *testing.T) {
	v := os.Getenv("DC_TEST_TWO")
	if v == "" {
		t.Skip("explicit host-only fixture")
	}
	if os.Geteuid() != 0 || !strings.HasPrefix(v, "/run/drivecloud-brot-") || !strings.HasPrefix(os.TempDir(), v+"/") {
		t.Fatal("fixture scope")
	}
	ledger, oldDir, newDir := t.TempDir(), t.TempDir(), t.TempDir()
	for _, d := range []string{oldDir, newDir} {
		if os.Chown(d, 0, 65532) != nil || os.Chmod(d, 0750) != nil {
			t.Fatal("fixture dirs")
		}
	}
	tr, rel, old, c, _, sample := newReceiptFixture(t)
	if ChargeBeforePrivateDispatch(ledger, oldDir, 65532, tr, rel, old, c) != nil {
		t.Fatal("charge")
	}
	red, e := RedeemPrivateProbe(ledger, oldDir, 65532, tr, rel, old, sample.Run.ActualRuntime, c.Nonce, strings.Repeat("8", 32))
	if e != nil {
		t.Fatal("redeem")
	}
	sample.Run.Redeemed = red
	sample.Run.Started = red.At
	sample.Run.Finished = time.Now().Unix()
	raw, _ := json.Marshal(sample)
	if e = RetainNativeProof(ledger, oldDir, 65532, c, tr, rel, old, raw); e != nil {
		t.Fatal(e)
	}
	if _, e = FinishFromRetained(ledger, oldDir, 65532, c, tr, rel, old); e != nil {
		t.Fatal(e)
	}
	prev, hash, nonce, e := ReadCarrySource(oldDir)
	if e != nil || nonce != c.Nonce {
		t.Fatal("prior consumption")
	}
	old.Target = prev
	new := old
	new.Target.ReportSHA = ""
	new.Target.StageDev++
	new.Target.StageMount++
	new.Target.Generation = strings.Repeat("4", 32)
	new.Target.ContainerID = strings.Repeat("5", 64)
	new.Target.ArtifactSHA = strings.Repeat("6", 64)
	new.Target.SpecSHA = strings.Repeat("7", 64)
	new.Target.StartTicks++
	new.Target.NSInode++
	new.ProcessBefore = new.Target.ContainerID
	new.ProcessAfter = new.Target.ContainerID
	nr := rel
	nr.ArtifactSHA = new.Target.ArtifactSHA
	scope := strings.Repeat("a", 64)
	link := ContinuityInput{ScopeSealSHA: scope, ExistingScopeSHA: strings.Repeat("e", 64), ObservedScopeSHA: strings.Repeat("e", 64), PreviousPolicySHA: hash, AnchorSHA: strings.Repeat("b", 64), InitialNonce: nonce, NextManifestSHA: strings.Repeat("c", 64), PolicyMatchSHA: strings.Repeat("d", 64)}
	bad := link
	bad.ObservedScopeSHA = strings.Repeat("1", 64)
	if _, e = CarryQualified(ledger, oldDir, newDir, 65532, tr, rel, nr, old, new, bad); e == nil {
		t.Fatal("scope drift")
	}
	new.Target.Peer++
	if _, e = CarryQualified(ledger, oldDir, newDir, 65532, tr, rel, nr, old, new, link); e == nil {
		t.Fatal("peer altered")
	}
	new.Target.Peer--
	if os.WriteFile(newDir+"/probe.json", []byte("{}"), 0440) != nil {
		t.Fatal("fixture stale probe")
	}
	if _, e := CarryQualified(ledger, oldDir, newDir, 65532, tr, rel, nr, old, new, link); e == nil {
		t.Fatal("mixed probe and carry")
	}
	os.Remove(newDir + "/probe.json")
	h, e := CarryQualified(ledger, oldDir, newDir, 65532, tr, rel, nr, old, new, link)
	if e != nil {
		t.Fatal("historical carry", e)
	}
	p, _, n, e := ReadCarrySource(newDir)
	if e != nil || n != nonce || p.ReportSHA != prev.ReportSHA || p.Carry.OriginalArtifact != prev.ArtifactSHA || p.ArtifactSHA != nr.ArtifactSHA || p.Carry.ProjectionSHA != link.ObservedScopeSHA || p.Carry.ScopeSealSHA != scope {
		t.Fatal("provenance lost")
	}
	a, _ := fixedFile(oldDir, "acceptance.json")
	b, _ := fixedFile(newDir, "acceptance.json")
	if !bytes.Equal(a, b) {
		t.Fatal("fabricated a new native acceptance")
	}
	for _, name := range []string{"probe.json", "redemption.json"} {
		if _, e := os.Lstat(newDir + "/" + name); !os.IsNotExist(e) {
			t.Fatal("an inherited release received transfer authority")
		}
	}
	if h2, e := CarryQualified(ledger, oldDir, newDir, 65532, tr, rel, nr, old, new, link); e != nil || h != h2 {
		t.Fatal("recovery mismatched")
	}
	if !VerifiedCarryPublication(ledger, newDir, nr.ArtifactSHA, 65532) || VerifiedCarryPublication(ledger, newDir, rel.ArtifactSHA, 65532) || VerifiedCarryPublication(ledger, oldDir, nr.ArtifactSHA, 65532) {
		t.Fatal("strict carried-only mount shape admission")
	}
	vls, _ := os.ReadDir(ledger)
	count := 0
	for _, i := range vls {
		if strings.HasPrefix(i.Name(), "spent-") {
			count++
		}
	}
	if count != 1 {
		t.Fatal("additional charge")
	}
	t.Log("original finalized synthetic fixture remains the one historical native claim; signed-generation carry changes only private receipts, zero new charges; exact account/group/schema/provenance preserved")
}
