// Package main is a portable, network-free signing gate. The secret, release-control
// ref protection, approvals, independent floor, and publication are external
// authority boundaries. Never install this binary on any web/application host.
package main

import (
	"bytes"
	"crypto/ed25519"
	"crypto/sha256"
	"debug/buildinfo"
	"debug/elf"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"telecloud/updater"
	"time"
)

const repo = "anonyloveme/drivecloudv2"
const assetName = "drivecloud-v2-linux-arm64"
const maxProposal = 96 << 10
const seedName = "DRIVECLOUD_RELEASE_ED25519_SEED_B64"

var refused = errors.New("release control gate refused")

// Every reserved canonical proposal remains on the independently protected control
// branch indefinitely. Prior signed receipts must match their reserved bytes.
// The owner must separately approve exact proposal, verified build/test evidence,
// and the highest signed/public/deployed history. A fresh runner isn't a ledger.
type proposal struct {
	Format                 int    `json:"format"`
	CandidateRunID         uint64 `json:"candidate_run_id"`
	CandidateArtifactID    uint64 `json:"candidate_artifact_id"`
	CandidateControlCommit string `json:"candidate_control_commit"`
	LegacyInventorySHA256  string `json:"legacy_inventory_sha256"`
	ReviewReceiptSHA256    string `json:"review_receipt_sha256"`
	PriorEnvelopeSHA256    string `json:"prior_envelope_sha256"`
	ManifestB64            string `json:"manifest_b64"`
}
type selection struct {
	CandidateRunID         uint64 `json:"candidate_run_id"`
	CandidateArtifactID    uint64 `json:"candidate_artifact_id"`
	CandidateControlCommit string `json:"candidate_control_commit"`
	ProposalSHA256         string `json:"proposal_sha256"`
	ManifestSHA256         string `json:"manifest_sha256"`
	PreviousEnvelopeSHA256 string `json:"previous_envelope_sha256"`
	ReviewReceiptSHA256    string `json:"review_receipt_sha256"`
	LegacyInventorySHA256  string `json:"legacy_inventory_sha256"`
	Version                string `json:"version"`
	Sequence               uint64 `json:"sequence"`
	ReleaseID              string `json:"release_id"`
	Commit                 string `json:"commit"`
	ArtifactSHA256         string `json:"artifact_sha256"`
	ArtifactBytes          int64  `json:"artifact_bytes"`
	ExpiresUnix            int64  `json:"expires_unix"`
	EnvelopeSHA256         string `json:"envelope_sha256"`
}
type approved struct {
	selection
	manifest updater.Manifest
	raw      []byte
	envelope []byte
	pub      []byte
	previous updater.Policy
	floor    updater.Floor
}

func digest(b []byte) string { h := sha256.Sum256(b); return hex.EncodeToString(h[:]) }
func isHash(s string) bool {
	b, e := hex.DecodeString(s)
	return e == nil && len(b) == 32 && hex.EncodeToString(b) == s && !bytes.Equal(b, make([]byte, 32))
}
func isCommit(s string) bool {
	b, e := hex.DecodeString(s)
	return e == nil && len(b) == 20 && hex.EncodeToString(b) == s && !bytes.Equal(b, make([]byte, 20))
}
func strictB64(s string, max int) ([]byte, error) {
	b, e := base64.StdEncoding.Strict().DecodeString(s)
	if e != nil || len(b) < 1 || len(b) > max || base64.StdEncoding.EncodeToString(b) != s {
		return nil, refused
	}
	return b, nil
}
func publicKey(s, fp string) ([]byte, error) {
	b, e := strictB64(s, ed25519.PublicKeySize)
	if e != nil || len(b) != ed25519.PublicKeySize || bytes.Equal(b, make([]byte, len(b))) || !isHash(fp) || digest(b) != fp {
		return nil, refused
	}
	return b, nil
}
func onlyRegular(path string) (*os.File, os.FileInfo, error) {
	st, e := os.Lstat(path)
	if e != nil || !st.Mode().IsRegular() {
		return nil, nil, refused
	}
	f, e := os.Open(path)
	if e != nil {
		return nil, nil, refused
	}
	now, e := f.Stat()
	if e != nil || !os.SameFile(st, now) || !now.Mode().IsRegular() {
		f.Close()
		return nil, nil, refused
	}
	return f, now, nil
}
func readSmall(path string, max int64) ([]byte, error) {
	f, s, e := onlyRegular(path)
	if e != nil {
		return nil, e
	}
	defer f.Close()
	if s.Size() < 1 || s.Size() > max {
		return nil, refused
	}
	b, e := io.ReadAll(io.LimitReader(f, max+1))
	if e != nil || int64(len(b)) != s.Size() {
		return nil, refused
	}
	return b, nil
}
func filename(n int) string { return fmt.Sprintf("approved-%016d.json", n) }
func countRows(path string) (int, error) {
	s, e := os.Lstat(path)
	if e != nil || !s.IsDir() || s.Mode()&os.ModeSymlink != 0 {
		return 0, refused
	}
	files, e := os.ReadDir(path)
	if e != nil || len(files) > 10000 {
		return 0, refused
	}
	count := len(files)
	// Git needs an empty marker for the first receipt directory.
	if count > 0 && files[0].Name() == ".keep" {
		b, e := readSmall(filepath.Join(path, ".keep"), 64)
		if e != nil || string(b) != "release-control\n" {
			return 0, refused
		}
		files = files[1:]
		count--
	}
	for i, f := range files {
		if f.Name() != filename(i+1) || !f.Type().IsRegular() {
			return 0, refused
		}
	}
	return count, nil
}
func manifestProposal(raw []byte) (proposal, []byte, updater.Manifest, error) {
	var r proposal
	var m updater.Manifest
	if updater.CanonicalDecode(raw, &r) != nil || r.Format != 1 || r.CandidateRunID < 1 || r.CandidateRunID > updater.MaxSequence || r.CandidateArtifactID < 1 || r.CandidateArtifactID > updater.MaxSequence || !isCommit(r.CandidateControlCommit) || !isHash(r.LegacyInventorySHA256) || !isHash(r.ReviewReceiptSHA256) {
		return r, nil, m, refused
	}
	b, e := strictB64(r.ManifestB64, updater.MaxManifestBytes)
	if e != nil || updater.CanonicalDecode(b, &m) != nil {
		return r, nil, m, refused
	}
	if m.Product != updater.Product || m.Repository != repo || m.Channel != updater.Channel || len(m.Artifacts) != 1 || m.Artifacts[0].Arch != "arm64" || m.Artifacts[0].Name != assetName || m.FromSchema != m.ToSchema || m.MigrationSHA != "" || !m.BackwardCompatible {
		return r, nil, m, refused
	}
	return r, b, m, nil
}
func policy(m updater.Manifest, raw, pub []byte) updater.Policy {
	// In-memory verifier values, never a deployable policy.
	return updater.Policy{Repository: repo, Channel: "stable", PublicKey: base64.StdEncoding.EncodeToString(pub), InstalledSequence: m.Sequence, InstalledManifestSHA: digest(raw), InstalledVersion: m.Version, InstalledCommit: m.Commit, InstalledSchema: m.ToSchema, Architecture: "arm64", UIOrigin: "https://release-policy.invalid", StateDir: filepath.Join(os.TempDir(), "drivecloud-release-validator")}
}
func floor(p updater.Policy) updater.Floor {
	return updater.Floor{Sequence: p.InstalledSequence, Hash: p.InstalledManifestSHA, Version: p.InstalledVersion}
}
func checkNext(m updater.Manifest, raw, pub []byte, prev *updater.Policy, now time.Time) (updater.Policy, error) {
	if prev == nil {
		if m.Sequence != 1 || m.Version != "2.0.0" || m.MinimumSequence != 1 {
			return updater.Policy{}, refused
		}
		p := policy(m, raw, pub)
		if p.Validate() != nil {
			return p, refused
		}
		if _, e := updater.ValidateManifest(m, p, now); e != nil {
			return p, refused
		}
		return p, nil
	}
	if m.Sequence != prev.InstalledSequence+1 || m.MinimumSequence > prev.InstalledSequence || m.FromSchema != prev.InstalledSchema {
		return *prev, refused
	}
	if _, e := updater.ValidateManifest(m, *prev, now); e != nil {
		return *prev, refused
	}
	return *prev, nil
}
func exactEnvelope(env, raw []byte, p updater.Policy, now time.Time) error {
	v, e := updater.VerifyEnvelope(env, p, floor(p), now)
	if e != nil || v.Hash() != digest(raw) || !v.Compatible(p) {
		return refused
	}
	return nil
}

// expectedPrev is "genesis" only at first reservation or the exact SHA-256 of
// the independently verified previous signed envelope, NOT an installed seq0.
func inspect(dir, approvedSHA, expectedPrev, pubB64, fp string, final bool, now time.Time) (approved, error) {
	var result approved
	pub, e := publicKey(pubB64, fp)
	if e != nil || !isHash(approvedSHA) {
		return result, refused
	}
	info, e := os.Lstat(dir)
	if e != nil || !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
		return result, refused
	}
	pn, e := countRows(filepath.Join(dir, "reservations"))
	if e != nil || pn == 0 {
		return result, refused
	}
	rn, e := countRows(filepath.Join(dir, "receipts"))
	if e != nil || (!final && rn != pn-1) || (final && rn != pn) {
		return result, refused
	}
	var prev *updater.Policy
	prevDigest := ""
	for i := 1; i <= pn; i++ {
		rraw, e := readSmall(filepath.Join(dir, "reservations", filename(i)), maxProposal)
		if e != nil {
			return result, e
		}
		r, raw, m, e := manifestProposal(rraw)
		if e != nil || m.Sequence != uint64(i) || r.PriorEnvelopeSHA256 != prevDigest {
			return result, refused
		}
		when := time.Unix(m.IssuedUnix, 0)
		if i == pn {
			when = now
		}
		p, e := checkNext(m, raw, pub, prev, when)
		if e != nil {
			return result, e
		}
		var envelope []byte
		if i <= rn {
			envelope, e = readSmall(filepath.Join(dir, "receipts", filename(i)), updater.MaxEnvelopeBytes)
			if e != nil || exactEnvelope(envelope, raw, p, when) != nil {
				return result, refused
			}
		}
		if i == pn {
			pin := prevDigest
			if pin == "" {
				pin = "genesis"
			}
			if pin != expectedPrev || digest(rraw) != approvedSHA {
				return result, refused
			}
			a := m.Artifacts[0]
			es := ""
			if len(envelope) > 0 {
				es = digest(envelope)
			}
			result = approved{selection: selection{r.CandidateRunID, r.CandidateArtifactID, r.CandidateControlCommit, approvedSHA, digest(raw), pin, r.ReviewReceiptSHA256, r.LegacyInventorySHA256, m.Version, m.Sequence, m.ReleaseID, m.Commit, a.SHA256, a.Bytes, m.ExpiresUnix, es}, manifest: m, raw: raw, envelope: envelope, pub: pub, previous: p, floor: floor(p)}
		}
		if len(envelope) > 0 {
			newP := policy(m, raw, pub)
			prev = &newP
			prevDigest = digest(envelope)
		}
	}
	return result, nil
}
func checkAsset(path string, want updater.Artifact) error {
	if filepath.Base(path) != assetName {
		return refused
	}
	f, s, e := onlyRegular(path)
	if e != nil {
		return e
	}
	defer f.Close()
	if s.Size() != want.Bytes || s.Size() < 64 || s.Size() > updater.MaxArtifactBytes {
		return refused
	}
	el, e := elf.NewFile(f)
	if e != nil || el.Class != elf.ELFCLASS64 || el.Data != elf.ELFDATA2LSB || el.Machine != elf.EM_AARCH64 || (el.Type != elf.ET_EXEC && el.Type != elf.ET_DYN) {
		return refused
	}
	for _, p := range el.Progs {
		if p.Type == elf.PT_INTERP {
			return refused
		}
	}
	bi, e := buildinfo.Read(f)
	if e != nil || bi.Main.Path != "telecloud" {
		return refused
	}
	settings := map[string]string{}
	for _, r := range bi.Settings {
		if _, ok := settings[r.Key]; ok {
			return refused
		}
		settings[r.Key] = r.Value
	}
	// The current reviewed product build uses NO tags. Synthetic QA artifacts
	// and alternative compilation profiles must never become a production release.
	if settings["GOOS"] != "linux" || settings["GOARCH"] != "arm64" || settings["CGO_ENABLED"] != "0" || settings["-tags"] != "" {
		return refused
	}
	h := sha256.New()
	n, e := io.Copy(h, io.LimitReader(f, want.Bytes+1))
	if e != nil || n != want.Bytes || hex.EncodeToString(h.Sum(nil)) != want.SHA256 {
		return refused
	}
	return nil
}
func signExact(a approved, seed []byte, now time.Time) ([]byte, error) {
	if len(seed) != ed25519.SeedSize || bytes.Equal(seed, make([]byte, ed25519.SeedSize)) || len(a.envelope) != 0 || a.manifest.ExpiresUnix <= now.Unix() {
		return nil, refused
	}
	k := ed25519.NewKeyFromSeed(seed)
	defer clear(k)
	if !bytes.Equal(k.Public().(ed25519.PublicKey), a.pub) {
		return nil, refused
	}
	sig := ed25519.Sign(k, updater.SigningMessage(a.raw))
	env, e := json.Marshal(updater.Envelope{ManifestB64: base64.StdEncoding.EncodeToString(a.raw), SignatureB64: base64.StdEncoding.EncodeToString(sig)})
	if e != nil || exactEnvelope(env, a.raw, a.previous, now) != nil {
		return nil, refused
	}
	return env, nil
}
func newFile(path string, raw []byte) error {
	f, e := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if e != nil {
		return refused
	}
	defer f.Close()
	n, e := f.Write(raw)
	if e != nil || n != len(raw) || f.Sync() != nil {
		return refused
	}
	return f.Close()
}
func run(args []string, now time.Time, out io.Writer) error {
	if len(args) < 6 {
		return refused
	}
	cmd := args[0]
	final := cmd == "inspect-publish" || cmd == "verify-publish"
	a, e := inspect(args[1], args[2], args[3], args[4], args[5], final, now)
	if e != nil {
		return e
	}
	switch cmd {
	case "inspect", "inspect-publish":
		if len(args) != 6 {
			return refused
		}
	case "verify", "verify-publish":
		if len(args) != 7 || checkAsset(args[6], a.manifest.Artifacts[0]) != nil {
			return refused
		}
	case "sign":
		if len(args) != 8 || checkAsset(args[6], a.manifest.Artifacts[0]) != nil {
			return refused
		}
		// Environment approval and restricted control ref are configured by the
		// operator, not inferred from environment strings. These are extra guards.
		if os.Getenv("GITHUB_ACTIONS") != "true" || os.Getenv("GITHUB_ACTOR") != "github-actions[bot]" || os.Getenv("GITHUB_TRIGGERING_ACTOR") != "github-actions[bot]" || os.Getenv("GITHUB_RUN_ATTEMPT") != "1" || os.Getenv("GITHUB_REPOSITORY") != repo || os.Getenv("GITHUB_REF") != "refs/heads/drivecloud-release-control" || os.Getenv("GITHUB_EVENT_NAME") != "workflow_dispatch" || os.Getenv("GITHUB_WORKFLOW_REF") != repo+"/.github/workflows/drivecloud-v2-sign.yml@refs/heads/drivecloud-release-control" {
			return refused
		}
		secret := os.Getenv(seedName)
		if os.Unsetenv(seedName) != nil {
			return refused
		}
		seed, e := strictB64(secret, ed25519.SeedSize)
		secret = ""
		defer clear(seed)
		if e != nil || len(seed) != ed25519.SeedSize {
			return refused
		}
		env, e := signExact(a, seed, now)
		if e != nil {
			return e
		}
		if newFile(args[7], env) != nil {
			return refused
		}
		a.selection.EnvelopeSHA256 = digest(env)
	default:
		return refused
	}
	return json.NewEncoder(out).Encode(a.selection)
}
func main() {
	// No errors include input values, a secret, hash preimage, or environment.
	if e := run(os.Args[1:], time.Now(), os.Stdout); e != nil {
		fmt.Fprintln(os.Stderr, "DriveCloud release control refused. Verify protected approvals, exact history, artifact and trust pins.")
		os.Exit(1)
	}
}
