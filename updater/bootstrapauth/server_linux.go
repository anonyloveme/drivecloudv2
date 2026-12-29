//go:build linux

package bootstrapauth

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"golang.org/x/sys/unix"
	"io"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

const ledgerRoot = "/var/lib/drivecloud-bootstrap-auth"

type challengeRecord struct {
	Format     int
	Plan       Plan
	Challenge  Challenge
	IssuedUnix int64
}
type Server struct {
	plan           Plan
	ledgerDir      string
	verify         VerifyPeer
	freshSuccessor bool
}

func LedgerDir(p Plan) string {
	if !pin(p.PlanSHA) {
		return ""
	}
	return filepath.Join(ledgerRoot, p.PlanSHA)
}
func currentBoot() (string, error) {
	b, e := os.ReadFile("/proc/sys/kernel/random/boot_id")
	if e != nil || len(b) != 37 || b[36] != '\n' || !bootRE.MatchString(string(b[:36])) {
		return "", ErrUnavailable
	}
	return string(b[:36]), nil
}
func livePlan(p Plan) bool {
	b, e := currentBoot()
	return e == nil && b == p.BootID && p.valid(time.Now())
}
func Open(p Plan, ledgerDir string, verify VerifyPeer) (*Server, error) {
	if verify == nil || !livePlan(p) || ledgerDir != LedgerDir(p) || ledgerDir == "" {
		return nil, ErrUnavailable
	}
	l, e := openLedger(ledgerDir)
	if e != nil {
		return nil, ErrUnavailable
	}
	l.Close()
	return &Server{plan: p, ledgerDir: ledgerDir, verify: verify}, nil
}

// OpenFreshSuccessor is reserved for the separately verified new-generation
// enrollment context. It intentionally refuses every nonempty ledger, even a
// previous unfinished challenge, so no old or ambiguous authorization resumes.
// The caller must verify the signed successor and genuine listener first.
func OpenFreshSuccessor(p Plan, ledgerDir string, verify VerifyPeer) (*Server, error) {
	if verify == nil || !livePlan(p) || ledgerDir != LedgerDir(p) || ledgerDir == "" {
		return nil, ErrUnavailable
	}
	l, e := openLedger(ledgerDir)
	if e != nil {
		return nil, ErrUnavailable
	}
	defer l.Close()
	if !l.empty() {
		return nil, ErrUnavailable
	}
	return &Server{plan: p, ledgerDir: ledgerDir, verify: verify, freshSuccessor: true}, nil
}

const freshSuccessorTTL = 90 * time.Second

func (s *Server) issueWindow() time.Duration {
	if s.freshSuccessor {
		return freshSuccessorTTL
	}
	return ttl
}
func (s *Server) challengeExpiry(now time.Time) int64 {
	return min(now.Add(s.issueWindow()).Unix(), s.plan.ExpiresUnix)
}
func (s *Server) getIssuedChallenge(l *ledger, now time.Time) (challengeRecord, error) {
	c, e := l.getChallenge(s.plan, now)
	if e != nil || c.Challenge.ExpiresUnix > c.IssuedUnix+int64(s.issueWindow()/time.Second) {
		return challengeRecord{}, ErrUnavailable
	}
	return c, nil
}
func (l *ledger) empty() bool {
	if !l.clean() || !l.absent("challenge.json") {
		return false
	}
	rows, e := os.ReadDir(l.dir)
	return e == nil && len(rows) == 0 && l.same()
}

type ledger struct {
	fd       int
	dir      string
	dev, ino uint64
}

func openLedger(dir string) (*ledger, error) {
	if os.Geteuid() != 0 || os.Getegid() != 0 || !filepath.IsAbs(dir) || filepath.Clean(dir) != dir {
		return nil, ErrUnavailable
	}
	for d := dir; ; d = filepath.Dir(d) {
		var s unix.Stat_t
		if unix.Lstat(d, &s) != nil || s.Mode&unix.S_IFMT != unix.S_IFDIR || s.Uid != 0 || s.Gid != 0 || s.Mode&0022 != 0 || d == dir && s.Mode&0777 != 0700 {
			return nil, ErrUnavailable
		}
		if d == "/" {
			break
		}
	}
	fd, e := unix.Open(dir, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
	if e != nil {
		return nil, ErrUnavailable
	}
	l := &ledger{fd: fd, dir: dir}
	var s unix.Stat_t
	if unix.Fstat(fd, &s) != nil || s.Mode&unix.S_IFMT != unix.S_IFDIR || s.Mode&0777 != 0700 || s.Uid != 0 || s.Gid != 0 {
		l.Close()
		return nil, ErrUnavailable
	}
	l.dev, l.ino = uint64(s.Dev), s.Ino
	if !l.same() || unix.Flock(fd, unix.LOCK_EX|unix.LOCK_NB) != nil {
		l.Close()
		return nil, ErrUnavailable
	}
	return l, nil
}
func (l *ledger) Close() { _ = unix.Close(l.fd) }
func (l *ledger) same() bool {
	var s unix.Stat_t
	return unix.Lstat(l.dir, &s) == nil && s.Mode&unix.S_IFMT == unix.S_IFDIR && s.Mode&0777 == 0700 && s.Uid == 0 && s.Gid == 0 && l.dev == uint64(s.Dev) && l.ino == s.Ino
}
func (l *ledger) absent(name string) bool {
	var s unix.Stat_t
	return errors.Is(unix.Fstatat(l.fd, name, &s, unix.AT_SYMLINK_NOFOLLOW), unix.ENOENT)
}
func (l *ledger) read(name string, v any) error {
	if !l.same() {
		return ErrUnavailable
	}
	fd, e := unix.Openat(l.fd, name, unix.O_RDONLY|unix.O_NOFOLLOW|unix.O_NONBLOCK|unix.O_CLOEXEC, 0)
	if e != nil {
		return ErrUnavailable
	}
	f := os.NewFile(uintptr(fd), name)
	defer f.Close()
	var s, t unix.Stat_t
	if unix.Fstat(fd, &s) != nil || s.Mode&unix.S_IFMT != unix.S_IFREG || s.Mode&0777 != 0400 || s.Uid != 0 || s.Gid != 0 || s.Nlink != 1 || s.Size <= 0 || s.Size > wireLimit {
		return ErrUnavailable
	}
	if readMessage(f, v) != nil || unix.Fstatat(l.fd, name, &t, unix.AT_SYMLINK_NOFOLLOW) != nil || s.Dev != t.Dev || s.Ino != t.Ino || s.Ctim != t.Ctim || !l.same() {
		return ErrUnavailable
	}
	return nil
}

// One atomic publication. Pending files indicate ambiguous writes and are never
// removed automatically. A durable completed receipt prohibits all new requests.
func (l *ledger) put(name string, v any) error {
	pending := name + ".pending"
	if !l.same() || !l.absent(name) || !l.absent(pending) {
		return ErrUnavailable
	}
	fd, e := unix.Openat(l.fd, pending, unix.O_WRONLY|unix.O_CREAT|unix.O_EXCL|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0400)
	if e != nil {
		return ErrUnavailable
	}
	f := os.NewFile(uintptr(fd), pending)
	e = writeMessage(f, v)
	if e == nil {
		e = unix.Fchmod(fd, 0400)
	}
	if e == nil {
		e = f.Sync()
	}
	ce := f.Close()
	if e != nil || ce != nil || unix.Fsync(l.fd) != nil || !l.same() {
		return ErrUnavailable
	}
	if unix.Renameat2(l.fd, pending, l.fd, name, unix.RENAME_NOREPLACE) != nil || unix.Fsync(l.fd) != nil || !l.same() {
		return ErrUnavailable
	}
	return nil
}
func (l *ledger) clean() bool {
	return l.same() && l.absent("challenge.json.pending") && l.absent("receipt.json.pending") && l.absent("receipt.json")
}
func (l *ledger) getChallenge(p Plan, now time.Time) (challengeRecord, error) {
	var c challengeRecord
	if l.read("challenge.json", &c) != nil || c.Format != 1 || c.Plan != p || !c.Challenge.valid(now, p) ||
		c.IssuedUnix <= 0 || c.IssuedUnix > now.Unix() || c.Challenge.ExpiresUnix <= c.IssuedUnix || c.Challenge.ExpiresUnix > c.IssuedUnix+int64(ttl/time.Second) {
		return challengeRecord{}, ErrUnavailable
	}
	return c, nil
}
func LoadReceipt(p Plan, dir string) (Receipt, error) {
	if !livePlan(p) {
		return Receipt{}, ErrUnavailable
	}
	r, e := ReadHistoricalReceipt(p, dir)
	if e != nil || !livePlan(p) || time.Now().Unix()-r.ObservedUnix > 300 {
		return Receipt{}, ErrUnavailable
	}
	return r, nil
}

// ReadHistoricalReceipt validates only immutable historical evidence against
// the independently expected plan. It is NOT a new enrollment authorization.
func ReadHistoricalReceipt(p Plan, dir string) (Receipt, error) {
	var no Receipt
	if dir != LedgerDir(p) || dir == "" {
		return no, ErrUnavailable
	}
	l, e := openLedger(dir)
	if e != nil {
		return no, ErrUnavailable
	}
	defer l.Close()
	var r Receipt
	var c challengeRecord
	if !l.absent("receipt.json.pending") || !l.absent("challenge.json.pending") ||
		l.read("receipt.json", &r) != nil || l.read("challenge.json", &c) != nil ||
		r.Format != 1 || c.Format != 1 || r.Plan != p || c.Plan != p ||
		!pin(r.ActorSHA) || !pin(r.CredentialSHA) || !pin(r.ChallengeID) || r.ChallengeID != c.Challenge.ID ||
		!p.valid(time.Unix(c.IssuedUnix, 0)) || !c.Challenge.valid(time.Unix(c.IssuedUnix, 0), p) ||
		c.IssuedUnix > r.ObservedUnix || r.ObservedUnix >= c.Challenge.ExpiresUnix || r.ObservedUnix > time.Now().Unix() {
		return no, ErrUnavailable
	}
	return r, nil
}
func ReceiptSHA(r Receipt) string { return digest(encode(r)) }
func (s *Server) handle(ctx context.Context, p Peer, req request, alive func() bool) (response, error) {
	var no response
	if s == nil || s.verify == nil || !req.valid() || !livePlan(s.plan) || p.PID <= 1 || p.UID != 65532 || p.GID != 65532 || !alive() {
		return no, ErrUnavailable
	}
	l, e := openLedger(s.ledgerDir)
	if e != nil {
		return no, ErrUnavailable
	}
	defer l.Close()
	guard := func() bool {
		return ctx.Err() == nil && alive() && livePlan(s.plan) && l.clean() && s.verify(ctx, p, s.plan) == nil && alive() && livePlan(s.plan)
	}
	if !guard() {
		return no, ErrUnavailable
	}
	now := time.Now()
	switch req.Operation {
	case "available":
		if !l.absent("challenge.json") {
			if _, e := s.getIssuedChallenge(l, now); e != nil {
				return no, ErrUnavailable
			}
		}
		return response{OK: true}, nil
	case "begin":
		if !l.absent("challenge.json") {
			return no, ErrUnavailable
		}
		var token [32]byte
		if _, e := io.ReadFull(rand.Reader, token[:]); e != nil {
			return no, ErrUnavailable
		}
		c := Challenge{ID: hex.EncodeToString(token[:]), ExpiresUnix: s.challengeExpiry(now), Version: s.plan.Version}
		if !c.valid(now, s.plan) || !guard() || l.put("challenge.json", challengeRecord{1, s.plan, c, now.Unix()}) != nil {
			return no, ErrUnavailable
		}
		return response{OK: true, Challenge: &c}, nil
	case "confirm":
		c, e := s.getIssuedChallenge(l, now)
		if e != nil || c.Challenge.ID != req.ChallengeID {
			return no, ErrUnavailable
		}
		if !guard() {
			return no, ErrUnavailable
		}
		now = time.Now()
		if !c.Challenge.valid(now, s.plan) {
			return no, ErrUnavailable
		}
		r := Receipt{1, s.plan, req.ChallengeID, req.ActorSHA, req.CredentialSHA, now.Unix()}
		if l.put("receipt.json", r) != nil {
			return no, ErrUnavailable
		}
		return response{OK: true, Receipt: &r}, nil
	}
	return no, ErrUnavailable
}
func (s *Server) serveOne(ctx context.Context, c *net.UnixConn) {
	defer c.Close()
	p, e := peer(c)
	if e != nil || p.PID <= 1 || p.UID != 65532 || p.GID != 65532 {
		return
	}
	pidfd, e := unix.PidfdOpen(int(p.PID), 0)
	if e != nil {
		return
	}
	defer unix.Close(pidfd)
	alive := func() bool {
		es := []unix.PollFd{{Fd: int32(pidfd), Events: unix.POLLIN}}
		n, e := unix.Poll(es, 0)
		return n == 0 && e == nil && es[0].Revents == 0
	}
	cctx, end := context.WithTimeout(ctx, 14*time.Second)
	defer end()
	dl, _ := cctx.Deadline()
	if c.SetDeadline(dl) != nil {
		return
	}
	stop := context.AfterFunc(cctx, func() { c.Close() })
	defer stop()
	// Never read a payload from an unauthorized peer.
	if !alive() || s.verify(cctx, p, s.plan) != nil || !alive() {
		return
	}
	var q request
	if readMessage(c, &q) != nil || !q.valid() {
		return
	}
	r, e := s.handle(cctx, p, q, alive)
	if e != nil {
		r = response{}
	}
	_ = writeMessage(c, r)
	_ = c.CloseWrite()
}

func sameListener(l *net.UnixListener, expected os.FileInfo) bool {
	current, e := socketPin()
	if e != nil || !os.SameFile(expected, current) {
		return false
	}
	f, e := l.SyscallConn()
	if e != nil {
		return false
	}
	var valid bool
	var ino uint64
	e = f.Control(func(raw uintptr) {
		fd := int(raw)
		t, a := unix.GetsockoptInt(fd, unix.SOL_SOCKET, unix.SO_TYPE)
		b, z := unix.GetsockoptInt(fd, unix.SOL_SOCKET, unix.SO_ACCEPTCONN)
		sa, k := unix.Getsockname(fd)
		u, ok := sa.(*unix.SockaddrUnix)
		var s unix.Stat_t
		valid = a == nil && z == nil && k == nil && t == unix.SOCK_STREAM && b == 1 && ok && u.Name == Socket && unix.Fstat(fd, &s) == nil && s.Mode&unix.S_IFMT == unix.S_IFSOCK && s.Uid == 0 && s.Ino > 0
		ino = s.Ino
	})
	if e != nil || !valid {
		return false
	}
	nf, e := os.Open("/proc/net/unix")
	if e != nil {
		return false
	}
	raw, e := io.ReadAll(io.LimitReader(nf, 4<<20+1))
	ce := nf.Close()
	if e != nil || ce != nil || len(raw) > 4<<20 {
		return false
	}
	n := 0
	for _, line := range strings.Split(string(raw), "\n") {
		v := strings.Fields(line)
		if len(v) == 8 && v[7] == Socket && v[3] == "00010000" && v[4] == "0001" && v[5] == "01" {
			if v[6] != strconv.FormatUint(ino, 10) {
				return false
			}
			n++
		}
	}
	a, e := socketPin()
	return n == 1 && e == nil && os.SameFile(expected, a)
}

// Serve only on the separate root-provisioned socket; it never binds, renames,
// starts or intercepts the existing update-control socket or any browser traffic.
func (s *Server) Serve(ctx context.Context, l *net.UnixListener) error {
	if ctx == nil || ctx.Err() != nil || s == nil || l == nil || !livePlan(s.plan) || os.Geteuid() != 0 || os.Getegid() != 0 || l.Addr().String() != Socket {
		return ErrUnavailable
	}
	first, e := socketPin()
	if e != nil {
		return ErrUnavailable
	}
	if !sameListener(l, first) {
		return ErrUnavailable
	}
	for livePlan(s.plan) && ctx.Err() == nil {
		if l.SetDeadline(time.Now().Add(time.Second)) != nil {
			return ErrUnavailable
		}
		c, e := l.AcceptUnix()
		if e != nil {
			if n, ok := e.(net.Error); ok && n.Timeout() {
				continue
			}
			return ErrUnavailable
		}
		if !sameListener(l, first) {
			c.Close()
			return ErrUnavailable
		}
		s.serveOne(ctx, c)
	}
	return nil
}
