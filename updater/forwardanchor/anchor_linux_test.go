package forwardanchor

import (
	"crypto/ed25519"
	"encoding/base64"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	up "telecloud/updater"
	tx "telecloud/updater/transaction"
	"testing"
	"time"
)

func TestPublicSeq2SignatureIdentityNotHistoricalHostEvidence(t *testing.T) {
	raw, e := os.ReadFile("../hosttransition/testdata/public-seq2-envelope.json")
	if e != nil {
		t.Fatal(e)
	}
	var env up.Envelope
	if up.CanonicalDecode(raw, &env) != nil {
		t.Fatal("noncanonical envelope")
	}
	body, e := base64.StdEncoding.Strict().DecodeString(env.ManifestB64)
	if e != nil {
		t.Fatal(e)
	}
	sig, e := base64.StdEncoding.Strict().DecodeString(env.SignatureB64)
	if e != nil {
		t.Fatal(e)
	}
	key, e := base64.StdEncoding.Strict().DecodeString(knownPublicKey)
	if e != nil || digest(key) != "353f8c8b3cc6f3b5a3ca004df5c3437d7f7ece2dbb84ab26ef521eace61db0b1" ||
		!ed25519.Verify(ed25519.PublicKey(key), up.SigningMessage(body), sig) {
		t.Fatal("actual public signature")
	}
	var m up.Manifest
	if up.CanonicalDecode(body, &m) != nil || len(m.Artifacts) != 1 {
		t.Fatal("manifest")
	}
	a := m.Artifacts[0]
	rec := ForwardRecord{Target: tx.Identity{Sequence: m.Sequence, Version: m.Version, Commit: m.Commit, Schema: m.ToSchema, ManifestSHA256: digest(body), ArtifactSHA256: a.SHA256, ArtifactBytes: a.Bytes}, TargetEnvelopeSHA: digest(raw)}
	if !actualBase2(rec) {
		t.Fatal("public seq2 exact identity")
	}
	rec.Target.Commit = strings.Repeat("a", 40)
	if actualBase2(rec) {
		t.Fatal("wrong actual seq2")
	}
	// Independently signed public bytes prove only identity, not host enrollment.
	// No Inspection, actual protected read, or enrollment token produced.
}

func syntheticIdentity(seq int) tx.Identity {
	v := "2.0.0"
	c := "a"
	if seq == 2 {
		v = "2.0.2"
		c = "b"
	}
	return tx.Identity{Sequence: uint64(seq), Version: v, Commit: strings.Repeat(c, 40), Schema: 1, ManifestSHA256: strings.Repeat(c, 64), ArtifactSHA256: strings.Repeat(c, 64), ArtifactBytes: 8192}
}
func TestHistoricalPairSyntheticChronology(t *testing.T) {
	start := int64(1700000000)
	p := Plan{BootID: "11111111-2222-4333-8444-555555555555", PlanSHA: strings.Repeat("1", 64), RuntimeSHA: strings.Repeat("2", 64), ReleaseSHA: strings.Repeat("3", 64), CID: strings.Repeat("4", 64), Version: Version, ExpiresUnix: start + 150}
	c := challengeRecord{1, p, Challenge{ID: strings.Repeat("5", 64), ExpiresUnix: start + 90, Version: Version}, start}
	r := Receipt{1, p, c.Challenge.ID, strings.Repeat("6", 64), strings.Repeat("7", 64), start + 10}
	now := time.Unix(start+200, 0)
	if historicalPair(p, r, c, now) != nil {
		t.Fatal("historical synthetic pair should remain historical after expiry")
	}
	if historicalPair(p, r, c, time.Unix(start+9, 0)) == nil {
		t.Fatal("future receipt")
	}
	cases := []func(*Plan, *Receipt, *challengeRecord){
		func(p *Plan, _ *Receipt, _ *challengeRecord) { p.BootID = "ffffffff-ffff-ffff-ffff-ffffffffffff" },
		func(_ *Plan, r *Receipt, _ *challengeRecord) { r.Plan.RuntimeSHA = strings.Repeat("8", 64) },
		func(_ *Plan, r *Receipt, _ *challengeRecord) { r.CredentialSHA = strings.Repeat("0", 64) },
		func(_ *Plan, r *Receipt, c *challengeRecord) { r.ObservedUnix = c.Challenge.ExpiresUnix },
		func(_ *Plan, _ *Receipt, c *challengeRecord) { c.IssuedUnix += 11 },
		func(_ *Plan, _ *Receipt, c *challengeRecord) { c.Challenge.ExpiresUnix = c.IssuedUnix + 121 },
	}
	for i, mut := range cases {
		a, b, d := p, r, c
		mut(&a, &b, &d)
		if historicalPair(a, b, d, now) == nil {
			t.Fatalf("bad historical pair %d", i)
		}
	}
	raw := encode(r)
	var x Receipt
	if decode(raw, &x) != nil || x != r || ReceiptSHA(x) != digest(raw) {
		t.Fatal("canonical synthetic receipt")
	}
	if decode(append(raw, ' '), &x) == nil {
		t.Fatal("noncanonical receipt")
	}
	raw = append([]byte("{\"Format\":1,"), raw[1:]...)
	if decode(raw, &x) == nil {
		t.Fatal("duplicate key")
	}
}
func TestContextAndOpenStockPredicatesSynthetic(t *testing.T) {
	rec := ForwardRecord{Target: syntheticIdentity(2), ObservedUnix: 100}
	h := strings.Repeat("c", 64)
	type rt struct{ Identity tx.Identity }
	ctx, _ := json.Marshal(struct {
		Format                 int
		HostCompatibilityV5SHA string
		Runtime                rt
	}{4, h, rt{rec.Target}})
	if contextMatches(ctx, h, rec.Target) != nil {
		t.Fatal("synthetic context")
	}
	if contextMatches(ctx, strings.Repeat("d", 64), rec.Target) == nil || contextMatches(ctx, h, syntheticIdentity(1)) == nil {
		t.Fatal("wrong context")
	}
	z := openIntent{Format: 1, Job: strings.Repeat("e", 32), Identity: rec.Target, Issued: 101}
	raw, _ := json.Marshal(z)
	if k, e := openMatches(raw, raw, rec, time.Unix(102, 0)); e != nil || k != z {
		t.Fatal("synthetic completed open")
	}
	if _, e := openMatches(raw, append(append([]byte(nil), raw...), ' '), rec, time.Unix(102, 0)); e == nil {
		t.Fatal("different open receipt")
	}
	if _, e := openMatches(raw, raw, rec, time.Unix(100, 0)); e == nil {
		t.Fatal("future open receipt")
	}
	z.Job = strings.Repeat("0", 32)
	raw, _ = json.Marshal(z)
	if _, e := openMatches(raw, raw, rec, time.Unix(102, 0)); e == nil {
		t.Fatal("empty job")
	}
}
func privateSnapshot(t *testing.T) *snapshot {
	t.Helper()
	s := &snapshot{root: t.TempDir(), owner: owner{uint32(os.Geteuid()), uint32(os.Getegid())}, now: time.Now(), files: map[string]*protectedFile{}, missing: map[string]bool{}}
	t.Cleanup(s.close)
	return s
}
func writeSyntheticFixture(t *testing.T, s *snapshot, path string, b []byte) string {
	t.Helper()
	p := filepath.Join(s.root, strings.TrimPrefix(path, "/"))
	if e := os.MkdirAll(filepath.Dir(p), 0700); e != nil {
		t.Fatal(e)
	}
	if e := os.WriteFile(p, b, 0400); e != nil {
		t.Fatal(e)
	}
	return p
}
func TestSnapshotFixedBytesNoMutationAndNewInodeRefused(t *testing.T) {
	s := privateSnapshot(t)
	path := "/etc/fixture-proof.json"
	raw := []byte("synthetic proof")
	p := writeSyntheticFixture(t, s, path, raw)
	before, e := pathStamp(p)
	if e != nil {
		t.Fatal(e)
	}
	b, e := s.pinnedRoot(path, digest(raw), 32768)
	if e != nil || string(b) != string(raw) || !s.stable() {
		t.Fatal("protected test fixture")
	}
	after, e := pathStamp(p)
	if e != nil || before != after {
		t.Fatal("proof changed during read")
	}
	if _, e = s.pinnedRoot(path, strings.Repeat("f", 64), 32768); e == nil {
		t.Fatal("wrong pin")
	}
	if e = os.Rename(p, p+".old"); e != nil {
		t.Fatal(e)
	}
	if e = os.WriteFile(p, raw, 0400); e != nil {
		t.Fatal(e)
	}
	if s.stable() {
		t.Fatal("replacement inode accepted")
	}
	if _, e = s.pinnedRoot(path, digest(raw), 32768); e == nil {
		t.Fatal("new inode accepted")
	}
}
func TestSnapshotRechecksPreviouslyAbsentLegacy(t *testing.T) {
	s := privateSnapshot(t)
	if !s.legacyAbsent() || !s.stable() {
		t.Fatal("isolated absence")
	}
	writeSyntheticFixture(t, s, BootstrapReceipt, []byte("synthetic"))
	if s.stable() || s.legacyAbsent() {
		t.Fatal("legacy addition accepted")
	}
}
func TestSyntheticPriorPinsAndPromotionParity(t *testing.T) {
	s := privateSnapshot(t)
	q := ForwardPlan{Format: 1, Prior: syntheticIdentity(1), Target: syntheticIdentity(2), PriorPromotionUnix: 100, TransitionSHA: strings.Repeat("a", 64), TargetRuntimeSHA: strings.Repeat("b", 64), TargetEnvelopeSHA: strings.Repeat("c", 64), EnrollmentPlanSHA: strings.Repeat("d", 64)}
	encode := func(v any) []byte {
		b, e := json.Marshal(v)
		if e != nil {
			t.Fatal(e)
		}
		return b
	}
	plan := encode(struct {
		Format   int
		Identity tx.Identity
	}{3, q.Prior})
	q.PriorOperatorPlanSHA = digest(plan)
	writeSyntheticFixture(t, s, opConfig+"/plan.json", plan)
	type proof struct {
		Format                                                                           int
		Phase, BootID, OperatorPlanSHA, PlanSHA, StageSHA, ParityReceiptSHA, BoundarySHA string
		TimeUnix                                                                         int64
		Runtime                                                                          json.RawMessage
	}
	runtime := encode(struct{ Identity tx.Identity }{q.Prior})
	h := strings.Repeat("5", 64)
	stage := strings.Repeat("6", 64)
	z := proof{Format: 1, Phase: "guarded_A_full_durable_parity", BootID: "synthetic", PlanSHA: q.PriorOperatorPlanSHA, StageSHA: stage, TimeUnix: 95, Runtime: runtime}
	parity := encode(z)
	q.PriorParitySHA = digest(parity)
	writeSyntheticFixture(t, s, opDir+"/A-staged-parity.json", parity)
	b := proof{Format: 2, Phase: "possible_external_writes_before_stageguard_promote", BootID: z.BootID, OperatorPlanSHA: q.PriorOperatorPlanSHA, PlanSHA: h, StageSHA: stage, ParityReceiptSHA: q.PriorParitySHA, TimeUnix: 98, Runtime: runtime}
	boundary := encode(b)
	q.PriorBoundarySHA = digest(boundary)
	writeSyntheticFixture(t, s, opDir+"/irreversible.json", boundary)
	p := b
	p.Phase = "promoted"
	p.TimeUnix = q.PriorPromotionUnix
	p.BoundarySHA = q.PriorBoundarySHA
	prom := encode(p)
	q.PriorPromotionSHA = digest(prom)
	writeSyntheticFixture(t, s, opDir+"/promotion.json", prom)
	raw := encode(q)
	writeSyntheticFixture(t, s, ForwardPlanFileV3, raw)
	if got, e := s.ReadForwardPlan(digest(raw)); e != nil || got != q || !s.stable() {
		t.Fatal("verified isolated synthetic prior relationship", e)
	}
	wrong := q
	wrong.PriorPromotionSHA = strings.Repeat("7", 64)
	if s.verifyPrior(wrong) == nil {
		t.Fatal("wrong promotion pin")
	}
	wrong = q
	wrong.PriorPromotionUnix--
	if s.verifyPrior(wrong) == nil {
		t.Fatal("wrong promotion generation")
	}
	if _, e := s.ReadForwardPlan(strings.Repeat("e", 64)); e == nil {
		t.Fatal("wrong full plan pin")
	}
}
