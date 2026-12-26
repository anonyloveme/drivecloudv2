//go:build !linux

package tgclient

import "os"

func guardedSourceRegular(fi os.FileInfo) bool        { return fi != nil && fi.Mode().IsRegular() }
func openGuardedSource(path string) (*os.File, error) { return os.Open(path) }
