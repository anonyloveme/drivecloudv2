//go:build linux

package lifecycle

import (
	"context"
	"strings"
	up "telecloud/updater"
	hc "telecloud/updater/hostclient"
	tx "telecloud/updater/transaction"
	"time"
)

// One canonical signed note preserves compatibility with existing, strict
// manifest decoders; no change to signed bytes/envelope grammar. Ordinary
// compatible versions carry these unchanged privilege and backup ABI digests.
// Unknown/absent/duplicated claim denies before maintenance, not silent default.
const compatPrefix = "drivecloud-profile-v1:"

func profileClaim(notes []string) (priv, abi string, ok bool) {
	count := 0
	for _, q := range notes {
		if !strings.HasPrefix(strings.ToLower(strings.TrimSpace(q)), "drivecloud-profile-") {
			continue
		}
		count++
		a := strings.Split(q, ":")
		if len(a) != 3 || a[0]+":" != compatPrefix || !hexN(a[1], 64) || !hexN(a[2], 64) {
			return "", "", false
		}
		priv, abi = a[1], a[2]
	}
	return priv, abi, count == 1
}
func installPolicy(p up.Policy, old tx.Identity) up.Policy {
	p.InstalledCommit = old.Commit
	p.InstalledManifestSHA = old.ManifestSHA256
	p.InstalledSchema = old.Schema
	p.InstalledSequence = old.Sequence
	p.InstalledVersion = old.Version
	return p
}
func verifiedTarget(pol up.Policy, old, n tx.Identity, raw []byte, now time.Time) (up.Verified, error) {
	var bad up.Verified
	if !old.Valid() || !n.Valid() || old.Sequence >= n.Sequence || old.Schema != n.Schema || len(raw) < 1 || len(raw) > 32768 {
		return bad, errProof
	}
	p := installPolicy(pol, old)
	v, e := up.VerifyEnvelope(raw, p, up.Floor{Sequence: n.Sequence, Version: n.Version, Hash: n.ManifestSHA256}, now)
	if e != nil || !v.Compatible(p) {
		return bad, errProof
	}
	m, a := v.Manifest(), v.Artifact()
	want := tx.Identity{Sequence: m.Sequence, Version: m.Version, Commit: m.Commit, Schema: m.ToSchema, ManifestSHA256: v.Hash(), ArtifactSHA256: a.SHA256, ArtifactBytes: a.Bytes}
	if want != n || m.FromSchema != old.Schema || m.MigrationSHA != "" || !m.BackwardCompatible {
		return bad, errProof
	}
	return v, nil
}
func selected(pol up.Policy, old, n tx.Identity, now time.Time) (up.Verified, []byte, error) {
	p := installPolicy(pol, old)
	l, e := up.LoadLedger(p, now)
	if e != nil || l.HighestSequence != n.Sequence || l.HighestVersion != n.Version || l.ManifestSHA != n.ManifestSHA256 || l.ObservedUnix <= 0 || l.ObservedUnix > now.Unix() {
		return up.Verified{}, nil, errProof
	}
	v, e := verifiedTarget(p, old, n, l.Envelope, now)
	if e != nil {
		return up.Verified{}, nil, e
	}
	return v, l.Envelope, nil
}
func (m *Manager) PreserveRelease(c context.Context, x hc.RuntimeIntent) error {
	if c.Err() != nil || !m.Policy.unchanged() {
		return errProof
	}
	p, e := up.LoadTrustedPolicy(etc + "/policy.json")
	if e != nil {
		return e
	}
	now := time.Now()
	v, env, e := selected(p, x.Old.Identity, x.Next, now)
	if e != nil {
		return e
	}
	_, _, ok := profileClaim(v.Manifest().Notes)
	if !ok {
		return errProof
	}
	cap, sel, e := m.profileSource(c, x.Old.Identity, x.Next)
	if e != nil {
		return e
	}
	if e = hc.SaveProfileHistory(hc.ProfileHistory{Format: 1, Job: x.Job, Next: x.Next, PoolID: sel.PoolID, PoolSHA: sel.PoolSHA, ScopeSHA: cap.ScopeSealSHA, PrivilegesSHA: sel.PrivilegesSHA, ABISHA: sel.BackupABISHA}); e != nil {
		return e
	}
	return hc.StoreSignedArchive(hc.SignedArchive{Format: 1, Job: x.Job, Old: x.Old.Identity, Next: x.Next, Observed: now.Unix(), Envelope: env})
}
