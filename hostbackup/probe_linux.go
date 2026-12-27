//go:build linux

package hostbackup

import (
	"os"
	"path/filepath"
	"syscall"
	"time"
)

func OpenProbe(db string) (*ProbeBinding, error) {
	if db == "" || os.Geteuid() == 0 {
		return nil, ErrDenied
	}
	p, e := filepath.Abs(db)
	if e != nil {
		return nil, ErrDenied
	}
	return newProbeBinding(p, func() ([]byte, error) {
		var s syscall.Statfs_t
		if !secureAncestors(proofDir, false) || syscall.Statfs(proofDir, &s) != nil || s.Flags&1 == 0 {
			return nil, ErrDenied
		}
		return fixedFile(proofDir, "probe.json")
	}, kernel{})
}

func (b *ProbeBinding) RootRedemption(challenge string) (Redemption, error) {
	if _, ok := b.Check(false); !ok {
		return Redemption{}, ErrDenied
	}
	var s syscall.Statfs_t
	if !secureAncestors(proofDir, false) || syscall.Statfs(proofDir, &s) != nil || s.Flags&1 == 0 {
		return Redemption{}, ErrDenied
	}
	raw, e := fixedFile(proofDir, "redemption.json")
	var rr Redemption
	if e != nil || !decode(raw, &rr) || !rr.Matches(b.ticket.Charge, challenge) || rr.At > time.Now().Unix() {
		return Redemption{}, ErrDenied
	}
	return rr, nil
}
