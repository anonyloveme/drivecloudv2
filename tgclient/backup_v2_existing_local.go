package tgclient

import (
	"telecloud/backupv2"
	"telecloud/config"
)

// Reads only local already-authenticated actual main-client binding, not even
// a remote resolve query. No bot fallback or transfer operations are exposed.
func ExistingBackupLocalScope(cfg *config.Config) (int64, string, int64, error) {
	p, e := bindOrdinaryReadScope(cfg)
	if e != nil || !p.still() || p.key.identity.userID <= 0 || p.key.peer.id <= 0 || p.key.peer.kind != "chat" && p.key.peer.kind != "channel" {
		return 0, "", 0, backupv2.ErrScope
	}
	return p.key.identity.userID, p.key.peer.kind, p.key.peer.id, nil
}
