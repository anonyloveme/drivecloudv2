// Package bootstrapauth defines the separate, first-party bootstrap assertion
// protocol. It never transports a reusable login credential.
package bootstrapauth

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"regexp"
	"strings"
	"time"
)

const Socket = "/run/drivecloud-bootstrap-auth/control.sock"
const Version = "2.0.2"
const ttl = 120 * time.Second
const wireLimit = 4096

var ErrUnavailable = errors.New("bootstrap_enrollment_unavailable")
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
type Peer struct {
	PID      int32
	UID, GID uint32
}
type VerifyPeer func(context.Context, Peer, Plan) error
type request struct {
	Operation     string
	ChallengeID   string `json:",omitempty"`
	ActorSHA      string `json:",omitempty"`
	CredentialSHA string `json:",omitempty"`
}
type response struct {
	OK        bool
	Challenge *Challenge `json:",omitempty"`
	Receipt   *Receipt   `json:",omitempty"`
}

func digest(v []byte) string { h := sha256.Sum256(v); return hex.EncodeToString(h[:]) }
func pin(v string) bool      { return hexRE.MatchString(v) && v != strings.Repeat("0", 64) }
func (p Plan) valid(now time.Time) bool {
	return bootRE.MatchString(p.BootID) && pin(p.PlanSHA) && pin(p.RuntimeSHA) && pin(p.ReleaseSHA) && pin(p.CID) && p.Version == Version &&
		now.Unix() > 0 && p.ExpiresUnix > now.Unix() && p.ExpiresUnix <= now.Add(5*time.Minute).Unix()
}
func (c Challenge) valid(now time.Time, p Plan) bool {
	return pin(c.ID) && c.Version == p.Version && c.ExpiresUnix > now.Unix() && c.ExpiresUnix <= p.ExpiresUnix && c.ExpiresUnix <= now.Add(ttl).Unix()
}
func (r request) valid() bool {
	switch r.Operation {
	case "available", "begin":
		return r.ChallengeID == "" && r.ActorSHA == "" && r.CredentialSHA == ""
	case "confirm":
		return pin(r.ChallengeID) && pin(r.ActorSHA) && pin(r.CredentialSHA)
	}
	return false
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
func readMessage(r io.Reader, v any) error {
	b, e := io.ReadAll(io.LimitReader(r, wireLimit+1))
	if e != nil {
		return ErrUnavailable
	}
	defer clear(b)
	return decode(b, v)
}
func writeMessage(w io.Writer, v any) error {
	b := encode(v)
	if len(b) == 0 || len(b) > wireLimit {
		return ErrUnavailable
	}
	defer clear(b)
	n, e := w.Write(b)
	if e != nil || n != len(b) {
		return ErrUnavailable
	}
	return nil
}
func Available(ctx context.Context) error {
	r, e := exchange(ctx, request{Operation: "available"})
	if e != nil || !r.OK || r.Challenge != nil || r.Receipt != nil {
		return ErrUnavailable
	}
	return nil
}
func Begin(ctx context.Context) (Challenge, error) {
	r, e := exchange(ctx, request{Operation: "begin"})
	now := time.Now()
	if e != nil || !r.OK || r.Challenge == nil || r.Receipt != nil || !pin(r.Challenge.ID) || r.Challenge.Version != Version || r.Challenge.ExpiresUnix <= now.Unix() || r.Challenge.ExpiresUnix > now.Add(ttl).Unix() {
		return Challenge{}, ErrUnavailable
	}
	return *r.Challenge, nil
}
func Confirm(ctx context.Context, challengeID, actorSHA, credentialSHA string) (Receipt, error) {
	q := request{"confirm", challengeID, actorSHA, credentialSHA}
	if !q.valid() {
		return Receipt{}, ErrUnavailable
	}
	r, e := exchange(ctx, q)
	if e != nil || !r.OK || r.Challenge != nil || r.Receipt == nil {
		return Receipt{}, ErrUnavailable
	}
	out := *r.Receipt
	if out.Format != 1 || out.ChallengeID != challengeID || out.ActorSHA != actorSHA || out.CredentialSHA != credentialSHA || !out.Plan.valid(time.Now()) || out.ObservedUnix <= 0 || out.ObservedUnix > time.Now().Unix() {
		return Receipt{}, ErrUnavailable
	}
	return out, nil
}
