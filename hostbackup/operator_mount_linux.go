//go:build linux

package hostbackup

import "syscall"

func OperatorMountReady() bool {
	var s syscall.Statfs_t
	return secureAncestors(proofDir, false) && syscall.Statfs(proofDir, &s) == nil && s.Flags&1 != 0
}
