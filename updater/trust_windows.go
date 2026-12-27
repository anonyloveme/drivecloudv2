//go:build windows

package updater

import (
	"os"
	"syscall"
)

func reparse(info os.FileInfo) bool {
	attrs, ok := info.Sys().(*syscall.Win32FileAttributeData)
	return !ok || attrs.FileAttributes&syscall.FILE_ATTRIBUTE_REPARSE_POINT != 0
}

// Windows is a fixture environment only. Do not trust a path/ACL for a
// production updater on this OS without a separate containment review.
func trustedPolicyPath(string) bool          { return false }
func privateStateDir(info os.FileInfo) bool  { return info.IsDir() && !reparse(info) }
func privateStateFile(info os.FileInfo) bool { return info.Mode().IsRegular() && !reparse(info) }

func trustedStateAncestors(path string) bool { return true }
