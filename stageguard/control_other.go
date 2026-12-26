//go:build !linux

package stageguard

import (
	"context"
	"errors"
)

type ControlServer struct{}

func ValidatePlatformAndControlDir() error { return errors.New("stage_guard_linux_only") }
func StartControl(context.Context, *Gate) (*ControlServer, error) {
	return nil, errors.New("stage_guard_linux_only")
}
func (*ControlServer) Close()                     {}
func (*ControlServer) Wait(context.Context) error { return nil }
