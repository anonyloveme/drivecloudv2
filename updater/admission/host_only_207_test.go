package admission

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"encoding/base64"
	"encoding/json"
	"errors"
	"golang.org/x/crypto/bcrypt"
	"path/filepath"
	"strings"
	up "telecloud/updater"
	tx "telecloud/updater/transaction"
	"testing"
	"time"
)

func TestSignedHostOnly207DisplayClassification(t *testing.T) {
	now := time.Unix(1798558000, 0)
	old := tx.Identity{Sequence: 2, Version: "2.0.2", Commit: "4232205aae5bf3aaf20cf17d32fc00cfcc848fa1", Schema: 1, ManifestSHA256: "8210b8ec47134d32e7becf1e223673cb05b9330ff5fcb56164783dab5e997902", ArtifactSHA256: "b4f235a82d08f0f2219f8849623e6f8c861f644f304e0ceee403abd86f0901d8", ArtifactBytes: 96801128}
	// Only synthetic disposable fixture signer; production signature never handled here.
	key := ed25519.NewKeyFromSeed(bytes.Repeat([]byte{8}, ed25519.SeedSize))
	policy := up.Policy{Repository: "anonyloveme/drivecloudv2", Channel: "stable", PublicKey: base64.StdEncoding.EncodeToString(key.Public().(ed25519.PublicKey)), InstalledSequence: old.Sequence, InstalledVersion: old.Version, InstalledCommit: old.Commit, InstalledManifestSHA: old.ManifestSHA256, InstalledSchema: old.Schema, Architecture: "arm64", UIOrigin: "https://example.invalid", StateDir: filepath.Join(t.TempDir(), "metadata")}
	floor := up.Floor{Sequence: old.Sequence, Hash: old.ManifestSHA256, Version: old.Version}
	m := up.Manifest{Product: up.Product, Repository: policy.Repository, Channel: policy.Channel, Sequence: 7, Version: "2.0.7", ReleaseID: "drivecloud-v2-7-2.0.7", Commit: strings.Repeat("7", 40), IssuedUnix: now.Unix() - 1, ExpiresUnix: now.Unix() + 600, MinimumSequence: 6, FromSchema: 1, ToSchema: 1, BackwardCompatible: true, Artifacts: []up.Artifact{{OS: "linux", Arch: "arm64", Name: "drivecloud-v2-linux-arm64", Bytes: 1024, SHA256: strings.Repeat("7", 64)}}, Notes: []string{hostOnly207Note}}
	signed := func(m up.Manifest) []byte {
		raw, _ := json.Marshal(m)
		sig := ed25519.Sign(key, up.SigningMessage(raw))
		enc, _ := json.Marshal(up.Envelope{ManifestB64: base64.StdEncoding.EncodeToString(raw), SignatureB64: base64.StdEncoding.EncodeToString(sig)})
		return enc
	}
	v, e := up.VerifyEnvelope(signed(m), policy, floor, now)
	if e != nil {
		t.Fatal(e)
	}
	r, e := releaseForVerified(policy, old, v)
	if e != nil || r == nil || !r.DisplayOnly || r.Identity.Version != "2.0.7" || r.Notes[0] != hostOnly207Note {
		t.Fatal("signed host-only classification", e, r)
	}
	for name, edit := range map[string]func(*up.Manifest){
		"missing signed marker":    func(z *up.Manifest) { z.Notes = nil },
		"wrong release":            func(z *up.Manifest) { z.Sequence = 8; z.Version = "2.0.8"; z.ReleaseID = "drivecloud-v2-8-2.0.8" },
		"compatible but host-only": func(z *up.Manifest) { z.MinimumSequence = 2 },
		"wrong minimum":            func(z *up.Manifest) { z.MinimumSequence = 5 },
		"schema migration":         func(z *up.Manifest) { z.ToSchema = 2; z.MigrationSHA = strings.Repeat("8", 64) },
		"not backward compatible":  func(z *up.Manifest) { z.BackwardCompatible = false },
		"unchanged commit":         func(z *up.Manifest) { z.Commit = old.Commit },
		"unchanged artifact": func(z *up.Manifest) {
			z.Artifacts = append([]up.Artifact{}, z.Artifacts...)
			z.Artifacts[0].SHA256 = old.ArtifactSHA256
		},
	} {
		t.Run(name, func(t *testing.T) {
			z := m
			edit(&z)
			v, e := up.VerifyEnvelope(signed(z), policy, floor, now)
			if e != nil {
				return
			}
			if r, e := releaseForVerified(policy, old, v); e == nil || r != nil {
				t.Fatal("incorrectly displayed", r, e)
			}
		})
	}
	tampered := signed(m)
	var env up.Envelope
	_ = json.Unmarshal(tampered, &env)
	sig, _ := base64.StdEncoding.DecodeString(env.SignatureB64)
	sig[0] ^= 1
	env.SignatureB64 = base64.StdEncoding.EncodeToString(sig)
	bad, _ := json.Marshal(env)
	if _, e := up.VerifyEnvelope(bad, policy, floor, now); !errors.Is(e, up.ErrSignature) {
		t.Fatal("bad signature accepted", e)
	}
	if _, e := up.VerifyEnvelope(signed(m), policy, floor, time.Unix(m.ExpiresUnix, 0)); !errors.Is(e, up.ErrExpired) {
		t.Fatal("expired accepted", e)
	}
	if _, e := up.VerifyEnvelope(signed(m), policy, up.Floor{Sequence: 7, Version: "2.0.7", Hash: strings.Repeat("9", 64)}, now); !errors.Is(e, up.ErrReplay) {
		t.Fatal("equivocation accepted", e)
	}
	other := old
	other.ArtifactSHA256 = strings.Repeat("9", 64)
	if r, e := releaseForVerified(policy, other, v); e == nil || r != nil {
		t.Fatal("wrong installed artifact accepted")
	}
}
func TestDisplayOnlyHostReleaseNeverAdmitted(t *testing.T) {
	now := time.Now()
	old, next := identity(1), identity(2)
	hash, _ := bcrypt.GenerateFromPassword([]byte("fixture-only"), bcrypt.DefaultCost)
	called := false
	s := &Service{current: func(context.Context) (tx.Identity, error) { return old, nil },
		catalog:           &testCatalog{r: Release{Identity: next, Notes: []string{hostOnly207Note}, Expires: now.Add(time.Hour).Unix(), DisplayOnly: true}},
		readyFor:          func(context.Context, tx.Identity, tx.Identity) error { called = true; return nil },
		requireApplyRoute: func(context.Context, tx.Identity, tx.Identity) (bool, error) { called = true; return false, nil },
		observe: func(_ context.Context, _ tx.Identity, _ string, reauth bool) (Binding, error) {
			x := Binding{ActorSHA: sum([]byte("fixture")), CredentialSHA: sum(hash), Expires: now.Add(time.Hour).Unix()}
			if reauth {
				x.Verifier = bytes.Clone(hash)
			}
			return x, nil
		},
		actor: sum([]byte("fixture")), credential: sum(hash), rate: &memRate{}}
	st := tx.State{Format: 1, Revision: 1, Installed: old, Highest: old}
	for _, refresh := range []bool{false, true} {
		v, e := s.view(context.Background(), st, refresh)
		if e != nil || v == nil || v.Candidate == nil || v.Candidate.Version != next.Version || v.CanApply || called {
			t.Fatal("untruthful or eligible view", e, v)
		}
	}
	if _, e := s.issue(context.Background(), st, strings.Repeat("s", 40), []byte("fixture-only"), next.Selection(), ""); !errors.Is(e, tx.ErrRelease) || called {
		t.Fatal("display-only release issuance attempted", e)
	}
}
