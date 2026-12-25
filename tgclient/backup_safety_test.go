package tgclient

import (
	"context"
	"errors"
	"testing"
)

func TestLegacyBackupSafetyGate(t *testing.T) {
	// Nil config and nonexistent restore path prove these callers are rejected
	// before accessing the database, storage, or filesystem.
	if !errors.Is(PerformBackup(context.Background(), nil), ErrBackupSafetyDisabled) {
		t.Fatal("legacy backup allowed")
	}
	if !errors.Is(PerformRestore(nil, "not-a-real-backup"), ErrBackupSafetyDisabled) {
		t.Fatal("legacy restore allowed")
	}
	StartBackupTask(context.Background(), nil)
	s := GetBackupInfo()
	if s.Enabled || s.IsRunning || s.SafeAvailable || s.Status != BackupSafetyStatus || s.LastTime != "" || s.NextTime != "" {
		t.Fatal("legacy backup status not disabled")
	}
}
