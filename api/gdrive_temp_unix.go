//go:build !windows

package api

import (
	"errors"
	"math"
	"os"

	"golang.org/x/sys/unix"
)

func driveTempFree(dir string) (int64, error) {
	st, err := os.Stat(dir)
	if err != nil || !st.IsDir() {
		return 0, errors.New("drive_temp_unavailable")
	}
	var s unix.Statfs_t
	if err = unix.Statfs(dir, &s); err != nil {
		return 0, err
	}
	blocks, blocksize := uint64(s.Bavail), uint64(s.Bsize)
	if blocksize != 0 && blocks > math.MaxInt64/blocksize {
		return math.MaxInt64, nil
	}
	return int64(blocks * blocksize), nil
}
