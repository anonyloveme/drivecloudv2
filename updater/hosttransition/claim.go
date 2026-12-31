// Package hosttransition is Stage A, a pure signed-package inspection foundation.
// It deliberately has NO host authority constructor, protected host reader,
// executable entry point or mutation capability. It is not wired into a daemon.
package hosttransition

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	up "telecloud/updater"
	tx "telecloud/updater/transaction"
)

var errRefused = errors.New("host transition evidence refused")

const (
	repository = "anonyloveme/drivecloudv2"
	// Public signer already pinned in stock's protected policy. Stage B must
	// independently load and match the real root-protected on-host policy.
	publicKey          = "aHvINtWA2LapgmopuE6aluNy4YIlo6b7kZTrblq4iA4="
	publicKeySHA       = "353f8c8b3cc6f3b5a3ca004df5c3437d7f7ece2dbb84ab26ef521eace61db0b1"
	transitionPrefix   = "drivecloud-host-transition-v2:2:2.0.2:7:2.0.7:10:2.0.10:"
	profilePrefix      = "drivecloud-profile-v1:"
	hostReviewPrefix   = "drivecloud-host-review-v2:"
	oldEnvelopeSHA     = "e62ecf97a73c0561b5b7ea4c64554880bd2eccdfb441e54c39496cb37dc5b876"
	oldArtifactSHA     = "ffd77bea313a43b74c1dbff1f28c7bfa5dba9a1d474709b15de29220d9040c33"
	oldCommit          = "a17dc76b334705f1cfa31c0636d702692e45f05d"
	oldManifestSHA     = "428ce1a0f4cf892755f52339124e4e16eead466326925041a3a69f6baf9a257b"
	old6EnvelopeSHA    = "0b3b2418758f87e2aaec5e48e1f00546c80b3cfebd79197e76ec74ef571a008c"
	old7Expiry         = int64(1799077081)
	public8Commit      = "5610d793db6ac53bdd7f7af8be4301e8fefa8e83"
	public8ArtifactSHA = "b8025e86dd7c148e74e485a6083339ac674d9349c9a4c258695900522907c67a"
	// Public 9 was published but never installed on this recovery lineage.
	public9Commit = "48ec1099628c660b563e65ec16091808b22b6b2f"
	public9ArtifactSHA = "974ed753813bc4b180da264b984fa91a683f0aaa5b21a1f5fb625f081c309353"
	public9SupervisorSHA = "945bc3c2606bfc0c8500a73090482182b98ffaee81027516a1e5bd87292daf01"
	// Prior genuine profile/capability review pins, not values trusted merely
	// because a new candidate or receipt repeats them. Stage B must compare
	// actual protected profile/anchor against independently authorized evidence.
	approvedPrivilegesSHA = "f58575c477f0427b3bcb1f6384848b368f1fbeaffb47e5ae11bbbad0ef61d911"
	approvedBackupABISHA  = "c13d3c7177fa2977135793cc03b3766629d5df0a584b34d1be8acd0b789c73d2"
	old7SupervisorSHA     = "ff8a7d7308af175befbe2b54567746c98ba420d224e669764a8bce8a675b527c"
	stock8SupervisorSHA   = "de097a7ae559a738728cdacaaa73c40ba2f8a3ba3311e0f8e33a292423de6589"
	base2EnvelopeSHA      = "a8d6295143615807a0652f08a2045ba665376db7c41f887e323978901d912f6d"
	// Official immutable public release publication timestamps. These times
	// authenticate PUBLIC bytes only, never historical host installation.
	base2PublicPublishedUnix = int64(1798544481)
	host7PublicPublishedUnix = int64(1798559645)
)

// Public signed identities; their existence is NOT evidence of actual installation.
func base2() tx.Identity {
	return tx.Identity{Sequence: 2, Version: "2.0.2", Commit: "4232205aae5bf3aaf20cf17d32fc00cfcc848fa1", Schema: 1,
		ManifestSHA256: "8210b8ec47134d32e7becf1e223673cb05b9330ff5fcb56164783dab5e997902",
		ArtifactSHA256: "b4f235a82d08f0f2219f8849623e6f8c861f644f304e0ceee403abd86f0901d8", ArtifactBytes: 96801128}
}
func host6() tx.Identity {
	return tx.Identity{Sequence: 6, Version: "2.0.6", Commit: "97bedf11e79ebfe2d8d84be1513b6a0ba103485f", Schema: 1,
		ManifestSHA256: "04d1979a21b06c620952f7781d0d9cd61eb2f3ad4728c580c87be3a0825a2b4a",
		ArtifactSHA256: "a4c3c5c276b7a94664ca8c1af5b99e2e1f876a8607ae0478df92a718953f6e32", ArtifactBytes: 96997736}
}
func host7() tx.Identity {
	return tx.Identity{Sequence: 7, Version: "2.0.7", Commit: oldCommit, Schema: 1, ManifestSHA256: oldManifestSHA,
		ArtifactSHA256: oldArtifactSHA, ArtifactBytes: 96997736}
}

func sha(b []byte) string { h := sha256.Sum256(b); return hex.EncodeToString(h[:]) }
func nonzeroHex(s string, n int) bool {
	b, e := hex.DecodeString(s)
	return e == nil && len(b) == n && hex.EncodeToString(b) == s && s != strings.Repeat("0", 2*n)
}

// Claim is only parsed, public metadata. It carries no authorization.
type Claim struct {
	Note             string
	SupervisorSHA    string
	PrivilegesSHA    string
	BackupABISHA     string
	ReviewWitnessSHA string
	SourceReviewSHA  string
}

// Known prior supervisor members are not allowed in this recovery build.
// This denylist is additional defense, never evidence of reviewed new code.
func newSupervisorDigestOK(s string) bool {
	return nonzeroHex(s, 32) && s != old7SupervisorSHA && s != stock8SupervisorSHA && s != public9SupervisorSHA
}
func transitionNote(supervisorSHA string) string {
	return transitionPrefix + oldEnvelopeSHA + ":" + oldArtifactSHA + ":" + oldCommit + ":" + supervisorSHA
}

func hostReviewNote(witness, sourceReview string) string {
	return hostReviewPrefix + witness + ":" + sourceReview
}

// ParseClaim requires exactly one profile note, exact direct host7→10 note,
// and independently reviewed one-time host witness/source review digest note. Other ordinary release notes are allowed; malformed,
// case/space-aliased or unknown reserved-prefix notes fail closed.
// A note or this return value alone is not signature or installation proof.
func ParseClaim(notes []string) (Claim, error) {
	var c Claim
	if len(notes) == 0 || len(notes) > 12 {
		return c, errRefused
	}
	for _, n := range notes {
		if !utf8.ValidString(n) || len(n) > 512 {
			return Claim{}, errRefused
		}
		for _, r := range n {
			if unicode.IsControl(r) || unicode.Is(unicode.Cf, r) {
				return Claim{}, errRefused
			}
		}
		reserved := strings.ToLower(strings.TrimSpace(n))
		switch {
		case strings.HasPrefix(reserved, "drivecloud-host-transition"):
			if c.Note != "" || !strings.HasPrefix(n, transitionPrefix) {
				return Claim{}, errRefused
			}
			parts := strings.Split(n[len(transitionPrefix):], ":")
			if len(parts) != 4 || parts[0] != oldEnvelopeSHA || parts[1] != oldArtifactSHA ||
				parts[2] != oldCommit || !newSupervisorDigestOK(parts[3]) || n != transitionNote(parts[3]) {
				return Claim{}, errRefused
			}
			c.Note = n
			c.SupervisorSHA = parts[3]
		case strings.HasPrefix(reserved, "drivecloud-host-review"):
			if c.ReviewWitnessSHA != "" || !strings.HasPrefix(n, hostReviewPrefix) {
				return Claim{}, errRefused
			}
			p := strings.Split(n[len(hostReviewPrefix):], ":")
			if len(p) != 2 || !distinctHashes(p[0], p[1]) || n != hostReviewNote(p[0], p[1]) {
				return Claim{}, errRefused
			}
			c.ReviewWitnessSHA, c.SourceReviewSHA = p[0], p[1]
		case strings.HasPrefix(reserved, "drivecloud-profile"):
			if c.PrivilegesSHA != "" || !strings.HasPrefix(n, profilePrefix) {
				return Claim{}, errRefused
			}
			parts := strings.Split(n[len(profilePrefix):], ":")
			if len(parts) != 2 || parts[0] != approvedPrivilegesSHA || parts[1] != approvedBackupABISHA ||
				n != profilePrefix+parts[0]+":"+parts[1] {
				return Claim{}, errRefused
			}
			c.PrivilegesSHA = parts[0]
			c.BackupABISHA = parts[1]
		}
	}
	if c.Note == "" || c.PrivilegesSHA == "" || c.ReviewWitnessSHA == "" || c.SourceReviewSHA == "" {
		return Claim{}, errRefused
	}
	return c, nil
}

// Inspection is signed, public package metadata ONLY. It contains no host
// generation/evidence, transaction, compatibility permission or Apply grant.
// No API uses it as runtime HostAuthority. Getters return copies.
type Inspection struct {
	id              tx.Identity
	claim           Claim
	members         [4]Member
	envelopeSHA     string
	issued, expires int64
}

func (i Inspection) Identity() tx.Identity    { return i.id }
func (i Inspection) Claim() Claim             { return i.claim }
func (i Inspection) Members() [4]Member       { return i.members }
func (i Inspection) EnvelopeSHA() string      { return i.envelopeSHA }
func (i Inspection) Validity() (int64, int64) { return i.issued, i.expires }

// Public cryptographic inspection does not read a live root policy or actual
// replay ledger. It uses exact compiled public signer and predecessor identity;
// Stage B must additionally match the root-protected actual policy and state.
func publicPolicy(i tx.Identity) up.Policy {
	return up.Policy{Repository: repository, Channel: up.Channel, PublicKey: publicKey,
		InstalledSequence: i.Sequence, InstalledManifestSHA: i.ManifestSHA256, InstalledVersion: i.Version,
		InstalledCommit: i.Commit, InstalledSchema: i.Schema, Architecture: "arm64",
		UIOrigin: "https://drive.hoanganhblog.eu.org", StateDir: "/var/lib/drivecloud-updater/metadata"}
}

// Stage B must match the actual authenticated root policy from a protected
// descriptor. This predicate is only a value comparison, not file trust.
func matchesActualPolicy(p up.Policy) bool {
	return p.Validate() == nil && p.Repository == repository && p.Channel == up.Channel && p.PublicKey == publicKey &&
		p.InstalledSequence == 1 && p.InstalledVersion == "2.0.0" && p.InstalledSchema == 1 &&
		p.InstalledCommit == "2be0318873a8dca31c62a0dc03e10683563167dc" &&
		p.InstalledManifestSHA == "28ade4a7cecfa27ddb6c926009ebff08aca5524729982aff42e7bb6d50271c5e" &&
		p.Architecture == "arm64" && p.UIOrigin == "https://drive.hoanganhblog.eu.org" && p.StateDir == "/var/lib/drivecloud-updater/metadata"
}
func floor(i tx.Identity) up.Floor {
	return up.Floor{Sequence: i.Sequence, Hash: i.ManifestSHA256, Version: i.Version}
}

func targetIdentity(v up.Verified) tx.Identity {
	m, a := v.Manifest(), v.Artifact()
	return tx.Identity{Sequence: m.Sequence, Version: m.Version, Commit: m.Commit,
		Schema: m.ToSchema, ManifestSHA256: v.Hash(), ArtifactSHA256: a.SHA256, ArtifactBytes: a.Bytes}
}

// Stock up.VerifyEnvelope has a future skew tolerance; a live installation
// window is stricter here: no future issue time, no expiry tolerance.
func currentWindow(m up.Manifest, at time.Time) bool {
	return m.IssuedUnix > 0 && at.Unix() >= m.IssuedUnix && at.Unix() < m.ExpiresUnix
}

// shape9 (legacy internal name) requires exact recovery10 lineage and one signed Linux ARM64 asset. A future
// new commit/digest is deliberately not guessed; signed package+note bind them.
func shape9(m up.Manifest, a up.Artifact, manifestSHA string) (tx.Identity, Claim, error) {
	c, e := ParseClaim(m.Notes)
	i := tx.Identity{Sequence: m.Sequence, Version: m.Version, Commit: m.Commit, Schema: m.ToSchema,
		ManifestSHA256: manifestSHA, ArtifactSHA256: a.SHA256, ArtifactBytes: a.Bytes}
	if e != nil || !i.Valid() || m.Repository != repository || m.Product != up.Product || m.Channel != up.Channel ||
		m.Sequence != 10 || m.Version != "2.0.10" || m.ReleaseID != "drivecloud-v2-10-2.0.10" ||
		m.MinimumSequence != 2 || m.FromSchema != 1 || m.ToSchema != 1 || m.MigrationSHA != "" || !m.BackwardCompatible ||
		len(m.Artifacts) != 1 || m.Artifacts[0] != a || a.OS != "linux" || a.Arch != "arm64" || a.Name != "drivecloud-v2-linux-arm64" ||
		i.Commit == base2().Commit || i.Commit == host6().Commit || i.Commit == host7().Commit || i.Commit == public8Commit || i.Commit == public9Commit ||
		i.ArtifactSHA256 == base2().ArtifactSHA256 || i.ArtifactSHA256 == host6().ArtifactSHA256 || i.ArtifactSHA256 == host7().ArtifactSHA256 || i.ArtifactSHA256 == public8ArtifactSHA || i.ArtifactSHA256 == public9ArtifactSHA {
		return tx.Identity{}, Claim{}, errRefused
	}
	return i, c, nil
}

// inspectNewAt is PRIVATE. The only live/public inspection API below takes
// time.Now internally. The historical path below is also private and inaccessible
// until a later protected adapter has real committed host evidence.
func inspectNewAt(env, elf []byte, at time.Time) (Inspection, error) {
	return inspectNewReaderAt(env, bytes.NewReader(elf), int64(len(elf)), at)
}
func inspectNewReaderAt(env []byte, r io.ReaderAt, size int64, at time.Time) (Inspection, error) {
	var bad Inspection
	if len(env) < 1 || len(env) > 32768 {
		return bad, errRefused
	}
	p := publicPolicy(base2())
	v, e := up.VerifyEnvelope(env, p, floor(base2()), at)
	if e != nil || !v.Compatible(p) || !currentWindow(v.Manifest(), at) {
		return bad, errRefused
	}
	m, a := v.Manifest(), v.Artifact()
	i, c, e := shape9(m, a, v.Hash())
	if e != nil || targetIdentity(v) != i {
		return bad, errRefused
	}
	members, e := inspectSignedHostPackReader(r, size, a, m.Version, m.Commit)
	if e != nil || !newSupervisorDigestOK(members[0].SHA) || members[0].SHA != c.SupervisorSHA {
		return bad, errRefused
	}
	return Inspection{i, c, members, sha(env), m.IssuedUnix, m.ExpiresUnix}, nil
}

// InspectCurrentCandidate verifies only current-time signed package bytes.
// It is standalone only and must be followed by exact authenticated public
// predecessor pair inspection, protected history, and reviewed build provenance.
// It cannot authorize installation, current replay floor, startup, provision,
// or Apply: actual trusted root policy and host evidence remain separate.
func InspectCurrentCandidate(envelope, artifact []byte) (Inspection, error) {
	return inspectNewAt(envelope, artifact, time.Now())
}

// No historical inspection is exported. A Stage-B protected reader must first
// authenticate the actual V3 historical receipt anchor and durable completed
// transition; in Stage A those evidence types have no external constructor.
// Tests may exercise pure helpers, never establish actual host authority.
func checkOldEnvelopeAt(env []byte, observed time.Time) (up.Verified, error) {
	var bad up.Verified
	if len(env) != 966 || sha(env) != oldEnvelopeSHA {
		return bad, errRefused
	}
	p := publicPolicy(host6())
	v, e := up.VerifyEnvelope(env, p, floor(host6()), observed)
	if e != nil || !v.Compatible(p) || !currentWindow(v.Manifest(), observed) {
		return bad, errRefused
	}
	m, a := v.Manifest(), v.Artifact()
	if targetIdentity(v) != host7() || m.ReleaseID != fmt.Sprintf("drivecloud-v2-%d-%s", 7, "2.0.7") ||
		m.MinimumSequence != 6 || m.FromSchema != 1 || m.ToSchema != 1 || m.MigrationSHA != "" || !m.BackwardCompatible ||
		m.ExpiresUnix != old7Expiry || len(m.Artifacts) != 1 || a.OS != "linux" || a.Arch != "arm64" || a.Name != "drivecloud-v2-linux-arm64" {
		return bad, errRefused
	}
	return v, nil
}

// inspectPublicBase2 authenticates exact original released app2 package at its
// known immutable public publication time; not a proof it ever ran on a host.
// This extra public package is required to reject reuse of its embedded stock
// supervisor without guessing a base2 member digest or using private metadata.
func inspectPublicBase2(env, artifact []byte) ([4]Member, error) {
	return inspectPublicBase2Reader(env, bytes.NewReader(artifact), int64(len(artifact)))
}
func inspectPublicBase2Reader(env []byte, r io.ReaderAt, size int64) ([4]Member, error) {
	var bad [4]Member
	if len(env) != 1130 || sha(env) != base2EnvelopeSHA {
		return bad, errRefused
	}
	at := time.Unix(base2PublicPublishedUnix, 0)
	p := publicPolicy(base2())
	v, e := up.VerifyEnvelope(env, p, floor(base2()), at)
	if e != nil || !v.Compatible(p) || !currentWindow(v.Manifest(), at) || targetIdentity(v) != base2() {
		return bad, errRefused
	}
	m, a := v.Manifest(), v.Artifact()
	if m.ReleaseID != "drivecloud-v2-2-2.0.2" || m.MinimumSequence != 1 || m.FromSchema != 1 || m.ToSchema != 1 ||
		m.MigrationSHA != "" || !m.BackwardCompatible || len(m.Artifacts) != 1 || a.OS != "linux" || a.Arch != "arm64" || a.Name != "drivecloud-v2-linux-arm64" {
		return bad, errRefused
	}
	return inspectSignedHostPackReader(r, size, a, m.Version, m.Commit)
}
func inspectPublicHost7(env, artifact []byte) ([4]Member, error) {
	var bad [4]Member
	// Public historic release verification, emphatically NOT host history.
	v, e := checkOldEnvelopeAt(env, time.Unix(host7PublicPublishedUnix, 0))
	if e != nil {
		return bad, errRefused
	}
	m, e := inspectSignedHostPack(artifact, v.Artifact(), "2.0.7", oldCommit)
	if e != nil || m[0].SHA != old7SupervisorSHA {
		return bad, errRefused
	}
	return m, nil
}

// PairInspection is separate from standalone Inspection. Neither constitutes
// HostAuthority, but a future build/review gate must explicitly require the
// paired result before independently checking new native build provenance.
type PairInspection struct {
	candidate         Inspection
	baseSupervisorSHA string
	predecessor       [4]Member
}

func (i PairInspection) Candidate() Inspection         { return i.candidate }
func (i PairInspection) BaseSupervisorSHA() string     { return i.baseSupervisorSHA }
func (i PairInspection) PredecessorMembers() [4]Member { return i.predecessor }

// InspectCurrentPublicPair binds public signed2 and signed7 stock members to a
// currently valid signed10 successor. Prior publication times are fixed from
// their actual immutable public releases, not supplied by caller and not a
// historical host observation. Compares exact signed7 unit members and rejects
// reused signed2/7/8 supervisor bytes. Public inspection still cannot authorize
// installation; protected V3 history, actual same-profile proof and new native
// build provenance are separately mandatory.
func InspectCurrentPublicPair(baseEnvelope, baseArtifact, oldEnvelope, oldArtifact, newEnvelope, newArtifact []byte) (PairInspection, error) {
	var bad PairInspection
	base, e := inspectPublicBase2(baseEnvelope, baseArtifact)
	if e != nil {
		return bad, errRefused
	}
	old, e := inspectPublicHost7(oldEnvelope, oldArtifact)
	if e != nil {
		return bad, errRefused
	}
	candidate, e := inspectNewAt(newEnvelope, newArtifact, time.Now())
	if e != nil || !preinstallMembersMatch(base, old, candidate.members) {
		return bad, errRefused
	}
	return PairInspection{candidate, base[0].SHA, old}, nil
}
