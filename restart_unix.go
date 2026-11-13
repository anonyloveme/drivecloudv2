//go:build !windows

package main

import "syscall"

// detachedProcAttr trên Unix: Setsid tách process khỏi session/terminal cha
// để nó không bị SIGHUP khi terminal đóng.
func detachedProcAttr() *syscall.SysProcAttr {
	return &syscall.SysProcAttr{Setsid: true}
}
