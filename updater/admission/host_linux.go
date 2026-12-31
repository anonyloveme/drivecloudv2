//go:build linux

package admission

import (
	"bytes"
	"context"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"golang.org/x/sys/unix"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"syscall"
	b "telecloud/updatebridge"
	up "telecloud/updater"
	"telecloud/updater/authevidence"
	ht "telecloud/updater/hosttransition"
	tx "telecloud/updater/transaction"
	"time"
)

const jail = "/var/lib/drivecloud-updater/auth-jail"
const appUID = 65532

var safeAbsolute = regexp.MustCompile("^/[A-Za-z0-9._/-]{1,768}$")
var safeDB = regexp.MustCompile("^[A-Za-z0-9_][A-Za-z0-9_.-]{0,71}[.](sqlite|sqlite3|db)$")

func trusted(p string, dir bool) bool {
	if !filepath.IsAbs(p) || filepath.Clean(p) != p {
		return false
	}
	for q := p; ; q = filepath.Dir(q) {
		st, e := os.Lstat(q)
		if e != nil || st.Mode()&os.ModeSymlink != 0 {
			return false
		}
		sys, ok := st.Sys().(*syscall.Stat_t)
		if !ok || sys.Uid != 0 || st.Mode().Perm()&0022 != 0 {
			return false
		}
		if q == p && !dir {
			if !st.Mode().IsRegular() || sys.Nlink != 1 || st.Mode()&(os.ModeSetuid|os.ModeSetgid) != 0 {
				return false
			}
		} else if !st.IsDir() {
			return false
		}
		if q == "/" {
			return true
		}
	}
}

type boundedBuffer struct {
	bytes.Buffer
	cap int
}

func (w *boundedBuffer) Write(p []byte) (int, error) {
	if w.Len()+len(p) > w.cap {
		return 0, io.ErrShortBuffer
	}
	return w.Buffer.Write(p)
}

type authResolver func(context.Context, tx.Identity) (authevidence.Source, error)
type authCapture func(string, string, bool) (authevidence.Source, error)

func matchesCaptured(s authevidence.Source, capture authCapture) bool {
	if !s.Valid() || capture == nil {
		return false
	}
	got, e := capture(s.Dir, s.Name, s.Stopped)
	return e == nil && got == s
}
func sourceValid(s authevidence.Source) bool {
	return safeAbsolute.MatchString(s.Dir) && filepath.Clean(s.Dir) == s.Dir && s.Dir != "/" && trusted(filepath.Dir(s.Dir), true) && safeDB.MatchString(s.Name) && matchesCaptured(s, authevidence.Capture)
}

// No result may escape a changed root-authoritative runtime/source binding.
func sameAuthSource(ctx context.Context, i tx.Identity, before authevidence.Source, resolve authResolver, check func(authevidence.Source) bool) bool {
	if ctx == nil || ctx.Err() != nil || resolve == nil || check == nil {
		return false
	}
	after, e := resolve(ctx, i)
	return e == nil && after == before && check(after) && ctx.Err() == nil
}
func jailProbe(resolver authResolver) observe {
	return func(ctx context.Context, i tx.Identity, session string, reauth bool) (Binding, error) {
		if ctx == nil || ctx.Err() != nil {
			return Binding{}, errDenied
		}
		// Bound the two independent root observations as well as the jailed query.
		ctx, cancel := context.WithTimeout(ctx, 12*time.Second)
		defer cancel()
		source, e := resolver(ctx, i)
		if e != nil || !sourceValid(source) || source.Stopped && reauth {
			return Binding{}, errDenied
		}
		dir := source.Dir
		for _, p := range []string{"/usr/bin/systemd-run", jail + "/bin/drivecloud-auth-read"} {
			if !trusted(p, false) {
				return Binding{}, errDenied
			}
		}
		if !trusted(jail+"/evidence", true) {
			return Binding{}, errDenied
		}
		raw, e := json.Marshal(source.Request(session, reauth))
		if e != nil {
			return Binding{}, errDenied
		}
		defer clear(raw)
		args := []string{"--system", "--quiet", "--pipe", "--wait", "--collect", "--service-type=exec", "-p", "RuntimeMaxSec=4s", "-p", "TimeoutStopSec=1s", "-p", "KillMode=control-group", "-p", "User=65532", "-p", "Group=65532", "-p", "SupplementaryGroups=", "-p", "RootDirectory=" + jail, "-p", "ProtectSystem=strict", "-p", "BindReadOnlyPaths=" + dir + ":/evidence", "-p", "PrivateNetwork=yes", "-p", "PrivateDevices=yes", "-p", "ProtectHome=yes", "-p", "NoNewPrivileges=yes", "-p", "CapabilityBoundingSet=", "-p", "RestrictSUIDSGID=yes", "-p", "RestrictNamespaces=yes", "-p", "MemoryMax=128M", "-p", "TasksMax=24", "-p", "LimitCORE=0", "-p", "UMask=0077", "-p", "MountAPIVFS=no", "--", "/bin/drivecloud-auth-read"}
		cmd := exec.CommandContext(ctx, "/usr/bin/systemd-run", args...)
		cmd.Env = []string{"LANG=C", "PATH=/usr/bin:/bin"}
		cmd.Stdin = bytes.NewReader(raw)
		out := &boundedBuffer{cap: 1024}
		cmd.Stdout = out
		cmd.Stderr = io.Discard
		cmd.WaitDelay = time.Second
		if cmd.Run() != nil || ctx.Err() != nil {
			return Binding{}, errDenied
		}
		defer clear(out.Bytes())
		var v Binding
		if up.CanonicalDecode(out.Bytes(), &v) != nil || !sameAuthSource(ctx, i, source, resolver, sourceValid) {
			clear(v.Verifier)
			return Binding{}, errDenied
		}
		return v, nil
	}
}

type fileRate struct {
	dir string
	mu  sync.Mutex
}
type counts struct {
	Window int64 `json:"window"`
	Count  uint8 `json:"count"`
}

func openRate(dir string) (*fileRate, error) {
	if !trusted(dir, true) {
		return nil, tx.ErrState
	}
	st, e := os.Lstat(dir)
	if e != nil || st.Mode().Perm() != 0700 {
		return nil, tx.ErrState
	}
	p := filepath.Join(dir, "admission-rate.json")
	if !trusted(p, false) {
		return nil, tx.ErrState
	}
	st, e = os.Lstat(p)
	if e != nil || st.Mode().Perm() != 0600 {
		return nil, tx.ErrState
	}
	return &fileRate{dir: dir}, nil
}
func (r *fileRate) Consume(now time.Time) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	p := filepath.Join(r.dir, "admission-rate.json")
	if _, e := openRate(r.dir); e != nil {
		return tx.ErrState
	}
	d, e := os.Open(r.dir)
	if e != nil {
		return tx.ErrState
	}
	defer d.Close()
	if unix.Flock(int(d.Fd()), unix.LOCK_EX|unix.LOCK_NB) != nil {
		return errRate
	}
	defer unix.Flock(int(d.Fd()), unix.LOCK_UN)
	f, e := os.Open(p)
	if e != nil {
		return tx.ErrState
	}
	raw, e := io.ReadAll(io.LimitReader(f, 129))
	ce := f.Close()
	var x counts
	if e != nil || ce != nil || len(raw) > 128 || up.CanonicalDecode(raw, &x) != nil || x.Count > 5 || (x.Window == 0) != (x.Count == 0) || x.Window < 0 || now.Unix() < x.Window {
		return tx.ErrState
	}
	if x.Window == 0 || now.Unix()-x.Window >= 900 {
		x = counts{Window: now.Unix()}
	}
	if x.Count >= 5 {
		return errRate
	}
	x.Count++
	raw, _ = json.Marshal(x)
	tmp, e := os.CreateTemp(r.dir, ".admission-rate-*")
	if e != nil {
		return tx.ErrState
	}
	tmpName := tmp.Name()
	defer os.Remove(tmpName)
	n, e := tmp.Write(raw)
	syncErr := tmp.Sync()
	closeErr := tmp.Close()
	if e != nil || n != len(raw) || syncErr != nil || closeErr != nil || os.Rename(tmpName, p) != nil || d.Sync() != nil {
		return tx.ErrState
	}
	return nil
}

// New constructs from independently provisioned trust. Never initializes trust,
// creates missing journals, chooses default principals, or fetches credentials.
func New(cfg Config, store tx.Store, driver tx.Driver) (*Service, error) {
	if os.Geteuid() != 0 || cfg.Current == nil || cfg.AuthEvidence == nil || cfg.AuthData == nil || cfg.ReadyFor == nil || cfg.RequireApplyRoute == nil || (cfg.VerifyApplyRoute != nil && !tx.CanonicalRouteOrigin(cfg.RouteOrigin)) || cfg.StoppedAuth == nil || len(cfg.ActorSHA) != 64 || strings.ToLower(cfg.ActorSHA) != cfg.ActorSHA {
		return nil, tx.ErrState
	}
	actor, e := hex.DecodeString(cfg.ActorSHA)
	if e != nil || subtle.ConstantTimeCompare(actor, make([]byte, 32)) == 1 {
		return nil, tx.ErrState
	}
	cred, e := hex.DecodeString(cfg.CredentialSHA)
	if e != nil || len(cred) != 32 || strings.ToLower(cfg.CredentialSHA) != cfg.CredentialSHA || subtle.ConstantTimeCompare(cred, make([]byte, 32)) == 1 {
		return nil, tx.ErrState
	}
	p, e := up.LoadTrustedPolicy(cfg.PolicyFile)
	if e != nil || p.Architecture != "arm64" {
		return nil, tx.ErrState
	}
	rate, e := openRate(cfg.RateDir)
	if e != nil {
		return nil, e
	}
	s := &Service{readyFor: cfg.ReadyFor, requireApplyRoute: cfg.RequireApplyRoute, routeOrigin: cfg.RouteOrigin, verifyApplyRoute: cfg.VerifyApplyRoute, current: cfg.Current, observe: jailProbe(cfg.AuthEvidence), catalog: &verifiedCatalog{base: p}, rate: rate, actor: cfg.ActorSHA, credential: cfg.CredentialSHA}
	eng, e := tx.New(store, s, driver)
	if e != nil {
		return nil, e
	}
	s.Engine = eng
	return s, nil
}

// NewDirect cannot fall back to an ordinary service if actual host lineage
// is missing. All stock session/current state/rate/route/ready checks continue.
func NewDirect(ctx context.Context, host *ht.HostAuthority, cfg Config, store tx.Store, driver tx.Driver) (*Service, error) {
	if host == nil || host.RequireHost(ctx, ht.GateFactory) != nil {
		return nil, tx.ErrState
	}
	s, e := New(cfg, store, driver)
	if e != nil {
		return nil, e
	}
	s.direct = true
	s.host = host
	if s.requireHost(ctx, ht.GateFactory) != nil {
		return nil, tx.ErrState
	}
	return s, nil
}

// ServeActivated accepts exactly one already-owned systemd socket. This never
// unlinks or rebinds a socket nor widens an arbitrary filesystem path.
func (s *Service) ServeActivated(ctx context.Context, file *os.File) error {
	if s.requireHost(ctx, ht.GateAdmissionHandle) != nil {
		return tx.ErrState
	}
	if s == nil || s.Engine == nil || file == nil || os.Geteuid() != 0 || !trusted(filepath.Dir(b.Socket), true) {
		return tx.ErrState
	}
	st, e := os.Lstat(b.Socket)
	if e != nil || st.Mode()&os.ModeSocket == 0 || st.Mode().Perm() != 0660 {
		return tx.ErrState
	}
	sys := st.Sys().(*syscall.Stat_t)
	if sys.Uid != 0 || sys.Gid != appUID {
		return tx.ErrState
	}
	ln, e := net.FileListener(file)
	if e != nil {
		return tx.ErrState
	}
	defer ln.Close()
	u, ok := ln.(*net.UnixListener)
	if !ok || u.Addr().String() != b.Socket {
		return tx.ErrState
	}
	end := context.AfterFunc(ctx, func() { _ = ln.Close() })
	defer end()
	limit := make(chan struct{}, 4)
	var wg sync.WaitGroup
	defer wg.Wait()
	for {
		c, e := u.AcceptUnix()
		if e != nil {
			if ctx.Err() != nil || errors.Is(e, net.ErrClosed) {
				return nil
			}
			return tx.ErrState
		}
		select {
		case limit <- struct{}{}:
			wg.Add(1)
			go func(conn *net.UnixConn) {
				defer wg.Done()
				defer func() { <-limit }()
				b.ServeAppPeer(ctx, conn, appUID, s)
			}(c)
		default:
			_ = c.Close()
		}
	}
}
