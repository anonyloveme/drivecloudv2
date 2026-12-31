//go:build !linux

package hosttransition

import "context"

// Recovery host prerequisite is Linux ARM64 only.
type HostAuthority struct{}

func (*HostAuthority) RequireHost(context.Context, GatePoint) error { return errRefused }
