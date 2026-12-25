package tgclient

import "telecloud/config"

// The former restore could write ZIP entries outside its staging directory and
// replace the live DB and key non-atomically. Disable all legacy raw/ZIP restore
// paths until a verified, offline, transactional restore procedure is available.
func PerformRestore(_ *config.Config, _ string) error { return ErrBackupSafetyDisabled }
