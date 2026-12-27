package main

// Offline genesis ONLY. The public key is supplied independently; this code
// neither generates a signer nor enrolls a server. Never invent a sequence 0.
import (
	"bytes"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"strconv"
	"telecloud/updater"
	"time"
)

const repoStable = "anonyloveme/drivecloudv2"

func genesis(m updater.Manifest) bool {
	return m.Repository == repoStable && m.Channel == "stable" && m.Product == updater.Product && m.Version == "2.0.0" && m.Sequence == 1 && m.MinimumSequence == 1 && m.FromSchema > 0 && m.FromSchema == m.ToSchema && m.MigrationSHA == "" && m.BackwardCompatible && len(m.Artifacts) == 1 && m.Artifacts[0].Arch == "arm64"
}

// prepare-bootstrap SCHEMA SPEC ELF NEWDIR
// seal-bootstrap PINNED_PUBLIC_KEY_BASE64 MANIFEST RAW64_SIGNATURE ELF OUT
func bootstrap(args []string, now time.Time) error {
	if len(args) == 5 && args[0] == "prepare-bootstrap" {
		schema, e := strconv.ParseUint(args[1], 10, 64)
		if e != nil || schema == 0 || strconv.FormatUint(schema, 10) != args[1] {
			return invalid
		}
		raw, e := small(args[2], 16384)
		if e != nil {
			return invalid
		}
		var s spec
		buf := new(bytes.Buffer)
		if json.Compact(buf, raw) != nil || updater.CanonicalDecode(buf.Bytes(), &s) != nil {
			return invalid
		}
		a, e := fileArtifact(args[3], "arm64")
		if e != nil {
			return invalid
		}
		m := updater.Manifest{Product: updater.Product, Repository: repoStable, Channel: "stable", Sequence: s.Sequence, ReleaseID: "drivecloud-v2-1-2.0.0", Version: s.Version, Commit: s.Commit, IssuedUnix: s.Issued, ExpiresUnix: s.Expires, MinimumSequence: 1, FromSchema: schema, ToSchema: schema, BackwardCompatible: true, Artifacts: []updater.Artifact{a}, Notes: s.Notes}
		if !genesis(m) {
			return invalid
		}
		p := updater.Policy{Repository: repoStable, Channel: "stable", InstalledSequence: m.Sequence, InstalledVersion: m.Version, InstalledCommit: m.Commit, Architecture: "arm64"}
		if _, e = updater.ValidateManifest(m, p, now); e != nil {
			return invalid
		}
		b, e := json.Marshal(m)
		if e != nil {
			return invalid
		}
		if os.Mkdir(args[4], 0700) != nil {
			return invalid
		}
		if e = output(filepath.Join(args[4], "manifest.json"), b); e != nil {
			return e
		}
		return output(filepath.Join(args[4], "signing-input.bin"), updater.SigningMessage(b))
	}
	if len(args) == 6 && args[0] == "seal-bootstrap" {
		key, e := base64.StdEncoding.Strict().DecodeString(args[1])
		if e != nil || len(key) != ed25519.PublicKeySize || base64.StdEncoding.EncodeToString(key) != args[1] {
			return invalid
		}
		b, e := small(args[2], updater.MaxManifestBytes)
		if e != nil {
			return e
		}
		var m updater.Manifest
		if updater.CanonicalDecode(b, &m) != nil || !genesis(m) {
			return invalid
		}
		sig, e := small(args[3], 64)
		if e != nil || len(sig) != 64 {
			return invalid
		}
		a, e := fileArtifact(args[4], "arm64")
		if e != nil || a != m.Artifacts[0] {
			return invalid
		}
		env, e := json.Marshal(updater.Envelope{ManifestB64: base64.StdEncoding.EncodeToString(b), SignatureB64: base64.StdEncoding.EncodeToString(sig)})
		if e != nil {
			return invalid
		}
		h := sha256.Sum256(b)
		digest := hex.EncodeToString(h[:])
		state, e := filepath.Abs(filepath.Join(".", "public-verification-only"))
		if e != nil {
			return invalid
		}
		// In-memory verification context for the signed genesis, NOT trust enrollment.
		p := updater.Policy{Repository: repoStable, Channel: "stable", PublicKey: args[1], InstalledSequence: 1, InstalledVersion: m.Version, InstalledCommit: m.Commit, InstalledManifestSHA: digest, InstalledSchema: m.ToSchema, Architecture: "arm64", UIOrigin: "https://drive.hoanganhblog.eu.org", StateDir: state}
		if _, e = updater.VerifyEnvelope(env, p, updater.Floor{Sequence: 1, Version: m.Version, Hash: digest}, now); e != nil {
			return invalid
		}
		return output(args[5], env)
	}
	return invalid
}
