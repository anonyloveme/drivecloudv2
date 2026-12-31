package forwardanchor

import (
	"crypto/ed25519"
	"encoding/base64"
	"encoding/json"
	"path/filepath"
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

func signedFixture(t *testing.T) (up.Policy, up.Manifest, ed25519.PrivateKey, time.Time) {
	t.Helper()
	pub, key, e := ed25519.GenerateKey(nil)
	if e != nil {
		t.Fatal(e)
	}
	now := time.Now().Truncate(time.Second)
	p := up.Policy{Repository: Repository, Channel: up.Channel, PublicKey: base64.StdEncoding.EncodeToString(pub),
		InstalledSequence: 1, InstalledVersion: "2.0.0", InstalledCommit: strings.Repeat("a", 40), InstalledSchema: 2,
		Architecture: "arm64", UIOrigin: "https://fixture.invalid", StateDir: filepath.Join(t.TempDir(), "metadata")}
	m := up.Manifest{Product: up.Product, Repository: p.Repository, Channel: p.Channel, Sequence: 1,
		ReleaseID: "drivecloud-v2-1-2.0.0", Version: p.InstalledVersion, Commit: p.InstalledCommit,
		IssuedUnix: now.Unix(), ExpiresUnix: now.Add(time.Hour).Unix(), MinimumSequence: 1,
		FromSchema: p.InstalledSchema, ToSchema: p.InstalledSchema, BackwardCompatible: true,
		Artifacts: []up.Artifact{{OS: "linux", Arch: "arm64", Name: "drivecloud-v2-linux-arm64", Bytes: 8192, SHA256: strings.Repeat("b", 64)}}}
	return p, m, key, now
}
func envelope(m up.Manifest, key ed25519.PrivateKey) ([]byte, string) {
	raw, _ := json.Marshal(m)
	sig := ed25519.Sign(key, up.SigningMessage(raw))
	env, _ := json.Marshal(up.Envelope{ManifestB64: base64.StdEncoding.EncodeToString(raw), SignatureB64: base64.StdEncoding.EncodeToString(sig)})
	return env, digest(raw)
}
