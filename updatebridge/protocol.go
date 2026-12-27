// Package updatebridge is the unprivileged web <-> privileged daemon boundary.
// It cannot install anything. The operator must separately provision a daemon.
package updatebridge

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"io"
	"net"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"
)

const Version = 2
const Socket = "/run/drivecloud-updater/control.sock"
const MaxFrame = 12 * 1024

// ErrNotSent is returned only before writing any request bytes.
var ErrNotSent = errors.New("update_not_sent")
var ErrUnavailable = errors.New("update_service_unavailable")
var ErrProtocol = errors.New("update_protocol_invalid")
var hexRE = regexp.MustCompile("^[0-9a-f]{64}$")
var txRE = regexp.MustCompile("^[0-9a-f]{32}$")
var verRE = regexp.MustCompile("^2[.](0|[1-9][0-9]{0,5})[.](0|[1-9][0-9]{0,5})$")
var idRE = regexp.MustCompile("^drivecloud-v2-[1-9][0-9]{0,15}-2[.](0|[1-9][0-9]{0,5})[.](0|[1-9][0-9]{0,5})$")

type Selection struct {
	ReleaseID      string `json:"release_id"`
	ManifestSHA256 string `json:"manifest_sha256"`
	ArtifactSHA256 string `json:"artifact_sha256"`
}

func (s Selection) Valid() bool {
	return idRE.MatchString(s.ReleaseID) && hexRE.MatchString(s.ManifestSHA256) && hexRE.MatchString(s.ArtifactSHA256)
}

type Identity struct {
	Version  string `json:"version"`
	Sequence uint64 `json:"sequence"`
}

func (i Identity) Valid() bool {
	return verRE.MatchString(i.Version) && i.Sequence > 0 && i.Sequence <= 9007199254740991
}

type Candidate struct {
	Selection
	Identity
	Notes []string `json:"notes"`
}
type Progress struct {
	ID     string   `json:"id"`
	Phase  string   `json:"phase"`
	Target Identity `json:"target"`
}

func PhaseOK(p string) bool {
	switch p {
	case "accepted", "preparing", "maintenance_pending", "draining", "stop_pending", "snapshot_pending", "trial_pending", "activate_pending", "open_pending", "rollback_pending", "complete", "rolled_back", "manual_recovery", "manual_forward", "blocked":
		return true
	}
	return false
}
func Terminal(p string) bool {
	switch p {
	case "complete", "rolled_back", "manual_recovery", "manual_forward", "blocked":
		return true
	}
	return false
}

type View struct {
	Installed   Identity   `json:"installed"`
	Candidate   *Candidate `json:"candidate"`
	Transaction *Progress  `json:"transaction"`
	CanApply    bool       `json:"can_apply"`
}
type Request struct {
	Protocol  int        `json:"protocol"`
	Command   string     `json:"command"`
	Session   string     `json:"session_proof"`
	Selection *Selection `json:"selection"`
	Password  []byte     `json:"reauth_password"`
	// Optional private gateway handle; never supplied by an ordinary browser.
	IngressTicket string `json:"ingress_ticket,omitempty"`
}
type Response struct {
	Protocol int    `json:"protocol"`
	Error    string `json:"error"`
	View     *View  `json:"view"`
}

func (r Request) valid() bool {
	if r.Protocol != Version || len(r.Session) < 32 || len(r.Session) > 128 || strings.IndexFunc(r.Session, func(c rune) bool { return c <= 32 || c >= 127 }) >= 0 {
		return false
	}
	switch r.Command {
	case "status", "check":
		return r.Selection == nil && len(r.Password) == 0 && r.IngressTicket == ""
	case "apply":
		return r.Selection != nil && r.Selection.Valid() && len(r.Password) > 0 && len(r.Password) <= 72 && (r.IngressTicket == "" || ValidIngressTicket(r.IngressTicket))
	}
	return false
}

// An opaque one-use handle. Syntax is NOT proof; only the enrolled root
// verifier may consume it and produce verified route evidence.
func ValidIngressTicket(s string) bool {
	return hexRE.MatchString(s) && s != strings.Repeat("0", 64)
}
func knownError(s string) bool {
	switch s {
	case "update_admin_session_required", "update_service_unavailable", "update_reauth_denied", "update_rate_limited", "update_busy", "update_candidate_changed", "update_release_rejected", "update_not_provisioned", "update_no_release", "update_recovery_required":
		return true
	}
	return false
}
func (r Response) valid() bool {
	if r.Protocol != Version {
		return false
	}
	if r.Error != "" {
		return r.View == nil && knownError(r.Error)
	}
	v := r.View
	if v == nil || !v.Installed.Valid() {
		return false
	}
	if c := v.Candidate; c != nil {
		if !c.ValidIdentity() || c.Sequence <= v.Installed.Sequence {
			return false
		}
		if len(c.Notes) > 16 {
			return false
		}
		for _, n := range c.Notes {
			if len(n) > 768 || !utf8.ValidString(n) || strings.IndexFunc(n, func(c rune) bool { return c < 32 || c == 127 }) >= 0 {
				return false
			}
		}
	}
	if t := v.Transaction; t != nil {
		if !txRE.MatchString(t.ID) || !PhaseOK(t.Phase) || !t.Target.Valid() || (t.Phase == "complete" && t.Target != v.Installed) || (t.Phase == "rolled_back" && t.Target == v.Installed) {
			return false
		}
	}
	if v.CanApply && (v.Candidate == nil || (v.Transaction != nil && (!Terminal(v.Transaction.Phase) || v.Transaction.Phase == "manual_forward" || v.Transaction.Phase == "manual_recovery"))) {
		return false
	}
	return true
}
func (c Candidate) ValidIdentity() bool {
	return c.Selection.Valid() && c.Identity.Valid() && c.ReleaseID == "drivecloud-v2-"+uintString(c.Sequence)+"-"+c.Version
}
func uintString(x uint64) string {
	if x == 0 {
		return "0"
	}
	var b [20]byte
	i := len(b)
	for x > 0 {
		i--
		b[i] = byte(x%10) + '0'
		x /= 10
	}
	return string(b[i:])
}
func readFrame(r io.Reader, dst any) error {
	var head [4]byte
	if _, e := io.ReadFull(r, head[:]); e != nil {
		return ErrProtocol
	}
	n := binary.BigEndian.Uint32(head[:])
	if n == 0 || n > MaxFrame {
		return ErrProtocol
	}
	b := make([]byte, n)
	defer clear(b)
	if _, e := io.ReadFull(r, b); e != nil {
		return ErrProtocol
	}
	dec := json.NewDecoder(bytes.NewReader(b))
	dec.DisallowUnknownFields()
	if dec.Decode(dst) != nil {
		return ErrProtocol
	}
	canonical, e := json.Marshal(dst)
	defer clear(canonical)
	if e != nil || !bytes.Equal(b, canonical) {
		return ErrProtocol
	}
	return nil
}
func writeFrame(w io.Writer, v any) error {
	b, e := json.Marshal(v)
	defer clear(b)
	if e != nil || len(b) == 0 || len(b) > MaxFrame {
		return ErrProtocol
	}
	var head [4]byte
	binary.BigEndian.PutUint32(head[:], uint32(len(b)))
	for _, buf := range [][]byte{head[:], b} {
		for len(buf) > 0 {
			n, e := w.Write(buf)
			if e != nil || n < 1 || n > len(buf) {
				return ErrProtocol
			}
			buf = buf[n:]
		}
	}
	return nil
}

type Service interface {
	Handle(context.Context, Request) Response
}
type ServiceFunc func(context.Context, Request) Response

func (f ServiceFunc) Handle(c context.Context, r Request) Response { return f(c, r) }

// ServeOne receives a bounded request only after the listener verifies the actual
// Unix peer UID. The service must independently validate the live admin session
// before EVERY command, reauthenticate and bind selection, persist acceptance,
// and only then return an apply response. Never persist the password/session.
func ServeOne(ctx context.Context, c net.Conn, peerAllowed bool, s Service) {
	defer c.Close()
	if !peerAllowed || s == nil {
		return
	}
	ctx, cancel := context.WithTimeout(ctx, 22*time.Second)
	defer cancel()
	deadline, _ := ctx.Deadline()
	_ = c.SetDeadline(deadline)
	var req Request
	defer func() { clear(req.Password) }()
	if readFrame(c, &req) != nil || !req.valid() {
		return
	}
	res := s.Handle(ctx, req)
	if !res.valid() {
		res = Response{Protocol: Version, Error: "update_service_unavailable"}
	}
	_ = writeFrame(c, res)
}

type Dial func(context.Context) (net.Conn, error)

func Exchange(ctx context.Context, dial Dial, r Request) (Response, error) {
	if !r.valid() || dial == nil {
		return Response{}, ErrProtocol
	}
	ctx, cancel := context.WithTimeout(ctx, 22*time.Second)
	defer cancel()
	c, e := dial(ctx)
	if e != nil {
		return Response{}, ErrNotSent
	}
	defer c.Close()
	end := context.AfterFunc(ctx, func() { _ = c.Close() })
	defer end()
	deadline, _ := ctx.Deadline()
	if c.SetDeadline(deadline) != nil {
		return Response{}, ErrNotSent
	}
	if writeFrame(c, r) != nil {
		return Response{}, ErrUnavailable
	}
	var res Response
	if readFrame(c, &res) != nil || !res.valid() {
		return Response{}, ErrProtocol
	}
	if r.Command == "apply" && res.Error == "" && (res.View.Transaction == nil || res.View.Transaction.Target.Version == "" || !strings.HasSuffix(r.Selection.ReleaseID, "-"+res.View.Transaction.Target.Version) || r.Selection.ReleaseID != "drivecloud-v2-"+uintString(res.View.Transaction.Target.Sequence)+"-"+res.View.Transaction.Target.Version) {
		return Response{}, ErrProtocol
	}
	return res, nil
}
