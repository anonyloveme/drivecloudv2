package startup

import (
	"crypto/ed25519"
	"encoding/json"
	"strings"
	up "telecloud/updater"
	tx "telecloud/updater/transaction"
	"testing"
	"time"
)

func TestForwardSignedTwoIdentities(t *testing.T) {
	p, m, key, now := signedFixture(t)
	defer clear(key)
	prior, sh := envelope(m, key)
	p.InstalledManifestSHA = sh
	a, e := recordFor(p, prior, digest(key.Public().(ed25519.PublicKey)), sh, now)
	if e != nil {
		t.Fatal(e)
	}
	next := m
	next.Artifacts = append([]up.Artifact(nil), m.Artifacts...)
	next.Artifacts[0].SHA256 = strings.Repeat("c", 64)
	next.Sequence = 2
	next.Version = "2.0.2"
	next.ReleaseID = "drivecloud-v2-2-2.0.2"
	next.Commit = strings.Repeat("d", 40)
	target, th := envelope(next, key)
	q := ForwardPlan{Format: 1, Prior: a.Identity, Target: tx.Identity{Sequence: 2, Version: "2.0.2", Commit: next.Commit, Schema: next.ToSchema, ManifestSHA256: th, ArtifactSHA256: next.Artifacts[0].SHA256, ArtifactBytes: next.Artifacts[0].Bytes}, PriorPromotionUnix: now.Unix(), TargetEnvelopeSHA: digest(target)}
	h := strings.Repeat("e", 64)
	q.PriorOperatorPlanSHA = h
	q.PriorPromotionSHA = h
	q.PriorParitySHA = h
	q.PriorBoundarySHA = h
	q.TransitionSHA = h
	q.TargetRuntimeSHA = h
	q.EnrollmentPlanSHA = h
	planHash := func(x ForwardPlan) string { v, _ := json.Marshal(x); return digest(v) }
	pin := planHash(q)
	r, e := forwardRecordFor(p, prior, target, q, pin, h, now)
	if e != nil || r.Prior != q.Prior || r.Target != q.Target {
		t.Fatal("valid sequence-2 forward proof", e, r)
	}
	for name, mut := range map[string]func(*ForwardPlan){
		"wrong-source":     func(x *ForwardPlan) { x.Prior.Commit = strings.Repeat("f", 40) },
		"wrong-target":     func(x *ForwardPlan) { x.Target.ArtifactSHA256 = strings.Repeat("f", 64) },
		"wrong-version":    func(x *ForwardPlan) { x.Target.Version = "2.0.1" },
		"wrong-sequence":   func(x *ForwardPlan) { x.Target.Sequence = 3 },
		"expired-prior":    func(x *ForwardPlan) { x.PriorPromotionUnix = now.Add(-time.Hour).Unix() },
		"missing-boundary": func(x *ForwardPlan) { x.PriorBoundarySHA = "" },
	} {
		t.Run(name, func(t *testing.T) {
			x := q
			mut(&x)
			if _, e := forwardRecordFor(p, prior, target, x, planHash(x), h, now); e == nil {
				t.Fatal("bad forward accepted")
			}
		})
	}
	if _, e := forwardRecordFor(p, prior, target, q, h, h, now); e == nil {
		t.Fatal("wrong plan pin")
	}
	if _, e := forwardRecordFor(p, prior, target, q, pin, "", now); e == nil {
		t.Fatal("missing receipt")
	}
	if _, e := forwardRecordFor(p, prior, target, q, pin, h, now.Add(time.Hour)); e == nil {
		t.Fatal("expired target admitted")
	}
	_, alien, _ := ed25519.GenerateKey(nil)
	defer clear(alien)
	bad, _ := envelope(next, alien)
	x := q
	x.TargetEnvelopeSHA = digest(bad)
	if _, e := forwardRecordFor(p, prior, bad, x, planHash(x), h, now); e == nil {
		t.Fatal("wrong signer")
	}
}
