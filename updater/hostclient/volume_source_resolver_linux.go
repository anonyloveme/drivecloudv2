//go:build linux

package hostclient

// Docker 29 may omit Source for named volumes in its list projection. This
// resolver fills only an empty volume Source from two matching authoritative
// full-ID inspect observations of the same container generation. Existing
// caller alias, mount, descriptor, writer and state checks remain mandatory.
import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

type volumeListRow struct {
	ID, State string
	Mounts    []namedVolumeMount
}
type namedVolumeMount struct {
	dcMount
	Name string
}
type volumeInspect struct {
	dcInspect
	Mounts []namedVolumeMount
}

func (d *Docker) inspectVolumeSources(ctx context.Context, id string) (volumeInspect, error) {
	var v volumeInspect
	if !hexID.MatchString(id) {
		return v, ErrRuntime
	}
	b, e := d.req(ctx, "GET", "/v1.41/containers/"+id+"/json", 200, 4<<20, nil)
	if e != nil || !workerUnambiguous(b) || json.Unmarshal(b, &v) != nil || v.ID != id || len(v.Mounts) > 256 {
		return volumeInspect{}, ErrRuntime
	}
	return v, nil
}
func volumeSource(m namedVolumeMount, mounts []namedVolumeMount) (string, error) {
	if m.Type != "volume" || m.Source != "" || m.Name == "" || !filepath.IsAbs(m.Destination) || filepath.Clean(m.Destination) != m.Destination {
		return "", ErrRuntime
	}
	source := ""
	matches := 0
	for _, x := range mounts {
		if x.Destination != m.Destination {
			continue
		}
		matches++
		if x.Type != m.Type || x.Name != m.Name || x.RW != m.RW || x.Propagation != m.Propagation || !filepath.IsAbs(x.Source) || filepath.Clean(x.Source) != x.Source {
			return "", ErrRuntime
		}
		source = x.Source
	}
	if matches != 1 {
		return "", ErrRuntime
	}
	return source, nil
}

type sourceWitness struct {
	path, dev, backing string
	info               os.FileInfo
}

func missingVolumeSource(raw []byte) ([]volumeListRow, bool, error) {
	var rows []volumeListRow
	if json.Unmarshal(raw, &rows) != nil || rows == nil || len(rows) > 1024 {
		return nil, false, ErrRuntime
	}
	missing := false
	for _, r := range rows {
		if !hexID.MatchString(r.ID) || len(r.Mounts) > 256 {
			return nil, false, ErrRuntime
		}
		for _, m := range r.Mounts {
			missing = missing || m.Type == "volume" && m.Source == ""
		}
	}
	return rows, missing, nil
}

func stableSourceWitness(path string) (sourceWitness, error) {
	if !filepath.IsAbs(path) || filepath.Clean(path) != path {
		return sourceWitness{}, ErrRuntime
	}
	real, e := filepath.EvalSymlinks(path)
	if e != nil || real != path {
		return sourceWitness{}, ErrRuntime
	}
	a, e := os.Lstat(path)
	if e != nil || a.Mode()&os.ModeSymlink != 0 {
		return sourceWitness{}, ErrRuntime
	}
	mt, e := liveMounts()
	if e != nil {
		return sourceWitness{}, ErrRuntime
	}
	dev, backing, e := kernelPath(path, mt)
	b, e2 := os.Lstat(path)
	if e != nil || e2 != nil || !os.SameFile(a, b) {
		return sourceWitness{}, ErrRuntime
	}
	return sourceWitness{path, dev, backing, a}, nil
}

// Docker exposes fully observed Mounts from an unordered map. Compare only
// the outer observation order after verifying a unique canonical destination
// set; every Type/Source/Destination/RW/Propagation field stays exact.
// Configured HostConfig.Mounts ordering is not changed or normalized here.
func canonicalNamedInspectMountsEqual(a, b []namedVolumeMount) bool {
	if len(a) != len(b) {
		return false
	}
	canonical := func(in []namedVolumeMount) ([]namedVolumeMount, bool) {
		out := slices.Clone(in)
		seen := make(map[string]bool, len(out))
		for _, m := range out {
			d := m.Destination
			if !filepath.IsAbs(d) || d == "/" || filepath.Clean(d) != d || strings.IndexByte(d, 0) >= 0 || seen[d] {
				return nil, false
			}
			seen[d] = true
		}
		slices.SortFunc(out, func(x, y namedVolumeMount) int { return strings.Compare(x.Destination, y.Destination) })
		return out, true
	}
	x, ok := canonical(a)
	if !ok {
		return false
	}
	y, ok := canonical(b)
	if !ok {
		return false
	}
	return slices.Equal(x, y)
}
func (d *Docker) resolveListVolumeSources(ctx context.Context, raw []byte) ([]byte, error) {
	rows, missing, e := missingVolumeSource(raw)
	if e != nil {
		return nil, e
	}
	if !missing {
		return raw, nil
	}
	if ctx == nil || ctx.Err() != nil || os.Geteuid() != 0 || d == nil || d.proc != "/proc" || !workerUnambiguous(raw) {
		return nil, ErrRuntime
	}
	var wire []map[string]json.RawMessage
	if json.Unmarshal(raw, &wire) != nil || len(wire) != len(rows) {
		return nil, ErrRuntime
	}
	seen := map[string]bool{}
	for i, r := range rows {
		if seen[r.ID] {
			return nil, ErrRuntime
		}
		seen[r.ID] = true
		var need []int
		for j, m := range r.Mounts {
			if m.Type == "volume" && m.Source == "" {
				need = append(need, j)
			}
		}
		if len(need) == 0 {
			continue
		}
		one, e := d.inspectVolumeSources(ctx, r.ID)
		if e != nil || one.ID != r.ID || one.State.Status != r.State || one.State.StartedAt == "" || one.RestartCount < 0 {
			return nil, ErrRuntime
		}
		var mountWire []map[string]json.RawMessage
		if json.Unmarshal(wire[i]["Mounts"], &mountWire) != nil || len(mountWire) != len(r.Mounts) {
			return nil, ErrRuntime
		}
		witnesses := map[int]sourceWitness{}
		destinations := map[string]bool{}
		for _, j := range need {
			m := r.Mounts[j]
			if !filepath.IsAbs(m.Destination) || filepath.Clean(m.Destination) != m.Destination || destinations[m.Destination] {
				return nil, ErrRuntime
			}
			destinations[m.Destination] = true
			source, e := volumeSource(m, one.Mounts)
			if e != nil {
				return nil, e
			}
			w, e := stableSourceWitness(source)
			if e != nil {
				return nil, e
			}
			witnesses[j] = w
		}
		two, e := d.inspectVolumeSources(ctx, r.ID)
		if e != nil || two.ID != one.ID || two.Name != one.Name || two.Image != one.Image || two.State != one.State || two.RestartCount != one.RestartCount || !canonicalNamedInspectMountsEqual(two.Mounts, one.Mounts) {
			return nil, ErrRuntime
		}
		for _, j := range need {
			w := witnesses[j]
			again, e := stableSourceWitness(w.path)
			if e != nil || again.dev != w.dev || again.backing != w.backing || !os.SameFile(again.info, w.info) {
				return nil, ErrRuntime
			}
			v, e := json.Marshal(w.path)
			if e != nil {
				return nil, ErrRuntime
			}
			mountWire[j]["Source"] = v
		}
		b, e := json.Marshal(mountWire)
		if e != nil {
			return nil, ErrRuntime
		}
		wire[i]["Mounts"] = b
	}
	if ctx.Err() != nil {
		return nil, ErrRuntime
	}
	out, e := json.Marshal(wire)
	if e != nil || len(out) > 4<<20 {
		return nil, ErrRuntime
	}
	return out, nil
}

// ResolveListVolumeSources is for the private production operator collectors
// that use their own fixed local Docker GET transport and existing mount
// checks. It never resolves a bind, changes a state or skips an alias check.
// It returns the exact original bytes if no volume Source was omitted.
func ResolveListVolumeSources(ctx context.Context, raw []byte) ([]byte, error) {
	_, missing, e := missingVolumeSource(raw)
	if e != nil || !missing {
		return raw, e
	}
	d, e := NewDocker()
	if e != nil {
		return nil, e
	}
	return d.resolveListVolumeSources(ctx, raw)
}
