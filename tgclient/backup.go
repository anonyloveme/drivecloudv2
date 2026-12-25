package tgclient

import (
	"context"
	"errors"
	"telecloud/config"
	"telecloud/database"
)

// Legacy backups exposed the database and its decryption key in one Telegram
// document, and could silently include an inconsistent SQLite copy. Do not
// allow either a preexisting setting or a direct caller to re-enable them.
const BackupSafetyStatus = "disabled_unsafe_legacy"

var ErrBackupSafetyDisabled = errors.New(BackupSafetyStatus)

type BackupInfo struct {
	LastTime      string `json:"last_time"`
	NextTime      string `json:"next_time"`
	Status        string `json:"status"`
	IsRunning     bool   `json:"is_running"`
	SqliteOnly    bool   `json:"sqlite_only"`
	Enabled       bool   `json:"enabled"`
	SafeAvailable bool   `json:"safe_available"`
}

func GetBackupInfo() BackupInfo {
	// Do not label historical unverified backups as successful or expose
	// legacy-setting values. The scheduler is off regardless of old state.
	return BackupInfo{Status: BackupSafetyStatus, SqliteOnly: database.IsSQLite()}
}

func PerformBackup(_ context.Context, _ *config.Config) error { return ErrBackupSafetyDisabled }

// Deliberately no goroutine, timer, database write, or network call.
func StartBackupTask(_ context.Context, _ *config.Config) {}
