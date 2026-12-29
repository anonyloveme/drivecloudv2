//go:build linux

package hostclient

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"
)

// ForwardTopologyProof is only a detached witness from the root-only stock
// preactivation operator. It records no file bodies, raw unrelated mount paths,
// or authentication material. The service never resolves paths hidden by its
// systemd namespace. Final admission still runs the full host proof.
type ForwardTopologyProof struct {
	Format                                                  int
	ContextSHA, PlanSHA, RuntimeSHA, InventorySHA, AliasSHA string
	IssuedUnix, ExpiresUnix                                 int64
}

type topologyRow struct {
	ID, State                              string
	Names                                  []string
	Mounts                                 []namedVolumeMount
	InspectName, InspectImage, InspectPath string
	InspectState                           dcState
	RestartCount                           int
	InspectMounts                          []namedVolumeMount
	MountNSDev, MountNSInode               uint64
	StartTicks, MountInfoSHA               string
	OmittedVolumeDestinations              []string `json:"-"`
}

func canonicalTopologyMounts(in []namedVolumeMount) ([]namedVolumeMount, error) {
	if len(in) > 256 {
		return nil, fmt.Errorf("topology canonicalTopologyMounts:42: %w", ErrRuntime)
	}
	out := append([]namedVolumeMount{}, in...)
	seen := map[string]bool{}
	for _, m := range out {
		if !filepath.IsAbs(m.Destination) || m.Destination == "/" || filepath.Clean(m.Destination) != m.Destination || strings.ContainsRune(m.Destination, 0) || seen[m.Destination] {
			return nil, fmt.Errorf("topology canonicalTopologyMounts:48: %w", ErrRuntime)
		}
		seen[m.Destination] = true
		if m.Type != "tmpfs" && m.Source != "" && (!filepath.IsAbs(m.Source) || filepath.Clean(m.Source) != m.Source || strings.ContainsRune(m.Source, 0)) {
			return nil, fmt.Errorf("topology canonicalTopologyMounts:52: %w", ErrRuntime)
		}
		if m.Type == "" || (m.Type != "tmpfs" && m.Source == "" && m.Type != "volume") {
			return nil, fmt.Errorf("topology canonicalTopologyMounts:55: %w", ErrRuntime)
		}
	}
	slices.SortFunc(out, func(a, b namedVolumeMount) int { return strings.Compare(a.Destination, b.Destination) })
	return out, nil
}

// Snapshot canonicalizes only observation order, not config. Docker list
// projection can omit named-volume Source. The separate full-ID inspect row
// contains the authoritative source and generation; host verifies both views.
func (d *Docker) forwardTopologyInventory(ctx context.Context, b RuntimeBinding) ([]topologyRow, string, error) {
	if !b.basic(b.Identity) || b.Identity.Sequence != 2 || b.Identity.Version != "2.0.2" {
		return nil, "", fmt.Errorf("topology forwardTopologyInventory:67: %w", ErrRuntime)
	}
	return d.topologyInventory(ctx, b.Run.CID)
}

// An empty required CID captures every generation for ordinary update proofs.
func (d *Docker) topologyInventory(ctx context.Context, requiredRunningCID string) ([]topologyRow, string, error) {
	if ctx == nil || ctx.Err() != nil || d == nil || d.proc != "/proc" || os.Geteuid() != 0 || os.Getegid() != 0 {
		return nil, "", ErrRuntime
	}
	raw, e := d.req(ctx, "GET", "/v1.41/containers/json?all=1", 200, 4<<20, nil)
	if e != nil || !workerUnambiguous(raw) {
		return nil, "", fmt.Errorf("topology forwardTopologyInventory:71: %w", ErrRuntime)
	}
	var rows []topologyRow
	if json.Unmarshal(raw, &rows) != nil || rows == nil || len(rows) > 1024 {
		return nil, "", fmt.Errorf("topology forwardTopologyInventory:75: %w", ErrRuntime)
	}
	seen := map[string]bool{}
	found := false
	for i := range rows {
		r := &rows[i]
		if ctx.Err() != nil || !hexID.MatchString(r.ID) || seen[r.ID] {
			return nil, "", fmt.Errorf("topology forwardTopologyInventory:82: %w", ErrRuntime)
		}
		seen[r.ID] = true
		switch r.State {
		case "running", "created", "exited", "paused", "restarting", "removing", "dead":
		default:
			return nil, "", fmt.Errorf("topology forwardTopologyInventory:88: %w", ErrRuntime)
		}
		if r.ID == requiredRunningCID {
			if found || r.State != "running" {
				return nil, "", fmt.Errorf("topology forwardTopologyInventory:92: %w", ErrRuntime)
			}
			found = true
		}
		r.Names = append([]string{}, r.Names...)
		slices.Sort(r.Names)
		if len(r.Names) > 64 {
			return nil, "", fmt.Errorf("topology inventory names: %w", ErrRuntime)
		}
		for k, n := range r.Names {
			if !strings.HasPrefix(n, "/") || strings.ContainsRune(n, 0) || k > 0 && n == r.Names[k-1] {
				return nil, "", fmt.Errorf("topology forwardTopologyInventory:103: %w", ErrRuntime)
			}
		}
		mm, e := canonicalTopologyMounts(r.Mounts)
		if e != nil {
			return nil, "", fmt.Errorf("topology forwardTopologyInventory:108: %w", ErrRuntime)
		}
		r.Mounts = mm
		obs, e := d.inspectVolumeSources(ctx, r.ID)
		if e != nil || obs.ID != r.ID || obs.State.Status != r.State || obs.RestartCount < 0 {
			return nil, "", fmt.Errorf("topology inventory inspect generation: %w", ErrRuntime)
		}
		if r.State == "running" && (!obs.State.Running || obs.State.Pid < 2 || obs.State.StartedAt == "") {
			return nil, "", fmt.Errorf("topology forwardTopologyInventory:116: %w", ErrRuntime)
		}
		im, e := canonicalTopologyMounts(obs.Mounts)
		if e != nil {
			return nil, "", fmt.Errorf("topology forwardTopologyInventory:120: %w", ErrRuntime)
		}
		for _, m := range im {
			if m.Type != "tmpfs" && m.Source == "" {
				return nil, "", fmt.Errorf("topology forwardTopologyInventory:124: %w", ErrRuntime)
			}
		}
		// Require exact list descriptor to be represented by inspect, filling only
		// missing named-volume Source via the same stock resolver predicate.
		for j, m := range r.Mounts {
			if m.Type == "volume" && m.Source == "" {
				r.OmittedVolumeDestinations = append(r.OmittedVolumeDestinations, m.Destination)
				src, err := volumeSource(m, im)
				if err != nil {
					return nil, "", fmt.Errorf("topology forwardTopologyInventory:133: %w", ErrRuntime)
				}
				r.Mounts[j].Source = src
				m.Source = src
			}
			match := false
			for _, x := range im {
				if x == m {
					match = true
					break
				}
			}
			if !match {
				return nil, "", fmt.Errorf("topology forwardTopologyInventory:146: %w", ErrRuntime)
			}
		}
		r.InspectName, r.InspectImage, r.InspectPath = obs.Name, obs.Image, obs.Path
		r.InspectState, r.RestartCount, r.InspectMounts = obs.State, obs.RestartCount, im
		if r.State != "created" && r.State != "exited" {
			if restartingWithoutInit(r.State, obs.State) {
				// No live init belongs to this exact transitional Docker row.
				// Keep every mount descriptor + generation unchanged; host aliases
				// and the independent global process scan still include this row.
				continue
			}
			if obs.State.Pid <= 1 {
				return nil, "", fmt.Errorf("topology inventory absent unexpected init: %w", ErrRuntime)
			}
			z, ino, ticks, digest, e := forwardTopologyProc(obs.State.Pid)
			if e != nil {
				return nil, "", fmt.Errorf("topology forwardTopologyInventory:157: %w", ErrRuntime)
			}
			r.MountNSDev, r.MountNSInode, r.StartTicks, r.MountInfoSHA = z, ino, ticks, digest
		}
	}
	if requiredRunningCID != "" && !found {
		return nil, "", fmt.Errorf("topology forwardTopologyInventory:163: %w", ErrRuntime)
	}
	slices.SortFunc(rows, func(a, b topologyRow) int { return strings.Compare(a.ID, b.ID) })
	out, e := json.Marshal(rows)
	if e != nil || len(out) > 16<<20 {
		return nil, "", fmt.Errorf("topology forwardTopologyInventory:168: %w", ErrRuntime)
	}
	return rows, sha(out), nil
}

type topologyAlias struct {
	Container, Destination, Dev, Backing string
	FileDev, Inode                       uint64
}

func (d *Docker) forwardTopologyAliases(ctx context.Context, b RuntimeBinding, rows []topologyRow) (string, error) {
	if ctx == nil || ctx.Err() != nil || d == nil || os.Geteuid() != 0 || os.Getegid() != 0 {
		return "", fmt.Errorf("topology forwardTopologyAliases:180: %w", ErrRuntime)
	}
	mt, e := liveMounts()
	if e != nil {
		return "", fmt.Errorf("topology forwardTopologyAliases:184: %w", ErrRuntime)
	}
	srcDev, srcPath, e := kernelPath(b.Data.Path, mt)
	if e != nil {
		return "", fmt.Errorf("topology forwardTopologyAliases:188: %w", ErrRuntime)
	}
	result := []topologyAlias{}
	for _, r := range rows {
		if r.State == "created" || r.State == "exited" {
			continue
		}
		for _, m := range r.InspectMounts {
			if ctx.Err() != nil {
				return "", fmt.Errorf("topology forwardTopologyAliases:197: %w", ErrRuntime)
			}
			if m.Type == "tmpfs" {
				continue
			}
			dev, backing, e := kernelPath(m.Source, mt)
			if e != nil {
				return "", fmt.Errorf("topology forwardTopologyAliases:204: %w", ErrRuntime)
			}
			if r.ID != b.Run.CID && dev == srcDev && overlaps(srcPath, backing) {
				return "", fmt.Errorf("topology forwardTopologyAliases:207: %w", ErrRuntime)
			}
			real, e := filepath.EvalSymlinks(m.Source)
			if e != nil {
				return "", fmt.Errorf("topology forwardTopologyAliases:211: %w", ErrRuntime)
			}
			var a, z syscall.Stat_t
			if syscall.Stat(real, &a) != nil || syscall.Stat(m.Source, &z) != nil || a.Dev != z.Dev || a.Ino != z.Ino || a.Ino == 0 {
				return "", fmt.Errorf("topology forwardTopologyAliases:215: %w", ErrRuntime)
			}
			result = append(result, topologyAlias{r.ID, m.Destination, dev, backing, uint64(a.Dev), a.Ino})
		}
	}
	if len(result) == 0 {
		return "", fmt.Errorf("topology forwardTopologyAliases:221: %w", ErrRuntime)
	}
	v, e := json.Marshal(result)
	if e != nil || len(v) > 16<<20 {
		return "", fmt.Errorf("topology forwardTopologyAliases:225: %w", ErrRuntime)
	}
	return sha(v), nil
}

func validForwardTopologyScope(b RuntimeBinding, contextSHA, planSHA string, issued, expires int64, now time.Time) bool {
	return b.basic(b.Identity) && b.Identity.Sequence == 2 && b.Identity.Version == "2.0.2" && canonHex(contextSHA, 64) && canonHex(planSHA, 64) && strings.Trim(contextSHA, "0") != "" && strings.Trim(planSHA, "0") != "" && issued > 0 && issued <= now.Unix() && expires > now.Unix() && expires-issued <= 300
}

func CreateForwardTopologyProof(ctx context.Context, d *Docker, b RuntimeBinding, contextSHA, planSHA string, issued, expires int64) (ForwardTopologyProof, error) {
	var bad ForwardTopologyProof
	if !validForwardTopologyScope(b, contextSHA, planSHA, issued, expires, time.Now()) {
		return bad, fmt.Errorf("topology CreateForwardTopologyProof:237: %w", ErrRuntime)
	}
	rows, first, e := d.forwardTopologyInventory(ctx, b)
	if e != nil {
		return bad, e
	}
	a, e := d.forwardTopologyAliases(ctx, b, rows)
	if e != nil {
		return bad, e
	}
	// Preserve the original complete host alias/single-runtime proof.
	if e = d.ProveSingleRuntime(ctx, RuntimeIntent{Old: b}, b.Seen); e != nil {
		return bad, fmt.Errorf("topology CreateForwardTopologyProof:249: %w", ErrRuntime)
	}
	after, again, e := d.forwardTopologyInventory(ctx, b)
	if e != nil {
		return bad, e
	}
	if again != first {
		return bad, fmt.Errorf("topology CreateForwardTopologyProof:253: %w", ErrRuntime)
	}
	aa, e := d.forwardTopologyAliases(ctx, b, after)
	if e != nil {
		return bad, e
	}
	if a != aa {
		return bad, fmt.Errorf("topology CreateForwardTopologyProof:257: %w", ErrRuntime)
	}
	got, e := d.BindLiveDB(ctx, b.Identity, b.Run, b.Data, b.DB)
	if e != nil || got != b || !validForwardTopologyScope(b, contextSHA, planSHA, issued, expires, time.Now()) {
		return bad, fmt.Errorf("topology CreateForwardTopologyProof:261: %w", ErrRuntime)
	}
	runtime, e := json.Marshal(b)
	if e != nil {
		return bad, fmt.Errorf("topology CreateForwardTopologyProof:265: %w", ErrRuntime)
	}
	return ForwardTopologyProof{1, contextSHA, planSHA, sha(runtime), first, a, issued, expires}, nil
}

// VerifyForwardTopologyProof accepts only an independently protected canonical
// proof read by the caller from the exact root-owned detached path. It does
// not provide any API for arbitrary request/actor supplied evidence. All live
// Docker descriptors, app identity, DB bindings and unrelated process writer
// scans remain current, and final host admission independently re-resolves all
// aliases. Any inventory change or missing/expired proof refuses.
func VerifyForwardTopologyProof(ctx context.Context, d *Docker, b RuntimeBinding, contextSHA, planSHA string, p ForwardTopologyProof, now time.Time) error {
	if !validTopologyProof(b, contextSHA, planSHA, p, now) {
		return fmt.Errorf("topology VerifyForwardTopologyProof:278: %w", ErrRuntime)
	}
	got, e := d.BindLiveDB(ctx, b.Identity, b.Run, b.Data, b.DB)
	if e != nil || got != b {
		return fmt.Errorf("topology VerifyForwardTopologyProof:282: %w", ErrRuntime)
	}
	_, first, e := d.forwardTopologyInventory(ctx, b)
	if e != nil || first != p.InventorySHA {
		return fmt.Errorf("topology VerifyForwardTopologyProof:286: %w", ErrRuntime)
	}
	if e = d.proveSingleRuntimeProcessWriters(ctx, RuntimeIntent{Old: b}, b.Seen); e != nil {
		return fmt.Errorf("topology VerifyForwardTopologyProof:289: %w", ErrRuntime)
	}
	_, again, e := d.forwardTopologyInventory(ctx, b)
	if e != nil {
		return e
	}
	if again != first {
		return fmt.Errorf("topology VerifyForwardTopologyProof:293: %w", ErrRuntime)
	}
	if !validForwardTopologyScope(b, contextSHA, planSHA, p.IssuedUnix, p.ExpiresUnix, time.Now()) {
		return fmt.Errorf("topology VerifyForwardTopologyProof:296: %w", ErrRuntime)
	}
	return nil
}

func forwardTopologyProc(pid int) (uint64, uint64, string, string, error) {
	if pid <= 1 {
		return 0, 0, "", "", fmt.Errorf("topology forwardTopologyProc:303: %w", ErrRuntime)
	}
	base := "/proc/" + strconv.Itoa(pid)
	first, e := os.Stat(base + "/ns/mnt")
	if e != nil {
		return 0, 0, "", "", fmt.Errorf("topology forwardTopologyProc:308: %w", ErrRuntime)
	}
	stat, e := boundedText(base+"/stat", 32768)
	if e != nil {
		return 0, 0, "", "", fmt.Errorf("topology forwardTopologyProc:312: %w", ErrRuntime)
	}
	end := strings.LastIndex(stat, ") ")
	if end < 1 {
		return 0, 0, "", "", fmt.Errorf("topology forwardTopologyProc:316: %w", ErrRuntime)
	}
	fields := strings.Fields(stat[end+2:])
	if len(fields) < 20 {
		return 0, 0, "", "", fmt.Errorf("topology forwardTopologyProc:320: %w", ErrRuntime)
	}
	ticks := fields[19]
	n, e := strconv.ParseUint(ticks, 10, 64)
	if e != nil || n == 0 || strconv.FormatUint(n, 10) != ticks {
		return 0, 0, "", "", fmt.Errorf("topology forwardTopologyProc:325: %w", ErrRuntime)
	}
	mountinfo, e := boundedText(base+"/mountinfo", 4<<20)
	if e != nil || mountinfo == "" {
		return 0, 0, "", "", fmt.Errorf("topology forwardTopologyProc:329: %w", ErrRuntime)
	}
	stat2, e := boundedText(base+"/stat", 32768)
	if e != nil {
		return 0, 0, "", "", fmt.Errorf("topology forwardTopologyProc:333: %w", ErrRuntime)
	}
	end2 := strings.LastIndex(stat2, ") ")
	if end2 < 1 {
		return 0, 0, "", "", fmt.Errorf("topology forwardTopologyProc:337: %w", ErrRuntime)
	}
	fields2 := strings.Fields(stat2[end2+2:])
	if len(fields2) < 20 || fields2[19] != ticks {
		return 0, 0, "", "", fmt.Errorf("topology forwardTopologyProc:341: %w", ErrRuntime)
	}
	after, e := os.Stat(base + "/ns/mnt")
	if e != nil || !os.SameFile(first, after) {
		return 0, 0, "", "", fmt.Errorf("topology forwardTopologyProc:345: %w", ErrRuntime)
	}
	z := first.Sys().(*syscall.Stat_t)
	if z.Ino == 0 {
		return 0, 0, "", "", fmt.Errorf("topology forwardTopologyProc:349: %w", ErrRuntime)
	}
	return uint64(z.Dev), z.Ino, ticks, sha([]byte(mountinfo)), nil
}

func validTopologyProof(b RuntimeBinding, contextSHA, planSHA string, p ForwardTopologyProof, now time.Time) bool {
	if p.Format != 1 || p.ContextSHA != contextSHA || p.PlanSHA != planSHA || !validForwardTopologyScope(b, contextSHA, planSHA, p.IssuedUnix, p.ExpiresUnix, now) || !validForwardTopologyScope(b, contextSHA, planSHA, p.IssuedUnix, p.ExpiresUnix, time.Now()) || !canonHex(p.InventorySHA, 64) || !canonHex(p.AliasSHA, 64) || strings.Trim(p.InventorySHA, "0") == "" || strings.Trim(p.AliasSHA, "0") == "" {
		return false
	}
	runtime, e := json.Marshal(b)
	return e == nil && sha(runtime) == p.RuntimeSHA
}

// Used after the initial full stock-backed protected service proof. Every
// peer guard requires exact unchanged live container mount namespaces, process
// generation and Docker metadata and remains conjunctive with stock peer proof.
func VerifyForwardTopologyPeer(ctx context.Context, d *Docker, b RuntimeBinding, contextSHA, planSHA string, p ForwardTopologyProof, now time.Time) error {
	if !validTopologyProof(b, contextSHA, planSHA, p, now) {
		return fmt.Errorf("topology VerifyForwardTopologyPeer:367: %w", ErrRuntime)
	}
	_, digest, e := d.forwardTopologyInventory(ctx, b)
	if e != nil || digest != p.InventorySHA || !validTopologyProof(b, contextSHA, planSHA, p, time.Now()) {
		return fmt.Errorf("topology VerifyForwardTopologyPeer:371: %w", ErrRuntime)
	}
	return nil
}

func restartingWithoutInit(state string, o dcState) bool {
	return state == "restarting" && o.Status == "restarting" && o.Running && o.Restarting && !o.Paused && !o.Dead && o.Pid == 0 && o.StartedAt != "" && o.FinishedAt != ""
}
