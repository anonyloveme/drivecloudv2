//go:build linux

package forwardhost

// Append a second independently signed host-only compatibility step without
// replacing or invalidating the genuine signed A->2.0.2 runtime plan or the
// first immutable host supersession receipt. No fallback is allowed once the
// new protected compatibility record exists.

import (
	"bytes"
	"os"
	up "telecloud/updater"
	tx "telecloud/updater/transaction"
	"time"
)

const compatibilityFileV2 = "/etc/drivecloud-bootstrap-operator/forward-2.0.2-host-compatibility-v2.json"
const fourthArtifactRoot = "/var/lib/drivecloud-bootstrap-operator/forward-2.0.4-host-signed-input"
const thirdSupervisorArchive = "/var/lib/drivecloud-bootstrap-operator/forward-2.0.4-host-history/drivecloud-update-supervisor.original-inode"

type compatibilityReceiptV2 struct {
	AuthServiceStarted        bool          `json:"auth_service_started"`
	AuthSocket                [4]uint64     `json:"auth_socket"`
	Current                   compatRelease `json:"current"`
	Format                    int           `json:"format"`
	Installed                 [4]compatFile `json:"installed"`
	ManagerReload             bool          `json:"manager_reload"`
	NormalServiceStarted      bool          `json:"normal_service_started"`
	NormalSocket              [4]uint64     `json:"normal_socket"`
	Phase                     string        `json:"phase"`
	PrecedingCompatibilitySHA string        `json:"preceding_compatibility_sha256"`
	Previous                  compatRelease `json:"previous"`
	PriorActivationSHA        string        `json:"prior_activation_receipt_sha256"`
	PriorStageSHA             string        `json:"prior_stage_receipt_sha256"`
	PriorSupervisor           compatFile    `json:"prior_supervisor"`
	Unix                      int64         `json:"unix"`
}

// VerifyHostCompatibility is called only by private forward operations for the
// exact genuine 2.0.2 runtime. While the first signed supervisor remains
// installed, verify its original contract. After the new supersession, require
// the exact newer protected pin, authenticated 2->3->4 chain, prior supervisor
// archives and all original unit/activation identities. Never accept an
// existing newer record by selecting an older expected digest.
func VerifyHostCompatibility(runtimeID tx.Identity, priorInstallReceiptSHA, compatibilityReceiptSHA string, at time.Time) error {
	if _, e := os.Lstat(compatibilityFileV3); !os.IsNotExist(e) {
		return refusal
	}
	if err := verifyOrdinaryCompatibility(runtimeID, priorInstallReceiptSHA, compatibilityReceiptSHA, at); err != nil {
		return err
	}
	if _, e := os.Lstat(compatibilityFileV3); !os.IsNotExist(e) {
		return refusal
	}
	return nil
}
func verifyOrdinaryCompatibility(runtimeID tx.Identity, priorInstallReceiptSHA, compatibilityReceiptSHA string, at time.Time) error {
	if _, e := os.Lstat(compatibilityFileV2); os.IsNotExist(e) {
		if verifyFirstCompatibility(runtimeID, priorInstallReceiptSHA, compatibilityReceiptSHA, at, false, nil) != nil {
			return refusal
		}
		if _, e := os.Lstat(compatibilityFileV2); !os.IsNotExist(e) {
			return refusal
		}
		return nil
	} else if e != nil {
		return refusal
	}
	return verifySecondCompatibility(runtimeID, priorInstallReceiptSHA, compatibilityReceiptSHA, at, false, nil)
}

// Historical auth is legal only while verifying a signed archived host4 predecessor.
func verifySecondCompatibility(runtimeID tx.Identity, priorInstallReceiptSHA, compatibilityReceiptSHA string, at time.Time, archivedCurrent bool, historicalAuth *[4]uint64) error {
	if archivedCurrent != (historicalAuth != nil) {
		return refusal
	}
	if os.Geteuid() != 0 || !runtimeID.Valid() || runtimeID.Sequence != 2 || runtimeID.Version != "2.0.2" || !validSHA(priorInstallReceiptSHA) || !validSHA(compatibilityReceiptSHA) {
		return refusal
	}
	b, e := exact(compatibilityFileV2, compatibilityReceiptSHA, 65536)
	var r compatibilityReceiptV2
	if e != nil || up.CanonicalDecode(b, &r) != nil || r.Format != 1 || r.Phase != "signed_host_compatibility_v2_installed_not_activated" || r.ManagerReload || r.NormalServiceStarted || r.AuthServiceStarted || r.Unix <= 0 || r.Unix > at.Unix() || r.PriorStageSHA != priorInstallReceiptSHA || !validSHA(r.PriorActivationSHA) || !validSHA(r.PrecedingCompatibilitySHA) || r.PrecedingCompatibilitySHA == compatibilityReceiptSHA {
		return refusal
	}
	// Independently validate both prior immutable signed releases and all
	// original historical receipts; in this mode host3's exact inode must be
	// found under its new retained archive path, not mistaken for current.
	if verifyFirstCompatibility(runtimeID, priorInstallReceiptSHA, r.PrecedingCompatibilitySHA, at, true, historicalAuth) != nil {
		return refusal
	}
	pbytes, e := exact(compatibilityFile, r.PrecedingCompatibilitySHA, 65536)
	if e != nil {
		return refusal
	}
	var prior compatibilityReceipt
	if up.CanonicalDecode(pbytes, &prior) != nil || r.Previous != prior.Current || r.Unix < prior.Unix || r.PriorActivationSHA != prior.PriorActivationSHA || r.PriorStageSHA != prior.PriorStageSHA || r.NormalSocket != prior.NormalSocket || r.AuthSocket != prior.AuthSocket {
		return refusal
	}
	old := prior.Installed[0]
	old.Path = thirdSupervisorArchive
	if r.PriorSupervisor != old || matchInstalled(r.PriorSupervisor, r.Previous.Members[0], thirdSupervisorArchive, 0500) != nil {
		return refusal
	}
	previous := tx.Identity{Sequence: r.Previous.Sequence, Version: r.Previous.Version, Commit: r.Previous.Commit, Schema: runtimeID.Schema, ManifestSHA256: r.Previous.ManifestSHA, ArtifactSHA256: r.Previous.ArtifactSHA, ArtifactBytes: r.Previous.ArtifactBytes}
	if !previous.Valid() || previous.Sequence != 3 || previous.Version != "2.0.3" {
		return refusal
	}
	policyRaw, e := protected(etc+"/policy.json", 16384)
	if e != nil {
		return refusal
	}
	pol, e := up.DecodePolicy(policyRaw)
	if e != nil || pol.InstalledSequence != 1 || pol.InstalledVersion != "2.0.0" {
		return refusal
	}
	if _, e := validateCompatRelease(pol, previous, r.Current, fourthArtifactRoot, "2.0.4", 4, at); e != nil {
		return refusal
	}
	if r.Current.Members[0] == r.Previous.Members[0] || r.Installed[0].Dev == r.PriorSupervisor.Dev && r.Installed[0].Ino == r.PriorSupervisor.Ino {
		return refusal
	}
	for i, path := range memberPaths {
		if i > 0 && (r.Current.Members[i] != r.Previous.Members[i] || r.Installed[i] != prior.Installed[i]) {
			return refusal
		}
		observed := r.Installed[i]
		if archivedCurrent && i == 0 {
			path = fourthSupervisorArchive
			observed.Path = path
		}
		if matchInstalled(observed, r.Current.Members[i], path, memberModes[i]) != nil {
			return refusal
		}
	}
	latest, e := exact(compatibilityFileV2, compatibilityReceiptSHA, 65536)
	if e != nil || !bytes.Equal(latest, b) || !actualSocket("/run/drivecloud-updater/control.sock", r.NormalSocket) || !compatAuthSocket(r.AuthSocket, historicalAuth) {
		return refusal
	}
	return nil
}
