package updater

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"
)

// The state is deliberately separate from the app database. Provision a
// private directory and initial ledger offline only after the initial V1→V2
// migration. This check core never creates a new trust baseline on its own.
type Ledger struct {
	Format          uint64 `json:"format"`
	PolicyID        string `json:"policy_id"`
	HighestSequence uint64 `json:"highest_sequence"`
	HighestVersion  string `json:"highest_version"`
	ManifestSHA     string `json:"manifest_sha256"`
	ObservedUnix    int64  `json:"observed_unix"`
	Envelope        []byte `json:"envelope"`
}
type Status struct {
	Enabled           bool       `json:"enabled"`
	ApplyEnabled      bool       `json:"apply_enabled"`
	State             string     `json:"state"`
	Reason            string     `json:"reason"`
	CurrentVersion    string     `json:"current_version"`
	InstalledVersion  string     `json:"installed_version"`
	InstalledSequence uint64     `json:"installed_sequence"`
	InstalledSchema   uint64     `json:"installed_schema"`
	Channel           string     `json:"channel"`
	Architecture      string     `json:"architecture"`
	CheckedUnix       int64      `json:"checked_unix"`
	HighestSequence   uint64     `json:"highest_sequence"`
	Candidate         *Candidate `json:"candidate"`
}
type Candidate struct {
	Version            string   `json:"version"`
	Sequence           uint64   `json:"sequence"`
	ReleaseID          string   `json:"release_id"`
	Commit             string   `json:"commit"`
	ExpiresUnix        int64    `json:"expires_unix"`
	ManifestSHA        string   `json:"manifest_sha256"`
	ArtifactSHA        string   `json:"artifact_sha256"`
	ArtifactBytes      int64    `json:"artifact_bytes"`
	FromSchema         uint64   `json:"from_schema"`
	ToSchema           uint64   `json:"to_schema"`
	MigrationRequired  bool     `json:"migration_required"`
	BackwardCompatible bool     `json:"backward_compatible"`
	Compatible         bool     `json:"compatible"`
	Notes              []string `json:"notes"`
}

func DisabledStatus(current, reason string) Status {
	return Status{CurrentVersion: current, State: "disabled", Reason: reason, Channel: Channel, ApplyEnabled: false}
}
func baseStatus(p Policy, current string, l Ledger) Status {
	return Status{Enabled: true, ApplyEnabled: false, State: "not_checked", CurrentVersion: current,
		InstalledVersion: p.InstalledVersion, InstalledSequence: p.InstalledSequence, InstalledSchema: p.InstalledSchema,
		Channel: Channel, Architecture: p.Architecture, CheckedUnix: l.ObservedUnix, HighestSequence: l.HighestSequence}
}
func withCandidate(s Status, p Policy, v Verified) Status {
	m, a := v.manifest, v.artifact
	s.Candidate = &Candidate{Version: m.Version, Sequence: m.Sequence, ReleaseID: m.ReleaseID, Commit: m.Commit,
		ExpiresUnix: m.ExpiresUnix, ManifestSHA: v.hash, ArtifactSHA: a.SHA256, ArtifactBytes: a.Bytes,
		FromSchema: m.FromSchema, ToSchema: m.ToSchema, MigrationRequired: m.ToSchema != m.FromSchema,
		BackwardCompatible: m.BackwardCompatible, Compatible: v.Compatible(p), Notes: append([]string{}, m.Notes...)}
	if m.Sequence == p.InstalledSequence {
		s.State = "up_to_date"
	} else if v.Compatible(p) {
		s.State = "available"
	} else {
		s.State = "incompatible"
		s.Reason = "update_schema_or_release_incompatible"
	}
	return s
}

func equalPath(a, b string) bool {
	a, b = filepath.Clean(a), filepath.Clean(b)
	if runtime.GOOS == "windows" {
		return strings.EqualFold(a, b)
	}
	return a == b
}
func plainPath(path string, dir bool) error {
	if !filepath.IsAbs(path) {
		return ErrState
	}
	path = filepath.Clean(path)
	info, e := os.Lstat(path)
	if e != nil || info.Mode()&os.ModeSymlink != 0 || reparse(info) || (dir && !info.IsDir()) || (!dir && !info.Mode().IsRegular()) {
		return ErrState
	}
	current := filepath.Dir(path)
	if dir {
		current = path
	}
	for {
		st, e := os.Lstat(current)
		if e != nil || !st.IsDir() || reparse(st) || st.Mode()&os.ModeSymlink != 0 {
			return ErrState
		}
		p := filepath.Dir(current)
		if equalPath(p, current) {
			break
		}
		current = p
	}
	resolved, e := filepath.EvalSymlinks(path)
	if e != nil || !equalPath(resolved, path) {
		return ErrState
	}
	return nil
}
func readBounded(path string, limit int64) ([]byte, error) {
	if e := plainPath(path, false); e != nil {
		return nil, e
	}
	info, e := os.Lstat(path)
	if e != nil || info.Size() < 1 || info.Size() > limit {
		return nil, ErrState
	}
	f, e := os.Open(path)
	if e != nil {
		return nil, ErrState
	}
	defer f.Close()
	opened, e := f.Stat()
	if e != nil || !os.SameFile(info, opened) {
		return nil, ErrState
	}
	b, e := io.ReadAll(io.LimitReader(f, limit+1))
	if e != nil || int64(len(b)) > limit || int64(len(b)) != opened.Size() {
		return nil, ErrState
	}
	return b, nil
}
func ReadSimulationPolicy(path string) (Policy, error) {
	b, e := readBounded(path, 16384)
	if e != nil {
		return Policy{}, ErrPolicy
	}
	return DecodePolicy(b)
}

// Actual network checks require the Linux installation's separately
// provisioned root-owned trust policy. Offline Windows synthetic tests use
// ReadSimulationPolicy only; never enable network/check on an unverified OS.
func LoadTrustedPolicy(path string) (Policy, error) {
	if path == "" || runtime.GOOS != "linux" || !trustedPolicyPath(path) {
		return Policy{}, ErrPolicy
	}
	p, e := ReadSimulationPolicy(path)
	if e != nil {
		return p, e
	}
	if runtime.GOARCH != p.Architecture {
		return Policy{}, ErrPlatform
	}
	return p, nil
}

func ledgerPath(p Policy) string { return filepath.Join(p.StateDir, "ledger.json") }
func checkLedgerDir(p Policy) error {
	if e := plainPath(p.StateDir, true); e != nil {
		return e
	}
	st, e := os.Lstat(p.StateDir)
	if e != nil || !privateStateDir(st) || !trustedStateAncestors(p.StateDir) {
		return ErrState
	}
	return nil
}

// Floor never falls below installed policy. Existing cached envelopes remain
// verifiable at the time they were observed even when now expired; expiry
// prevents suggesting a current update, NOT retention of the anti-replay floor.
func LoadLedger(p Policy, now time.Time) (Ledger, error) {
	var l Ledger
	if e := p.Validate(); e != nil {
		return l, e
	}
	if e := checkLedgerDir(p); e != nil {
		return l, e
	}
	path := ledgerPath(p)
	if st, e := os.Lstat(path); e != nil || !privateStateFile(st) {
		return l, ErrState
	}
	b, e := readBounded(path, 2*MaxEnvelopeBytes)
	if e != nil {
		return l, e
	}
	if e = CanonicalDecode(b, &l); e != nil {
		return l, ErrState
	}
	if l.Format != 1 || l.PolicyID != p.ID() || !sequenceValid(l.HighestSequence) || l.HighestSequence < p.InstalledSequence ||
		!hashText(l.ManifestSHA) || !validVersion(l.HighestVersion) || versionCmp(l.HighestVersion, p.InstalledVersion) < 0 || l.ObservedUnix < 0 || l.HighestSequence == p.InstalledSequence && l.ManifestSHA != p.InstalledManifestSHA {
		return l, ErrState
	}
	if l.ObservedUnix > now.Add(clockSkew).Unix() {
		return l, ErrClock
	}
	if len(l.Envelope) == 0 {
		if l.HighestSequence != p.InstalledSequence || l.ManifestSHA != p.InstalledManifestSHA || l.HighestVersion != p.InstalledVersion || l.ObservedUnix != 0 {
			return l, ErrState
		}
	} else {
		if l.ObservedUnix == 0 {
			return l, ErrState
		}
		v, e := VerifyEnvelope(l.Envelope, p, Floor{l.HighestSequence, l.ManifestSHA, l.HighestVersion}, time.Unix(l.ObservedUnix, 0))
		if e != nil || v.Hash() != l.ManifestSHA || v.manifest.Sequence != l.HighestSequence {
			return l, ErrState
		}
	}
	return l, nil
}

func ReadStatus(p Policy, current string, now time.Time) (Status, error) {
	l, e := LoadLedger(p, now)
	if e != nil {
		return DisabledStatus(current, PublicCode(e)), e
	}
	s := baseStatus(p, current, l)
	if len(l.Envelope) == 0 {
		return s, nil
	}
	if now.Unix() < l.ObservedUnix {
		now = time.Unix(l.ObservedUnix, 0)
	}
	v, e := VerifyEnvelope(l.Envelope, p, Floor{l.HighestSequence, l.ManifestSHA, l.HighestVersion}, now)
	if errors.Is(e, ErrExpired) {
		s.State = "expired"
		s.Reason = ErrExpired.Error()
		return s, nil
	}
	if e != nil {
		return DisabledStatus(current, PublicCode(e)), e
	}
	return withCandidate(s, p, v), nil
}

func obtainCheckLock(p Policy) (func(), error) {
	if e := checkLedgerDir(p); e != nil {
		return nil, e
	}
	path := filepath.Join(p.StateDir, "check.lock")
	f, e := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if errors.Is(e, os.ErrExist) {
		return nil, ErrBusy
	}
	if e != nil {
		return nil, ErrState
	}
	identity, e := f.Stat()
	_ = f.Close()
	if e != nil {
		return nil, ErrState
	}
	// Stale lock after crash is intentionally blocking; don't steal one based on
	// PID/time. Manual review by the future supervisor is required.
	return func() {
		if actual, e := os.Lstat(path); e == nil && actual.Mode().IsRegular() && !reparse(actual) && os.SameFile(actual, identity) {
			_ = os.Remove(path)
		}
	}, nil
}

func writeLedger(p Policy, l Ledger) error {
	if e := checkLedgerDir(p); e != nil {
		return e
	}
	target := ledgerPath(p)
	if info, e := os.Lstat(target); e != nil || !info.Mode().IsRegular() || reparse(info) || !privateStateFile(info) {
		return ErrState
	}
	raw, e := json.Marshal(l)
	if e != nil {
		return ErrState
	}
	f, e := os.CreateTemp(p.StateDir, ".ledger-*")
	if e != nil {
		return ErrState
	}
	name := f.Name()
	defer os.Remove(name)
	defer f.Close()
	if n, e := f.Write(raw); e != nil || n != len(raw) {
		return ErrState
	}
	if e = f.Sync(); e != nil {
		return ErrState
	}
	if e = f.Close(); e != nil {
		return ErrState
	}
	if e = os.Rename(name, target); e != nil {
		return ErrState
	}
	// Unix rename + directory fsync is the intended durable implementation;
	// Windows is isolated fixture-only and never a production trusted checker.
	if runtime.GOOS != "windows" {
		d, e := os.Open(p.StateDir)
		if e != nil {
			return ErrState
		}
		defer d.Close()
		if e = d.Sync(); e != nil {
			return ErrState
		}
	}
	return nil
}

// Fetch only after taking the exclusive ledger lock; invalid/replayed metadata
// leaves the floor untouched. A successful check stores only signed metadata/
// sequence/check time, never a binary or user content.
func Check(ctx context.Context, p Policy, current string, now time.Time, fetch FetchFunc) (Status, error) {
	if fetch == nil {
		return DisabledStatus(current, ErrNetwork.Error()), ErrNetwork
	}
	if e := p.Validate(); e != nil {
		return DisabledStatus(current, ErrPolicy.Error()), e
	}
	release, e := obtainCheckLock(p)
	if e != nil {
		return DisabledStatus(current, PublicCode(e)), e
	}
	defer release()
	l, e := LoadLedger(p, now)
	if e != nil {
		return DisabledStatus(current, PublicCode(e)), e
	}
	started := time.Now()
	raw, e := fetch(ctx, p)
	if e != nil {
		return DisabledStatus(current, PublicCode(e)), e
	}
	if ctx.Err() != nil {
		return DisabledStatus(current, ErrNetwork.Error()), ErrNetwork
	}
	now = now.Add(time.Since(started))
	if now.Unix() < l.ObservedUnix {
		now = time.Unix(l.ObservedUnix, 0)
	}
	v, e := VerifyEnvelope(raw, p, Floor{l.HighestSequence, l.ManifestSHA, l.HighestVersion}, now)
	if e != nil {
		return DisabledStatus(current, PublicCode(e)), e
	}
	l.HighestSequence = v.manifest.Sequence
	l.HighestVersion = v.manifest.Version
	l.ManifestSHA = v.Hash()
	l.Envelope = v.Envelope()
	if now.Unix() > l.ObservedUnix {
		l.ObservedUnix = now.Unix()
	}
	if e = writeLedger(p, l); e != nil {
		return DisabledStatus(current, PublicCode(e)), e
	}
	return withCandidate(baseStatus(p, current, l), p, v), nil
}
