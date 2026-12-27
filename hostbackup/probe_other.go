//go:build !linux

package hostbackup

func OpenProbe(db string) (*ProbeBinding, error) { return nil, ErrDenied }

func (b *ProbeBinding) RootRedemption(challenge string) (Redemption, error) {
	return Redemption{}, ErrDenied
}
