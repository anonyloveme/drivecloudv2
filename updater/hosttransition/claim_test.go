package hosttransition

import (
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"os"
	"strings"
	"testing"
	"time"

	up "telecloud/updater"
	tx "telecloud/updater/transaction"
)

func hexFixture(x string) string { return strings.Repeat(x, 64) }
func fixtureNotes() []string {
	return []string{profilePrefix + approvedPrivilegesSHA + ":" + approvedBackupABISHA, transitionNote(hexFixture("c")), hostReviewNote(hexFixture("5"), hexFixture("6"))}
}
func TestStrictDirectLineageClaim(t *testing.T) {
	good := fixtureNotes()
	c, e := ParseClaim(append([]string{"Human release note."}, good...))
	if e != nil || c.SupervisorSHA != hexFixture("c") || c.PrivilegesSHA != approvedPrivilegesSHA || c.BackupABISHA != approvedBackupABISHA || c.ReviewWitnessSHA != hexFixture("5") || c.SourceReviewSHA != hexFixture("6") {
		t.Fatal("exact note rejected")
	}
	bad := [][]string{
		nil, {good[0]}, {good[1]},
		{good[0], good[1], good[1]}, {good[0], good[1], good[0]},
		{good[0], " " + good[1]}, {good[0], strings.ToUpper(good[1])},
		{good[0], good[1] + ":"}, {good[0], strings.Replace(good[1], ":7:2.0.7:", ":8:2.0.8:", 1)},
		{good[0], strings.Replace(good[1], ":10:2.0.10:", ":9:2.0.9:", 1)},
		{good[0], strings.Replace(good[1], oldEnvelopeSHA, hexFixture("d"), 1)},
		{good[0], strings.Replace(good[1], oldArtifactSHA, hexFixture("d"), 1)},
		{good[0], strings.Replace(good[1], oldCommit, strings.Repeat("e", 40), 1)},
		{good[0], transitionNote(hexFixture("0"))},
		{good[0], transitionNote(stock8SupervisorSHA)}, {good[0], transitionNote(public9SupervisorSHA)},
		{good[0], transitionNote(old7SupervisorSHA)},
		{profilePrefix + hexFixture("a") + ":" + approvedBackupABISHA, good[1]},
		{profilePrefix + approvedPrivilegesSHA + ":" + hexFixture("b"), good[1]},
		{good[0], good[1], "drivecloud-host-transition-v3:unknown"},
		{good[0], good[1], "DriveCloud-Profile-v3:unknown"},
		{good[0], good[1], "drivecloud-host-transition"},
		{good[0], good[1], "bad\u0000note"},
		{good[0], good[1], strings.Repeat("x", 513)},
	}
	for i, n := range bad {
		n = append(n, good[2])
		if _, e := ParseClaim(n); e == nil {
			t.Fatalf("bad claim %d accepted", i)
		}
	}
	for _, notes := range [][]string{
		{good[0], good[1]},
		{good[0], good[1], good[2], good[2]},
		{good[0], good[1], strings.ToUpper(good[2])},
		{good[0], good[1], " " + good[2]},
		{good[0], good[1], hostReviewNote(hexFixture("0"), hexFixture("6"))},
		{good[0], good[1], hostReviewNote(hexFixture("5"), hexFixture("5"))},
		{good[0], good[1], "drivecloud-host-review-v3:" + hexFixture("5") + ":" + hexFixture("6")},
	} {
		if _, e := ParseClaim(notes); e == nil {
			t.Fatal("missing, duplicate, malformed or unbound host review accepted")
		}
	}
}
func syntheticNew() (up.Manifest, up.Artifact) {
	// UNSIGNED SYNTHETIC fixture metadata; never retained as signed production.
	a := up.Artifact{OS: "linux", Arch: "arm64", Name: "drivecloud-v2-linux-arm64", Bytes: 64, SHA256: hexFixture("d")}
	m := up.Manifest{Product: up.Product, Repository: repository, Channel: up.Channel, Sequence: 10, ReleaseID: "drivecloud-v2-10-2.0.10",
		Version: "2.0.10", Commit: strings.Repeat("d", 40), IssuedUnix: 100, ExpiresUnix: 110, MinimumSequence: 2, FromSchema: 1, ToSchema: 1,
		BackwardCompatible: true, Artifacts: []up.Artifact{a}, Notes: fixtureNotes()}
	return m, a
}
func TestExactSyntheticManifestShapeNotAuthority(t *testing.T) {
	m, a := syntheticNew()
	if _, _, e := shape9(m, a, hexFixture("e")); e != nil {
		t.Fatal("synthetic strict shape rejected")
	}
	if !currentWindow(m, time.Unix(100, 0)) || !currentWindow(m, time.Unix(109, 0)) || currentWindow(m, time.Unix(99, 0)) || currentWindow(m, time.Unix(110, 0)) {
		t.Fatal("live time window")
	}
	for n, change := range []func(*up.Manifest){
		func(m *up.Manifest) { m.MinimumSequence = 7 }, func(m *up.Manifest) { m.FromSchema = 2 },
		func(m *up.Manifest) { m.MigrationSHA = hexFixture("f") }, func(m *up.Manifest) { m.BackwardCompatible = false },
		func(m *up.Manifest) { m.Sequence = 8 }, func(m *up.Manifest) { m.Version = "2.0.8" },
		func(m *up.Manifest) { m.Commit = public8Commit }, func(m *up.Manifest) { m.Commit = public9Commit }, func(m *up.Manifest) { m.Repository = "someone/other" },
		func(m *up.Manifest) { m.Notes = []string{m.Notes[0]} },
		func(m *up.Manifest) { m.Notes[0] = profilePrefix + hexFixture("a") + ":" + approvedBackupABISHA },
		func(m *up.Manifest) { m.Notes[0] = profilePrefix + approvedPrivilegesSHA + ":" + hexFixture("b") },
		func(m *up.Manifest) { m.Notes[1] = transitionNote(stock8SupervisorSHA) },
		func(m *up.Manifest) { m.Notes[1] = transitionNote(old7SupervisorSHA) },
		func(m *up.Manifest) { m.Artifacts = append(m.Artifacts, m.Artifacts[0]) },
	} {
		x, b := syntheticNew()
		change(&x)
		if _, _, e := shape9(x, b, hexFixture("e")); e == nil {
			t.Fatalf("bad manifest shape %d accepted", n)
		}
	}
}
func TestPublicOld7SignatureFixtureOnly(t *testing.T) {
	// Actual PUBLIC signed7 envelope, not an installation receipt. Fixed times
	// here deliberately test the pure signature primitive; they do not select
	// a historical observation or authorize any installed host.
	raw, e := os.ReadFile("testdata/public-seq7-envelope.json")
	if e != nil {
		t.Fatal(e)
	}
	if sha(raw) != oldEnvelopeSHA {
		t.Fatal("public fixture corrupt")
	}
	at := time.Unix(1798558681, 0)
	v, e := checkOldEnvelopeAt(raw, at)
	if e != nil || targetIdentity(v) != host7() {
		t.Fatal("public signed7 fixture rejected")
	}
	if _, e = checkOldEnvelopeAt(raw, time.Unix(host7PublicPublishedUnix, 0)); e != nil {
		t.Fatal("actual public publication-time signature rejected")
	}
	if _, e = checkOldEnvelopeAt(raw, time.Unix(old7Expiry, 0)); e == nil {
		t.Fatal("expiry accepted")
	}
	if _, e = checkOldEnvelopeAt(raw, at.Add(-time.Second)); e == nil {
		t.Fatal("future issue time accepted")
	}
	if _, e = checkOldEnvelopeAt(append(append([]byte(nil), raw...), '\n'), at); e == nil {
		t.Fatal("extra byte accepted")
	}
	if _, e = checkHistoricalOld(historicalAnchor{}, nil, raw, nil, at); e == nil {
		t.Fatal("public envelope substituted for real protected anchor")
	}
	if _, e = inspectPublicHost7(raw, nil); e == nil {
		t.Fatal("public prior envelope without actual signed artifact accepted")
	}
	base, e := os.ReadFile("testdata/public-seq2-envelope.json")
	if e != nil {
		t.Fatal(e)
	}
	if _, e = inspectPublicBase2(base, nil); e == nil {
		t.Fatal("public base2 envelope without actual signed artifact accepted")
	}
	if _, e = InspectCurrentPublicPair(base, nil, raw, nil, nil, nil); e == nil {
		t.Fatal("public pair accepted missing base2 or new9 artifact")
	}
	if _, e = inspectPreinstallPair(historicalAnchor{}, nil, nil, nil, raw, nil, nil, nil); e == nil {
		t.Fatal("preinstall pair accepted missing historical anchor")
	}
}
func TestOtherPublicFixturesAreSignedHistoryNotInstallEvidence(t *testing.T) {
	// Cryptographic check of given old public seq2/seq6 bytes, no live read,
	// no fake prior installation record is created or accepted.
	for _, q := range []struct {
		file, envSHA string
		want         tx.Identity
	}{
		{"testdata/public-seq2-envelope.json", "a8d6295143615807a0652f08a2045ba665376db7c41f887e323978901d912f6d", base2()},
		{"testdata/public-seq6-envelope.json", old6EnvelopeSHA, host6()},
	} {
		r, e := os.ReadFile(q.file)
		if e != nil || sha(r) != q.envSHA {
			t.Fatal("public input bytes mismatch")
		}
		var env up.Envelope
		if up.CanonicalDecode(r, &env) != nil {
			t.Fatal("envelope not canonical")
		}
		mb, e := base64.StdEncoding.Strict().DecodeString(env.ManifestB64)
		if e != nil {
			t.Fatal(e)
		}
		sig, e := base64.StdEncoding.Strict().DecodeString(env.SignatureB64)
		if e != nil {
			t.Fatal(e)
		}
		key, e := base64.StdEncoding.Strict().DecodeString(publicKey)
		if e != nil || sha(key) != publicKeySHA || !ed25519.Verify(ed25519.PublicKey(key), up.SigningMessage(mb), sig) {
			t.Fatal("public signature")
		}
		var m up.Manifest
		if up.CanonicalDecode(mb, &m) != nil || m.Sequence != q.want.Sequence || len(m.Artifacts) != 1 {
			t.Fatal("public sequence")
		}
		a := m.Artifacts[0]
		got := tx.Identity{Sequence: m.Sequence, Version: m.Version, Commit: m.Commit, Schema: m.ToSchema, ManifestSHA256: sha(mb), ArtifactSHA256: a.SHA256, ArtifactBytes: a.Bytes}
		if got != q.want {
			t.Fatal("public exact identity mismatch")
		}
	}
}
func TestCallerKeyCannotAuthorizePublicInspector(t *testing.T) {
	// Ephemeral synthetic test key, never saved or used for real signing.
	pub, priv, e := ed25519.GenerateKey(rand.Reader)
	if e != nil {
		t.Fatal(e)
	}
	m, _ := syntheticNew()
	now := time.Now()
	m.IssuedUnix = now.Unix() - 1
	m.ExpiresUnix = now.Unix() + 60
	mb, e := json.Marshal(m)
	if e != nil {
		t.Fatal(e)
	}
	raw, e := json.Marshal(up.Envelope{ManifestB64: base64.StdEncoding.EncodeToString(mb), SignatureB64: base64.StdEncoding.EncodeToString(ed25519.Sign(priv, up.SigningMessage(mb)))})
	if e != nil {
		t.Fatal(e)
	}
	fixturePolicy := publicPolicy(base2())
	fixturePolicy.PublicKey = base64.StdEncoding.EncodeToString(pub)
	if _, e = up.VerifyEnvelope(raw, fixturePolicy, floor(base2()), now); e != nil {
		t.Fatalf("test-only fixture signature unexpectedly invalid: %v", e)
	}
	if _, e = up.VerifyEnvelope(raw, publicPolicy(base2()), floor(base2()), now); e == nil {
		t.Fatal("official public key accepted wrong signer")
	}
	if _, e = InspectCurrentCandidate(raw, make([]byte, 64)); e == nil {
		t.Fatal("public inspection accepted caller signature")
	}
	if matchesActualPolicy(fixturePolicy) {
		t.Fatal("caller policy accepted")
	}
}
