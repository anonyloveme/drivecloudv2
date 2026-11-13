//go:build windows

package main

import "syscall"

// detachedProcAttr tạo process con tách rời khỏi process cha trên Windows.
// DETACHED_PROCESS (0x00000008) giúp process sống tiếp sau khi cha exit.
func detachedProcAttr() *syscall.SysProcAttr {
	return &syscall.SysProcAttr{HideWindow: false, CreationFlags: 0x00000008}
}
