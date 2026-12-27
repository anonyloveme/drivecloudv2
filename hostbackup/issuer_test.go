package hostbackup

import (
	"encoding/json"
	"strings"
	"testing"
	"time"
)

func newGrantFixture(p Policy, now time.Time) (Charge, Redemption) {
	c := Charge{Version: 1, Purpose: "synthetic-encrypted-acceptance", Nonce: strings.Repeat("1", 32), TargetSHA: TargetDigest(p), ContainerID: p.ContainerID, ArtifactSHA: p.ArtifactSHA, ReviewSHA: strings.Repeat("d", 64), Account: p.Account, Peer: p.Peer, PeerKind: p.PeerKind, MaxDocs: 5, Issued: now.Unix() - 12, Expires: now.Unix() + 60}
	return c, Redemption{1, c.Nonce, c.SHA(), c.TargetSHA, strings.Repeat("9", 32), now.Unix() - 5}
}
func newReceiptFixture(t *testing.T) (Trust, ReleaseReceipt, RootObservation, Charge, Redemption, NativeProof) {
	b, _ := fixture(t)
	p := b.Policy()
	p.ReportSHA = ""
	tr := Trust{"fixture/repo", p.ArtifactSHA}
	rel := ReleaseReceipt{tr.Repository, tr.SignerSHA, p.ArtifactSHA, true}
	o := RootObservation{p, true, p.ContainerID, p.ContainerID, true, true, true, true}
	now := time.Now()
	c, r := newGrantFixture(p, now)
	v := NativeProof{"pinned_existing_main_session_telegram", true, nativeResult{"verified_synthetic_roundtrip", "completed", 4, 4, 12, 3, 150000, 1, 70, true, true, true, true}, RunProof{c, r, p.Account, p.Peer, p.PeerKind, RuntimeID{p.ArtifactSHA, p.BootID, p.NSInode, p.StartTicks}, now.Unix() - 4, now.Unix() - 1}}
	return tr, rel, o, c, r, v
}
func TestFirstPromotionEnvelope(t *testing.T) {
	anchor, rel, obs, c, red, v := newReceiptFixture(t)
	now := time.Now()
	raw, _ := json.Marshal(v)
	pb, ab, e := prepareFirstPromotion(anchor, rel, obs, c, red, raw, now)
	if e != nil {
		t.Fatal(e)
	}
	var p Policy
	var a Acceptance
	if !decode(pb, &p) || !decode(ab, &a) || !validate(p, a) || p.ReportSHA != digest(ab) || a.EvidenceSHA != digest(raw) {
		t.Fatal("issuer-app chain")
	}
	cases := map[string]func(*RootObservation, *Charge, *Redemption, *NativeProof){
		"cross_group": func(o *RootObservation, _ *Charge, _ *Redemption, _ *NativeProof) { o.Target.Peer++ },
		"cross_generation": func(o *RootObservation, _ *Charge, _ *Redemption, _ *NativeProof) {
			o.Target.Generation = strings.Repeat("e", 32)
		},
		"cross_artifact": func(o *RootObservation, _ *Charge, _ *Redemption, _ *NativeProof) {
			o.Target.ArtifactSHA = strings.Repeat("f", 64)
		},
		"stage_swap":           func(o *RootObservation, _ *Charge, _ *Redemption, _ *NativeProof) { o.Target.StageMount++ },
		"different_source":     func(o *RootObservation, _ *Charge, _ *Redemption, _ *NativeProof) { o.Target.SourceIno++ },
		"scope_echo_in_report": func(_ *RootObservation, _ *Charge, _ *Redemption, v *NativeProof) { v.Run.ActualPeer++ },
		"wrong_kernel":         func(_ *RootObservation, _ *Charge, _ *Redemption, v *NativeProof) { v.Run.ActualRuntime.StartTicks++ },
		"changed_issuer_claim": func(_ *RootObservation, c *Charge, _ *Redemption, _ *NativeProof) {
			c.ReviewSHA = strings.Repeat("2", 64)
		},
		"swapped_ledger_record": func(_ *RootObservation, _ *Charge, r *Redemption, _ *NativeProof) {
			r.Challenge = strings.Repeat("3", 32)
		},
		"different_report_nonce": func(_ *RootObservation, _ *Charge, _ *Redemption, v *NativeProof) {
			v.Run.Charge.Nonce = strings.Repeat("4", 32)
		},
		"swapped_returned_challenge": func(_ *RootObservation, _ *Charge, _ *Redemption, v *NativeProof) {
			v.Run.Redeemed.Challenge = strings.Repeat("5", 32)
		},
		"late": func(_ *RootObservation, _ *Charge, _ *Redemption, v *NativeProof) {
			v.Run.Finished = v.Run.Charge.Expires
		},
		"reused_old_proof": func(_ *RootObservation, _ *Charge, _ *Redemption, v *NativeProof) {
			v.Run.Started -= 1000
			v.Run.Finished -= 1000
		},
		"fixture":   func(_ *RootObservation, _ *Charge, _ *Redemption, v *NativeProof) { v.Transport = "in_memory" },
		"copy_only": func(_ *RootObservation, _ *Charge, _ *Redemption, v *NativeProof) { v.Info.Row = false },
		"excess":    func(_ *RootObservation, _ *Charge, _ *Redemption, v *NativeProof) { v.Info.Attempts = 6 },
	}
	for name, mut := range cases {
		t.Run(name, func(t *testing.T) {
			o, a, r, x := obs, c, red, v
			mut(&o, &a, &r, &x)
			rj, _ := json.Marshal(x)
			if _, _, e := prepareFirstPromotion(anchor, rel, o, a, r, rj, now); e == nil {
				t.Fatal("cross-target/replay accepted")
			}
		})
	}
}
func TestProbeTicketUsesKernelAndExactCapsule(t *testing.T) {
	b, f := fixture(t)
	p := b.Policy()
	p.ReportSHA = ""
	g, _ := newGrantFixture(p, time.Now())
	cap, _ := json.Marshal(ProbeTicket{p, g})
	read := func() ([]byte, error) { return cap, nil }
	v, e := newProbeBinding("synthetic", read, f)
	if e != nil {
		t.Fatal(e)
	}
	id, ok := v.Check(true)
	if !ok || !id.matches(p) {
		t.Fatal("kernel")
	}
	f.s.ticks++
	if _, ok = v.Check(false); ok {
		t.Fatal("pid reuse")
	}
	f.s.ticks--
	cap = append(cap, ' ')
	if _, ok = v.Check(false); ok {
		t.Fatal("replaced capsule")
	}
}
