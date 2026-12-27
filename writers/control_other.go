//go:build !linux

package writers

import (
	"context"
	"errors"
	"os"
)

func InitFromEnv() error {
	if os.Getenv("DRIVE_WRITER_CONTROL") != "" {
		return errors.New("writer_control_requires_linux")
	}
	return nil
}
func StartControl(context.Context) error { return nil }
