//go:build linux

package forwardhost

import (
	"bytes"
	"os"
	up "telecloud/updater"
	tx "telecloud/updater/transaction"
	"time"
)

const compatibilityFileV3 = "/etc/drivecloud-bootstrap-operator/forward-2.0.2-host-compatibility-v3.json"
const fifthArtifactRoot = "/var/lib/drivecloud-bootstrap-operator/forward-2.0.5-host-signed-input"
const fourthSupervisorArchive = "/var/lib/drivecloud-bootstrap-operator/forward-2.0.5-host-history/drivecloud-update-supervisor.original-inode"

func completeSocket(v [4]uint64) bool { return v[0] != 0 && v[1] != 0 && v[2] != 0 && v[3] != 0 }

// In ordinary mode the original listener must actually be present. Only the
// private renewed chain may instead compare an independently validated old tuple.
func compatAuthSocket(record [4]uint64, historical *[4]uint64) bool {
	if historical == nil {
		return actualSocket("/run/drivecloud-bootstrap-auth/control.sock", record)
	}
	return completeSocket(*historical) && record == *historical
}

// Called only after the separate stock renewal receipt validator has bound
// historicalAuth/currentAuth to the exact same already-promoted runtime and
// dedicated socket renewal. The original live public verifier never uses this.
func verifyRenewedCompatibility(runtimeID tx.Identity, priorInstallSHA, oldCompatibilityV2SHA, signedHostV3SHA string, historicalAuth [4]uint64, currentAuth [4]uint64, at time.Time) error {
	if _, e := os.Lstat(compatibilityFileV4); !os.IsNotExist(e) {
		return refusal
	}
	return verifyRenewedCompatibilityAt(runtimeID, priorInstallSHA, oldCompatibilityV2SHA, signedHostV3SHA, historicalAuth, currentAuth, at, false)
}
func verifyRenewedCompatibilityAt(runtimeID tx.Identity, priorInstallSHA, oldCompatibilityV2SHA, signedHostV3SHA string, historicalAuth [4]uint64, currentAuth [4]uint64, at time.Time, archived bool) error {
	if os.Geteuid() != 0 || !runtimeID.Valid() || runtimeID.Sequence != 2 || runtimeID.Version != "2.0.2" || !validSHA(priorInstallSHA) || !validSHA(oldCompatibilityV2SHA) || !validSHA(signedHostV3SHA) || oldCompatibilityV2SHA == signedHostV3SHA || !completeSocket(historicalAuth) || !completeSocket(currentAuth) || historicalAuth == currentAuth || historicalAuth[3] == currentAuth[3] || !actualSocket("/run/drivecloud-bootstrap-auth/control.sock", currentAuth) {
		return refusal
	}
	raw, e := exact(compatibilityFileV3, signedHostV3SHA, 65536)
	var r compatibilityReceiptV2
	if e != nil || up.CanonicalDecode(raw, &r) != nil || r.Format != 1 || r.Phase != "signed_host_compatibility_v3_installed_not_activated" || r.ManagerReload || r.NormalServiceStarted || r.AuthServiceStarted || r.Unix <= 0 || r.Unix > at.Unix() || r.PriorStageSHA != priorInstallSHA || !validSHA(r.PriorActivationSHA) || r.PrecedingCompatibilitySHA != oldCompatibilityV2SHA || r.AuthSocket != historicalAuth {
		return refusal
	}
	if verifySecondCompatibility(runtimeID, priorInstallSHA, oldCompatibilityV2SHA, at, true, &historicalAuth) != nil {
		return refusal
	}
	pb, e := exact(compatibilityFileV2, oldCompatibilityV2SHA, 65536)
	var prior compatibilityReceiptV2
	if e != nil || up.CanonicalDecode(pb, &prior) != nil || r.Previous != prior.Current || r.Unix < prior.Unix || r.PriorActivationSHA != prior.PriorActivationSHA || r.PriorStageSHA != prior.PriorStageSHA || r.NormalSocket != prior.NormalSocket || r.AuthSocket != prior.AuthSocket {
		return refusal
	}
	old := prior.Installed[0]
	old.Path = fourthSupervisorArchive
	if r.PriorSupervisor != old || matchInstalled(old, r.Previous.Members[0], fourthSupervisorArchive, 0500) != nil {
		return refusal
	}
	floor := tx.Identity{Sequence: r.Previous.Sequence, Version: r.Previous.Version, Commit: r.Previous.Commit, Schema: runtimeID.Schema, ManifestSHA256: r.Previous.ManifestSHA, ArtifactSHA256: r.Previous.ArtifactSHA, ArtifactBytes: r.Previous.ArtifactBytes}
	if !floor.Valid() || floor.Sequence != 4 || floor.Version != "2.0.4" {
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
	if _, e := validateCompatRelease(pol, floor, r.Current, fifthArtifactRoot, "2.0.5", 5, at); e != nil {
		return refusal
	}
	if r.Current.Members[0] == r.Previous.Members[0] || r.Installed[0].Dev == r.PriorSupervisor.Dev && r.Installed[0].Ino == r.PriorSupervisor.Ino {
		return refusal
	}
	for i, path := range memberPaths {
		if i > 0 && (r.Current.Members[i] != r.Previous.Members[i] || r.Installed[i] != prior.Installed[i]) {
			return refusal
		}
		installed := r.Installed[i]
		if archived && i == 0 {
			path = fifthSupervisorArchive
			installed.Path = path
		}
		if matchInstalled(installed, r.Current.Members[i], path, memberModes[i]) != nil {
			return refusal
		}
	}
	latest, e := exact(compatibilityFileV3, signedHostV3SHA, 65536)
	if e != nil || !bytes.Equal(latest, raw) || !actualSocket("/run/drivecloud-updater/control.sock", r.NormalSocket) || !actualSocket("/run/drivecloud-bootstrap-auth/control.sock", currentAuth) {
		return refusal
	}
	return nil
}
