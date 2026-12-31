//go:build linux

package hostclient

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"
)

type CandidatePlan struct {
	Job string
	// This digest comes from a trusted, rendered bootstrap template, never from
	// inspecting the object we just created. No remote release selects any path.
	SpecSHA, Image, Original, Control, ArtifactSHA string
	NetworkID                                      string // exact Docker network object from trusted host configuration
	Bytes                                          int64
	DataDevice, DataInode                          uint64
	Private                                        bool
	// Internal loopback origin selected by the root gateway configuration, never a route or browser input.
	LoopbackPort uint16
	// Operator-pinned self/egress exclusions for real private workers only.
	DenyCIDRs, DenyHosts              string
	PublicOrigin                      string                 // exact canonical external admin origin pinned at bootstrap
	UpdatePeerDevice, UpdatePeerInode uint64                 // long-lived socket unit identity
	Forward                           ForwardEnrollmentMount // fixed, private one-time enrollment peer only
	Backup                            CandidateBackupCaps    // zero except B, never supplied by API
}
type CandidatePin struct {
	Plan CandidatePlan
	CID  string
}
type candidateMount struct {
	Type, Source, Target string
	ReadOnly             bool
	BindOptions          struct{ Propagation string }
}

func (p CandidatePlan) root() string { return filepath.Join("/var/lib/drivecloud-updater/jobs", p.Job) }
func (p CandidatePlan) data() string {
	n := "trial"
	if p.Private {
		n = "candidate"
	}
	return filepath.Join(p.root(), "snapshot", n)
}
func (p CandidatePlan) name() string {
	prefix := "drivecloud-v2-trial-"
	if p.Private {
		prefix = "drivecloud-v2-private-"
	}
	return prefix + p.Job
}
func (p CandidatePlan) args() []string {
	if !p.Private {
		return []string{"--updater-offline-preflight"}
	}
	return []string{"--staged-readiness", "--preserve-migration-cleanup"}
}
func (p CandidatePlan) mounts() []candidateMount {
	out := []candidateMount{}
	add := func(src, dst string, ro bool) {
		m := candidateMount{Type: "bind", Source: src, Target: dst, ReadOnly: ro}
		m.BindOptions.Propagation = "rprivate"
		out = append(out, m)
	}
	add(p.data(), "/app/data", !p.Private)
	add(p.Control, "/app/control", false)
	add(filepath.Join(p.root(), "artifact", "telecloud"), "/app/telecloud", true)
	if p.Private {
		add("/run/drive-worker", "/run/drive-worker", true)
		add(updatePeerSocket, updatePeerSocket, true)
		if p.Forward.enabled() {
			add(forwardPeerDir, forwardPeerDir, true)
		}
		if p.Backup.Enabled {
			add(p.root()+"/backup-policy", "/run/drivecloud-backup-policy", true)
			add(p.root()+"/backup-stage", "/run/drivecloud-backup-stage", false)
		}
		add("/srv/drivecloud-worker-v2/export", "/app/worker-export", true)
	}
	return out
}

var denyChars = regexp.MustCompile("^[A-Za-z0-9.,:/_-]+$")

func (p CandidatePlan) valid() bool {
	if !p.profileOK() || !jobRE.MatchString(p.Job) || !hexID.MatchString(p.SpecSHA) || !hexID.MatchString(p.NetworkID) || !hexID.MatchString(p.ArtifactSHA) || !strings.HasPrefix(p.Image, "sha256:") || !hexID.MatchString(strings.TrimPrefix(p.Image, "sha256:")) || !filepath.IsAbs(p.Original) || filepath.Clean(p.Original) != p.Original || overlaps(p.Original, p.root()) || p.Bytes < 64 || p.Bytes > 256<<20 || p.DataInode == 0 || p.DataDevice == 0 {
		return false
	}
	if !p.Private {
		return p.LoopbackPort == 0 && p.Control == filepath.Join(p.root(), "trial-control") && p.DenyCIDRs == "" && p.DenyHosts == ""
	}
	return p.LoopbackPort >= 1024 && p.Control == filepath.Join(p.root(), "private-control") && len(p.DenyCIDRs) <= 2048 && len(p.DenyHosts) <= 2048 && denyChars.MatchString(p.DenyCIDRs) && denyChars.MatchString(p.DenyHosts)
}
func (p CandidatePlan) inode() bool {
	st, e := os.Lstat(p.data())
	if e != nil || !st.IsDir() {
		return false
	}
	t := st.Sys().(*syscall.Stat_t)
	return uint64(t.Dev) == p.DataDevice && t.Ino == p.DataInode
}
func (p CandidatePlan) asOptions(cid string) OptionsPin {
	return OptionsPin{CID: cid, Name: "/" + p.name(), Image: p.Image, SpecSHA: p.SpecSHA, ArtifactSHA: p.ArtifactSHA, Data: p.data(), Bytes: p.Bytes}
}
func (p CandidatePlan) body() ([]byte, error) {
	if !p.valid() {
		return nil, ErrRuntime
	}
	env := []string{"DATABASE_DRIVER=sqlite", "DATABASE_PATH=/app/data/database.db", "TEMP_DIR=/app/data/temp", "THUMBS_DIR=/app/data/thumbs", "PORT=8091", "TELECLOUD_MASTER_KEY=", "LOG_GROUP_ID=", "DRIVE_WORKER_LEDGER_ROOT=/app/data/worker-ledger", "DRIVE_WORKER_PEER_UID=0", "DRIVE_WORKER_TOKEN_UID=0"}
	network := "none"
	if p.Private {
		network = "drivecloud-v2-app"
		env = append(env, p.profileEnv()...)
		env = append(env, "LISTEN_ADDR=0.0.0.0", "DRIVE_WORKER_SOCKET=/run/drive-worker/broker.sock", "DRIVE_WORKER_TOKEN_FILE=/run/drive-worker/app.token", "DRIVE_WORKER_EXPORT_ROOT=/app/worker-export", "DRIVE_REMOTE_DENY_CIDRS="+p.DenyCIDRs, "DRIVE_REMOTE_DENY_HOSTS="+p.DenyHosts)
	} else {
		env = append(env, "LISTEN_ADDR=127.0.0.1", "DRIVE_WORKER_SOCKET=/qa/nonexistent.sock", "DRIVE_WORKER_TOKEN_FILE=/qa/nonexistent-token", "DRIVE_WORKER_EXPORT_ROOT=/qa/nonexistent-export")
	}
	host := map[string]any{"NetworkMode": network, "Mounts": p.mounts(), "ReadonlyRootfs": true, "Privileged": false, "CapDrop": []string{"ALL"}, "SecurityOpt": []string{"no-new-privileges"}, "RestartPolicy": map[string]any{"Name": "no"}, "PidsLimit": 128, "Memory": 805306368, "MemorySwap": 805306368, "NanoCpus": 1000000000, "Tmpfs": map[string]string{"/tmp": "rw,noexec,nosuid,nodev,size=64m,mode=1777"}, "PublishAllPorts": false}
	exposed := map[string]any{}
	if p.Private {
		// Owner-approved production PRIVATE retains no hard CPU/RAM limits.
		host["Memory"] = int64(0)
		host["MemorySwap"] = int64(0)
		host["NanoCpus"] = int64(0)
		host["PidsLimit"] = int64(256)
		host["PortBindings"] = map[string]any{"8091/tcp": []map[string]string{{"HostIp": "127.0.0.1", "HostPort": strconv.Itoa(int(p.LoopbackPort))}}}
		exposed["8091/tcp"] = struct{}{}
	}
	return json.Marshal(map[string]any{"ExposedPorts": exposed, "Image": p.Image, "Hostname": p.name(), "User": "65532:65532", "WorkingDir": "/app", "Entrypoint": []string{"/app/telecloud"}, "Cmd": p.args(), "Env": env, "Labels": map[string]string{"io.drivecloud.update.job": p.Job, "io.drivecloud.update.artifact": p.ArtifactSHA}, "HostConfig": host})
}
func (p CandidatePin) matches(c dcInspect) bool {
	q := p.Plan
	if !q.valid() || !hexID.MatchString(p.CID) || c.ID != p.CID || c.Name != "/"+q.name() || c.Image != q.Image || c.Path != "/app/telecloud" || !slices.Equal(c.Args, q.args()) || c.RestartCount != 0 {
		return false
	}
	var cfg struct {
		User, WorkingDir, Hostname string
		Labels                     map[string]string
		Env                        []string
	}
	var host struct {
		NetworkMode, PidMode                        string
		ReadonlyRootfs, Privileged, PublishAllPorts bool
		PortBindings                                map[string]json.RawMessage
		CapAdd, CapDrop, SecurityOpt                []string
		RestartPolicy                               struct{ Name string }
	}
	network := "none"
	if q.Private {
		network = "drivecloud-v2-app"
	}
	if json.Unmarshal(c.Config, &cfg) != nil || !q.envOK(cfg.Env) || cfg.User != "65532:65532" || cfg.WorkingDir != "/app" || cfg.Hostname != q.name() || cfg.Labels["io.drivecloud.update.job"] != q.Job || cfg.Labels["io.drivecloud.update.artifact"] != q.ArtifactSHA || json.Unmarshal(c.HostConfig, &host) != nil || host.NetworkMode != network || host.PidMode != "" || !host.ReadonlyRootfs || host.Privileged || host.PublishAllPorts || len(host.CapAdd) != 0 || len(host.CapDrop) != 1 || host.CapDrop[0] != "ALL" || len(host.SecurityOpt) != 1 || (host.SecurityOpt[0] != "no-new-privileges" && host.SecurityOpt[0] != "no-new-privileges:true") || host.RestartPolicy.Name != "no" {
		return false
	}
	if !q.Private && len(host.PortBindings) != 0 {
		return false
	}
	if q.Private {
		var v []struct{ HostIp, HostPort string }
		if len(host.PortBindings) != 1 || json.Unmarshal(host.PortBindings["8091/tcp"], &v) != nil || len(v) != 1 || v[0].HostIp != "127.0.0.1" || v[0].HostPort != strconv.Itoa(int(q.LoopbackPort)) {
			return false
		}
	}
	allowed := map[string]candidateMount{}
	for _, m := range q.mounts() {
		allowed[m.Target] = m
	}
	tmp := false
	for _, m := range c.Mounts {
		if !tmp && m.Type == "tmpfs" && m.Destination == "/tmp" {
			tmp = true
			continue
		}
		v, ok := allowed[m.Destination]
		if !ok || m.Source != v.Source || m.Type != "bind" || m.RW == v.ReadOnly || m.Propagation != "rprivate" {
			return false
		}
		delete(allowed, m.Destination)
	}
	hash, e := c.digest()
	return len(allowed) == 0 && e == nil && hash == q.SpecSHA
}

type CandidateCheck func(context.Context) error

func (d *Docker) checkCandidateBoundary(ctx context.Context, p CandidatePlan, verify CandidateCheck) error {
	if ctx == nil || ctx.Err() != nil || !p.valid() || verify == nil || verify(ctx) != nil || !p.boundaryFiles(ctx, d) || p.Backup.Enabled && !p.backupHostReady(ctx, d, true) {
		return ErrRuntime
	}
	return nil
}

// Create never starts (or deletes) anything. Persist the NEW full ID before
// responding; ambiguous creates require reconciliation and never blind replay.
func (d *Docker) CreateCandidate(ctx context.Context, p CandidatePlan, verify CandidateCheck, remember func(context.Context, CandidatePin) error) (CandidatePin, error) {
	var out CandidatePin
	b, e := p.body()
	if e != nil || remember == nil || d.checkCandidateBoundary(ctx, p, verify) != nil {
		return out, ErrRuntime
	}
	r, e := d.req(ctx, "POST", "/v1.41/containers/create?name="+p.name(), 201, 32<<10, bytes.NewReader(b))
	if e != nil {
		return out, ErrRuntime
	}
	var ack struct {
		Id       string
		Warnings []string
	}
	if json.Unmarshal(r, &ack) != nil || !hexID.MatchString(ack.Id) {
		return out, ErrRuntime
	}
	out = CandidatePin{p, ack.Id}
	if remember(ctx, out) != nil || len(ack.Warnings) != 0 {
		return out, ErrRuntime
	}
	c, e := d.inspect(ctx, out.CID)
	if e != nil || !out.matches(c) || !candidateCreated(c.State) {
		return out, ErrRuntime
	}
	return out, nil
}
func candidateCreated(s dcState) bool {
	return s.Status == "created" && !s.Running && !s.Paused && !s.Restarting && !s.OOMKilled && !s.Dead && s.Pid == 0 && s.ExitCode == 0
}
func (d *Docker) StartCandidate(ctx context.Context, p CandidatePin, verify CandidateCheck) error {
	if d.checkCandidateBoundary(ctx, p.Plan, verify) != nil {
		return ErrRuntime
	}
	c, e := d.inspect(ctx, p.CID)
	if e != nil || !p.matches(c) || !candidateCreated(c.State) || d.candidateNetwork(ctx, p, c.State) != nil || d.others(ctx, p.CID, p.Plan.data()) != nil || d.checkCandidateBoundary(ctx, p.Plan, verify) != nil {
		return ErrRuntime
	}
	return d.startOnce(ctx, p.CID)
}
func (d *Docker) ObserveCandidate(ctx context.Context, p CandidatePin) (Observed, error) {
	c, e := d.inspect(ctx, p.CID)
	if e != nil || !p.matches(c) || !p.Plan.inode() || d.candidateNetwork(ctx, p, c.State) != nil {
		return Observed{}, ErrRuntime
	}
	proc, e := d.process(p.Plan.asOptions(p.CID), c.State)
	if e != nil {
		return Observed{}, ErrRuntime
	}
	check, e := d.inspect(ctx, p.CID)
	if e != nil || !p.matches(check) || check.State != c.State || !p.Plan.inode() || d.candidateNetwork(ctx, p, check.State) != nil || !d.candidateBinding(ctx, p, check.State) {
		return Observed{}, ErrRuntime
	}
	return Observed{p.CID, p.Plan.SpecSHA, p.Plan.ArtifactSHA, proc}, nil
}
func (d *Docker) SealCandidate(ctx context.Context, p CandidatePin) error {
	c, e := d.inspect(ctx, p.CID)
	s := c.State
	if e != nil || !p.matches(c) || !p.Plan.inode() || s.Status != "exited" || s.Running || s.Paused || s.Restarting || s.OOMKilled || s.Dead || s.Pid != 0 || s.ExitCode != 0 || s.FinishedAt == "" {
		return ErrRuntime
	}
	return d.others(ctx, p.CID, p.Plan.data())
}

// Only disposable network-none trial may be torn down by the preactivation
// path. Private admission is irreversible and cannot trigger this rollback.
func (d *Docker) StopCandidate(ctx context.Context, p CandidatePin, prior Observed, verify CandidateCheck) error {
	if p.Plan.Private || d.checkCandidateBoundary(ctx, p.Plan, verify) != nil {
		return ErrRuntime
	}
	o, e := d.ObserveCandidate(ctx, p)
	if e != nil || o != prior || d.others(ctx, p.CID, p.Plan.data()) != nil || d.checkCandidateBoundary(ctx, p.Plan, verify) != nil {
		return ErrRuntime
	}
	if _, e = d.req(ctx, "POST", "/v1.41/containers/"+p.CID+"/kill?signal=SIGTERM", 204, 0, nil); e != nil {
		return ErrRuntime
	}
	t := time.NewTicker(250 * time.Millisecond)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return ErrRuntime
		case <-t.C:
			c, e := d.inspect(ctx, p.CID)
			if e != nil || !p.matches(c) {
				return ErrRuntime
			}
			if c.State.Running {
				continue
			}
			return d.SealCandidate(ctx, p)
		}
	}
}
