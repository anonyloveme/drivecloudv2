//go:build linux

// Package hostclient implements local Linux host operations. It deliberately
// does not accept shell, image tags, daemon hosts or container names from HTTP.
package hostclient

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptrace"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"syscall"
	ht "telecloud/updater/hosttransition"
	"time"
)

var ErrRuntime = errors.New("host_runtime_unverified")
var hexID = regexp.MustCompile("^[a-f0-9]{64}$")
var runtimeName = regexp.MustCompile("^/drivecloud-v2-[a-z][a-z0-9-]{1,64}$")

type Docker struct {
	client *http.Client
	proc   string
	// MountProjectionProvider is set exactly once by the protected normal updater.
	MountProjectionProvider MountProjectionProvider
	direct                  bool
	directHost              *ht.HostAuthority
}

func securedSocket(path string) bool {
	s, e := os.Lstat(path)
	if e != nil || s.Mode()&os.ModeSocket == 0 || s.Mode().Perm()&0007 != 0 {
		return false
	}
	v, ok := s.Sys().(*syscall.Stat_t)
	if !ok || v.Uid != 0 {
		return false
	}
	for d := filepath.Dir(path); ; d = filepath.Dir(d) {
		s, e = os.Lstat(d)
		if e != nil || !s.IsDir() || s.Mode().Perm()&0022 != 0 || s.Sys().(*syscall.Stat_t).Uid != 0 {
			return false
		}
		if d == "/" {
			break
		}
	}
	return true
}
func NewDocker() (*Docker, error) {
	const sock = "/run/docker.sock"
	if !securedSocket(sock) {
		return nil, ErrRuntime
	}
	t := &http.Transport{Proxy: nil, DisableCompression: true, DisableKeepAlives: true, MaxResponseHeaderBytes: 32 << 10, ResponseHeaderTimeout: 12 * time.Second, DialContext: func(ctx context.Context, network, addr string) (net.Conn, error) {
		if network != "tcp" || addr != "docker:80" || !securedSocket(sock) {
			return nil, ErrRuntime
		}
		var nd net.Dialer
		conn, e := nd.DialContext(ctx, "unix", sock)
		if e != nil {
			return nil, ErrRuntime
		}
		u, ok := conn.(*net.UnixConn)
		if !ok {
			conn.Close()
			return nil, ErrRuntime
		}
		raw, e := u.SyscallConn()
		if e != nil {
			conn.Close()
			return nil, ErrRuntime
		}
		good := false
		e = raw.Control(func(fd uintptr) {
			cred, e := syscall.GetsockoptUcred(int(fd), syscall.SOL_SOCKET, syscall.SO_PEERCRED)
			good = e == nil && cred != nil && cred.Uid == 0
		})
		if e != nil || !good {
			conn.Close()
			return nil, ErrRuntime
		}
		return conn, nil
	}}
	return &Docker{client: &http.Client{Transport: t, Timeout: 15 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return ErrRuntime }}, proc: "/proc"}, nil
}
func (d *Docker) req(ctx context.Context, method, path string, expect int, max int64, body io.Reader) ([]byte, error) {
	return d.request(ctx, method, path, expect, max, body, false)
}

// errStartAckUnknown is not success. A caller with a durable exact start
// intent may only enter its existing bounded read-only observation path.
var errStartAckUnknown = errors.New("host_start_ack_unknown")

func startMayObserve(ctx context.Context, e error) bool {
	return ctx != nil && ctx.Err() == nil && (e == nil || e == errStartAckUnknown)
}

// Only this fixed one-shot mutation may classify a no-response wire timeout.
// Other Docker calls retain the original generic failure behavior.
func (d *Docker) startOnce(ctx context.Context, cid string) error {
	if !hexID.MatchString(cid) {
		return ErrRuntime
	}
	_, e := d.request(ctx, "POST", "/v1.41/containers/"+cid+"/start", 204, 0, nil, true)
	return e
}

func (d *Docker) request(ctx context.Context, method, path string, expect int, max int64, body io.Reader, start bool) ([]byte, error) {
	if !d.hostReady(ctx) {
		return nil, ErrRuntime
	}
	if ctx == nil || d == nil || d.client == nil || !strings.HasPrefix(path, "/v1.41/") || strings.ContainsAny(path, "#\x00\r\n") {
		return nil, ErrRuntime
	}
	// WroteRequest alone does not prove daemon execution. It narrows ambiguity
	// to exactly one complete request write; a real running generation must
	// still be proven separately. Never classify partial replies or replays.
	var writes, complete atomic.Int32
	var responseByte atomic.Bool
	if start {
		if ctx.Err() != nil || method != "POST" || expect != 204 || max != 0 || body != nil ||
			!strings.HasPrefix(path, "/v1.41/containers/") || !strings.HasSuffix(path, "/start") ||
			!hexID.MatchString(strings.TrimSuffix(strings.TrimPrefix(path, "/v1.41/containers/"), "/start")) {
			return nil, ErrRuntime
		}
		ctx = httptrace.WithClientTrace(ctx, &httptrace.ClientTrace{
			WroteRequest: func(i httptrace.WroteRequestInfo) {
				writes.Add(1)
				if i.Err == nil {
					complete.Add(1)
				}
			},
			GotFirstResponseByte: func() { responseByte.Store(true) },
		})
	}
	rq, e := http.NewRequestWithContext(ctx, method, "http://docker"+path, body)
	if e != nil {
		return nil, ErrRuntime
	}
	if body != nil {
		rq.Header.Set("Content-Type", "application/json")
	}
	rr, e := d.client.Do(rq)
	if e != nil {
		var n net.Error
		if start && rr == nil && ctx.Err() == nil && writes.Load() == 1 && complete.Load() == 1 &&
			!responseByte.Load() && errors.As(e, &n) && n.Timeout() {
			return nil, errStartAckUnknown
		}
		return nil, ErrRuntime
	}
	defer rr.Body.Close()
	if rr.StatusCode != expect || rr.ContentLength > max {
		return nil, ErrRuntime
	}
	b, e := io.ReadAll(io.LimitReader(rr.Body, max+1))
	if e != nil || int64(len(b)) > max {
		return nil, ErrRuntime
	}
	return b, nil
}

type OptionsPin struct {
	CID, Name, Image, SpecSHA, ArtifactSHA, Data string
	Bytes                                        int64
	Restart                                      int
}

// SpecSHA is the canonical digest of operator-provisioned expected immutable
// Docker config/host config/mounts/command. Never initialize a pin from an
// untrusted process or derive new trust from live observations.
func (p OptionsPin) Valid() bool {
	return hexID.MatchString(p.CID) && runtimeName.MatchString(p.Name) && strings.HasPrefix(p.Image, "sha256:") && hexID.MatchString(strings.TrimPrefix(p.Image, "sha256:")) && hexID.MatchString(p.SpecSHA) && hexID.MatchString(p.ArtifactSHA) && filepath.IsAbs(p.Data) && p.Data != "/" && filepath.Clean(p.Data) == p.Data && p.Bytes >= 64 && p.Bytes <= 256<<20 && p.Restart >= 0
}

type dcMount struct {
	Type, Source, Destination, Propagation string
	RW                                     bool
}
type dcState struct {
	Status                                       string
	Running, Paused, Restarting, OOMKilled, Dead bool
	Pid, ExitCode                                int
	StartedAt, FinishedAt                        string
}
type dcInspect struct {
	ID, Name, Image, Path string
	Args                  []string
	RestartCount          int
	State                 dcState
	HostConfig, Config    json.RawMessage
	Mounts                []dcMount
}

func (d *Docker) inspect(ctx context.Context, id string) (dcInspect, error) {
	var c dcInspect
	if !hexID.MatchString(id) {
		return c, ErrRuntime
	}
	b, e := d.req(ctx, "GET", "/v1.41/containers/"+id+"/json", 200, 4<<20, nil)
	if e != nil {
		return c, e
	}
	if e = json.Unmarshal(b, &c); e != nil || c.ID != id || len(c.Mounts) > 256 {
		return dcInspect{}, ErrRuntime
	}
	return c, nil
}
func sha(b []byte) string { x := sha256.Sum256(b); return hex.EncodeToString(x[:]) }
func normalized(b []byte) (any, error) {
	var x any
	d := json.NewDecoder(bytes.NewReader(b))
	d.UseNumber()
	if d.Decode(&x) != nil || x == nil {
		return nil, ErrRuntime
	}
	return x, nil
}
func (c dcInspect) digest() (string, error) {
	a, e := normalized(c.Config)
	if e != nil {
		return "", e
	}
	b, e := normalized(c.HostConfig)
	if e != nil || !workerUnambiguous(c.HostConfig) {
		return "", ErrRuntime
	}
	// Moby 29.4.3 adapts the absent OOM-disable pointer to false at
	// create, then ContainerStart revalidates resources and clears it to
	// null on cgroup v2 (where disabling OOM killing is unsupported).
	// These two explicit encodings both retain OOM killing. Never accept
	// true, a missing field, another type or duplicate case/key.
	host, ok := b.(map[string]any)
	if !ok {
		return "", ErrRuntime
	}
	value, present := host["OomKillDisable"]
	if !present {
		return "", ErrRuntime
	}
	switch disable := value.(type) {
	case nil:
	case bool:
		if disable {
			return "", ErrRuntime
		}
	default:
		return "", ErrRuntime
	}
	// Canonical representation of "not disabled" only. Every other
	// resource/security field remains part of the exact host-config pin.
	host["OomKillDisable"] = false
	// Docker 29.4 and earlier expose mount points from a map in inspect.
	// Canonicalize only the outer observation of a unique, non-overlapping
	// destination set. Neither the actual configured mount order nor any
	// source, type, propagation, access bit, Config/HostConfig or argv is
	// altered. Refuse ambiguous destinations instead of sorting them away.
	mounts := slices.Clone(c.Mounts)
	seen := make(map[string]bool, len(mounts))
	for _, m := range mounts {
		d := m.Destination
		if !filepath.IsAbs(d) || d == "/" || filepath.Clean(d) != d || strings.IndexByte(d, 0) >= 0 || seen[d] {
			return "", ErrRuntime
		}
		seen[d] = true
	}
	for d := range seen {
		for parent := filepath.Dir(d); parent != "/"; parent = filepath.Dir(parent) {
			if seen[parent] {
				return "", ErrRuntime
			}
		}
	}
	slices.SortFunc(mounts, func(x, y dcMount) int { return strings.Compare(x.Destination, y.Destination) })
	p, e := json.Marshal([]any{c.Image, c.Path, c.Args, a, b, mounts})
	if e != nil {
		return "", ErrRuntime
	}
	return sha(p), nil
}
func safeMainArgs(args []string) bool {
	seen := map[string]bool{}
	for _, value := range args {
		if !strings.HasPrefix(value, "-") {
			return false
		}
		k := strings.TrimPrefix(strings.TrimPrefix(value, "-"), "-")
		if (k != "staged-readiness" && k != "preserve-migration-cleanup") || seen[k] {
			return false
		}
		seen[k] = true
	}
	return true
}
func (c dcInspect) matches(p OptionsPin) bool {
	if !p.Valid() || c.ID != p.CID || c.Name != p.Name || c.Image != p.Image || c.Path != "/app/telecloud" || !safeMainArgs(c.Args) || c.RestartCount != p.Restart {
		return false
	}
	var run struct{ User, WorkingDir string }
	var h struct {
		Privileged, ReadonlyRootfs    bool
		PidMode, IpcMode, NetworkMode string
		CapAdd, CapDrop, SecurityOpt  []string
		RestartPolicy                 struct{ Name string }
	}
	if json.Unmarshal(c.Config, &run) != nil || json.Unmarshal(c.HostConfig, &h) != nil || run.User != "65532:65532" || run.WorkingDir != "/app" || h.Privileged || !h.ReadonlyRootfs || h.PidMode != "" || h.IpcMode == "host" || h.NetworkMode != "drivecloud-v2-app" || len(h.CapAdd) != 0 || len(h.CapDrop) != 1 || !strings.EqualFold(h.CapDrop[0], "all") || len(h.SecurityOpt) != 1 || (h.SecurityOpt[0] != "no-new-privileges" && h.SecurityOpt[0] != "no-new-privileges:true") || h.RestartPolicy.Name != "no" {
		return false
	}
	mounts := 0
	for _, m := range c.Mounts {
		if m.Destination == "/app/data" {
			if m.Type != "bind" || m.Source != p.Data || !m.RW || m.Propagation != "rprivate" {
				return false
			}
			mounts++
		}
	}
	v, e := c.digest()
	return mounts == 1 && e == nil && v == p.SpecSHA
}
func overlaps(a, b string) bool {
	return a == b || a == "/" || b == "/" || strings.HasPrefix(a, b+"/") || strings.HasPrefix(b, a+"/")
}
func (d *Docker) others(ctx context.Context, except, data string) error {
	if d.MountProjectionProvider != nil {
		return d.projectedMountAliases(ctx, except, data, "", nil, false, true)
	}
	b, e := d.req(ctx, "GET", "/v1.41/containers/json?all=1", 200, 4<<20, nil)
	if e != nil {
		return e
	}
	b, e = d.resolveListVolumeSources(ctx, b)
	if e != nil {
		return e
	}
	var v []struct {
		Id, State string
		Mounts    []dcMount
	}
	if json.Unmarshal(b, &v) != nil || len(v) > 1024 {
		return ErrRuntime
	}
	found := false
	for _, r := range v {
		if !hexID.MatchString(r.Id) {
			return ErrRuntime
		}
		if r.Id == except {
			if found {
				return ErrRuntime
			}
			found = true
			continue
		}
		switch r.State {
		case "exited", "created":
			continue
		case "running", "paused", "restarting", "removing", "dead":
		default:
			return ErrRuntime
		}
		for _, m := range r.Mounts {
			if m.Type == "tmpfs" {
				continue
			}
			if !filepath.IsAbs(m.Source) || filepath.Clean(m.Source) != m.Source || overlaps(data, m.Source) {
				return ErrRuntime
			}
		}
	}
	if !found {
		return ErrRuntime
	}
	return nil
}
func (d *Docker) process(p OptionsPin, s dcState) (string, error) {
	if !s.Running || s.Status != "running" || s.Paused || s.Restarting || s.OOMKilled || s.Dead || s.Pid < 2 {
		return "", ErrRuntime
	}
	path := filepath.Join(d.proc, strconv.Itoa(s.Pid))
	cg, e := os.ReadFile(filepath.Join(path, "cgroup"))
	if e != nil || len(cg) > 32<<10 || !(strings.Contains(string(cg), "/docker-"+p.CID+".scope\n") || strings.Contains(string(cg), "/docker/"+p.CID+"\n")) {
		return "", ErrRuntime
	}
	statb, e := os.ReadFile(filepath.Join(path, "stat"))
	if e != nil || len(statb) > 8192 {
		return "", ErrRuntime
	}
	i := bytes.LastIndex(statb, []byte(") "))
	if i < 0 {
		return "", ErrRuntime
	}
	fields := strings.Fields(string(statb[i+2:]))
	if len(fields) < 20 {
		return "", ErrRuntime
	}
	ticks, e := strconv.ParseUint(fields[19], 10, 64)
	if e != nil || ticks == 0 {
		return "", ErrRuntime
	}
	f, e := os.Open(filepath.Join(path, "exe"))
	if e != nil {
		return "", ErrRuntime
	}
	defer f.Close()
	st, e := f.Stat()
	if e != nil || !st.Mode().IsRegular() || st.Size() != p.Bytes {
		return "", ErrRuntime
	}
	h := sha256.New()
	n, e := io.Copy(h, io.LimitReader(f, p.Bytes+1))
	if e != nil || n != p.Bytes || hex.EncodeToString(h.Sum(nil)) != p.ArtifactSHA {
		return "", ErrRuntime
	}
	st2, e := os.Stat(filepath.Join(path, "exe"))
	if e != nil || !os.SameFile(st, st2) {
		return "", ErrRuntime
	}
	return fmt.Sprintf("%d/%d/%s", s.Pid, ticks, s.StartedAt), nil
}

type Observed struct{ CID, SpecSHA, ArtifactSHA, Process string }

func (d *Docker) Observe(ctx context.Context, p OptionsPin) (Observed, error) {
	c, e := d.inspect(ctx, p.CID)
	if e != nil || !c.matches(p) {
		return Observed{}, ErrRuntime
	}
	proc, e := d.process(p, c.State)
	if e != nil {
		return Observed{}, e
	}
	q, e := d.inspect(ctx, p.CID)
	if e != nil || !q.matches(p) || q.State != c.State {
		return Observed{}, ErrRuntime
	}
	return Observed{p.CID, p.SpecSHA, p.ArtifactSHA, proc}, nil
}

// Stop sends ONLY SIGTERM once to the full immutable CID verified against the
// exact process birth/ELF. It never calls docker stop (which can force-kill).
// The caller must hold durable gate/writer proofs. A lost acknowledgement
// MUST be reconciled by observing, never issuing a second signal blindly.
func (d *Docker) Stop(ctx context.Context, p OptionsPin, prior Observed, fullyFenced func() bool) error {
	if fullyFenced == nil || !fullyFenced() {
		return ErrRuntime
	}
	seen, e := d.Observe(ctx, p)
	if e != nil || prior != seen || d.others(ctx, p.CID, p.Data) != nil || !fullyFenced() {
		return ErrRuntime
	}
	_, e = d.req(ctx, "POST", "/v1.41/containers/"+p.CID+"/kill?signal=SIGTERM", 204, 0, nil)
	if e != nil {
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
			if e != nil || !c.matches(p) {
				return ErrRuntime
			}
			if c.State.Running || c.State.Restarting {
				continue
			}
			return d.Seal(ctx, p)
		}
	}
}

// Seal is re-run immediately before and during the copy. A read-only bind on
// another active container also fails closed (e.g. old Telegram client reuse).
// Independent app/broker/host-process admission seals remain required.
func (d *Docker) Seal(ctx context.Context, p OptionsPin) error {
	c, e := d.inspect(ctx, p.CID)
	s := c.State
	if e != nil || !c.matches(p) || s.Status != "exited" || s.Running || s.Restarting || s.Paused || s.OOMKilled || s.Dead || s.Pid != 0 || s.ExitCode != 0 || s.FinishedAt == "" {
		return ErrRuntime
	}
	return d.others(ctx, p.CID, p.Data)
}
