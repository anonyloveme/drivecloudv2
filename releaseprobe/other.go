//go:build !linux

package releaseprobe

func Run(string, string, func() bool) error { return Err }
