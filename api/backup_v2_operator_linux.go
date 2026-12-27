//go:build linux

package api

import (
	"context"
	"encoding/json"
	"errors"
	"golang.org/x/sys/unix"
	"net"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"syscall"
	"telecloud/backupv2"
	"telecloud/backupwire"
	"telecloud/config"
	"telecloud/hostbackup"
	"telecloud/tgclient"
	"telecloud/writers"
	"time"
)

const backupOperatorSocket = "/app/control/backup-operator.sock"

var errPrivateBackup = errors.New("private backup operator unavailable")

type PrivateBackupOperator struct {
	l      *net.UnixListener
	id     os.FileInfo
	cancel context.CancelFunc
	once   sync.Once
	wg     sync.WaitGroup
}

func backupControlDir() bool {
	const dir = "/app/control"
	if os.Geteuid() != 65532 || os.Getegid() != 65532 {
		return false
	}
	st, e := os.Lstat(dir)
	if e != nil || !st.IsDir() || st.Mode().Perm() != 0770 {
		return false
	}
	u := st.Sys().(*syscall.Stat_t)
	if u.Uid != 0 || u.Gid != 65532 {
		return false
	}
	for a := filepath.Dir(dir); ; a = filepath.Dir(a) {
		z, e := os.Lstat(a)
		if e != nil || !z.IsDir() || z.Mode().Perm()&0022 != 0 || z.Sys().(*syscall.Stat_t).Uid != 0 {
			return false
		}
		if a == "/" {
			break
		}
	}
	return true
}
func StartPrivateBackupOperator(app context.Context, cfg *config.Config, r *SecureBackupRuntimeRef, promoted func() bool) (*PrivateBackupOperator, error) {
	if os.Getenv("DRIVECLOUD_BACKUP_V2_ENROLLMENT") != "1" {
		return nil, nil
	}
	if app == nil || app.Err() != nil || cfg == nil || r == nil || promoted == nil || !backupControlDir() || !hostbackup.OperatorMountReady() {
		return nil, errPrivateBackup
	}
	if _, e := os.Lstat(backupOperatorSocket); !os.IsNotExist(e) {
		return nil, errPrivateBackup
	}
	l, e := net.ListenUnix("unix", &net.UnixAddr{Name: backupOperatorSocket, Net: "unix"})
	if e != nil {
		return nil, errPrivateBackup
	}
	l.SetUnlinkOnClose(false)
	fi, e := os.Lstat(backupOperatorSocket)
	if e != nil || fi.Mode()&os.ModeSocket == 0 {
		l.Close()
		return nil, errPrivateBackup
	}
	ctx, cancel := context.WithCancel(app)
	srv := &PrivateBackupOperator{l: l, id: fi, cancel: cancel}
	if unix.Fchmodat(unix.AT_FDCWD, backupOperatorSocket, 0660, unix.AT_SYMLINK_NOFOLLOW) != nil {
		srv.Close()
		return nil, errPrivateBackup
	}
	st, checkErr := os.Lstat(backupOperatorSocket)
	if checkErr != nil || !os.SameFile(fi, st) || st.Mode().Perm() != 0660 {
		srv.Close()
		return nil, errPrivateBackup
	}
	var armed atomic.Bool
	// One connection at a time. Connections and proofs are cancelled on shutdown.
	srv.wg.Add(1)
	go func() {
		defer srv.wg.Done()
		for {
			c, e := l.AcceptUnix()
			if e != nil {
				return
			}
			func() {
				defer c.Close()
				if !backupwire.RootPeer(c) {
					return
				}
				cc, stop := context.WithTimeout(ctx, 8*time.Minute)
				defer stop()
				deadline, _ := cc.Deadline()
				c.SetDeadline(deadline)
				closeOnCancel := context.AfterFunc(cc, func() { c.Close() })
				defer closeOnCancel()
				guard := func() bool {
					i, e := os.Lstat(backupOperatorSocket)
					return cc.Err() == nil && e == nil && os.SameFile(fi, i) && promoted()
				}
				acts := backupwire.Actions{Inspect: func(x context.Context) (hostbackup.ScopeStamp, error) {
					var z hostbackup.ScopeStamp
					if !guard() {
						return z, errPrivateBackup
					}
					a, k, p, e := tgclient.ExistingBackupLocalScope(cfg)
					if e != nil {
						return z, errPrivateBackup
					}
					key, pref, e := backupv2.ReadContinuity(x, filepath.Dir(cfg.DatabasePath))
					if e != nil || !guard() {
						return z, errPrivateBackup
					}
					a2, k2, p2, e := tgclient.ExistingBackupLocalScope(cfg)
					if e != nil || a != a2 || k != k2 || p != p2 {
						return z, errPrivateBackup
					}
					return hostbackup.ScopeStamp{Account: a, Peer: p, Kind: k, OwnerKeySHA: key, PreferenceSHA: pref}, nil
				},
					State: func() string {
						if armed.Load() {
							return "armed"
						}
						return "ready"
					},
					Arm: func(context.Context) error {
						if armed.Load() {
							return nil
						}
						if !guard() || !writers.Admitted() {
							return errPrivateBackup
						}
						if e := r.ArmBackupHostAfterPromotion(); e != nil {
							return e
						}
						armed.Store(true)
						return nil
					},
					Probe: func(x context.Context, cb backupwire.Redeem) (json.RawMessage, error) {
						if armed.Load() || !guard() || !writers.Admitted() {
							return nil, errPrivateBackup
						}
						pr, e := RunBackupSyntheticOnce(x, cfg, ProbeRedeemer(cb))
						if e != nil {
							return nil, e
						}
						return json.Marshal(pr)
					}}
				_ = backupwire.Serve(cc, c, guard, acts)
			}()
		}
	}()
	go func() { <-ctx.Done(); srv.Close() }()
	return srv, nil
}
func (s *PrivateBackupOperator) Close() {
	if s == nil {
		return
	}
	s.once.Do(func() {
		s.cancel()
		s.l.Close()
		if st, e := os.Lstat(backupOperatorSocket); e == nil && os.SameFile(s.id, st) {
			os.Remove(backupOperatorSocket)
		}
	})
}
func (s *PrivateBackupOperator) Wait(ctx context.Context) error {
	if s == nil {
		return nil
	}
	d := make(chan struct{})
	go func() { s.wg.Wait(); close(d) }()
	select {
	case <-d:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}
