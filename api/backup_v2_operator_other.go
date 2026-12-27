//go:build !linux

package api

import (
	"context"
	"telecloud/config"
)

type PrivateBackupOperator struct{}

func StartPrivateBackupOperator(context.Context, *config.Config, *SecureBackupRuntimeRef, func() bool) (*PrivateBackupOperator, error) {
	return nil, nil
}
func (*PrivateBackupOperator) Close()                     {}
func (*PrivateBackupOperator) Wait(context.Context) error { return nil }
