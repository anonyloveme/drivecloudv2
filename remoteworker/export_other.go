//go:build !linux

package remoteworker

import "os"

// Production UDS client is Linux-only. These primitives permit local synthetic
// tests without claiming Windows ACL/link isolation.
func uniqueRegular(fi os.FileInfo) bool                 { return fi != nil && fi.Mode().IsRegular() }
func openExport(r *os.Root, p string) (*os.File, error) { return r.Open(p) }
