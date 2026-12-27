//go:build linux

package gateway

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"syscall"
	"time"
)

type Controller struct {
	g                    *Gate
	boot, upstream, host string
	grant                func() (AdmissionGrant, error)
	now                  func() time.Time
	probe                func(context.Context, AdmissionGrant) error
}

// A control host proves exact active CID/identity independently and writes a
// short-lived root-owned grant subsequently consumed ONLY by a root Unix peer.
// No browser-provided URL, release identity, credentials or status is accepted.
func NewController(g *Gate, host, upstream, grantFile string) (*Controller, error) {
	if g == nil || g.host != host || upstream == "" || gateConfigPath(grantFile) != nil {
		return nil, ErrGate
	}
	var id [16]byte
	if _, e := rand.Read(id[:]); e != nil {
		return nil, ErrGate
	}
	c := &Controller{g: g, boot: hex.EncodeToString(id[:]), upstream: upstream, host: host, now: time.Now}
	c.grant = func() (AdmissionGrant, error) { var v AdmissionGrant; e := secureSmallJSON(grantFile, &v); return v, e }
	c.probe = c.localProbe
	return c, nil
}
func gateConfigPath(p string) error {
	if !filepath.IsAbs(p) || filepath.Clean(p) != p || p == "/" {
		return ErrGate
	}
	for d := filepath.Dir(p); ; d = filepath.Dir(d) {
		st, e := os.Lstat(d)
		if e != nil || !st.IsDir() || st.Mode().Perm()&0022 != 0 || st.Sys().(*syscall.Stat_t).Uid != 0 {
			return ErrGate
		}
		if d == "/" {
			return nil
		}
	}
}
func secureSmallJSON(p string, v any) error {
	if gateConfigPath(p) != nil {
		return ErrGate
	}
	fd, e := syscall.Open(p, syscall.O_RDONLY|syscall.O_CLOEXEC|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if e != nil {
		return ErrGate
	}
	f := os.NewFile(uintptr(fd), "receipt")
	defer f.Close()
	s, e := f.Stat()
	if e != nil || !s.Mode().IsRegular() || s.Mode().Perm()&0022 != 0 || s.Sys().(*syscall.Stat_t).Uid != 0 || s.Sys().(*syscall.Stat_t).Nlink != 1 || s.Size() < 2 || s.Size() > 4096 {
		return ErrGate
	}
	b, e := io.ReadAll(io.LimitReader(f, 4097))
	if e != nil || int64(len(b)) != s.Size() {
		return ErrGate
	}
	if e = canonical(b, v); e != nil {
		return e
	}
	s2, e := os.Lstat(p)
	if e != nil || !os.SameFile(s, s2) {
		return ErrGate
	}
	return nil
}
func canonical(b []byte, v any) error {
	d := json.NewDecoder(bytes.NewReader(b))
	d.DisallowUnknownFields()
	if d.Decode(v) != nil {
		return ErrGate
	}
	raw, e := json.Marshal(v)
	if e != nil || !bytes.Equal(raw, b) {
		return ErrGate
	}
	return nil
}
func framedRead(r io.Reader, v any) error {
	var n [4]byte
	if _, e := io.ReadFull(r, n[:]); e != nil {
		return ErrGate
	}
	l := binary.BigEndian.Uint32(n[:])
	if l < 2 || l > 4096 {
		return ErrGate
	}
	b := make([]byte, l)
	if _, e := io.ReadFull(r, b); e != nil {
		return ErrGate
	}
	return canonical(b, v)
}
func framedWrite(w io.Writer, v any) error {
	b, e := json.Marshal(v)
	if e != nil || len(b) > 4096 {
		return ErrGate
	}
	var n [4]byte
	binary.BigEndian.PutUint32(n[:], uint32(len(b)))
	v2 := append(n[:], b...)
	for len(v2) > 0 {
		n, e := w.Write(v2)
		if e != nil || n == 0 {
			return ErrGate
		}
		v2 = v2[n:]
	}
	return nil
}
func rootPeer(conn *net.UnixConn) bool {
	if conn == nil {
		return false
	}
	r, e := conn.SyscallConn()
	if e != nil {
		return false
	}
	ok := false
	e = r.Control(func(fd uintptr) {
		v, e := syscall.GetsockoptUcred(int(fd), syscall.SOL_SOCKET, syscall.SO_PEERCRED)
		ok = e == nil && v != nil && v.Uid == 0 && v.Pid > 0
	})
	return e == nil && ok
}
func (c *Controller) ServeOne(parent context.Context, conn *net.UnixConn) {
	if conn == nil {
		return
	}
	defer conn.Close()
	if !rootPeer(conn) {
		return
	}
	ctx, cancel := context.WithTimeout(parent, 120*time.Second)
	defer cancel()
	end := context.AfterFunc(ctx, func() { conn.Close() })
	defer end()
	conn.SetDeadline(time.Now().Add(120 * time.Second))
	var q ControlRequest
	if framedRead(conn, &q) != nil {
		return
	}
	r := c.handle(ctx, q)
	_ = framedWrite(conn, r)
}
func (c *Controller) handle(ctx context.Context, q ControlRequest) ControlResponse {
	bad := ControlResponse{Protocol: 1, Error: "control_rejected"}
	if q.Protocol != 1 {
		return bad
	}
	v := c.g.Status()
	if q.Command == "status" {
		if q.Boot != "" || q.Transaction != "" || q.ReleaseSHA != "" || q.Epoch != 0 {
			return bad
		}
		return ControlResponse{Protocol: 1, OK: true, Boot: c.boot, Status: v}
	}
	if c.boot != q.Boot || q.Epoch != v.Epoch || !txRE.MatchString(q.Transaction) || !shaRE.MatchString(q.ReleaseSHA) {
		return bad
	}
	p := Pin{q.Epoch, q.Transaction}
	var e error
	switch q.Command {
	case "fence":
		_, e = c.g.Fence(q.Transaction, q.ReleaseSHA)
	case "drain":
		if v.ReleaseSHA != q.ReleaseSHA {
			return bad
		}
		e = c.g.Drain(ctx, p)
	case "open":
		e = c.g.OpenVerified(ctx, p, q.ReleaseSHA, func(ctx context.Context, sha string) error {
			a, e := c.grant()
			if e != nil {
				return ErrGate
			}
			now := c.now().Unix()
			if a.Protocol != 1 || a.Epoch != q.Epoch || a.Boot != q.Boot || a.Transaction != q.Transaction || a.ReleaseSHA != sha || a.Upstream != c.upstream || !shaRE.MatchString(a.LoginSHA) || !shaRE.MatchString(a.AttestationSHA) || a.Issued > now || now >= a.Expires || a.Expires-a.Issued < 1 || a.Expires-a.Issued > 60 {
				return ErrGate
			}
			if c.probe(ctx, a) != nil {
				return ErrGate
			}
			b, e := c.grant()
			if e != nil || b != a || c.now().Unix() >= a.Expires {
				return ErrGate
			}
			return nil
		})
	default:
		return bad
	}
	if e != nil {
		return bad
	}
	return ControlResponse{Protocol: 1, OK: true, Boot: c.boot, Status: c.g.Status()}
}
func (c *Controller) localProbe(ctx context.Context, a AdmissionGrant) error {
	// Isolated upstream uses a fixed dial to the app's configured single loopback endpoint.
	// No cookies, public credentials, redirects, proxies or implicit DNS resolution.
	tr, ok := c.g.proxy.Transport.(*http.Transport)
	if !ok {
		return ErrGate
	}
	cl := &http.Client{Transport: tr, Timeout: 5 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return ErrGate }}
	read := func(path, content string, max int64) ([]byte, error) {
		r, e := http.NewRequestWithContext(ctx, "GET", "http://"+c.upstream+path, nil)
		if e != nil {
			return nil, ErrGate
		}
		r.Host = c.host
		r.Header.Set("Accept-Encoding", "identity")
		r.Header.Set("X-Forwarded-Proto", "https")
		res, e := cl.Do(r)
		if e != nil {
			return nil, ErrGate
		}
		defer res.Body.Close()
		if res.StatusCode != 200 || !strings.HasPrefix(strings.ToLower(res.Header.Get("Content-Type")), content) || res.ContentLength > max {
			return nil, ErrGate
		}
		b, e := io.ReadAll(io.LimitReader(res.Body, max+1))
		if e != nil || len(b) < 2 || int64(len(b)) > max {
			return nil, ErrGate
		}
		return b, nil
	}
	b, e := read("/api/system/status", "application/json", 8<<10)
	if e != nil {
		return ErrGate
	}
	var v map[string]bool
	if json.Unmarshal(b, &v) != nil {
		return ErrGate
	}
	for _, k := range []string{"authorized", "running", "ready", "admin_exists", "setup_complete"} {
		if !v[k] {
			return ErrGate
		}
	}
	if v["authenticated"] || v["is_admin"] {
		return ErrGate
	}
	b, e = read("/v2/login", "text/html", 2<<20)
	if e != nil || shaBytes(b) != a.LoginSHA {
		return ErrGate
	}
	return nil
}

var coarseLabel = regexp.MustCompile("^(preparing|saving|checking|switching|waiting)$")

func PublicPhase(file string) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Content-Type", "application/json")
		if r.Method != "GET" || r.URL.RawQuery != "" || r.URL.ForceQuery || r.URL.EscapedPath() != "/.well-known/drivecloud-update-status" {
			w.WriteHeader(404)
			return
		}
		var x struct {
			Maintenance bool   `json:"maintenance"`
			Phase       string `json:"phase"`
		}
		if secureSmallJSON(file, &x) != nil || x.Maintenance && !coarseLabel.MatchString(x.Phase) || !x.Maintenance && x.Phase != "" {
			w.WriteHeader(503)
			return
		}
		if !x.Maintenance {
			w.WriteHeader(204)
			return
		}
		_ = json.NewEncoder(w).Encode(x)
	})
}
func ClientCall(ctx context.Context, socket string, serverUID uint32, q ControlRequest) (ControlResponse, error) {
	var r ControlResponse
	if gateConfigPath(socket) != nil {
		return r, ErrGate
	}
	st, e := os.Lstat(socket)
	if e != nil || st.Mode()&os.ModeSocket == 0 || st.Mode().Perm() != 0600 || st.Sys().(*syscall.Stat_t).Uid != 0 {
		return r, ErrGate
	}
	var d net.Dialer
	cc, e := d.DialContext(ctx, "unix", socket)
	if e != nil {
		return r, ErrGate
	}
	defer cc.Close()
	c, ok := cc.(*net.UnixConn)
	if !ok {
		return r, ErrGate
	}
	raw, e := c.SyscallConn()
	if e != nil {
		return r, ErrGate
	}
	verified := false
	e = raw.Control(func(fd uintptr) {
		v, e := syscall.GetsockoptUcred(int(fd), syscall.SOL_SOCKET, syscall.SO_PEERCRED)
		verified = e == nil && v != nil && (v.Uid == serverUID || v.Uid == 0) && v.Pid > 0
	})
	if e != nil || !verified {
		return r, ErrGate
	}
	stop := context.AfterFunc(ctx, func() { c.Close() })
	defer stop()
	if x, ok := ctx.Deadline(); ok {
		if c.SetDeadline(x) != nil {
			return r, ErrGate
		}
	} else {
		_ = c.SetDeadline(time.Now().Add(120 * time.Second))
	}
	if framedWrite(c, q) != nil || framedRead(c, &r) != nil || r.Protocol != 1 || !r.OK || r.Error != "" || !txRE.MatchString(r.Boot) {
		return ControlResponse{}, ErrGate
	}
	return r, nil
}

var _ = errors.Is
