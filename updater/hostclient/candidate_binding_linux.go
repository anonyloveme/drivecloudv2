//go:build linux

package hostclient

import (
	"context"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
)

// A clone pathname isn't a proof. Check all four roots are different inodes
// (including alternate bind mount aliases), plus immutable ELF and per-job
// controls. The transaction separately re-proves snapshot hashes + source seal.
func (p CandidatePlan) boundaryFiles(ctx context.Context, d *Docker) bool {
	if !p.inode() || !p.profileFiles(ctx, d) {
		return false
	}
	root := p.root()
	for _, path := range []string{root, filepath.Join(root, "snapshot"), filepath.Join(root, "artifact")} {
		if !trustedDirectory(path, 0, true) {
			return false
		}
	}
	dirs := []string{p.Original, filepath.Join(root, "snapshot", "backup"), filepath.Join(root, "snapshot", "trial"), filepath.Join(root, "snapshot", "candidate"), filepath.Join(root, "trial-control"), filepath.Join(root, "private-control")}
	var seen []os.FileInfo
	for i, path := range dirs {
		s, e := os.Lstat(path)
		if e != nil || !s.IsDir() {
			return false
		}
		u := s.Sys().(*syscall.Stat_t)
		if i >= 4 {
			if u.Uid != 0 || u.Gid != 65532 || s.Mode().Perm() != 0770 {
				return false
			}
		} else if u.Uid != 0 && u.Uid != 65532 {
			return false
		}
		for _, a := range seen {
			if os.SameFile(a, s) {
				return false
			}
		}
		seen = append(seen, s)
	}
	elf, e := os.Lstat(filepath.Join(root, "artifact", "telecloud"))
	if e != nil || !elf.Mode().IsRegular() || elf.Mode().Perm() != 0555 || elf.Size() != p.Bytes || elf.Sys().(*syscall.Stat_t).Uid != 0 || elf.Sys().(*syscall.Stat_t).Nlink != 1 {
		return false
	}
	return true
}
func (d *Docker) candidateBinding(ctx context.Context, p CandidatePin, s dcState) bool {
	if ctx == nil || ctx.Err() != nil || !s.Running || s.Pid < 2 || !p.Plan.boundaryFiles(ctx, d) {
		return false
	}
	pid := filepath.Join(d.proc, strconv.Itoa(s.Pid))
	if !p.Plan.profileRuntime(ctx, d, pid) {
		return false
	}
	expected := map[string]bool{}
	for _, m := range p.Plan.mounts() {
		host, e := os.Lstat(m.Source)
		if e != nil || host.Mode()&os.ModeSymlink != 0 {
			return false
		}
		live, e := os.Stat(filepath.Join(pid, "root", strings.TrimPrefix(m.Target, "/")))
		if e != nil || !os.SameFile(host, live) {
			return false
		}
		expected[m.Target] = m.ReadOnly
	}
	// Read the same SQLite inode via both host AND candidate view, including
	// WAL/SHM/journal where present. No database file content is read here.
	a, e := idsFrom(p.Plan.data())
	if e != nil {
		return false
	}
	b, e := idsFrom(filepath.Join(pid, "root", "app", "data"))
	if e != nil || a != b || a[0].Ino == 0 {
		return false
	}
	f, e := os.Open(filepath.Join(pid, "mountinfo"))
	if e != nil {
		return false
	}
	raw, e := io.ReadAll(io.LimitReader(f, 2<<20+1))
	f.Close()
	if e != nil || len(raw) > 2<<20 {
		return false
	}
	seen := map[string]bool{}
	for _, line := range strings.Split(string(raw), "\n") {
		if line == "" {
			continue
		}
		parts := strings.Fields(line)
		if len(parts) < 10 {
			return false
		}
		ro, ok := expected[parts[4]]
		if !ok {
			continue
		}
		opts := "," + parts[5] + ","
		if seen[parts[4]] || strings.Contains(opts, ",ro,") != ro || strings.Contains(opts, ",rw,") == ro {
			return false
		}
		seen[parts[4]] = true
	}
	return len(seen) == len(expected)
}
