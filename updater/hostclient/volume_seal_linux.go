//go:build linux

package hostclient

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
)

type mountPoint struct{ dev, root, at string }

func boundedText(path string, n int64) (string, error) {
	f, e := os.Open(path)
	if e != nil {
		return "", e
	}
	defer f.Close()
	b, e := io.ReadAll(io.LimitReader(f, n+1))
	if e != nil || int64(len(b)) > n {
		return "", ErrRuntime
	}
	return string(b), nil
}
func mountPath(s string) (string, error) {
	var b strings.Builder
	for j := 0; j < len(s); j++ {
		if s[j] != '\\' {
			b.WriteByte(s[j])
			continue
		}
		if j+3 >= len(s) {
			return "", ErrRuntime
		}
		switch s[j+1 : j+4] {
		case "040":
			b.WriteByte(' ')
		case "011":
			b.WriteByte('\t')
		case "012":
			b.WriteByte('\n')
		case "134":
			b.WriteByte('\\')
		default:
			return "", ErrRuntime
		}
		j += 3
	}
	s = b.String()
	if !filepath.IsAbs(s) || filepath.Clean(s) != s {
		return "", ErrRuntime
	}
	return s, nil
}
// KernelMountRoot retains a canonical nsfs network-namespace handle as an opaque
// non-path root only for the actual kernel nsfs representation. All normal
// mount roots keep the original absolute/path checks. No row or mount ID is
// dropped, and projection of an opaque handle to filesystem backing is invalid.
func KernelMountRoot(a []string) (string, error) {
 if len(a) < 10 { return "", ErrRuntime }
 if root, e := mountPath(a[3]); e == nil { return root, nil }
 sep := -1
 for i := 6; i < len(a); i++ { if a[i] == "-" { if sep != -1 { return "", ErrRuntime }; sep=i } }
 if sep < 6 || len(a) != sep+4 || a[sep+1] != "nsfs" { return "", ErrRuntime }
 raw := a[3]
 if !strings.HasPrefix(raw,"net:[") || !strings.HasSuffix(raw,"]") { return "", ErrRuntime }
 digits := raw[5:len(raw)-1]
 n, e := strconv.ParseUint(digits,10,64)
 if e != nil || n==0 || strconv.FormatUint(n,10) != digits { return "", ErrRuntime }
 return raw,nil
}
// ObserveKernelMountKind refuses a device claimed as both a path-backed
// filesystem and a namespace handle; metadata-only inventory remains strict.
func ObserveKernelMountKind(kinds map[string]bool, dev, root string) error {
 path := filepath.IsAbs(root)
 if prior,ok:=kinds[dev]; ok && prior!=path { return ErrRuntime }
 kinds[dev]=path
 return nil
}
func liveMounts() (map[string]mountPoint, error) {
	s, e := boundedText("/proc/self/mountinfo", 4<<20)
	if e != nil {
		return nil, e
	}
	out := map[string]mountPoint{}
	kinds := map[string]bool{}
	for _, l := range strings.Split(strings.TrimSuffix(s, "\n"), "\n") {
		a := strings.Fields(l)
		if len(a) < 10 || len(out) > 65536 {
			return nil, ErrRuntime
		}
		if _, ok := out[a[0]]; ok {
			return nil, ErrRuntime
		}
		root, e := KernelMountRoot(a)
		if e != nil {
			return nil, e
		}
		at, e := mountPath(a[4])
		if e != nil {
			return nil, e
		}
		if e := ObserveKernelMountKind(kinds, a[2], root); e != nil { return nil, e }
		out[a[0]] = mountPoint{a[2], root, at}
	}
	return out, nil
}
func kernelPath(path string, m map[string]mountPoint) (string, string, error) {
	real, e := filepath.EvalSymlinks(path)
	if e != nil {
		return "", "", ErrRuntime
	}
	fd, e := syscall.Open(real, 0x200000|syscall.O_NOFOLLOW|syscall.O_CLOEXEC, 0)
	if e != nil {
		return "", "", ErrRuntime
	}
	defer syscall.Close(fd)
	s, e := boundedText("/proc/self/fdinfo/"+strconv.Itoa(fd), 4096)
	if e != nil {
		return "", "", ErrRuntime
	}
	found := false
	var part mountPoint
	for _, l := range strings.Split(s, "\n") {
		if strings.HasPrefix(l, "mnt_id:") {
			if found {
				return "", "", ErrRuntime
			}
			part, found = m[strings.TrimSpace(strings.TrimPrefix(l, "mnt_id:"))]
			if !found {
				return "", "", ErrRuntime
			}
		}
	}
	if !found || !filepath.IsAbs(part.root) {
		return "", "", ErrRuntime
	}
	suffix, e := filepath.Rel(part.at, real)
	if e != nil || suffix == ".." || strings.HasPrefix(suffix, "../") {
		return "", "", ErrRuntime
	}
	return part.dev, filepath.Join(part.root, suffix), nil
}
func (d *Docker) mountAliases(ctx context.Context, b RuntimeBinding) error {
	if d.MountProjectionProvider != nil { return d.projectedMountAliases(ctx,b.Run.CID,b.Data.Path,"exited",&b.Data,false,false) }
	mounts, e := liveMounts()
	if e != nil {
		return e
	}
	rootDev, root, e := kernelPath(b.Data.Path, mounts)
	if e != nil {
		return e
	}
	raw, e := d.req(ctx, "GET", "/v1.41/containers/json?all=1", 200, 4<<20, nil)
	if e != nil {
		return e
	}
	raw, e = d.resolveListVolumeSources(ctx, raw)
	if e != nil { return e }
	var rows []struct {
		ID, State string
		Mounts    []dcMount
	}
	if json.Unmarshal(raw, &rows) != nil || len(rows) > 1024 {
		return ErrRuntime
	}
	seen := false
	for _, v := range rows {
		if !hexID.MatchString(v.ID) {
			return ErrRuntime
		}
		if v.ID == b.Run.CID {
			if seen || v.State != "exited" {
				return ErrRuntime
			}
			seen = true
			continue
		}
		switch v.State {
		case "exited", "created":
			continue
		case "running", "paused", "restarting", "removing", "dead":
		default:
			return ErrRuntime
		}
		for _, m := range v.Mounts {
			if m.Type == "tmpfs" {
				continue
			}
			if !filepath.IsAbs(m.Source) || filepath.Clean(m.Source) != m.Source {
				return ErrRuntime
			}
			dev, p, e := kernelPath(m.Source, mounts)
			if e != nil || (dev == rootDev && overlaps(root, p)) {
				return ErrRuntime
			}
		}
	}
	if !seen {
		return ErrRuntime
	}
	return nil
}
func linuxDev(a, b uint64) uint64 {
	return (a&0xfff)<<8 | (a&0xfffff000)<<32 | (b & 0xff) | (b&0xffffff00)<<12
}
func sharedMap(line string, set map[FileID]bool) (bool, error) {
	v := strings.Fields(line)
	if len(v) < 5 || len(v[1]) != 4 {
		return false, ErrRuntime
	}
	if v[1][1] != 'w' || v[1][3] != 's' || v[4] == "0" {
		return false, nil
	}
	ab := strings.Split(v[3], ":")
	if len(ab) != 2 {
		return false, ErrRuntime
	}
	a, e1 := strconv.ParseUint(ab[0], 16, 32)
	b, e2 := strconv.ParseUint(ab[1], 16, 32)
	i, e3 := strconv.ParseUint(v[4], 10, 64)
	if e1 != nil || e2 != nil || e3 != nil {
		return false, ErrRuntime
	}
	return set[FileID{linuxDev(a, b), i}], nil
}
func vanished(e error) bool { return os.IsNotExist(e) || errors.Is(e, syscall.ESRCH) }
func scanProcess(pid string, set map[FileID]bool) error {
	base := "/proc/" + pid
	ff, e := os.ReadDir(base + "/fd")
	if vanished(e) {
		return nil
	}
	if e != nil || len(ff) > 131072 {
		return ErrRuntime
	}
	for _, f := range ff {
		p := base + "/fd/" + f.Name()
		st, e := os.Stat(p)
		if vanished(e) {
			continue
		}
		if e != nil {
			return ErrRuntime
		}
		u := st.Sys().(*syscall.Stat_t)
		if !set[FileID{uint64(u.Dev), u.Ino}] {
			continue
		}
		info, e := boundedText(base+"/fdinfo/"+f.Name(), 64<<10)
		if vanished(e) {
			continue
		}
		if e != nil {
			return ErrRuntime
		}
		ok := false
		for _, v := range strings.Split(info, "\n") {
			if strings.HasPrefix(v, "flags:") {
				n, e := strconv.ParseUint(strings.TrimSpace(strings.TrimPrefix(v, "flags:")), 8, 64)
				if e != nil || ok || n&3 != 0 {
					return ErrRuntime
				}
				ok = true
			}
		}
		if !ok {
			return ErrRuntime
		}
	}
	f, e := os.Open(base + "/maps")
	if vanished(e) {
		return nil
	}
	if e != nil {
		return ErrRuntime
	}
	defer f.Close()
	s := bufio.NewScanner(f)
	s.Buffer(make([]byte, 8192), 1<<20)
	for n := 0; s.Scan(); n++ {
		if n > 262144 {
			return ErrRuntime
		}
		hit, e := sharedMap(s.Text(), set)
		if hit || e != nil {
			return ErrRuntime
		}
	}
	if e = s.Err(); e != nil && !vanished(e) {
		return ErrRuntime
	}
	return nil
}

// SealNoAliases checks filesystem and kernel metadata only, never file bodies,
// cmdlines, environment, credential values or process memory. It cannot protect
// against a malicious root; the gateway, writer and broker leases are still
// mandatory. Permission uncertainty (hidepid/ptrace, stale mount IDs) blocks.
func (d *Docker) SealNoAliases(ctx context.Context, b RuntimeBinding) error {
	if !b.basic(b.Identity) {return ErrRuntime};return d.sealBacking(ctx,b)
}
// The predecessor to signed genesis A does not have a release identity. Never
// invent a signed sequence zero; use a separately enrolled exact old Docker
// spec/ELF and source database device+inode to prove its clean shutdown.
func(d *Docker) SealBootstrapSource(ctx context.Context,old OptionsPin,src DirPin,db FileID)error{
 if !old.Valid()||old.Data!=src.Path||src.Ino==0||db.Ino==0||src.Dev!=db.Dev{return ErrRuntime};return d.sealBacking(ctx,RuntimeBinding{Run:old,Data:src,DB:db})
}
func(d *Docker)sealBacking(ctx context.Context,b RuntimeBinding)error{
 if os.Geteuid() != 0 || d.proc != "/proc" || ctx.Err() != nil || d.Seal(ctx, b.Run) != nil || d.mountAliases(ctx, b) != nil {
		return ErrRuntime
	}
	src, e := b.Data.pin(false)
	if e != nil {
		return e
	}
	defer src.Close()
	set := map[FileID]bool{}
	e = filepath.WalkDir(b.Data.Path, func(p string, entry os.DirEntry, e error) error {
		if e != nil || ctx.Err() != nil || len(set) >= 1000000 {
			return ErrRuntime
		}
		s, e := entry.Info()
		if e != nil || (!s.IsDir() && !s.Mode().IsRegular()) {
			return ErrRuntime
		}
		u := s.Sys().(*syscall.Stat_t)
		if uint64(u.Dev) != b.Data.Dev || (!s.IsDir() && u.Nlink != 1) {
			return ErrRuntime
		}
		k := FileID{uint64(u.Dev), u.Ino}
		if set[k] {
			return ErrRuntime
		}
		set[k] = true
		return nil
	})
	if e != nil || !set[b.DB] {
		return ErrRuntime
	}
	ps, e := os.ReadDir("/proc")
	if e != nil {
		return ErrRuntime
	}
	for _, p := range ps {
		if !p.IsDir() {
			continue
		}
		pid, e := strconv.Atoi(p.Name())
		if e != nil || pid < 1 {
			continue
		}
		if ctx.Err() != nil || scanProcess(p.Name(), set) != nil {
			return ErrRuntime
		}
	}
	if d.mountAliases(ctx, b) != nil || d.Seal(ctx, b.Run) != nil {
		return ErrRuntime
	}
	f, e := b.Data.pin(false)
	if e != nil {
		return e
	}
	f.Close()
	return nil
}
