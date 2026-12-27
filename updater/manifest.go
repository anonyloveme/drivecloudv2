// Package updater is the check-only core of DriveCloud V2's proposed updater.
// No service control, shell invocation, database migration, artifact execution,
// extraction, active-release replacement or real apply exists in this package.
package updater

import (
	"bytes"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

const (
	Product                 = "drivecloud-v2"
	Channel                 = "stable"
	MaxEnvelopeBytes        = 96 << 10
	MaxManifestBytes        = 48 << 10
	MaxArtifactBytes int64  = 256 << 20
	MaxSequence      uint64 = 1<<53 - 1
	maxValidity             = 7 * 24 * time.Hour
	clockSkew               = 5 * time.Minute
)

var (
	ErrPolicy    = errors.New("update_policy_invalid")
	ErrSignature = errors.New("update_signature_invalid")
	ErrMetadata  = errors.New("update_metadata_invalid")
	ErrExpired   = errors.New("update_metadata_expired")
	ErrReplay    = errors.New("update_replay_blocked")
	ErrPlatform  = errors.New("update_platform_unsupported")
	ErrArtifact  = errors.New("update_artifact_invalid")
	ErrState     = errors.New("update_state_invalid")
	ErrBusy      = errors.New("update_check_busy")
	ErrNetwork   = errors.New("update_check_network")
	ErrClock     = errors.New("update_clock_invalid")
	ErrDisabled  = errors.New("update_apply_disabled")
)

type Policy struct {
	Repository           string `json:"repository"`
	Channel              string `json:"channel"`
	PublicKey            string `json:"public_key"`
	InstalledSequence    uint64 `json:"installed_sequence"`
	InstalledManifestSHA string `json:"installed_manifest_sha256"`
	InstalledVersion     string `json:"installed_version"`
	InstalledCommit      string `json:"installed_commit"`
	InstalledSchema      uint64 `json:"installed_schema"`
	Architecture         string `json:"architecture"`
	UIOrigin             string `json:"ui_origin"`
	StateDir             string `json:"state_dir"`
}

type Artifact struct {
	OS     string `json:"os"`
	Arch   string `json:"arch"`
	Name   string `json:"name"`
	Bytes  int64  `json:"bytes"`
	SHA256 string `json:"sha256"`
}
type Manifest struct {
	Product            string     `json:"product"`
	Repository         string     `json:"repository"`
	Channel            string     `json:"channel"`
	Sequence           uint64     `json:"sequence"`
	ReleaseID          string     `json:"release_id"`
	Version            string     `json:"version"`
	Commit             string     `json:"commit"`
	IssuedUnix         int64      `json:"issued_unix"`
	ExpiresUnix        int64      `json:"expires_unix"`
	MinimumSequence    uint64     `json:"minimum_sequence"`
	FromSchema         uint64     `json:"from_schema"`
	ToSchema           uint64     `json:"to_schema"`
	MigrationSHA       string     `json:"migration_sha256"`
	BackwardCompatible bool       `json:"backward_compatible"`
	Artifacts          []Artifact `json:"artifacts"`
	Notes              []string   `json:"notes"`
}
type Envelope struct {
	ManifestB64  string `json:"manifest_b64"`
	SignatureB64 string `json:"signature_b64"`
}

var repoRE = regexp.MustCompile("^[a-z0-9][a-z0-9-]{0,38}/[a-z0-9][a-z0-9_.-]{0,99}$")
var versionRE = regexp.MustCompile("^2[.](0|[1-9][0-9]{0,5})[.](0|[1-9][0-9]{0,5})$")
var hashRE = regexp.MustCompile("^[a-f0-9]{64}$")
var commitRE = regexp.MustCompile("^[a-f0-9]{40}$")

func hashText(s string) bool      { return hashRE.MatchString(s) && s != strings.Repeat("0", 64) }
func commitText(s string) bool    { return commitRE.MatchString(s) && s != strings.Repeat("0", 40) }
func archValid(a string) bool     { return a == "arm64" || a == "amd64" }
func sequenceValid(n uint64) bool { return n >= 1 && n <= MaxSequence }
func repoValid(s string) bool {
	return repoRE.MatchString(s) && !strings.Contains(s, "..") && !strings.HasSuffix(s, ".") && !strings.HasSuffix(s, ".git")
}
func validVersion(s string) bool { return versionRE.MatchString(s) }
func versionNumbers(s string) [3]int {
	var v [3]int
	for i, a := range strings.Split(s, ".") {
		if i >= 3 {
			break
		}
		v[i], _ = strconv.Atoi(a)
	}
	return v
}
func versionCmp(a, b string) int {
	aa, bb := versionNumbers(a), versionNumbers(b)
	for i := 0; i < 3; i++ {
		if aa[i] < bb[i] {
			return -1
		}
		if aa[i] > bb[i] {
			return 1
		}
	}
	return 0
}
func validOrigin(raw string) bool {
	u, e := url.Parse(raw)
	if e != nil || u.Scheme != "https" || u.Host == "" || u.Hostname() == "" || u.User != nil || u.Path != "" || u.RawQuery != "" || u.Fragment != "" || u.Opaque != "" || strings.Contains(raw, "#") || u.ForceQuery {
		return false
	}
	return u.String() == raw
}

func (p Policy) Validate() error {
	key, e := base64.StdEncoding.Strict().DecodeString(p.PublicKey)
	if p.Channel != Channel || !repoValid(p.Repository) || e != nil || len(key) != ed25519.PublicKeySize || base64.StdEncoding.EncodeToString(key) != p.PublicKey || bytes.Equal(key, make([]byte, ed25519.PublicKeySize)) ||
		!sequenceValid(p.InstalledSequence) || !hashText(p.InstalledManifestSHA) || !validVersion(p.InstalledVersion) || !commitText(p.InstalledCommit) ||
		!sequenceValid(p.InstalledSchema) || !archValid(p.Architecture) || !validOrigin(p.UIOrigin) || !filepath.IsAbs(p.StateDir) || filepath.Dir(filepath.Clean(p.StateDir)) == filepath.Clean(p.StateDir) {
		return ErrPolicy
	}
	return nil
}

// A policy may be updated after a successful separately installed release.
// Ledger identity intentionally binds the immutable repository/channel/key/arch,
// not mutable installed sequence, so the previous high-water mark survives.
func (p Policy) ID() string {
	b, _ := json.Marshal([4]string{p.Repository, p.Channel, p.PublicKey, p.Architecture})
	return digest(b)
}
func SigningMessage(b []byte) []byte {
	return append([]byte("DriveCloud-V2-update-manifest-v1\x00"), b...)
}
func digest(b []byte) string { s := sha256.Sum256(b); return hex.EncodeToString(s[:]) }

func CanonicalDecode(data []byte, v any) error {
	// Exact compact encoding from Go's fixed structs. It rules out duplicate
	// members, unknown fields, alternate JSON spellings, trailing data and
	// decoder discrepancies. The publisher signs these precise bytes.
	d := json.NewDecoder(bytes.NewReader(data))
	d.DisallowUnknownFields()
	if e := d.Decode(v); e != nil {
		return ErrMetadata
	}
	exact, e := json.Marshal(v)
	if e != nil || !bytes.Equal(data, exact) {
		return ErrMetadata
	}
	return nil
}

// Policy is local operator configuration, not a signed network object. Accept
// readable indented JSON, but unknown/duplicate names and trailing data fail.
func DecodePolicy(data []byte) (Policy, error) {
	var p Policy
	if len(data) == 0 || len(data) > 16384 {
		return p, ErrPolicy
	}
	compact := new(bytes.Buffer)
	if e := json.Compact(compact, data); e != nil {
		return p, ErrPolicy
	}
	// Require the canonical field order to also reject duplicate keys.
	if e := CanonicalDecode(compact.Bytes(), &p); e != nil {
		return p, ErrPolicy
	}
	if e := p.Validate(); e != nil {
		return p, e
	}
	return p, nil
}

func (p Policy) FeedURL() string {
	// Repository must already be validated from trusted local policy. Channel
	// branch and endpoint path are fixed; no browser URL, query or token.
	return "https://raw.githubusercontent.com/" + p.Repository + "/refs/heads/drivecloud-v2-stable/update-envelope.json"
}

type Verified struct {
	manifest Manifest
	artifact Artifact
	hash     string
	envelope []byte
	verified bool
	policyID string
}

func (v Verified) Manifest() Manifest {
	m := v.manifest
	m.Artifacts = append([]Artifact(nil), m.Artifacts...)
	m.Notes = append([]string(nil), m.Notes...)
	return m
}
func (v Verified) Artifact() Artifact { return v.artifact }
func (v Verified) Hash() string       { return v.hash }
func (v Verified) Envelope() []byte   { return append([]byte(nil), v.envelope...) }
func (v Verified) Compatible(p Policy) bool {
	return v.verified && v.policyID == p.ID() && p.Validate() == nil && p.InstalledSequence >= v.manifest.MinimumSequence && p.InstalledSchema == v.manifest.FromSchema
}

type Floor struct {
	Sequence uint64
	Hash     string
	Version  string
}

func textValid(s string) bool {
	if !utf8.ValidString(s) || len(s) > 512 {
		return false
	}
	for _, r := range s {
		if unicode.IsControl(r) || unicode.Is(unicode.Cf, r) {
			return false
		}
	}
	return true
}

func ValidateManifest(m Manifest, p Policy, now time.Time) (Artifact, error) {
	var picked Artifact
	if m.Product != Product || m.Repository != p.Repository || m.Channel != Channel ||
		!sequenceValid(m.Sequence) || !validVersion(m.Version) || !commitText(m.Commit) ||
		m.ReleaseID != fmt.Sprintf("drivecloud-v2-%d-%s", m.Sequence, m.Version) ||
		!sequenceValid(m.MinimumSequence) || m.MinimumSequence > m.Sequence ||
		!sequenceValid(m.FromSchema) || !sequenceValid(m.ToSchema) || m.ToSchema < m.FromSchema ||
		len(m.Artifacts) < 1 || len(m.Artifacts) > 2 || len(m.Notes) > 12 {
		return picked, ErrMetadata
	}
	if m.FromSchema == m.ToSchema {
		if m.MigrationSHA != "" {
			return picked, ErrMetadata
		}
	} else if !hashText(m.MigrationSHA) {
		return picked, ErrMetadata
	}
	if m.IssuedUnix < 1 || m.ExpiresUnix <= m.IssuedUnix || m.ExpiresUnix-m.IssuedUnix > int64(maxValidity.Seconds()) || m.IssuedUnix > now.Add(clockSkew).Unix() {
		return picked, ErrMetadata
	}
	if m.ExpiresUnix <= now.Unix() {
		return picked, ErrExpired
	}
	for _, note := range m.Notes {
		if !textValid(note) {
			return picked, ErrMetadata
		}
	}
	seen := map[string]bool{}
	for _, a := range m.Artifacts {
		if a.OS != "linux" || !archValid(a.Arch) || seen[a.Arch] ||
			a.Name != "drivecloud-v2-linux-"+a.Arch || a.Bytes < 64 || a.Bytes > MaxArtifactBytes || !hashText(a.SHA256) {
			return picked, ErrMetadata
		}
		seen[a.Arch] = true
		if a.Arch == p.Architecture {
			picked = a
		}
	}
	if picked.Arch == "" {
		return picked, ErrPlatform
	}
	if m.Sequence < p.InstalledSequence {
		return picked, ErrReplay
	}
	if m.Sequence == p.InstalledSequence {
		if m.Version != p.InstalledVersion || m.Commit != p.InstalledCommit {
			return picked, ErrReplay
		}
	} else if versionCmp(m.Version, p.InstalledVersion) <= 0 {
		return picked, ErrReplay
	}
	return picked, nil
}

// Verify a signed envelope with an installed floor and durable highest
// observation. The same sequence is idempotent ONLY for the exact manifest
// hash (no same-sequence artifact replacement or metadata equivocation).
func VerifyEnvelope(raw []byte, p Policy, floor Floor, now time.Time) (Verified, error) {
	if e := p.Validate(); e != nil {
		return Verified{}, e
	}
	if len(raw) == 0 || len(raw) > MaxEnvelopeBytes {
		return Verified{}, ErrMetadata
	}
	var env Envelope
	if e := CanonicalDecode(raw, &env); e != nil {
		return Verified{}, e
	}
	b, e := base64.StdEncoding.Strict().DecodeString(env.ManifestB64)
	if e != nil || len(b) == 0 || len(b) > MaxManifestBytes || base64.StdEncoding.EncodeToString(b) != env.ManifestB64 {
		return Verified{}, ErrMetadata
	}
	sig, e := base64.StdEncoding.Strict().DecodeString(env.SignatureB64)
	if e != nil || len(sig) != ed25519.SignatureSize || base64.StdEncoding.EncodeToString(sig) != env.SignatureB64 {
		return Verified{}, ErrSignature
	}
	key, _ := base64.StdEncoding.Strict().DecodeString(p.PublicKey)
	if !ed25519.Verify(ed25519.PublicKey(key), SigningMessage(b), sig) {
		return Verified{}, ErrSignature
	}
	var m Manifest
	if e = CanonicalDecode(b, &m); e != nil {
		return Verified{}, e
	}
	picked, e := ValidateManifest(m, p, now)
	if e != nil {
		return Verified{}, e
	}
	h := digest(b)
	if !sequenceValid(floor.Sequence) || floor.Sequence < p.InstalledSequence || !hashText(floor.Hash) || !validVersion(floor.Version) || versionCmp(floor.Version, p.InstalledVersion) < 0 || floor.Sequence == p.InstalledSequence && (floor.Version != p.InstalledVersion || floor.Hash != p.InstalledManifestSHA) {
		return Verified{}, ErrState
	}
	if m.Sequence < floor.Sequence || m.Sequence == floor.Sequence && h != floor.Hash || m.Sequence == p.InstalledSequence && h != p.InstalledManifestSHA || m.Sequence > floor.Sequence && versionCmp(m.Version, floor.Version) <= 0 || m.Sequence == floor.Sequence && m.Version != floor.Version {
		return Verified{}, ErrReplay
	}
	return Verified{manifest: m, artifact: picked, hash: h, envelope: append([]byte(nil), raw...), verified: true, policyID: p.ID()}, nil
}

func PublicCode(e error) string {
	for _, known := range []error{ErrPolicy, ErrSignature, ErrMetadata, ErrExpired, ErrReplay, ErrPlatform, ErrArtifact, ErrState, ErrBusy, ErrNetwork, ErrClock, ErrDisabled} {
		if errors.Is(e, known) {
			return known.Error()
		}
	}
	return "update_check_failed"
}
