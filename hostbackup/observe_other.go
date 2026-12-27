//go:build !linux

package hostbackup

func Open(db string) (*Bound, error) { return nil, ErrDenied }
