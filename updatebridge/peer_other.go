//go:build !linux

package updatebridge

import (
	"context"
	"net"
)

func DialRoot(context.Context) (net.Conn, error) { return nil, ErrUnavailable }
func IsAppPeer(*net.UnixConn, uint32) bool       { return false }
