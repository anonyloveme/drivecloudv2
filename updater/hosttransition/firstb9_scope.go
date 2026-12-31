package hosttransition

import (
	up "telecloud/updater"
	tx "telecloud/updater/transaction"
	"time"
)

// Wire inspection is private, never authority. The signed10 target must also
// equal the actual independently verified completion receipt; shape alone
// cannot install, activate, scope, authorize or mint a token.
const (
	firstB9ExtensionPath    = "/etc/drivecloud-updater/first-b-capability-extension-v2.json"
	firstB9CapabilityPath   = "/etc/drivecloud-updater/backup-capability-v2.json"
	firstB9ExtensionPurpose = "signed_direct_first_b10_backup_capability_v2"
)

type firstB9Extension struct {
	Format                                                                         int
	Purpose                                                                        string
	Base, FirstB                                                                   tx.Identity
	ForwardRecordSHA, ForwardOpenSHA, HostProfileSHA, GenesisRuntimeSHA            string
	PrecedingHostSHA, HostInstallSHA, RestoreIntentSHA, TemplateSHA, CapabilitySHA string
	BootID                                                                         string
	ObservedUnix                                                                   int64
}
type firstB9Capability struct {
	Format                                                                   int
	Repository, Channel, SignerSHA                                           string
	FirstB                                                                   tx.Identity
	HostInstallSHA, RestoreIntentSHA                                         string
	PoolID, PoolSHA, ScopeSealSHA, PrivilegesSHA, BackupABISHA, ProvisionSHA string
}

// Separate from stock mountprojection.FirstBTarget. No >=10 fallback. Legacy internal B9 symbol names are retained only
// for source compatibility; the exact authorized recovery identity is now 10.
// This is a classification only, not a cryptographic inspection.
func DirectFirstB9Target(i tx.Identity) bool {
	return i.Valid() && i.Sequence == 10 && i.Version == "2.0.10" &&
		i.Schema == base2().Schema && i.Commit != base2().Commit &&
		i.Commit != host6().Commit && i.Commit != host7().Commit &&
		i.Commit != public8Commit && i.Commit != public9Commit && i.ArtifactSHA256 != base2().ArtifactSHA256 &&
		i.ArtifactSHA256 != host6().ArtifactSHA256 &&
		i.ArtifactSHA256 != host7().ArtifactSHA256 &&
		i.ArtifactSHA256 != public8ArtifactSHA && i.ArtifactSHA256 != public9ArtifactSHA
}

// No paths, source callbacks, public PairInspection or caller-provided
// authorization booleans enter this function. Its caller will eventually
// be a private descriptor-backed scope constructor. Until then this
// parses untrusted bytes only; no exported success object.
func inspectFirstB9Scope(extRaw, capRaw, completionRaw, restoreRaw []byte, now time.Time) (firstB9Extension, firstB9Capability, error) {
	var x firstB9Extension
	var c firstB9Capability
	refuse := func() (firstB9Extension, firstB9Capability, error) {
		return firstB9Extension{}, firstB9Capability{}, errRefused
	}
	if len(extRaw) == 0 || len(extRaw) > 65536 || len(capRaw) == 0 || len(capRaw) > 65536 ||
		up.CanonicalDecode(extRaw, &x) != nil || up.CanonicalDecode(capRaw, &c) != nil {
		return refuse()
	}
	r, e := decodeCompletion(completionRaw)
	if e != nil {
		return refuse()
	}
	rs, e := decodeRestore(restoreRaw, r, sha(completionRaw))
	if e != nil {
		return refuse()
	}
	if x.Format != 2 || x.Purpose != firstB9ExtensionPurpose || x.Base != base2() ||
		!DirectFirstB9Target(x.FirstB) || r.Base != x.Base || r.Current.identity() != x.FirstB ||
		x.BootID != r.BootID || rs.BootID != x.BootID || x.ObservedUnix < rs.Unix ||
		x.ObservedUnix <= 0 || x.ObservedUnix > now.Unix() ||
		x.ForwardRecordSHA != r.ForwardRecordSHA || x.ForwardOpenSHA != r.ForwardOpenSHA ||
		x.HostProfileSHA != r.HostProfileSHA || x.GenesisRuntimeSHA != r.GenesisRuntimeSHA ||
		x.PrecedingHostSHA != r.OldReceiptSHA ||
		x.HostInstallSHA != sha(completionRaw) || x.RestoreIntentSHA != sha(restoreRaw) ||
		x.CapabilitySHA != sha(capRaw) ||
		!distinctHashes(x.ForwardRecordSHA, x.ForwardOpenSHA, x.HostProfileSHA, x.GenesisRuntimeSHA,
			x.PrecedingHostSHA, x.HostInstallSHA, x.RestoreIntentSHA, x.TemplateSHA, x.CapabilitySHA) {
		return refuse()
	}
	if c.Format != 2 || c.Repository != repository || c.Channel != up.Channel ||
		c.SignerSHA != publicKeySHA || c.FirstB != x.FirstB ||
		c.HostInstallSHA != x.HostInstallSHA || c.RestoreIntentSHA != x.RestoreIntentSHA ||
		c.PrivilegesSHA != approvedPrivilegesSHA || c.BackupABISHA != approvedBackupABISHA ||
		c.PrivilegesSHA != r.PrivilegesSHA || c.BackupABISHA != r.BackupABISHA ||
		!nonzeroHex(c.PoolID, 16) ||
		!distinctHashes(c.PoolSHA, c.ScopeSealSHA, c.PrivilegesSHA, c.BackupABISHA, c.ProvisionSHA) {
		return refuse()
	}
	return x, c, nil
}
