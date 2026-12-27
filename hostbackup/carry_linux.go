//go:build linux

package hostbackup

import (
	"bytes"
	"encoding/json"
	"io"
	"os"
)

type ContinuityInput struct {
	AnchorSHA, ScopeSealSHA, PreviousPolicySHA, InitialNonce, NextManifestSHA string
	// Both obtained from the pinned local installed and new candidate states,
	// including encrypted key generation, recovery owner and Telegram destination.
	ExistingScopeSHA, ObservedScopeSHA string
	// This receipt covers signing-key, schema, backup ABI and privilege parity.
	PolicyMatchSHA string
}

// CarryQualified generates only an inherited receipt; it has NO Telegram store,
// grant redemption, new charge, upload method, key-material read, or DB writes.
// Canonical native proof is read from the pre-existing root-only ledger.
func CarryQualified(ledger, oldDir, newDir string, gid int, t Trust, prior, rel ReleaseReceipt, oldRoot, newRoot RootObservation, f ContinuityInput) (string, error) {
	if !ledgerOK(ledger) || !issuerDir(oldDir) || !issuerDir(newDir) || gid <= 0 || oldDir == newDir || !authorizedRoot(t, rel, newRoot) || !prior.Authenticated || prior.Repository != rel.Repository || prior.SignerSHA != rel.SignerSHA || prior.ArtifactSHA != oldRoot.Target.ArtifactSHA || oldRoot.Target.ContainerID == newRoot.Target.ContainerID || !hexID(f.AnchorSHA, 32) || !hexID(f.ScopeSealSHA, 32) || !hexID(f.ExistingScopeSHA, 32) || f.ExistingScopeSHA != f.ObservedScopeSHA || !hexID(f.PolicyMatchSHA, 32) || !hexID(f.InitialNonce, 16) || !hexID(f.NextManifestSHA, 32) || !hexID(f.PreviousPolicySHA, 32) {
		return "", ErrIssuer
	}
	for _, n := range []string{"probe.json", "redemption.json"} {
		if _, e := os.Lstat(newDir + "/" + n); !os.IsNotExist(e) {
			return "", ErrIssuer
		}
	}
	// This is a historical attestation, never spend or refresh its nonce.
	charge, e := spentFrom(ledger, f.InitialNonce)
	if e != nil {
		return "", ErrIssuer
	}
	raw, e := fixedFile(ledger, "proof-"+f.InitialNonce+".json")
	if e != nil {
		return "", ErrIssuer
	}
	mark, e := fixedFile(ledger, "finalized-"+f.InitialNonce+".json")
	if e != nil {
		return "", ErrIssuer
	}
	var orig struct{ ChargeSHA, ReportSHA, PolicySHA string }
	if !decode(mark, &orig) || orig.ChargeSHA != charge.SHA() || orig.ReportSHA != digest(raw) {
		return "", ErrIssuer
	}
	var native NativeProof
	if !decode(raw, &native) || native.Run.Charge != charge || native.Transport != "pinned_existing_main_session_telegram" || native.Run.ActualAccount != charge.Account || native.Run.ActualPeer != charge.Peer || native.Run.ActualPeerKind != charge.PeerKind {
		return "", ErrIssuer
	}
	oldBytes, e := fixedFile(oldDir, "activation.json")
	if e != nil || digest(oldBytes) != f.PreviousPolicySHA {
		return "", ErrIssuer
	}
	var previous Policy
	if !decode(oldBytes, &previous) || previous != oldRoot.Target {
		return "", ErrIssuer
	}
	aRaw, e := fixedFile(oldDir, "acceptance.json")
	var a Acceptance
	if e != nil || digest(aRaw) != previous.ReportSHA || !decode(aRaw, &a) || !validate(previous, a) || a.ArtifactSHA != charge.ArtifactSHA || a.ContainerID != charge.ContainerID || a.EvidenceSHA != digest(raw) {
		return "", ErrIssuer
	}
	carry := previous.Carry
	if carry == (CarriedAuthority{}) {
		if orig.PolicySHA != digest(oldBytes) {
			return "", ErrIssuer
		}
	} else {
		if carry.OriginalNonce != charge.Nonce || carry.ScopeSealSHA != f.ScopeSealSHA || carry.AnchorSHA != f.AnchorSHA {
			return "", ErrIssuer
		}
		seen, e := fixedFile(ledger, "carried-"+previous.ContainerID+".json")
		if e != nil {
			return "", ErrIssuer
		}
		var link CarryMark
		if !decode(seen, &link) || link.PolicySHA != digest(oldBytes) || link.OriginalNonce != charge.Nonce || link.OriginalProofSHA != orig.ReportSHA || link.ScopeSealSHA != f.ScopeSealSHA || link.AnchorSHA != f.AnchorSHA {
			return "", ErrIssuer
		}
	}
	p := newRoot.Target
	if p.Carry != (CarriedAuthority{}) || p.ReportSHA != "" || previous.Account != p.Account || previous.Peer != p.Peer || previous.PeerKind != p.PeerKind || p.Account != charge.Account || p.Peer != charge.Peer || p.PeerKind != charge.PeerKind || previous.StagePath != p.StagePath || previous.StageMax != p.StageMax || previous.DBMax != p.DBMax || previous.Chunk != p.Chunk || previous.StageDev == p.StageDev || previous.ArtifactSHA == p.ArtifactSHA || !previous.DedicatedVolume || !p.DedicatedVolume {
		return "", ErrIssuer
	}
	// Keep the original evidence byte-for-byte; do not claim a new network test.
	p.Carry = CarriedAuthority{OriginalNonce: charge.Nonce, OriginalArtifact: a.ArtifactSHA, OriginalCID: a.ContainerID, ParentPolicySHA: f.PreviousPolicySHA, ParentCID: previous.ContainerID, AnchorSHA: f.AnchorSHA, ScopeSealSHA: f.ScopeSealSHA, SignedManifestSHA: f.NextManifestSHA, PolicyMatchSHA: f.PolicyMatchSHA, ProjectionSHA: f.ObservedScopeSHA}
	p.ReportSHA = digest(aRaw)
	pb, _ := json.Marshal(p)
	if !validate(p, a) {
		return "", ErrIssuer
	}
	ds, e := os.Lstat(newDir)
	if e != nil || !ds.IsDir() || ds.Mode().Perm() != 0750 {
		return "", ErrIssuer
	}
	sink, e := sinkBytes(newDir, gid, charge)
	if e != nil {
		return "", e
	}
	cm := CarryMark{digest(pb), charge.Nonce, digest(raw), f.ScopeSealSHA, f.AnchorSHA, digest(sink), f.PreviousPolicySHA, f.NextManifestSHA, f.ObservedScopeSHA}
	out, _ := json.Marshal(cm)
	fixed := func(dir, name string, want []byte, g int) error {
		has, e := exactOrMissing(dir, name, want)
		if e != nil {
			return e
		}
		if has {
			return nil
		}
		return publishNoReplace(dir, name, want, g)
	}
	if e = fixed(ledger, "carried-"+p.ContainerID+".json", out, 0); e != nil {
		return "", e
	}
	if e = fixed(newDir, "acceptance.json", aRaw, gid); e != nil {
		return "", e
	}
	if e = fixed(newDir, "activation.json", pb, gid); e != nil {
		return "", e
	}
	again, e := fixedFile(newDir, "activation.json")
	if e != nil || !bytes.Equal(again, pb) {
		return "", ErrIssuer
	}
	return digest(out), nil
}

type CarryMark struct{ PolicySHA, OriginalNonce, OriginalProofSHA, ScopeSealSHA, AnchorSHA, SinkSHA, ParentSHA, ManifestSHA, ProjectionSHA string }

// ReadCarrySource reads only root-owned installation evidence, never app files or keys.
func ReadCarrySource(dir string) (Policy, string, string, error) {
	var p Policy
	if !issuerDir(dir) {
		return p, "", "", ErrIssuer
	}
	b, e := fixedFile(dir, "activation.json")
	if e != nil || !decode(b, &p) {
		return p, "", "", ErrIssuer
	}
	a, e := fixedFile(dir, "acceptance.json")
	var v Acceptance
	if e != nil || !decode(a, &v) || !validate(p, v) || digest(a) != p.ReportSHA {
		return p, "", "", ErrIssuer
	}
	nonce := p.Carry.OriginalNonce
	if p.Carry == (CarriedAuthority{}) {
		z, e := fixedFile(dir, "probe.json")
		var t ProbeTicket
		if e != nil || !decode(z, &t) || t.Charge.ArtifactSHA != p.ArtifactSHA || t.Charge.ContainerID != p.ContainerID {
			return p, "", "", ErrIssuer
		}
		nonce = t.Charge.Nonce
	}
	if !hexID(nonce, 16) {
		return p, "", "", ErrIssuer
	}
	return p, digest(b), nonce, nil
}

// Canonical two-file carry is different from a first real acceptance: no probe
// grant and no redemption must be created. Validate it against root ledger,
// exact output directory inode and original scope before admitting this shape.
func VerifiedCarryPublication(ledger, dir, artifact string, gid int) bool {
	if !ledgerOK(ledger) {
		return false
	}
	p, s, nonce, e := ReadCarrySource(dir)
	if e != nil || p.Carry == (CarriedAuthority{}) || p.ArtifactSHA != artifact {
		return false
	}
	c, e := spentFrom(ledger, nonce)
	if e != nil {
		return false
	}
	sink, e := sinkBytes(dir, gid, c)
	if e != nil {
		return false
	}
	b, e := fixedFile(ledger, "carried-"+p.ContainerID+".json")
	var m CarryMark
	if e != nil || !decode(b, &m) || m.PolicySHA != s || m.AnchorSHA != p.Carry.AnchorSHA || m.ParentSHA != p.Carry.ParentPolicySHA || m.ManifestSHA != p.Carry.SignedManifestSHA || m.ProjectionSHA != p.Carry.ProjectionSHA || m.ScopeSealSHA != p.Carry.ScopeSealSHA || m.SinkSHA != digest(sink) || m.OriginalNonce != nonce {
		return false
	}
	orig, e := fixedFile(ledger, "finalized-"+nonce+".json")
	var of struct{ ChargeSHA, ReportSHA, PolicySHA string }
	if e != nil || !decode(orig, &of) || of.ChargeSHA != c.SHA() || of.ReportSHA != m.OriginalProofSHA {
		return false
	}
	for _, n := range []string{"probe.json", "redemption.json"} {
		if _, e := os.Lstat(dir + "/" + n); !os.IsNotExist(e) {
			return false
		}
	}
	return true
}
func NoPriorBackupGrant(dir string) bool {
	if !issuerDir(dir) {
		return false
	}
	f, e := os.Open(dir)
	if e != nil {
		return false
	}
	defer f.Close()
	ns, e := f.Readdirnames(1)
	return len(ns) == 0 && e == io.EOF
}
