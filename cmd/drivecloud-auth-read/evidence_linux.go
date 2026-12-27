//go:build linux

package main

import (
	"golang.org/x/sys/unix"
	"os"
	"telecloud/updater/authevidence"
)

func verifyEvidence(r leaseRequest) bool {
	if os.Geteuid() != 65532 || os.Getegid() != 65532 || unix.Prctl(unix.PR_SET_NO_NEW_PRIVS, 1, 0, 0, 0) != nil {
		return false
	}
	expected := r.Source("/evidence")
	if !expected.Valid() || r.Stopped && r.Reauth {
		return false
	}
	var fs unix.Statfs_t
	if unix.Statfs("/evidence", &fs) != nil || fs.Flags&unix.ST_RDONLY == 0 {
		return false
	}
	got, e := authevidence.Capture("/evidence", r.Name, r.Stopped)
	if e != nil || got != expected {
		return false
	}
	return unix.Statfs("/evidence", &fs) == nil && fs.Flags&unix.ST_RDONLY != 0
}
