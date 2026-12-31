//go:build linux

package lifecycle

import (
	"context"
	"os"
	"syscall"

	up "telecloud/updater"
	hc "telecloud/updater/hostclient"
	ht "telecloud/updater/hosttransition"
	tx "telecloud/updater/transaction"
)

// The zero value is invalid, never an implicit legacy fallback. Set only at
// an entry point compiled to its expressly selected mode; no input field.
type recoveryDomain struct {
	kind uint8
	host *ht.HostAuthority
}

func legacyDomain() recoveryDomain { return recoveryDomain{kind: 1} }
func (d recoveryDomain) allowed(c context.Context, g ht.GatePoint) bool {
	if c == nil || c.Err() != nil {
		return false
	}
	switch d.kind {
	case 1:
		return d.host == nil
	case 2:
		return d.host != nil && d.host.RequireHost(c, g) == nil
	}
	return false
}
func (d recoveryDomain) docker(c context.Context) (*hc.Docker, error) {
	switch d.kind {
	case 1:
		if d.host == nil {
			return hc.NewDocker()
		}
	case 2:
		return hc.NewDockerDirect(c, d.host)
	}
	return nil, errProof
}
func (d recoveryDomain) capability(c context.Context, p Profile, base tx.Identity, pol up.Policy) (approvedCapability, *ht.FirstB9ScopeAuthority, error) {
	var no approvedCapability
	if d.kind != 2 || !d.allowed(c, ht.GateBackupSelection) || p.BackupTemplateSHA != "" || !p.unchanged() || base != d.host.Base() {
		return no, nil, errProof
	}
	s, e := ht.ReadFirstB9Scope(c, d.host)
	if e != nil || s == nil || base != s.Base() || d.host.Target() != s.Target() || d.host.HostInstallSHA() != s.HostInstallSHA() || pol.Repository != s.Repository() || pol.Channel != s.Channel() || s.SignerSHA() != trustKey(pol.PublicKey) {
		return no, nil, errProof
	}
	pr, abi := s.ProfileMarker()
	a := approvedCapability{Format: 2, Repository: pol.Repository, Channel: pol.Channel, SignerSHA: s.SignerSHA(), FirstB: s.Target(), PoolID: s.PoolID(), PoolSHA: s.PoolSHA(), ScopeSealSHA: s.ScopeSealSHA(), PrivilegesSHA: pr, BackupABISHA: abi, ProvisionSHA: s.ProvisionSHA()}
	return a, s, nil
}
func (d recoveryDomain) gold(c context.Context, p Profile, private, vault bool) ([]byte, string, error) {
	if !d.allowed(c, ht.GateBackupSelection) {
		return nil, "", errProof
	}
	if !vault || d.kind == 1 {
		return p.gold(private, vault)
	}
	if !p.unchanged() || p.BackupTemplateSHA != "" {
		return nil, "", errProof
	}
	s, e := ht.ReadFirstB9Scope(c, d.host)
	if e != nil {
		return nil, "", errProof
	}
	raw, e := readFirstBRoot(etc+"/backup-template.json", s.TemplateSHA(), 512<<10)
	if e != nil || s.Require(c) != nil {
		return nil, "", errProof
	}
	return raw, s.TemplateSHA(), nil
}
func (d recoveryDomain) projectionConfigured(c context.Context, p Profile, st *tx.DiskStore, pol up.Policy) (bool, error) {
	if !d.allowed(c, ht.GateProjectionBinding) {
		return false, errProof
	}
	if d.kind == 1 {
		return mountProjectionConfigured(p, st, pol)
	}
	raw, e := readFirstBRoot(etc+"/host-profile.json", d.host.HostProfileSHA(), 65536)
	var confirmed Profile
	if e != nil || up.CanonicalDecode(raw, &confirmed) != nil || confirmed != p || !p.unchanged() {
		return false, errProof
	}
	if _, e := ht.ReadFirstB9Scope(c, d.host); e == nil {
		return true, nil
	}
	if !ht.FirstB9Pending(c, d.host) {
		return false, errProof
	}
	stt, e := st.Load()
	if e != nil || stt.Installed != d.host.Base() || stt.Highest != stt.Installed || stt.Job != nil {
		return false, errProof
	}
	return true, nil
}

// A helper establishes fresh host authority before it opens the transaction
// store. Its request and cgroup are independently checked in the actual helper.
func directHelper(c context.Context, gate ht.GatePoint) (recoveryDomain, func(), error) {
	if c == nil || c.Err() != nil || os.Geteuid() != 0 || os.Getegid() != 0 {
		return recoveryDomain{}, nil, errProof
	}
	h, e := ht.OpenHostAuthority(c)
	if e != nil {
		return recoveryDomain{}, nil, errProof
	}
	if h.RequireHost(c, gate) != nil {
		h.Close()
		return recoveryDomain{}, nil, errProof
	}
	return recoveryDomain{kind: 2, host: h}, h.Close, nil
}

func (d recoveryDomain) binding(c context.Context, st *tx.DiskStore) (projectionBinding, error) {
	var no projectionBinding
	if !d.allowed(c, ht.GateProjectionBinding) || st == nil {
		return no, errProof
	}
	if d.kind == 1 {
		return currentProjectionBinding(st)
	}
	scope, e := ht.ReadFirstB9Scope(c, d.host)
	if e != nil {
		return no, errProof
	}
	raw, e := readFirstBRoot(etc+"/host-profile.json", d.host.HostProfileSHA(), 65536)
	var p Profile
	if e != nil || up.CanonicalDecode(raw, &p) != nil || !p.unchanged() {
		return no, errProof
	}
	s, e := st.Load()
	if e != nil || !projectionStateAccepted(s, scope.Base(), scope.Target(), func(i tx.Identity) (tx.Identity, string, error) { return completedProjectionParent(st, i) }) {
		return no, errProof
	}
	dev, ino, sh := d.host.SupervisorFile()
	fi, e := os.Lstat(projectionExecutable)
	if e != nil || !fi.Mode().IsRegular() || fi.Mode().Perm() != 0500 {
		return no, errProof
	}
	t, ok := fi.Sys().(*syscall.Stat_t)
	if !ok || t.Uid != 0 || t.Gid != 0 || t.Nlink != 1 || uint64(t.Dev) != dev || t.Ino != ino || !validSHA(sh) {
		return no, errProof
	}
	run, e := os.Stat("/proc/self/exe")
	if e != nil || !os.SameFile(fi, run) {
		return no, errProof
	}
	b := projectionBinding{StateSHA: hash(s), ProfileSHA: d.host.HostProfileSHA(), ExtensionSHA: scope.ExtensionSHA(), ActorSHA: p.ActorSHA, CredentialSHA: p.CredentialSHA, BootID: d.host.BootID(), Revision: s.Revision, SupervisorSHA: sh, SupervisorDev: dev, SupervisorIno: ino, HostInstallSHA: scope.HostInstallSHA(), OldHostSHA: d.host.OldHostSHA(), ScopeSHA: hash(scope.EvidencePins())}
	if s.Job != nil {
		b.Job = s.Job.ID
		b.Phase = string(s.Job.Phase)
	}
	if scope.Require(c) != nil {
		return no, errProof
	}
	return b, nil
}
