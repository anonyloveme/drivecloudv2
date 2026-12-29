//go:build linux

package hostclient

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"syscall"
)

// MountProjectionProvider is an authenticated root-only metadata transport
// owned by the normal supervisor; it accepts only an observed inventory digest.
// No caller-selected path is ever sent to the unconfined collector.
type MountProjectionProvider func(context.Context, string) (MountProjection, error)

type MountProjection struct {
	Format       int
	InventorySHA string
	Entries      []MountProjectionEntry
}

// Hashes of canonical backing paths and their proper ancestors permit the
// protected supervisor to test exact component-wise overlap without revealing
// unrelated host path names. FileDev/Inode are metadata, never file contents.
type MountProjectionEntry struct {
	Container, DestinationSHA, SourceSHA, Dev, BackingSHA string
	BackingAncestors                                      []string
	FileDev, Inode                                        uint64
}

type projectionSource struct {
	container string
	mount     namedVolumeMount
	omitted   bool
}

func (d *Docker) projectionInventory(ctx context.Context) ([]topologyRow, string, error) {
	rows, _, err := d.topologyInventory(ctx, "")
	if err != nil {
		return nil, "", err
	}
	// Explicitly bind omitted-volume positions as well as the normalized full
	// descriptors. Preserve the original historical forward digest encoding.
	omissions := make([][]string, len(rows))
	for i, r := range rows {
		omissions[i] = r.OmittedVolumeDestinations
	}
	wire, err := json.Marshal(struct {
		Rows      []topologyRow
		Omissions [][]string
	}{rows, omissions})
	if err != nil || len(wire) > 16<<20 {
		return nil, "", ErrRuntime
	}
	return rows, sha(wire), nil
}

func inventorySources(rows []topologyRow) ([]projectionSource, error) {
	out := []projectionSource{}
	for _, r := range rows {
		inactive := r.State == "created" || r.State == "exited"
		for _, m := range r.InspectMounts {
			omitted := slices.Contains(r.OmittedVolumeDestinations, m.Destination)
			// Also preserve the old strict named-volume source witness for omitted
			// projections on inactive rows; ordinary inactive explicit mounts need
			// no host source resolution, as in the original alias checks.
			if m.Type == "tmpfs" || inactive && !omitted {
				continue
			}
			if omitted && (m.Type != "volume" || r.InspectState.StartedAt == "") {
				return nil, ErrRuntime
			}
			if !filepath.IsAbs(m.Source) || filepath.Clean(m.Source) != m.Source || strings.ContainsRune(m.Source, 0) {
				return nil, ErrRuntime
			}
			out = append(out, projectionSource{r.ID, m, omitted})
			if len(out) > 16384 {
				return nil, ErrRuntime
			}
		}
	}
	return out, nil
}

func backingHashes(path string) (string, []string, error) {
	if !filepath.IsAbs(path) || filepath.Clean(path) != path || strings.ContainsRune(path, 0) {
		return "", nil, ErrRuntime
	}
	ancestors := []string{}
	for p := path; p != "/"; {
		p = filepath.Dir(p)
		ancestors = append(ancestors, sha([]byte(p)))
		if len(ancestors) > 256 {
			return "", nil, ErrRuntime
		}
	}
	slices.Reverse(ancestors)
	return sha([]byte(path)), ancestors, nil
}
func projectedOverlap(a, b MountProjectionEntry) bool {
	return a.Dev == b.Dev && (a.BackingSHA == b.BackingSHA || slices.Contains(a.BackingAncestors, b.BackingSHA) || slices.Contains(b.BackingAncestors, a.BackingSHA))
}
func validDevice(dev string, fileDev uint64) bool {
	v := strings.Split(dev, ":")
	if len(v) != 2 || fileDev == 0 {
		return false
	}
	a, e := strconv.ParseUint(v[0], 10, 32)
	b, e2 := strconv.ParseUint(v[1], 10, 32)
	return e == nil && e2 == nil && strconv.FormatUint(a, 10) == v[0] && strconv.FormatUint(b, 10) == v[1] && linuxDev(a, b) == fileDev
}
func validProjectionEntry(e MountProjectionEntry, s projectionSource) bool {
	if e.Container != s.container || e.DestinationSHA != sha([]byte(s.mount.Destination)) || e.SourceSHA != sha([]byte(s.mount.Source)) || !validDevice(e.Dev, e.FileDev) || e.Inode == 0 || !canonHex(e.BackingSHA, 64) || strings.Trim(e.BackingSHA, "0") == "" || e.BackingAncestors == nil || len(e.BackingAncestors) > 256 {
		return false
	}
	root := sha([]byte("/"))
	if e.BackingSHA == root {
		return len(e.BackingAncestors) == 0
	}
	if len(e.BackingAncestors) == 0 || e.BackingAncestors[0] != root {
		return false
	}
	seen := map[string]bool{e.BackingSHA: true}
	for _, a := range e.BackingAncestors {
		if !canonHex(a, 64) || strings.Trim(a, "0") == "" || seen[a] {
			return false
		}
		seen[a] = true
	}
	return true
}

func projectionEntry(s projectionSource, mt map[string]mountPoint) (MountProjectionEntry, error) {
	// Open/stat metadata only. Named-volume omitted-source witnesses additionally
	// require a symlink-free authoritative path, exactly like the old resolver.
	real, e := filepath.EvalSymlinks(s.mount.Source)
	if e != nil || s.omitted && real != s.mount.Source {
		return MountProjectionEntry{}, ErrRuntime
	}
	a, e := os.Lstat(real)
	if e != nil || a.Mode()&os.ModeSymlink != 0 {
		return MountProjectionEntry{}, ErrRuntime
	}
	dev, back, e := kernelPath(s.mount.Source, mt)
	if e != nil {
		return MountProjectionEntry{}, e
	}
	b, e := os.Stat(s.mount.Source)
	if e != nil || !os.SameFile(a, b) {
		return MountProjectionEntry{}, ErrRuntime
	}
	st := a.Sys().(*syscall.Stat_t)
	hash, parents, e := backingHashes(back)
	if e != nil {
		return MountProjectionEntry{}, e
	}
	entry := MountProjectionEntry{s.container, sha([]byte(s.mount.Destination)), sha([]byte(s.mount.Source)), dev, hash, parents, uint64(st.Dev), st.Ino}
	if !validProjectionEntry(entry, s) {
		return MountProjectionEntry{}, ErrRuntime
	}
	return entry, nil
}
func collectProjectionEntries(ctx context.Context, rows []topologyRow) ([]MountProjectionEntry, error) {
	src, e := inventorySources(rows)
	if e != nil {
		return nil, e
	}
	mt, e := liveMounts()
	if e != nil {
		return nil, e
	}
	entries := make([]MountProjectionEntry, 0, len(src))
	for _, s := range src {
		if ctx.Err() != nil {
			return nil, ErrRuntime
		}
		entry, e := projectionEntry(s, mt)
		if e != nil {
			return nil, e
		}
		entries = append(entries, entry)
	}
	return entries, nil
}

// CollectMountProjection performs a full Docker inventory and two independent
// host path/mount metadata observations. No external path parameter or
// recursive provider can be supplied, and every inventory observation has
// to equal the protected supervisor's own authenticated requested digest.
func (d *Docker) CollectMountProjection(ctx context.Context, expectedInventorySHA string) (MountProjection, error) {
	bad := MountProjection{}
	if d == nil || d.MountProjectionProvider != nil || !canonHex(expectedInventorySHA, 64) || strings.Trim(expectedInventorySHA, "0") == "" {
		return bad, ErrRuntime
	}
	rows, digest, e := d.projectionInventory(ctx)
	if e != nil || digest != expectedInventorySHA {
		return bad, ErrRuntime
	}
	first, e := collectProjectionEntries(ctx, rows)
	if e != nil {
		return bad, e
	}
	after, digest, e := d.projectionInventory(ctx)
	if e != nil || digest != expectedInventorySHA {
		return bad, ErrRuntime
	}
	second, e := collectProjectionEntries(ctx, after)
	if e != nil || !reflect.DeepEqual(first, second) {
		return bad, ErrRuntime
	}
	_, digest, e = d.projectionInventory(ctx)
	if e != nil || digest != expectedInventorySHA || ctx.Err() != nil {
		return bad, ErrRuntime
	}
	p := MountProjection{1, digest, first}
	wire, e := json.Marshal(p)
	if e != nil || len(wire) > 16<<20 {
		return bad, ErrRuntime
	}
	return p, nil
}

func validateProjection(rows []topologyRow, expected string, p MountProjection) (map[string]MountProjectionEntry, error) {
	if p.Format != 1 || p.InventorySHA != expected || p.Entries == nil {
		return nil, ErrRuntime
	}
	src, e := inventorySources(rows)
	if e != nil || len(src) != len(p.Entries) {
		return nil, ErrRuntime
	}
	out := make(map[string]MountProjectionEntry, len(src))
	for i, s := range src {
		entry := p.Entries[i]
		if !validProjectionEntry(entry, s) {
			return nil, ErrRuntime
		}
		k := entry.Container + entry.DestinationSHA
		if _, ok := out[k]; ok {
			return nil, ErrRuntime
		}
		out[k] = entry
	}
	return out, nil
}

func localProjectionTarget(data string, pin *DirPin) (MountProjectionEntry, error) {
	if !filepath.IsAbs(data) || filepath.Clean(data) != data || data == "/" {
		return MountProjectionEntry{}, ErrRuntime
	}
	// The protected target must be independently accessible in the actual
	// supervisor mount namespace. Never use a provider assertion for this pin.
	if pin != nil {
		if pin.Path != data {
			return MountProjectionEntry{}, ErrRuntime
		}
		f, e := pin.pin(false)
		if e != nil {
			return MountProjectionEntry{}, e
		}
		defer f.Close()
	}
	mt, e := liveMounts()
	if e != nil {
		return MountProjectionEntry{}, e
	}
	entry, e := projectionEntry(projectionSource{mount: namedVolumeMount{dcMount: dcMount{Source: data, Destination: "/app/data"}}}, mt)
	if e != nil || pin != nil && (entry.FileDev != pin.Dev || entry.Inode != pin.Ino) {
		return MountProjectionEntry{}, ErrRuntime
	}
	return entry, nil
}

// projectedMountAliases is only invoked by the normal protected Docker
// instance. Old unconfined stock proofs remain unchanged. The original
// lexical and DriveCloud-name checks and exact subject state are conjunctive.
func (d *Docker) projectedMountAliases(ctx context.Context, except, data, state string, pin *DirPin, strictName, lexical bool) error {
	if d == nil || d.MountProjectionProvider == nil || !hexID.MatchString(except) {
		return ErrRuntime
	}
	rows, digest, e := d.projectionInventory(ctx)
	if e != nil {
		return e
	}
	target, e := localProjectionTarget(data, pin)
	if e != nil {
		return e
	}
	proof, e := d.MountProjectionProvider(ctx, digest)
	if e != nil {
		return e
	}
	entries, e := validateProjection(rows, digest, proof)
	if e != nil {
		return e
	}
	found := false
	for _, r := range rows {
		if r.ID == except {
			if found || state != "" && r.State != state {
				return ErrRuntime
			}
			found = true
			// When a subject is active, its actual data source must agree with
			// independently resolved local metadata, not simply be excluded.
			if r.State != "created" && r.State != "exited" {
				matchedData := false
				for _, m := range r.InspectMounts {
					if m.Type != "tmpfs" && m.Source == data && m.Destination == "/app/data" {
						matchedData = true
						z, ok := entries[r.ID+sha([]byte(m.Destination))]
						if !ok || z.Dev != target.Dev || z.BackingSHA != target.BackingSHA || z.FileDev != target.FileDev || z.Inode != target.Inode || !slices.Equal(z.BackingAncestors, target.BackingAncestors) {
							return ErrRuntime
						}
					}
				}
				if !matchedData {
					return ErrRuntime
				}
			}
			continue
		}
		if r.State == "created" || r.State == "exited" {
			continue
		}
		if strictName {
			for _, n := range r.Names {
				if (strings.HasPrefix(n, "/drivecloud-v1") || strings.HasPrefix(n, "/drivecloud-v2-")) && r.InspectPath == "/app/telecloud" {
					return ErrRuntime
				}
			}
		}
		for _, m := range r.InspectMounts {
			if m.Type == "tmpfs" {
				continue
			}
			z, ok := entries[r.ID+sha([]byte(m.Destination))]
			if !ok || lexical && overlaps(data, m.Source) || projectedOverlap(target, z) {
				return ErrRuntime
			}
		}
	}
	if !found {
		return ErrRuntime
	}
	_, after, e := d.projectionInventory(ctx)
	if e != nil || after != digest {
		return ErrRuntime
	}
	again, e := localProjectionTarget(data, pin)
	if e != nil || !reflect.DeepEqual(target, again) || ctx.Err() != nil {
		return ErrRuntime
	}
	return nil
}
