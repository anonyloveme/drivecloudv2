//go:build linux

package startup

import (
	"context"
	"fmt"
	"golang.org/x/sys/unix"
	"os"
	"path/filepath"
	"runtime"
	"syscall"
	b "telecloud/updatebridge"
	ad "telecloud/updater/admission"
	hc "telecloud/updater/hostclient"
	tx "telecloud/updater/transaction"
)

type Factory func(context.Context, *tx.DiskStore) (ad.Config, *hc.HostDriver, error)

func activatedEnv(pid int, get func(string) string) bool {
	return pid > 1 && get("LISTEN_PID") == fmt.Sprint(pid) &&
		get("LISTEN_FDS") == "1" && get("LISTEN_FDNAMES") == socketName
}

func checkListeningFD(fd int, fixedName string) error {
	var st unix.Stat_t
	if unix.Fstat(fd, &st) != nil || st.Mode&unix.S_IFMT != unix.S_IFSOCK || st.Uid != 0 {
		return errStartup
	}
	for opt, want := range map[int]int{unix.SO_DOMAIN: unix.AF_UNIX, unix.SO_TYPE: unix.SOCK_STREAM, unix.SO_ACCEPTCONN: 1} {
		got, e := unix.GetsockoptInt(fd, unix.SOL_SOCKET, opt)
		if e != nil || got != want {
			return errStartup
		}
	}
	addr, e := unix.Getsockname(fd)
	ux, ok := addr.(*unix.SockaddrUnix)
	if e != nil || !ok || ux.Name != fixedName {
		return errStartup
	}
	return nil
}

func checkSocketPath(fixedName string) error {
	if !filepath.IsAbs(fixedName) || filepath.Clean(fixedName) != fixedName {
		return errStartup
	}
	for p := fixedName; ; p = filepath.Dir(p) {
		info, e := os.Lstat(p)
		if e != nil {
			return errStartup
		}
		sys, ok := info.Sys().(*syscall.Stat_t)
		if !ok || sys.Uid != 0 {
			return errStartup
		}
		if p == fixedName {
			if info.Mode()&os.ModeSocket == 0 || info.Mode().Perm() != 0660 || sys.Gid != 65532 || sys.Nlink != 1 {
				return errStartup
			}
		} else if !info.IsDir() || info.Mode().Perm()&0022 != 0 {
			return errStartup
		}
		if p == "/" {
			break
		}
	}
	return nil
}

func activatedSocket() (*os.File, error) {
	if os.Geteuid() != 0 || runtime.GOARCH != "arm64" || !activatedEnv(os.Getpid(), os.Getenv) {
		return nil, errStartup
	}
	const fd = 3
	if checkListeningFD(fd, b.Socket) != nil || checkSocketPath(b.Socket) != nil {
		return nil, errStartup
	}
	unix.CloseOnExec(fd)
	// Do not pass activation identity onward to children of the service.
	for _, n := range []string{"LISTEN_PID", "LISTEN_FDS", "LISTEN_FDNAMES"} {
		if os.Unsetenv(n) != nil {
			return nil, errStartup
		}
	}
	return os.NewFile(fd, socketName), nil
}

func Run(ctx context.Context, factory Factory) error {
	if ctx == nil || ctx.Err() != nil || factory == nil {
		return errStartup
	}
	socket, e := activatedSocket()
	if e != nil {
		return errStartup
	}
	defer socket.Close()
	_, store, st, e := Open()
	if e != nil {
		return errStartup
	}
	defer store.Close()
	cfg, h, e := factory(ctx, store)
	if e != nil || h == nil || cfg.PolicyFile != PolicyFile || cfg.RateDir != AdmissionDir || cfg.Current == nil || cfg.AuthData == nil || cfg.AuthEvidence == nil {
		return errStartup
	}
	// For settled state, verify the actual signed live runtime before serving.
	// For a nonterminal durable job, the admission/lifecycle adapter may only
	// authorize status using its exact retained seal. Engine.Start rejects
	// such a state; do not resume or reopen the public gateway here.
	if st.AllowsNew() {
		i, e := cfg.Current(ctx)
		if e != nil || i != st.Installed {
			return errStartup
		}
	}
	s, e := ad.New(cfg, store, h)
	if e != nil {
		return errStartup
	}
	h.Fetch = s.FetchSelected
	return s.ServeActivated(ctx, socket)
}
