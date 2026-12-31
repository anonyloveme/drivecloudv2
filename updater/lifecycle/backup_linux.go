//go:build linux

package lifecycle

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"os"
	"telecloud/hostbackup"
	up "telecloud/updater"
	"telecloud/updater/backuparm"
	hc "telecloud/updater/hostclient"
	tx "telecloud/updater/transaction"
	"time"
)

type approvedCapability struct {
	Format                                                     int
	Repository, Channel, SignerSHA                             string
	FirstB                                                     tx.Identity
	PoolID, PoolSHA, ScopeSealSHA, PrivilegesSHA, BackupABISHA string
	ProvisionSHA                                               string
}
type approvedProbe struct {
	Format          int
	Job             string
	Target          tx.Identity
	CID, Process    string
	Review          hc.ExplicitBackupReview
	EvidenceSHA     string
	Issued, Expires int64
}

func trustKey(k string) string {
	b, e := base64.StdEncoding.Strict().DecodeString(k)
	if e != nil || len(b) != 32 {
		return ""
	}
	h := sha256.Sum256(b)
	return hex.EncodeToString(h[:])
}
func firstBackupVersion(base, first tx.Identity) bool {
	return base.Sequence == 1 && base.Version == "2.0.0" && first.Sequence == 2 && first.Version == "2.0.1" || base.Sequence == 2 && base.Version == "2.0.2" && first.Sequence == 3 && first.Version == "2.0.3"
}
func capSelection(base, old, n tx.Identity, cap approvedCapability, repo, channel, publicKey string, extended bool) (backuparm.Selection, error) {
	bad := backuparm.Selection{}
	if !old.Valid() || !n.Valid() || n.Schema != old.Schema || n.Sequence <= old.Sequence {
		return bad, errProof
	}
	if cap.Format != 1 || cap.Repository != repo || cap.Channel != channel || !hexN(cap.SignerSHA, 64) || cap.SignerSHA != trustKey(publicKey) || !cap.FirstB.Valid() || (!firstBackupVersion(base, cap.FirstB) && !extended) || !hexN(cap.ProvisionSHA, 64) || cap.FirstB.Schema != old.Schema {
		return bad, errProof
	}
	first, e := classifyGenesis(old, base)
	if e == nil && first && n == cap.FirstB {
		return backuparm.Selection{Target: n, ProvisionSHA: cap.ProvisionSHA}, nil
	}
	// After B DO NOT classify the next signed code as Standard. Exactly the
	// same bounds must be inherited and native ownership revalidated; C3 supplies
	// that path. Until the anchor is positively bound, keep B serving unchanged.
	return bad, errProof
}
func protectedBackup(c context.Context, m *Manager) (BackupBoundary, error) {
	st, ok := m.Store.(*tx.DiskStore)
	if !ok || m.H == nil || c.Err() != nil {
		return nil, errProof
	}
	find := func(c context.Context, n tx.Identity) (approvedCapability, backuparm.Selection, error) {
		var a approvedCapability
		var z backuparm.Selection
		p, e := up.LoadTrustedPolicy(etc + "/policy.json")
		if e != nil {
			return a, z, e
		}
		s, e := st.Load()
		if e != nil {
			return a, z, e
		}
		// Signed seq2 B has an approved, different hardware/resource profile.
		// An absent or altered record is never permission to install with less
		// protection (and never permission to send a Telegram document).

		g, first, e := installedGenesis(s.Installed)
		if e != nil || !first {
			return a, z, errProof
		}
		if m.domain.kind == 2 {
			a, scope, er := m.domain.capability(c, m.Policy, g.Identity, p)
			if er != nil || s.Installed != g.Identity || scope == nil || !scope.CurrentFirstB(c, n) {
				return a, z, errProof
			}
			return a, backuparm.Selection{Target: n, ProvisionSHA: scope.ProvisionSHA()}, nil
		}
		if m.domain.kind != 1 {
			return a, z, errProof
		}
		a, extended, e := capabilityFor(m.Policy, g.Identity)
		if e != nil {
			return a, z, e
		}
		sel, e := capSelection(g.Identity, s.Installed, n, a, p.Repository, p.Channel, p.PublicKey, extended)
		return a, sel, e
	}
	readApproval := func(x hc.RuntimeIntent, p hc.CandidatePin, o hc.Observed) (approvedProbe, error) {
		var a approvedProbe
		name := etc + "/backup-probe-" + x.Job + ".json"
		if _, e := os.Lstat(name); os.IsNotExist(e) {
			return a, nil
		}
		if decoded(name, &a) != nil || a.Format != 1 || a.Job != x.Job || a.Target != x.Next || a.CID != p.CID || a.Process != o.Process || !hexN(a.Review.Nonce, 32) || !hexN(a.Review.ReviewSHA, 64) || !hexN(a.EvidenceSHA, 64) || a.Expires <= a.Issued || a.Expires-a.Issued > 300 || time.Now().Unix() < a.Issued || time.Now().Unix() >= a.Expires {
			return approvedProbe{}, errProof
		}
		return a, nil
	}
	cfg := backuparm.Config{Daemon: approvedDockerMountPeer, Select: func(c context.Context, n tx.Identity) (backuparm.Selection, error) {
		if c.Err() != nil {
			return backuparm.Selection{}, errProof
		}
		_, sel, e := find(c, n)
		return sel, e
	}, Docker: m.H.Docker, Store: st}
	if m.H.Docker.MountProjectionProvider != nil {
		cfg.HostMount = m.domain.hostBackupMountProvider(st)
	}
	cfg.Review = func(c context.Context, x hc.RuntimeIntent, p hc.CandidatePin, o hc.Observed, r hc.PromotionReceipt) (hc.ExplicitBackupReview, hostbackup.Trust, hostbackup.ReleaseReceipt, error) {
		var tr hostbackup.Trust
		var rel hostbackup.ReleaseReceipt
		bad := hc.ExplicitBackupReview{}
		if c.Err() != nil {
			return bad, tr, rel, errProof
		}
		v, e := readApproval(x, p, o)
		if e != nil || v.Format == 0 {
			return bad, tr, rel, e
		}
		cap, sel, e := find(c, x.Next)
		if e != nil || sel.Target != x.Next || sel.Standard || r.CID != p.CID || r.Process != o.Process {
			return bad, tr, rel, errProof
		}
		return v.Review, hostbackup.Trust{Repository: cap.Repository, SignerSHA: cap.SignerSHA}, hostbackup.ReleaseReceipt{Repository: cap.Repository, SignerSHA: cap.SignerSHA, ArtifactSHA: x.Next.ArtifactSHA256, Authenticated: true}, nil
	}
	cfg.Evidence = func(c context.Context, x hc.RuntimeIntent, p hc.CandidatePin, o hc.Observed) (hc.PrivateBackupBoundary, error) {
		var v hc.PrivateBackupBoundary
		ticket, e := readApproval(x, p, o)
		if e != nil || ticket.Format == 0 {
			return v, errProof
		}
		raw, e := blob(etc+"/backup-evidence-"+x.Job+".json", 8192)
		if e != nil || !fixed(raw, &v) {
			return hc.PrivateBackupBoundary{}, errProof
		}
		digest := sha256.Sum256(raw)
		if hex.EncodeToString(digest[:]) != ticket.EvidenceSHA || v.Job != x.Job || v.CID != p.CID || v.ArtifactSHA != x.Next.ArtifactSHA256 || v.Process != o.Process || v.SpecSHA != o.SpecSHA {
			return hc.PrivateBackupBoundary{}, errProof
		}
		// The admissible private TLS smoke is independently generated/attested. No
		// unattended HTTP login, stored browser credential, or self-issued grant.
		// Reattest runtime and ingress separately each time the operator reads it.
		vv, oo, e := hc.CandidateIdentity(c, m.H.Docker, x, true)
		if e != nil || vv != p || oo != o || m.H.ProveClosedOriginal(c, x, false) != nil {
			return hc.PrivateBackupBoundary{}, errProof
		}
		return v, nil
	}
	return newProfiles(m, st, cfg)
}
