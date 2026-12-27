package startup

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	up "telecloud/updater"
	tx "telecloud/updater/transaction"
	"time"
)

const (
	PolicyFile       = "/etc/drivecloud-updater/policy.json"
	GenesisEnvelope  = "/etc/drivecloud-updater/bootstrap-a-envelope.json"
	BootstrapClaim   = "/etc/drivecloud-updater/bootstrap-a-claim.json"
	BootstrapReceipt = "/etc/drivecloud-updater/bootstrap-a-receipt.json"
	StateDir         = "/var/lib/drivecloud-updater"
	MetadataDir      = StateDir + "/metadata"
	TransactionDir   = StateDir + "/transactions"
	AdmissionDir     = StateDir + "/admission"
	socketName       = "dc-update-control"
	Repository       = "anonyloveme/drivecloudv2"
)

var errStartup = errors.New("supervisor_startup_refused")

type bootstrapRecord struct {
	Format            uint64      `json:"format"`
	PolicyID          string      `json:"policy_id"`
	PolicyDigest      string      `json:"policy_sha256"`
	PublicFingerprint string      `json:"public_key_sha256"`
	EnvelopeDigest    string      `json:"envelope_sha256"`
	Identity          tx.Identity `json:"identity"`
	ObservedUnix      int64       `json:"observed_unix"`
}

func digest(b []byte) string { h := sha256.Sum256(b); return hex.EncodeToString(h[:]) }
func recordFor(p up.Policy, envelope []byte, fp, approvedSHA string, now time.Time) (bootstrapRecord, error) {
	if p.Validate() != nil || p.Repository != Repository || p.Channel != up.Channel || p.Architecture != "arm64" ||
		p.InstalledSequence != 1 || p.InstalledVersion != "2.0.0" || now.Unix() <= 0 || p.InstalledManifestSHA != approvedSHA {
		return bootstrapRecord{}, errStartup
	}
	pub, e := base64.StdEncoding.Strict().DecodeString(p.PublicKey)
	if e != nil || digest(pub) != fp {
		return bootstrapRecord{}, errStartup
	}
	v, e := up.VerifyEnvelope(envelope, p, up.Floor{Sequence: 1, Hash: approvedSHA, Version: "2.0.0"}, now)
	if e != nil {
		return bootstrapRecord{}, errStartup
	}
	m, a := v.Manifest(), v.Artifact()
	if m.Sequence != 1 || m.ReleaseID != "drivecloud-v2-1-2.0.0" || m.Version != "2.0.0" || m.MinimumSequence != 1 ||
		m.Commit != p.InstalledCommit || m.FromSchema != p.InstalledSchema || m.ToSchema != p.InstalledSchema ||
		m.MigrationSHA != "" || !m.BackwardCompatible || len(m.Artifacts) != 1 ||
		a.OS != "linux" || a.Arch != "arm64" || !v.Compatible(p) || v.Hash() != approvedSHA {
		return bootstrapRecord{}, errStartup
	}
	identity := tx.Identity{Sequence: m.Sequence, Version: m.Version, Commit: m.Commit, Schema: m.ToSchema,
		ManifestSHA256: v.Hash(), ArtifactSHA256: a.SHA256, ArtifactBytes: a.Bytes}
	if !identity.Valid() {
		return bootstrapRecord{}, errStartup
	}
	raw, _ := json.Marshal(p)
	return bootstrapRecord{1, p.ID(), digest(raw), fp, digest(envelope), identity, now.Unix()}, nil
}

func savedRecordOK(p up.Policy, env []byte, rec bootstrapRecord, now time.Time) bool {
	if rec.Format != 1 || rec.ObservedUnix <= 0 || rec.ObservedUnix > now.Unix() {
		return false
	}
	// Expired A is retained as verified installed history, not eligible for
	// installation again. A brand-new bootstrap uses the current clock.
	x, e := recordFor(p, env, rec.PublicFingerprint, rec.Identity.ManifestSHA256, time.Unix(rec.ObservedUnix, 0))
	return e == nil && x == rec
}

func initialLedger(p up.Policy, envelope []byte, rec bootstrapRecord) up.Ledger {
	return up.Ledger{Format: 1, PolicyID: p.ID(), HighestSequence: 1, HighestVersion: rec.Identity.Version,
		ManifestSHA: rec.Identity.ManifestSHA256, ObservedUnix: rec.ObservedUnix, Envelope: envelope}
}

func currentPolicy(p up.Policy, installed tx.Identity) up.Policy {
	p.InstalledSequence = installed.Sequence
	p.InstalledVersion = installed.Version
	p.InstalledManifestSHA = installed.ManifestSHA256
	p.InstalledCommit = installed.Commit
	p.InstalledSchema = installed.Schema
	return p
}

func firstRowOK(raw []byte, identity tx.Identity) bool {
	// Bind immutable DiskStore row 1 to the signed A installation, not merely
	// any internally consistent journal supplied on this machine.
	var row struct {
		Prev  string
		State tx.State
	}
	return up.CanonicalDecode(raw, &row) == nil && row.Prev == "" &&
		row.State == (tx.State{Format: 1, Revision: 1, Installed: identity, Highest: identity})
}

func floorOK(s tx.State, l up.Ledger, a tx.Identity) bool {
	if !a.Valid() || !s.Installed.Valid() || !s.Highest.Valid() || s.Installed.Sequence < a.Sequence ||
		s.Highest.Sequence < s.Installed.Sequence || s.Installed.Schema != a.Schema || s.Highest.Schema != a.Schema ||
		(s.Installed.Sequence == a.Sequence && s.Installed != a) || (s.Highest.Sequence == a.Sequence && s.Highest != a) ||
		l.HighestSequence < s.Highest.Sequence || len(l.Envelope) == 0 {
		return false
	}
	if l.HighestSequence == s.Highest.Sequence && (l.HighestVersion != s.Highest.Version || l.ManifestSHA != s.Highest.ManifestSHA256) {
		return false
	}
	return true
}
