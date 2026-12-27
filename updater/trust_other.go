//go:build !windows && !linux

package updater

import "os"

func reparse(info os.FileInfo) bool {
	return info.Mode()&os.ModeSymlink != 0 || info.Mode()&os.ModeIrregular != 0
}
func trustedPolicyPath(string) bool { return false }
func privateStateDir(info os.FileInfo) bool {
	return info.IsDir() && !reparse(info) && info.Mode().Perm()&0077 == 0
}
func privateStateFile(info os.FileInfo) bool {
	return info.Mode().IsRegular() && !reparse(info) && info.Mode().Perm()&0077 == 0
}

func trustedStateAncestors(path string) bool { return true }
