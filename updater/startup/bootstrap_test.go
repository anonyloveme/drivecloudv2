package startup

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

func TestOnlyExactReviewedSignedGenesis(t *testing.T) {
	p, m, key, now := signedFixture(t)
	defer clear(key)
	env, sha := envelope(m, key)
	p.InstalledManifestSHA = sha
	fp := digest(key.Public().(ed25519.PublicKey))
	rec, e := recordFor(p, env, fp, sha, now)
	if e != nil || rec.Identity.Sequence != 1 || rec.Identity.ArtifactSHA256 != m.Artifacts[0].SHA256 || rec.ObservedUnix != now.Unix() {
		t.Fatal(e, rec)
	}
	if !savedRecordOK(p, env, rec, now.Add(24*time.Hour)) {
		t.Fatal("expired installed A history lost")
	}
	if savedRecordOK(p, env, rec, now.Add(-time.Second)) {
		t.Fatal("future receipt accepted")
	}
	if _, e = recordFor(p, env, fp, sha, now.Add(time.Hour)); e == nil {
		t.Fatal("expired new bootstrap")
	}
	if _, e = recordFor(p, env, strings.Repeat("0", 64), sha, now); e == nil {
		t.Fatal("wrong pinned fingerprint")
	}
	if _, e = recordFor(p, env, fp, strings.Repeat("0", 64), now); e == nil {
		t.Fatal("wrong approved manifest")
	}
	envBad := append([]byte(nil), env...)
	envBad[len(envBad)-3] ^= 1
	if _, e = recordFor(p, envBad, fp, sha, now); e == nil {
		t.Fatal("mutated signed envelope")
	}
	if _, e = recordFor(p, append(env, ' '), fp, sha, now); e == nil {
		t.Fatal("noncanonical envelope")
	}
	_, otherKey, _ := ed25519.GenerateKey(nil)
	defer clear(otherKey)
	otherEnv, _ := envelope(m, otherKey)
	if _, e = recordFor(p, otherEnv, fp, sha, now); e == nil {
		t.Fatal("wrong signer")
	}
	for name, mut := range map[string]func(*up.Manifest){
		"repo":        func(m *up.Manifest) { m.Repository = "other/repo" },
		"channel":     func(m *up.Manifest) { m.Channel = "beta" },
		"product":     func(m *up.Manifest) { m.Product = "other" },
		"not genesis": func(m *up.Manifest) { m.Sequence = 2; m.Version = "2.0.1"; m.ReleaseID = "drivecloud-v2-2-2.0.1" },
		"minimum":     func(m *up.Manifest) { m.MinimumSequence = 2 },
		"schema":      func(m *up.Manifest) { m.FromSchema = 3; m.ToSchema = 3 },
		"migration":   func(m *up.Manifest) { m.MigrationSHA = strings.Repeat("c", 64); m.ToSchema++ },
		"compatible":  func(m *up.Manifest) { m.BackwardCompatible = false },
		"commit":      func(m *up.Manifest) { m.Commit = strings.Repeat("d", 40) },
		"arch":        func(m *up.Manifest) { m.Artifacts[0].Arch = "amd64"; m.Artifacts[0].Name = "drivecloud-v2-linux-amd64" },
		"additional artifact": func(m *up.Manifest) {
			m.Artifacts = append(m.Artifacts, up.Artifact{OS: "linux", Arch: "amd64", Name: "drivecloud-v2-linux-amd64", Bytes: 128, SHA256: strings.Repeat("e", 64)})
		},
	} {
		t.Run(name, func(t *testing.T) {
			v := m
			v.Artifacts = append([]up.Artifact(nil), m.Artifacts...)
			mut(&v)
			b, sh := envelope(v, key)
			q := p
			q.InstalledManifestSHA = sh
			if _, e := recordFor(q, b, fp, sh, now); e == nil {
				t.Fatal("accepted unauthorized bootstrap")
			}
		})
	}
	q := p
	q.UIOrigin = "https://changed.invalid"
	if savedRecordOK(q, env, rec, now) {
		t.Fatal("receipt can relabel config")
	}
	mod := rec
	mod.Identity.ArtifactSHA256 = strings.Repeat("f", 64)
	if savedRecordOK(p, env, mod, now) {
		t.Fatal("receipt can change artifact")
	}
}

func TestGenesisRowAndReplayFloor(t *testing.T) {
	p, m, key, now := signedFixture(t)
	defer clear(key)
	raw, sha := envelope(m, key)
	p.InstalledManifestSHA = sha
	rec, e := recordFor(p, raw, digest(key.Public().(ed25519.PublicKey)), sha, now)
	if e != nil {
		t.Fatal(e)
	}
	a := rec.Identity
	st := tx.State{Format: 1, Revision: 1, Installed: a, Highest: a}
	row, _ := json.Marshal(struct {
		Prev  string
		State tx.State
	}{"", st})
	if !firstRowOK(row, a) {
		t.Fatal("exact A not accepted")
	}
	b := a
	b.Sequence = 2
	b.Version = "2.0.1"
	b.ManifestSHA256 = strings.Repeat("c", 64)
	wrong, _ := json.Marshal(struct {
		Prev  string
		State tx.State
	}{"", tx.State{Format: 1, Revision: 1, Installed: b, Highest: b}})
	if firstRowOK(wrong, a) {
		t.Fatal("fresh journal relabeled as B")
	}
	l := initialLedger(p, raw, rec)
	if !floorOK(st, l, a) {
		t.Fatal("A floor")
	}
	st.Highest = b
	if floorOK(st, l, a) {
		t.Fatal("catalog below journal high-water")
	}
	l.HighestSequence = 2
	l.HighestVersion = b.Version
	l.ManifestSHA = b.ManifestSHA256
	if !floorOK(st, l, a) {
		t.Fatal("exact highest")
	}
	l.ManifestSHA = strings.Repeat("f", 64)
	if floorOK(st, l, a) {
		t.Fatal("equivocation at highest")
	}
	l.HighestSequence = 3
	if !floorOK(st, l, a) {
		t.Fatal("catalog current may be newer than an accepted job")
	}
	l.Envelope = nil
	if floorOK(st, l, a) {
		t.Fatal("unsigned metadata")
	}
	q := currentPolicy(p, b)
	if q.ID() != p.ID() || q.InstalledSequence != 2 || q.InstalledManifestSHA != b.ManifestSHA256 {
		t.Fatal("current policy loses immutable trust")
	}
}
