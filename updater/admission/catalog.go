// Package admission is the independent host control boundary. It accepts no
// browser URL, tag, path, schema override, installed identity, or runner command.
package admission

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"slices"
	"sync"
	up "telecloud/updater"
	tx "telecloud/updater/transaction"
	"time"
)

type Release struct {
	Identity    tx.Identity
	Notes       []string
	Expires     int64
	DisplayOnly bool
}
type catalog interface {
	Latest(context.Context, tx.Identity, bool) (*Release, error)
	FetchSelected(context.Context, tx.Identity, tx.Identity, io.Writer) error
}
type verifiedCatalog struct {
	base up.Policy
	mu   sync.Mutex
}

func (c *verifiedCatalog) read(ctx context.Context, old tx.Identity, fresh bool) (up.Policy, up.Verified, *Release, error) {
	if !old.Valid() {
		return up.Policy{}, up.Verified{}, nil, up.ErrPolicy
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	p := c.base
	p.InstalledSequence = old.Sequence
	p.InstalledManifestSHA = old.ManifestSHA256
	p.InstalledVersion = old.Version
	p.InstalledCommit = old.Commit
	p.InstalledSchema = old.Schema
	if fresh {
		if _, e := up.Check(ctx, p, p.InstalledVersion, time.Now(), up.FetchOfficial); e != nil {
			return p, up.Verified{}, nil, e
		}
	}
	now := time.Now()
	l, e := up.LoadLedger(p, now)
	if e != nil {
		return p, up.Verified{}, nil, e
	}
	if len(l.Envelope) == 0 {
		return p, up.Verified{}, nil, nil
	}
	if now.Unix() < l.ObservedUnix {
		return p, up.Verified{}, nil, up.ErrClock
	}
	v, e := up.VerifyEnvelope(l.Envelope, p, up.Floor{Sequence: l.HighestSequence, Hash: l.ManifestSHA, Version: l.HighestVersion}, now)
	if !fresh && errors.Is(e, up.ErrExpired) {
		return p, up.Verified{}, nil, nil
	}
	if e != nil {
		return p, up.Verified{}, nil, e
	}
	r, e := releaseForVerified(p, old, v)
	return p, v, r, e
}

// Accepts only the Verified result of the exact existing signature/floor path.
func releaseForVerified(p up.Policy, old tx.Identity, v up.Verified) (*Release, error) {
	m, a := v.Manifest(), v.Artifact()
	if m.Sequence == old.Sequence {
		return nil, nil
	}
	if m.ToSchema != old.Schema || m.FromSchema != old.Schema || m.MigrationSHA != "" || m.Sequence < old.Sequence {
		return nil, up.ErrMetadata
	}
	i := tx.Identity{Sequence: m.Sequence, Version: m.Version, Commit: m.Commit, Schema: m.ToSchema, ManifestSHA256: v.Hash(), ArtifactSHA256: a.SHA256, ArtifactBytes: a.Bytes}
	if !i.Valid() {
		return nil, up.ErrMetadata
	}
	if (m.Repository == "anonyloveme/drivecloudv2" && m.Channel == up.Channel && m.Sequence == 7 && m.Version == "2.0.7") || slices.Contains(m.Notes, hostOnly207Note) {
		if v.Compatible(p) || !verifiedHostOnly207(p, old, m, a) {
			return nil, up.ErrMetadata
		}
		return &Release{Identity: i, Notes: m.Notes, Expires: m.ExpiresUnix, DisplayOnly: true}, nil
	}
	if !v.Compatible(p) {
		return nil, up.ErrMetadata
	}
	return &Release{Identity: i, Notes: m.Notes, Expires: m.ExpiresUnix}, nil
}

func (c *verifiedCatalog) Latest(ctx context.Context, old tx.Identity, fresh bool) (*Release, error) {
	_, _, r, e := c.read(ctx, old, fresh)
	return r, e
}

type countWriter struct {
	dst io.Writer
	n   int64
}

func (c *countWriter) Write(p []byte) (int, error) {
	n, e := c.dst.Write(p)
	c.n += int64(n)
	return n, e
}
func (c *verifiedCatalog) FetchSelected(ctx context.Context, old, next tx.Identity, dst io.Writer) error {
	if dst == nil {
		return up.ErrArtifact
	}
	p, v, r, e := c.read(ctx, old, true)
	if e != nil {
		return e
	}
	if r == nil || r.DisplayOnly || r.Identity != next {
		return up.ErrArtifact
	}
	h := sha256.New()
	out := &countWriter{dst: io.MultiWriter(h, dst)}
	if up.FetchVerifiedReleaseAsset(ctx, p, v, out) != nil || out.n != next.ArtifactBytes || hex.EncodeToString(h.Sum(nil)) != next.ArtifactSHA256 || ctx.Err() != nil {
		return up.ErrArtifact
	}
	return nil
}

// Only this explicitly signed host-only maintenance release may be displayed
// to the known installed 2.0.2 runtime despite its minimum-sequence constraint.
// Called solely AFTER VerifyEnvelope and exact ledger/floor/target checks;
// the signed note is a product-specific declaration, not an Apply capability.
// No other incompatible, malformed, wrong-policy or replayed release is shown.
const hostOnly207Note = "Host-only compatibility release; not applicable to installed DriveCloud 2.0.2 runtime."

func verifiedHostOnly207(p up.Policy, old tx.Identity, m up.Manifest, a up.Artifact) bool {
	return p.Repository == "anonyloveme/drivecloudv2" && p.Channel == up.Channel && p.Architecture == "arm64" &&
		old == (tx.Identity{Sequence: 2, Version: "2.0.2", Commit: "4232205aae5bf3aaf20cf17d32fc00cfcc848fa1", Schema: 1, ManifestSHA256: "8210b8ec47134d32e7becf1e223673cb05b9330ff5fcb56164783dab5e997902", ArtifactSHA256: "b4f235a82d08f0f2219f8849623e6f8c861f644f304e0ceee403abd86f0901d8", ArtifactBytes: 96801128}) &&
		p.InstalledSequence == old.Sequence && p.InstalledVersion == old.Version && p.InstalledCommit == old.Commit && p.InstalledSchema == old.Schema && p.InstalledManifestSHA == old.ManifestSHA256 &&
		m.Product == up.Product && m.Repository == p.Repository && m.Channel == p.Channel && m.Sequence == 7 && m.Version == "2.0.7" && m.ReleaseID == "drivecloud-v2-7-2.0.7" &&
		m.MinimumSequence == 6 && m.FromSchema == old.Schema && m.ToSchema == old.Schema && m.BackwardCompatible && m.MigrationSHA == "" &&
		len(m.Artifacts) == 1 && m.Artifacts[0] == a && a.OS == "linux" && a.Arch == "arm64" && a.Name == "drivecloud-v2-linux-arm64" &&
		m.Commit != old.Commit && a.SHA256 != old.ArtifactSHA256 && slices.Contains(m.Notes, hostOnly207Note)
}
