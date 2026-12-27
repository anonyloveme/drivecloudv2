//go:build linux

package releaseprobe

import (
	"bufio"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"golang.org/x/sys/unix"
	"io"
	"net"
	"os"
	"os/signal"
	"syscall"
	"telecloud/migration"
	"telecloud/stageguard"
	"time"
)

const data = "/app/data"
const socket = "/app/control/trial.sock"

func shape() (uint64, uint64, error) {
	if os.Geteuid() != 65532 || os.Getegid() != 65532 || stageguard.ValidatePlatformAndControlDir() != nil {
		return 0, 0, Err
	}
	for _, p := range []string{"/", data} {
		var f unix.Statfs_t
		if unix.Statfs(p, &f) != nil || f.Flags&unix.ST_RDONLY == 0 {
			return 0, 0, Err
		}
	}
	s, e := os.Lstat(data)
	if e != nil || !s.IsDir() {
		return 0, 0, Err
	}
	st := s.Sys().(*syscall.Stat_t)
	netif, e := net.Interfaces()
	if e != nil || len(netif) != 1 || netif[0].Flags&net.FlagLoopback == 0 {
		return 0, 0, Err
	}
	for _, p := range []string{"/run/docker.sock", "/run/drive-worker", "/app/worker-export"} {
		if _, e := os.Lstat(p); !os.IsNotExist(e) {
			return 0, 0, Err
		}
	}
	for i, n := range []string{"database.db", "database.db-wal", "database.db-shm", "database.db-journal"} {
		f, e := os.Lstat(data + "/" + n)
		if i > 0 && os.IsNotExist(e) {
			continue
		}
		if e != nil || !f.Mode().IsRegular() || f.Sys().(*syscall.Stat_t).Nlink != 1 || f.Sys().(*syscall.Stat_t).Dev != st.Dev {
			return 0, 0, Err
		}
	}
	return uint64(st.Dev), st.Ino, nil
}
func root(c *net.UnixConn) bool {
	r, e := c.SyscallConn()
	if e != nil {
		return false
	}
	ok := false
	e = r.Control(func(fd uintptr) {
		v, e := unix.GetsockoptUcred(int(fd), unix.SOL_SOCKET, unix.SO_PEERCRED)
		ok = e == nil && v != nil && v.Uid == 0 && v.Gid == 0
	})
	return e == nil && ok
}
func currentSHA() (string, error) {
	f, e := os.Open("/proc/self/exe")
	if e != nil {
		return "", Err
	}
	defer f.Close()
	s, e := f.Stat()
	if e != nil || !s.Mode().IsRegular() || s.Size() < 64 || s.Size() > 256<<20 {
		return "", Err
	}
	h := sha256.New()
	n, e := io.Copy(h, io.LimitReader(f, s.Size()+1))
	if e != nil || n != s.Size() {
		return "", Err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}
func Run(commit, loginSHA string, assets func() bool) error {
	if !valid(commit, 40) || !valid(loginSHA, 64) || assets == nil || !assets() {
		return Err
	}
	if _, _, e := shape(); e != nil {
		return Err
	}
	if _, e := os.Lstat(socket); !os.IsNotExist(e) {
		return Err
	}
	sha, e := currentSHA()
	if e != nil {
		return e
	}
	l, e := net.ListenUnix("unix", &net.UnixAddr{Name: socket, Net: "unix"})
	if e != nil {
		return Err
	}
	l.SetUnlinkOnClose(false)
	defer l.Close()
	s, e := os.Lstat(socket)
	if e != nil || os.Chmod(socket, 0660) != nil {
		return Err
	}
	defer func() {
		f, e := os.Lstat(socket)
		if e == nil && os.SameFile(f, s) {
			os.Remove(socket)
		}
	}()
	ctx, cancel := signal.NotifyContext(context.Background(), syscall.SIGTERM, syscall.SIGINT)
	defer cancel()
	go func() { <-ctx.Done(); l.Close() }()
	for {
		c, e := l.AcceptUnix()
		if e != nil {
			if ctx.Err() != nil {
				return nil
			}
			return Err
		}
		func() {
			defer c.Close()
			if !root(c) {
				return
			}
			c.SetDeadline(time.Now().Add(30 * time.Second))
			rd := bufio.NewReaderSize(c, 1025)
			b, e := rd.ReadSlice('\n')
			if e != nil {
				return
			}
			q, e := Decode(b[:len(b)-1])
			if e != nil || q.ArtifactSHA != sha {
				return
			}
			pc, end := context.WithTimeout(ctx, 24*time.Second)
			defer end()
			dev, ino, e := shape()
			if e != nil || CheckDB(pc, data+"/database.db") != nil || pc.Err() != nil {
				return
			}
			d2, i2, e := shape()
			if e != nil || d2 != dev || i2 != ino {
				return
			}
			out, _ := json.Marshal(Response{1, true, q.Job, sha, q.SnapshotSHA, q.Nonce, commit, migration.Digest(), loginSHA, dev, ino})
			_, _ = c.Write(append(out, '\n'))
		}()
	}
}
