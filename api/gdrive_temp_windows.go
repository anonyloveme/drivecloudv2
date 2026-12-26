//go:build windows

package api

import (
	"errors"
	"math"
	"os"

	"golang.org/x/sys/windows"
)

func driveTempFree(dir string) (int64, error) {
	st, err := os.Stat(dir)
	if err != nil || !st.IsDir() {
		return 0, errors.New("drive_temp_unavailable")
	}
	ptr, err := windows.UTF16PtrFromString(dir)
	if err != nil {
		return 0, err
	}
	var free uint64
	if err = windows.GetDiskFreeSpaceEx(ptr, &free, nil, nil); err != nil {
		return 0, err
	}
	if free > math.MaxInt64 {
		return math.MaxInt64, nil
	}
	return int64(free), nil
}
