//go:build !linux

package api

import "os"

// The production broker refuses non-Linux. These helpers only support synthetic
// tests on a non-Linux development computer; they do not attest NTFS ACLs.
func cookieDirectorySafe(fi os.FileInfo, _ bool) bool {
	return fi != nil && fi.IsDir() && fi.Mode()&os.ModeSymlink == 0
}
func cookieFileSafe(fi os.FileInfo) bool                       { return fi != nil && fi.Mode().IsRegular() }
func openCookieFile(r *os.Root, name string) (*os.File, error) { return r.Open(name) }
