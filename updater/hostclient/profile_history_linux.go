//go:build linux

package hostclient

import (
	tx "telecloud/updater/transaction"
)

// Only protected original host provisioning chooses the installed capability
// envelope and physical slots. This immutable receipt binds it to the job.
type ProfileHistory struct {
	Format                                           int
	Job                                              string
	Next                                             tx.Identity
	PoolID, PoolSHA, ScopeSHA, PrivilegesSHA, ABISHA string
}

func (p ProfileHistory) valid() bool {
	return p.Format == 1 && p.Next.Valid() && canonHex(p.Job, 32) && canonHex(p.PoolID, 32) && canonHex(p.PoolSHA, 64) && canonHex(p.ScopeSHA, 64) && canonHex(p.PrivilegesSHA, 64) && canonHex(p.ABISHA, 64)
}
func SaveProfileHistory(p ProfileHistory) error {
	d, e := jobDir(p.Job)
	if e != nil || !p.valid() {
		return ErrRuntime
	}
	return writeOnce(d, "installed-profile.json", p)
}
func ReadProfileHistory(job string, id tx.Identity) (ProfileHistory, error) {
	var p ProfileHistory
	d, e := jobDir(job)
	if e != nil || readOnce(d, "installed-profile.json", &p) != nil || !p.valid() || p.Job != job || p.Next != id {
		return ProfileHistory{}, ErrRuntime
	}
	return p, nil
}
