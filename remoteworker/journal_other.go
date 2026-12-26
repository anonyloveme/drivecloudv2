//go:build !linux

package remoteworker

import "os"

// Synthetic tests only. Production worker requires Linux UDS and attestation.
func ledgerDirectory(fi os.FileInfo) bool {
	return fi != nil && fi.IsDir() && fi.Mode()&os.ModeSymlink == 0
}
func ledgerFile(fi os.FileInfo) bool                           { return fi != nil && fi.Mode().IsRegular() }
func lockJournal(*os.File) error                               { return nil }
func openJournalRecord(r *os.Root, p string) (*os.File, error) { return r.Open(p) }
func syncJournalDir(*os.Root) error                            { return nil }

func openJournalLock(r *os.Root) (*os.File, error) {
	return r.OpenFile(".lock", os.O_RDWR|os.O_CREATE, 0600)
}
