//go:build linux

package forwardanchor

// Historical enrollment receipt validation only. No network, challenge issuing,
// confirmation, fresh enrollment, write, or runtime authority.
import (
	"bytes"
	"encoding/json"
	"errors"
	"golang.org/x/sys/unix"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"
)

const Version = "2.0.2"
const ttl = 120 * time.Second
const wireLimit = 4096
const ledgerRoot = "/var/lib/drivecloud-bootstrap-auth"

var ErrUnavailable = errStartup
var hexRE = regexp.MustCompile("^[0-9a-f]{64}$")
var bootRE = regexp.MustCompile("^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$")

type Plan struct {
	BootID      string
	PlanSHA     string
	RuntimeSHA  string
	ReleaseSHA  string
	CID         string
	Version     string
	ExpiresUnix int64
}
type Challenge struct {
	ID          string `json:"challenge_id"`
	ExpiresUnix int64  `json:"expires_unix"`
	Version     string `json:"version"`
}
type Receipt struct {
	Format        int
	Plan          Plan
	ChallengeID   string
	ActorSHA      string
	CredentialSHA string
	ObservedUnix  int64
}
type challengeRecord struct {
	Format     int
	Plan       Plan
	Challenge  Challenge
	IssuedUnix int64
}
type ledger struct {
	fd       int
	dir      string
	dev, ino uint64
}

func pin(v string) bool { return hexRE.MatchString(v) && v != strings.Repeat("0", 64) }
func (p Plan) valid(now time.Time) bool {
	return bootRE.MatchString(p.BootID) && pin(p.PlanSHA) && pin(p.RuntimeSHA) && pin(p.ReleaseSHA) && pin(p.CID) && p.Version == Version &&
		now.Unix() > 0 && p.ExpiresUnix > now.Unix() && p.ExpiresUnix <= now.Add(5*time.Minute).Unix()
}
func (c Challenge) valid(now time.Time, p Plan) bool {
	return pin(c.ID) && c.Version == p.Version && c.ExpiresUnix > now.Unix() && c.ExpiresUnix <= p.ExpiresUnix && c.ExpiresUnix <= now.Add(ttl).Unix()
}
func encode(v any) []byte {
	b, e := json.Marshal(v)
	if e != nil {
		return nil
	}
	return b
}
func decode(b []byte, v any) error {
	if len(b) == 0 || len(b) > wireLimit {
		return ErrUnavailable
	}
	// Canonical byte equality rejects duplicate keys, case/whitespace aliases,
	// unused fields and any trailing input. Never log raw payload.
	if json.Unmarshal(b, v) != nil || !bytes.Equal(b, encode(v)) {
		return ErrUnavailable
	}
	return nil
}
func LedgerDir(p Plan) string {
	if !pin(p.PlanSHA) {
		return ""
	}
	return filepath.Join(ledgerRoot, p.PlanSHA)
}
func ReceiptSHA(r Receipt) string { return digest(encode(r)) }
func (l *ledger) Close()          { _ = unix.Close(l.fd) }
func (l *ledger) same() bool {
	var s unix.Stat_t
	return unix.Lstat(l.dir, &s) == nil && s.Mode&unix.S_IFMT == unix.S_IFDIR && s.Mode&0777 == 0700 && s.Uid == 0 && s.Gid == 0 && l.dev == uint64(s.Dev) && l.ino == s.Ino
}
func (l *ledger) absent(name string) bool {
	var s unix.Stat_t
	return errors.Is(unix.Fstatat(l.fd, name, &s, unix.AT_SYMLINK_NOFOLLOW), unix.ENOENT)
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

func (s *snapshot) readHistoricalReceipt(p Plan, dir string) (Receipt, error) {
	var no Receipt
	if dir != LedgerDir(p) || dir == "" || s.root != "/" || s.owner != (owner{0, 0}) {
		return no, ErrUnavailable
	}
	l, e := openLedger(dir)
	if e != nil {
		return no, ErrUnavailable
	}
	s.ledgers = append(s.ledgers, l) // keep stock nonblocking exclusive lock through final snapshot check
	var r Receipt
	var c challengeRecord
	if !l.absent("receipt.json.pending") || !l.absent("challenge.json.pending") ||
		s.ledgerRead(l, "receipt.json", &r) != nil || s.ledgerRead(l, "challenge.json", &c) != nil ||
		historicalPair(p, r, c, s.now) != nil {
		return no, ErrUnavailable
	}
	return r, nil
}
func (s *snapshot) ledgerRead(l *ledger, name string, v any) error {
	if !l.same() || (name != "receipt.json" && name != "challenge.json") {
		return ErrUnavailable
	}
	// Preserve exact canonical stock wire/read bound and root inode matches.
	b, e := s.rootRead(filepath.Join(l.dir, name), wireLimit, 0400)
	defer clear(b) // Match stock readMessage lifetime for transient consumed challenge bytes.
	if e != nil || decode(b, v) != nil || !l.same() {
		return ErrUnavailable
	}
	pf := s.files[filepath.Join(l.dir, name)]
	var z unix.Stat_t
	if pf == nil || unix.Fstatat(l.fd, name, &z, unix.AT_SYMLINK_NOFOLLOW) != nil ||
		pf.pin.dev != uint64(z.Dev) || pf.pin.ino != z.Ino ||
		pf.pin.mode != z.Mode || pf.pin.uid != z.Uid || pf.pin.gid != z.Gid ||
		pf.pin.nlink != uint64(z.Nlink) || pf.pin.size != z.Size ||
		pf.pin.ctime.Sec != z.Ctim.Sec || pf.pin.ctime.Nsec != z.Ctim.Nsec {
		return ErrUnavailable
	}
	return nil
}
func historicalPair(p Plan, r Receipt, c challengeRecord, now time.Time) error {
	if r.Format != 1 || c.Format != 1 || r.Plan != p || c.Plan != p ||
		!pin(r.ActorSHA) || !pin(r.CredentialSHA) || !pin(r.ChallengeID) || r.ChallengeID != c.Challenge.ID ||
		!p.valid(time.Unix(c.IssuedUnix, 0)) || !c.Challenge.valid(time.Unix(c.IssuedUnix, 0), p) ||
		c.IssuedUnix > r.ObservedUnix || r.ObservedUnix >= c.Challenge.ExpiresUnix || r.ObservedUnix > now.Unix() {
		return ErrUnavailable
	}
	return nil
}
