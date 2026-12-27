//go:build linux

package updatebridge

import (
	"context"
	"net"
)

// ServeAppPeer is the production host listener's entry. It obtains peer UID
// from the accepted socket, never from framed JSON or app-supplied metadata.
func ServeAppPeer(ctx context.Context, c *net.UnixConn, appUID uint32, svc Service) {
	if c == nil {
		return
	}
	ServeOne(ctx, c, IsAppPeer(c, appUID), svc)
}
