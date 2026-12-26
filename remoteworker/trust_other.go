//go:build !linux

package remoteworker

import (
	"net"
	"os"
)

func trustedControlParents(string) bool          { return false }
func trustedBrokerSocket(os.FileInfo) bool       { return false }
func trustedTokenFile(os.FileInfo, uint32) bool  { return false }
func trustedExportRoot(string, os.FileInfo) bool { return false }
func verifyBrokerPeer(net.Conn, uint32) bool     { return false }

func openTrustedToken(path string) (*os.File, error) { return os.Open(path) }
