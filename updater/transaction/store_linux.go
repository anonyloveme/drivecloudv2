//go:build linux

package transaction

import (
	"bytes"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"

	"strings"
	"sync"
	"sync/atomic"
	"syscall"
)

// DiskStore is for a dedicated root-owned 0700 local filesystem directory.
// It does not create parents, follow a symlink to root, erase history, clear
// "stale" reservations or trust a symlink/latest pointer. No network FS.
type DiskStore struct {
	root *os.Root
	dir  *os.File
	uid  uint32
	held atomic.Bool
}
type record struct {
	Prev  string
	State State
}

func flagDir(p string, uid uint32, dir bool) bool {
	st, e := os.Lstat(p)
	return e == nil && modeOK(st, uid, dir)
}
func modeOK(st os.FileInfo, uid uint32, dir bool) bool {
	v, ok := st.Sys().(*syscall.Stat_t)
	if !ok || v.Uid != uid || st.Mode()&(os.ModeSymlink|os.ModeSetuid|os.ModeSetgid|os.ModeSticky) != 0 {
		return false
	}
	if dir {
		return st.IsDir() && st.Mode().Perm() == 0700
	}
	return st.Mode().IsRegular() && (st.Mode().Perm() == 0600 || st.Mode().Perm() == 0400)
}
func OpenDiskStore(path string) (*DiskStore, error) {
	if os.Geteuid() != 0 {
		return nil, ErrState
	}
	return openStore(path, 0)
}
func openStore(path string, uid uint32) (*DiskStore, error) {
	if !filepath.IsAbs(path) || filepath.Clean(path) != path || !flagDir(path, uid, true) {
		return nil, ErrState
	}
	// Reject writable/untrusted or symlinked ancestors in production. For tests
	// an explicitly selected non-production fixture may be under the temp root.
	if uid == 0 {
		for p := filepath.Dir(path); ; p = filepath.Dir(p) {
			s, e := os.Lstat(p)
			if e != nil || !s.IsDir() || s.Mode().Perm()&0022 != 0 || s.Sys().(*syscall.Stat_t).Uid != 0 {
				return nil, ErrState
			}
			if p == "/" {
				break
			}
		}
	}
	d, e := os.Open(path)
	if e != nil {
		return nil, ErrState
	}
	r, e := os.OpenRoot(path)
	if e != nil {
		d.Close()
		return nil, ErrState
	}
	x, xe := d.Stat()
	y, ye := r.Stat(".")
	z, ze := os.Lstat(path)
	if xe != nil || ye != nil || ze != nil || !modeOK(x, uid, true) || !os.SameFile(x, y) || !os.SameFile(x, z) {
		r.Close()
		d.Close()
		return nil, ErrState
	}
	return &DiskStore{root: r, dir: d, uid: uid}, nil
}
func (s *DiskStore) Close() error {
	if s.held.Load() {
		return ErrBusy
	}
	return errors.Join(s.root.Close(), s.dir.Close())
}
func (s *DiskStore) Lock() (func(), error) {
	// flock is tied to the open file description, so guard reentrancy on this
	// instance, as well as independent instances/processes using flock below.
	if !s.held.CompareAndSwap(false, true) {
		return nil, ErrBusy
	}
	if e := syscall.Flock(int(s.dir.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); e != nil {
		s.held.Store(false)
		return nil, ErrBusy
	}
	var once sync.Once
	return func() { once.Do(func() { syscall.Flock(int(s.dir.Fd()), syscall.LOCK_UN); s.held.Store(false) }) }, nil
}
func name(n uint64) string { return fmt.Sprintf("state-%020d.json", n) }
func (s *DiskStore) read(name string) (record, error) {
	var r record
	st, e := s.root.Lstat(name)
	if e != nil || !modeOK(st, s.uid, false) || st.Size() < 2 || st.Size() > 16384 {
		return r, ErrState
	}
	f, e := s.root.Open(name)
	if e != nil {
		return r, ErrState
	}
	defer f.Close()
	ost, e := f.Stat()
	if e != nil || !os.SameFile(st, ost) {
		return r, ErrState
	}
	b, e := io.ReadAll(io.LimitReader(f, 16385))
	if e != nil || int64(len(b)) != st.Size() {
		return r, ErrState
	}
	dec := json.NewDecoder(bytes.NewReader(b))
	dec.DisallowUnknownFields()
	if dec.Decode(&r) != nil || dec.Decode(&struct{}{}) != io.EOF || !r.State.valid() {
		return r, ErrState
	}
	canonical, e := json.Marshal(r)
	if e != nil || !bytes.Equal(canonical, b) {
		return r, ErrState
	}
	return r, nil
}

// latest validates the immutable sequence (including transition and hash
// chain). An incomplete .tmp-* from a crash is not a published state.
func (s *DiskStore) latest() (record, bool, error) {
	var prev record
	f, e := s.root.Open(".")
	if e != nil {
		return prev, false, ErrState
	}
	defer f.Close()
	names, e := f.Readdirnames(65537)
	if e != nil && e != io.EOF {
		return prev, false, ErrState
	}
	if len(names) > 65536 {
		return prev, false, ErrState
	}
	sort.Strings(names)
	var n uint64
	last := ""
	for _, nm := range names {
		if strings.HasPrefix(nm, ".tmp-") && len(nm) == 37 && hex32.MatchString(nm[5:]) {
			continue
		}
		n++
		if nm != name(n) {
			return prev, false, ErrState
		}
		row, e := s.read(nm)
		if e != nil || row.State.Revision != n || row.Prev != last {
			return prev, false, ErrState
		}
		if n == 1 {
			if row.State.Job != nil {
				return prev, false, ErrState
			}
		} else if !legal(prev.State, row.State) {
			return prev, false, ErrState
		}
		last = digest(row)
		prev = row
	}
	return prev, n > 0, nil
}
func (s *DiskStore) Load() (State, error) {
	row, ok, e := s.latest()
	if e != nil || !ok {
		return State{}, ErrState
	}
	return row.State, nil
}
func (s *DiskStore) Initialize(i Identity) error {
	if !i.Valid() {
		return ErrState
	}
	unlock, e := s.Lock()
	if e != nil {
		return e
	}
	defer unlock()
	_, exists, e := s.latest()
	if e != nil || exists {
		return ErrState
	}
	return s.Save(State{Format: 1, Revision: 1, Installed: i, Highest: i})
}
func (s *DiskStore) Save(st State) error {
	if !s.held.Load() || !st.valid() {
		return ErrState
	}
	prev, yes, e := s.latest()
	if e != nil {
		return ErrState
	}
	p := ""
	if yes {
		if !legal(prev.State, st) {
			return ErrState
		}
		p = digest(prev)
	} else if st.Revision != 1 || st.Job != nil {
		return ErrState
	}
	var b [16]byte
	if _, e = rand.Read(b[:]); e != nil {
		return ErrState
	}
	tmp := ".tmp-" + hex.EncodeToString(b[:])
	f, e := s.root.OpenFile(tmp, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if e != nil {
		return ErrState
	}
	defer s.root.Remove(tmp)
	raw, e := json.Marshal(record{Prev: p, State: st})
	if e != nil {
		f.Close()
		return ErrState
	}
	if n, e := f.Write(raw); e != nil || n != len(raw) {
		f.Close()
		return ErrState
	}
	if e = f.Chmod(0400); e != nil {
		f.Close()
		return ErrState
	}
	if e = f.Sync(); e != nil {
		f.Close()
		return ErrState
	}
	if e = f.Close(); e != nil {
		return ErrState
	}
	// Link is NOREPLACE. Snapshot/side-effect calls start only after directory
	// fsync, so a crash can never legitimize an unjournaled write transition.
	if e = s.root.Link(tmp, name(st.Revision)); e != nil {
		return ErrState
	}
	if e = s.dir.Sync(); e != nil {
		return ErrState
	}
	return nil
}

var _ Store = (*DiskStore)(nil)
