//go:build linux

package hosttransition

import (
	up "telecloud/updater"
	tx "telecloud/updater/transaction"
)

const (
	stockForwardProfilePath = "/etc/drivecloud-updater/host-profile.json"
	stockForwardRuntimePath = "/etc/drivecloud-updater/bootstrap-forward-runtime.json"
	stockFirstRowPath       = "/var/lib/drivecloud-updater/transactions/state-00000000000000000001.json"
)

// Verify actual protected profile/genesis digests from the independent V3
// completion anchor, never from candidate copies alone. These root files are
// immutable and retained with the host transition observation. The later stock
// lifecycle validates exact canonical profile/runtime + authenticated live DB.
// No credentials or database contents are read here.
func verifyProtectedApplicationAnchor(c *privateCandidate) error {
	if c == nil || c.observation == nil {
		return errRefused
	}
	f := c.anchor.Record()
	o := c.observation
	if f.Target != base2() || !validHashes(f.HostProfileSHA, f.GenesisRuntimeSHA) {
		return errRefused
	}
	if o.exactHash(stockForwardProfilePath, f.HostProfileSHA, 0) != nil ||
		o.exactHash(stockForwardRuntimePath, f.GenesisRuntimeSHA, 0) != nil {
		return errRefused
	}
	return verifyStockFirstRow()
}

// The first immutable transaction row belongs to signed installed app2, not
// host9's package version. Each call reads a fresh bounded descriptor and
// checks exact original stock first-row predicate. No store open or creation,
// no new row/ledger reset. Future transaction parent history is validated by
// stock startup.Open before lifecycle and by stock chain checks during jobs.
func verifyStockFirstRow() error {
	p, e := openUnder("/", "var/lib/drivecloud-updater/transactions/state-00000000000000000001.json", owner{0, 0}, 0400, 16384)
	if e != nil {
		return errRefused
	}
	defer p.Close()
	raw, e := p.readSmall()
	if e != nil {
		return errRefused
	}
	var row struct {
		Prev  string
		State tx.State
	}
	if up.CanonicalDecode(raw, &row) != nil || row.Prev != "" ||
		row.State != (tx.State{Format: 1, Revision: 1, Installed: base2(), Highest: base2()}) || !p.stable() {
		return errRefused
	}
	return nil
}
