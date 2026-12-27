//go:build linux

package lifecycle

import (
	"context"
	"telecloud/updater/backuparm"
	hc "telecloud/updater/hostclient"
)

// Optional provisioned host capability: do not look for or learn the trusted
// dockerd digest from the mutable running daemon or a release/browser field.
func approvedDockerMountPeer(c context.Context) (backuparm.DockerMountPeer, error) {
	var no backuparm.DockerMountPeer
	var pin struct {
		Format           int
		ExecutableSHA256 string
	}
	if decoded(etc+"/docker-daemon.json", &pin) != nil || pin.Format != 1 || !hexN(pin.ExecutableSHA256, 64) {
		return no, errProof
	}
	p, e := hc.DockerDaemonPeer(c, pin.ExecutableSHA256)
	if e != nil {
		return no, e
	}
	return backuparm.DockerMountPeer{PID: p.PID, StartTicks: p.StartTicks, ExecutableDev: p.ExecutableDev, ExecutableInode: p.ExecutableInode}, nil
}
